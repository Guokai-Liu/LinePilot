package linepilot

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
)

// TestApprovalConflictMigration builds an old-style platform DB (no result_hash,
// no unique index) containing conflicting approvals, runs the migration, and
// verifies the old rows are preserved in the conflict quarantine rather than
// silently dropped. It also checks the new UNIQUE(job_id) enforcement.
func TestApprovalConflictMigration(t *testing.T) {
	dir := t.TempDir()
	db, err := sql.Open("sqlite", sqliteDSN(filepath.Join(dir, "old-platform.db")))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	stmts := []string{
		`CREATE TABLE platform_meta (key TEXT PRIMARY KEY, value TEXT NOT NULL)`,
		`CREATE TABLE platform_jobs (id TEXT PRIMARY KEY)`,
		`CREATE TABLE platform_approvals (id INTEGER PRIMARY KEY AUTOINCREMENT, workspace_id TEXT NOT NULL, job_id TEXT NOT NULL, version_id TEXT NOT NULL, decision TEXT NOT NULL, note TEXT NOT NULL DEFAULT '', params_hash TEXT NOT NULL, decided_by TEXT NOT NULL, decided_at TEXT NOT NULL)`,
	}
	for _, s := range stmts {
		if _, err := db.Exec(s); err != nil {
			t.Fatal(err)
		}
	}
	ins := `INSERT INTO platform_approvals(workspace_id,job_id,version_id,decision,note,params_hash,decided_by,decided_at) VALUES('WS-1',?,?,?,'',?,'approver','2027-03-01T00:00:00Z')`
	for i, d := range []string{"approved", "rejected", "approved"} {
		if _, err := db.Exec(ins, "J-CONFLICT", "V-1", d, "p1"); err != nil {
			t.Fatal(i, err)
		}
	}
	for i := 0; i < 2; i++ {
		if _, err := db.Exec(ins, "J-DUP", "V-1", "approved", "p1"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Exec(ins, "J-CLEAN", "V-1", "approved", "p2"); err != nil {
		t.Fatal(err)
	}
	if err := migratePlatformDB(context.Background(), db); err != nil {
		t.Fatalf("migration: %v", err)
	}
	if err := migratePlatformDB(context.Background(), db); err != nil {
		t.Fatalf("migration not idempotent: %v", err)
	}
	cols := []string{}
	rows, err := db.Query(`PRAGMA table_info(platform_approvals)`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var cid, notnull, pk int
		var name, typ string
		var dflt sql.NullString
		if e := rows.Scan(&cid, &name, &typ, &notnull, &dflt, &pk); e != nil {
			t.Fatal(e)
		}
		cols = append(cols, name)
	}
	rows.Close()
	foundRH := false
	for _, c := range cols {
		if c == "result_hash" {
			foundRH = true
		}
	}
	if !foundRH {
		t.Fatal("result_hash column not added")
	}
	var nConflict, nDup, nClean int
	_ = db.QueryRow(`SELECT COUNT(*) FROM platform_approvals WHERE job_id='J-CONFLICT'`).Scan(&nConflict)
	_ = db.QueryRow(`SELECT COUNT(*) FROM platform_approvals WHERE job_id='J-DUP'`).Scan(&nDup)
	_ = db.QueryRow(`SELECT COUNT(*) FROM platform_approvals WHERE job_id='J-CLEAN'`).Scan(&nClean)
	if nConflict != 0 {
		t.Fatalf("conflicting job must have no active approvals, got %d", nConflict)
	}
	if nDup != 1 {
		t.Fatalf("identical duplicate job should keep earliest active, got %d", nDup)
	}
	if nClean != 1 {
		t.Fatalf("clean approval should remain, got %d", nClean)
	}
	var qCount int
	if err := db.QueryRow(`SELECT COUNT(*) FROM platform_approval_conflicts`).Scan(&qCount); err != nil {
		t.Fatal(err)
	}
	if qCount != 4 {
		t.Fatalf("expected 3 conflicting + 1 duplicate quarantined, got %d", qCount)
	}
	var reason string
	if err := db.QueryRow(`SELECT reason FROM platform_approval_conflicts WHERE job_id='J-CONFLICT' LIMIT 1`).Scan(&reason); err != nil {
		t.Fatal(err)
	}
	if reason == "" {
		t.Fatal("quarantine reason missing")
	}
	if _, err := db.Exec(`INSERT INTO platform_approvals(workspace_id,job_id,version_id,decision,note,params_hash,result_hash,decided_by,decided_at) VALUES('WS-1','J-CLEAN','V-1','rejected','','p2','','approver','2027-03-01T00:00:00Z')`); err == nil {
		t.Fatal("unique job approval index allowed an opposite decision")
	}
	var idxCount int
	_ = db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='index' AND name IN ('uq_approvals_job','uq_resume_of_job')`).Scan(&idxCount)
	if idxCount != 2 {
		t.Fatalf("expected both unique indexes, got %d", idxCount)
	}
	_ = nClean
}
