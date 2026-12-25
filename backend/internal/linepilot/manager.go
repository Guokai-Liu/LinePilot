package linepilot

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const defaultScenarioID = "sc-demo-2027"

// Manager owns the installation registry, sessions, current scenario pointer,
// and the one concurrency-limited solver gate. Business data lives in one
// SQLite file per scenario; scenarios do not share mutation history.
type Manager struct {
	RegistryPath string
	registry     *sql.DB
	hub          *EventHub
	solver       SolverConfig
	mu           sync.RWMutex
	services     map[string]*Service
	currentID    string
	sem          chan struct{}
	platform     *Platform
}

func NewManager(dbPath string, cfg SolverConfig) (*Manager, error) {
	reg, err := OpenDB(dbPath)
	if err != nil {
		return nil, err
	}
	m := &Manager{RegistryPath: dbPath, registry: reg, hub: NewEventHub(), solver: cfg, services: make(map[string]*Service), sem: make(chan struct{}, 2)}
	if err := seedRegistryUsers(reg); err != nil {
		_ = reg.Close()
		return nil, err
	}
	if err := m.bootstrap(context.Background()); err != nil {
		_ = reg.Close()
		return nil, err
	}
	p, err := NewPlatform(dbPath, m)
	if err != nil {
		m.Close()
		return nil, err
	}
	m.platform = p
	return m, nil
}

func (m *Manager) bootstrap(ctx context.Context) error {
	var n int
	if err := m.registry.QueryRow(`SELECT COUNT(*) FROM registry_scenarios`).Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		abs, err := filepath.Abs(m.RegistryPath)
		if err != nil {
			return err
		}
		_, err = m.registry.Exec(`INSERT INTO registry_scenarios(id,name,db_file,template,created_at,created_by) VALUES(?,?,?,?,?,?)`,
			defaultScenarioID, "2027 Q1 交付冲刺", filepath.Base(abs), "demo", nowUTC(), "seed")
		if err != nil {
			return err
		}
		if _, err := m.registry.Exec(`INSERT OR REPLACE INTO app_state(key,value) VALUES('current_scenario',?)`, defaultScenarioID); err != nil {
			return err
		}
	}
	var current string
	if err := m.registry.QueryRow(`SELECT value FROM app_state WHERE key='current_scenario'`).Scan(&current); err != nil {
		current = ""
	}
	if current == "" {
		if err := m.registry.QueryRow(`SELECT id FROM registry_scenarios ORDER BY created_at LIMIT 1`).Scan(&current); err != nil {
			return fmt.Errorf("no scenarios: %w", err)
		}
	}
	svc, err := m.openScenario(ctx, current)
	if err != nil {
		return err
	}
	if svc != nil {
		m.currentID = current
		m.services[current] = svc
	}
	// Recover only jobs whose database has been opened. Other databases are
	// recovered when they are next activated, so a restart never leaves a
	// process pretending to run a queued solve forever.
	if err := recoverInterruptedJobs(ctx, svc.DB); err != nil {
		return err
	}
	return nil
}

func recoverInterruptedJobs(ctx context.Context, db *sql.DB) error {
	_, err := db.ExecContext(ctx, `UPDATE solve_jobs SET status='interrupted', error=CASE WHEN error='' THEN '服务重启，求解任务未完成，可重新试算' ELSE error END, finished_at=? WHERE status IN ('queued','running')`, nowUTC())
	return err
}

func (m *Manager) scenarioPath(dbFile string) string {
	base := filepath.Dir(m.RegistryPath)
	if filepath.IsAbs(dbFile) {
		return dbFile
	}
	return filepath.Join(base, filepath.FromSlash(dbFile))
}

func (m *Manager) openScenario(ctx context.Context, id string) (*Service, error) {
	m.mu.RLock()
	if svc, ok := m.services[id]; ok {
		m.mu.RUnlock()
		return svc, nil
	}
	m.mu.RUnlock()
	var name, dbFile string
	err := m.registry.QueryRow(`SELECT name,db_file FROM registry_scenarios WHERE id=?`, id).Scan(&name, &dbFile)
	if err != nil {
		return nil, E(404, "scenario_not_found", "场景不存在")
	}
	path := m.scenarioPath(dbFile)
	var db *sql.DB
	if same, _ := filepath.Abs(path); same == absPath(m.RegistryPath) {
		db = m.registry
	} else {
		db, err = OpenDB(path)
		if err != nil {
			return nil, fmt.Errorf("open scenario %s: %w", id, err)
		}
	}
	svc := newService(db, id, m.solver, m.hub, m.sem)
	var hasState int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM scenario_state`).Scan(&hasState); err != nil {
		return nil, err
	}
	if hasState == 0 {
		if err := SeedDemo(ctx, svc); err != nil {
			return nil, fmt.Errorf("seed scenario %s: %w", id, err)
		}
	}
	m.mu.Lock()
	if existing, ok := m.services[id]; ok {
		m.mu.Unlock()
		return existing, nil
	}
	m.services[id] = svc
	m.mu.Unlock()
	return svc, nil
}

func absPath(p string) string {
	a, err := filepath.Abs(p)
	if err == nil {
		return a
	}
	return p
}

func (m *Manager) Platform() *Platform { return m.platform }

func (m *Manager) Current() *Service {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.services[m.currentID]
}

func (m *Manager) CurrentID() string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.currentID
}

func (m *Manager) Hub() *EventHub { return m.hub }

func (m *Manager) ListScenarios(ctx context.Context, current string) ([]ScenarioInfo, error) {
	rows, err := m.registry.QueryContext(ctx, `SELECT id,name,created_at FROM registry_scenarios ORDER BY created_at,id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	cur := current
	out := make([]ScenarioInfo, 0)
	for rows.Next() {
		var s ScenarioInfo
		if err := rows.Scan(&s.ID, &s.Name, &s.CreatedAt); err != nil {
			return nil, err
		}
		s.IsCurrent = s.ID == cur
		if s.ID == defaultScenarioID {
			s.Description = "含多层 BOM、共享模组、4 个工作中心与瓶颈测试台"
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

func newScenarioID() (string, error) {
	b := make([]byte, 3)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return "sc-" + time.Now().UTC().Format("20060102-150405") + "-" + hex.EncodeToString(b), nil
}

func cleanScenarioName(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return "新的独立演示场景"
	}
	r := []rune(s)
	if len(r) > 40 {
		r = r[:40]
	}
	return string(r)
}

func (m *Manager) CreateScenario(ctx context.Context, name, actor string) (ScenarioInfo, error) {
	name = cleanScenarioName(name)
	id, err := newScenarioID()
	if err != nil {
		return ScenarioInfo{}, err
	}
	dir := filepath.Join(filepath.Dir(m.RegistryPath), "scenarios")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return ScenarioInfo{}, err
	}
	rel := filepath.ToSlash(filepath.Join("scenarios", id+".db"))
	path := filepath.Join(dir, id+".db")
	db, err := OpenDB(path)
	if err != nil {
		return ScenarioInfo{}, err
	}
	svc := newService(db, id, m.solver, m.hub, m.sem)
	if err := SeedDemo(ctx, svc); err != nil {
		_ = db.Close()
		_ = os.Remove(path)
		return ScenarioInfo{}, fmt.Errorf("seed new scenario: %w", err)
	}
	now := nowUTC()
	if _, err := m.registry.ExecContext(ctx, `INSERT INTO registry_scenarios(id,name,db_file,template,created_at,created_by) VALUES(?,?,?,?,?,?)`, id, name, rel, "demo", now, actor); err != nil {
		_ = db.Close()
		return ScenarioInfo{}, err
	}
	m.mu.Lock()
	m.services[id] = svc
	m.mu.Unlock()
	m.publishScenario("scenario_created", id, name)
	// The handler binds the new scenario to the requesting session; no
	// installation-global current pointer is changed here.
	return ScenarioInfo{ID: id, Name: name, CreatedAt: now, IsCurrent: false, Description: "新建的独立基线，未改动任何旧场景"}, nil
}

// ActivateScenario changes only the scenario bound to the given session token.
// Other cookies keep their own scenario even when they use the same SKU codes.
func (m *Manager) ActivateScenario(ctx context.Context, token, id string) (ScenarioInfo, error) {
	svc, err := m.openScenario(ctx, id)
	if err != nil {
		return ScenarioInfo{}, err
	}
	if err := recoverInterruptedJobs(ctx, svc.DB); err != nil {
		return ScenarioInfo{}, err
	}
	if err := m.SetSessionScenario(ctx, token, id); err != nil {
		return ScenarioInfo{}, err
	}
	var s ScenarioInfo
	if err := m.registry.QueryRowContext(ctx, `SELECT id,name,created_at FROM registry_scenarios WHERE id=?`, id).Scan(&s.ID, &s.Name, &s.CreatedAt); err != nil {
		return ScenarioInfo{}, E(404, "scenario_not_found", "场景不存在")
	}
	s.IsCurrent = true
	m.publishScenario("scenario_activated", id, s.Name)
	return s, nil
}

func (m *Manager) publishScenario(event, id, name string) {
	if m.hub == nil {
		return
	}
	raw, _ := json.Marshal(map[string]any{"id": id, "name": name, "event": event})
	m.hub.Publish("scenario", json.RawMessage(raw))
}

func (m *Manager) Close() {
	if m.platform != nil {
		m.platform.Close()
	}
	m.hub.Close()
	closed := map[*sql.DB]bool{}
	m.mu.Lock()
	for _, svc := range m.services {
		if !closed[svc.DB] {
			closed[svc.DB] = true
			_ = svc.DB.Close()
		}
	}
	m.mu.Unlock()
	if !closed[m.registry] {
		_ = m.registry.Close()
	}
}

var errManagerClosed = errors.New("manager closed")
