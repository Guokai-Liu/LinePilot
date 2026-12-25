package linepilot

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
)

type InspectionResultInput struct {
	PassQty   int    `json:"pass_qty"`
	ReworkQty int    `json:"rework_qty"`
	RejectQty int    `json:"reject_qty"`
	Notes     string `json:"notes"`
}

type InspectionOutcome struct {
	Inspection      Inspection `json:"inspection"`
	WorkOrderStatus string     `json:"work_order_status,omitempty"`
	QualifiedQty    int        `json:"qualified_qty,omitempty"`
	ReworkRecordID  int64      `json:"rework_record_id,omitempty"`
	AvailableAdded  int        `json:"available_added,omitempty"`
	RejectedQty     int        `json:"rejected_qty,omitempty"`
}

func (s *Service) RecordInspectionResult(ctx context.Context, actorID string, inspectionID int64, in InspectionResultInput, idemKey string) (*InspectionOutcome, error) {
	if in.PassQty < 0 || in.ReworkQty < 0 || in.RejectQty < 0 {
		return nil, fieldsE(400, "invalid_inspection_result", "合格、返工与拒收数量不能为负", map[string]any{})
	}
	var out InspectionOutcome
	action := "inspection_result:" + strconv.FormatInt(inspectionID, 10)
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		if raw, ok, err := idempotencyLookup(ctx, tx, idemKey, action); err != nil {
			return err
		} else if ok {
			return json.Unmarshal(raw, &out)
		}
		var kind, status, workOrderID string
		var receiptID string
		var qtyInspected, qtyPass, qtyRework, qtyReject int
		var existingRework int64
		err := tx.QueryRowContext(ctx, `SELECT i.kind,i.status,COALESCE(i.work_order_id,''),COALESCE(r.id,''),i.qty_inspected,i.qty_pass,i.qty_rework,i.qty_reject,COALESCE(i.rework_record_id,0)
			FROM inspections i LEFT JOIN receipts r ON r.inspection_id=i.id WHERE i.id=?`, inspectionID).
			Scan(&kind, &status, &workOrderID, &receiptID, &qtyInspected, &qtyPass, &qtyRework, &qtyReject, &existingRework)
		if err == sql.ErrNoRows {
			return E(404, "inspection_not_found", "检验记录不存在")
		}
		if err != nil {
			return err
		}
		if status != "pending" {
			return E(409, "inspection_already_completed", "该检验记录已完成，不能重复判定")
		}
		if in.PassQty+in.ReworkQty+in.RejectQty != qtyInspected {
			return fieldsE(400, "inspection_sum_mismatch", fmt.Sprintf("合格 + 返工 + 拒收必须等于送检数量 %d", qtyInspected), map[string]any{"qty_inspected": qtyInspected})
		}
		st, err := s.state(ctx, tx)
		if err != nil {
			return err
		}
		notes := strings.TrimSpace(in.Notes)
		switch kind {
		case "incoming":
			if in.ReworkQty != 0 {
				return E(422, "incoming_rework_unsupported", "来料检验仅支持合格放行或拒收，不支持返工")
			}
			if receiptID == "" {
				return E(409, "incoming_receipt_missing", "来料检验缺少对应收货单")
			}
			var lotID int64
			var receiptQty int
			if err := tx.QueryRowContext(ctx, `SELECT lot_id,qty FROM receipts WHERE id=?`, receiptID).Scan(&lotID, &receiptQty); err != nil {
				return err
			}
			if receiptQty != qtyInspected {
				return E(409, "inspection_qty_mismatch", "检验数量与收货数量不一致，请联系管理员核查")
			}
			lot, err := getLotByID(ctx, tx, lotID)
			if err != nil {
				return err
			}
			if lot.Frozen {
				return E(409, "lot_frozen", "批次已冻结，不能放行或拒收："+lot.LotCode)
			}
			qAvail, err := lotBucketQty(ctx, tx, lotID, "quarantine")
			if err != nil {
				return err
			}
			if qAvail < qtyInspected {
				return E(409, "quarantine_short", "待检库存不足，不能判定")
			}
			keyBase := fmt.Sprintf("inspection:%d:%s", inspectionID, st.ClockAt)
			if in.PassQty > 0 {
				if err := addLedger(ctx, tx, lot.ItemID, lotID, "quarantine", -in.PassQty, "incoming_inspection_pass", "inspection", strconv.FormatInt(inspectionID, 10), actorID, st.ClockAt, keyBase+":pass:out"); err != nil {
					return err
				}
				if err := addLedger(ctx, tx, lot.ItemID, lotID, "available", in.PassQty, "incoming_inspection_pass", "inspection", strconv.FormatInt(inspectionID, 10), actorID, st.ClockAt, keyBase+":pass:in"); err != nil {
					return err
				}
			}
			if in.RejectQty > 0 {
				if err := addLedger(ctx, tx, lot.ItemID, lotID, "quarantine", -in.RejectQty, "incoming_inspection_reject", "inspection", strconv.FormatInt(inspectionID, 10), actorID, st.ClockAt, keyBase+":reject:out"); err != nil {
					return err
				}
				if err := addLedger(ctx, tx, lot.ItemID, lotID, "rejected", in.RejectQty, "incoming_inspection_reject", "inspection", strconv.FormatInt(inspectionID, 10), actorID, st.ClockAt, keyBase+":reject:in"); err != nil {
					return err
				}
			}
			out = InspectionOutcome{AvailableAdded: in.PassQty, RejectedQty: in.RejectQty}
		case "final", "recheck":
			if workOrderID == "" {
				return E(409, "inspection_work_order_missing", "成品检验缺少工单")
			}
			var woStatus string
			var woQty, qualified, received int
			if err := tx.QueryRowContext(ctx, `SELECT status,qty,qualified_qty,received_qty FROM work_orders WHERE id=?`, workOrderID).Scan(&woStatus, &woQty, &qualified, &received); err != nil {
				return err
			}
			if kind == "final" && woStatus != "awaiting_qc" {
				return E(409, "work_order_state_conflict", "工单当前状态不是待检，不能做完工检验："+woStatus)
			}
			if kind == "recheck" && woStatus != "rework" {
				return E(409, "work_order_state_conflict", "工单当前状态不是返工中，不能做复检："+woStatus)
			}
			if qualified+in.PassQty > woQty {
				return E(409, "over_qualified", "累加合格数量超过工单数量，拒绝重复计产")
			}
			newQualified := qualified + in.PassQty
			newReworkID := int64(0)
			if in.ReworkQty > 0 {
				rr, err := tx.ExecContext(ctx, `INSERT INTO rework_records(work_order_id,inspection_id,qty,status,created_at) VALUES(?,?,?,'open',?)`, workOrderID, inspectionID, in.ReworkQty, st.ClockAt)
				if err != nil {
					return err
				}
				newReworkID, _ = rr.LastInsertId()
			}
			var openReworks int
			if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM rework_records WHERE work_order_id=? AND status='open'`, workOrderID).Scan(&openReworks); err != nil {
				return err
			}
			newWOStatus := "awaiting_receipt"
			if openReworks > 0 {
				newWOStatus = "rework"
			}
			if _, err := tx.ExecContext(ctx, `UPDATE work_orders SET qualified_qty=?,status=? WHERE id=?`, newQualified, newWOStatus, workOrderID); err != nil {
				return err
			}
			out.WorkOrderStatus = newWOStatus
			out.QualifiedQty = newQualified
			out.ReworkRecordID = newReworkID
		default:
			return E(422, "unknown_inspection_kind", "未知检验类型："+kind)
		}
		if _, err := tx.ExecContext(ctx, `UPDATE inspections SET status='completed',qty_pass=?,qty_rework=?,qty_reject=?,inspector_id=?,inspected_at=?,notes=?
			WHERE id=?`, in.PassQty, in.ReworkQty, in.RejectQty, actorID, st.ClockAt, notes, inspectionID); err != nil {
			return err
		}
		if out.ReworkRecordID > 0 {
			if _, err := tx.ExecContext(ctx, `UPDATE inspections SET rework_record_id=? WHERE id=?`, out.ReworkRecordID, inspectionID); err != nil {
				return err
			}
		}
		insp, err := getInspectionByID(ctx, tx, inspectionID)
		if err != nil {
			return err
		}
		out.Inspection = *insp
		if _, err := s.bumpState(ctx, tx, actorID, "inspection.completed", "inspection", strconv.FormatInt(inspectionID, 10), map[string]any{
			"kind": kind, "pass_qty": in.PassQty, "rework_qty": in.ReworkQty, "reject_qty": in.RejectQty, "work_order_id": workOrderID, "rework_record_id": out.ReworkRecordID,
		}); err != nil {
			return err
		}
		return idempotencyStore(ctx, tx, idemKey, action, out)
	})
	if err != nil {
		return nil, err
	}
	var v int
	_ = s.DB.QueryRowContext(ctx, `SELECT state_version FROM scenario_state WHERE id=1`).Scan(&v)
	s.afterChange("inspection.completed", "inspection", strconv.FormatInt(inspectionID, 10), v)
	return &out, nil
}

func (s *Service) CompleteRework(ctx context.Context, actorID string, reworkID int64) (*Inspection, error) {
	var inspID int64
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		var woID, status string
		var qty int
		err := tx.QueryRowContext(ctx, `SELECT work_order_id,status,qty FROM rework_records WHERE id=?`, reworkID).Scan(&woID, &status, &qty)
		if err == sql.ErrNoRows {
			return E(404, "rework_not_found", "返工记录不存在")
		}
		if err != nil {
			return err
		}
		if status != "open" {
			return E(409, "rework_already_completed", "返工记录已完成，不能重复提交")
		}
		st, err := s.state(ctx, tx)
		if err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, `UPDATE rework_records SET status='completed',completed_at=?,completed_by=? WHERE id=? AND status='open'`, st.ClockAt, actorID, reworkID)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return E(409, "rework_already_completed", "返工记录已完成")
		}
		ir, err := tx.ExecContext(ctx, `INSERT INTO inspections(kind,status,work_order_id,qty_inspected,created_at,created_by,rework_record_id,notes)
			VALUES('recheck','pending',?,?,?,?,?,?)`, woID, qty, st.ClockAt, actorID, reworkID, "返工完成，等待复检")
		if err != nil {
			return err
		}
		inspID, _ = ir.LastInsertId()
		if _, err := s.bumpState(ctx, tx, actorID, "rework.completed", "rework_record", strconv.FormatInt(reworkID, 10), map[string]any{"work_order_id": woID, "qty": qty, "recheck_inspection_id": inspID}); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	var v int
	_ = s.DB.QueryRowContext(ctx, `SELECT state_version FROM scenario_state WHERE id=1`).Scan(&v)
	s.afterChange("rework.completed", "rework_record", strconv.FormatInt(reworkID, 10), v)
	return getInspectionByID(ctx, s.DB, inspID)
}

var _ = http.StatusOK
