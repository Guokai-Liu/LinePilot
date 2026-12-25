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
	"time"
)

type SupplierDelayGap struct {
	ItemID         string `json:"item_id"`
	ItemName       string `json:"item_name"`
	GrossReq       int    `json:"gross_req"`
	PlannedBefore  int    `json:"planned_before"`
	PlannedAfter   int    `json:"planned_after"`
	ShortageBefore int    `json:"shortage_before"`
	ShortageAfter  int    `json:"shortage_after"`
	NetBefore      int    `json:"net_before"`
	NetAfter       int    `json:"net_after"`
	DeltaPlanned   int    `json:"delta_planned"`
	DeltaShortage  int    `json:"delta_shortage"`
	DeltaNet       int    `json:"delta_net"`
}

type SupplierDelayAffectedOrder struct {
	OrderID         string `json:"order_id"`
	Customer        string `json:"customer"`
	ItemID          string `json:"item_id"`
	ItemName        string `json:"item_name"`
	Qty             int    `json:"qty"`
	DueAt           string `json:"due_at"`
	RequiredItemQty int    `json:"required_item_qty"`
	EstimatedGapQty int    `json:"estimated_gap_qty"`
}

type SupplierDelayOption struct {
	ID                 string `json:"id"`
	Title              string `json:"title"`
	Description        string `json:"description"`
	SuggestedOnTimeQty int    `json:"suggested_on_time_qty,omitempty"`
	DefaultTargetAt    string `json:"default_target_at,omitempty"`
	DefaultShiftMin    int    `json:"default_shift_min,omitempty"`
	Available          bool   `json:"available"`
}

type SupplierDelayPreview struct {
	ID             string                       `json:"id"`
	Status         string                       `json:"status"`
	POLineID       int64                        `json:"po_line_id"`
	POID           string                       `json:"po_id"`
	ItemID         string                       `json:"item_id"`
	ItemName       string                       `json:"item_name"`
	SupplierName   string                       `json:"supplier_name,omitempty"`
	QtyOpen        int                          `json:"qty_open"`
	OldPromisedAt  string                       `json:"old_promised_at"`
	NewPromisedAt  string                       `json:"new_promised_at"`
	BaselineRunID  string                       `json:"baseline_run_id,omitempty"`
	AffectedOrders []SupplierDelayAffectedOrder `json:"affected_orders"`
	Gaps           []SupplierDelayGap           `json:"gaps"`
	Options        []SupplierDelayOption        `json:"options"`
	Message        string                       `json:"message"`
	StateVersion   int                          `json:"state_version"`
	ExecutedOption string                       `json:"executed_option,omitempty"`
}

type SupplierDelayPreviewInput struct {
	POLineID      int64  `json:"po_line_id"`
	NewPromisedAt string `json:"new_promised_at"`
}

type SupplierDelayExecuteInput struct {
	Option           string `json:"option"`
	OnTimeQty        *int   `json:"on_time_qty"`
	TargetPromisedAt string `json:"target_promised_at"`
	ShiftMinutes     *int   `json:"shift_minutes"`
	Note             string `json:"note"`
}

type SupplierDelayExecution struct {
	CaseID           string   `json:"case_id"`
	Status           string   `json:"status"`
	Option           string   `json:"option"`
	Message          string   `json:"message"`
	NewPromisedAt    string   `json:"new_promised_at,omitempty"`
	AffectedOrderIDs []string `json:"affected_order_ids,omitempty"`
	NewPOLineID      int64    `json:"new_po_line_id,omitempty"`
	ShiftMinutes     int      `json:"shift_minutes,omitempty"`
}

func aggregateMRPForPreview(res *MRPEngineResult) map[string]SupplierDelayGap {
	out := map[string]SupplierDelayGap{}
	for _, r := range res.Rows {
		g := out[r.ItemID]
		g.ItemID, g.ItemName = r.ItemID, r.ItemName
		g.GrossReq += r.GrossReq
		g.PlannedBefore += r.PlannedReceipt
		g.ShortageBefore += r.Shortage
		g.NetBefore += r.NetReq
		out[r.ItemID] = g
	}
	return out
}

func copyAggregateForAfter(before map[string]SupplierDelayGap, afterRes *MRPEngineResult) []SupplierDelayGap {
	after := map[string]SupplierDelayGap{}
	for _, r := range afterRes.Rows {
		g := after[r.ItemID]
		g.ItemID, g.ItemName = r.ItemID, r.ItemName
		g.GrossReq += r.GrossReq
		g.PlannedBefore += r.PlannedReceipt
		g.ShortageBefore += r.Shortage
		g.NetBefore += r.NetReq
		after[r.ItemID] = g
	}
	ids := map[string]bool{}
	for id := range before {
		ids[id] = true
	}
	for id := range after {
		ids[id] = true
	}
	sorted := make([]string, 0, len(ids))
	for id := range ids {
		sorted = append(sorted, id)
	}
	sort.Strings(sorted)
	out := []SupplierDelayGap{}
	for _, id := range sorted {
		b, a := before[id], after[id]
		g := SupplierDelayGap{ItemID: id, ItemName: b.ItemName, GrossReq: maxInt(b.GrossReq, a.GrossReq),
			PlannedBefore: b.PlannedBefore, PlannedAfter: a.PlannedBefore,
			ShortageBefore: b.ShortageBefore, ShortageAfter: a.ShortageBefore,
			NetBefore: b.NetBefore, NetAfter: a.NetBefore}
		if g.ItemName == "" {
			g.ItemName = a.ItemName
		}
		g.DeltaPlanned = g.PlannedAfter - g.PlannedBefore
		g.DeltaShortage = g.ShortageAfter - g.ShortageBefore
		g.DeltaNet = g.NetAfter - g.NetBefore
		if g.DeltaPlanned != 0 || g.DeltaShortage != 0 || g.DeltaNet != 0 {
			out = append(out, g)
		}
	}
	return out
}

// ancestorsOf returns the delayed item plus every product that (recursively)
// contains it in an active BOM.
func ancestorsOf(item string, bom map[string][]MRPBOMLine) map[string]bool {
	rev := map[string][]string{}
	for parent, lines := range bom {
		for _, l := range lines {
			rev[l.ChildItem] = append(rev[l.ChildItem], parent)
		}
	}
	out := map[string]bool{item: true}
	queue := []string{item}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		for _, p := range rev[cur] {
			if !out[p] {
				out[p] = true
				queue = append(queue, p)
			}
		}
	}
	return out
}

func requiredQtyOf(item, product string, qty int, bom map[string][]MRPBOMLine, memo map[string]int) int {
	if product == item {
		return qty
	}
	key := product + "|" + strconv.Itoa(qty)
	if v, ok := memo[key]; ok {
		return v
	}
	total := 0
	for _, l := range bom[product] {
		total += requiredQtyOf(item, l.ChildItem, qty*l.QtyPer, bom, memo)
	}
	memo[key] = total
	return total
}

func (s *Service) PreviewSupplierDelay(ctx context.Context, actorID string, in SupplierDelayPreviewInput) (*SupplierDelayPreview, error) {
	if in.POLineID <= 0 {
		return nil, fieldsE(400, "invalid_po_line", "请选择采购行", map[string]any{"field": "po_line_id"})
	}
	newS, err := parseInputTime(in.NewPromisedAt)
	if err != nil {
		return nil, fieldsE(400, "invalid_promised_at", "新的到货承诺时间必须是带时区的 RFC3339 时间", map[string]any{"field": "new_promised_at"})
	}
	newT, _ := parseTimeValue(newS)
	var poID, itemID, oldS, supplierID string
	var qtyOrdered, qtyReceived int
	err = s.DB.QueryRowContext(ctx, `SELECT pol.po_id,pol.item_id,pol.promised_at,pol.qty_ordered,pol.qty_received,po.supplier_id
		FROM purchase_order_lines pol JOIN purchase_orders po ON po.id=pol.po_id WHERE pol.id=?`, in.POLineID).
		Scan(&poID, &itemID, &oldS, &qtyOrdered, &qtyReceived, &supplierID)
	if err == sql.ErrNoRows {
		return nil, fieldsE(404, "po_line_not_found", "采购行不存在", map[string]any{"field": "po_line_id"})
	}
	if err != nil {
		return nil, err
	}
	oldT, _ := parseTimeValue(oldS)
	if !newT.After(oldT) {
		return nil, fieldsE(400, "delay_must_be_later", "新到货时间必须晚于原承诺时间", map[string]any{"field": "new_promised_at"})
	}
	openQty := qtyOrdered - qtyReceived
	if openQty <= 0 {
		return nil, E(409, "po_line_not_open", "该采购行已全部收货，没有可延期的未收数量")
	}
	baseModel, err := s.buildMRPModel(ctx, nil)
	if err != nil {
		return nil, err
	}
	baseRes, err := RunMRP(*baseModel)
	if err != nil {
		return nil, err
	}
	delayModel, err := s.buildMRPModel(ctx, map[int64]time.Time{in.POLineID: newT})
	if err != nil {
		return nil, err
	}
	delayRes, err := RunMRP(*delayModel)
	if err != nil {
		return nil, err
	}
	before := aggregateMRPForPreview(baseRes)
	gaps := copyAggregateForAfter(before, delayRes)
	var itemName, supplierName string
	_ = s.DB.QueryRowContext(ctx, `SELECT name FROM items WHERE id=?`, itemID).Scan(&itemName)
	_ = s.DB.QueryRowContext(ctx, `SELECT name FROM suppliers WHERE id=?`, supplierID).Scan(&supplierName)
	// Affected orders via active-BOM ancestor relation, with an explicitly
	// indicative BOM-share allocation of the extra planned requirement.
	ancestors := ancestorsOf(itemID, baseModel.BOM)
	orders, err := s.ListOrders(ctx)
	if err != nil {
		return nil, err
	}
	affected := []SupplierDelayAffectedOrder{}
	totalRequired := 0
	memo := map[string]int{}
	for _, o := range orders {
		if o.Status != "confirmed" {
			continue
		}
		req := 0
		for _, line := range o.Lines {
			if ancestors[line.ItemID] {
				req += requiredQtyOf(itemID, line.ItemID, line.Qty, baseModel.BOM, memo)
			}
		}
		if req > 0 {
			firstItem, firstItemName, lineQty := "", "", 0
			for _, line := range o.Lines {
				if ancestors[line.ItemID] {
					firstItem, firstItemName = line.ItemID, line.ItemName
					lineQty += line.Qty
				}
			}
			affected = append(affected, SupplierDelayAffectedOrder{OrderID: o.ID, Customer: o.Customer, ItemID: firstItem, ItemName: firstItemName, Qty: lineQty, DueAt: o.DueAt, RequiredItemQty: req})
			totalRequired += req
		}
	}
	// Use the increase in planned receipts for the delayed item as the scale of
	// the "gap" to allocate; this is explanatory, not an order commitment.
	extra := 0
	for _, g := range gaps {
		if g.ItemID == itemID && g.DeltaPlanned > 0 {
			extra = g.DeltaPlanned
		}
	}
	if extra == 0 {
		for _, g := range gaps {
			if g.DeltaPlanned > 0 {
				extra += g.DeltaPlanned
			}
		}
	}
	sort.Slice(affected, func(i, j int) bool {
		if affected[i].DueAt == affected[j].DueAt {
			return affected[i].OrderID < affected[j].OrderID
		}
		return affected[i].DueAt < affected[j].DueAt
	})
	remaining := extra
	if totalRequired > 0 {
		for i := range affected {
			share := 0
			if i == len(affected)-1 {
				share = remaining
			} else {
				share = extra * affected[i].RequiredItemQty / totalRequired
			}
			if share > remaining {
				share = remaining
			}
			affected[i].EstimatedGapQty = share
			remaining -= share
		}
	}
	var latestRunID string
	_ = s.DB.QueryRowContext(ctx, `SELECT id FROM mrp_runs ORDER BY run_no DESC LIMIT 1`).Scan(&latestRunID)
	options := []SupplierDelayOption{
		{ID: "expedite", Title: "催料并更新承诺", Description: "把供应商承诺到货时间改到更早的确认时点（可恢复原期，或部分追赶）；本地记录，不连接真实供应商。", DefaultTargetAt: oldS, Available: true},
		{ID: "split", Title: "拆分批到货", Description: fmt.Sprintf("保留一部分数量按原承诺到货，其余 %s 延后到新承诺；原采购行不变更未收数量的总量。", newS), SuggestedOnTimeQty: minInt(openQty-1, maxInt(0, extra)), DefaultTargetAt: newS, Available: openQty > 1},
		{ID: "reschedule", Title: "顺延受影响订单", Description: "将受影响订单的交期与在制工单需求一并顺延，保留到货新承诺。", DefaultShiftMin: 1440, Available: len(affected) > 0},
	}
	name := fmt.Sprintf("供应商延误 · %s · %s → %s", itemName, oldS, newS)
	caseID, err := newDocID("DELAY")
	if err != nil {
		return nil, err
	}
	st, err := s.state(ctx, s.DB)
	if err != nil {
		return nil, err
	}
	preview := &SupplierDelayPreview{
		ID: caseID, Status: "open", POLineID: in.POLineID, POID: poID, ItemID: itemID, ItemName: itemName, SupplierName: supplierName,
		QtyOpen: openQty, OldPromisedAt: oldS, NewPromisedAt: newS, BaselineRunID: latestRunID,
		AffectedOrders: affected, Gaps: gaps, Options: options, StateVersion: st.StateVersion,
		Message: fmt.Sprintf("%s 延期后，系统比较同一基线的 MRP 结果：%d 个物料建议量发生变化，%d 张订单可能受影响；以下影响分解是规则估算，不是承诺交期。", itemName, len(gaps), len(affected)),
	}
	_ = name
	previewRaw, _ := json.Marshal(preview)
	orderIDs := make([]string, 0, len(affected))
	for _, a := range affected {
		orderIDs = append(orderIDs, a.OrderID)
	}
	orderIDsRaw, _ := json.Marshal(orderIDs)
	err = s.withTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `INSERT INTO supplier_delay_cases(id,po_line_id,item_id,po_id,qty_open,old_promised_at,new_promised_at,baseline_run_id,preview_json,affected_order_ids,state_version,status,created_at,created_by)
			VALUES(?,?,?,?,?,?,?,?,?,?,?,'open',?,?)`, caseID, in.POLineID, itemID, poID, openQty, oldS, newS, latestRunID, string(previewRaw), string(orderIDsRaw), st.StateVersion, st.ClockAt, actorID); err != nil {
			return err
		}
		return s.audit(ctx, tx, actorID, "supplier_delay.previewed", "supplier_delay_case", caseID, map[string]any{"po_line_id": in.POLineID, "new_promised_at": newS, "state_version": st.StateVersion})
	})
	if err != nil {
		return nil, err
	}
	return preview, nil
}

func (s *Service) ExecuteSupplierDelay(ctx context.Context, actorID, caseID string, in SupplierDelayExecuteInput) (*SupplierDelayExecution, error) {
	in.Option = strings.ToLower(strings.TrimSpace(in.Option))
	if in.Option != "expedite" && in.Option != "split" && in.Option != "reschedule" {
		return nil, fieldsE(400, "invalid_option", "处置选项必须是 expedite、split 或 reschedule", map[string]any{"field": "option"})
	}
	var out SupplierDelayExecution
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		var status, itemID, poID, oldS, newS, previewRaw, affectedRaw string
		var poLineID int64
		var qtyOpen, caseVersion int
		err := tx.QueryRowContext(ctx, `SELECT status,po_line_id,item_id,po_id,old_promised_at,new_promised_at,preview_json,affected_order_ids,state_version,qty_open
			FROM supplier_delay_cases WHERE id=?`, caseID).Scan(&status, &poLineID, &itemID, &poID, &oldS, &newS, &previewRaw, &affectedRaw, &caseVersion, &qtyOpen)
		if err == sql.ErrNoRows {
			return E(404, "delay_case_not_found", "供应商延误试算不存在")
		}
		if err != nil {
			return err
		}
		if status != "open" {
			return E(409, "delay_case_closed", "该延误试算已处置或关闭，请重新试算")
		}
		var affected []string
		_ = json.Unmarshal([]byte(affectedRaw), &affected)
		cur, err := s.currentVersion(ctx, tx)
		if err != nil {
			return err
		}
		if cur != caseVersion {
			return E(409, "delay_preview_stale", "试算后现场数据已变化，请重新计算延误影响，不能用旧预览执行")
		}
		st, err := s.state(ctx, tx)
		if err != nil {
			return err
		}
		var msg string
		switch in.Option {
		case "expedite":
			targetS := strings.TrimSpace(in.TargetPromisedAt)
			if targetS == "" {
				targetS = oldS
			}
			targetS, err = parseInputTime(targetS)
			if err != nil {
				return fieldsE(400, "invalid_target_promised_at", "催料目标时间必须是带时区的 RFC3339 时间", map[string]any{"field": "target_promised_at"})
			}
			targetT, _ := parseTimeValue(targetS)
			oldT, _ := parseTimeValue(oldS)
			newT, _ := parseTimeValue(newS)
			if targetT.Before(oldT) || !targetT.Before(newT) {
				return fieldsE(400, "invalid_expedite_date", "催料目标时间必须在原承诺时间与新延迟日期之间（可等于原期，须早于延迟日期）", map[string]any{"field": "target_promised_at"})
			}
			if _, err := tx.ExecContext(ctx, `UPDATE purchase_order_lines SET promised_at=? WHERE id=?`, targetS, poLineID); err != nil {
				return err
			}
			out.NewPromisedAt = targetS
			msg = "供应商承诺时间已更新为 " + targetS + "，请重新运行 MRP 复核缺口。"
		case "split":
			if qtyOpen <= 1 {
				return E(409, "split_not_possible", "未收数量不足 2 件，无可拆分数量")
			}
			onTime := 0
			if in.OnTimeQty != nil {
				onTime = *in.OnTimeQty
			} else {
				var pv SupplierDelayPreview
				_ = json.Unmarshal([]byte(previewRaw), &pv)
				for _, o := range pv.Options {
					if o.ID == "split" {
						onTime = o.SuggestedOnTimeQty
					}
				}
			}
			if onTime <= 0 || onTime >= qtyOpen {
				return fieldsE(400, "invalid_split_qty", fmt.Sprintf("原期到货数量需在 1–%d 之间；剩余部分按新日期到货", qtyOpen-1), map[string]any{"field": "on_time_qty"})
			}
			var ordered, received int
			if err := tx.QueryRowContext(ctx, `SELECT qty_ordered,qty_received FROM purchase_order_lines WHERE id=?`, poLineID).Scan(&ordered, &received); err != nil {
				return err
			}
			if ordered-received != qtyOpen {
				return E(409, "po_line_changed", "采购行数量已变化，请重新试算")
			}
			if _, err := tx.ExecContext(ctx, `UPDATE purchase_order_lines SET qty_ordered=? WHERE id=?`, received+onTime, poLineID); err != nil {
				return err
			}
			var maxLine int
			if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(line_no),0) FROM purchase_order_lines WHERE po_id=?`, poID).Scan(&maxLine); err != nil {
				return err
			}
			nowS := st.ClockAt
			res, err := tx.ExecContext(ctx, `INSERT INTO purchase_order_lines(po_id,line_no,item_id,qty_ordered,qty_received,promised_at,created_at) VALUES(?,?,?,?,0,?,?)`,
				poID, maxLine+1, itemID, qtyOpen-onTime, newS, nowS)
			if err != nil {
				return err
			}
			newLine, _ := res.LastInsertId()
			out.NewPOLineID = newLine
			out.NewPromisedAt = newS
			msg = fmt.Sprintf("原采购行已拆分为 %d 件按期 + %d 件按 %s 到货（新采购行 #%d）", onTime, qtyOpen-onTime, newS, newLine)
		case "reschedule":
			shift := 1440
			if in.ShiftMinutes != nil {
				shift = *in.ShiftMinutes
			}
			if shift <= 0 || shift > 60*24*60 {
				return fieldsE(400, "invalid_shift", "顺延分钟数需在 1–86400 之间", map[string]any{"field": "shift_minutes"})
			}
			if len(affected) == 0 {
				return E(409, "no_affected_order", "没有受影响订单可顺延")
			}
			for _, oid := range affected {
				var dueS string
				err := tx.QueryRowContext(ctx, `SELECT due_at FROM orders WHERE id=? AND status IN ('confirmed','closed')`, oid).Scan(&dueS)
				if err == sql.ErrNoRows {
					continue
				}
				if err != nil {
					return err
				}
				dueT, _ := parseTimeValue(dueS)
				newDue := dueT.Add(time.Duration(shift) * time.Minute).UTC().Format(time.RFC3339)
				if _, err := tx.ExecContext(ctx, `UPDATE orders SET due_at=?,revision=revision+1 WHERE id=?`, newDue, oid); err != nil {
					return err
				}
				// Active work orders' MRP need dates follow the same due shift.
				// Parse/shift in Go so RFC3339 and the scenario timezone survive.
				wrows, err := tx.QueryContext(ctx, `SELECT id,due_at FROM work_orders WHERE order_id=? AND status NOT IN ('closed','cancelled')`, oid)
				if err != nil {
					return err
				}
				type wd struct{ id, due string }
				ws := []wd{}
				for wrows.Next() {
					var x wd
					if err := wrows.Scan(&x.id, &x.due); err != nil {
						wrows.Close()
						return err
					}
					ws = append(ws, x)
				}
				wrows.Close()
				for _, x := range ws {
					dt, perr := parseTimeValue(x.due)
					if perr != nil {
						continue
					}
					_, _ = tx.ExecContext(ctx, `UPDATE work_orders SET due_at=? WHERE id=?`, dt.Add(time.Duration(shift)*time.Minute).UTC().Format(time.RFC3339), x.id)
				}
			}
			out.AffectedOrderIDs = affected
			out.ShiftMinutes = shift
			msg = fmt.Sprintf("%d 张受影响订单已顺延 %d 分钟，请重新运行 MRP 与排程试算。", len(affected), shift)
		}
		if _, err := tx.ExecContext(ctx, `UPDATE supplier_delay_cases SET status='executed',executed_option=?,executed_at=?,execution_note=? WHERE id=?`, in.Option, st.ClockAt, strings.TrimSpace(in.Note), caseID); err != nil {
			return err
		}
		version, err := s.bumpState(ctx, tx, actorID, "supplier_delay.executed", "supplier_delay_case", caseID, map[string]any{"option": in.Option, "po_line_id": poLineID, "message": msg, "on_time_qty": in.OnTimeQty, "target_promised_at": in.TargetPromisedAt, "shift_minutes": in.ShiftMinutes})
		if err != nil {
			return err
		}
		_ = version
		out.CaseID, out.Status, out.Option, out.Message = caseID, "executed", in.Option, msg
		return nil
	})
	if err != nil {
		return nil, err
	}
	var v int
	_ = s.DB.QueryRowContext(ctx, `SELECT state_version FROM scenario_state WHERE id=1`).Scan(&v)
	s.afterChange("supplier_delay.executed", "supplier_delay_case", caseID, v)
	return &out, nil
}

var _ = http.StatusOK
