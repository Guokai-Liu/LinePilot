package linepilot

import (
	"context"
	"time"
)

// cancelDescendants cancels queued/running children of a terminal or cancelled
// parent. It follows parent_job_id recursively and records events; already
// terminal jobs are never rewritten. Running children are asked to cancel via
// their context; queued ones become cancelled immediately.
func (p *Platform) cancelDescendants(ctx context.Context, rootID, reason string) int {
	count := 0
	queue := []string{rootID}
	seen := map[string]bool{rootID: true}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		rows, err := p.DB.QueryContext(ctx, `SELECT id,state,workspace_id,generation FROM platform_jobs WHERE parent_job_id=? AND state IN ('queued','running') ORDER BY created_at,rowid`, cur)
		if err != nil {
			return count
		}
		type child struct {
			id, state, ws string
			gen           int64
		}
		var kids []child
		for rows.Next() {
			var c child
			if rows.Scan(&c.id, &c.state, &c.ws, &c.gen) == nil {
				kids = append(kids, c)
			}
		}
		rows.Close()
		for _, c := range kids {
			if seen[c.id] {
				continue
			}
			seen[c.id] = true
			queue = append(queue, c.id)
			if c.state == "queued" {
				res, e := p.DB.ExecContext(ctx, `UPDATE platform_jobs SET state='cancelled',cancel_requested=1,finished_at=?,error_code=?,error_message=? WHERE id=? AND state='queued'`, nowStamp(), "parent_cancelled", "父任务已结束/取消，未执行的子任务不再运行", c.id)
				if e == nil {
					if n, _ := res.RowsAffected(); n > 0 {
						count++
						p.appendEventDB(ctx, c.ws, c.id, "job.cancelled", "父任务结束，排队子任务已取消", map[string]any{"parent_id": cur, "reason": reason, "generation": c.gen})
					}
				}
			} else {
				_, _ = p.DB.ExecContext(ctx, `UPDATE platform_jobs SET cancel_requested=1 WHERE id=? AND state='running'`, c.id)
				p.mu.Lock()
				cf := p.jobCancels[c.id]
				p.mu.Unlock()
				if cf != nil {
					cf()
				}
				p.appendEventDB(ctx, c.ws, c.id, "job.cancel_requested", "父任务结束，已请求取消运行中的子任务", map[string]any{"parent_id": cur, "reason": reason, "generation": c.gen})
				count++
			}
		}
	}
	return count
}

func (p *Platform) childIDs(ctx context.Context, parentID string) []string {
	rows, err := p.DB.QueryContext(ctx, `SELECT id FROM platform_jobs WHERE parent_job_id=? ORDER BY created_at,rowid`, parentID)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			out = append(out, id)
		}
	}
	return out
}

var _ = time.Now
