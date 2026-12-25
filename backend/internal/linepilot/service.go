package linepilot

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"sync"
)

// Service is one scenario/business database plus its process-scoped runtime.
// A Scenario database has no cross-scenario rows; the manager swaps Services.
type Service struct {
	DB         *sql.DB
	ScenarioID string
	Solver     SolverConfig
	Hub        *EventHub
	SolveSem   chan struct{}
	jobsMu     sync.Mutex
	jobCancels map[string]context.CancelFunc
}

func newService(db *sql.DB, scenarioID string, cfg SolverConfig, hub *EventHub, sem chan struct{}) *Service {
	return &Service{DB: db, ScenarioID: scenarioID, Solver: cfg, Hub: hub, SolveSem: sem, jobCancels: make(map[string]context.CancelFunc)}
}

// audit appends the actor, business time, action and source document. It is
// called inside the business transaction, so the log and mutation commit together.
func (s *Service) audit(ctx context.Context, q Querier, actorID, action, entityType, entityID string, detail any) error {
	raw, err := json.Marshal(detail)
	if err != nil {
		return err
	}
	st, err := s.state(ctx, q)
	if err != nil {
		return err
	}
	_, err = q.ExecContext(ctx, `INSERT INTO audit_logs(actor_id, at, action, entity_type, entity_id, detail_json) VALUES(?,?,?,?,?,?)`,
		actorID, st.ClockAt, action, entityType, entityID, string(raw))
	return err
}

// bumpState increments the scheduling-relevant state version. Any candidate
// created against an earlier version remains readable but cannot be published.
func (s *Service) bumpState(ctx context.Context, q Querier, actorID, action, entityType, entityID string, detail any) (int, error) {
	if _, err := q.ExecContext(ctx, `UPDATE scenario_state SET state_version = state_version + 1 WHERE id=1`); err != nil {
		return 0, err
	}
	if err := s.audit(ctx, q, actorID, action, entityType, entityID, detail); err != nil {
		return 0, err
	}
	var version int
	if err := q.QueryRowContext(ctx, `SELECT state_version FROM scenario_state WHERE id=1`).Scan(&version); err != nil {
		return 0, err
	}
	return version, nil
}

func (s *Service) afterChange(action, entityType, entityID string, version int) {
	if s.Hub == nil {
		return
	}
	s.Hub.Publish("change", map[string]any{
		"scenario_id":   s.ScenarioID,
		"action":        action,
		"entity_type":   entityType,
		"entity_id":     entityID,
		"state_version": version,
	})
}

// advanceState is for minor cross-cutting writes that should invalidate stale
// candidates. Handlers use it only when the write is not already bumping.
func (s *Service) advanceState(ctx context.Context, actorID, action, entityType, entityID string, detail any) (int, error) {
	var version int
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		v, err := s.bumpState(ctx, tx, actorID, action, entityType, entityID, detail)
		if err != nil {
			return err
		}
		version = v
		return nil
	})
	return version, err
}

func (s *Service) currentClock(ctx context.Context, q Querier) (string, error) {
	var c string
	if err := q.QueryRowContext(ctx, `SELECT clock_at FROM scenario_state WHERE id=1`).Scan(&c); err != nil {
		return "", fmt.Errorf("read clock: %w", err)
	}
	return c, nil
}

// operationDuration is the shared duration rule in Go and documents the
// Python solver's integer duration input. Speed only reduces the per-unit run
// time; setup remains fixed. Durations always round up to a whole minute.
func operationDuration(setup, runPerUnit, qty, speedPct int) int {
	if speedPct <= 0 {
		speedPct = 100
	}
	if runPerUnit <= 0 {
		return setup
	}
	return setup + (runPerUnit*qty*100+speedPct-1)/speedPct
}
