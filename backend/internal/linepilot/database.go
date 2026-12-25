package linepilot

import (
	"context"
	"database/sql"
	_ "embed"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

//go:embed schema.sql
var schemaSQL string

// OpenDB opens a single LinePilot database with the concurrency and integrity
// settings that the application relies on. Writes use BEGIN IMMEDIATE through
// _txlock=immediate, so a read-check-write transaction is serialized.
func OpenDB(path string) (*sql.DB, error) {
	if strings.TrimSpace(path) == "" {
		return nil, fmt.Errorf("database path is empty")
	}
	if path != ":memory:" && !strings.HasPrefix(path, "file:") && !filepath.IsAbs(path) {
		abs, absErr := filepath.Abs(path)
		if absErr != nil {
			return nil, absErr
		}
		path = abs
	}
	if path != ":memory:" && !strings.HasPrefix(path, "file:") {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return nil, fmt.Errorf("create database directory: %w", err)
		}
	}
	dsn := sqliteDSN(path)
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(8)
	db.SetMaxIdleConns(4)
	db.SetConnMaxLifetime(30 * time.Minute)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	if _, err := db.ExecContext(ctx, schemaSQL); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("apply schema: %w", err)
	}
	// V1.0 databases predate per-session scenario binding. Add the column in
	// place (idempotent); old sessions are assigned the default scenario on
	// first lookup instead of being allowed to fall through to global state.
	var hasScenario int
	rows, err := db.QueryContext(ctx, `PRAGMA table_info(sessions)`)
	if err == nil {
		for rows.Next() {
			var cid int
			var name, typ string
			var notnull, pk int
			var dflt sql.NullString
			if e := rows.Scan(&cid, &name, &typ, &notnull, &dflt, &pk); e == nil && name == "scenario_id" {
				hasScenario = 1
			}
		}
		rows.Close()
	}
	if hasScenario == 0 {
		if _, err := db.ExecContext(ctx, `ALTER TABLE sessions ADD COLUMN scenario_id TEXT NOT NULL DEFAULT ''`); err != nil {
			_ = db.Close()
			return nil, fmt.Errorf("migrate sessions.scenario_id: %w", err)
		}
	}
	return db, nil
}

func sqliteDSN(path string) string {
	if path == ":memory:" {
		return "file:linepilot-memory?mode=memory&cache=shared&_txlock=immediate&_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)"
	}
	var base string
	if strings.HasPrefix(path, "file:") {
		base = path
	} else {
		u := url.URL{Scheme: "file", Path: path}
		base = u.String()
	}
	q := url.Values{}
	q.Add("_txlock", "immediate")
	q.Add("_pragma", "busy_timeout(5000)")
	q.Add("_pragma", "foreign_keys(1)")
	q.Add("_pragma", "journal_mode(WAL)")
	q.Add("_pragma", "synchronous(NORMAL)")
	sep := "?"
	if strings.Contains(base, "?") {
		sep = "&"
	}
	return base + sep + q.Encode()
}

func (s *Service) withTx(ctx context.Context, fn func(*sql.Tx) error) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		_ = tx.Rollback()
		return err
	}
	return tx.Commit()
}

func rollbackTx(tx *sql.Tx, errp *error) {
	if *errp != nil {
		_ = tx.Rollback()
	}
}

func nowUTC() string {
	return time.Now().UTC().Format(time.RFC3339)
}

func (s *Service) state(ctx context.Context, q Querier) (ScenarioState, error) {
	var st ScenarioState
	err := q.QueryRowContext(ctx, `SELECT name, timezone, anchor_at, clock_at, horizon_min, state_version, created_at FROM scenario_state WHERE id=1`).
		Scan(&st.Name, &st.Timezone, &st.AnchorAt, &st.ClockAt, &st.HorizonMin, &st.StateVersion, &st.CreatedAt)
	if err != nil {
		return st, fmt.Errorf("load scenario state: %w", err)
	}
	return st, nil
}

// Querier is implemented by both *sql.DB and *sql.Tx.
type Querier interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}
