package linepilot

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

func (p *Platform) agentPython() string {
	if v := os.Getenv("LINE_PILOT_AGENT_PYTHON"); v != "" {
		return v
	}
	// default layout: <env>/venv/bin/python → <env>/agent-venv/bin/python
	return filepath.Join(filepath.Dir(p.Solver.Python), "..", "..", "agent-venv", "bin", "python")
}
func (p *Platform) apiBase() string {
	if v := os.Getenv("LINE_PILOT_API_BASE"); v != "" {
		return strings.TrimRight(v, "/")
	}
	if v := os.Getenv("LINE_PILOT_ADDR"); v != "" {
		return "http://" + v
	}
	return "http://127.0.0.1:8787"
}

// computeAgentJob runs a real LangGraph workflow subprocess. LangGraph state is
// persisted by the workflow itself in a separate SQLite checkpoint DB; Go owns
// the job/authorization/final state. A clarification returns a normal succeeded
// job whose result.status == "needs_input"; the client resumes the same
// thread_id by creating a continuation job with resume_answer.
func (p *Platform) computeAgentJob(ctx context.Context, j *PlatformJob, params map[string]any) (any, *JobError) {
	thread := asString(params["thread_id"])
	if thread == "" {
		thread = j.ID
	}
	payload := map[string]any{
		"thread_id": thread, "job_id": j.ID, "actor_id": j.CreatedBy,
		"question": asString(params["question"]), "workspace_id": j.WorkspaceID, "version_id": j.VersionID,
		"api_base": p.apiBase(), "force_replan": asBool(params["force_replan"]),
	}
	if v, ok := params["resume_answer"]; ok && v != nil {
		payload["resume_answer"] = v
	}
	raw, _ := json.Marshal(payload)
	ctx, cancel := context.WithTimeout(ctx, 120*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, p.agentPython(), p.AgentPath)
	cmd.Stdin = bytes.NewReader(raw)
	cmd.Env = os.Environ()
	var out, errb bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errb
	err := cmd.Run()
	text := strings.TrimSpace(out.String())
	if i := strings.LastIndex(text, "\n"); i >= 0 {
		text = text[i+1:]
	}
	if text == "" {
		return nil, jobErr("agent_no_output", fmt.Sprintf("agent workflow 无输出：%v %s", err, truncateString(errb.String(), 500)), false)
	}
	var result map[string]any
	if e := json.Unmarshal([]byte(text), &result); e != nil {
		return nil, jobErr("agent_protocol", "agent 输出不是 JSON："+truncateString(text, 200), false)
	}
	if okv, _ := result["ok"].(bool); !okv {
		msg := "agent workflow failed"
		if er, ok := result["error"].(map[string]any); ok {
			msg = asString(er["message"])
		}
		return nil, jobErr("agent_failed", msg, false)
	}
	if e := p.validateAgentResult(ctx, j, result, thread); e != nil {
		return nil, e
	}
	return result, nil
}

// validateAgentResult cross-checks the graph report scope and each tool
// receipt against the Go job that owns the thread. A resumed graph may only
// emit evidence from child jobs linked to this job and the same workspace and
// version; otherwise the result is rejected as an integrity failure.
func (p *Platform) validateAgentResult(ctx context.Context, j *PlatformJob, result map[string]any, thread string) *JobError {
	if got := asString(result["thread_id"]); got != "" && got != thread {
		return jobErr("agent_thread_mismatch", "workflow thread_id 与任务绑定不一致", false)
	}
	status := asString(result["status"])
	if status == "needs_input" {
		return nil
	}
	if rep, ok := result["report"].(map[string]any); ok {
		scope, _ := rep["scope"].(map[string]any)
		if scope == nil || asString(scope["workspace_id"]) != j.WorkspaceID || asString(scope["version_id"]) != j.VersionID {
			return jobErr("agent_scope_mismatch", "报告 scope 与任务工作区/版本不一致", false)
		}
		if scopedThread := asString(scope["thread_id"]); scopedThread != "" && scopedThread != thread {
			return jobErr("agent_thread_mismatch", "报告 thread_id 与任务绑定不一致", false)
		}
	} else {
		return jobErr("agent_report_missing", "agent 结果为成功但没有报告", false)
	}
	traces, _ := result["tool_trace"].([]any)
	for i, raw := range traces {
		tr, _ := raw.(map[string]any)
		if tr == nil {
			continue
		}
		if okv, _ := tr["ok"].(bool); !okv {
			continue
		}
		tm, _ := tr["result"].(map[string]any)
		if tm == nil {
			continue
		}
		if wid := asString(tm["workspace_id"]); wid != "" && wid != j.WorkspaceID {
			return jobErr("agent_tool_scope_mismatch", fmt.Sprintf("工具回执 #%d workspace_id 不一致", i+1), false)
		}
		if vid := asString(tm["version_id"]); vid != "" && vid != j.VersionID {
			return jobErr("agent_tool_scope_mismatch", fmt.Sprintf("工具回执 #%d version_id 不一致", i+1), false)
		}
		if cid := asString(tm["job_id"]); cid != "" {
			cj, err := p.GetPlatformJob(ctx, cid)
			if err != nil {
				return jobErr("agent_tool_receipt_invalid", fmt.Sprintf("工具回执 #%d 引用的子任务不存在：%s", i+1, cid), false)
			}
			if cj.WorkspaceID != j.WorkspaceID || cj.VersionID != j.VersionID || cj.ParentJobID != j.ID {
				return jobErr("agent_tool_receipt_mismatch", fmt.Sprintf("工具回执 #%d 的子任务不属于当前任务/版本", i+1), false)
			}
		}
	}
	return nil
}
