package linepilot

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

func jobMaxAttempts(kind string) int {
	if kind == "agent_decision" {
		// Agent attempts have observable side effects (child tool jobs). A retry
		// could duplicate work and amplify timeouts; fail once and let the user
		// inspect the checkpoint state.
		return 1
	}
	return 3
}

// validateResumeRequest binds a resume to the exact original operator, session
// permission domain, workspace, version, question and pending interrupt fields.
// It does not itself consume the pending thread; CreatePlatformJob checks the
// unique resume slot transactionally after this validation.
func (p *Platform) validateResumeRequest(ctx context.Context, actorID, workspaceID, versionID, kind string, params map[string]any) (*PlatformJob, string, error) {
	if kind != "agent_decision" {
		return nil, "", E(400, "resume_kind_invalid", "只有 agent_decision 任务可以使用 thread_id 恢复")
	}
	thread := asString(params["thread_id"])
	ans, hasAns := params["resume_answer"]
	if thread == "" || !hasAns || ans == nil {
		return nil, "", E(400, "resume_context_required", "恢复请求必须同时给出 thread_id 与 resume_answer")
	}
	for k := range params {
		if k != "question" && k != "thread_id" && k != "resume_answer" {
			return nil, "", E(400, "resume_params_invalid", "恢复请求只允许 question、thread_id、resume_answer；不能改假设或额外参数："+k)
		}
	}
	parent, err := p.GetPlatformJob(ctx, thread)
	if err != nil {
		return nil, "", err
	}
	if parent.Kind != "agent_decision" {
		return nil, "", E(409, "resume_parent_invalid", "thread_id 不是 agent_decision 任务")
	}
	if parent.CreatedBy != actorID {
		return nil, "", E(403, "resume_actor_mismatch", "只有原任务操作者可以恢复该待确认状态")
	}
	if parent.WorkspaceID != workspaceID {
		return nil, "", E(409, "resume_workspace_mismatch", "待恢复状态绑定的工作区与当前工作区不一致")
	}
	if parent.VersionID != versionID {
		return nil, "", E(409, "resume_version_mismatch", "待恢复状态绑定的数据版本与当前版本不一致")
	}
	if parent.State != "succeeded" {
		return nil, "", E(409, "resume_parent_not_pending", "原任务不是等待澄清的已完成状态："+parent.State)
	}
	var pparams map[string]any
	_ = json.Unmarshal([]byte(parent.ParamsJSON), &pparams)
	origQ := asString(pparams["question"])
	newQ := asString(params["question"])
	if newQ != origQ {
		return nil, "", E(409, "resume_question_mismatch", "恢复必须沿用原问题与原参数；请新建任务而不是改题")
	}
	if err := validateResumeAnswer(parent, ans); err != nil {
		return nil, "", err
	}
	return parent, origQ, nil
}

func mapFromAny(v any) map[string]any {
	m, _ := v.(map[string]any)
	return m
}

// validateResumeAnswer checks the answer against the persisted interrupt
// payload's field declarations. It rejects missing/unknown fields and values
// outside the offered select options or integer ranges.
func validateResumeAnswer(parent *PlatformJob, ans any) error {
	res := mapFromAny(parent.Result)
	if res == nil {
		return E(409, "resume_parent_not_pending", "原任务没有可恢复的 interrupt")
	}
	if asString(res["status"]) != "needs_input" {
		return E(409, "resume_parent_not_pending", "原任务没有待确认状态，不能恢复")
	}
	ints, _ := res["interrupts"].([]any)
	if len(ints) == 0 {
		return E(409, "resume_parent_not_pending", "原任务没有待确认的 interrupt 载荷")
	}
	first, _ := ints[0].(map[string]any)
	payload := mapFromAny(first["value"])
	if payload == nil {
		return E(409, "resume_parent_not_pending", "待确认载荷缺失")
	}
	fields, _ := payload["fields"].([]any)
	am, ok := ans.(map[string]any)
	if !ok {
		return E(400, "resume_answer_invalid", "resume_answer 必须是按字段名提交的对象")
	}
	defs := map[string]map[string]any{}
	for _, f := range fields {
		fm := mapFromAny(f)
		if n := asString(fm["name"]); n != "" {
			defs[n] = fm
		}
	}
	var unknown []string
	for k := range am {
		if _, ok := defs[k]; !ok {
			unknown = append(unknown, k)
		}
	}
	if len(unknown) > 0 {
		sort.Strings(unknown)
		return E(400, "resume_answer_unknown_field", "回答了待答项之外的字段："+strings.Join(unknown, ","))
	}
	if len(defs) == 0 {
		return E(400, "resume_answer_invalid", "待确认载荷没有可回答字段")
	}
	for name, f := range defs {
		val, present := am[name]
		if !present || val == nil {
			return E(400, "resume_answer_incomplete", "缺少待答字段："+name)
		}
		typ := asString(f["type"])
		switch typ {
		case "select":
			s := asString(val)
			okv := false
			for _, o := range asSlice(f["options"]) {
				if asString(mapFromAny(o)["id"]) == s && s != "" {
					okv = true
					break
				}
			}
			if !okv {
				return E(400, "resume_answer_invalid_option", "字段 "+name+" 的回答不在候选中")
			}
		case "integer":
			fv, okf := asFloat(val)
			if !okf || fv != float64(int(fv)) {
				return E(400, "resume_answer_invalid", "字段 "+name+" 必须是整数")
			}
			iv := int(fv)
			if min, ok := asInt(f["min"]); ok && iv < min {
				return E(400, "resume_answer_out_of_range", fmt.Sprintf("字段 %s 必须 >= %d", name, min))
			}
			if max, ok := asInt(f["max"]); ok && iv > max {
				return E(400, "resume_answer_out_of_range", fmt.Sprintf("字段 %s 必须 <= %d", name, max))
			}
		default:
			if asString(val) == "" {
				return E(400, "resume_answer_invalid", "字段 "+name+" 不能为空")
			}
		}
	}
	return nil
}

func asSlice(v any) []any {
	s, _ := v.([]any)
	return s
}

// validateChildParent ensures tool child jobs link to a running agent job in
// the same workspace/version. The caller receives the parent for deadline
// propagation and descendant cancellation.
func (p *Platform) validateChildParent(ctx context.Context, parentID, workspaceID, versionID string) (*PlatformJob, error) {
	parent, err := p.GetPlatformJob(ctx, parentID)
	if err != nil {
		return nil, err
	}
	if parent.WorkspaceID != workspaceID || parent.VersionID != versionID {
		return nil, E(409, "parent_scope_mismatch", "父任务的工作区或版本与子任务不一致")
	}
	if parent.Kind != "agent_decision" {
		return nil, E(409, "parent_invalid", "只有 agent_decision 任务可以有工具子任务")
	}
	if parent.State != "running" && parent.State != "succeeded" {
		return nil, E(409, "parent_not_running", "父任务当前不是运行/已完成状态："+parent.State)
	}
	return parent, nil
}
