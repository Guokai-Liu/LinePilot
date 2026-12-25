package linepilot

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

func (s *Service) Export(ctx context.Context, kind, format string) ([]byte, string, string, error) {
	format = strings.ToLower(strings.TrimSpace(format))
	if format == "" {
		format = "csv"
	}
	switch kind {
	case "orders":
		if format != "csv" {
			return nil, "", "", E(400, "unsupported_format", "订单导出仅支持 CSV")
		}
		orders, err := s.ListOrders(ctx)
		if err != nil {
			return nil, "", "", err
		}
		records := [][]string{append([]string(nil), orderCSVColumns...)}
		for _, o := range orders {
			if o.Status == "draft" || o.Status == "cancelled" {
				continue
			}
			for _, l := range o.Lines {
				records = append(records, []string{o.ID, o.Customer, strconv.Itoa(l.LineNo), l.ItemID, strconv.Itoa(l.Qty), o.DueAt, strconv.Itoa(o.PriorityWeight)})
			}
		}
		body, err := csvSafe(records)
		if err != nil {
			return nil, "", "", err
		}
		return body, "linepilot-orders.csv", "text/csv; charset=utf-8", nil
	case "mrp":
		if format != "csv" {
			return nil, "", "", E(400, "unsupported_format", "MRP 欠料表仅支持 CSV")
		}
		run, err := s.LatestMRPRun(ctx)
		if err != nil {
			return nil, "", "", err
		}
		if run == nil {
			return nil, "", "", E(409, "no_mrp", "尚无 MRP 运行，不能导出欠料表")
		}
		records := [][]string{{"run_id", "item_id", "item_name", "bucket_at", "gross_req", "safety_stock", "on_hand", "reserved", "quarantine", "inbound_qty", "released_supply", "shortage", "net_req", "planned_receipt", "planned_release_at", "projected_balance", "expedite"}}
		for _, r := range run.Rows {
			records = append(records, []string{run.ID, r.ItemID, r.ItemName, r.BucketAt, strconv.Itoa(r.GrossReq), strconv.Itoa(r.SafetyStock), strconv.Itoa(r.OnHand), strconv.Itoa(r.Reserved), strconv.Itoa(r.Quarantine), strconv.Itoa(r.InboundQty), strconv.Itoa(r.ReleasedSupply), strconv.Itoa(r.Shortage), strconv.Itoa(r.NetReq), strconv.Itoa(r.PlannedReceipt), r.PlannedReleaseAt, strconv.Itoa(r.ProjectedBalance), strconv.FormatBool(r.Expedite)})
		}
		body, err := csvSafe(records)
		if err != nil {
			return nil, "", "", err
		}
		return body, "linepilot-mrp-shortage.csv", "text/csv; charset=utf-8", nil
	case "workorders":
		if format != "csv" {
			return nil, "", "", E(400, "unsupported_format", "工单日报仅支持 CSV")
		}
		wos, err := s.ListWorkOrders(ctx)
		if err != nil {
			return nil, "", "", err
		}
		records := [][]string{{"work_order_id", "order_id", "item_id", "item_name", "qty", "due_at", "priority_weight", "status", "qualified_qty", "received_qty", "next_action"}}
		for _, w := range wos {
			records = append(records, []string{w.ID, w.OrderID, w.ItemID, w.ItemName, strconv.Itoa(w.Qty), w.DueAt, strconv.Itoa(w.PriorityWeight), w.Status, strconv.Itoa(w.QualifiedQty), strconv.Itoa(w.ReceivedQty), w.NextAction})
		}
		body, err := csvSafe(records)
		if err != nil {
			return nil, "", "", err
		}
		return body, "linepilot-workorders.csv", "text/csv; charset=utf-8", nil
	case "plan":
		if format != "csv" {
			return nil, "", "", E(400, "unsupported_format", "计划单仅支持 CSV")
		}
		plan, err := s.CurrentPlan(ctx)
		if err != nil {
			return nil, "", "", err
		}
		if plan == nil {
			return nil, "", "", E(409, "no_published_plan", "尚无已发布计划，不能导出计划单")
		}
		taskByID := map[string]SnapshotTask{}
		for _, t := range plan.Snapshot.Tasks {
			taskByID[t.TaskID] = t
		}
		records := [][]string{{"plan_version_id", "version_no", "order_id", "work_order_id", "task_id", "operation_seq", "operation_name", "item_id", "machine_id", "start_min", "end_min", "start_at", "end_at", "locked"}}
		for _, a := range plan.Assignments {
			t := taskByID[a.TaskID]
			records = append(records, []string{plan.Summary.ID, strconv.Itoa(plan.Summary.VersionNo), t.OrderID, t.WorkOrderID, a.TaskID, strconv.Itoa(t.Seq), t.Name, t.ItemID, a.MachineID, strconv.Itoa(a.StartMin), strconv.Itoa(a.EndMin), timeAtRelative(mustTime(plan.Snapshot.TimeOrigin), a.StartMin), timeAtRelative(mustTime(plan.Snapshot.TimeOrigin), a.EndMin), strconv.FormatBool(t.Locked)})
		}
		body, err := csvSafe(records)
		if err != nil {
			return nil, "", "", err
		}
		return body, fmt.Sprintf("linepilot-plan-%s.csv", plan.Summary.ID), "text/csv; charset=utf-8", nil
	case "review":
		if format != "md" && format != "markdown" {
			return nil, "", "", E(400, "unsupported_format", "复盘导出仅支持 Markdown（format=md）")
		}
		body, err := s.buildReviewMarkdown(ctx)
		if err != nil {
			return nil, "", "", err
		}
		return body, "linepilot-review.md", "text/markdown; charset=utf-8", nil
	default:
		return nil, "", "", E(404, "export_kind_unknown", "未知导出类型："+kind)
	}
}

func mustTime(s string) time.Time {
	t, _ := parseTimeValue(s)
	return t
}

func formatLocalTime(ts string, loc *time.Location) string {
	if ts == "" {
		return "—"
	}
	t, err := parseTimeValue(ts)
	if err != nil {
		return ts
	}
	return t.In(loc).Format("2006-01-02 15:04")
}

func planOrderCompletion(snap *ScheduleSnapshot, assignments []Assignment) (map[string]int, map[string]int) {
	ends := map[string]int{}
	for _, a := range assignments {
		ends[a.TaskID] = a.EndMin
	}
	completion := map[string]int{}
	for _, o := range snap.Orders {
		c := 0
		for _, tid := range o.TerminalTaskIDs {
			if ends[tid] > c {
				c = ends[tid]
			}
		}
		completion[o.OrderID] = c
	}
	return completion, map[string]int{"due": 0}
}

func (s *Service) buildReviewMarkdown(ctx context.Context) ([]byte, error) {
	plan, err := s.CurrentPlan(ctx)
	if err != nil {
		return nil, err
	}
	if plan == nil {
		return nil, E(409, "no_published_plan", "尚无已发布计划，不能生成复盘")
	}
	st, err := s.state(ctx, s.DB)
	if err != nil {
		return nil, err
	}
	loc, _ := loadLocation(st.Timezone)
	planList, err := s.ListPlanVersions(ctx)
	if err != nil {
		return nil, err
	}
	var prev *PlanVersionDetail
	for _, p := range planList {
		if p.VersionNo == plan.Summary.VersionNo-1 {
			prev, _ = s.GetPlanVersion(ctx, p.ID)
			break
		}
	}
	cand, _ := s.GetCandidate(ctx, plan.Summary.SourceCandidateID)
	var b strings.Builder
	b.WriteString("# LinePilot 计划复盘\n\n")
	b.WriteString(fmt.Sprintf("- 场景：%s\n- 业务时钟：%s（%s）\n- 复盘生成：%s\n- 已发布计划：%s · %s\n- 发布人：%s · 发布时间：%s\n\n", st.Name, formatLocalTime(st.ClockAt, loc), st.Timezone, formatLocalTime(nowUTC(), loc), plan.Summary.ID, plan.Summary.Name, plan.Summary.PublishedBy, formatLocalTime(plan.Summary.PublishedAt, loc)))
	b.WriteString("## 选用方案\n\n")
	b.WriteString(fmt.Sprintf("- 方法：%s\n- 求解状态：%s\n- 加权总拖期：%d 分钟\n- 最大完工时间：%d 分钟\n- 按期订单：%d / %d\n- 任务：%d / %d 已排\n", methodLabel(plan.Summary.Method), func() string {
		if cand != nil {
			return cand.Result.Status
		}
		return "历史版本（无求解状态快照）"
	}(), plan.Summary.Metrics.WeightedTardiness, plan.Summary.Metrics.Makespan, plan.Summary.Metrics.OnTimeOrders, plan.Summary.Metrics.TotalOrders, plan.Summary.Metrics.ScheduledTasks, plan.Summary.Metrics.TotalTasks))
	if cand != nil && cand.Result.Status == "OPTIMAL" {
		b.WriteString("- 最优性：CP-SAT 在给定预算内证明最优（固定线程数与随机种子记录在候选方案中）。\n")
	} else {
		b.WriteString("- 最优性：未证明最优；请结合状态列与求解预算谨慎解读。\n")
	}
	b.WriteString("\n## 未排原因与待料\n\n")
	if cand != nil && !cand.Result.Feasible {
		b.WriteString("- 求解未得到完整可行计划，状态：" + cand.Result.Status + "\n")
		if len(cand.Result.ReasonCodes) > 0 {
			b.WriteString("- 原因码：" + strings.Join(cand.Result.ReasonCodes, "、") + "\n")
		}
		if cand.Result.Diagnostics != "" {
			b.WriteString("- 诊断：" + strings.ReplaceAll(cand.Result.Diagnostics, "\n", " ") + "\n")
		}
	} else {
		b.WriteString("- 无漏排：当前版本快照中的全部任务均已分配设备与时间。\n")
	}
	blocked := []string{}
	for _, w := range plan.Snapshot.WorkOrders {
		if w.MaterialBlocked {
			parts := []string{}
			for _, m := range w.Materials {
				if m.Blocked {
					parts = append(parts, fmt.Sprintf("%s 缺 %d（%s）", m.ItemName, m.QtyShort, m.BlockedReason))
				}
			}
			blocked = append(blocked, w.WorkOrderID+": "+strings.Join(parts, "；"))
		}
	}
	if len(blocked) > 0 {
		b.WriteString("- 快照内待料工单：" + strings.Join(blocked, " | ") + "\n")
	} else {
		b.WriteString("- 快照内没有待料工单；确认在途与现场可领用的区分见计划发布时的物料快照。\n")
	}
	b.WriteString("\n## 变更影响（相对上一已发布版本）\n\n")
	if prev == nil {
		b.WriteString("- 这是首个已发布版本，无上一版可直接比较。\n")
	} else {
		prevAssign := map[string]Assignment{}
		for _, a := range prev.Assignments {
			prevAssign[a.TaskID] = a
		}
		curAssign := map[string]Assignment{}
		for _, a := range plan.Assignments {
			curAssign[a.TaskID] = a
		}
		changed, added, removed := 0, 0, 0
		for id, a := range curAssign {
			p, ok := prevAssign[id]
			if !ok {
				added++
			} else if p.MachineID != a.MachineID || p.StartMin != a.StartMin || p.EndMin != a.EndMin {
				changed++
			}
		}
		for id := range prevAssign {
			if _, ok := curAssign[id]; !ok {
				removed++
			}
		}
		b.WriteString(fmt.Sprintf("- 工单任务变更：%d 个改期/换机，%d 个新增，%d 个不再存在于新快照；%d 个保持原时段。\n", changed, added, removed, len(curAssign)-changed-added))
		prevComp, _ := planOrderCompletion(&prev.Snapshot, prev.Assignments)
		curComp, _ := planOrderCompletion(&plan.Snapshot, plan.Assignments)
		orderChanges := []string{}
		for _, o := range plan.Snapshot.Orders {
			if pc, ok := prevComp[o.OrderID]; ok {
				if cc, ok := curComp[o.OrderID]; ok && pc != cc {
					delta := cc - pc
					orderChanges = append(orderChanges, fmt.Sprintf("%s 完工 %+d 分钟（%s → %s）", o.OrderID, delta, formatLocalTime(timeAtRelative(mustTime(plan.Snapshot.TimeOrigin), pc), loc), formatLocalTime(timeAtRelative(mustTime(plan.Snapshot.TimeOrigin), cc), loc)))
				}
			}
		}
		if len(orderChanges) > 0 {
			b.WriteString("- 订单完工变化：" + strings.Join(orderChanges, "；") + "。\n")
		} else {
			b.WriteString("- 订单级完工时间没有变化。\n")
		}
	}
	b.WriteString("\n## 风险与预警\n\n")
	sum, aerr := s.AnalyticsSummary(ctx, url.Values{})
	if aerr == nil {
		if len(sum.Alerts) == 0 {
			b.WriteString("- 当前规则未发现未关闭预警。\n")
		}
		for _, al := range sum.Alerts {
			b.WriteString(fmt.Sprintf("- [%s] %s：%s（关闭依据：%s）\n", al.Severity, al.Title, al.Evidence, al.Closure))
		}
		b.WriteString(fmt.Sprintf("\n## 实际结果快照\n\n- 已到期订单：%d；按期足量：%d；逾期：%d；尚未到期：%d。\n- 工单齐套：%d/%d；首次完工检验合格率：%.1f%%。\n- 当前可用库存：%d 件；冻结批次：%d；低于安全库存物料：%d。\n", sum.Delivery.DueOrders, sum.Delivery.OnTimeInFull, sum.Delivery.LateOrders, sum.Delivery.NotDueOrders, sum.Kitting.KittedWorkOrders, sum.Kitting.OpenWorkOrders, ptrOrZero(sum.Quality.FirstPassYieldPct), sum.Inventory.TotalAvailableQty, sum.Inventory.FrozenLotCount, sum.Inventory.BelowSafetyCount))
	} else {
		b.WriteString("- 统计快照暂不可用：" + aerr.Error() + "\n")
	}
	b.WriteString("\n## 口径与限制\n\n")
	b.WriteString("- 时间以场景时区显示，业务日不随系统日期变化；发货只计合格入可用库存后的发出数量。\n")
	b.WriteString("- 计划指标来自已发布计划快照；实际指标来自已发生的单据流水。计划达交不等于实际达交。\n")
	b.WriteString("- 设备指标是计划负荷率，不是 OEE；原型未接入真实 PLC、真实仓储或财务系统。\n")
	b.WriteString("- 这是合成仿真复盘，不能作为任何企业的真实收益承诺。\n")
	return []byte(b.String()), nil
}

func ptrOrZero(p *float64) float64 {
	if p == nil {
		return 0
	}
	return *p
}

var _ = sql.ErrNoRows
var _ = http.StatusOK
var _ = sort.Strings
