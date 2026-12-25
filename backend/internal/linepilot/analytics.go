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

type MetricDefinition struct {
	Key         string `json:"key"`
	Label       string `json:"label"`
	Definition  string `json:"definition"`
	Denominator string `json:"denominator"`
	Window      string `json:"window"`
}

type DeliveryMetrics struct {
	DueOrders                int           `json:"due_orders"`
	OnTimeInFull             int           `json:"on_time_in_full"`
	LateOrders               int           `json:"late_orders"`
	NotDueOrders             int           `json:"not_due_orders"`
	OnTimeRatePct            *float64      `json:"on_time_rate_pct"`
	PlannedDueOrders         int           `json:"planned_due_orders"`
	PlannedOnTime            int           `json:"planned_on_time"`
	PlannedOnTimeRatePct     *float64      `json:"planned_on_time_rate_pct"`
	MaxLatenessMin           int           `json:"max_lateness_min"`
	AvgLatenessMin           *float64      `json:"avg_lateness_min"`
	PlannedWeightedTardiness *int          `json:"planned_weighted_tardiness"`
	Rows                     []DeliveryRow `json:"rows"`
}

type DeliveryRow struct {
	OrderID            string `json:"order_id"`
	Customer           string `json:"customer"`
	Status             string `json:"status"`
	DueAt              string `json:"due_at"`
	TotalQty           int    `json:"total_qty"`
	ShippedQty         int    `json:"shipped_qty"`
	Due                bool   `json:"due"`
	NotDue             bool   `json:"not_due"`
	ActualDeliveryAt   string `json:"actual_delivery_at,omitempty"`
	PlanCompletionAt   string `json:"plan_completion_at,omitempty"`
	ActualOnTime       *bool  `json:"actual_on_time"`
	PlanOnTime         *bool  `json:"plan_on_time"`
	LatenessMin        *int   `json:"lateness_min"`
	PlannedLatenessMin *int   `json:"planned_lateness_min"`
}

type KittingMetrics struct {
	OpenWorkOrders   int          `json:"open_work_orders"`
	KittedWorkOrders int          `json:"kitted_work_orders"`
	KittedRatePct    *float64     `json:"kitted_rate_pct"`
	CoverageRatePct  *float64     `json:"coverage_rate_pct"`
	Rows             []KittingRow `json:"rows"`
}

type KittingRow struct {
	WorkOrderID string  `json:"work_order_id"`
	OrderID     string  `json:"order_id"`
	ItemID      string  `json:"item_id"`
	ItemName    string  `json:"item_name"`
	Status      string  `json:"status"`
	DueAt       string  `json:"due_at"`
	Kitted      bool    `json:"kitted"`
	QtyRequired int     `json:"qty_required"`
	QtyIssued   int     `json:"qty_issued"`
	QtyReserved int     `json:"qty_reserved"`
	QtyGap      int     `json:"qty_gap"`
	CoveragePct float64 `json:"coverage_pct"`
}

type WorkOrderProgress struct {
	TotalWorkOrders        int             `json:"total_work_orders"`
	ByStatus               map[string]int  `json:"by_status"`
	OperationDone          int             `json:"operation_done"`
	OperationTotal         int             `json:"operation_total"`
	OperationCompletionPct *float64        `json:"operation_completion_pct"`
	Rows                   []WOProgressRow `json:"rows"`
}

type WOProgressRow struct {
	WorkOrderID  string   `json:"work_order_id"`
	OrderID      string   `json:"order_id"`
	ItemID       string   `json:"item_id"`
	ItemName     string   `json:"item_name"`
	Status       string   `json:"status"`
	DueAt        string   `json:"due_at"`
	Qty          int      `json:"qty"`
	QualifiedQty int      `json:"qualified_qty"`
	ReceivedQty  int      `json:"received_qty"`
	OpsDone      int      `json:"ops_done"`
	OpsTotal     int      `json:"ops_total"`
	OpsPct       *float64 `json:"ops_pct"`
}

type EquipmentLoad struct {
	PlanVersionID string           `json:"plan_version_id,omitempty"`
	AvailableMin  int              `json:"available_min"`
	PlannedMin    int              `json:"planned_min"`
	LoadRatePct   *float64         `json:"load_rate_pct"`
	Rows          []MachineLoadRow `json:"rows"`
}

type MachineLoadRow struct {
	MachineID      string   `json:"machine_id"`
	MachineName    string   `json:"machine_name"`
	WorkCenterID   string   `json:"work_center_id"`
	WorkCenterName string   `json:"work_center_name"`
	AvailableMin   int      `json:"available_min"`
	PlannedMin     int      `json:"planned_min"`
	LoadRatePct    *float64 `json:"load_rate_pct"`
	TaskCount      int      `json:"task_count"`
}

type QualityMetrics struct {
	FirstPassYieldPct      *float64     `json:"first_pass_yield_pct"`
	FirstInspectionQty     int          `json:"first_inspection_qty"`
	FirstInspectionPassQty int          `json:"first_inspection_pass_qty"`
	RecheckPassQty         int          `json:"recheck_pass_qty"`
	ReworkQty              int          `json:"rework_qty"`
	RejectQty              int          `json:"reject_qty"`
	PendingInspections     int          `json:"pending_inspections"`
	CompletedInspections   int          `json:"completed_inspections"`
	Rows                   []QualityRow `json:"rows"`
}

type QualityRow struct {
	InspectionID int64  `json:"inspection_id"`
	Kind         string `json:"kind"`
	Status       string `json:"status"`
	WorkOrderID  string `json:"work_order_id,omitempty"`
	ReceiptID    string `json:"receipt_id,omitempty"`
	ItemID       string `json:"item_id,omitempty"`
	ItemName     string `json:"item_name,omitempty"`
	QtyInspected int    `json:"qty_inspected"`
	QtyPass      int    `json:"qty_pass"`
	QtyRework    int    `json:"qty_rework"`
	QtyReject    int    `json:"qty_reject"`
	InspectedAt  string `json:"inspected_at,omitempty"`
	IsFirstPass  bool   `json:"is_first_pass"`
}

type InventoryMetrics struct {
	TotalAvailableQty  int                     `json:"total_available_qty"`
	FrozenLotCount     int                     `json:"frozen_lot_count"`
	FrozenQty          int                     `json:"frozen_qty"`
	QuarantineLotCount int                     `json:"quarantine_lot_count"`
	QuarantineQty      int                     `json:"quarantine_qty"`
	BelowSafetyCount   int                     `json:"below_safety_count"`
	Rows               []InventoryExceptionRow `json:"rows"`
}

type InventoryExceptionRow struct {
	Kind     string `json:"kind"`
	ItemID   string `json:"item_id,omitempty"`
	ItemName string `json:"item_name,omitempty"`
	LotID    int64  `json:"lot_id,omitempty"`
	LotCode  string `json:"lot_code,omitempty"`
	Qty      int    `json:"qty"`
	Detail   string `json:"detail"`
}

type AnalyticsSummary struct {
	Filters       map[string]string  `json:"filters"`
	BusinessAt    string             `json:"business_at"`
	PlanVersionID string             `json:"plan_version_id,omitempty"`
	Delivery      DeliveryMetrics    `json:"delivery"`
	Kitting       KittingMetrics     `json:"kitting"`
	WorkOrders    WorkOrderProgress  `json:"work_orders"`
	Equipment     EquipmentLoad      `json:"equipment_load"`
	Quality       QualityMetrics     `json:"quality"`
	Inventory     InventoryMetrics   `json:"inventory"`
	Alerts        []Alert            `json:"alerts"`
	Definitions   []MetricDefinition `json:"definitions"`
}

type analyticsScope struct {
	st           ScenarioState
	loc          *time.Location
	anchor       time.Time
	now          time.Time
	orderID      string
	workCenter   string
	planVersion  string
	fromDate     string
	toDate       string
	fromMin      *int
	toMin        *int
	hasDateRange bool
}

func (sc *analyticsScope) inDateRange(ts string) bool {
	if !sc.hasDateRange {
		return true
	}
	if ts == "" {
		return false
	}
	t, err := parseTimeValue(ts)
	if err != nil {
		return false
	}
	d := t.In(sc.loc).Format("2006-01-02")
	if sc.fromDate != "" && d < sc.fromDate {
		return false
	}
	if sc.toDate != "" && d > sc.toDate {
		return false
	}
	return true
}

func (s *Service) makeAnalyticsScope(ctx context.Context, q url.Values) (*analyticsScope, error) {
	st, err := s.state(ctx, s.DB)
	if err != nil {
		return nil, err
	}
	loc, err := loadLocation(st.Timezone)
	if err != nil {
		return nil, err
	}
	anchor, _ := parseTimeValue(st.AnchorAt)
	now, _ := parseTimeValue(st.ClockAt)
	sc := &analyticsScope{st: st, loc: loc, anchor: anchor, now: now,
		orderID: strings.TrimSpace(q.Get("order_id")), workCenter: strings.TrimSpace(q.Get("work_center")),
		planVersion: strings.TrimSpace(q.Get("plan_version")), fromDate: strings.TrimSpace(q.Get("date_from")), toDate: strings.TrimSpace(q.Get("date_to"))}
	if sc.fromDate != "" {
		if _, err := time.ParseInLocation("2006-01-02", sc.fromDate, loc); err != nil {
			return nil, fieldsE(400, "invalid_date_from", "date_from 必须是 YYYY-MM-DD", nil)
		}
	}
	if sc.toDate != "" {
		if _, err := time.ParseInLocation("2006-01-02", sc.toDate, loc); err != nil {
			return nil, fieldsE(400, "invalid_date_to", "date_to 必须是 YYYY-MM-DD", nil)
		}
	}
	if sc.fromDate != "" && sc.toDate != "" && sc.fromDate > sc.toDate {
		return nil, fieldsE(400, "invalid_date_range", "开始日期不能晚于结束日期", nil)
	}
	sc.hasDateRange = sc.fromDate != "" || sc.toDate != ""
	if sc.fromDate != "" {
		t, _ := time.ParseInLocation("2006-01-02", sc.fromDate, loc)
		v := relativeMinFloor(anchor, t)
		sc.fromMin = &v
	}
	if sc.toDate != "" {
		t, _ := time.ParseInLocation("2006-01-02", sc.toDate, loc)
		v := relativeMinFloor(anchor, t.AddDate(0, 0, 1))
		sc.toMin = &v
	}
	if sc.workCenter != "" {
		var cnt int
		_ = s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM work_centers WHERE id=?`, sc.workCenter).Scan(&cnt)
		if cnt == 0 {
			return nil, fieldsE(400, "invalid_work_center", "工作中心不存在："+sc.workCenter, nil)
		}
	}
	if sc.orderID != "" {
		var cnt int
		_ = s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM orders WHERE id=?`, sc.orderID).Scan(&cnt)
		if cnt == 0 {
			return nil, fieldsE(400, "invalid_order_filter", "订单不存在："+sc.orderID, nil)
		}
	}
	if sc.planVersion == "" {
		_ = s.DB.QueryRowContext(ctx, `SELECT id FROM plan_versions WHERE is_current=1`).Scan(&sc.planVersion)
	} else if sc.planVersion != "none" {
		var cnt int
		_ = s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM plan_versions WHERE id=?`, sc.planVersion).Scan(&cnt)
		if cnt == 0 {
			return nil, fieldsE(400, "invalid_plan_version", "计划版本不存在："+sc.planVersion, nil)
		}
	}
	return sc, nil
}

func (sc *analyticsScope) filterMap() map[string]string {
	return map[string]string{"date_from": sc.fromDate, "date_to": sc.toDate, "order_id": sc.orderID, "work_center": sc.workCenter, "plan_version": sc.planVersion}
}

func pickPct(n, d int) *float64 {
	if d <= 0 {
		return nil
	}
	v := float64(n) * 100 / float64(d)
	return &v
}

func (s *Service) AnalyticsSummary(ctx context.Context, q url.Values) (*AnalyticsSummary, error) {
	sc, err := s.makeAnalyticsScope(ctx, q)
	if err != nil {
		return nil, err
	}
	orders, err := s.ListOrders(ctx)
	if err != nil {
		return nil, err
	}
	shipments, err := s.ListShipments(ctx)
	if err != nil {
		return nil, err
	}
	wos, err := s.ListWorkOrders(ctx)
	if err != nil {
		return nil, err
	}
	inspections, err := s.ListInspections(ctx)
	if err != nil {
		return nil, err
	}
	lots, err := s.ListLots(ctx)
	if err != nil {
		return nil, err
	}
	md, err := s.ListMasterData(ctx)
	if err != nil {
		return nil, err
	}
	woByID := map[string]WorkOrder{}
	for _, w := range wos {
		woByID[w.ID] = w
	}
	woHasWC := func(w WorkOrder) bool {
		if sc.workCenter == "" {
			return true
		}
		for _, op := range w.Operations {
			if op.WorkCenterID == sc.workCenter {
				return true
			}
		}
		return false
	}
	orderHasWC := map[string]bool{}
	for _, w := range wos {
		if woHasWC(w) {
			orderHasWC[w.OrderID] = true
		}
	}
	orderPasses := func(o Order) bool {
		if sc.orderID != "" && o.ID != sc.orderID {
			return false
		}
		if !sc.inDateRange(o.DueAt) {
			return false
		}
		if sc.workCenter != "" && !orderHasWC[o.ID] {
			return false
		}
		return true
	}

	// ----- Delivery -----
	var planDetail *PlanVersionDetail
	if sc.planVersion != "" && sc.planVersion != "none" {
		planDetail, err = s.GetPlanVersion(ctx, sc.planVersion)
		if err != nil {
			return nil, err
		}
	}
	planCompletion := map[string]int{}
	planOrderDue := map[string]int{}
	planOrderWeight := map[string]int{}
	if planDetail != nil {
		ends := map[string]int{}
		for _, a := range planDetail.Assignments {
			ends[a.TaskID] = a.EndMin
		}
		for _, po := range planDetail.Snapshot.Orders {
			maxEnd := 0
			for _, tid := range po.TerminalTaskIDs {
				if ends[tid] > maxEnd {
					maxEnd = ends[tid]
				}
			}
			planCompletion[po.OrderID] = maxEnd
			planOrderDue[po.OrderID] = po.DueMin
			planOrderWeight[po.OrderID] = po.Weight
		}
	}
	shipByOrderDue := map[string]int{}
	for _, sh := range shipments {
		shipTime, _ := parseTimeValue(sh.ShippedAt)
		for _, o := range orders {
			due, _ := parseTimeValue(o.DueAt)
			if sh.OrderID == o.ID && !shipTime.After(due) {
				for _, l := range sh.Lines {
					shipByOrderDue[o.ID] += l.Qty
				}
			}
		}
	}
	delivery := DeliveryMetrics{Rows: []DeliveryRow{}}
	lateSum, lateCount := 0, 0
	planWT := 0
	nowClock, _ := parseTimeValue(sc.st.ClockAt)
	for _, o := range orders {
		if o.Status != "confirmed" && o.Status != "closed" {
			continue
		}
		if !orderPasses(o) {
			continue
		}
		dueT, _ := parseTimeValue(o.DueAt)
		due := !dueT.After(nowClock)
		row := DeliveryRow{OrderID: o.ID, Customer: o.Customer, Status: o.Status, DueAt: o.DueAt, TotalQty: o.TotalQty, ShippedQty: o.ShippedQty, Due: due, NotDue: !due}
		if o.ActualDeliveryAt != nil {
			row.ActualDeliveryAt = *o.ActualDeliveryAt
		}
		if comp, ok := planCompletion[o.ID]; ok {
			row.PlanCompletionAt = timeAtRelative(sc.anchor, comp)
			latePlan := comp - planOrderDue[o.ID]
			if latePlan < 0 {
				latePlan = 0
			}
			v := latePlan
			row.PlannedLatenessMin = &v
			onTime := latePlan == 0
			row.PlanOnTime = &onTime
		}
		if due {
			delivery.DueOrders++
			ontime := shipByOrderDue[o.ID] >= o.TotalQty && o.TotalQty > 0
			row.ActualOnTime = &ontime
			if ontime {
				delivery.OnTimeInFull++
			} else {
				delivery.LateOrders++
				ref := nowClock
				if o.ActualDeliveryAt != nil {
					ad, _ := parseTimeValue(*o.ActualDeliveryAt)
					ref = ad
				}
				late := maxInt(0, relativeMinFloor(dueT, ref))
				row.LatenessMin = &late
				lateSum += late
				if late > delivery.MaxLatenessMin {
					delivery.MaxLatenessMin = late
				}
				lateCount++
			}
			if comp, ok := planCompletion[o.ID]; ok {
				delivery.PlannedDueOrders++
				if comp <= planOrderDue[o.ID] {
					delivery.PlannedOnTime++
				}
				planWT += planOrderWeight[o.ID] * maxInt(0, comp-planOrderDue[o.ID])
			}
		} else {
			delivery.NotDueOrders++
		}
		delivery.Rows = append(delivery.Rows, row)
	}
	delivery.OnTimeRatePct = pickPct(delivery.OnTimeInFull, delivery.DueOrders)
	delivery.PlannedOnTimeRatePct = pickPct(delivery.PlannedOnTime, delivery.PlannedDueOrders)
	if lateCount > 0 {
		v := float64(lateSum) / float64(lateCount)
		delivery.AvgLatenessMin = &v
	}
	if planDetail != nil {
		v := planWT
		delivery.PlannedWeightedTardiness = &v
	}

	// ----- open WOs and kitting -----
	reservedNF := map[string]int{}
	rrows, err := s.DB.QueryContext(ctx, `SELECT r.work_order_id,r.item_id,COALESCE(SUM(r.qty),0) FROM reservations r JOIN lots l ON l.id=r.lot_id WHERE r.status='active' AND l.frozen=0 GROUP BY r.work_order_id,r.item_id`)
	if err != nil {
		return nil, err
	}
	for rrows.Next() {
		var wid, iid string
		var qty int
		if err := rrows.Scan(&wid, &iid, &qty); err != nil {
			rrows.Close()
			return nil, err
		}
		reservedNF[wid+"|"+iid] = qty
	}
	rrows.Close()
	kitting := KittingMetrics{Rows: []KittingRow{}}
	coveredTotal, requiredTotal := 0, 0
	for _, w := range wos {
		if w.Status == "closed" || w.Status == "cancelled" {
			continue
		}
		if sc.orderID != "" && w.OrderID != sc.orderID {
			continue
		}
		if !woHasWC(w) || !sc.inDateRange(w.DueAt) {
			continue
		}
		kitting.OpenWorkOrders++
		row := KittingRow{WorkOrderID: w.ID, OrderID: w.OrderID, ItemID: w.ItemID, ItemName: w.ItemName, Status: w.Status, DueAt: w.DueAt}
		all := true
		for _, m := range w.Materials {
			req := m.QtyRequired
			issued := m.QtyIssued
			res := reservedNF[w.ID+"|"+m.ItemID]
			covered := minInt(req, issued+res)
			row.QtyRequired += req
			row.QtyIssued += issued
			row.QtyReserved += res
			row.QtyGap += maxInt(0, req-issued-res)
			coveredTotal += covered
			requiredTotal += req
			if issued+res < req {
				all = false
			}
		}
		row.Kitted = all
		if requiredTotal > 0 {
			// per-row coverage is computed separately below to avoid carryover
		}
		reqRow := row.QtyRequired
		if reqRow > 0 {
			row.CoveragePct = float64(minInt(reqRow, row.QtyIssued+row.QtyReserved)) * 100 / float64(reqRow)
		}
		if row.Kitted {
			kitting.KittedWorkOrders++
		}
		kitting.Rows = append(kitting.Rows, row)
	}
	kitting.KittedRatePct = pickPct(kitting.KittedWorkOrders, kitting.OpenWorkOrders)
	kitting.CoverageRatePct = pickPct(coveredTotal, requiredTotal)

	// ----- work order progress -----
	wop := WorkOrderProgress{ByStatus: map[string]int{}, Rows: []WOProgressRow{}}
	for _, w := range wos {
		if w.Status == "cancelled" {
			continue
		}
		if sc.orderID != "" && w.OrderID != sc.orderID {
			continue
		}
		if !woHasWC(w) || !sc.inDateRange(w.DueAt) {
			continue
		}
		opsDone, opsTotal := 0, 0
		for _, op := range w.Operations {
			if sc.workCenter != "" && op.WorkCenterID != sc.workCenter {
				continue
			}
			opsTotal++
			if op.Status == "done" {
				opsDone++
			}
		}
		row := WOProgressRow{WorkOrderID: w.ID, OrderID: w.OrderID, ItemID: w.ItemID, ItemName: w.ItemName, Status: w.Status, DueAt: w.DueAt, Qty: w.Qty, QualifiedQty: w.QualifiedQty, ReceivedQty: w.ReceivedQty, OpsDone: opsDone, OpsTotal: opsTotal}
		row.OpsPct = pickPct(opsDone, opsTotal)
		wop.TotalWorkOrders++
		wop.ByStatus[w.Status]++
		wop.OperationDone += opsDone
		wop.OperationTotal += opsTotal
		wop.Rows = append(wop.Rows, row)
	}
	wop.OperationCompletionPct = pickPct(wop.OperationDone, wop.OperationTotal)

	// ----- equipment load, from the selected published plan only -----
	equipment := EquipmentLoad{Rows: []MachineLoadRow{}}
	if planDetail != nil {
		equipment.PlanVersionID = planDetail.Summary.ID
		resByID := map[string]SnapshotResource{}
		for _, r := range planDetail.Snapshot.Resources {
			resByID[r.ID] = r
		}
		load := map[string]int{}
		count := map[string]int{}
		for _, a := range planDetail.Assignments {
			task := findSnapshotTask(&planDetail.Snapshot, a.TaskID)
			if task == nil {
				continue
			}
			if sc.orderID != "" && task.OrderID != sc.orderID {
				continue
			}
			if sc.workCenter != "" && resByID[a.MachineID].WorkCenterID != sc.workCenter {
				continue
			}
			lo, hi := 0, a.EndMin-a.StartMin
			if sc.fromMin != nil && *sc.fromMin > lo {
				lo = *sc.fromMin
			}
			if sc.toMin != nil && *sc.toMin < hi+minInt(0, a.StartMin) {
				// handled by absolute clipping below
			}
			// clip in absolute timeline relative to anchor
			start, end := a.StartMin, a.EndMin
			if sc.fromMin != nil && start < *sc.fromMin {
				start = *sc.fromMin
			}
			if sc.toMin != nil && end > *sc.toMin {
				end = *sc.toMin
			}
			d := minInt(hi, end-start)
			if d > 0 && end > start {
				load[a.MachineID] += d
				count[a.MachineID]++
			}
		}
		// available minutes for resources, clipped to date filters
		for _, r := range planDetail.Snapshot.Resources {
			if sc.workCenter != "" && r.WorkCenterID != sc.workCenter {
				continue
			}
			avail := 0
			for _, w := range r.Windows {
				a, b := w[0], w[1]
				if sc.fromMin != nil && a < *sc.fromMin {
					a = *sc.fromMin
				}
				if sc.toMin != nil && b > *sc.toMin {
					b = *sc.toMin
				}
				if b > a {
					avail += b - a
				}
			}
			equipment.AvailableMin += avail
			equipment.PlannedMin += load[r.ID]
			equipment.Rows = append(equipment.Rows, MachineLoadRow{MachineID: r.ID, MachineName: r.Name, WorkCenterID: r.WorkCenterID, WorkCenterName: r.WorkCenterName, AvailableMin: avail, PlannedMin: load[r.ID], LoadRatePct: pickPct(load[r.ID], avail), TaskCount: count[r.ID]})
		}
		equipment.LoadRatePct = pickPct(equipment.PlannedMin, equipment.AvailableMin)
	}

	// ----- quality -----
	quality := QualityMetrics{Rows: []QualityRow{}}
	seenInspection := map[int64]bool{}
	for _, in := range inspections {
		if sc.orderID != "" && in.WorkOrderID != "" {
			if w, ok := woByID[in.WorkOrderID]; !ok || w.OrderID != sc.orderID {
				continue
			}
		} else if sc.orderID != "" { // incoming has no order
			continue
		}
		if sc.workCenter != "" {
			if in.WorkOrderID == "" {
				continue
			}
			if w, ok := woByID[in.WorkOrderID]; !ok || !woHasWC(w) {
				continue
			}
		}
		refTime := in.InspectedAt
		if refTime == "" {
			refTime = in.CreatedAt
		}
		if !sc.inDateRange(refTime) {
			continue
		}
		row := QualityRow{InspectionID: in.ID, Kind: in.Kind, Status: in.Status, WorkOrderID: in.WorkOrderID, ReceiptID: in.ReceiptID, ItemID: in.ItemID, ItemName: in.ItemName,
			QtyInspected: in.QtyInspected, QtyPass: in.QtyPass, QtyRework: in.QtyRework, QtyReject: in.QtyReject, InspectedAt: in.InspectedAt, IsFirstPass: in.Kind == "final"}
		quality.Rows = append(quality.Rows, row)
		if in.Status == "pending" {
			quality.PendingInspections++
			continue
		}
		quality.CompletedInspections++
		if in.Kind == "final" {
			quality.FirstInspectionQty += in.QtyInspected
			quality.FirstInspectionPassQty += in.QtyPass
		}
		if in.Kind == "recheck" {
			quality.RecheckPassQty += in.QtyPass
		}
		if in.Kind == "final" || in.Kind == "recheck" {
			quality.ReworkQty += in.QtyRework
			quality.RejectQty += in.QtyReject
		}
		seenInspection[in.ID] = true
	}
	quality.FirstPassYieldPct = pickPct(quality.FirstInspectionPassQty, quality.FirstInspectionQty)

	// ----- inventory (as-of snapshot; not date/order filtered) -----
	inv := InventoryMetrics{Rows: []InventoryExceptionRow{}}
	for _, l := range lots {
		total := l.Available + l.Quarantine + l.Hold + l.Rejected
		inv.TotalAvailableQty += l.Available
		if l.Quarantine > 0 {
			inv.QuarantineLotCount++
			inv.QuarantineQty += l.Quarantine
		}
		if l.Frozen {
			inv.FrozenLotCount++
			inv.FrozenQty += total
			inv.Rows = append(inv.Rows, InventoryExceptionRow{Kind: "frozen_lot", ItemID: l.ItemID, ItemName: l.ItemName, LotID: l.ID, LotCode: l.LotCode, Qty: total, Detail: "已冻结：" + l.FrozenReason})
		}
		if l.Quarantine > 0 {
			inv.Rows = append(inv.Rows, InventoryExceptionRow{Kind: "quarantine", ItemID: l.ItemID, ItemName: l.ItemName, LotID: l.ID, LotCode: l.LotCode, Qty: l.Quarantine, Detail: "已收货待检，不能领用/发货"})
		}
	}
	for _, it := range md.Items {
		if it.Active && it.SafetyStock > 0 && it.OnHand < it.SafetyStock {
			inv.BelowSafetyCount++
			inv.Rows = append(inv.Rows, InventoryExceptionRow{Kind: "below_safety", ItemID: it.ID, ItemName: it.Name, Qty: it.SafetyStock - it.OnHand, Detail: fmt.Sprintf("可用 %d < 安全库存 %d", it.OnHand, it.SafetyStock)})
			inv.Rows = append(inv.Rows, InventoryExceptionRow{})
			inv.Rows = inv.Rows[:len(inv.Rows)-1] // keep rows uniform; detail carries evidence
		}
		if it.Active && it.SafetyStock > 0 && it.OnHand < it.SafetyStock {
			// add the human-readable row once (above append is intentionally replaced below)
		}
	}
	// Rebuild below-safety rows cleanly after the loop (avoids mixing internal temporary rows).
	newRows := inv.Rows[:0]
	for _, r := range inv.Rows {
		if r.Kind != "" {
			newRows = append(newRows, r)
		}
	}
	inv.Rows = newRows
	for _, it := range md.Items {
		if it.Active && it.SafetyStock > 0 && it.OnHand < it.SafetyStock {
			inv.Rows = append(inv.Rows, InventoryExceptionRow{Kind: "below_safety", ItemID: it.ID, ItemName: it.Name, Qty: it.SafetyStock - it.OnHand, Detail: fmt.Sprintf("可用 %d < 安全库存 %d", it.OnHand, it.SafetyStock)})
		}
	}
	// De-duplicate below-safety rows if a row was already added above (defensive).
	dedup := map[string]bool{}
	finalRows := inv.Rows[:0]
	for _, r := range inv.Rows {
		k := r.Kind + "|" + r.ItemID + "|" + strconv.FormatInt(r.LotID, 10)
		if !dedup[k] {
			dedup[k] = true
			finalRows = append(finalRows, r)
		}
	}
	inv.Rows = finalRows

	// ----- alerts: evidence, action path, closure rule -----
	alerts := []Alert{}
	if latest, lerr := s.LatestMRPRun(ctx); lerr == nil && latest != nil {
		for _, sg := range latest.Suggestions {
			if sg.QtyOpen <= 0 || sg.Status == "dismissed" || sg.Status == "converted" {
				continue
			}
			alerts = append(alerts, Alert{Key: "shortage:" + sg.ID, Kind: "shortage", Severity: "high", Title: fmt.Sprintf("%s 尚缺 %d 件待人工确认", sg.ItemName, sg.QtyOpen), Evidence: fmt.Sprintf("%s · 需于 %s 前到料 · 建议 %s %d · 建议下达 %s", sg.ID, sg.NeedAt, map[bool]string{true: "采购", false: "自制"}[sg.Kind == "buy"], sg.Qty, sg.ReleaseAt), ActionPath: "/materials?run=" + latest.ID + "&item=" + sg.ItemID, Closure: "人工转单或忽略该建议，重跑 MRP 后自动消失"})
		}
	}
	for _, row := range delivery.Rows {
		if row.Due && row.ActualOnTime != nil && !*row.ActualOnTime {
			lation := 0
			if row.LatenessMin != nil {
				lation = *row.LatenessMin
			}
			alerts = append(alerts, Alert{Key: "late:" + row.OrderID, Kind: "late_order", Severity: "high", Title: row.OrderID + " 未按期足量交付", Evidence: fmt.Sprintf("已发 %d/%d · 交期 %s · 逾期 %d 分钟", row.ShippedQty, row.TotalQty, row.DueAt, lation), ActionPath: "/schedule?order=" + row.OrderID, Closure: "累计合格发货达到订单数量且不晚于交期后自动消失"})
		}
	}
	for _, l := range lots {
		if l.Frozen {
			alerts = append(alerts, Alert{Key: "frozen:" + strconv.FormatInt(l.ID, 10), Kind: "frozen_lot", Severity: "medium", Title: "批次 " + l.LotCode + " 已冻结", Evidence: l.FrozenReason + " · 冻结人 " + l.FrozenBy + " · 账面数量 " + strconv.Itoa(l.Available+l.Quarantine+l.Hold+l.Rejected), ActionPath: "/quality?lot=" + strconv.FormatInt(l.ID, 10), Closure: "完成问题批次处置并解除冻结后自动消失"})
		}
	}
	for _, it := range md.Items {
		if it.Active && it.SafetyStock > 0 && it.OnHand < it.SafetyStock {
			alerts = append(alerts, Alert{Key: "safety:" + it.ID, Kind: "below_safety", Severity: "medium", Title: it.Name + " 低于安全库存", Evidence: fmt.Sprintf("可用 %d < 目标 %d，差 %d", it.OnHand, it.SafetyStock, it.SafetyStock-it.OnHand), ActionPath: "/materials?item=" + it.ID, Closure: "可用库存达到或超过安全库存后自动消失"})
		}
	}
	for _, in := range inspections {
		if in.Status == "pending" {
			alerts = append(alerts, Alert{Key: "inspection:" + strconv.FormatInt(in.ID, 10), Kind: "pending_inspection", Severity: "medium", Title: fmt.Sprintf("%s检验待判 · %s", map[string]string{"incoming": "来料", "final": "完工", "recheck": "复检"}[in.Kind], in.ItemName), Evidence: fmt.Sprintf("送检 %d 件 · 检验单 #%d · 创建 %s", in.QtyInspected, in.ID, in.CreatedAt), ActionPath: "/quality?inspection=" + strconv.FormatInt(in.ID, 10), Closure: "质检员完成本次检验判定后自动消失"})
		}
	}
	sort.SliceStable(alerts, func(i, j int) bool {
		rank := map[string]int{"high": 0, "medium": 1, "low": 2}
		if rank[alerts[i].Severity] == rank[alerts[j].Severity] {
			return alerts[i].Key < alerts[j].Key
		}
		return rank[alerts[i].Severity] < rank[alerts[j].Severity]
	})

	defs := analyticsDefinitions()
	return &AnalyticsSummary{Filters: sc.filterMap(), BusinessAt: sc.st.ClockAt, PlanVersionID: sc.planVersion, Delivery: delivery, Kitting: kitting, WorkOrders: wop, Equipment: equipment, Quality: quality, Inventory: inv, Alerts: alerts, Definitions: defs}, nil
}

func findSnapshotTask(s *ScheduleSnapshot, id string) *SnapshotTask {
	for i := range s.Tasks {
		if s.Tasks[i].TaskID == id {
			return &s.Tasks[i]
		}
	}
	return nil
}

func analyticsDefinitions() []MetricDefinition {
	return []MetricDefinition{
		{Key: "delivery", Label: "订单按期足量交付率", Definition: "实际：截止交期已累计合格发货数量≥订单数量记按期；计划：所选计划版本订单完工时间≤交期。尚未到期订单单独列示，不计入到期分母。", Denominator: "已到期订单（due_at ≤ 业务时钟）", Window: "按订单交期日期筛选；发货只统计 shipped_at ≤ 交期"},
		{Key: "kitting", Label: "工单齐套率", Definition: "未关闭/未取消工单中，全部组件「已领料 + 非冻结有效预留」覆盖需求量的工单占比；覆盖率按数量加总。", Denominator: "过滤范围内未关闭/未取消工单", Window: "按工单交期日期筛选"},
		{Key: "work_orders", Label: "工单/工序进度", Definition: "未取消工单按状态分布；工序完成率 = 状态为 done 的工序数 ÷ 过滤范围内工序总数。", Denominator: "过滤范围内未取消工单与工序", Window: "按工单交期日期筛选；可选择工作中心"},
		{Key: "equipment_load", Label: "设备计划负荷率（非 OEE）", Definition: "所选计划版本占用分钟 ÷ 工作日历可用分钟（已扣停机）；不包含实际开动、节拍或质量，不能称 OEE。", Denominator: "所选计划版本的设备可用窗口（受日期/产线筛选裁剪）", Window: "所选计划版本时域，可按日期范围裁剪"},
		{Key: "quality", Label: "完工首次检验合格率", Definition: "首次完工检验的合格数量 ÷ 首次完工检验数量；复检(recheck)不进入分母，避免重复计产。来料检验单独保留明细。", Denominator: "已完成且 kind=final 的检验数量", Window: "按检验判定时间筛选；可与订单/工作中心联动"},
		{Key: "inventory", Label: "库存异常快照", Definition: "截至业务时钟的批次快照：冻结批次、待检批次、可用量低于安全库存的物料。不是日期区间累计。", Denominator: "业务时点快照，不受日期筛选", Window: "as-of 当前业务时钟"},
	}
}

type AnalyticsDetailResponse struct {
	Metric        string             `json:"metric"`
	Rows          any                `json:"rows"`
	Filters       map[string]string  `json:"filters"`
	BusinessAt    string             `json:"business_at"`
	PlanVersionID string             `json:"plan_version_id,omitempty"`
	Definitions   []MetricDefinition `json:"definitions"`
	Message       string             `json:"message,omitempty"`
}

func (s *Service) AnalyticsDetail(ctx context.Context, q url.Values) (*AnalyticsDetailResponse, error) {
	metric := strings.TrimSpace(q.Get("metric"))
	switch metric {
	case "delivery", "kitting", "work_orders", "equipment_load", "quality", "inventory", "alerts":
	default:
		return nil, fieldsE(400, "invalid_metric", "未知的指标下钻类型："+metric, map[string]any{"allowed": []string{"delivery", "kitting", "work_orders", "equipment_load", "quality", "inventory", "alerts"}})
	}
	summary, err := s.AnalyticsSummary(ctx, q)
	if err != nil {
		return nil, err
	}
	res := &AnalyticsDetailResponse{Metric: metric, Filters: summary.Filters, BusinessAt: summary.BusinessAt, PlanVersionID: summary.PlanVersionID, Definitions: summary.Definitions}
	switch metric {
	case "delivery":
		res.Rows = summary.Delivery.Rows
	case "kitting":
		res.Rows = summary.Kitting.Rows
	case "work_orders":
		res.Rows = summary.WorkOrders.Rows
	case "equipment_load":
		res.Rows = summary.Equipment.Rows
	case "quality":
		res.Rows = summary.Quality.Rows
	case "inventory":
		res.Rows = summary.Inventory.Rows
	case "alerts":
		res.Rows = summary.Alerts
	}
	return res, nil
}

var _ = sql.ErrNoRows
var _ = http.StatusOK
