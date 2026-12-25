package linepilot

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
)

type ReservationView struct {
	ID          int64  `json:"id"`
	WorkOrderID string `json:"work_order_id"`
	ItemID      string `json:"item_id"`
	ItemName    string `json:"item_name,omitempty"`
	LotID       int64  `json:"lot_id"`
	LotCode     string `json:"lot_code,omitempty"`
	Qty         int    `json:"qty"`
	Status      string `json:"status"`
	CreatedAt   string `json:"created_at"`
	ConsumedAt  string `json:"consumed_at,omitempty"`
}

type MaterialShortage struct {
	ItemID   string `json:"item_id"`
	ItemName string `json:"item_name,omitempty"`
	Qty      int    `json:"qty"`
	Reason   string `json:"reason,omitempty"`
}

type ReserveResult struct {
	WorkOrderID string             `json:"work_order_id"`
	Reserved    []ReservationView  `json:"reserved"`
	Shortage    []MaterialShortage `json:"shortage"`
	CreatedQty  int                `json:"created_qty"`
}

type IssueResult struct {
	WorkOrderID string           `json:"work_order_id"`
	IssuedQty   int              `json:"issued_qty"`
	Components  []IssueComponent `json:"components"`
}

type IssueComponent struct {
	ItemID   string `json:"item_id"`
	ItemName string `json:"item_name"`
	Qty      int    `json:"qty"`
}

func (s *Service) ListWorkOrders(ctx context.Context) ([]WorkOrder, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT wo.id,wo.order_id,wo.order_line_id,wo.item_id,it.name,wo.qty,wo.due_at,wo.priority_weight,
		wo.queue_position,wo.status,wo.bom_id,COALESCE(b.revision,''),wo.routing_id,COALESCE(r.revision,''),wo.source,wo.created_at,COALESCE(wo.released_at,''),
		wo.qualified_qty,wo.received_qty,COALESCE(wo.closed_at,'')
		FROM work_orders wo JOIN items it ON it.id=wo.item_id LEFT JOIN boms b ON b.id=wo.bom_id LEFT JOIN routings r ON r.id=wo.routing_id
		ORDER BY CASE wo.status WHEN 'in_progress' THEN 0 WHEN 'released' THEN 1 WHEN 'rework' THEN 2 WHEN 'awaiting_qc' THEN 3 WHEN 'awaiting_receipt' THEN 4 WHEN 'paused' THEN 5 WHEN 'planned' THEN 6 ELSE 7 END,wo.queue_position,wo.id`)
	if err != nil {
		return nil, err
	}
	out := []WorkOrder{}
	idx := map[string]int{}
	for rows.Next() {
		var w WorkOrder
		var lineID sql.NullInt64
		if err := rows.Scan(&w.ID, &w.OrderID, &lineID, &w.ItemID, &w.ItemName, &w.Qty, &w.DueAt, &w.PriorityWeight, &w.QueuePosition, &w.Status,
			&w.BomID, &w.BomRevision, &w.RoutingID, &w.RoutingRevision, &w.Source, &w.CreatedAt, &w.ReleasedAt, &w.QualifiedQty, &w.ReceivedQty, &w.ClosedAt); err != nil {
			rows.Close()
			return nil, err
		}
		if lineID.Valid {
			v := lineID.Int64
			w.OrderLineID = &v
		}
		w.Operations = []WorkOrderOperationView{}
		w.Materials = []WorkOrderMaterialView{}
		w.NextAction = workOrderNextAction(&w)
		idx[w.ID] = len(out)
		out = append(out, w)
	}
	rows.Close()
	rows, err = s.DB.QueryContext(ctx, `SELECT o.work_order_id,o.id,o.seq,o.code,o.name,o.work_center_id,COALESCE(wc.name,''),o.setup_min,o.run_min_per_unit,
		COALESCE(o.planned_machine_id,''),COALESCE(o.planned_start,''),COALESCE(o.planned_end,''),COALESCE(o.planned_min,0),o.locked,o.status,
		COALESCE(o.actual_machine_id,''),COALESCE(o.actual_start,''),COALESCE(o.actual_end,''),o.completed_good,o.scrap_qty
		FROM work_order_operations o LEFT JOIN work_centers wc ON wc.id=o.work_center_id ORDER BY o.work_order_id,o.seq`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var v WorkOrderOperationView
		var locked int
		if err := rows.Scan(&v.WorkOrderID, &v.ID, &v.Seq, &v.Code, &v.Name, &v.WorkCenterID, &v.WorkCenterName, &v.SetupMin, &v.RunMinPerUnit,
			&v.PlannedMachineID, &v.PlannedStart, &v.PlannedEnd, &v.PlannedMin, &locked, &v.Status, &v.ActualMachineID, &v.ActualStart, &v.ActualEnd, &v.CompletedGood, &v.ScrapQty); err != nil {
			rows.Close()
			return nil, err
		}
		v.Locked = locked == 1
		if i, ok := idx[v.WorkOrderID]; ok {
			v.RemainingQty = maxInt(0, out[i].Qty-v.CompletedGood)
			out[i].Operations = append(out[i].Operations, v)
		}
	}
	rows.Close()
	rows, err = s.DB.QueryContext(ctx, `SELECT wom.work_order_id,wom.item_id,it.name,wom.qty_required,wom.qty_issued,
		COALESCE((SELECT SUM(r.qty) FROM reservations r WHERE r.work_order_id=wom.work_order_id AND r.item_id=wom.item_id AND r.status='active'),0)
		FROM work_order_materials wom JOIN items it ON it.id=wom.item_id ORDER BY wom.work_order_id,wom.item_id`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var woID string
		var v WorkOrderMaterialView
		if err := rows.Scan(&woID, &v.ItemID, &v.ItemName, &v.QtyRequired, &v.QtyIssued, &v.QtyReserved); err != nil {
			rows.Close()
			return nil, err
		}
		v.QtyRemaining = maxInt(0, v.QtyRequired-v.QtyIssued)
		v.Gap = maxInt(0, v.QtyRequired-v.QtyIssued-v.QtyReserved)
		if i, ok := idx[woID]; ok {
			out[i].Materials = append(out[i].Materials, v)
		}
	}
	rows.Close()
	return out, rows.Err()
}

func workOrderNextAction(w *WorkOrder) string {
	switch w.Status {
	case "planned":
		return "等待排程发布"
	case "released":
		for _, m := range w.Materials {
			if m.QtyIssued < m.QtyRequired {
				return "备料 / 领料"
			}
		}
		return "开工"
	case "in_progress":
		return "报工"
	case "paused":
		return "续工"
	case "awaiting_qc":
		return "完工检验"
	case "rework":
		return "返修 / 复检"
	case "awaiting_receipt":
		return "完工入库"
	}
	return ""
}

func (s *Service) ReserveWorkOrderMaterials(ctx context.Context, actorID, woID string) (*ReserveResult, error) {
	var out ReserveResult
	var version int
	out.WorkOrderID = woID
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		var status string
		if err := tx.QueryRowContext(ctx, `SELECT status FROM work_orders WHERE id=?`, woID).Scan(&status); err == sql.ErrNoRows {
			return E(404, "work_order_not_found", "工单不存在")
		} else if err != nil {
			return err
		}
		if status != "planned" && status != "released" && status != "in_progress" && status != "paused" {
			return E(409, "work_order_state_conflict", "工单当前状态不能备料："+status)
		}
		st, err := s.state(ctx, tx)
		if err != nil {
			return err
		}
		type matRow struct {
			item, name               string
			required, issued, active int
		}
		mats := []matRow{}
		rows, err := tx.QueryContext(ctx, `SELECT wom.item_id,it.name,wom.qty_required,wom.qty_issued,
			COALESCE((SELECT SUM(r.qty) FROM reservations r WHERE r.work_order_id=wom.work_order_id AND r.item_id=wom.item_id AND r.status='active'),0)
			FROM work_order_materials wom JOIN items it ON it.id=wom.item_id WHERE wom.work_order_id=? ORDER BY wom.item_id`, woID)
		if err != nil {
			return err
		}
		for rows.Next() {
			var m matRow
			if err := rows.Scan(&m.item, &m.name, &m.required, &m.issued, &m.active); err != nil {
				rows.Close()
				return err
			}
			mats = append(mats, m)
		}
		rows.Close()
		for _, m := range mats {
			need := m.required - m.issued - m.active
			if need <= 0 {
				continue
			}
			lrows, err := tx.QueryContext(ctx, `SELECT l.id,l.lot_code,l.created_at,
				COALESCE((SELECT SUM(sl.qty_delta) FROM stock_ledger sl WHERE sl.lot_id=l.id AND sl.bucket='available'),0) AS avail,
				COALESCE((SELECT SUM(r.qty) FROM reservations r WHERE r.lot_id=l.id AND r.status='active'),0) AS reserved
				FROM lots l WHERE l.item_id=? AND l.frozen=0 ORDER BY l.created_at,l.id`, m.item)
			if err != nil {
				return err
			}
			type lotRow struct {
				id              int64
				code, created   string
				avail, reserved int
			}
			lots := []lotRow{}
			for lrows.Next() {
				var l lotRow
				if err := lrows.Scan(&l.id, &l.code, &l.created, &l.avail, &l.reserved); err != nil {
					lrows.Close()
					return err
				}
				lots = append(lots, l)
			}
			lrows.Close()
			for _, l := range lots {
				if need <= 0 {
					break
				}
				free := l.avail - l.reserved
				if free <= 0 {
					continue
				}
				take := minInt(need, free)
				rr, err := tx.ExecContext(ctx, `INSERT INTO reservations(work_order_id,item_id,lot_id,qty,status,created_at,created_by) VALUES(?,?,?,?,'active',?,?)`,
					woID, m.item, l.id, take, st.ClockAt, actorID)
				if err != nil {
					return err
				}
				rid, _ := rr.LastInsertId()
				out.Reserved = append(out.Reserved, ReservationView{ID: rid, WorkOrderID: woID, ItemID: m.item, ItemName: m.name, LotID: l.id, LotCode: l.code, Qty: take, Status: "active", CreatedAt: st.ClockAt})
				out.CreatedQty += take
				need -= take
			}
			if need > 0 {
				out.Shortage = append(out.Shortage, MaterialShortage{ItemID: m.item, ItemName: m.name, Qty: need, Reason: "非冻结可用库存不足；请先收货、检验放行或补充供应"})
			}
		}
		if out.CreatedQty > 0 {
			version, err = s.bumpState(ctx, tx, actorID, "work_order.materials.reserved", "work_order", woID, map[string]any{"created_qty": out.CreatedQty, "shortage": out.Shortage})
			if err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if version > 0 {
		s.afterChange("work_order.materials.reserved", "work_order", woID, version)
	}
	return &out, nil
}

func (s *Service) IssueWorkOrderMaterials(ctx context.Context, actorID, woID string) (*IssueResult, error) {
	var out IssueResult
	out.WorkOrderID = woID
	out.Components = []IssueComponent{}
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		var status string
		if err := tx.QueryRowContext(ctx, `SELECT status FROM work_orders WHERE id=?`, woID).Scan(&status); err == sql.ErrNoRows {
			return E(404, "work_order_not_found", "工单不存在")
		} else if err != nil {
			return err
		}
		if status != "released" && status != "in_progress" && status != "paused" {
			return E(409, "work_order_state_conflict", "工单当前状态不能领料："+status)
		}
		st, err := s.state(ctx, tx)
		if err != nil {
			return err
		}
		rows, err := tx.QueryContext(ctx, `SELECT r.id,r.item_id,r.lot_id,r.qty,l.lot_code,l.frozen,l.source_type,it.name
			FROM reservations r JOIN lots l ON l.id=r.lot_id JOIN items it ON it.id=r.item_id
			WHERE r.work_order_id=? AND r.status='active' ORDER BY r.id`, woID)
		if err != nil {
			return err
		}
		type resv struct {
			id, lotID               int64
			item, lotCode, itemName string
			qty                     int
			frozen                  int
		}
		list := []resv{}
		for rows.Next() {
			var r resv
			var src string
			if err := rows.Scan(&r.id, &r.item, &r.lotID, &r.qty, &r.lotCode, &r.frozen, &src, &r.itemName); err != nil {
				rows.Close()
				return err
			}
			list = append(list, r)
		}
		rows.Close()
		if len(list) == 0 {
			return E(409, "no_active_reservation", "没有可领用的预留；请先完成备料预留（待检、冻结库存不能领用）")
		}
		byItem := map[string]int{}
		for _, r := range list {
			if r.frozen == 1 {
				return E(409, "lot_frozen", "批次已冻结，不能发料："+r.lotCode)
			}
			avail, err := lotBucketQty(ctx, tx, r.lotID, "available")
			if err != nil {
				return err
			}
			// Conservative: available bucket minus other active reservations on this lot.
			var other int
			if err := tx.QueryRowContext(ctx, `SELECT COALESCE(SUM(qty),0) FROM reservations WHERE lot_id=? AND status='active' AND id<>?`, r.lotID, r.id).Scan(&other); err != nil {
				return err
			}
			if avail-other < r.qty {
				return E(409, "stock_insufficient", "可用库存不足，无法发料："+r.lotCode)
			}
			var required, issued int
			if err := tx.QueryRowContext(ctx, `SELECT qty_required,qty_issued FROM work_order_materials WHERE work_order_id=? AND item_id=?`, woID, r.item).Scan(&required, &issued); err != nil {
				return err
			}
			if issued+r.qty > required {
				return E(409, "over_issue", "领料数量超过工单需求："+r.item)
			}
			if _, err := tx.ExecContext(ctx, `UPDATE reservations SET status='consumed',consumed_at=? WHERE id=? AND status='active'`, st.ClockAt, r.id); err != nil {
				return err
			}
			if err := addLedger(ctx, tx, r.item, r.lotID, "available", -r.qty, "work_order_issue", "work_order", woID, actorID, st.ClockAt, fmt.Sprintf("issue:%s:%d", woID, r.id)); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO work_order_inputs(work_order_id,lot_id,item_id,qty,issued_at) VALUES(?,?,?,?,?)`, woID, r.lotID, r.item, r.qty, st.ClockAt); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `UPDATE work_order_materials SET qty_issued=qty_issued+? WHERE work_order_id=? AND item_id=?`, r.qty, woID, r.item); err != nil {
				return err
			}
			byItem[r.item] += r.qty
			out.IssuedQty += r.qty
		}
		for item, qty := range byItem {
			var name string
			_ = tx.QueryRowContext(ctx, `SELECT name FROM items WHERE id=?`, item).Scan(&name)
			out.Components = append(out.Components, IssueComponent{ItemID: item, ItemName: name, Qty: qty})
		}
		sort.Slice(out.Components, func(i, j int) bool { return out.Components[i].ItemID < out.Components[j].ItemID })
		version, err := s.bumpState(ctx, tx, actorID, "work_order.materials.issued", "work_order", woID, map[string]any{"issued_qty": out.IssuedQty, "components": out.Components})
		if err != nil {
			return err
		}
		_ = version
		return nil
	})
	if err != nil {
		return nil, err
	}
	var v int
	_ = s.DB.QueryRowContext(ctx, `SELECT state_version FROM scenario_state WHERE id=1`).Scan(&v)
	s.afterChange("work_order.materials.issued", "work_order", woID, v)
	return &out, nil
}

type OperationReportInput struct {
	QtyGood  int    `json:"qty_good"`
	QtyScrap int    `json:"qty_scrap"`
	Note     string `json:"note"`
}

type OperationOutcome struct {
	WorkOrderID     string `json:"work_order_id"`
	OperationID     int64  `json:"operation_id"`
	OperationSeq    int    `json:"seq"`
	Status          string `json:"status"`
	CompletedGood   int    `json:"completed_good"`
	ScrapQty        int    `json:"scrap_qty"`
	WorkOrderStatus string `json:"work_order_status"`
	InspectionID    int64  `json:"inspection_id,omitempty"`
	ReportID        int64  `json:"report_id,omitempty"`
}

func (s *Service) loadOperationForUpdate(ctx context.Context, tx *sql.Tx, woID string, seq int) (int64, *WorkOrderOperationView, int, int, string, error) {
	var op WorkOrderOperationView
	var locked int
	var woQty int
	var woStatus string
	err := tx.QueryRowContext(ctx, `SELECT o.id,o.seq,o.code,o.name,o.work_center_id,COALESCE(wc.name,''),o.setup_min,o.run_min_per_unit,
		COALESCE(o.planned_machine_id,''),COALESCE(o.planned_start,''),COALESCE(o.planned_end,''),COALESCE(o.planned_min,0),o.locked,o.status,
		COALESCE(o.actual_machine_id,''),COALESCE(o.actual_start,''),COALESCE(o.actual_end,''),o.completed_good,o.scrap_qty,wo.qty,wo.status
		FROM work_order_operations o JOIN work_orders wo ON wo.id=o.work_order_id LEFT JOIN work_centers wc ON wc.id=o.work_center_id
		WHERE o.work_order_id=? AND o.seq=?`, woID, seq).
		Scan(&op.ID, &op.Seq, &op.Code, &op.Name, &op.WorkCenterID, &op.WorkCenterName, &op.SetupMin, &op.RunMinPerUnit, &op.PlannedMachineID, &op.PlannedStart, &op.PlannedEnd, &op.PlannedMin,
			&locked, &op.Status, &op.ActualMachineID, &op.ActualStart, &op.ActualEnd, &op.CompletedGood, &op.ScrapQty, &woQty, &woStatus)
	if err == sql.ErrNoRows {
		return 0, nil, 0, 0, "", E(404, "operation_not_found", "工序不存在")
	}
	if err != nil {
		return 0, nil, 0, 0, "", err
	}
	op.WorkOrderID = woID
	op.Locked = locked == 1
	return op.ID, &op, woQty, locked, woStatus, nil
}

func (s *Service) StartOperation(ctx context.Context, actorID, woID string, seq int, machineID string) (*OperationOutcome, error) {
	var out OperationOutcome
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		opID, op, _, _, woStatus, err := s.loadOperationForUpdate(ctx, tx, woID, seq)
		if err != nil {
			return err
		}
		if op.Status != "pending" {
			return E(409, "operation_state_conflict", "工序当前状态不是待开工："+op.Status)
		}
		if woStatus != "released" && woStatus != "in_progress" {
			return E(409, "work_order_state_conflict", "工单当前状态不能开工："+woStatus)
		}
		var pendingBefore, doneBefore int
		if err := tx.QueryRowContext(ctx, `SELECT COALESCE(SUM(CASE WHEN status NOT IN ('done') THEN 1 ELSE 0 END),0),COALESCE(SUM(CASE WHEN status='done' THEN 1 ELSE 0 END),0)
			FROM work_order_operations WHERE work_order_id=? AND seq<?`, woID, seq).Scan(&pendingBefore, &doneBefore); err != nil {
			return err
		}
		if pendingBefore > 0 {
			return E(409, "previous_operation_not_done", "前序工序尚未完工，不能开工本工序")
		}
		// Every component requirement must be actually issued (not reserved and
		// not merely planned inbound) before the first operation may start.
		var unissued int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM work_order_materials WHERE work_order_id=? AND qty_issued<qty_required`, woID).Scan(&unissued); err != nil {
			return err
		}
		if unissued > 0 {
			return E(409, "material_not_issued", "仍有组件未完成预留并领料，现场不能开工（确认在途/待检不等于可领用）")
		}
		machine := strings.TrimSpace(machineID)
		if machine == "" {
			machine = op.PlannedMachineID
		}
		if machine == "" {
			return E(409, "operation_not_scheduled", "工序没有已发布的设备计划，不能开工")
		}
		var candidate int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM work_order_operations o JOIN machines m ON m.work_center_id=o.work_center_id
			WHERE o.id=? AND m.id=? AND m.active=1`, opID, machine).Scan(&candidate); err != nil {
			return err
		}
		if candidate == 0 {
			return E(422, "invalid_machine", "所选设备不属于该工序工作中心："+machine)
		}
		st, err := s.state(ctx, tx)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE work_order_operations SET status='in_progress',actual_machine_id=?,actual_start=?,started_by=? WHERE id=? AND status='pending'`, machine, st.ClockAt, actorID, opID); err != nil {
			return err
		}
		if woStatus == "released" {
			if _, err := tx.ExecContext(ctx, `UPDATE work_orders SET status='in_progress' WHERE id=?`, woID); err != nil {
				return err
			}
		}
		if _, err := s.bumpState(ctx, tx, actorID, "operation.started", "work_order_operation", strconv.FormatInt(opID, 10), map[string]any{"work_order_id": woID, "seq": seq, "machine_id": machine}); err != nil {
			return err
		}
		out = OperationOutcome{WorkOrderID: woID, OperationID: opID, OperationSeq: seq, Status: "in_progress", CompletedGood: op.CompletedGood, ScrapQty: op.ScrapQty, WorkOrderStatus: "in_progress"}
		return nil
	})
	if err != nil {
		return nil, err
	}
	var v int
	_ = s.DB.QueryRowContext(ctx, `SELECT state_version FROM scenario_state WHERE id=1`).Scan(&v)
	s.afterChange("operation.started", "work_order", woID, v)
	return &out, nil
}

func (s *Service) PauseOperation(ctx context.Context, actorID, woID string, seq int) (*OperationOutcome, error) {
	var out OperationOutcome
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		opID, op, _, _, _, err := s.loadOperationForUpdate(ctx, tx, woID, seq)
		if err != nil {
			return err
		}
		if op.Status != "in_progress" {
			return E(409, "operation_state_conflict", "只有执行中的工序可暂停，当前状态："+op.Status)
		}
		if _, err := tx.ExecContext(ctx, `UPDATE work_order_operations SET status='paused' WHERE id=?`, opID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE work_orders SET status='paused' WHERE id=?`, woID); err != nil {
			return err
		}
		if _, err := s.bumpState(ctx, tx, actorID, "operation.paused", "work_order_operation", strconv.FormatInt(opID, 10), map[string]any{"work_order_id": woID, "seq": seq}); err != nil {
			return err
		}
		out = OperationOutcome{WorkOrderID: woID, OperationID: opID, OperationSeq: seq, Status: "paused", CompletedGood: op.CompletedGood, ScrapQty: op.ScrapQty, WorkOrderStatus: "paused"}
		return nil
	})
	if err != nil {
		return nil, err
	}
	var v int
	_ = s.DB.QueryRowContext(ctx, `SELECT state_version FROM scenario_state WHERE id=1`).Scan(&v)
	s.afterChange("operation.paused", "work_order", woID, v)
	return &out, nil
}

func (s *Service) ResumeOperation(ctx context.Context, actorID, woID string, seq int) (*OperationOutcome, error) {
	var out OperationOutcome
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		opID, op, _, _, _, err := s.loadOperationForUpdate(ctx, tx, woID, seq)
		if err != nil {
			return err
		}
		if op.Status != "paused" {
			return E(409, "operation_state_conflict", "只有已暂停的工序可续工，当前状态："+op.Status)
		}
		if _, err := tx.ExecContext(ctx, `UPDATE work_order_operations SET status='in_progress' WHERE id=?`, opID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE work_orders SET status='in_progress' WHERE id=?`, woID); err != nil {
			return err
		}
		if _, err := s.bumpState(ctx, tx, actorID, "operation.resumed", "work_order_operation", strconv.FormatInt(opID, 10), map[string]any{"work_order_id": woID, "seq": seq}); err != nil {
			return err
		}
		out = OperationOutcome{WorkOrderID: woID, OperationID: opID, OperationSeq: seq, Status: "in_progress", CompletedGood: op.CompletedGood, ScrapQty: op.ScrapQty, WorkOrderStatus: "in_progress"}
		return nil
	})
	if err != nil {
		return nil, err
	}
	var v int
	_ = s.DB.QueryRowContext(ctx, `SELECT state_version FROM scenario_state WHERE id=1`).Scan(&v)
	s.afterChange("operation.resumed", "work_order", woID, v)
	return &out, nil
}

func (s *Service) ReportOperation(ctx context.Context, actorID, woID string, seq int, in OperationReportInput, idemKey string) (*OperationOutcome, error) {
	if in.QtyGood < 0 || in.QtyScrap < 0 || in.QtyGood+in.QtyScrap <= 0 {
		return nil, fieldsE(400, "invalid_report_qty", "报工数量必须为非负整数，且本工序与报废合计大于 0", map[string]any{"field": "qty_good"})
	}
	var out OperationOutcome
	action := "operation_report:" + woID + ":" + strconv.Itoa(seq)
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		if raw, ok, err := idempotencyLookup(ctx, tx, idemKey, action); err != nil {
			return err
		} else if ok {
			return json.Unmarshal(raw, &out)
		}
		opID, op, woQty, _, _, err := s.loadOperationForUpdate(ctx, tx, woID, seq)
		if err != nil {
			return err
		}
		if op.Status != "in_progress" {
			return E(409, "operation_state_conflict", "只有执行中的工序可报工，当前状态："+op.Status)
		}
		if in.QtyGood > woQty-op.CompletedGood {
			return fieldsE(409, "over_report", fmt.Sprintf("合格报工 %d 超过剩余可报 %d，已拒绝超报", in.QtyGood, woQty-op.CompletedGood), map[string]any{"qty_remaining": woQty - op.CompletedGood})
		}
		st, err := s.state(ctx, tx)
		if err != nil {
			return err
		}
		rr, err := tx.ExecContext(ctx, `INSERT INTO operation_reports(operation_id,work_order_id,qty_good,qty_scrap,reported_at,reported_by,note,idempotency_key) VALUES(?,?,?,?,?,?,?,?)`,
			opID, woID, in.QtyGood, in.QtyScrap, st.ClockAt, actorID, strings.TrimSpace(in.Note), nullIfEmpty(idemKey))
		if err != nil {
			return err
		}
		reportID, _ := rr.LastInsertId()
		newGood, newScrap := op.CompletedGood+in.QtyGood, op.ScrapQty+in.QtyScrap
		newOpStatus := "in_progress"
		newWOStatus := "in_progress"
		var inspectionID int64
		if newGood == woQty {
			newOpStatus = "done"
			newWOStatus = "in_progress"
			var nextPending int
			if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM work_order_operations WHERE work_order_id=? AND seq>? AND status<>'done'`, woID, seq).Scan(&nextPending); err != nil {
				return err
			}
			if nextPending == 0 {
				newWOStatus = "awaiting_qc"
				ir, err := tx.ExecContext(ctx, `INSERT INTO inspections(kind,status,work_order_id,qty_inspected,created_at,created_by,notes) VALUES('final','pending',?,?,?,?,?)`,
					woID, woQty, st.ClockAt, actorID, "末道工序完工，等待完工检验")
				if err != nil {
					return err
				}
				inspectionID, _ = ir.LastInsertId()
			}
		}
		if _, err := tx.ExecContext(ctx, `UPDATE work_order_operations SET completed_good=?,scrap_qty=?,status=?,actual_end=CASE WHEN ?='done' THEN ? ELSE actual_end END WHERE id=?`,
			newGood, newScrap, newOpStatus, newOpStatus, st.ClockAt, opID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE work_orders SET status=? WHERE id=?`, newWOStatus, woID); err != nil {
			return err
		}
		out = OperationOutcome{WorkOrderID: woID, OperationID: opID, OperationSeq: seq, Status: newOpStatus, CompletedGood: newGood, ScrapQty: newScrap, WorkOrderStatus: newWOStatus, InspectionID: inspectionID, ReportID: reportID}
		if _, err := s.bumpState(ctx, tx, actorID, "operation.reported", "work_order", woID, map[string]any{"seq": seq, "qty_good": in.QtyGood, "qty_scrap": in.QtyScrap, "status": newOpStatus, "work_order_status": newWOStatus, "inspection_id": inspectionID}); err != nil {
			return err
		}
		return idempotencyStore(ctx, tx, idemKey, action, out)
	})
	if err != nil {
		return nil, err
	}
	var v int
	_ = s.DB.QueryRowContext(ctx, `SELECT state_version FROM scenario_state WHERE id=1`).Scan(&v)
	s.afterChange("operation.reported", "work_order", woID, v)
	return &out, nil
}

type FinishedReceiptResult struct {
	ReceiptID       string `json:"receipt_id"`
	WorkOrderID     string `json:"work_order_id"`
	LotID           int64  `json:"lot_id"`
	LotCode         string `json:"lot_code"`
	Qty             int    `json:"qty"`
	WorkOrderStatus string `json:"work_order_status"`
	QualifiedQty    int    `json:"qualified_qty"`
	ReceivedQty     int    `json:"received_qty"`
}

func (s *Service) ReceiveFinishedGoods(ctx context.Context, actorID, woID, idemKey string) (*FinishedReceiptResult, error) {
	var out FinishedReceiptResult
	action := "receive_finished:" + woID
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		if raw, ok, err := idempotencyLookup(ctx, tx, idemKey, action); err != nil {
			return err
		} else if ok {
			return json.Unmarshal(raw, &out)
		}
		var status, itemID, itemName string
		var qty, qualified, received int
		err := tx.QueryRowContext(ctx, `SELECT wo.status,wo.item_id,it.name,wo.qty,wo.qualified_qty,wo.received_qty FROM work_orders wo JOIN items it ON it.id=wo.item_id WHERE wo.id=?`, woID).
			Scan(&status, &itemID, &itemName, &qty, &qualified, &received)
		if err == sql.ErrNoRows {
			return E(404, "work_order_not_found", "工单不存在")
		}
		if err != nil {
			return err
		}
		if qualified <= received {
			return E(409, "nothing_to_receive", "工单没有已检验合格待入库数量")
		}
		if status != "rework" && status != "awaiting_receipt" {
			return E(409, "work_order_state_conflict", "工单当前状态不能成品入库："+status)
		}
		toReceive := qualified - received
		st, err := s.state(ctx, tx)
		if err != nil {
			return err
		}
		receiptID, _ := newDocID("FGR")
		lotCode, _ := newDocID("FG-" + itemID)
		lr, err := tx.ExecContext(ctx, `INSERT INTO lots(item_id,lot_code,source_type,source_id,work_order_id,created_at,note) VALUES(?,?,?,?,?,?,?)`,
			itemID, lotCode, "production", woID, woID, st.ClockAt, "完工合格入库")
		if err != nil {
			return err
		}
		lotID, _ := lr.LastInsertId()
		if err := addLedger(ctx, tx, itemID, lotID, "available", toReceive, "finished_receipt", "work_order", woID, actorID, st.ClockAt, "finished_receipt:"+receiptID); err != nil {
			return err
		}
		newReceived := received + toReceive
		newStatus := status
		if newReceived == qty {
			newStatus = "closed"
			if _, err := tx.ExecContext(ctx, `UPDATE work_orders SET received_qty=?,status='closed',closed_at=? WHERE id=?`, newReceived, st.ClockAt, woID); err != nil {
				return err
			}
		} else {
			if _, err := tx.ExecContext(ctx, `UPDATE work_orders SET received_qty=? WHERE id=?`, newReceived, woID); err != nil {
				return err
			}
		}
		out = FinishedReceiptResult{ReceiptID: receiptID, WorkOrderID: woID, LotID: lotID, LotCode: lotCode, Qty: toReceive, WorkOrderStatus: newStatus, QualifiedQty: qualified, ReceivedQty: newReceived}
		if _, err := s.bumpState(ctx, tx, actorID, "work_order.finished_received", "work_order", woID, map[string]any{"qty": toReceive, "lot_id": lotID, "lot_code": lotCode, "status": newStatus}); err != nil {
			return err
		}
		return idempotencyStore(ctx, tx, idemKey, action, out)
	})
	if err != nil {
		return nil, err
	}
	var v int
	_ = s.DB.QueryRowContext(ctx, `SELECT state_version FROM scenario_state WHERE id=1`).Scan(&v)
	s.afterChange("work_order.finished_received", "work_order", woID, v)
	return &out, nil
}

func (s *Service) CancelWorkOrder(ctx context.Context, actorID, woID string) error {
	var version int
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		var status string
		err := tx.QueryRowContext(ctx, `SELECT status FROM work_orders WHERE id=?`, woID).Scan(&status)
		if err == sql.ErrNoRows {
			return E(404, "work_order_not_found", "工单不存在")
		}
		if err != nil {
			return err
		}
		if status == "cancelled" {
			return nil
		}
		if status != "planned" && status != "released" {
			return E(409, "work_order_has_actual", "工单已开始执行或已产生实际流水，不能直接取消；必须走冲销/补偿流程")
		}
		var flows int
		if err := tx.QueryRowContext(ctx, `SELECT
			(SELECT COUNT(*) FROM operation_reports WHERE work_order_id=?)+(SELECT COUNT(*) FROM work_order_inputs WHERE work_order_id=?)+(SELECT COUNT(*) FROM work_order_inputs WHERE work_order_id=?)
			`, woID, woID, woID).Scan(&flows); err != nil {
			return err
		}
		var issued int
		_ = tx.QueryRowContext(ctx, `SELECT COALESCE(SUM(qty_issued),0) FROM work_order_materials WHERE work_order_id=?`, woID).Scan(&issued)
		if flows > 0 || issued > 0 {
			return E(409, "work_order_has_actual", "工单已有实际领料或报工流水，不能直接取消；必须走冲销/补偿流程")
		}
		st, err := s.state(ctx, tx)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE work_orders SET status='cancelled' WHERE id=?`, woID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE reservations SET status='released',released_at=? WHERE work_order_id=? AND status='active'`, st.ClockAt, woID); err != nil {
			return err
		}
		version, err = s.bumpState(ctx, tx, actorID, "work_order.cancelled", "work_order", woID, map[string]any{"released_reservations": true})
		return err
	})
	if err != nil {
		return err
	}
	if version > 0 {
		s.afterChange("work_order.cancelled", "work_order", woID, version)
	}
	return nil
}

var _ = http.StatusOK
