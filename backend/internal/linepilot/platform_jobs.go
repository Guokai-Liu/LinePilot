package linepilot

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"
)

type JobError struct {
	Code      string
	Message   string
	Retryable bool
}

func (e *JobError) Error() string { return e.Message }
func jobErr(code, msg string, retry bool) *JobError {
	return &JobError{Code: code, Message: msg, Retryable: retry}
}

type PlatformJobDetail struct {
	PlatformJob
	Attempts  []JobAttemptView `json:"attempts"`
	Events    []PlatformEvent  `json:"events"`
	Params    map[string]any   `json:"params,omitempty"`
	Approvals []Approval       `json:"approvals,omitempty"`
	Children  []PlatformJob    `json:"children,omitempty"`
}

type jobRow struct {
	ID, WorkspaceID, VersionID, Kind, ParamsJSON, RequestHash, IdempotencyKey, State, LeaseOwner, LeaseExpiresAt, ParentJobID, CreatedAt, CreatedBy, StartedAt, FinishedAt, ErrorCode, ErrorMessage, ResultJSON, ResultHash string
	Progress, Attempt, MaxAttempts, Generation, CancelRequested, TimeoutSec                                                                                                                                                 int64
}

func (r jobRow) view() PlatformJob {
	return PlatformJob{ID: r.ID, WorkspaceID: r.WorkspaceID, VersionID: r.VersionID, Kind: r.Kind, ParamsJSON: r.ParamsJSON, State: r.State, Progress: int(r.Progress), Attempt: int(r.Attempt), MaxAttempts: int(r.MaxAttempts), Generation: int(r.Generation), LeaseOwner: r.LeaseOwner, LeaseExpiresAt: r.LeaseExpiresAt, ParentJobID: r.ParentJobID, CreatedAt: r.CreatedAt, CreatedBy: r.CreatedBy, StartedAt: r.StartedAt, FinishedAt: r.FinishedAt, ErrorCode: r.ErrorCode, ErrorMessage: r.ErrorMessage, ResultHash: r.ResultHash, CancelRequested: r.CancelRequested != 0, TimeoutSec: int(r.TimeoutSec), RequestHash: r.RequestHash, IdempotencyKey: r.IdempotencyKey}
}

func (p *Platform) appendEvent(ctx context.Context, q interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}, workspaceID, jobID, kind, message string, data any) {
	_, _ = q.ExecContext(ctx, `INSERT INTO platform_events(workspace_id,job_id,kind,message,data_json,at) VALUES(?,?,?,?,?,?)`, workspaceID, jobID, kind, message, mustJSON(data), nowStamp())
}
func (p *Platform) appendEventDB(ctx context.Context, workspaceID, jobID, kind, message string, data any) {
	p.appendEvent(ctx, p.DB, workspaceID, jobID, kind, message, data)
}

func normalizeJobParams(params map[string]any) (string, string, error) {
	if params == nil {
		params = map[string]any{}
	}
	raw, err := json.Marshal(params)
	if err != nil {
		return "", "", err
	}
	return string(raw), platformHash(params), nil
}

func jobTimeout(kind string, requested int) int {
	if requested > 0 {
		return requested
	}
	switch kind {
	case "risk_sales", "risk_manufacturing", "agent_decision":
		return 120
	case "simulate_manufacturing", "compare_manufacturing":
		return 60
	default:
		return 30
	}
}

// CreatePlatformJob persists a job. A request digest covers workspace,
// version/content hash, kind, actor/role/permission domain, params and the
// algorithm version, so an idempotency key or optional result reuse can never
// return a result computed for another version, kind or operator. resume
// requests are bound to the original operator/workspace/version/question and
// validated against the pending interrupt fields.
func (p *Platform) CreatePlatformJob(ctx context.Context, actorID, actorRole, workspaceID, versionID, kind, idemKey string, params map[string]any, timeout int, reuse bool, parentJobID string) (*PlatformJob, bool, error) {
	if params == nil {
		params = map[string]any{}
	}
	if _, err := p.GetWorkspace(ctx, workspaceID); err != nil {
		return nil, false, err
	}
	var contentHash, algoVersion string
	if versionID != "" {
		var ws string
		err := p.DB.QueryRowContext(ctx, `SELECT workspace_id,content_hash,algorithm_version FROM workspace_versions WHERE id=?`, versionID).Scan(&ws, &contentHash, &algoVersion)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, false, E(404, "version_not_found", "数据版本不存在")
		}
		if err != nil {
			return nil, false, err
		}
		if ws != workspaceID {
			return nil, false, E(409, "version_workspace_mismatch", "版本不属于该工作区")
		}
	}
	resumeThread := ""
	if kind == "agent_decision" {
		_, hasResume := params["resume_answer"]
		if hasResume {
			parent, _, e := p.validateResumeRequest(ctx, actorID, workspaceID, versionID, kind, params)
			if e != nil {
				return nil, false, e
			}
			resumeThread = parent.ID
			if parentJobID != "" && parentJobID != resumeThread {
				return nil, false, E(400, "resume_parent_invalid", "thread_id 与 parent_job_id 不一致")
			}
			parentJobID = resumeThread
		} else if asString(params["thread_id"]) != "" {
			return nil, false, E(400, "resume_context_required", "thread_id 只能与 resume_answer 一起提交")
		}
	} else if parentJobID != "" {
		if _, e := p.validateChildParent(ctx, parentJobID, workspaceID, versionID); e != nil {
			return nil, false, e
		}
	}
	paramsJSON, _, err := normalizeJobParams(params)
	if err != nil {
		return nil, false, err
	}
	permList := permissionsFor(&User{Role: actorRole})
	reqDomain := map[string]any{
		"schema": "linepilot-job-request-v2", "workspace_id": workspaceID, "version_id": versionID,
		"content_hash": contentHash, "kind": kind, "params": params,
		"actor_id": actorID, "actor_role": actorRole, "permission_domain": permList,
		"algorithm_version": algoVersion, "parent_job_id": parentJobID,
		"reuse_policy": func() string {
			if kind == "agent_decision" {
				return "no-reuse"
			}
			return "explicit"
		}(),
	}
	reqHash := platformHash(reqDomain)
	if idemKey != "" {
		var id, rh string
		err := p.DB.QueryRowContext(ctx, `SELECT id,request_hash FROM platform_jobs WHERE workspace_id=? AND idempotency_key=?`, workspaceID, idemKey).Scan(&id, &rh)
		if err == nil {
			if rh != reqHash {
				return nil, false, E(409, "idempotency_conflict", "同一幂等键对应了不同输入（版本/类型/操作者/参数/算法/权限域）；请换一个键或核对请求")
			}
			j, e := p.GetPlatformJob(ctx, id)
			return j, true, e
		} else if !errors.Is(err, sql.ErrNoRows) {
			return nil, false, err
		}
	}
	if reuse && kind != "agent_decision" {
		var id string
		err := p.DB.QueryRowContext(ctx, `SELECT id FROM platform_jobs WHERE workspace_id=? AND request_hash=? AND state='succeeded' ORDER BY finished_at DESC, rowid DESC LIMIT 1`, workspaceID, reqHash).Scan(&id)
		if err == nil {
			j, e := p.GetPlatformJob(ctx, id)
			return j, true, e
		}
	}
	// A pending clarification has one logical consumer. Different idempotency
	// keys for the same answer replay the same job; a different answer is 409.
	if resumeThread != "" {
		var eid, erhash string
		err := p.DB.QueryRowContext(ctx, `SELECT id,request_hash FROM platform_jobs WHERE resume_of_job_id=? ORDER BY created_at,rowid LIMIT 1`, resumeThread).Scan(&eid, &erhash)
		if err == nil {
			if erhash != reqHash {
				return nil, false, E(409, "thread_already_resumed", "该待确认状态已被另一个回答消费；请新建问题而不是覆盖历史")
			}
			ej, e := p.GetPlatformJob(ctx, eid)
			return ej, true, e
		} else if !errors.Is(err, sql.ErrNoRows) {
			return nil, false, err
		}
	}
	timeoutSec := jobTimeout(kind, timeout)
	// Tool child jobs inherit the parent's remaining deadline (never extend it).
	if resumeThread == "" && parentJobID != "" {
		pj, e := p.GetPlatformJob(ctx, parentJobID)
		if e != nil {
			return nil, false, e
		}
		if pj.StartedAt != "" {
			if st, e2 := time.Parse(time.RFC3339Nano, pj.StartedAt); e2 == nil {
				deadline := st.Add(time.Duration(pj.TimeoutSec) * time.Second)
				rem := int(time.Until(deadline).Seconds())
				if rem <= 0 {
					return nil, false, E(409, "parent_deadline_passed", "父任务期限已到，不能创建子任务")
				}
				if rem < timeoutSec {
					timeoutSec = rem
				}
			}
		}
	}
	if timeoutSec < 1 {
		timeoutSec = 1
	}
	id, err := newPlatformID("JOB")
	if err != nil {
		return nil, false, err
	}
	now := nowStamp()
	resumeOf := ""
	if resumeThread != "" {
		resumeOf = resumeThread
	}
	maxAttempts := jobMaxAttempts(kind)
	if parentJobID != "" {
		// Tool child jobs must not multiply timeout work after a parent deadline.
		maxAttempts = 1
	}
	_, err = p.DB.ExecContext(ctx, `INSERT INTO platform_jobs(id,workspace_id,version_id,kind,params_json,request_hash,idempotency_key,state,progress,attempt,max_attempts,generation,created_at,created_by,timeout_sec,parent_job_id,resume_of_job_id) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, id, workspaceID, versionID, kind, paramsJSON, reqHash, idemKey, "queued", 0, 0, maxAttempts, 0, now, actorID, timeoutSec, parentJobID, resumeOf)
	if err != nil {
		low := strings.ToLower(err.Error())
		if strings.Contains(low, "unique") {
			if resumeThread != "" {
				var eid, erhash string
				if e := p.DB.QueryRowContext(ctx, `SELECT id,request_hash FROM platform_jobs WHERE resume_of_job_id=? LIMIT 1`, resumeThread).Scan(&eid, &erhash); e == nil {
					if erhash != reqHash {
						return nil, false, E(409, "thread_already_resumed", "该待确认状态已被另一个回答消费；请新建问题而不是覆盖历史")
					}
					ej, e2 := p.GetPlatformJob(ctx, eid)
					return ej, true, e2
				}
			}
			if idemKey != "" {
				var eid, erhash string
				if e := p.DB.QueryRowContext(ctx, `SELECT id,request_hash FROM platform_jobs WHERE workspace_id=? AND idempotency_key=?`, workspaceID, idemKey).Scan(&eid, &erhash); e == nil {
					if erhash != reqHash {
						return nil, false, E(409, "idempotency_conflict", "同一幂等键对应了不同输入（版本/类型/操作者/参数/算法/权限域）")
					}
					ej, e2 := p.GetPlatformJob(ctx, eid)
					return ej, true, e2
				}
			}
		}
		return nil, false, err
	}
	p.appendEventDB(ctx, workspaceID, id, "job.queued", "任务已受理："+kind, map[string]any{"kind": kind, "version_id": versionID, "idempotency_key": idemKey, "parent_job_id": parentJobID, "resume_of_job_id": resumeOf, "timeout_sec": timeoutSec})
	p.wakeWorker()
	j, err := p.GetPlatformJob(ctx, id)
	return j, false, err
}

func (p *Platform) scanJob(sc interface{ Scan(...any) error }) (*PlatformJob, error) {
	var r jobRow
	err := sc.Scan(&r.ID, &r.WorkspaceID, &r.VersionID, &r.Kind, &r.ParamsJSON, &r.RequestHash, &r.IdempotencyKey, &r.State, &r.Progress, &r.Attempt, &r.MaxAttempts, &r.Generation, &r.LeaseOwner, &r.LeaseExpiresAt, &r.ParentJobID, &r.CreatedAt, &r.CreatedBy, &r.StartedAt, &r.FinishedAt, &r.ErrorCode, &r.ErrorMessage, &r.ResultJSON, &r.ResultHash, &r.CancelRequested, &r.TimeoutSec)
	if err != nil {
		return nil, err
	}
	v := r.view()
	if r.ResultJSON != "" && r.ResultJSON != "null" {
		_ = json.Unmarshal([]byte(r.ResultJSON), &v.Result)
	}
	return &v, nil
}

const jobColumns = `id,workspace_id,version_id,kind,params_json,request_hash,idempotency_key,state,progress,attempt,max_attempts,generation,lease_owner,lease_expires_at,parent_job_id,created_at,created_by,started_at,finished_at,error_code,error_message,result_json,result_hash,cancel_requested,timeout_sec`

func (p *Platform) GetPlatformJob(ctx context.Context, id string) (*PlatformJob, error) {
	row := p.DB.QueryRowContext(ctx, `SELECT `+jobColumns+` FROM platform_jobs WHERE id=?`, id)
	j, err := p.scanJob(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, E(404, "job_not_found", "任务不存在："+id)
	}
	return j, err
}
func (p *Platform) GetPlatformJobDetail(ctx context.Context, id string) (*PlatformJobDetail, error) {
	j, err := p.GetPlatformJob(ctx, id)
	if err != nil {
		return nil, err
	}
	d := &PlatformJobDetail{PlatformJob: *j}
	_ = json.Unmarshal([]byte(j.ParamsJSON), &d.Params)
	rows, err := p.DB.QueryContext(ctx, `SELECT id,attempt_no,worker_id,generation,state,started_at,finished_at,error,queue_wait_ms FROM job_attempts WHERE job_id=? ORDER BY id`, id)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var a JobAttemptView
		_ = rows.Scan(&a.ID, &a.AttemptNo, &a.WorkerID, &a.Generation, &a.State, &a.StartedAt, &a.FinishedAt, &a.Error, &a.QueueWaitMS)
		d.Attempts = append(d.Attempts, a)
	}
	rows.Close()
	evs, err := p.ListPlatformEvents(ctx, j.WorkspaceID, 0, 200, id)
	if err == nil {
		d.Events = evs
	}
	arows, aerr := p.DB.QueryContext(ctx, `SELECT id,workspace_id,job_id,version_id,decision,note,params_hash,result_hash,decided_by,decided_at FROM platform_approvals WHERE job_id=? ORDER BY id`, id)
	if aerr == nil {
		defer arows.Close()
		for arows.Next() {
			var a Approval
			if e := arows.Scan(&a.ID, &a.WorkspaceID, &a.JobID, &a.VersionID, &a.Decision, &a.Note, &a.ParamsHash, &a.ResultHash, &a.DecidedBy, &a.DecidedAt); e == nil {
				d.Approvals = append(d.Approvals, a)
			}
		}
	}
	if len(d.Attempts) > 0 {
		d.QueueWaitMS = d.Attempts[0].QueueWaitMS
	}
	if d.StartedAt != "" && d.FinishedAt != "" {
		if st, e1 := time.Parse(time.RFC3339Nano, d.StartedAt); e1 == nil {
			if en, e2 := time.Parse(time.RFC3339Nano, d.FinishedAt); e2 == nil && en.After(st) {
				d.RunMS = en.Sub(st).Milliseconds()
			}
		}
	}
	crows, cerr := p.DB.QueryContext(ctx, `SELECT `+jobColumns+` FROM platform_jobs WHERE parent_job_id=? ORDER BY created_at,rowid`, id)
	if cerr == nil {
		for crows.Next() {
			if cj, e := p.scanJob(crows); e == nil {
				d.Children = append(d.Children, *cj)
			}
		}
		crows.Close()
	}
	return d, nil
}
func (p *Platform) ListPlatformJobs(ctx context.Context, workspaceID string, limit int) ([]PlatformJob, error) {
	if limit <= 0 || limit > 200 {
		limit = 100
	}
	q := `SELECT ` + jobColumns + ` FROM platform_jobs WHERE (?='' OR workspace_id=?) ORDER BY CASE state WHEN 'running' THEN 0 WHEN 'queued' THEN 1 ELSE 2 END, created_at DESC, rowid DESC LIMIT ?`
	rows, err := p.DB.QueryContext(ctx, q, workspaceID, workspaceID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PlatformJob{}
	for rows.Next() {
		j, e := p.scanJob(rows)
		if e != nil {
			return nil, e
		}
		out = append(out, *j)
	}
	return out, rows.Err()
}

func (p *Platform) ListPlatformEvents(ctx context.Context, workspaceID string, after int64, limit int, jobID string) ([]PlatformEvent, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	rows, err := p.DB.QueryContext(ctx, `SELECT seq,workspace_id,job_id,kind,message,data_json,at FROM platform_events WHERE workspace_id=? AND seq>? AND (?='' OR job_id=?) ORDER BY seq LIMIT ?`, workspaceID, after, jobID, jobID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PlatformEvent{}
	for rows.Next() {
		var e PlatformEvent
		var data string
		if err := rows.Scan(&e.Seq, &e.WorkspaceID, &e.JobID, &e.Kind, &e.Message, &data, &e.At); err != nil {
			return nil, err
		}
		e.DataJSON = data
		out = append(out, e)
	}
	return out, rows.Err()
}

func (p *Platform) CancelPlatformJob(ctx context.Context, actorID, id string) (*PlatformJob, error) {
	var state string
	var generation int64
	err := p.DB.QueryRowContext(ctx, `SELECT state,generation FROM platform_jobs WHERE id=?`, id).Scan(&state, &generation)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, E(404, "job_not_found", "任务不存在")
	}
	if err != nil {
		return nil, err
	}
	switch state {
	case "queued":
		res, err := p.DB.ExecContext(ctx, `UPDATE platform_jobs SET state='cancelled',finished_at=?,cancel_requested=1,error_code='cancelled',error_message='用户取消（排队中）' WHERE id=? AND state='queued'`, nowStamp(), id)
		if err != nil {
			return nil, err
		}
		n, _ := res.RowsAffected()
		if n == 0 {
			return nil, E(409, "job_state_conflict", "任务状态已变化，请刷新")
		}
		p.appendEventDB(ctx, "", id, "job.cancelled", "任务在排队阶段被取消", map[string]any{"actor": actorID})
		p.cancelDescendants(ctx, id, "parent_cancelled")
	case "running":
		// A cancellable context is registered by the worker. Set the flag first
		// so an old worker racing with the cancel cannot commit a late success.
		if _, err := p.DB.ExecContext(ctx, `UPDATE platform_jobs SET cancel_requested=1 WHERE id=? AND state='running'`, id); err != nil {
			return nil, err
		}
		p.mu.Lock()
		c := p.jobCancels[id]
		p.mu.Unlock()
		if c != nil {
			c()
		}
		p.appendEventDB(ctx, "", id, "job.cancel_requested", "已请求取消运行中的任务", map[string]any{"actor": actorID})
		p.cancelDescendants(ctx, id, "parent_cancelled")
	case "succeeded", "failed", "cancelled", "interrupted":
		return nil, E(409, "job_already_terminal", "任务已结束，不能取消")
	default:
		return nil, E(409, "job_state_conflict", "任务当前状态不能取消："+state)
	}
	return p.GetPlatformJob(ctx, id)
}

func (p *Platform) recoverJobs(ctx context.Context) error {
	rows, err := p.DB.QueryContext(ctx, `SELECT id,workspace_id,attempt,max_attempts FROM platform_jobs WHERE state='running'`)
	if err != nil {
		return err
	}
	type r struct {
		id, ws       string
		attempt, max int
	}
	var list []r
	for rows.Next() {
		var x r
		_ = rows.Scan(&x.id, &x.ws, &x.attempt, &x.max)
		list = append(list, x)
	}
	rows.Close()
	for _, x := range list {
		if x.attempt >= x.max {
			_, _ = p.DB.ExecContext(ctx, `UPDATE platform_jobs SET state='failed',finished_at=?,error_code='recovered_exhausted',error_message='进程中断且重试预算已用完' WHERE id=? AND state='running'`, nowStamp(), x.id)
			continue
		}
		_, _ = p.DB.ExecContext(ctx, `UPDATE platform_jobs SET state='queued',lease_owner='',lease_expires_at='',started_at='',progress=0,error_code='recovered_after_restart',error_message='进程中断，任务已重新入队' WHERE id=? AND state='running'`, x.id)
		_, _ = p.DB.ExecContext(ctx, `UPDATE job_attempts SET state='interrupted',finished_at=? WHERE job_id=? AND state='running'`, nowStamp(), x.id)
		p.appendEventDB(ctx, x.ws, x.id, "job.recovered", "重启后发现旧租约，重新入队", map[string]any{"attempt": x.attempt, "max_attempts": x.max})
	}
	return nil
}

func (p *Platform) claimNext(ctx context.Context, worker string, agent bool) (*PlatformJob, error) {
	tx, err := p.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var id string
	kindFilter := "kind<>'agent_decision'"
	if agent {
		kindFilter = "kind='agent_decision'"
	}
	err = tx.QueryRowContext(ctx, `SELECT id FROM platform_jobs WHERE state='queued' AND cancel_requested=0 AND `+kindFilter+` ORDER BY created_at,rowid LIMIT 1`).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var attempt, generation, timeout int64
	var created string
	var ws string
	if err := tx.QueryRowContext(ctx, `SELECT attempt,generation,timeout_sec,created_at,workspace_id FROM platform_jobs WHERE id=?`, id).Scan(&attempt, &generation, &timeout, &created, &ws); err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	gen := generation + 1
	newAttempt := attempt + 1
	res, err := tx.ExecContext(ctx, `UPDATE platform_jobs SET state='running',attempt=?,generation=?,lease_owner=?,lease_expires_at=?,started_at=?,finished_at='',error_code='',error_message='',progress=0 WHERE id=? AND state='queued' AND generation=?`, newAttempt, gen, worker, now.Add(time.Duration(timeout+30)*time.Second).Format(time.RFC3339), now.Format(time.RFC3339Nano), id, generation)
	if err != nil {
		return nil, err
	}
	n, _ := res.RowsAffected()
	if n != 1 {
		return nil, nil
	}
	qwait := int64(0)
	if t, err := time.Parse(time.RFC3339Nano, created); err == nil {
		qwait = now.Sub(t).Milliseconds()
		if qwait < 0 {
			qwait = 0
		}
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO job_attempts(job_id,attempt_no,worker_id,generation,state,started_at,queue_wait_ms) VALUES(?,?,?,?,?,?,?)`, id, newAttempt, worker, gen, "running", now.Format(time.RFC3339Nano), qwait); err != nil {
		return nil, err
	}
	p.appendEvent(ctx, tx, ws, id, "job.started", fmt.Sprintf("第 %d 次尝试开始", newAttempt), map[string]any{"worker": worker, "attempt": newAttempt, "generation": gen})
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return p.GetPlatformJob(ctx, id)
}

func (p *Platform) workerLoop(no int, agent bool) {
	defer p.wg.Done()
	worker := fmt.Sprintf("go-worker-%d-%d", os.Getpid(), no)
	if agent {
		worker = fmt.Sprintf("go-agent-%d-%d", os.Getpid(), no)
	}
	for {
		select {
		case <-p.ctx.Done():
			return
		default:
		}
		j, err := p.claimNext(p.ctx, worker, agent)
		if err != nil {
			time.Sleep(500 * time.Millisecond)
			continue
		}
		if j == nil {
			var wake <-chan struct{} = p.wake
			if agent {
				wake = p.agentWake
			}
			select {
			case <-p.ctx.Done():
				return
			case <-wake:
			case <-time.After(250 * time.Millisecond):
			}
			continue
		}
		p.runClaimedJob(j)
	}
}

func (p *Platform) runClaimedJob(j *PlatformJob) {
	ctx, cancel := context.WithTimeout(p.ctx, time.Duration(j.TimeoutSec)*time.Second)
	p.mu.Lock()
	p.jobCancels[j.ID] = cancel
	p.mu.Unlock()
	defer func() { p.mu.Lock(); delete(p.jobCancels, j.ID); p.mu.Unlock(); cancel() }()
	stopHeartbeat := make(chan struct{})
	go func() {
		t := time.NewTicker(2 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-stopHeartbeat:
				return
			case <-ctx.Done():
				return
			case <-t.C:
				_, _ = p.DB.ExecContext(p.ctx, `UPDATE platform_jobs SET lease_expires_at=? WHERE id=? AND generation=? AND state='running'`, time.Now().UTC().Add(60*time.Second).Format(time.RFC3339), j.ID, j.Generation)
			}
		}
	}()
	defer close(stopHeartbeat)
	result, jerr := p.computePlatformJob(ctx, j)
	if errors.Is(ctx.Err(), context.Canceled) {
		p.finishCancelled(j)
		return
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		p.finishFailed(j, true, "timeout", "任务超过 "+fmt.Sprint(j.TimeoutSec)+" 秒预算；未完成部分不写入结果", false)
		return
	}
	if jerr != nil {
		p.finishFailed(j, jerr.Retryable, jerr.Code, jerr.Message, false)
		return
	}
	raw, err := json.Marshal(result)
	if err != nil {
		p.finishFailed(j, false, "result_encode", "结果序列化失败", false)
		return
	}
	now := nowStamp()
	hash := platformHash(result)
	tx, err := p.DB.BeginTx(p.ctx, nil)
	if err != nil {
		return
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(p.ctx, `UPDATE platform_jobs SET state='succeeded',progress=100,result_json=?,result_hash=?,finished_at=?,lease_owner='',lease_expires_at='' WHERE id=? AND generation=? AND state='running' AND cancel_requested=0`, string(raw), hash, now, j.ID, j.Generation)
	if err != nil {
		return
	}
	n, _ := res.RowsAffected()
	if n != 1 {
		return
	}
	if _, err := tx.ExecContext(p.ctx, `UPDATE job_attempts SET state='succeeded',finished_at=? WHERE job_id=? AND generation=?`, now, j.ID, j.Generation); err != nil {
		return
	}
	_, _ = tx.ExecContext(p.ctx, `INSERT OR REPLACE INTO platform_result_cache(cache_key,workspace_id,version_id,kind,params_json,result_json,result_hash,created_at,used_count) VALUES(?,?,?,?,?,?,?,?,0)`, j.RequestHash, j.WorkspaceID, j.VersionID, j.Kind, j.ParamsJSON, string(raw), hash, now)
	p.appendEvent(p.ctx, tx, j.WorkspaceID, j.ID, "job.finished", "任务完成："+j.Kind, map[string]any{"attempt": j.Attempt, "result_hash": hash})
	if err := tx.Commit(); err != nil {
		return
	}
}

func (p *Platform) finishCancelled(j *PlatformJob) {
	now := nowStamp()
	tx, err := p.DB.BeginTx(p.ctx, nil)
	if err != nil {
		return
	}
	defer tx.Rollback()
	_, _ = tx.ExecContext(p.ctx, `UPDATE platform_jobs SET state='cancelled',finished_at=?,error_code='cancelled',error_message='用户取消' WHERE id=? AND generation=? AND state='running'`, now, j.ID, j.Generation)
	_, _ = tx.ExecContext(p.ctx, `UPDATE job_attempts SET state='cancelled',finished_at=? WHERE job_id=? AND generation=?`, now, j.ID, j.Generation)
	p.appendEvent(p.ctx, tx, j.WorkspaceID, j.ID, "job.cancelled", "运行中的任务已取消", map[string]any{"generation": j.Generation})
	_ = tx.Commit()
	p.cancelDescendants(p.ctx, j.ID, "parent_cancelled")
}

func (p *Platform) finishFailed(j *PlatformJob, retryable bool, code, msg string, timeout bool) {
	now := nowStamp()
	tx, err := p.DB.BeginTx(p.ctx, nil)
	if err != nil {
		return
	}
	defer tx.Rollback()
	if retryable && j.Attempt < j.MaxAttempts {
		_, _ = tx.ExecContext(p.ctx, `UPDATE platform_jobs SET state='queued',progress=0,error_code=?,error_message=?,lease_owner='',lease_expires_at='',started_at='' WHERE id=? AND generation=? AND state='running' AND cancel_requested=0`, code, msg, j.ID, j.Generation)
		_, _ = tx.ExecContext(p.ctx, `UPDATE job_attempts SET state='retry_scheduled',finished_at=?,error=? WHERE job_id=? AND generation=?`, now, msg, j.ID, j.Generation)
		p.appendEvent(p.ctx, tx, j.WorkspaceID, j.ID, "job.retry_scheduled", "可重试失败："+code, map[string]any{"attempt": j.Attempt, "max_attempts": j.MaxAttempts})
		_ = tx.Commit()
		p.wakeWorker()
		return
	}
	_, _ = tx.ExecContext(p.ctx, `UPDATE platform_jobs SET state='failed',finished_at=?,error_code=?,error_message=?,lease_owner='',lease_expires_at='' WHERE id=? AND generation=? AND state='running' AND cancel_requested=0`, now, code, msg, j.ID, j.Generation)
	_, _ = tx.ExecContext(p.ctx, `UPDATE job_attempts SET state='failed',finished_at=?,error=? WHERE job_id=? AND generation=?`, now, msg, j.ID, j.Generation)
	p.appendEvent(p.ctx, tx, j.WorkspaceID, j.ID, "job.failed", "任务失败："+code, map[string]any{"error": msg})
	_ = tx.Commit()
	p.cancelDescendants(p.ctx, j.ID, "parent_failed")
}

// computePlatformJob is intentionally a small dispatcher: all business logic
// lives in Go/Python domain functions, never in arbitrary model-generated code.
// loadJobData supports read-only "ops" overlays for simulation previews. They
// are applied to a deep copy in memory; no workspace version is changed.
func (p *Platform) loadJobData(ctx context.Context, j *PlatformJob, params map[string]any) (*WorkspaceData, *JobError) {
	d, err := p.LoadVersionData(ctx, j.VersionID)
	if err != nil {
		return nil, jobErr("version_not_found", err.Error(), false)
	}
	if raw, ok := params["ops"]; ok {
		b, _ := json.Marshal(raw)
		var ops []map[string]any
		if e := json.Unmarshal(b, &ops); e == nil && len(ops) > 0 {
			modified, _, e := applyVersionOps(d, ops)
			if e != nil {
				return nil, jobErr("bad_ops", e.Error(), false)
			}
			d = modified
		}
	}
	return d, nil
}

func (p *Platform) computePlatformJob(ctx context.Context, j *PlatformJob) (any, *JobError) {
	params := map[string]any{}
	if err := json.Unmarshal([]byte(j.ParamsJSON), &params); err != nil {
		return nil, jobErr("bad_params", "无法解析任务参数", false)
	}
	switch j.Kind {
	case "dataset_summary":
		d, err := p.LoadVersionData(ctx, j.VersionID)
		if err != nil {
			return nil, jobErr("version_not_found", err.Error(), false)
		}
		return map[string]any{"counts": dataCounts(d), "domain": d.Domain(), "capabilities": []Capability{d.SalesCapability(), d.MfgCapability()}, "as_of_date": d.AsOfDate, "assumptions": d.Assumptions}, nil
	case "forecast":
		d, je := p.loadJobData(ctx, j, params)
		if je != nil {
			return nil, je
		}
		r, err := ForecastSales(d, params)
		if err != nil {
			return nil, jobErr("forecast_failed", err.Error(), false)
		}
		return r, nil
	case "replenish":
		d, je := p.loadJobData(ctx, j, params)
		if je != nil {
			return nil, je
		}
		r, err := ReplenishSales(d, params)
		if err != nil {
			return nil, jobErr("replenish_failed", err.Error(), false)
		}
		return r, nil
	case "simulate_sales":
		d, je := p.loadJobData(ctx, j, params)
		if je != nil {
			return nil, je
		}
		return p.computeSimulateSales(ctx, d, params)
	case "risk_sales":
		d, je := p.loadJobData(ctx, j, params)
		if je != nil {
			return nil, je
		}
		return p.computeRiskSales(ctx, d, params)
	case "manufacturing_plan":
		d, je := p.loadJobData(ctx, j, params)
		if je != nil {
			return nil, je
		}
		r, err := WorkspaceMaterialPlan(d)
		if err != nil {
			return nil, jobErr("material_plan_failed", err.Error(), false)
		}
		return r, nil
	case "simulate_manufacturing":
		return p.computeManufacturingJob(ctx, j, params, false)
	case "compare_manufacturing":
		return p.computeManufacturingJob(ctx, j, params, true)
	case "agent_decision":
		return p.computeAgentJob(ctx, j, params)
	case "diagnostic_pause":
		ms := 1500
		if v, ok := asInt(params["ms"]); ok && v > 0 {
			ms = v
		}
		select {
		case <-ctx.Done():
			return nil, jobErr("cancelled", "取消", false)
		case <-time.After(time.Duration(ms) * time.Millisecond):
		}
		return map[string]any{"slept_ms": ms}, nil
	default:
		return nil, jobErr("unsupported_kind", "V2.0 当前任务类型未实现："+j.Kind, false)
	}
}

// metrics renders Prometheus text from authoritative SQLite rows.
func (p *Platform) Metrics() string {
	out := []string{}
	add := func(name, help string, v any, labels string) {
		out = append(out, fmt.Sprintf("# HELP %s %s\n# TYPE %s gauge\n%s%s %v\n", name, help, name, name, labels, v))
	}
	var total, queued, running, succeeded, failed, cancelled, events int
	_ = p.DB.QueryRow(`SELECT COUNT(*) FROM platform_jobs`).Scan(&total)
	_ = p.DB.QueryRow(`SELECT COUNT(*) FROM platform_jobs WHERE state='queued'`).Scan(&queued)
	_ = p.DB.QueryRow(`SELECT COUNT(*) FROM platform_jobs WHERE state='running'`).Scan(&running)
	_ = p.DB.QueryRow(`SELECT COUNT(*) FROM platform_jobs WHERE state='succeeded'`).Scan(&succeeded)
	_ = p.DB.QueryRow(`SELECT COUNT(*) FROM platform_jobs WHERE state='failed'`).Scan(&failed)
	_ = p.DB.QueryRow(`SELECT COUNT(*) FROM platform_jobs WHERE state='cancelled'`).Scan(&cancelled)
	_ = p.DB.QueryRow(`SELECT COUNT(*) FROM platform_events`).Scan(&events)
	add("linepilot_jobs_total", "Total persistent platform jobs", total, "")
	add("linepilot_jobs_queued", "Queued jobs", queued, "")
	add("linepilot_jobs_running", "Running jobs", running, "")
	add("linepilot_jobs_succeeded_total", "Succeeded jobs", succeeded, "")
	add("linepilot_jobs_failed_total", "Failed jobs", failed, "")
	add("linepilot_jobs_cancelled_total", "Cancelled jobs", cancelled, "")
	add("linepilot_events_total", "Platform event rows", events, "")
	add("linepilot_active_workers", "Configured Go compute worker loops", p.Workers, "")
	add("linepilot_agent_workers", "Configured Go agent orchestrator loops", p.AgentWorkers, "")
	add("linepilot_uptime_seconds", "Platform uptime seconds", int(time.Since(p.startedAt).Seconds()), "")
	// Per-kind counts (bounded cardinality).
	rows, err := p.DB.Query(`SELECT kind,state,COUNT(*) FROM platform_jobs GROUP BY kind,state`)
	if err == nil {
		defer rows.Close()
		for rows.Next() {
			var k, s string
			var n int
			_ = rows.Scan(&k, &s, &n)
			out = append(out, fmt.Sprintf("linepilot_jobs_by_state{kind=%q,state=%q} %d\n", k, s, n))
		}
	}
	return strings.Join(out, "")
}

var _ = json.Valid
