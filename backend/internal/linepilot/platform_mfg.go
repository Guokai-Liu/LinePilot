package linepilot

import (
	"fmt"
	"strings"
	"time"
)

// buildManufacturingSpec converts a WorkspaceData snapshot into the documented,
// deterministic input contract for solver/manufacturing_engine.py. All times
// are integer minutes from local midnight of as_of_date, so the engine performs
// no timezone guessing and no database/network access.
func buildManufacturingSpec(d *WorkspaceData) (map[string]any, error) {
	if len(d.Orders) == 0 || len(d.BOM) == 0 || len(d.Items) == 0 {
		return nil, E(400, "manufacturing_data_missing", "制造精排需要订单、BOM 与物料主数据")
	}
	if len(d.Routes) == 0 || len(d.Shifts) == 0 || len(d.Machines) == 0 {
		c := d.MfgCapability()
		return nil, E(400, "manufacturing_not_ready", "制造有限产能未就绪，缺："+strings.Join(c.Missing, ", "))
	}
	tz := d.Timezone
	if tz == "" {
		tz = "Asia/Shanghai"
	}
	loc, err := time.LoadLocation(tz)
	if err != nil {
		loc = time.UTC
	}
	asOf := d.AsOfDate
	if asOf == "" {
		asOf = time.Now().In(loc).Format("2006-01-02")
	}
	origin, err := time.ParseInLocation("2006-01-02", asOf, loc)
	if err != nil {
		return nil, E(400, "invalid_as_of", "as_of_date 无效")
	}
	toMin := func(t time.Time) int { return int(t.Sub(origin).Minutes()) }
	dueTime := d.Assumptions.DueTimeOfDay
	if dueTime == "" {
		dueTime = "16:00"
	}
	dueHH, dueMM := 16, 0
	if parts := strings.Split(dueTime, ":"); len(parts) == 2 {
		_, _ = fmt.Sscanf(parts[0], "%d", &dueHH)
		_, _ = fmt.Sscanf(parts[1], "%d", &dueMM)
	}
	parseDue := func(s string) time.Time {
		t, e := parseLooseDate(s, tz)
		if e != nil {
			return origin
		}
		if !strings.ContainsAny(s, "T:") {
			return time.Date(t.Year(), t.Month(), t.Day(), dueHH, dueMM, 0, 0, loc)
		}
		return t.In(loc)
	}
	baseReady := origin
	if d.Assumptions.SharedMaterialReadyAt != "" {
		if t, e := parseLooseDate(d.Assumptions.SharedMaterialReadyAt, tz); e == nil {
			baseReady = t
		}
	}
	if d.SnapshotAt != "" {
		if t, e := parseLooseDate(d.SnapshotAt, tz); e == nil && t.After(baseReady) {
			baseReady = t
		}
	}
	orders := make([]map[string]any, 0, len(d.Orders))
	for _, o := range d.Orders {
		due := parseDue(o.DueAt)
		w := o.PriorityWeight
		if w <= 0 {
			w = 1
		}
		orders = append(orders, map[string]any{"order_id": o.OrderID, "item_id": o.ItemID, "qty": o.Qty, "due_at": o.DueAt, "due_min": toMin(due), "weight": w})
	}
	items := make([]map[string]any, 0, len(d.Items))
	for _, it := range d.Items {
		kind := strings.ToLower(strings.TrimSpace(it.Kind))
		if kind != "make" {
			kind = "buy"
		}
		items = append(items, map[string]any{"item_id": it.ItemID, "name": it.Name, "kind": kind, "on_hand": it.OnHand, "safety_stock": it.SafetyStock, "unit_cost": it.UnitCost, "lead_time_days": it.LeadTimeDays, "min_order_qty": it.MinOrderQty, "pack_multiple": it.PackMultiple})
	}
	bom := make([]map[string]any, 0, len(d.BOM))
	for _, b := range d.BOM {
		bom = append(bom, map[string]any{"parent_item": b.ParentItem, "child_item": b.ChildItem, "qty_per": b.QtyPer})
	}
	pos := make([]map[string]any, 0, len(d.OpenPOs))
	for _, po := range d.OpenPOs {
		t, _ := parseLooseDate(po.PromisedAt, tz)
		q := po.Qty - po.ReceivedQty
		if q < 0 {
			q = 0
		}
		pos = append(pos, map[string]any{"line_id": po.LineID, "item_id": po.ItemID, "qty": q, "promised_at": po.PromisedAt, "promised_min": toMin(t)})
	}
	routes := make([]map[string]any, 0, len(d.Routes))
	for _, r := range d.Routes {
		routes = append(routes, map[string]any{"item_id": r.ItemID, "seq": r.Seq, "name": r.Name, "work_center_id": r.WorkCenterID, "setup_min": r.SetupMin, "run_min_per_unit": r.RunMinPerUnit})
	}
	shifts := make([]map[string]any, 0, len(d.Shifts))
	for _, s := range d.Shifts {
		shifts = append(shifts, map[string]any{"id": s.ID, "name": s.Name, "start_min": s.StartMin, "end_min": s.EndMin, "weekdays": s.Weekdays})
	}
	machines := make([]map[string]any, 0, len(d.Machines))
	for _, m := range d.Machines {
		machines = append(machines, map[string]any{"id": m.ID, "name": m.Name, "work_center_id": m.WorkCenterID, "speed_pct": m.SpeedPct})
	}
	downtime := make([]map[string]any, 0, len(d.Downtime))
	for _, x := range d.Downtime {
		downtime = append(downtime, map[string]any{"machine_id": x.MachineID, "start_min": x.StartMin, "end_min": x.EndMin, "reason": x.Reason})
	}
	return map[string]any{
		"as_of_date": asOf, "timezone": tz, "time_origin": origin.Format(time.RFC3339),
		"shared_material_ready_min": toMin(baseReady), "shared_material_ready_at": d.Assumptions.SharedMaterialReadyAt,
		"starting_weekday": int(origin.Weekday()), "orders": orders, "items": items, "bom": bom, "open_pos": pos,
		"routes": routes, "shifts": shifts, "machines": machines, "downtime": downtime,
		"assumption_note": "共享备料时点是所有生产任务最早可开工时点；库存优先满足早到期订单；在用采购按承诺到货时刻分配。",
	}, nil
}
