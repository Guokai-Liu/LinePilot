package linepilot

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
)

type ReworkRecord struct {
	ID           int64  `json:"id"`
	WorkOrderID  string `json:"work_order_id"`
	InspectionID int64  `json:"inspection_id"`
	Qty          int    `json:"qty"`
	Status       string `json:"status"`
	CreatedAt    string `json:"created_at"`
	CompletedAt  string `json:"completed_at,omitempty"`
	CompletedBy  string `json:"completed_by,omitempty"`
}

type InventoryOverview struct {
	Lots           []Lot           `json:"lots"`
	PurchaseOrders []PurchaseOrder `json:"purchase_orders"`
	Receipts       []Receipt       `json:"receipts"`
	Inspections    []Inspection    `json:"inspections"`
	Reworks        []ReworkRecord  `json:"rework_records"`
}

func (s *Service) GetInventoryOverview(ctx context.Context) (*InventoryOverview, error) {
	lots, err := s.ListLots(ctx)
	if err != nil {
		return nil, err
	}
	pos, err := s.ListPurchaseOrders(ctx)
	if err != nil {
		return nil, err
	}
	receipts, err := s.ListReceipts(ctx)
	if err != nil {
		return nil, err
	}
	inspections, err := s.ListInspections(ctx)
	if err != nil {
		return nil, err
	}
	reworks, err := s.ListReworks(ctx)
	if err != nil {
		return nil, err
	}
	return &InventoryOverview{Lots: lots, PurchaseOrders: pos, Receipts: receipts, Inspections: inspections, Reworks: reworks}, nil
}

func (s *Service) ListLots(ctx context.Context) ([]Lot, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT l.id,l.item_id,it.name,l.lot_code,l.source_type,COALESCE(l.source_id,''),COALESCE(l.work_order_id,''),
		COALESCE(l.supplier_id,''),l.created_at,l.frozen,COALESCE(l.frozen_reason,''),COALESCE(l.frozen_by,''),
		COALESCE(SUM(CASE WHEN sl.bucket='available' THEN sl.qty_delta ELSE 0 END),0),
		COALESCE(SUM(CASE WHEN sl.bucket='quarantine' THEN sl.qty_delta ELSE 0 END),0),
		COALESCE(SUM(CASE WHEN sl.bucket='hold' THEN sl.qty_delta ELSE 0 END),0),
		COALESCE(SUM(CASE WHEN sl.bucket='rejected' THEN sl.qty_delta ELSE 0 END),0),
		COALESCE((SELECT SUM(r.qty) FROM reservations r WHERE r.lot_id=l.id AND r.status='active'),0)
		FROM lots l JOIN items it ON it.id=l.item_id LEFT JOIN stock_ledger sl ON sl.lot_id=l.id
		GROUP BY l.id ORDER BY l.id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Lot{}
	for rows.Next() {
		var l Lot
		var frozen int
		if err := rows.Scan(&l.ID, &l.ItemID, &l.ItemName, &l.LotCode, &l.SourceType, &l.SourceID, &l.WorkOrderID, &l.SupplierID, &l.CreatedAt,
			&frozen, &l.FrozenReason, &l.FrozenBy, &l.Available, &l.Quarantine, &l.Hold, &l.Rejected, &l.Reserved); err != nil {
			return nil, err
		}
		l.Frozen = frozen == 1
		if l.Frozen {
			l.AvailableToPromise = 0
		} else {
			l.AvailableToPromise = maxInt(0, l.Available-l.Reserved)
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

func (s *Service) ListPurchaseOrders(ctx context.Context) ([]PurchaseOrder, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT po.id,po.supplier_id,COALESCE(sp.name,''),po.status,po.source,po.created_at,po.notes
		FROM purchase_orders po LEFT JOIN suppliers sp ON sp.id=po.supplier_id ORDER BY po.created_at DESC,po.id DESC`)
	if err != nil {
		return nil, err
	}
	out := []PurchaseOrder{}
	idx := map[string]int{}
	for rows.Next() {
		var po PurchaseOrder
		if err := rows.Scan(&po.ID, &po.SupplierID, &po.Supplier, &po.Status, &po.Source, &po.CreatedAt, &po.Notes); err != nil {
			rows.Close()
			return nil, err
		}
		po.Lines = []PurchaseOrderLine{}
		idx[po.ID] = len(out)
		out = append(out, po)
	}
	rows.Close()
	lrows, err := s.DB.QueryContext(ctx, `SELECT pol.id,pol.po_id,pol.line_no,pol.item_id,it.name,pol.qty_ordered,pol.qty_received,pol.promised_at,
		COALESCE((SELECT sg.id FROM mrp_suggestions sg WHERE sg.converted_doc_id=pol.po_id LIMIT 1),'')
		FROM purchase_order_lines pol JOIN items it ON it.id=pol.item_id ORDER BY pol.po_id,pol.line_no,pol.id`)
	if err != nil {
		return nil, err
	}
	for lrows.Next() {
		var l PurchaseOrderLine
		if err := lrows.Scan(&l.ID, &l.POID, &l.LineNo, &l.ItemID, &l.ItemName, &l.QtyOrdered, &l.QtyReceived, &l.PromisedAt, &l.SourceSuggID); err != nil {
			lrows.Close()
			return nil, err
		}
		l.QtyOpen = maxInt(0, l.QtyOrdered-l.QtyReceived)
		if i, ok := idx[l.POID]; ok {
			out[i].Lines = append(out[i].Lines, l)
		}
	}
	lrows.Close()
	return out, lrows.Err()
}

func (s *Service) ListReceipts(ctx context.Context) ([]Receipt, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT r.id,r.po_line_id,pol.po_id,pol.item_id,r.qty,r.lot_id,l.lot_code,r.received_at,r.received_by,COALESCE(r.inspection_id,0),pol.qty_ordered-pol.qty_received
		FROM receipts r JOIN purchase_order_lines pol ON pol.id=r.po_line_id JOIN lots l ON l.id=r.lot_id ORDER BY r.received_at DESC,r.id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Receipt{}
	for rows.Next() {
		var r Receipt
		if err := rows.Scan(&r.ID, &r.POLineID, &r.POID, &r.ItemID, &r.Qty, &r.LotID, &r.LotCode, &r.ReceivedAt, &r.ReceivedBy, &r.InspectionID, &r.POQtyOpen); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Service) ListInspections(ctx context.Context) ([]Inspection, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT i.id,i.kind,i.status,COALESCE(i.work_order_id,''),COALESCE(r.id,''),
		COALESCE(it.id,''),COALESCE(it.name,''),i.qty_inspected,i.qty_pass,i.qty_rework,i.qty_reject,
		COALESCE(i.inspector_id,''),COALESCE(i.inspected_at,''),i.created_at,COALESCE(i.rework_record_id,0),i.notes
		FROM inspections i LEFT JOIN receipts r ON r.inspection_id=i.id
		LEFT JOIN work_orders wo ON wo.id=i.work_order_id
		LEFT JOIN purchase_order_lines pol ON pol.id=r.po_line_id
		LEFT JOIN items it ON it.id=COALESCE(wo.item_id,pol.item_id)
		ORDER BY CASE i.status WHEN 'pending' THEN 0 ELSE 1 END,i.id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Inspection{}
	for rows.Next() {
		var i Inspection
		if err := rows.Scan(&i.ID, &i.Kind, &i.Status, &i.WorkOrderID, &i.ReceiptID, &i.ItemID, &i.ItemName, &i.QtyInspected, &i.QtyPass, &i.QtyRework, &i.QtyReject,
			&i.InspectorID, &i.InspectedAt, &i.CreatedAt, &i.ReworkRecordID, &i.Notes); err != nil {
			return nil, err
		}
		out = append(out, i)
	}
	return out, rows.Err()
}

func (s *Service) ListReworks(ctx context.Context) ([]ReworkRecord, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id,work_order_id,inspection_id,qty,status,created_at,COALESCE(completed_at,''),COALESCE(completed_by,'')
		FROM rework_records ORDER BY CASE status WHEN 'open' THEN 0 ELSE 1 END,id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ReworkRecord{}
	for rows.Next() {
		var r ReworkRecord
		if err := rows.Scan(&r.ID, &r.WorkOrderID, &r.InspectionID, &r.Qty, &r.Status, &r.CreatedAt, &r.CompletedAt, &r.CompletedBy); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

type ReceiptResult struct {
	Receipt    Receipt    `json:"receipt"`
	Lot        Lot        `json:"lot"`
	Inspection Inspection `json:"inspection"`
	POStatus   string     `json:"po_status"`
}

type ReceivePOInput struct {
	Qty  int    `json:"qty"`
	Note string `json:"note"`
}

func getInspectionByID(ctx context.Context, q Querier, id int64) (*Inspection, error) {
	var i Inspection
	var recID string
	var insp int
	err := q.QueryRowContext(ctx, `SELECT i.id,i.kind,i.status,COALESCE(i.work_order_id,''),COALESCE(r.id,''),
		COALESCE(it.id,''),COALESCE(it.name,''),i.qty_inspected,i.qty_pass,i.qty_rework,i.qty_reject,
		COALESCE(i.inspector_id,''),COALESCE(i.inspected_at,''),i.created_at,COALESCE(i.rework_record_id,0),i.notes
		FROM inspections i LEFT JOIN receipts r ON r.inspection_id=i.id
		LEFT JOIN work_orders wo ON wo.id=i.work_order_id LEFT JOIN purchase_order_lines pol ON pol.id=r.po_line_id
		LEFT JOIN items it ON it.id=COALESCE(wo.item_id,pol.item_id) WHERE i.id=?`, id).
		Scan(&i.ID, &i.Kind, &i.Status, &i.WorkOrderID, &recID, &i.ItemID, &i.ItemName, &i.QtyInspected, &i.QtyPass, &i.QtyRework, &i.QtyReject,
			&i.InspectorID, &i.InspectedAt, &i.CreatedAt, &insp, &i.Notes)
	if err == sql.ErrNoRows {
		return nil, E(404, "inspection_not_found", "检验记录不存在")
	}
	if err != nil {
		return nil, err
	}
	i.ReworkRecordID = int64(insp)
	return &i, nil
}

func getLotByID(ctx context.Context, q Querier, id int64) (*Lot, error) {
	var l Lot
	var frozen int
	err := q.QueryRowContext(ctx, `SELECT l.id,l.item_id,COALESCE(it.name,''),l.lot_code,l.source_type,COALESCE(l.source_id,''),COALESCE(l.work_order_id,''),COALESCE(l.supplier_id,''),l.created_at,l.frozen,
		COALESCE(l.frozen_reason,''),COALESCE(l.frozen_by,''),
		COALESCE((SELECT SUM(qty_delta) FROM stock_ledger WHERE lot_id=l.id AND bucket='available'),0),
		COALESCE((SELECT SUM(qty_delta) FROM stock_ledger WHERE lot_id=l.id AND bucket='quarantine'),0),
		COALESCE((SELECT SUM(qty_delta) FROM stock_ledger WHERE lot_id=l.id AND bucket='hold'),0),
		COALESCE((SELECT SUM(qty_delta) FROM stock_ledger WHERE lot_id=l.id AND bucket='rejected'),0),
		COALESCE((SELECT SUM(qty) FROM reservations WHERE lot_id=l.id AND status='active'),0)
		FROM lots l LEFT JOIN items it ON it.id=l.item_id WHERE l.id=?`, id).
		Scan(&l.ID, &l.ItemID, &l.ItemName, &l.LotCode, &l.SourceType, &l.SourceID, &l.WorkOrderID, &l.SupplierID, &l.CreatedAt, &frozen,
			&l.FrozenReason, &l.FrozenBy, &l.Available, &l.Quarantine, &l.Hold, &l.Rejected, &l.Reserved)
	if err == sql.ErrNoRows {
		return nil, E(404, "lot_not_found", "批次不存在")
	}
	if err != nil {
		return nil, err
	}
	l.Frozen = frozen == 1
	if l.Frozen {
		l.AvailableToPromise = 0
	} else {
		l.AvailableToPromise = maxInt(0, l.Available-l.Reserved)
	}
	return &l, nil
}

func (s *Service) ReceivePOLine(ctx context.Context, actorID string, lineID int64, in ReceivePOInput, idemKey string) (*ReceiptResult, error) {
	if in.Qty <= 0 {
		return nil, fieldsE(400, "invalid_receipt_qty", "收货数量必须为正整数", map[string]any{"field": "qty"})
	}
	var out ReceiptResult
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		if raw, ok, err := idempotencyLookup(ctx, tx, idemKey, "receive_po"); err != nil {
			return err
		} else if ok {
			return json.Unmarshal(raw, &out)
		}
		var poID, itemID, poStatus, supplierID string
		var qtyOrdered, qtyReceived int
		err := tx.QueryRowContext(ctx, `SELECT pol.po_id,pol.item_id,pol.qty_ordered,pol.qty_received,po.status,po.supplier_id
			FROM purchase_order_lines pol JOIN purchase_orders po ON po.id=pol.po_id WHERE pol.id=?`, lineID).
			Scan(&poID, &itemID, &qtyOrdered, &qtyReceived, &poStatus, &supplierID)
		if err == sql.ErrNoRows {
			return E(404, "po_line_not_found", "采购行不存在")
		}
		if err != nil {
			return err
		}
		if poStatus != "confirmed" && poStatus != "partially_received" {
			return E(409, "po_not_receivable", "采购单当前状态不可收货："+poStatus)
		}
		open := qtyOrdered - qtyReceived
		if in.Qty > open {
			return fieldsE(409, "over_receipt", fmt.Sprintf("收货数量 %d 超过未收数量 %d，超收已拒绝", in.Qty, open), map[string]any{"qty_open": open})
		}
		st, err := s.state(ctx, tx)
		if err != nil {
			return err
		}
		receiptID, err := newDocID("RCV")
		if err != nil {
			return err
		}
		lotCode, err := newDocID("LOT-" + itemID)
		if err != nil {
			return err
		}
		// lot first, receipt references it; source_id stores receipt for trace.
		lres, err := tx.ExecContext(ctx, `INSERT INTO lots(item_id,lot_code,source_type,source_id,supplier_id,created_at,note) VALUES(?,?,?,?,?,?,?)`,
			itemID, lotCode, "purchase", receiptID, supplierID, st.ClockAt, strings.TrimSpace(in.Note))
		if err != nil {
			return err
		}
		lotID, _ := lres.LastInsertId()
		res, err := tx.ExecContext(ctx, `INSERT INTO receipts(id,po_line_id,qty,lot_id,received_at,received_by,note,idempotency_key) VALUES(?,?,?,?,?,?,?,?)`,
			receiptID, lineID, in.Qty, lotID, st.ClockAt, actorID, strings.TrimSpace(in.Note), nullIfEmpty(idemKey))
		if err != nil {
			return err
		}
		if _, err := res.RowsAffected(); err != nil {
			return err
		}
		ires, err := tx.ExecContext(ctx, `INSERT INTO inspections(kind,status,qty_inspected,created_at,created_by,notes) VALUES('incoming','pending',?,?,?,?)`,
			in.Qty, st.ClockAt, actorID, "采购收货 "+receiptID+" 待检")
		if err != nil {
			return err
		}
		inspID, _ := ires.LastInsertId()
		if _, err := tx.ExecContext(ctx, `UPDATE receipts SET inspection_id=? WHERE id=?`, inspID, receiptID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE purchase_order_lines SET qty_received=qty_received+? WHERE id=? AND qty_received+?<=qty_ordered`, in.Qty, lineID, in.Qty); err != nil {
			return err
		}
		if err := addLedger(ctx, tx, itemID, lotID, "quarantine", in.Qty, "purchase_receipt", "receipt", receiptID, actorID, st.ClockAt, "receipt:"+receiptID); err != nil {
			return err
		}
		var stillOpen int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM purchase_order_lines WHERE po_id=? AND qty_received<qty_ordered`, poID).Scan(&stillOpen); err != nil {
			return err
		}
		newPOStatus := "partially_received"
		if stillOpen == 0 {
			newPOStatus = "received"
		}
		if _, err := tx.ExecContext(ctx, `UPDATE purchase_orders SET status=? WHERE id=?`, newPOStatus, poID); err != nil {
			return err
		}
		insp, err := getInspectionByID(ctx, tx, inspID)
		if err != nil {
			return err
		}
		lot, err := getLotByID(ctx, tx, lotID)
		if err != nil {
			return err
		}
		out = ReceiptResult{Receipt: Receipt{ID: receiptID, POLineID: lineID, POID: poID, ItemID: itemID, Qty: in.Qty, LotID: lotID, LotCode: lotCode, ReceivedAt: st.ClockAt, ReceivedBy: actorID, InspectionID: inspID, POQtyOpen: open - in.Qty}, Lot: *lot, Inspection: *insp, POStatus: newPOStatus}
		version, err := s.bumpState(ctx, tx, actorID, "po.received", "receipt", receiptID, map[string]any{"po_id": poID, "po_line_id": lineID, "qty": in.Qty, "lot_id": lotID, "inspection_id": inspID})
		_ = version
		if err != nil {
			return err
		}
		return idempotencyStore(ctx, tx, idemKey, "receive_po", out)
	})
	if err != nil {
		return nil, err
	}
	var v int
	_ = s.DB.QueryRowContext(ctx, `SELECT state_version FROM scenario_state WHERE id=1`).Scan(&v)
	s.afterChange("po.received", "receipt", out.Receipt.ID, v)
	return &out, nil
}

func (s *Service) ListPurchaseOrderLines(ctx context.Context) ([]PurchaseOrderLine, error) {
	pos, err := s.ListPurchaseOrders(ctx)
	if err != nil {
		return nil, err
	}
	out := []PurchaseOrderLine{}
	for _, po := range pos {
		out = append(out, po.Lines...)
	}
	return out, nil
}

var _ = http.StatusOK
