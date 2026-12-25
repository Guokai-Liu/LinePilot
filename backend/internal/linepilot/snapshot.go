package linepilot

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
)

// ScheduleSnapshot is the sole read-only input to the Python solver. It is
// stored verbatim with a candidate and a plan version, so historical evidence
// remains reproducible after the live data changes.
type ScheduleSnapshot struct {
	ProtocolVersion int                 `json:"protocol_version"`
	InstanceID      string              `json:"instance_id"`
	Name            string              `json:"name"`
	TimeOrigin      string              `json:"time_origin"`
	BusinessTime    string              `json:"business_time"`
	Timezone        string              `json:"timezone"`
	HorizonMin      int                 `json:"horizon_min"`
	GeneratedAt     string              `json:"generated_at"`
	StateVersion    int                 `json:"state_version"`
	Orders          []SnapshotOrder     `json:"orders"`
	Resources       []SnapshotResource  `json:"resources"`
	Tasks           []SnapshotTask      `json:"tasks"`
	WorkOrders      []SnapshotWorkOrder `json:"work_orders"`
	Downtime        []SnapshotDowntime  `json:"downtime,omitempty"`
	Shifts          []ShiftView         `json:"shifts,omitempty"`
	Meta            map[string]any      `json:"meta,omitempty"`
}

type SnapshotOrder struct {
	OrderID         string   `json:"order_id"`
	Customer        string   `json:"customer"`
	DueMin          int      `json:"due_min"`
	Weight          int      `json:"weight"`
	TerminalTaskIDs []string `json:"terminal_task_ids"`
}

type SnapshotResource struct {
	ID             string   `json:"id"`
	Name           string   `json:"name"`
	WorkCenterID   string   `json:"work_center_id"`
	WorkCenterName string   `json:"work_center_name"`
	Windows        [][2]int `json:"windows"`
}

type TaskMaterialSource struct {
	ItemID         string `json:"item_id"`
	Qty            int    `json:"qty"`
	SourceType     string `json:"source_type"`
	SourceID       string `json:"source_id"`
	Label          string `json:"label"`
	AvailableAtMin int    `json:"available_at_min"`
}

type SnapshotTask struct {
	TaskID           string               `json:"task_id"`
	WorkOrderID      string               `json:"work_order_id"`
	OrderID          string               `json:"order_id"`
	OrderLineID      *int64               `json:"order_line_id,omitempty"`
	ItemID           string               `json:"item_id"`
	ItemName         string               `json:"item_name"`
	Seq              int                  `json:"seq"`
	Code             string               `json:"code"`
	Name             string               `json:"name"`
	WorkCenterID     string               `json:"work_center_id"`
	WorkCenterName   string               `json:"work_center_name"`
	Qty              int                  `json:"qty"`
	CompletedGood    int                  `json:"completed_good"`
	ScrapQty         int                  `json:"scrap_qty"`
	Candidates       []string             `json:"candidates"`
	Durations        map[string]int       `json:"durations"`
	Predecessors     []string             `json:"predecessors"`
	MinStart         int                  `json:"min_start"`
	MaterialReadyMin int                  `json:"material_ready_min"`
	MaterialBlocked  bool                 `json:"material_blocked"`
	DueMin           int                  `json:"due_min"`
	Weight           int                  `json:"weight"`
	QueuePosition    int                  `json:"queue_position"`
	Locked           bool                 `json:"locked"`
	FixedStart       *int                 `json:"fixed_start,omitempty"`
	FixedEnd         *int                 `json:"fixed_end,omitempty"`
	FixedMachineID   string               `json:"fixed_machine_id,omitempty"`
	Status           string               `json:"status"`
	MaterialSources  []TaskMaterialSource `json:"material_sources,omitempty"`
}

type SnapshotWOMaterial struct {
	ItemID        string               `json:"item_id"`
	ItemName      string               `json:"item_name"`
	QtyRequired   int                  `json:"qty_required"`
	QtyIssued     int                  `json:"qty_issued"`
	QtyReserved   int                  `json:"qty_reserved"`
	QtyRemaining  int                  `json:"qty_remaining"`
	QtyShort      int                  `json:"qty_short"`
	ReadyMin      int                  `json:"ready_min"`
	Blocked       bool                 `json:"blocked"`
	BlockedReason string               `json:"blocked_reason,omitempty"`
	Sources       []TaskMaterialSource `json:"sources,omitempty"`
}

type SnapshotWorkOrder struct {
	WorkOrderID      string               `json:"work_order_id"`
	OrderID          string               `json:"order_id"`
	ItemID           string               `json:"item_id"`
	ItemName         string               `json:"item_name"`
	Qty              int                  `json:"qty"`
	Status           string               `json:"status"`
	QueuePosition    int                  `json:"queue_position"`
	MaterialReadyMin int                  `json:"material_ready_min"`
	MaterialBlocked  bool                 `json:"material_blocked"`
	Materials        []SnapshotWOMaterial `json:"materials"`
	TaskIDs          []string             `json:"task_ids"`
}

type SnapshotDowntime struct {
	ID        int64  `json:"id,omitempty"`
	MachineID string `json:"machine_id"`
	Reason    string `json:"reason"`
	StartMin  int    `json:"start_min"`
	EndMin    int    `json:"end_min"`
	StartAt   string `json:"start_at,omitempty"`
	EndAt     string `json:"end_at,omitempty"`
}

type snapshotWOBuild struct {
	ID            string
	OrderID       string
	OrderLineID   *int64
	Customer      string
	ItemID        string
	ItemName      string
	Qty           int
	OrderDueAt    string
	OrderDueMin   int
	Weight        int
	QueuePosition int
	Status        string
	Ops           []*snapshotOpBuild
	Materials     []*snapshotMatBuild
	MatOutputs    []*snapshotMatOutput
	FirstTaskID   string
	LastTaskID    string
	ReadyMin      int
	Blocked       bool
}

type snapshotOpBuild struct {
	ID             int64
	Seq            int
	Code           string
	Name           string
	WorkCenterID   string
	WorkCenterName string
	SetupMin       int
	RunMinPerUnit  int
	PlannedMachine sql.NullString
	PlannedStart   sql.NullString
	PlannedEnd     sql.NullString
	PlannedMin     sql.NullInt64
	Locked         bool
	Status         string
	ActualMachine  sql.NullString
	ActualStart    sql.NullString
	ActualEnd      sql.NullString
	CompletedGood  int
	ScrapQty       int
	Task           *SnapshotTask
}

type snapshotMatBuild struct {
	ItemID       string
	ItemName     string
	QtyRequired  int
	QtyIssued    int
	QtyReserved  int
	QtyRemaining int
}

type snapshotMatOutput struct {
	ID            string
	Name          string
	Req           int
	Issued        int
	Reserved      int
	Remaining     int
	Short         int
	Ready         int
	Blocked       bool
	BlockedReason string
	Sources       []TaskMaterialSource
}

type snapshotSupply struct {
	ItemID     string
	Qty        int
	Time       int
	SourceType string
	SourceID   string
	Label      string
	ProducerWO string
	SourceRank int
}

type snapshotDowntimeRow struct {
	ID        int64
	MachineID string
	Reason    string
	Start     time.Time
	End       time.Time
}

// BuildSnapshot builds one immutable finite-capacity snapshot from committed
// state. Confirmed orders that never received a work order are reported as an
// error: a trial must not look better merely by dropping an entire order.
func (s *Service) BuildSnapshot(ctx context.Context, name string) (*ScheduleSnapshot, error) {
	st, err := s.state(ctx, s.DB)
	if err != nil {
		return nil, err
	}
	anchor, err := parseTimeValue(st.AnchorAt)
	if err != nil {
		return nil, err
	}
	clock, err := parseTimeValue(st.ClockAt)
	if err != nil {
		return nil, err
	}
	loc, err := loadLocation(st.Timezone)
	if err != nil {
		return nil, err
	}
	nowRel := maxInt(0, relativeMinFloor(anchor, clock))
	horizon := st.HorizonMin
	if nowRel+2*1440 > horizon {
		horizon = nowRel + 7*1440
	}

	// A confirmed order with no work order at all must be surfaced, not omitted.
	rows, err := s.DB.QueryContext(ctx, `SELECT o.id FROM orders o WHERE o.status='confirmed'
		AND NOT EXISTS (SELECT 1 FROM work_orders wo WHERE wo.order_id=o.id) ORDER BY o.id`)
	if err != nil {
		return nil, err
	}
	missing := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		missing = append(missing, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(missing) > 0 {
		return nil, fieldsE(http.StatusConflict, "orders_without_work_orders",
			"仍有已确认订单尚未生成工单，不能以漏排订单的方式试算："+strings.Join(missing, "、"),
			map[string]any{"order_ids": missing})
	}

	shifts, err := s.loadShifts(ctx)
	if err != nil {
		return nil, err
	}
	if len(shifts) == 0 {
		return nil, E(http.StatusUnprocessableEntity, "calendar_missing", "尚未配置班次与设备日历")
	}

	workCenters := map[string]string{}
	rows, err = s.DB.QueryContext(ctx, `SELECT id,name FROM work_centers`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var id, nm string
		if err := rows.Scan(&id, &nm); err != nil {
			rows.Close()
			return nil, err
		}
		workCenters[id] = nm
	}
	rows.Close()

	machines := []MachineView{}
	rows, err = s.DB.QueryContext(ctx, `SELECT m.id,m.name,m.work_center_id,COALESCE(w.name,''),m.speed_pct,m.active
		FROM machines m LEFT JOIN work_centers w ON w.id=m.work_center_id ORDER BY m.id`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var m MachineView
		var active int
		if err := rows.Scan(&m.ID, &m.Name, &m.WorkCenterID, &m.WorkCenter, &m.SpeedPct, &active); err != nil {
			rows.Close()
			return nil, err
		}
		m.Active = active == 1
		if m.WorkCenter == "" {
			m.WorkCenter = workCenters[m.WorkCenterID]
		}
		machines = append(machines, m)
	}
	rows.Close()
	machinesByWC := map[string][]MachineView{}
	for _, m := range machines {
		if m.Active {
			machinesByWC[m.WorkCenterID] = append(machinesByWC[m.WorkCenterID], m)
		}
	}

	downtimes := []snapshotDowntimeRow{}
	rows, err = s.DB.QueryContext(ctx, `SELECT id,machine_id,start_at,end_at,reason FROM downtime_windows ORDER BY start_at,id`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var d snapshotDowntimeRow
		var sa, ea string
		if err := rows.Scan(&d.ID, &d.MachineID, &sa, &ea, &d.Reason); err != nil {
			rows.Close()
			return nil, err
		}
		d.Start, err = parseTimeValue(sa)
		if err != nil {
			rows.Close()
			return nil, err
		}
		d.End, err = parseTimeValue(ea)
		if err != nil {
			rows.Close()
			return nil, err
		}
		downtimes = append(downtimes, d)
	}
	rows.Close()

	// Only non-closed WOs of confirmed orders are in this plan. Closed WOs are
	// history; confirmed orders with all WOs closed are listed in meta.
	rows, err = s.DB.QueryContext(ctx, `SELECT wo.id,wo.order_id,wo.order_line_id,wo.item_id,it.name,wo.qty,o.due_at,
		wo.priority_weight,wo.queue_position,wo.status,o.customer
		FROM work_orders wo JOIN orders o ON o.id=wo.order_id JOIN items it ON it.id=wo.item_id
		WHERE wo.status NOT IN ('closed','cancelled') AND o.status='confirmed'
		ORDER BY wo.queue_position,wo.id`)
	if err != nil {
		return nil, err
	}
	woBuilds := []*snapshotWOBuild{}
	woByID := map[string]*snapshotWOBuild{}
	for rows.Next() {
		w := &snapshotWOBuild{}
		var lineID sql.NullInt64
		if err := rows.Scan(&w.ID, &w.OrderID, &lineID, &w.ItemID, &w.ItemName, &w.Qty, &w.OrderDueAt,
			&w.Weight, &w.QueuePosition, &w.Status, &w.Customer); err != nil {
			rows.Close()
			return nil, err
		}
		if lineID.Valid {
			v := lineID.Int64
			w.OrderLineID = &v
		}
		due, err := parseTimeValue(w.OrderDueAt)
		if err != nil {
			rows.Close()
			return nil, err
		}
		w.OrderDueMin = relativeMinFloor(anchor, due)
		woBuilds = append(woBuilds, w)
		woByID[w.ID] = w
	}
	rows.Close()
	if len(woBuilds) == 0 {
		return nil, E(http.StatusConflict, "no_work_orders", "当前没有可排程工单，请先从需求生成并释放工单")
	}

	taskByID := map[string]*SnapshotTask{}
	maxFixedEnd := 0
	for _, w := range woBuilds {
		opRows, err := s.DB.QueryContext(ctx, `SELECT id,seq,code,name,work_center_id,setup_min,run_min_per_unit,
			planned_machine_id,planned_start,planned_end,planned_min,locked,status,
			actual_machine_id,actual_start,actual_end,completed_good,scrap_qty
			FROM work_order_operations WHERE work_order_id=? ORDER BY seq,id`, w.ID)
		if err != nil {
			return nil, err
		}
		for opRows.Next() {
			op := &snapshotOpBuild{}
			if err := opRows.Scan(&op.ID, &op.Seq, &op.Code, &op.Name, &op.WorkCenterID, &op.SetupMin, &op.RunMinPerUnit,
				&op.PlannedMachine, &op.PlannedStart, &op.PlannedEnd, &op.PlannedMin, &op.Locked, &op.Status,
				&op.ActualMachine, &op.ActualStart, &op.ActualEnd, &op.CompletedGood, &op.ScrapQty); err != nil {
				opRows.Close()
				return nil, err
			}
			op.WorkCenterName = workCenters[op.WorkCenterID]
			w.Ops = append(w.Ops, op)
		}
		opRows.Close()
		if err := opRows.Err(); err != nil {
			return nil, err
		}
		if len(w.Ops) == 0 {
			return nil, fmt.Errorf("work order %s has no operations", w.ID)
		}

		matRows, err := s.DB.QueryContext(ctx, `SELECT wom.item_id,it.name,wom.qty_required,wom.qty_issued
			FROM work_order_materials wom JOIN items it ON it.id=wom.item_id WHERE wom.work_order_id=? ORDER BY wom.item_id`, w.ID)
		if err != nil {
			return nil, err
		}
		for matRows.Next() {
			m := &snapshotMatBuild{}
			if err := matRows.Scan(&m.ItemID, &m.ItemName, &m.QtyRequired, &m.QtyIssued); err != nil {
				matRows.Close()
				return nil, err
			}
			w.Materials = append(w.Materials, m)
		}
		matRows.Close()
		reserved := map[string]int{}
		resRows, err := s.DB.QueryContext(ctx, `SELECT r.item_id,COALESCE(SUM(r.qty),0) FROM reservations r JOIN lots l ON l.id=r.lot_id
			WHERE r.work_order_id=? AND r.status='active' AND l.frozen=0 GROUP BY r.item_id`, w.ID)
		if err != nil {
			return nil, err
		}
		for resRows.Next() {
			var item string
			var qty int
			if err := resRows.Scan(&item, &qty); err != nil {
				resRows.Close()
				return nil, err
			}
			reserved[item] = qty
		}
		resRows.Close()
		for _, m := range w.Materials {
			m.QtyReserved = reserved[m.ItemID]
			m.QtyRemaining = m.QtyRequired - m.QtyIssued - m.QtyReserved
			if m.QtyRemaining < 0 {
				m.QtyRemaining = 0
			}
		}

		for i, op := range w.Ops {
			t := &SnapshotTask{
				TaskID:           fmt.Sprintf("%s:%d", w.ID, op.Seq),
				WorkOrderID:      w.ID,
				OrderID:          w.OrderID,
				OrderLineID:      w.OrderLineID,
				ItemID:           w.ItemID,
				ItemName:         w.ItemName,
				Seq:              op.Seq,
				Code:             op.Code,
				Name:             op.Name,
				WorkCenterID:     op.WorkCenterID,
				WorkCenterName:   op.WorkCenterName,
				Qty:              w.Qty,
				CompletedGood:    op.CompletedGood,
				ScrapQty:         op.ScrapQty,
				Status:           op.Status,
				QueuePosition:    w.QueuePosition,
				Weight:           w.Weight,
				DueMin:           w.OrderDueMin,
				MaterialReadyMin: nowRel,
				MinStart:         nowRel,
				Candidates:       []string{},
				Durations:        map[string]int{},
				Predecessors:     []string{},
			}
			if t.WorkCenterName == "" {
				t.WorkCenterName = op.WorkCenterID
			}
			for _, m := range machinesByWC[op.WorkCenterID] {
				t.Candidates = append(t.Candidates, m.ID)
				t.Durations[m.ID] = operationDuration(op.SetupMin, op.RunMinPerUnit, w.Qty, m.SpeedPct)
			}
			sort.Strings(t.Candidates)
			if len(t.Candidates) == 0 {
				return nil, E(http.StatusUnprocessableEntity, "machine_missing", "工序找不到可用设备："+w.ID+"/"+strconv.Itoa(op.Seq))
			}
			if i > 0 {
				t.Predecessors = append(t.Predecessors, fmt.Sprintf("%s:%d", w.ID, w.Ops[i-1].Seq))
			}
			switch op.Status {
			case "done":
				mid, startS, endS := op.ActualMachine.String, op.ActualStart.String, op.ActualEnd.String
				if mid == "" {
					mid = op.PlannedMachine.String
				}
				if startS == "" {
					startS = op.PlannedStart.String
				}
				if endS == "" {
					endS = op.PlannedEnd.String
				}
				if mid == "" || startS == "" || endS == "" {
					return nil, E(http.StatusUnprocessableEntity, "fixed_task_missing_actual", "已完成工序缺少实际设备或时间："+t.TaskID)
				}
				if _, ok := t.Durations[mid]; !ok {
					return nil, E(http.StatusUnprocessableEntity, "fixed_machine_invalid", "已完成工序设备不在候选集："+t.TaskID)
				}
				stt, eerr := parseTimeValue(startS)
				if eerr != nil {
					return nil, eerr
				}
				ent, err := parseTimeValue(endS)
				if err != nil {
					return nil, err
				}
				fs, fe := maxInt(0, relativeMinFloor(anchor, stt)), relativeMinFloor(anchor, ent)
				if fe <= fs {
					fe = fs + maxInt(1, t.Durations[mid])
				}
				t.Locked, t.FixedMachineID, t.FixedStart, t.FixedEnd = true, mid, intPtr(fs), intPtr(fe)
				if fe > maxFixedEnd {
					maxFixedEnd = fe
				}
			case "in_progress", "paused":
				mid, startS := op.ActualMachine.String, op.ActualStart.String
				if mid == "" {
					mid = op.PlannedMachine.String
				}
				if startS == "" {
					startS = op.PlannedStart.String
				}
				if mid == "" || startS == "" {
					return nil, E(http.StatusUnprocessableEntity, "fixed_task_missing_actual", "执行中工序缺少实际设备或开始时间："+t.TaskID)
				}
				if _, ok := t.Durations[mid]; !ok {
					return nil, E(http.StatusUnprocessableEntity, "fixed_machine_invalid", "执行中工序设备不在候选集："+t.TaskID)
				}
				stt, eerr := parseTimeValue(startS)
				if eerr != nil {
					return nil, eerr
				}
				fs := maxInt(0, relativeMinFloor(anchor, stt))
				dur := t.Durations[mid]
				if op.PlannedMin.Valid && op.PlannedMin.Int64 > 0 {
					dur = int(op.PlannedMin.Int64)
				}
				fe := fs + dur
				t.Locked, t.FixedMachineID, t.FixedStart, t.FixedEnd = true, mid, intPtr(fs), intPtr(fe)
				if fe > maxFixedEnd {
					maxFixedEnd = fe
				}
			case "pending":
				if op.Locked {
					mid := op.PlannedMachine.String
					if mid == "" || op.PlannedStart.String == "" {
						return nil, E(http.StatusUnprocessableEntity, "locked_task_not_planned", "锁定工序缺少已发布设备或时间："+t.TaskID)
					}
					if _, ok := t.Durations[mid]; !ok {
						return nil, E(http.StatusUnprocessableEntity, "locked_machine_invalid", "锁定工序的设备不在候选集："+t.TaskID)
					}
					stt, eerr := parseTimeValue(op.PlannedStart.String)
					if eerr != nil {
						return nil, eerr
					}
					fs := maxInt(0, relativeMinFloor(anchor, stt))
					fe := fs + t.Durations[mid]
					t.Locked, t.FixedMachineID, t.FixedStart, t.FixedEnd = true, mid, intPtr(fs), intPtr(fe)
					if fe > maxFixedEnd {
						maxFixedEnd = fe
					}
				}
			}
			op.Task = t
			taskByID[t.TaskID] = t
		}
		w.FirstTaskID = w.Ops[0].Task.TaskID
		w.LastTaskID = w.Ops[len(w.Ops)-1].Task.TaskID
	}

	if maxFixedEnd+1 > horizon {
		horizon = maxFixedEnd + 1
	}

	// Machine availability = shift calendar minus downtime.
	horizonEnd := anchor.Add(time.Duration(horizon) * time.Minute)
	localAnchor := anchor.In(loc)
	downtimeByMachine := map[string][][2]int{}
	downtimeOut := []SnapshotDowntime{}
	for _, d := range downtimes {
		ds, de := relativeMinFloor(anchor, d.Start), relativeMinFloor(anchor, d.End)
		if de <= 0 || ds >= horizon {
			continue
		}
		ds, de = maxInt(ds, 0), minInt(de, horizon)
		if de <= ds {
			continue
		}
		downtimeByMachine[d.MachineID] = append(downtimeByMachine[d.MachineID], [2]int{ds, de})
		downtimeOut = append(downtimeOut, SnapshotDowntime{ID: d.ID, MachineID: d.MachineID, Reason: d.Reason, StartMin: ds, EndMin: de, StartAt: d.Start.Format(time.RFC3339), EndAt: d.End.Format(time.RFC3339)})
	}
	sort.Slice(downtimeOut, func(i, j int) bool {
		if downtimeOut[i].MachineID == downtimeOut[j].MachineID {
			return downtimeOut[i].StartMin < downtimeOut[j].StartMin
		}
		return downtimeOut[i].MachineID < downtimeOut[j].MachineID
	})
	resources := make([]SnapshotResource, 0, len(machines))
	for _, m := range machines {
		if !m.Active {
			continue
		}
		windows := [][2]int{}
		for i := 0; i < horizon/1440+3; i++ {
			dayLocal := time.Date(localAnchor.Year(), localAnchor.Month(), localAnchor.Day()+i, 0, 0, 0, 0, loc)
			bit := weekdayBit(dayLocal.Weekday())
			for _, sh := range shifts {
				if sh.Weekdays&bit == 0 {
					continue
				}
				ss := dayLocal.Add(time.Duration(sh.StartMin) * time.Minute)
				ee := dayLocal.Add(time.Duration(sh.EndMin) * time.Minute)
				if ss.Before(anchor) {
					ss = anchor
				}
				if ee.After(horizonEnd) {
					ee = horizonEnd
				}
				if !ee.After(ss) {
					continue
				}
				sr, er := relativeMinFloor(anchor, ss), relativeMinFloor(anchor, ee)
				if er > sr {
					windows = append(windows, [2]int{sr, er})
				}
			}
		}
		windows = mergeWindows(windows)
		for _, cut := range mergeWindows(downtimeByMachine[m.ID]) {
			windows = subtractInterval(windows, cut[0], cut[1])
		}
		resources = append(resources, SnapshotResource{ID: m.ID, Name: m.Name, WorkCenterID: m.WorkCenterID, WorkCenterName: m.WorkCenter, Windows: windows})
	}

	// Free stock = available ledger after active reservations, excluding frozen
	// lots entirely. Quarantine/hold/rejected were never supply.
	freeOnHand := map[string]int{}
	rows, err = s.DB.QueryContext(ctx, `SELECT l.item_id,COALESCE(SUM(CASE WHEN sl.bucket='available' AND l.frozen=0 THEN sl.qty_delta ELSE 0 END),0)
		FROM lots l LEFT JOIN stock_ledger sl ON sl.lot_id=l.id GROUP BY l.item_id`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var item string
		var qty int
		if err := rows.Scan(&item, &qty); err != nil {
			rows.Close()
			return nil, err
		}
		freeOnHand[item] = qty
	}
	rows.Close()
	activeReserved := map[string]int{}
	rows, err = s.DB.QueryContext(ctx, `SELECT r.item_id,COALESCE(SUM(r.qty),0) FROM reservations r JOIN lots l ON l.id=r.lot_id WHERE r.status='active' AND l.frozen=0 GROUP BY r.item_id`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var item string
		var qty int
		if err := rows.Scan(&item, &qty); err != nil {
			rows.Close()
			return nil, err
		}
		activeReserved[item] = qty
	}
	rows.Close()
	suppliesByItem := map[string][]*snapshotSupply{}
	for item, q := range freeOnHand {
		free := q - activeReserved[item]
		if free < 0 {
			free = 0
		}
		if free > 0 {
			suppliesByItem[item] = append(suppliesByItem[item], &snapshotSupply{ItemID: item, Qty: free, Time: 0, SourceType: "on_hand", SourceID: "on_hand", Label: "现有可用库存", SourceRank: 0})
		}
	}
	rows, err = s.DB.QueryContext(ctx, `SELECT pol.id,pol.item_id,pol.po_id,pol.line_no,(pol.qty_ordered-pol.qty_received),pol.promised_at
		FROM purchase_order_lines pol JOIN purchase_orders po ON po.id=pol.po_id
		WHERE po.status IN ('confirmed','partially_received') AND pol.qty_ordered>pol.qty_received
		ORDER BY pol.promised_at,pol.id`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var id int64
		var item, poid, promised string
		var lineNo, qty int
		if err := rows.Scan(&id, &item, &poid, &lineNo, &qty, &promised); err != nil {
			rows.Close()
			return nil, err
		}
		pt, err := parseTimeValue(promised)
		if err != nil {
			rows.Close()
			return nil, err
		}
		rel := maxInt(0, relativeMinFloor(anchor, pt))
		suppliesByItem[item] = append(suppliesByItem[item], &snapshotSupply{ItemID: item, Qty: qty, Time: rel, SourceType: "purchase_order", SourceID: strconv.FormatInt(id, 10), Label: fmt.Sprintf("%s / 行 %d（确认在途）", poid, lineNo), SourceRank: 1})
	}
	rows.Close()
	// Open work orders are future supply. Receipts already in stock were
	// deducted from remaining output, so the same pieces are not counted twice.
	for _, w := range woBuilds {
		var rec int
		if err := s.DB.QueryRowContext(ctx, `SELECT received_qty FROM work_orders WHERE id=?`, w.ID).Scan(&rec); err != nil {
			return nil, err
		}
		remain := w.Qty - rec
		if remain > 0 {
			suppliesByItem[w.ItemID] = append(suppliesByItem[w.ItemID], &snapshotSupply{ItemID: w.ItemID, Qty: remain, Time: 0, SourceType: "work_order_output", SourceID: w.ID, Label: w.ID + " 产出", ProducerWO: w.ID, SourceRank: 2})
		}
	}
	for _, list := range suppliesByItem {
		sort.SliceStable(list, func(i, j int) bool {
			if list[i].Time == list[j].Time {
				if list[i].SourceRank == list[j].SourceRank {
					return list[i].SourceID < list[j].SourceID
				}
				return list[i].SourceRank < list[j].SourceRank
			}
			return list[i].Time < list[j].Time
		})
	}

	// Allocate each component's supply to consuming WOs only once. Order is
	// order due -> WO queue -> WO id: deterministic and shared by every method.
	demandWOs := append([]*snapshotWOBuild(nil), woBuilds...)
	sort.SliceStable(demandWOs, func(i, j int) bool {
		if demandWOs[i].OrderDueMin != demandWOs[j].OrderDueMin {
			return demandWOs[i].OrderDueMin < demandWOs[j].OrderDueMin
		}
		if demandWOs[i].QueuePosition != demandWOs[j].QueuePosition {
			return demandWOs[i].QueuePosition < demandWOs[j].QueuePosition
		}
		return demandWOs[i].ID < demandWOs[j].ID
	})
	crossEdges := map[string]map[string]bool{} // consumer first task -> producer last tasks
	addCrossEdge := func(from, to string) {
		if from == "" || to == "" || from == to {
			return
		}
		if crossEdges[to] == nil {
			crossEdges[to] = map[string]bool{}
		}
		crossEdges[to][from] = true
	}
	for _, w := range demandWOs {
		w.ReadyMin = nowRel
		for _, m := range w.Materials {
			out := &snapshotMatOutput{ID: m.ItemID, Name: m.ItemName, Req: m.QtyRequired, Issued: m.QtyIssued, Reserved: m.QtyReserved, Ready: nowRel}
			out.Remaining = m.QtyRequired - m.QtyIssued - m.QtyReserved
			if out.Remaining < 0 {
				out.Remaining = 0
			}
			ready := nowRel
			if m.QtyIssued < m.QtyRequired {
				if m.QtyReserved > 0 {
					out.Sources = append(out.Sources, TaskMaterialSource{ItemID: m.ItemID, Qty: m.QtyReserved, SourceType: "reservation", SourceID: "reserved:" + w.ID, Label: "已为本工单预留（非冻结）", AvailableAtMin: nowRel})
				}
				need := out.Remaining
				if need > 0 {
					for _, sp := range suppliesByItem[m.ItemID] {
						if need <= 0 || sp.Qty <= 0 {
							continue
						}
						if sp.SourceType == "work_order_output" && sp.ProducerWO == w.ID {
							continue
						}
						take := minInt(need, sp.Qty)
						sp.Qty -= take
						need -= take
						ready = maxInt(ready, sp.Time)
						out.Sources = append(out.Sources, TaskMaterialSource{ItemID: m.ItemID, Qty: take, SourceType: sp.SourceType, SourceID: sp.SourceID, Label: sp.Label, AvailableAtMin: sp.Time})
						if sp.SourceType == "work_order_output" {
							if producer := woByID[sp.ProducerWO]; producer != nil {
								addCrossEdge(producer.LastTaskID, w.FirstTaskID)
							}
						}
					}
				}
				if need > 0 {
					out.Short = need
					out.Blocked = true
					out.BlockedReason = fmt.Sprintf("缺少 %d 件 %s 且无已确认供给", need, m.ItemName)
					out.Remaining = need
					w.Blocked = true
				}
			}
			if ready > horizon {
				out.Blocked = true
				if out.BlockedReason == "" {
					out.BlockedReason = "确认供给晚于当前排程时域"
				}
				w.Blocked = true
			}
			if out.Blocked {
				out.Ready = horizon + 1
			} else {
				out.Ready = ready
			}
			out.Short = maxInt(out.Short, 0)
			w.ReadyMin = maxInt(w.ReadyMin, out.Ready)
			w.MatOutputs = append(w.MatOutputs, out)
		}
		if w.Blocked {
			w.ReadyMin = horizon + 1
		}
	}

	// Attach cross-WO precedence and assemble final immutable task rows.
	for consumer, producers := range crossEdges {
		if t, ok := taskByID[consumer]; ok {
			for p := range producers {
				t.Predecessors = append(t.Predecessors, p)
			}
		}
	}
	for _, w := range woBuilds {
		for _, op := range w.Ops {
			op.Task.MaterialReadyMin = w.ReadyMin
			op.Task.MaterialBlocked = w.Blocked && !op.Task.Locked
			if op.Task.Locked {
				op.Task.MaterialReadyMin = nowRel
				op.Task.MaterialBlocked = false
			}
			for _, mo := range w.MatOutputs {
				if mo.Blocked || len(mo.Sources) > 0 {
					op.Task.MaterialSources = append(op.Task.MaterialSources, mo.Sources...)
				}
			}
			op.Task.Predecessors = uniqueSorted(op.Task.Predecessors)
			sort.Strings(op.Task.Candidates)
		}
	}

	tasks := make([]SnapshotTask, 0, len(taskByID))
	workOrders := make([]SnapshotWorkOrder, 0, len(woBuilds))
	for _, w := range woBuilds {
		wom := SnapshotWorkOrder{
			WorkOrderID: w.ID, OrderID: w.OrderID, ItemID: w.ItemID, ItemName: w.ItemName,
			Qty: w.Qty, Status: w.Status, QueuePosition: w.QueuePosition,
			MaterialReadyMin: w.ReadyMin, MaterialBlocked: w.Blocked,
			Materials: []SnapshotWOMaterial{}, TaskIDs: []string{},
		}
		for _, mo := range w.MatOutputs {
			wom.Materials = append(wom.Materials, SnapshotWOMaterial{
				ItemID: mo.ID, ItemName: mo.Name, QtyRequired: mo.Req, QtyIssued: mo.Issued,
				QtyReserved: mo.Reserved, QtyRemaining: mo.Remaining, QtyShort: mo.Short,
				ReadyMin: mo.Ready, Blocked: mo.Blocked, BlockedReason: mo.BlockedReason, Sources: mo.Sources,
			})
		}
		for _, op := range w.Ops {
			tasks = append(tasks, *op.Task)
			wom.TaskIDs = append(wom.TaskIDs, op.Task.TaskID)
		}
		workOrders = append(workOrders, wom)
	}
	if err := validateSnapshotPrecedence(tasks); err != nil {
		return nil, err
	}

	successors := map[string][]string{}
	for i := range tasks {
		for _, p := range tasks[i].Predecessors {
			successors[p] = append(successors[p], tasks[i].TaskID)
		}
	}
	orderByID := map[string]*snapshotWOBuild{}
	for _, w := range woBuilds {
		orderByID[w.OrderID] = w
	}
	orderIDs := make([]string, 0, len(orderByID))
	for id := range orderByID {
		orderIDs = append(orderIDs, id)
	}
	sort.Strings(orderIDs)
	ordersOut := make([]SnapshotOrder, 0, len(orderIDs))
	for _, oid := range orderIDs {
		w := orderByID[oid]
		terminal := []string{}
		for i := range tasks {
			if tasks[i].OrderID == oid && len(successors[tasks[i].TaskID]) == 0 {
				terminal = append(terminal, tasks[i].TaskID)
			}
		}
		if len(terminal) == 0 {
			return nil, fmt.Errorf("order %s has no terminal task after material precedence", oid)
		}
		sort.Strings(terminal)
		ordersOut = append(ordersOut, SnapshotOrder{OrderID: oid, Customer: w.Customer, DueMin: w.OrderDueMin, Weight: w.Weight, TerminalTaskIDs: terminal})
	}
	sort.Slice(ordersOut, func(i, j int) bool {
		if ordersOut[i].DueMin == ordersOut[j].DueMin {
			return ordersOut[i].OrderID < ordersOut[j].OrderID
		}
		return ordersOut[i].DueMin < ordersOut[j].DueMin
	})
	sort.SliceStable(tasks, func(i, j int) bool {
		if tasks[i].QueuePosition != tasks[j].QueuePosition {
			return tasks[i].QueuePosition < tasks[j].QueuePosition
		}
		if tasks[i].WorkOrderID != tasks[j].WorkOrderID {
			return tasks[i].WorkOrderID < tasks[j].WorkOrderID
		}
		return tasks[i].Seq < tasks[j].Seq
	})
	sort.SliceStable(workOrders, func(i, j int) bool {
		if workOrders[i].QueuePosition != workOrders[j].QueuePosition {
			return workOrders[i].QueuePosition < workOrders[j].QueuePosition
		}
		return workOrders[i].WorkOrderID < workOrders[j].WorkOrderID
	})

	excluded := []string{}
	rows, err = s.DB.QueryContext(ctx, `SELECT o.id FROM orders o WHERE o.status='confirmed' AND NOT EXISTS
		(SELECT 1 FROM work_orders wo WHERE wo.order_id=o.id AND wo.status NOT IN ('closed','cancelled')) ORDER BY o.id`)
	if err == nil {
		for rows.Next() {
			var id string
			if rows.Scan(&id) == nil {
				excluded = append(excluded, id)
			}
		}
		rows.Close()
	}
	instance := fmt.Sprintf("SNP-%s-v%d", anchor.Format("20060102T1504Z"), st.StateVersion)
	snap := &ScheduleSnapshot{
		ProtocolVersion: solverProtocolVersion,
		InstanceID:      instance,
		Name:            name,
		TimeOrigin:      st.AnchorAt,
		BusinessTime:    st.ClockAt,
		Timezone:        st.Timezone,
		HorizonMin:      horizon,
		GeneratedAt:     nowUTC(),
		StateVersion:    st.StateVersion,
		Orders:          ordersOut,
		Resources:       resources,
		Tasks:           tasks,
		WorkOrders:      workOrders,
		Downtime:        downtimeOut,
		Shifts:          shifts,
		Meta: map[string]any{
			"now_min": nowRel, "excluded_orders": excluded,
			"source": "live business database; deterministic material allocation",
		},
	}
	return snap, nil
}

func uniqueSorted(in []string) []string {
	if len(in) == 0 {
		return []string{}
	}
	sort.Strings(in)
	out := in[:1]
	for _, s := range in[1:] {
		if s != out[len(out)-1] {
			out = append(out, s)
		}
	}
	return out
}

func (s *Service) loadShifts(ctx context.Context) ([]ShiftView, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id,name,start_min,end_min,weekdays FROM shifts ORDER BY start_min,id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ShiftView{}
	for rows.Next() {
		var sh ShiftView
		if err := rows.Scan(&sh.ID, &sh.Name, &sh.StartMin, &sh.EndMin, &sh.Weekdays); err != nil {
			return nil, err
		}
		out = append(out, sh)
	}
	return out, rows.Err()
}

func validateSnapshotPrecedence(tasks []SnapshotTask) error {
	byID := make(map[string]*SnapshotTask, len(tasks))
	for i := range tasks {
		byID[tasks[i].TaskID] = &tasks[i]
	}
	indeg := make(map[string]int, len(tasks))
	succ := make(map[string][]string)
	for _, t := range tasks {
		for _, p := range t.Predecessors {
			if _, ok := byID[p]; !ok {
				return E(http.StatusUnprocessableEntity, "snapshot_predecessor_missing", "工序前置任务不存在："+p)
			}
			indeg[t.TaskID]++
			succ[p] = append(succ[p], t.TaskID)
		}
	}
	queue := []string{}
	for id := range byID {
		if indeg[id] == 0 {
			queue = append(queue, id)
		}
	}
	visited := 0
	for len(queue) > 0 {
		cur := queue[len(queue)-1]
		queue = queue[:len(queue)-1]
		visited++
		for _, n := range succ[cur] {
			indeg[n]--
			if indeg[n] == 0 {
				queue = append(queue, n)
			}
		}
	}
	if visited != len(tasks) {
		return E(http.StatusUnprocessableEntity, "snapshot_cycle", "工单/物料依赖形成环，无法排程；请检查 BOM 与跨工单供给")
	}
	return nil
}
