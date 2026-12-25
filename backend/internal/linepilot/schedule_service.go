package linepilot

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
)

var scheduleMethods = []string{"fcfs", "edd", "spt", "cpsat"}

func methodLabel(m string) string {
	switch m {
	case "fcfs":
		return "FCFS · 队列顺序"
	case "edd":
		return "EDD · 最早交期"
	case "spt":
		return "SPT · 最短工时"
	case "cpsat":
		return "CP-SAT · 精确优化"
	}
	return m
}

type PlanVersionDetail struct {
	Summary     PlanVersionSummary `json:"summary"`
	Snapshot    ScheduleSnapshot   `json:"snapshot"`
	Assignments []Assignment       `json:"assignments"`
}

type CandidateDetail struct {
	Summary  CandidateSummary `json:"summary"`
	Snapshot ScheduleSnapshot `json:"snapshot"`
	Result   ScheduleResult   `json:"result"`
}

type SchedulingState struct {
	State          ScenarioState         `json:"state"`
	CurrentPlan    *PlanVersionDetail    `json:"current_plan,omitempty"`
	PlanVersions   []PlanVersionSummary  `json:"plan_versions"`
	CurrentVersion int                   `json:"current_version"`
	Candidates     []CandidateSummary    `json:"candidates"`
	PlanningCases  []PlanningCaseSummary `json:"planning_cases"`
	Jobs           []SolveJobSummary     `json:"jobs"`
}

func (s *Service) ListPlanVersions(ctx context.Context) ([]PlanVersionSummary, error) {
	st, err := s.state(ctx, s.DB)
	if err != nil {
		return nil, err
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT id,version_no,name,method,state_version,is_current,published_at,COALESCE(published_by,''),COALESCE(source_candidate_id,''),metrics_json
		FROM plan_versions ORDER BY version_no DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PlanVersionSummary{}
	for rows.Next() {
		var p PlanVersionSummary
		var cur int
		var metrics string
		if err := rows.Scan(&p.ID, &p.VersionNo, &p.Name, &p.Method, &p.StateVersion, &cur, &p.PublishedAt, &p.PublishedBy, &p.SourceCandidateID, &metrics); err != nil {
			return nil, err
		}
		p.IsCurrent = cur == 1
		p.Stale = p.StateVersion != st.StateVersion
		_ = json.Unmarshal([]byte(metrics), &p.Metrics)
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Service) GetPlanVersion(ctx context.Context, id string) (*PlanVersionDetail, error) {
	var pd PlanVersionDetail
	var cur int
	var metrics, snapJSON, assignJSON string
	err := s.DB.QueryRowContext(ctx, `SELECT id,version_no,name,method,state_version,is_current,published_at,COALESCE(published_by,''),COALESCE(source_candidate_id,''),metrics_json,snapshot_json,assignments_json
		FROM plan_versions WHERE id=?`, id).Scan(&pd.Summary.ID, &pd.Summary.VersionNo, &pd.Summary.Name, &pd.Summary.Method, &pd.Summary.StateVersion, &cur,
		&pd.Summary.PublishedAt, &pd.Summary.PublishedBy, &pd.Summary.SourceCandidateID, &metrics, &snapJSON, &assignJSON)
	if err == sql.ErrNoRows {
		return nil, E(404, "plan_not_found", "计划版本不存在")
	}
	if err != nil {
		return nil, err
	}
	pd.Summary.IsCurrent = cur == 1
	_ = json.Unmarshal([]byte(metrics), &pd.Summary.Metrics)
	_ = json.Unmarshal([]byte(snapJSON), &pd.Snapshot)
	pd.Assignments = []Assignment{}
	_ = json.Unmarshal([]byte(assignJSON), &pd.Assignments)
	st, err := s.state(ctx, s.DB)
	if err == nil {
		pd.Summary.Stale = pd.Summary.StateVersion != st.StateVersion
	}
	return &pd, nil
}

func (s *Service) CurrentPlan(ctx context.Context) (*PlanVersionDetail, error) {
	var id string
	err := s.DB.QueryRowContext(ctx, `SELECT id FROM plan_versions WHERE is_current=1`).Scan(&id)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return s.GetPlanVersion(ctx, id)
}

func (s *Service) ListCandidates(ctx context.Context) ([]CandidateSummary, error) {
	return s.listCandidateSummaries(ctx, "")
}

func (s *Service) listCandidateSummaries(ctx context.Context, onlyID string) ([]CandidateSummary, error) {
	st, err := s.state(ctx, s.DB)
	if err != nil {
		return nil, err
	}
	q := `SELECT c.id,COALESCE(c.case_id,''),COALESCE(c.base_plan_id,''),c.method,c.state_version,c.status,c.feasible,c.optimal,
		c.weighted_tardiness,c.makespan,c.solve_ms,c.created_at,COALESCE(c.created_by,''),COALESCE(c.name,''),COALESCE(c.status_note,''),COALESCE(c.source_job_id,''),
		EXISTS(SELECT 1 FROM plan_versions p WHERE p.source_candidate_id=c.id)
		FROM schedule_candidates c`
	args := []any{}
	if onlyID != "" {
		q += ` WHERE c.id=?`
		args = append(args, onlyID)
	}
	q += ` ORDER BY c.created_at DESC,c.id DESC`
	rows, err := s.DB.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []CandidateSummary{}
	for rows.Next() {
		var c CandidateSummary
		var feasible, optimal, published int
		var wt, ms sql.NullInt64
		if err := rows.Scan(&c.ID, &c.CaseID, &c.BasePlanID, &c.Method, &c.StateVersion, &c.Status, &feasible, &optimal, &wt, &ms, &c.SolveMS, &c.CreatedAt, &c.CreatedBy, &c.Name, &c.StatusNote, &c.JobID, &published); err != nil {
			return nil, err
		}
		c.Feasible, c.Optimal, c.Published = feasible == 1, optimal == 1, published == 1
		if wt.Valid {
			v := int(wt.Int64)
			c.WeightedTardiness = &v
		}
		if ms.Valid {
			v := int(ms.Int64)
			c.Makespan = &v
		}
		c.CurrentVersion = st.StateVersion
		c.Stale = c.StateVersion != st.StateVersion
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Service) GetCandidate(ctx context.Context, id string) (*CandidateDetail, error) {
	var snapJSON, resJSON string
	err := s.DB.QueryRowContext(ctx, `SELECT snapshot_json,result_json FROM schedule_candidates WHERE id=?`, id).Scan(&snapJSON, &resJSON)
	if err == sql.ErrNoRows {
		return nil, E(404, "candidate_not_found", "排程候选方案不存在")
	}
	if err != nil {
		return nil, err
	}
	cs, err := s.listCandidateSummaries(ctx, id)
	if err != nil {
		return nil, err
	}
	if len(cs) == 0 {
		return nil, E(404, "candidate_not_found", "排程候选方案不存在")
	}
	cd := &CandidateDetail{Summary: cs[0]}
	_ = json.Unmarshal([]byte(snapJSON), &cd.Snapshot)
	_ = json.Unmarshal([]byte(resJSON), &cd.Result)
	return cd, nil
}

func (s *Service) ListPlanningCases(ctx context.Context) ([]PlanningCaseSummary, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id,name,kind,COALESCE(base_plan_id,''),state_version,status,created_at,COALESCE(created_by,''),changes_json
		FROM planning_cases ORDER BY CASE status WHEN 'open' THEN 0 ELSE 1 END,created_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PlanningCaseSummary{}
	for rows.Next() {
		var c PlanningCaseSummary
		var raw string
		if err := rows.Scan(&c.ID, &c.Name, &c.Kind, &c.BasePlanID, &c.StateVersion, &c.Status, &c.CreatedAt, &c.CreatedBy, &raw); err != nil {
			return nil, err
		}
		if strings.TrimSpace(raw) == "" {
			raw = "{}"
		}
		c.Changes = json.RawMessage(raw)
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Service) ListSolveJobs(ctx context.Context) ([]SolveJobSummary, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id,method,COALESCE(case_id,''),state_version,status,progress,COALESCE(error,''),COALESCE(candidate_id,''),created_at,COALESCE(started_at,''),COALESCE(finished_at,'')
		FROM solve_jobs ORDER BY created_at DESC,id DESC LIMIT 80`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SolveJobSummary{}
	for rows.Next() {
		var j SolveJobSummary
		if err := rows.Scan(&j.ID, &j.Method, &j.CaseID, &j.StateVersion, &j.Status, &j.Progress, &j.Error, &j.CandidateID, &j.CreatedAt, &j.StartedAt, &j.FinishedAt); err != nil {
			return nil, err
		}
		out = append(out, j)
	}
	return out, rows.Err()
}

func (s *Service) getSolveJob(ctx context.Context, id string) (*SolveJobSummary, error) {
	var job SolveJobSummary
	err := s.DB.QueryRowContext(ctx, `SELECT id,method,COALESCE(case_id,''),state_version,status,progress,COALESCE(error,''),COALESCE(candidate_id,''),created_at,COALESCE(started_at,''),COALESCE(finished_at,'') FROM solve_jobs WHERE id=?`, id).
		Scan(&job.ID, &job.Method, &job.CaseID, &job.StateVersion, &job.Status, &job.Progress, &job.Error, &job.CandidateID, &job.CreatedAt, &job.StartedAt, &job.FinishedAt)
	if err == sql.ErrNoRows {
		return nil, E(404, "job_not_found", "求解任务不存在")
	}
	if err != nil {
		return nil, err
	}
	return &job, nil
}

func (s *Service) GetSchedulingState(ctx context.Context) (*SchedulingState, error) {
	st, err := s.state(ctx, s.DB)
	if err != nil {
		return nil, err
	}
	cur, err := s.CurrentPlan(ctx)
	if err != nil {
		return nil, err
	}
	plans, err := s.ListPlanVersions(ctx)
	if err != nil {
		return nil, err
	}
	cands, err := s.ListCandidates(ctx)
	if err != nil {
		return nil, err
	}
	cases, err := s.ListPlanningCases(ctx)
	if err != nil {
		return nil, err
	}
	jobs, err := s.ListSolveJobs(ctx)
	if err != nil {
		return nil, err
	}
	return &SchedulingState{State: st, CurrentPlan: cur, PlanVersions: plans, CurrentVersion: st.StateVersion, Candidates: cands, PlanningCases: cases, Jobs: jobs}, nil
}

type CreatePlanCaseInput struct {
	Name          string `json:"name"`
	Kind          string `json:"kind"`
	MachineID     string `json:"machine_id"`
	StartAt       string `json:"start_at"`
	EndAt         string `json:"end_at"`
	Reason        string `json:"reason"`
	POLineID      int64  `json:"po_line_id"`
	NewPromisedAt string `json:"new_promised_at"`
}

type PlanChange struct {
	Kind                string `json:"kind"`
	MachineID           string `json:"machine_id,omitempty"`
	StartAt             string `json:"start_at,omitempty"`
	EndAt               string `json:"end_at,omitempty"`
	Reason              string `json:"reason,omitempty"`
	POLineID            int64  `json:"po_line_id,omitempty"`
	NewPromisedAt       string `json:"new_promised_at,omitempty"`
	AlreadyMaterialized bool   `json:"already_materialized,omitempty"`
	OrderID             string `json:"order_id,omitempty"`
	ItemID              string `json:"item_id,omitempty"`
	Qty                 int    `json:"qty,omitempty"`
	DueAt               string `json:"due_at,omitempty"`
	Weight              int    `json:"weight,omitempty"`
	Customer            string `json:"customer,omitempty"`
}

func snapshotNowMin(snap *ScheduleSnapshot) int {
	if snap.Meta != nil {
		if v, ok := snap.Meta["now_min"]; ok {
			switch n := v.(type) {
			case float64:
				return int(n)
			case int:
				return n
			case json.Number:
				i, _ := n.Int64()
				return int(i)
			}
		}
	}
	a, err := parseTimeValue(snap.TimeOrigin)
	if err != nil {
		return 0
	}
	b, err := parseTimeValue(snap.BusinessTime)
	if err != nil {
		return 0
	}
	return maxInt(0, relativeMinFloor(a, b))
}

func (s *Service) CreatePlanCase(ctx context.Context, actorID string, in CreatePlanCaseInput) (*PlanningCaseSummary, error) {
	st, err := s.state(ctx, s.DB)
	if err != nil {
		return nil, err
	}
	// Copy the current live state, not an old published plan. This lets a
	// planner explore a supplier delay right after receiving goods without
	// first pretending the stale published plan is still the baseline.
	baseSnapshot, err := s.BuildSnapshot(ctx, "假设基线")
	if err != nil {
		return nil, err
	}
	baseRaw, _ := json.Marshal(baseSnapshot)
	baseCopy := *baseSnapshot
	var snap ScheduleSnapshot
	if err := json.Unmarshal(baseRaw, &snap); err != nil {
		return nil, err
	}
	var basePlanID string
	_ = s.DB.QueryRowContext(ctx, `SELECT id FROM plan_versions WHERE is_current=1`).Scan(&basePlanID)
	name := strings.TrimSpace(in.Name)
	if name == "" {
		switch in.Kind {
		case "downtime":
			name = "停机假设"
		case "material_delay":
			name = "来料延期假设"
		case "urgent_order":
			name = "急单插入假设"
		default:
			name = "假设场景"
		}
	}
	change := PlanChange{Kind: in.Kind}
	nowMin := snapshotNowMin(&snap)
	anchor, err := parseTimeValue(snap.TimeOrigin)
	if err != nil {
		return nil, err
	}
	switch in.Kind {
	case "downtime":
		startS, err := parseInputTime(in.StartAt)
		if err != nil {
			return nil, fieldsE(400, "invalid_start_at", "停机开始时间必须是 RFC3339 时间", map[string]any{"field": "start_at"})
		}
		endS, err := parseInputTime(in.EndAt)
		if err != nil {
			return nil, fieldsE(400, "invalid_end_at", "停机结束时间必须是 RFC3339 时间", map[string]any{"field": "end_at"})
		}
		reason := strings.TrimSpace(in.Reason)
		if reason == "" {
			reason = "设备检修"
		}
		change.MachineID, change.StartAt, change.EndAt, change.Reason = in.MachineID, startS, endS, reason
		if err := applyDowntimeToSnapshot(&snap, change, anchor); err != nil {
			return nil, err
		}
	case "material_delay":
		ns, err := parseInputTime(in.NewPromisedAt)
		if err != nil {
			return nil, fieldsE(400, "invalid_promised_at", "新的预计到货时间必须是 RFC3339 时间", map[string]any{"field": "new_promised_at"})
		}
		if in.POLineID <= 0 {
			return nil, fieldsE(400, "invalid_po_line", "请选择一条采购行", map[string]any{"field": "po_line_id"})
		}
		var old string
		var poid string
		err = s.DB.QueryRowContext(ctx, `SELECT pol.promised_at,pol.po_id FROM purchase_order_lines pol WHERE pol.id=?`, in.POLineID).Scan(&old, &poid)
		if err == sql.ErrNoRows {
			return nil, fieldsE(404, "po_line_not_found", "采购行不存在", map[string]any{"field": "po_line_id"})
		}
		if err != nil {
			return nil, err
		}
		oldT, _ := parseTimeValue(old)
		newT, _ := parseTimeValue(ns)
		if !newT.After(oldT) {
			return nil, fieldsE(400, "delay_must_be_later", "供应商延期的新到货时间必须晚于当前承诺时间", map[string]any{"field": "new_promised_at"})
		}
		change.POLineID, change.NewPromisedAt = in.POLineID, ns
		if err := applyMaterialDelayToSnapshot(&snap, change, nowMin, anchor); err != nil {
			return nil, err
		}
		change.Reason = strings.TrimSpace(in.Reason)
	default:
		return nil, fieldsE(400, "unsupported_case_kind", "当前假设类型仅支持设备停机与来料延期；急单请使用急单插入入口", map[string]any{"field": "kind"})
	}
	changeRaw, _ := json.Marshal(change)
	snap.Name = name
	snapJSON, _ := json.Marshal(snap)
	baseSnapJSON, _ := json.Marshal(baseCopy)
	caseID, err := newDocID("CASE")
	if err != nil {
		return nil, err
	}
	err = s.withTx(ctx, func(tx *sql.Tx) error {
		// Verify snapshot state is still current at commit time.
		curVersion, err := s.currentVersion(ctx, tx)
		if err != nil {
			return err
		}
		if curVersion != snap.StateVersion {
			return E(409, "state_changed_retry", "现场数据已变化，请重新试算基线")
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO planning_cases(id,name,kind,base_plan_id,base_snapshot_json,snapshot_json,changes_json,state_version,status,created_at,created_by)
			VALUES(?,?,?,?,?,?,?,?, 'open', ?,?)`,
			caseID, name, in.Kind, nullIfEmpty(basePlanID), string(baseSnapJSON), string(snapJSON), string(changeRaw), snap.StateVersion, st.ClockAt, actorID); err != nil {
			return err
		}
		return s.audit(ctx, tx, actorID, "planning_case.created", "planning_case", caseID, map[string]any{"kind": in.Kind, "name": name, "base_plan_id": basePlanID, "state_version": snap.StateVersion})
	})
	if err != nil {
		return nil, err
	}
	s.afterChange("planning_case.created", "planning_case", caseID, st.StateVersion)
	cases, err := s.ListPlanningCases(ctx)
	if err != nil {
		return nil, err
	}
	for i := range cases {
		if cases[i].ID == caseID {
			return &cases[i], nil
		}
	}
	return &PlanningCaseSummary{ID: caseID, Name: name, Kind: in.Kind, BasePlanID: basePlanID, StateVersion: snap.StateVersion, Status: "open", CreatedAt: st.ClockAt, CreatedBy: actorID, Changes: changeRaw}, nil
}

func (s *Service) currentVersion(ctx context.Context, q Querier) (int, error) {
	var v int
	err := q.QueryRowContext(ctx, `SELECT state_version FROM scenario_state WHERE id=1`).Scan(&v)
	return v, err
}

func applyDowntimeToSnapshot(snap *ScheduleSnapshot, ch PlanChange, anchor time.Time) error {
	if ch.MachineID == "" {
		return fieldsE(400, "invalid_machine", "请选择停机设备", map[string]any{"field": "machine_id"})
	}
	start, err := parseTimeValue(ch.StartAt)
	if err != nil {
		return err
	}
	end, err := parseTimeValue(ch.EndAt)
	if err != nil {
		return err
	}
	if !end.After(start) {
		return fieldsE(400, "invalid_downtime_window", "停机结束必须晚于开始", map[string]any{"field": "end_at"})
	}
	ds, de := relativeMinFloor(anchor, start), relativeMinFloor(anchor, end)
	if ds < 0 || de > snap.HorizonMin {
		return fieldsE(400, "downtime_out_of_horizon", "停机窗口必须位于当前排程时域内", map[string]any{"horizon_min": snap.HorizonMin})
	}
	found := false
	for i := range snap.Resources {
		if snap.Resources[i].ID == ch.MachineID {
			found = true
			for _, w := range snap.Resources[i].Windows {
				if w[0] < de && ds < w[1] {
					break
				}
			}
			break
		}
	}
	if !found {
		return fieldsE(400, "invalid_machine", "设备不存在于当前快照："+ch.MachineID, map[string]any{"field": "machine_id"})
	}
	conflicts := []string{}
	for i := range snap.Tasks {
		t := &snap.Tasks[i]
		if t.Locked && t.FixedMachineID == ch.MachineID && t.FixedStart != nil && t.FixedEnd != nil {
			if *t.FixedStart < de && ds < *t.FixedEnd {
				conflicts = append(conflicts, t.TaskID)
			}
		}
	}
	if len(conflicts) > 0 {
		return fieldsE(409, "downtime_locked_conflict", "新停机与执行中/已锁定工序重叠，拒绝自动打断；请等该任务完成或调整停机窗口："+strings.Join(conflicts, "、"), map[string]any{"task_ids": conflicts})
	}
	for i := range snap.Resources {
		if snap.Resources[i].ID == ch.MachineID {
			snap.Resources[i].Windows = subtractInterval(snap.Resources[i].Windows, ds, de)
		}
	}
	snap.Downtime = append(snap.Downtime, SnapshotDowntime{MachineID: ch.MachineID, Reason: ch.Reason, StartMin: ds, EndMin: de, StartAt: start.Format(time.RFC3339), EndAt: end.Format(time.RFC3339)})
	sort.SliceStable(snap.Downtime, func(i, j int) bool {
		if snap.Downtime[i].StartMin == snap.Downtime[j].StartMin {
			return snap.Downtime[i].MachineID < snap.Downtime[j].MachineID
		}
		return snap.Downtime[i].StartMin < snap.Downtime[j].StartMin
	})
	return nil
}

func applyMaterialDelayToSnapshot(snap *ScheduleSnapshot, ch PlanChange, nowMin int, anchor time.Time) error {
	newT, err := parseTimeValue(ch.NewPromisedAt)
	if err != nil {
		return err
	}
	newRel := relativeMinFloor(anchor, newT)
	if newRel < 0 {
		newRel = 0
	}
	found := false
	woByID := map[string]*SnapshotWorkOrder{}
	for i := range snap.WorkOrders {
		woByID[snap.WorkOrders[i].WorkOrderID] = &snap.WorkOrders[i]
	}
	for i := range snap.WorkOrders {
		wo := &snap.WorkOrders[i]
		for j := range wo.Materials {
			m := &wo.Materials[j]
			touched := false
			for k := range m.Sources {
				if m.Sources[k].SourceType == "purchase_order" && m.Sources[k].SourceID == strconv.FormatInt(ch.POLineID, 10) {
					m.Sources[k].AvailableAtMin = newRel
					touched = true
					found = true
				}
			}
			if !touched {
				continue
			}
			ready := nowMin
			for _, src := range m.Sources {
				if src.AvailableAtMin > ready {
					ready = src.AvailableAtMin
				}
			}
			m.ReadyMin = ready
			if newRel > snap.HorizonMin {
				m.Blocked = true
				m.BlockedReason = "延期后的确认到货超出当前排程时域"
				ready = snap.HorizonMin + 1
				m.ReadyMin = ready
			}
		}
		woReady := nowMin
		blocked := false
		for _, m := range wo.Materials {
			if m.ReadyMin > woReady {
				woReady = m.ReadyMin
			}
			if m.Blocked {
				blocked = true
			}
		}
		wo.MaterialReadyMin = woReady
		wo.MaterialBlocked = blocked
		if blocked {
			wo.MaterialReadyMin = snap.HorizonMin + 1
		}
		for k := range snap.Tasks {
			t := &snap.Tasks[k]
			if t.WorkOrderID != wo.WorkOrderID || t.Locked {
				continue
			}
			t.MaterialReadyMin = wo.MaterialReadyMin
			t.MaterialBlocked = blocked
			t.MaterialSources = []TaskMaterialSource{}
			for _, m := range wo.Materials {
				t.MaterialSources = append(t.MaterialSources, m.Sources...)
			}
		}
	}
	if !found {
		return fieldsE(400, "delay_has_no_supply_impact", "该采购行未被任何工单分配，当前基线没有可调整的物料就绪时间；可使用新的确认采购/收货流程", map[string]any{"field": "po_line_id"})
	}
	return nil
}

func (s *Service) CreateScheduleBatch(ctx context.Context, actorID, caseID string, methods []string) ([]SolveJobSummary, error) {
	st, err := s.state(ctx, s.DB)
	if err != nil {
		return nil, err
	}
	if len(methods) == 0 {
		methods = append([]string(nil), scheduleMethods...)
	}
	seen := map[string]bool{}
	clean := []string{}
	for _, m := range methods {
		m = strings.ToLower(strings.TrimSpace(m))
		if m != "fcfs" && m != "edd" && m != "spt" && m != "cpsat" {
			return nil, fieldsE(400, "invalid_method", "不支持的排程方法："+m, map[string]any{"methods": methods})
		}
		if !seen[m] {
			seen[m] = true
			clean = append(clean, m)
		}
	}
	var snapshot ScheduleSnapshot
	var basePlanID, caseStatus string
	var caseStateVersion int
	if caseID != "" {
		var snapRaw, base, status string
		err := s.DB.QueryRowContext(ctx, `SELECT snapshot_json,COALESCE(base_plan_id,''),status,state_version FROM planning_cases WHERE id=?`, caseID).Scan(&snapRaw, &base, &status, &caseStateVersion)
		if err == sql.ErrNoRows {
			return nil, E(404, "case_not_found", "假设场景不存在")
		}
		if err != nil {
			return nil, err
		}
		if status != "open" {
			return nil, E(409, "case_closed", "假设场景已关闭或已丢弃")
		}
		if caseStateVersion != st.StateVersion {
			return nil, E(409, "state_changed_retry", "现场数据已变化，这个假设场景已过期，请重新复制基线试算")
		}
		if err := json.Unmarshal([]byte(snapRaw), &snapshot); err != nil {
			return nil, err
		}
		basePlanID = base
		caseStatus = status
		_ = caseStatus
	} else {
		snapshotPtr, err := s.BuildSnapshot(ctx, "基线试算")
		if err != nil {
			return nil, err
		}
		snapshot = *snapshotPtr
		_ = s.DB.QueryRowContext(ctx, `SELECT id FROM plan_versions WHERE is_current=1`).Scan(&basePlanID)
	}
	if snapshot.StateVersion != st.StateVersion {
		return nil, E(409, "state_changed_retry", "排程快照已落后于现场数据，请重新试算")
	}
	snapRaw, err := json.Marshal(snapshot)
	if err != nil {
		return nil, err
	}
	batchID, err := newDocID("SB")
	if err != nil {
		return nil, err
	}
	var caseArg any
	if caseID != "" {
		caseArg = caseID
	}
	var baseArg any
	if basePlanID != "" {
		baseArg = basePlanID
	}
	jobIDs := []string{}
	err = s.withTx(ctx, func(tx *sql.Tx) error {
		cur, err := s.currentVersion(ctx, tx)
		if err != nil {
			return err
		}
		if cur != snapshot.StateVersion {
			return E(409, "state_changed_retry", "现场数据已变化，请重新试算")
		}
		for _, m := range clean {
			jobID, err := newDocID("JOB")
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO solve_jobs(id,batch_id,method,case_id,base_plan_id,state_version,snapshot_json,status,progress,created_at,created_by)
				VALUES(?,?,?,?,?,?,?,'queued',0,?,?)`, jobID, batchID, m, caseArg, baseArg, snapshot.StateVersion, string(snapRaw), nowUTC(), actorID); err != nil {
				return err
			}
			jobIDs = append(jobIDs, jobID)
		}
		return s.audit(ctx, tx, actorID, "schedule.batch.created", "solve_batch", batchID, map[string]any{"methods": clean, "case_id": caseID, "base_plan_id": basePlanID, "state_version": snapshot.StateVersion})
	})
	if err != nil {
		return nil, err
	}
	for _, id := range jobIDs {
		s.startSolveJob(id)
	}
	out := make([]SolveJobSummary, 0, len(jobIDs))
	for _, id := range jobIDs {
		j, err := s.getSolveJob(ctx, id)
		if err == nil {
			out = append(out, *j)
		}
	}
	return out, nil
}

func (s *Service) startSolveJob(jobID string) {
	ctx, cancel := context.WithCancel(context.Background())
	s.jobsMu.Lock()
	s.jobCancels[jobID] = cancel
	s.jobsMu.Unlock()
	go func() {
		defer func() {
			s.jobsMu.Lock()
			if c, ok := s.jobCancels[jobID]; ok {
				delete(s.jobCancels, jobID)
				c()
			}
			s.jobsMu.Unlock()
		}()
		jd, err := loadJobRunData(context.Background(), s.DB, jobID)
		if err != nil {
			s.finishJob(jobID, "failed", "读取求解任务失败："+err.Error(), "", 0)
			return
		}
		select {
		case s.SolveSem <- struct{}{}:
		case <-ctx.Done():
			s.finishJob(jobID, "cancelled", "用户取消排队中的求解任务", "", 0)
			return
		}
		defer func() { <-s.SolveSem }()
		// From here a running job can still be cancelled; solver process gets killed.
		res, err := s.DB.ExecContext(context.Background(), `UPDATE solve_jobs SET status='running',started_at=?,progress=15 WHERE id=? AND status='queued'`, nowUTC(), jobID)
		if err == nil {
			if n, _ := res.RowsAffected(); n == 0 {
				return
			}
		}
		var snap ScheduleSnapshot
		if err := json.Unmarshal([]byte(jd.SnapshotJSON), &snap); err != nil {
			s.finishJob(jobID, "failed", "快照 JSON 损坏："+err.Error(), "", 15)
			return
		}
		solveCtx, cancelTimeout := context.WithTimeout(ctx, time.Duration(s.Solver.withDefaults().TimeLimitSec+5)*time.Second)
		result, _, solveErr := runSolver(solveCtx, s.Solver, snap, jd.Method)
		timeout := solveCtx.Err() == context.DeadlineExceeded
		cancelTimeout()
		if ctx.Err() != nil {
			s.finishJob(jobID, "cancelled", "用户取消求解任务", "", 0)
			return
		}
		if solveErr != nil {
			msg := solveErr.Error()
			if timeout {
				msg = "求解器超过受控超时，进程已回收：" + msg
			}
			s.finishJob(jobID, "failed", msg, "", 15)
			return
		}
		if _, err := s.DB.ExecContext(context.Background(), `UPDATE solve_jobs SET progress=90 WHERE id=? AND status='running'`, jobID); err != nil {
			// Not fatal; candidate can still be recorded below.
			_ = err
		}
		candID, err := s.finalizeCandidate(jd, snap, result)
		if err != nil {
			s.finishJob(jobID, "failed", err.Error(), "", 90)
			return
		}
		s.finishJob(jobID, "succeeded", "", candID, 100)
		var v int
		_ = s.DB.QueryRowContext(context.Background(), `SELECT state_version FROM scenario_state WHERE id=1`).Scan(&v)
		s.afterChange("schedule.job.finished", "solve_job", jobID, v)
	}()
}

type jobRunData struct {
	ID, BatchID, Method, CaseID, BasePlanID string
	StateVersion                            int
	SnapshotJSON, CreatedBy                 string
}

func loadJobRunData(ctx context.Context, q Querier, id string) (*jobRunData, error) {
	var j jobRunData
	var caseID, baseID sql.NullString
	err := q.QueryRowContext(ctx, `SELECT id,batch_id,method,case_id,base_plan_id,state_version,snapshot_json,created_by FROM solve_jobs WHERE id=?`, id).
		Scan(&j.ID, &j.BatchID, &j.Method, &caseID, &baseID, &j.StateVersion, &j.SnapshotJSON, &j.CreatedBy)
	if err != nil {
		return nil, err
	}
	j.CaseID, j.BasePlanID = caseID.String, baseID.String
	return &j, nil
}

func (s *Service) finalizeCandidate(jd *jobRunData, snap ScheduleSnapshot, result ScheduleResult) (string, error) {
	if result.Feasible && result.Status != "OPTIMAL" && result.Status != "FEASIBLE" {
		return "", fmt.Errorf("solver returned invalid feasibility combination for %s", jd.ID)
	}
	candID, err := newDocID("CAND")
	if err != nil {
		return "", err
	}
	resRaw, _ := json.Marshal(result)
	statusNote := strings.Join(result.ReasonCodes, ",")
	if result.Diagnostics != "" {
		if statusNote != "" {
			statusNote += " · "
		}
		statusNote += trimForLog(result.Diagnostics)
	}
	var wt, ms any
	if result.Feasible {
		wt, ms = result.Metrics.WeightedTardiness, result.Metrics.Makespan
	}
	var caseArg, baseArg any
	if jd.CaseID != "" {
		caseArg = jd.CaseID
	}
	if jd.BasePlanID != "" {
		baseArg = jd.BasePlanID
	}
	name := fmt.Sprintf("%s · %s", snap.Name, methodLabel(jd.Method))
	err = s.withTx(context.Background(), func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(context.Background(), `INSERT INTO schedule_candidates(id,batch_id,case_id,base_plan_id,method,state_version,snapshot_json,result_json,status,feasible,optimal,weighted_tardiness,makespan,solve_ms,created_at,created_by,name,source_job_id,status_note)
			VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
			candID, jd.BatchID, caseArg, baseArg, jd.Method, jd.StateVersion, jd.SnapshotJSON, string(resRaw), result.Status,
			boolInt(result.Feasible), boolInt(result.Optimal), wt, ms, result.SolveMS, nowUTC(), jd.CreatedBy, name, jd.ID, statusNote); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	return candID, nil
}

func (s *Service) finishJob(jobID, status, errMsg, candidateID string, progress int) {
	_, _ = s.DB.ExecContext(context.Background(), `UPDATE solve_jobs SET status=?, error=?, candidate_id=CASE WHEN ?<>'' THEN ? ELSE candidate_id END, progress=?, finished_at=? WHERE id=? AND status IN ('queued','running')`,
		status, errMsg, candidateID, candidateID, progress, nowUTC(), jobID)
}

func (s *Service) CancelSolveJob(ctx context.Context, actorID, jobID string) (*SolveJobSummary, error) {
	job, err := s.getSolveJob(ctx, jobID)
	if err != nil {
		return nil, err
	}
	if job.Status != "queued" && job.Status != "running" {
		return nil, E(409, "job_not_cancellable", "求解任务已结束，当前状态："+job.Status)
	}
	s.jobsMu.Lock()
	cancel := s.jobCancels[jobID]
	s.jobsMu.Unlock()
	if cancel != nil {
		cancel()
	}
	return job, nil
}

type PublishResult struct {
	Plan         PlanVersionDetail `json:"plan"`
	PlanID       string            `json:"plan_id"`
	VersionNo    int               `json:"version_no"`
	StateVersion int               `json:"state_version"`
}

func (s *Service) PublishCandidate(ctx context.Context, actorID, candidateID string) (*PublishResult, error) {
	cd, err := s.GetCandidate(ctx, candidateID)
	if err != nil {
		return nil, err
	}
	if cd.Summary.Status == "DISCARDED" {
		return nil, E(409, "candidate_discarded", "该候选方案已撤销，不能发布")
	}
	if !cd.Summary.Feasible || (cd.Result.Status != "OPTIMAL" && cd.Result.Status != "FEASIBLE") {
		return nil, E(422, "candidate_not_feasible", "只有全部任务已排定的候选方案才能发布，当前状态："+cd.Summary.Status)
	}
	if cd.Result.Status == "OPTIMAL" && !cd.Result.Optimal {
		return nil, E(422, "invalid_candidate", "候选最优标记与求解状态不一致")
	}
	var existingPlanID string
	_ = s.DB.QueryRowContext(ctx, `SELECT id FROM plan_versions WHERE source_candidate_id=? ORDER BY version_no DESC LIMIT 1`, candidateID).Scan(&existingPlanID)
	if existingPlanID != "" {
		detail, err := s.GetPlanVersion(ctx, existingPlanID)
		if err != nil {
			return nil, err
		}
		return &PublishResult{Plan: *detail, PlanID: detail.Summary.ID, VersionNo: detail.Summary.VersionNo, StateVersion: detail.Summary.StateVersion}, nil
	}
	st, err := s.state(ctx, s.DB)
	if err != nil {
		return nil, err
	}
	if cd.Summary.StateVersion != st.StateVersion {
		return nil, E(409, "stale_schedule", "候选方案依据的状态版本已过期（现场数据或单据已变化），请重新试算；旧方案只能查看，不能覆盖当前计划")
	}
	var caseRow *PlanChange
	if cd.Summary.CaseID != "" {
		var snapRaw, changesRaw, status string
		var caseVer int
		err := s.DB.QueryRowContext(ctx, `SELECT snapshot_json,changes_json,status,state_version FROM planning_cases WHERE id=?`, cd.Summary.CaseID).Scan(&snapRaw, &changesRaw, &status, &caseVer)
		if err == sql.ErrNoRows {
			return nil, E(404, "case_not_found", "假设场景不存在")
		}
		if err != nil {
			return nil, err
		}
		if status != "open" {
			return nil, E(409, "case_closed", "假设场景已关闭")
		}
		if caseVer != st.StateVersion {
			return nil, E(409, "stale_schedule", "假设场景依据的状态版本已过期，请重新试算")
		}
		var ch PlanChange
		if err := json.Unmarshal([]byte(changesRaw), &ch); err != nil {
			return nil, err
		}
		caseRow = &ch
	}
	var planID string
	var versionNo, newVersion int
	err = s.withTx(ctx, func(tx *sql.Tx) error {
		// Check again inside the write transaction.
		curVer, err := s.currentVersion(ctx, tx)
		if err != nil {
			return err
		}
		if curVer != cd.Summary.StateVersion {
			return E(409, "stale_schedule", "现场数据已变化，请重新试算")
		}
		// Apply the hypothetical change if it has not already been materialized.
		// Down(ep)time / material delay are committed only when this version is published.
		if caseRow != nil && !caseRow.AlreadyMaterialized {
			switch caseRow.Kind {
			case "downtime":
				start, err := parseTimeValue(caseRow.StartAt)
				if err != nil {
					return err
				}
				end, err := parseTimeValue(caseRow.EndAt)
				if err != nil {
					return err
				}
				if _, err := tx.ExecContext(ctx, `INSERT INTO downtime_windows(machine_id,start_at,end_at,reason,created_at,created_by) VALUES(?,?,?,?,?,?)`,
					caseRow.MachineID, start.UTC().Format(time.RFC3339), end.UTC().Format(time.RFC3339), caseRow.Reason, st.ClockAt, actorID); err != nil {
					return err
				}
			case "material_delay":
				newT, err := parseTimeValue(caseRow.NewPromisedAt)
				if err != nil {
					return err
				}
				res, err := tx.ExecContext(ctx, `UPDATE purchase_order_lines SET promised_at=? WHERE id=?`, newT.UTC().Format(time.RFC3339), caseRow.POLineID)
				if err != nil {
					return err
				}
				if n, _ := res.RowsAffected(); n == 0 {
					return E(409, "po_line_missing", "延期采购行已不存在")
				}
			case "urgent_order":
				// Urgent-order trials are materialized at insertion time; the
				// case simply records that snapshot for reproducible comparison.
				if !caseRow.AlreadyMaterialized {
					return E(409, "urgent_not_materialized", "急单场景未物化，不能发布")
				}
			default:
				return E(400, "unsupported_case_kind", "不支持的假设类型："+caseRow.Kind)
			}
		}
		if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(version_no),0)+1 FROM plan_versions`).Scan(&versionNo); err != nil {
			return err
		}
		planID = fmt.Sprintf("PV-%04d", versionNo)
		// Update operation plans and release work orders in the same transaction.
		byID := map[string]*SnapshotTask{}
		for i := range cd.Snapshot.Tasks {
			byID[cd.Snapshot.Tasks[i].TaskID] = &cd.Snapshot.Tasks[i]
		}
		nowS := st.ClockAt
		for _, a := range cd.Result.Assignments {
			t := byID[a.TaskID]
			if t == nil {
				return E(422, "candidate_task_missing", "候选包含未知任务："+a.TaskID)
			}
			var opID int64
			err := tx.QueryRowContext(ctx, `SELECT id FROM work_order_operations WHERE work_order_id=? AND seq=?`, t.WorkOrderID, t.Seq).Scan(&opID)
			if err == sql.ErrNoRows {
				return E(422, "candidate_operation_missing", "工单工序不存在："+a.TaskID)
			}
			if err != nil {
				return err
			}
			if !t.Locked {
				startAt := timeAtRelative(anchorOfSnapshot(&cd.Snapshot), a.StartMin)
				endAt := timeAtRelative(anchorOfSnapshot(&cd.Snapshot), a.EndMin)
				if _, err := tx.ExecContext(ctx, `UPDATE work_order_operations SET planned_machine_id=?,planned_start=?,planned_end=?,planned_min=?,plan_version_id=? WHERE id=?`,
					a.MachineID, startAt, endAt, a.EndMin-a.StartMin, planID, opID); err != nil {
					return err
				}
			} else {
				if _, err := tx.ExecContext(ctx, `UPDATE work_order_operations SET plan_version_id=? WHERE id=?`, planID, opID); err != nil {
					return err
				}
			}
		}
		// Release any planned work orders that are part of this published plan.
		for _, t := range cd.Snapshot.Tasks {
			if _, err := tx.ExecContext(ctx, `UPDATE work_orders SET status='released',released_at=CASE WHEN status='planned' THEN ? ELSE released_at END WHERE id=? AND status='planned'`, nowS, t.WorkOrderID); err != nil {
				return err
			}
		}
		// Recompute state version now; the plan snapshot carries the post-publish
		// version so that copying it as a new baseline is not considered stale.
		newVersion, err = s.bumpState(ctx, tx, actorID, "plan.published", "plan_version", planID, map[string]any{
			"version_no": versionNo, "candidate_id": candidateID, "case_id": cd.Summary.CaseID, "method": cd.Summary.Method,
		})
		if err != nil {
			return err
		}
		planSnap := cd.Snapshot
		planSnap.StateVersion = newVersion
		snapRaw, err := json.Marshal(planSnap)
		if err != nil {
			return err
		}
		assignRaw, _ := json.Marshal(cd.Result.Assignments)
		metricsRaw, _ := json.Marshal(cd.Result.Metrics)
		if _, err := tx.ExecContext(ctx, `UPDATE plan_versions SET is_current=0 WHERE is_current=1`); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO plan_versions(id,version_no,name,method,snapshot_json,assignments_json,metrics_json,state_version,is_current,published_at,published_by,source_candidate_id,notes)
			VALUES(?,?,?,?,?,?,?,?,1,?,?,?,?)`,
			planID, versionNo, fmt.Sprintf("V%02d · %s", versionNo, methodLabel(cd.Summary.Method)), cd.Summary.Method, string(snapRaw), string(assignRaw), string(metricsRaw),
			newVersion, nowS, actorID, candidateID, fmt.Sprintf("由候选 %s 发布", candidateID)); err != nil {
			return err
		}
		for _, a := range cd.Result.Assignments {
			t := byID[a.TaskID]
			if t == nil {
				continue
			}
			var opID any
			var oid int64
			if err := tx.QueryRowContext(ctx, `SELECT id FROM work_order_operations WHERE work_order_id=? AND seq=?`, t.WorkOrderID, t.Seq).Scan(&oid); err == nil {
				opID = oid
			}
			anchor := anchorOfSnapshot(&cd.Snapshot)
			if _, err := tx.ExecContext(ctx, `INSERT INTO plan_assignments(plan_version_id,task_id,operation_id,work_order_id,order_id,item_id,machine_id,start_min,end_min,start_at,end_at,locked)
				VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`, planID, a.TaskID, opID, t.WorkOrderID, t.OrderID, t.ItemID, a.MachineID, a.StartMin, a.EndMin,
				timeAtRelative(anchor, a.StartMin), timeAtRelative(anchor, a.EndMin), boolInt(t.Locked)); err != nil {
				return err
			}
		}
		if cd.Summary.CaseID != "" {
			if _, err := tx.ExecContext(ctx, `UPDATE planning_cases SET status='closed' WHERE id=?`, cd.Summary.CaseID); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	s.afterChange("plan.published", "plan_version", planID, newVersion)
	detail, err := s.GetPlanVersion(ctx, planID)
	if err != nil {
		return nil, err
	}
	return &PublishResult{Plan: *detail, PlanID: planID, VersionNo: versionNo, StateVersion: newVersion}, nil
}

func anchorOfSnapshot(snap *ScheduleSnapshot) time.Time {
	a, _ := parseTimeValue(snap.TimeOrigin)
	return a
}

func (s *Service) DiscardCandidate(ctx context.Context, actorID, candidateID string) (*CandidateSummary, error) {
	var published int
	if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM plan_versions WHERE source_candidate_id=?`, candidateID).Scan(&published); err != nil {
		return nil, err
	}
	if published > 0 {
		return nil, E(409, "candidate_published", "已发布过的候选方案不能撤销；它属于已固化版本")
	}
	res, err := s.DB.ExecContext(ctx, `UPDATE schedule_candidates SET status='DISCARDED', status_note=CASE WHEN status_note='' THEN '用户撤销未发布方案' ELSE status_note||'；用户撤销未发布方案' END WHERE id=? AND status<>'DISCARDED'`, candidateID)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		// If candidate does not exist distinguish from already discarded.
		cs, err := s.listCandidateSummaries(ctx, candidateID)
		if err != nil {
			return nil, err
		}
		if len(cs) == 0 {
			return nil, E(404, "candidate_not_found", "排程候选方案不存在")
		}
		return &cs[0], nil
	}
	_ = s.audit(ctx, s.DB, actorID, "schedule.candidate.discarded", "schedule_candidate", candidateID, map[string]any{"note": "撤销未发布方案，不影响已发布计划"})
	cs, err := s.listCandidateSummaries(ctx, candidateID)
	if err != nil || len(cs) == 0 {
		return nil, err
	}
	var v int
	_ = s.DB.QueryRowContext(ctx, `SELECT state_version FROM scenario_state WHERE id=1`).Scan(&v)
	s.afterChange("schedule.candidate.discarded", "schedule_candidate", candidateID, v)
	return &cs[0], nil
}

var badJSON = json.RawMessage("{}")
