package linepilot

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

func platformHasColumn(ctx context.Context, db *sql.DB, table, col string) (bool, error) {
	rows, err := db.QueryContext(ctx, `PRAGMA table_info(`+table+`)`)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		var cid, notnull, pk int
		var name, typ string
		var dflt sql.NullString
		if err := rows.Scan(&cid, &name, &typ, &notnull, &dflt, &pk); err != nil {
			return false, err
		}
		if name == col {
			return true, nil
		}
	}
	return false, rows.Err()
}

func ensurePlatformColumn(ctx context.Context, db *sql.DB, table, col, defSQL string) error {
	ok, err := platformHasColumn(ctx, db, table, col)
	if err != nil || ok {
		return err
	}
	_, err = db.ExecContext(ctx, `ALTER TABLE `+table+` ADD COLUMN `+col+` `+defSQL)
	if err != nil && strings.Contains(strings.ToLower(err.Error()), "duplicate column") {
		return nil
	}
	return err
}

type approvalConflictMove struct {
	id, workspace, job, version, decision, note, paramsHash, resultHash, by, at string
}

// migratePlatformDB is idempotent and runs before workers start. The most
// important piece is preserving old conflicting approvals: they are copied to
// platform_approval_conflicts (reason included), the conflicting job's active
// approvals are removed, then a UNIQUE(job_id) index prevents recurrence.
func migratePlatformDB(ctx context.Context, db *sql.DB) error {
	if err := ensurePlatformColumn(ctx, db, "platform_approvals", "result_hash", "TEXT NOT NULL DEFAULT ''"); err != nil {
		return err
	}
	if err := ensurePlatformColumn(ctx, db, "platform_jobs", "resume_of_job_id", "TEXT NOT NULL DEFAULT ''"); err != nil {
		return err
	}
	// Required so old schemas without result_hash can INSERT explicitly below.
	if _, err := db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS platform_approval_conflicts (
		id INTEGER PRIMARY KEY AUTOINCREMENT, original_id INTEGER NOT NULL, workspace_id TEXT NOT NULL,
		job_id TEXT NOT NULL, version_id TEXT NOT NULL, decision TEXT NOT NULL, note TEXT NOT NULL DEFAULT '',
		params_hash TEXT NOT NULL, result_hash TEXT NOT NULL DEFAULT '', decided_by TEXT NOT NULL,
		decided_at TEXT NOT NULL, reason TEXT NOT NULL, quarantined_at TEXT NOT NULL)`); err != nil {
		return err
	}
	// Find duplicate groups first (read before taking write tx).
	type grp struct {
		job         string
		n, distinct int
	}
	var groups []grp
	rows, err := db.QueryContext(ctx, `SELECT job_id, COUNT(*), COUNT(DISTINCT decision) FROM platform_approvals GROUP BY job_id HAVING COUNT(*) > 1`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var g grp
		if err := rows.Scan(&g.job, &g.n, &g.distinct); err != nil {
			rows.Close()
			return err
		}
		groups = append(groups, g)
	}
	rows.Close()
	if len(groups) > 0 {
		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		quarantined := 0
		for _, g := range groups {
			arows, e := tx.QueryContext(ctx, `SELECT id,workspace_id,job_id,version_id,decision,note,params_hash,result_hash,decided_by,decided_at FROM platform_approvals WHERE job_id=? ORDER BY id`, g.job)
			if e != nil {
				tx.Rollback()
				return e
			}
			var all []approvalConflictMove
			for arows.Next() {
				var a approvalConflictMove
				if e := arows.Scan(&a.id, &a.workspace, &a.job, &a.version, &a.decision, &a.note, &a.paramsHash, &a.resultHash, &a.by, &a.at); e != nil {
					arows.Close()
					tx.Rollback()
					return e
				}
				all = append(all, a)
			}
			arows.Close()
			keep := int64(-1)
			if g.distinct == 1 {
				// identical duplicate replays: retain the earliest, move the rest
				for i := 1; i < len(all); i++ {
					if e := insertApprovalConflict(ctx, tx, all[i], "duplicate_identical_approval_quarantined", fmt.Sprintf("group count=%d distinct=1", g.n)); e != nil {
						tx.Rollback()
						return e
					}
					quarantined++
				}
				// delete only rows beyond the earliest
				for i := 1; i < len(all); i++ {
					if _, e := tx.ExecContext(ctx, `DELETE FROM platform_approvals WHERE id=?`, all[i].id); e != nil {
						tx.Rollback()
						return e
					}
				}
				_ = keep
			} else {
				for _, a := range all {
					if e := insertApprovalConflict(ctx, tx, a, "conflicting_approvals_quarantined", fmt.Sprintf("group count=%d distinct_decisions=%d", g.n, g.distinct)); e != nil {
						tx.Rollback()
						return e
					}
					quarantined++
				}
				if _, e := tx.ExecContext(ctx, `DELETE FROM platform_approvals WHERE job_id=?`, g.job); e != nil {
					tx.Rollback()
					return e
				}
			}
		}
		if _, e := tx.ExecContext(ctx, `INSERT OR REPLACE INTO platform_meta(key,value) VALUES('migration_approval_conflicts',?)`, fmt.Sprintf(`{"quarantined":%d,"groups":%d}`, quarantined, len(groups))); e != nil {
			tx.Rollback()
			return e
		}
		if e := tx.Commit(); e != nil {
			return e
		}
	}
	// Unique per job: one logical decision cannot coexist with another.
	if _, err := db.ExecContext(ctx, `CREATE UNIQUE INDEX IF NOT EXISTS uq_approvals_job ON platform_approvals(job_id)`); err != nil {
		return fmt.Errorf("create approval unique index: %w", err)
	}
	// A resume request has exactly one logical consumer per pending thread.
	if _, err := db.ExecContext(ctx, `CREATE UNIQUE INDEX IF NOT EXISTS uq_resume_of_job ON platform_jobs(resume_of_job_id) WHERE resume_of_job_id <> ''`); err != nil {
		return fmt.Errorf("create resume unique index: %w", err)
	}
	return nil
}

func insertApprovalConflict(ctx context.Context, tx *sql.Tx, a approvalConflictMove, reason, detail string) error {
	reason = reason + ":" + detail
	_, err := tx.ExecContext(ctx, `INSERT INTO platform_approval_conflicts(original_id,workspace_id,job_id,version_id,decision,note,params_hash,result_hash,decided_by,decided_at,reason,quarantined_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`, a.id, a.workspace, a.job, a.version, a.decision, a.note, a.paramsHash, a.resultHash, a.by, a.at, reason, nowStamp())
	return err
}

// approvalMigrationSummary returns a stable diagnostics object for health/test.
func (p *Platform) approvalMigrationSummary(ctx context.Context) map[string]any {
	out := map[string]any{}
	var v string
	if err := p.DB.QueryRowContext(ctx, `SELECT value FROM platform_meta WHERE key='migration_approval_conflicts'`).Scan(&v); err == nil {
		_ = json.Unmarshal([]byte(v), &out)
	}
	var n int
	if err := p.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM platform_approval_conflicts`).Scan(&n); err == nil {
		out["conflict_rows_total"] = n
	}
	return out
}

var _ = sort.Strings
var _ = json.Valid
