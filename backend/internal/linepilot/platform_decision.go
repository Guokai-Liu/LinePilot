package linepilot

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"sort"
	"strings"
	"time"
)

type engineEnvelope struct {
	OK     bool                            `json:"ok"`
	Action string                          `json:"action"`
	Result json.RawMessage                 `json:"result"`
	Error  *struct{ Code, Message string } `json:"error"`
}

func (p *Platform) runDecisionEngine(ctx context.Context, action string, spec any) (json.RawMessage, error) {
	raw, err := json.Marshal(spec)
	if err != nil {
		return nil, err
	}
	ec, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ec, p.Solver.Python, p.EnginePath, action)
	cmd.Stdin = bytes.NewReader(raw)
	var out, errb bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errb
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("decision engine failed (%s): %v %s", action, err, truncateString(errb.String(), 400))
	}
	var env engineEnvelope
	if err := json.Unmarshal(out.Bytes(), &env); err != nil {
		return nil, fmt.Errorf("decision engine returned invalid JSON: %v", err)
	}
	if !env.OK {
		if env.Error != nil {
			return nil, fmt.Errorf("%s: %s", env.Error.Code, env.Error.Message)
		}
		return nil, fmt.Errorf("decision engine error")
	}
	return env.Result, nil
}

func salesDemandDaily(total, days int) []int {
	out := make([]int, days)
	if days <= 0 {
		return out
	}
	q := total / days
	r := total - q*days
	for i := 0; i < days; i++ {
		out[i] = q
		if i < r {
			out[i]++
		}
	}
	return out
}
func inventoryFor(data *WorkspaceData, store, sku string) (InventoryRec, bool) {
	for _, inv := range data.Inventory {
		if inv.StoreID == store && inv.SKU == sku {
			return inv, true
		}
	}
	return InventoryRec{}, false
}
func dayIndexFrom(asOf, dateStr, tz string) int {
	a, e := parseLooseDate(asOf, tz)
	if e != nil {
		return -1
	}
	d, e := parseLooseDate(dateStr, tz)
	if e != nil {
		return -1
	}
	baseDate := time.Date(a.Year(), a.Month(), a.Day(), 0, 0, 0, 0, a.Location())
	b := time.Date(d.Year(), d.Month(), d.Day(), 0, 0, 0, 0, a.Location())
	return int(b.Sub(baseDate).Hours() / 24)
}

// salesSimSpec builds the SimPy input from the current data version + forecast
// model. `arrival_policy=version` means "no new purchase: only existing
// in-transit"; `budget_order` adds the budget-allocated suggested purchase at
// lead-time day. The policy is echoed in the result and never inferred by the UI.
func salesSimSpec(data *WorkspaceData, params map[string]any) (map[string]any, error) {
	rr, err := ReplenishSales(data, params)
	if err != nil {
		return nil, err
	}
	asOf := rr.AsOfDate
	policy := strings.TrimSpace(asString(params["arrival_policy"]))
	if policy == "" {
		policy = "version"
	}
	if policy != "version" && policy != "budget_order" {
		return nil, E(400, "invalid_arrival_policy", "arrival_policy 只能是 version（不新增采购）或 budget_order（按预算新增采购）")
	}
	series := []map[string]any{}
	maxDays := 0
	for _, row := range rr.Rows {
		h := row.HorizonDays
		if h <= 0 {
			h = 3
		}
		if h > maxDays {
			maxDays = h
		}
		demand := salesDemandDaily(row.ForecastRounded, h)
		arrivals := []map[string]any{}
		for _, ib := range row.Inbound {
			di := dayIndexFrom(asOf, ib.PromisedDate, data.Timezone)
			if di >= 0 && di < h {
				arrivals = append(arrivals, map[string]any{"day_index": di, "qty": ib.Qty, "id": ib.ID, "label": ib.ID})
			}
		}
		newOrderUnits := 0
		if policy == "budget_order" {
			inv, _ := inventoryFor(data, row.StoreID, row.SKU)
			qty := row.SuggestedUnits
			if rr.BudgetLimit != nil {
				// The replenishment layer and simulation/risk must share ONE
				// allocation. With a budget present only BudgetAppliedUnits is
				// allowed to arrive: a zero budget or cost_unknown row has 0
				// applied units and therefore must not become a phantom PO.
				qty = row.BudgetAppliedUnits
			}
			// With no budget limit there is no allocation constraint; the
			// suggested plan quantity remains the explicit planning scenario.
			if qty > 0 {
				di := inv.LeadTimeDays
				if di < 0 {
					di = 0
				}
				if di < h {
					arrivals = append(arrivals, map[string]any{"day_index": di, "qty": qty, "id": "SIM-NEW-PO", "label": "按预算新增采购"})
					newOrderUnits = qty
				}
			}
		}
		series = append(series, map[string]any{"store_id": row.StoreID, "sku": row.SKU, "initial_available": row.Available, "demand_daily": demand, "arrivals": arrivals, "lost_sales": data.Assumptions.LostSales, "start_date": asOf, "new_order_units": newOrderUnits, "budget_applied_units": row.BudgetAppliedUnits, "suggested_units": row.SuggestedUnits})
	}
	if len(series) == 0 {
		return nil, E(400, "no_series", "没有可模拟的库存序列")
	}
	spec := map[string]any{"start_date": asOf, "days": maxDays, "series": series, "arrival_policy": policy, "lost_sales": data.Assumptions.LostSales, "budget_scope": rr.BudgetScope, "budget_allocation_order": rr.BudgetAllocationOrder}
	if data.Assumptions.BudgetLimit != nil {
		spec["budget_limit"] = *data.Assumptions.BudgetLimit
	}
	return spec, nil
}

func (p *Platform) computeSimulateSales(ctx context.Context, data *WorkspaceData, params map[string]any) (any, *JobError) {
	spec, err := salesSimSpec(data, params)
	if err != nil {
		return nil, jobErr("sales_sim_spec", err.Error(), false)
	}
	raw, err := p.runDecisionEngine(ctx, "simulate_sales", spec)
	if err != nil {
		return nil, jobErr("sales_simulation_failed", err.Error(), false)
	}
	var res any
	if err := json.Unmarshal(raw, &res); err != nil {
		return nil, jobErr("engine_response", err.Error(), false)
	}
	return res, nil
}

func (p *Platform) computeRiskSales(ctx context.Context, data *WorkspaceData, params map[string]any) (any, *JobError) {
	spec, err := salesSimSpec(data, params)
	if err != nil {
		return nil, jobErr("sales_sim_spec", err.Error(), false)
	}
	// Pass modelled demand and arrivals (not UI-supplied raw plans) to the paired sampler.
	var base map[string]any
	if err := json.Unmarshal(mustBytes(spec), &base); err != nil {
		return nil, jobErr("sales_sim_spec", err.Error(), false)
	}
	risk := map[string]any{"series": base["series"], "start_date": base["start_date"], "samples": 100, "seed": 42, "demand_cv": 0.2, "delay_prob": 0.25, "max_delay_days": 2, "stockout_penalty": 20.0, "purchase_cost": 50.0, "arrival_policy": base["arrival_policy"], "budget_scope": base["budget_scope"], "source": "synthetic assumptions: demand CV 20%, delay probability 25%, stockout penalty 20/unit"}
	for _, k := range []string{"samples", "seed", "demand_cv", "delay_prob", "max_delay_days", "stockout_penalty", "purchase_cost"} {
		if v, ok := params[k]; ok {
			risk[k] = v
		}
	}
	if s, ok := params["strategies"].([]any); ok {
		risk["strategies"] = s
	}
	raw, err := p.runDecisionEngine(ctx, "risk_sales", risk)
	if err != nil {
		return nil, jobErr("risk_sales_failed", err.Error(), false)
	}
	var res any
	if err := json.Unmarshal(raw, &res); err != nil {
		return nil, jobErr("engine_response", err.Error(), false)
	}
	return res, nil
}
func mustBytes(v any) []byte { b, _ := json.Marshal(v); return b }

// ---- manufacturing: workspace -> execution-consequence spec ----
func workspaceFactoryTasks(data *WorkspaceData) ([]map[string]any, error) {
	// Minimal net expansion + route tasks for the demo workspace and simple imports.
	// For each order, compute gross demands recursively using BOM; subtract on-hand once
	// via a FIFO pool (order by due date); create make work-orders for shortage and
	// explode their routes into task graph. This is not V1 schedule publishing.
	type node struct {
		item   string
		qty    int
		due    string
		order  string
		weight int
	}
	onHand := map[string]int{}
	for _, it := range data.Items {
		onHand[it.ItemID] = it.OnHand + it.SafetyStock*0 /* safety is target, not hard supply */
	}
	for _, po := range data.OpenPOs {
		_ = po
	} // current open POs are considered available separately below
	// Treat all stock + open POs promised before each order's prep time as available in a simplified global pool.
	loc := time.UTC
	if l, e := time.LoadLocation(data.Timezone); e == nil {
		loc = l
	}
	_ = loc
	byItem := map[string][]BOMLink{}
	for _, b := range data.BOM {
		byItem[b.ParentItem] = append(byItem[b.ParentItem], b)
	}
	routesBy := map[string][]RouteOp{}
	for _, r := range data.Routes {
		routesBy[r.ItemID] = append(routesBy[r.ItemID], r)
	}
	readyT, _ := parseLooseDate(data.Assumptions.SharedMaterialReadyAt, data.Timezone)
	if readyT.IsZero() {
		readyT, _ = parseLooseDate(data.SnapshotAt, data.Timezone)
	}
	if readyT.IsZero() {
		t, _ := time.ParseInLocation("2006-01-02", data.AsOfDate, loc)
		readyT = t
	}
	// starting point: first production minute = ready time relative to 00:00 local of asOf
	startBase := time.Date(readyT.Year(), readyT.Month(), readyT.Day(), 0, 0, 0, 0, loc)
	if data.SnapshotAt != "" {
		if t, e := parseLooseDate(data.SnapshotAt, data.Timezone); e == nil {
			startBase = time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, loc)
		}
	}
	_ = startBase
	orders := append([]WorkDemand(nil), data.Orders...)
	sort.SliceStable(orders, func(i, j int) bool { return orders[i].DueAt < orders[j].DueAt })
	// Pool availability (on hand). We allocate in order; supply from open POs before the order due is added to pool as usable.
	openPool := 0
	for _, po := range data.OpenPOs {
		q := po.Qty - po.ReceivedQty
		if q > 0 {
			openPool += q
		}
	}
	// We only model the IC shortage-critical chain generically by BOM: make requirement = max(0, gross - stock), then recursively add components.
	needMap := map[string]int{}
	needOrder := map[string]string{}
	var explode func(item string, qty int, oid string)
	explode = func(item string, qty int, oid string) {
		if qty <= 0 {
			return
		}
		use := onHand[item]
		if use > qty {
			use = qty
		}
		onHand[item] -= use
		qty -= use
		if qty <= 0 {
			return
		}
		needMap[item] += qty
		if needOrder[item] == "" {
			needOrder[item] = oid
		}
		lines := byItem[item]
		for _, l := range lines {
			explode(l.ChildItem, qty*l.QtyPer, oid)
		}
	}
	for _, o := range orders {
		explode(o.ItemID, o.Qty, o.OrderID)
	}
	if openPool > 0 {
		for item, need := range needMap {
			if need <= 0 {
				continue
			}
			use := openPool
			if use > need {
				use = need
			}
			openPool -= use
			needMap[item] -= use
		}
	}
	// build tasks: make work-orders for needed items (positive) plus their routes; also create all route ops for required make items.
	tasks := []map[string]any{}
	machines := []string{}
	mset := map[string]bool{}
	for _, m := range data.Machines {
		machines = append(machines, m.ID)
		mset[m.ID] = true
	}
	sort.Strings(machines)
	// work centers to candidate machines
	wcMachines := map[string][]string{}
	for _, m := range data.Machines {
		wcMachines[m.WorkCenterID] = append(wcMachines[m.WorkCenterID], m.ID)
	}
	seqCounter := 0
	// We need make work orders for every make item with net need (including components of needed make items that were exploded and counted).
	makeItems := []string{}
	for it, q := range needMap {
		if q <= 0 {
			continue
		}
		for _, mi := range data.Items {
			if mi.ItemID == it && mi.Kind == "make" {
				makeItems = append(makeItems, it)
			}
		}
	}
	sort.Strings(makeItems)
	for _, item := range makeItems {
		ops := append([]RouteOp(nil), routesBy[item]...)
		if len(ops) == 0 {
			continue
		}
		sort.Slice(ops, func(i, j int) bool { return ops[i].Seq < ops[j].Seq })
		var pred []string
		wo := "SIMWO-" + item
		for _, op := range ops {
			seqCounter++
			tid := fmt.Sprintf("%s:%d", wo, op.Seq)
			durs := map[string]any{}
			for _, m := range wcMachines[op.WorkCenterID] {
				speed := 100
				for _, mm := range data.Machines {
					if mm.ID == m {
						speed = mm.SpeedPct
					}
				}
				d := operationDuration(op.SetupMin, op.RunMinPerUnit, needMap[item], speed)
				durs[m] = d
			}
			cands := wcMachines[op.WorkCenterID]
			if len(cands) == 0 {
				continue
			}
			tasks = append(tasks, map[string]any{"task_id": tid, "order_id": firstOrderForItem(needOrder, item, orders), "name": op.Name, "work_center_id": op.WorkCenterID, "options": func() []map[string]any {
				o := []map[string]any{}
				for _, m := range cands {
					o = append(o, map[string]any{"machine_id": m, "duration": durs[m]})
				}
				return o
			}(), "predecessors": append([]string(nil), pred...), "ready_min": 0})
			pred = []string{tid}
		}
	}
	// map to canonical fields
	outTasks := []map[string]any{}
	for _, t := range tasks {
		outTasks = append(outTasks, tasksMap(t))
	}
	outOrders := []map[string]any{}
	for _, o := range orders {
		due, _ := parseLooseDate(o.DueAt, data.Timezone)
		letBase := startBase
		minutes := int(due.Sub(letBase).Minutes())
		if minutes < 0 {
			minutes = 0
		}
		outOrders = append(outOrders, map[string]any{"order_id": o.OrderID, "due_min": minutes, "weight": o.PriorityWeight})
	}
	_ = seqCounter
	return append([]map[string]any{}, map[string]any{"tasks": outTasks, "machines": machines, "orders": outOrders, "horizon_min": 20160, "note": "V3 simplified workspace factory simulation; planning is an independent CP-SAT step in V1; this spec is only for execution-consequence DES."}), nil
}

func firstOrderForItem(needOrder map[string]string, item string, orders []WorkDemand) string {
	if o := needOrder[item]; o != "" {
		return o
	}
	if len(orders) > 0 {
		return orders[0].OrderID
	}
	return ""
}
func tasksMap(t map[string]any) map[string]any { return t }

var _ = strings.TrimSpace
