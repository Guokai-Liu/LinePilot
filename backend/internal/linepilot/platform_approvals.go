package linepilot

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
)

func approvalByJob(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, jobID string) (*Approval, error) {
	var a Approval
	err := q.QueryRowContext(ctx, `SELECT id,workspace_id,job_id,version_id,decision,note,params_hash,result_hash,decided_by,decided_at FROM platform_approvals WHERE job_id=?`, jobID).Scan(&a.ID, &a.WorkspaceID, &a.JobID, &a.VersionID, &a.Decision, &a.Note, &a.ParamsHash, &a.ResultHash, &a.DecidedBy, &a.DecidedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &a, nil
}

func fallbackString(s, d string) string {
	if strings.TrimSpace(s) == "" {
		return d
	}
	return s
}

// checkApprovableReport enforces the approval contract: one complete,
// successful, scope-matching report for the exact job/version/result. It
// rejects needs_input, failed/partial/insufficient_evidence reports and any
// scope mismatch (which is the symptom of an unsafe resume).
func (p *Platform) checkApprovableReport(ctx context.Context, j *PlatformJob) error {
	if j.Kind != "agent_decision" {
		return E(409, "job_not_approvable", "只有完整的决策报告可以审批；当前任务类型："+j.Kind)
	}
	if j.State != "succeeded" || j.CancelRequested {
		return E(409, "job_not_approvable", "只有成功完成且未取消的任务可以审批；当前状态："+j.State)
	}
	if j.ResultHash == "" {
		return E(409, "job_not_approvable", "任务缺少结果摘要，不能审批")
	}
	var raw string
	if err := p.DB.QueryRowContext(ctx, `SELECT result_json FROM platform_jobs WHERE id=?`, j.ID).Scan(&raw); err != nil {
		return err
	}
	if platformHash(json.RawMessage(raw)) != j.ResultHash {
		return E(409, "result_hash_mismatch", "存储结果与 result_hash 摘要不一致，不能审批")
	}
	var res map[string]any
	if err := json.Unmarshal([]byte(raw), &res); err != nil {
		return E(409, "job_not_approvable", "报告结果不是有效 JSON")
	}
	status := asString(res["status"])
	if status != "ok" {
		return E(409, "report_not_approvable", "只有完整报告（status=ok）可以审批；当前报告状态："+fallbackString(status, "missing"))
	}
	rep, _ := res["report"].(map[string]any)
	if rep == nil || asString(rep["summary"]) == "" {
		return E(409, "report_not_approvable", "报告缺少完整摘要，不能审批")
	}
	if b, _ := res["review_required"].(bool); b {
		return E(409, "report_not_approvable", "报告标记为需人工复核（不确定），不能作为完整结论批准")
	}
	if b, _ := rep["review_required"].(bool); b {
		return E(409, "report_not_approvable", "报告标记为需人工复核（不确定），不能作为完整结论批准")
	}
	if rs := asString(rep["status"]); rs != "ok" {
		return E(409, "report_not_approvable", "报告未达到完整状态："+fallbackString(rs, "missing"))
	}
	scope, _ := rep["scope"].(map[string]any)
	if scope == nil || asString(scope["workspace_id"]) != j.WorkspaceID || asString(scope["version_id"]) != j.VersionID {
		return E(409, "report_scope_mismatch", "报告 scope 与任务的工作区/版本不一致，不能审批")
	}
	return nil
}

// ApproveJob runs approval in one BEGIN IMMEDIATE transaction; the unique
// (job_id) index is the final authority against concurrent opposite decisions.
func (p *Platform) ApproveJob(ctx context.Context, actorID, jobID, decision, note, paramsHash, resultHash string) (*Approval, bool, error) {
	decision = strings.ToLower(strings.TrimSpace(decision))
	if decision != "approved" && decision != "rejected" {
		return nil, false, E(400, "bad_decision", "decision 只能是 approved 或 rejected")
	}
	j, err := p.GetPlatformJob(ctx, jobID)
	if err != nil {
		return nil, false, err
	}
	if err := p.checkApprovableReport(ctx, j); err != nil {
		return nil, false, err
	}
	ph := platformHash(json.RawMessage(j.ParamsJSON))
	if paramsHash != "" && paramsHash != ph {
		return nil, false, E(409, "stale_params", "提交的 params_hash 与任务当前参数不一致，请重新确认")
	}
	if resultHash != "" && resultHash != j.ResultHash {
		return nil, false, E(409, "stale_result", "提交的 result_hash 与任务当前结果不一致，请重新确认")
	}
	tx, err := p.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, false, err
	}
	defer tx.Rollback()
	existing, err := approvalByJob(ctx, tx, j.ID)
	if err != nil {
		return nil, false, err
	}
	if existing != nil {
		if existing.Decision == decision && existing.ParamsHash == ph && existing.ResultHash == j.ResultHash {
			_ = tx.Rollback()
			return existing, true, nil
		}
		return nil, false, E(409, "approval_conflict", "该任务已有不同审批结论；请生成新的任务版本再提交")
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO platform_approvals(workspace_id,job_id,version_id,decision,note,params_hash,result_hash,decided_by,decided_at) VALUES(?,?,?,?,?,?,?,?,?)`, j.WorkspaceID, j.ID, j.VersionID, decision, note, ph, j.ResultHash, actorID, nowStamp())
	if err != nil {
		// Another concurrent request may have won the UNIQUE(job_id) race. Read
		// its committed row without rewriting history; same request replays,
		// opposite decision conflicts.
		_ = tx.Rollback()
		again, e2 := approvalByJob(ctx, p.DB, j.ID)
		if e2 == nil && again != nil {
			if again.Decision == decision && again.ParamsHash == ph && again.ResultHash == j.ResultHash {
				return again, true, nil
			}
			return nil, false, E(409, "approval_conflict", "该任务已有不同审批结论；请生成新的任务版本再提交")
		}
		if strings.Contains(strings.ToLower(err.Error()), "unique") {
			return nil, false, E(409, "approval_conflict", "该任务已有审批记录；不能覆盖历史决定")
		}
		return nil, false, err
	}
	id, _ := res.LastInsertId()
	a := Approval{ID: id, WorkspaceID: j.WorkspaceID, JobID: j.ID, VersionID: j.VersionID, Decision: decision, Note: note, ParamsHash: ph, ResultHash: j.ResultHash, DecidedBy: actorID, DecidedAt: nowStamp()}
	if _, e := tx.ExecContext(ctx, `INSERT INTO platform_events(workspace_id,job_id,kind,message,data_json,at) VALUES(?,?,?,?,?,?)`, j.WorkspaceID, j.ID, "job.approval_recorded", "审批记录："+decision, mustJSON(map[string]any{"approval_id": id, "decision": decision, "decided_by": actorID, "params_hash": ph, "result_hash": j.ResultHash}), nowStamp()); e != nil {
		return nil, false, e
	}
	if err := tx.Commit(); err != nil {
		return nil, false, err
	}
	return &a, false, nil
}
