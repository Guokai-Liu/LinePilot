package linepilot

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"
)

func newDocID(prefix string) (string, error) {
	b := make([]byte, 3)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return fmt.Sprintf("%s-%s-%s", prefix, time.Now().UTC().Format("01021504"), hex.EncodeToString(b)), nil
}

// buildMRPModel assembles the current-state MRP input. poOverride lets the
// supplier-delay preview rerun the exact same computation without committing
// the hypothetical date. It never changes the saved baseline run.
func (s *Service) buildMRPModel(ctx context.Context, poOverride map[int64]time.Time) (*MRPModel, error) {
	st, err := s.state(ctx, s.DB)
	if err != nil {
		return nil, err
	}
	now, err := parseTimeValue(st.ClockAt)
	if err != nil {
		return nil, err
	}
	loc, err := loadLocation(st.Timezone)
	if err != nil {
		return nil, err
	}
	shifts, err := s.loadShifts(ctx)
	if err != nil {
		return nil, err
	}
	mask := 0
	for _, sh := range shifts {
		mask |= sh.Weekdays
	}
	items := map[string]MRPItem{}
	rows, err := s.DB.QueryContext(ctx, `SELECT id,name,kind,uom,safety_stock,lead_time_days,min_order_qty,pack_multiple FROM items`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var it MRPItem
		if err := rows.Scan(&it.ID, &it.Name, &it.Kind, &it.UOM, &it.SafetyStock, &it.LeadTimeDays, &it.MinOrderQty, &it.PackMultiple); err != nil {
			rows.Close()
			return nil, err
		}
		items[it.ID] = it
	}
	rows.Close()
	bom, err := s.buildActiveBOMGraph(ctx, s.DB)
	if err != nil {
		return nil, err
	}
	summary, err := loadStockSummary(ctx, s.DB)
	if err != nil {
		return nil, err
	}
	stock, reserved, quarantine := map[string]int{}, map[string]int{}, map[string]int{}
	for id, ss := range summary {
		stock[id] = ss.OnHand
		reserved[id] = ss.Reserved
		quarantine[id] = ss.Quarantine
	}
	demands := map[string][]MRPDemand{}
	supplies := map[string][]MRPSupply{}

	// Independent demand = confirmed order lines not yet shipped.
	rows, err = s.DB.QueryContext(ctx, `SELECT o.id,o.due_at,ol.line_no,ol.item_id,ol.qty,
		COALESCE((SELECT SUM(sl.qty) FROM shipment_lines sl WHERE sl.order_line_id=ol.id),0)
		FROM orders o JOIN order_lines ol ON ol.order_id=o.id WHERE o.status='confirmed'
		ORDER BY o.due_at,o.id,ol.line_no`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var oid, due, item string
		var lineNo, qty, shipped int
		if err := rows.Scan(&oid, &due, &lineNo, &item, &qty, &shipped); err != nil {
			rows.Close()
			return nil, err
		}
		remaining := qty - shipped
		if remaining <= 0 {
			continue
		}
		at, err := parseTimeValue(due)
		if err != nil {
			rows.Close()
			return nil, err
		}
		name := items[item].Name
		demands[item] = append(demands[item], MRPDemand{Qty: remaining, NeedAt: at, SourceType: "order",
			SourceID: fmt.Sprintf("%s/%d", oid, lineNo), Label: fmt.Sprintf("订单 %s 第 %d 行 · %s", oid, lineNo, name)})
	}
	rows.Close()

	// Existing open work orders: their remaining output is scheduled supply and
	// their still-uncovered components are dependent demand. Issued and
	// non-frozen active reservation quantities are already covered, so they are
	// subtracted to avoid netting the same material twice.
	woRows, err := s.DB.QueryContext(ctx, `SELECT wo.id,wo.item_id,wo.qty,wo.received_qty,wo.due_at,wo.status FROM work_orders wo WHERE wo.status NOT IN ('closed','cancelled') ORDER BY wo.due_at,wo.id`)
	if err != nil {
		return nil, err
	}
	type openWO struct {
		id, item, due, status string
		qty, received         int
	}
	openWOs := []openWO{}
	for woRows.Next() {
		var w openWO
		if err := woRows.Scan(&w.id, &w.item, &w.qty, &w.received, &w.due, &w.status); err != nil {
			woRows.Close()
			return nil, err
		}
		openWOs = append(openWOs, w)
	}
	woRows.Close()
	for _, w := range openWOs {
		due, err := parseTimeValue(w.due)
		if err != nil {
			return nil, err
		}
		rem := w.qty - w.received
		if rem > 0 {
			supplies[w.item] = append(supplies[w.item], MRPSupply{Qty: rem, AvailableAt: due, SourceType: "work_order", SourceID: w.id, Label: w.id + " 产出"})
		}
		parent := items[w.item]
		needAt := subtractWorkingDaysOrDays(due, parent.LeadTimeDays, loc, mask)
		if needAt.Before(now) {
			needAt = now
		}
		matRows, err := s.DB.QueryContext(ctx, `SELECT wom.item_id,wom.qty_required,wom.qty_issued,
			COALESCE((SELECT SUM(r.qty) FROM reservations r JOIN lots l ON l.id=r.lot_id WHERE r.work_order_id=wom.work_order_id AND r.item_id=wom.item_id AND r.status='active' AND l.frozen=0),0)
			FROM work_order_materials wom WHERE wom.work_order_id=? ORDER BY wom.item_id`, w.id)
		if err != nil {
			return nil, err
		}
		for matRows.Next() {
			var mi string
			var req, issued, resv int
			if err := matRows.Scan(&mi, &req, &issued, &resv); err != nil {
				matRows.Close()
				return nil, err
			}
			remaining := req - issued - resv
			if remaining > 0 {
				demands[mi] = append(demands[mi], MRPDemand{Qty: remaining, NeedAt: needAt, SourceType: "work_order",
					SourceID: fmt.Sprintf("%s/%s", w.id, mi), Label: fmt.Sprintf("工单 %s 尚需组件 · %s", w.id, items[mi].Name)})
			}
		}
		matRows.Close()
	}

	// Confirmed purchase receipts are supply only at their promised time.
	rows, err = s.DB.QueryContext(ctx, `SELECT pol.id,pol.item_id,pol.po_id,pol.line_no,(pol.qty_ordered-pol.qty_received),pol.promised_at
		FROM purchase_order_lines pol JOIN purchase_orders po ON po.id=pol.po_id
		WHERE po.status IN ('confirmed','partially_received') AND pol.qty_ordered>pol.qty_received ORDER BY pol.promised_at,pol.id`)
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
		at, err := parseTimeValue(promised)
		if err != nil {
			rows.Close()
			return nil, err
		}
		if ov, ok := poOverride[id]; ok {
			at = ov
		}
		supplies[item] = append(supplies[item], MRPSupply{Qty: qty, AvailableAt: at, SourceType: "po", SourceID: fmt.Sprintf("%d", id), Label: fmt.Sprintf("%s / 行 %d（确认在途）", poid, lineNo)})
	}
	rows.Close()
	model := &MRPModel{Now: now, Loc: loc, WorkdayMask: mask, Items: items, BOM: bom, Demands: demands, Supplies: supplies, Stock: stock, Reserved: reserved, Quarantine: quarantine}
	return model, nil
}

func (s *Service) RunMRP(ctx context.Context, actorID, notes string) (*MRPRun, error) {
	model, err := s.buildMRPModel(ctx, nil)
	if err != nil {
		return nil, err
	}
	res, err := RunMRP(*model)
	if err != nil {
		var be *BusinessError
		if ok := asBusinessError(err); ok != nil {
			be = ok
			return nil, be
		}
		return nil, err
	}
	// Validate active BOM graph through the same graph used by the engine.
	activeEdges := map[string][]string{}
	for p, lines := range model.BOM {
		for _, l := range lines {
			activeEdges[p] = append(activeEdges[p], l.ChildItem)
		}
	}
	if err := validateBOMGraph(activeEdges); err != nil {
		return nil, err
	}
	inputBytes, _ := json.Marshal(model)
	sum := sha256.Sum256(inputBytes)
	inputHash := hex.EncodeToString(sum[:])

	var runID string
	var runNo int
	err = s.withTx(ctx, func(tx *sql.Tx) error {
		if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(run_no),0)+1 FROM mrp_runs`).Scan(&runNo); err != nil {
			return err
		}
		runID = fmt.Sprintf("MRP-%04d", runNo)
		st, err := s.state(ctx, tx)
		if err != nil {
			return err
		}
		policy, _ := json.Marshal(map[string]any{
			"bucket_rule":  "exact requirement timestamp; supply counts only when promised_at <= need_at",
			"safety_stock": "single item-level target after each gross requirement; not per order",
			"lot_sizing":   "max(net, min_order_qty) rounded up to pack_multiple",
			"lead_time":    "working days from shift weekday mask; overdue suggestion flagged expedite and child demand pulled to now",
			"timezone":     st.Timezone, "business_at": st.ClockAt,
		})
		if _, err := tx.ExecContext(ctx, `INSERT INTO mrp_runs(id,run_no,created_at,created_by,business_at,input_hash,notes,policy_json) VALUES(?,?,?,?,?,?,?,?)`,
			runID, runNo, nowUTC(), actorID, st.ClockAt, inputHash, notes, string(policy)); err != nil {
			return err
		}
		suggByItem := map[string][]ReplenishmentSuggestion{}
		for _, sg := range res.Suggestions {
			suggByItem[sg.ItemID] = append(suggByItem[sg.ItemID], sg)
		}
		cursor := map[string]int{}
		seq := 0
		for _, row := range res.Rows {
			sourcesJSON, _ := json.Marshal(row.Sources)
			suppliesJSON, _ := json.Marshal(row.Supplies)
			var rel any
			if row.PlannedReleaseAt != "" {
				rel = row.PlannedReleaseAt
			}
			rir, err := tx.ExecContext(ctx, `INSERT INTO mrp_rows(run_id,item_id,bucket_at,gross_req,safety_stock,on_hand,reserved,quarantine,
				inbound_qty,released_supply,shortage,net_req,planned_receipt,planned_release_at,projected_balance,expedite,sources_json,supplies_json)
				VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
				runID, row.ItemID, row.BucketAt, row.GrossReq, row.SafetyStock, row.OnHand, row.Reserved, row.Quarantine,
				row.InboundQty, row.ReleasedSupply, row.Shortage, row.NetReq, row.PlannedReceipt, rel, row.ProjectedBalance, boolInt(row.Expedite), string(sourcesJSON), string(suppliesJSON))
			if err != nil {
				return err
			}
			rowID, _ := rir.LastInsertId()
			if row.PlannedReceipt > 0 {
				list := suggByItem[row.ItemID]
				if cursor[row.ItemID] < len(list) {
					sg := list[cursor[row.ItemID]]
					cursor[row.ItemID]++
					seq++
					sgid := fmt.Sprintf("SG-%04d-%03d", runNo, seq)
					if _, err := tx.ExecContext(ctx, `INSERT INTO mrp_suggestions(id,run_id,row_id,item_id,kind,qty,qty_converted,need_at,release_at,expedite,status,created_at,source_row_id,reason)
						VALUES(?,?,?,?,?,?,0,?,?,?,'open',?,?,?)`,
						sgid, runID, rowID, row.ItemID, sg.Kind, sg.Qty, sg.NeedAt, sg.ReleaseAt, boolInt(sg.Expedite), nowUTC(), rowID, sg.Reason); err != nil {
						return err
					}
				}
			}
		}
		version, err := s.bumpState(ctx, tx, actorID, "mrp.run", "mrp_run", runID, map[string]any{"run_no": runNo, "input_hash": inputHash, "suggestions": len(res.Suggestions), "rows": len(res.Rows)})
		_ = version
		return err
	})
	if err != nil {
		return nil, err
	}
	run, err := s.GetMRPRun(ctx, runID)
	if err != nil {
		return nil, err
	}
	var v int
	_ = s.DB.QueryRowContext(ctx, `SELECT state_version FROM scenario_state WHERE id=1`).Scan(&v)
	s.afterChange("mrp.run", "mrp_run", runID, v)
	return run, nil
}

func (s *Service) GetMRPRun(ctx context.Context, id string) (*MRPRun, error) {
	var run MRPRun
	var policy string
	err := s.DB.QueryRowContext(ctx, `SELECT id,run_no,created_at,COALESCE(created_by,''),business_at,input_hash,notes,policy_json FROM mrp_runs WHERE id=?`, id).
		Scan(&run.ID, &run.RunNo, &run.CreatedAt, &run.CreatedBy, &run.BusinessAt, &run.InputHash, &run.Notes, &policy)
	if err == sql.ErrNoRows {
		return nil, E(404, "mrp_run_not_found", "MRP 运行记录不存在")
	}
	if err != nil {
		return nil, err
	}
	run.Policy = map[string]any{}
	_ = json.Unmarshal([]byte(policy), &run.Policy)
	run.Rows = []MRPRow{}
	rows, err := s.DB.QueryContext(ctx, `SELECT r.id,r.item_id,it.name,it.uom,r.bucket_at,r.gross_req,r.safety_stock,r.on_hand,r.reserved,r.quarantine,
		r.inbound_qty,r.released_supply,r.shortage,r.net_req,r.planned_receipt,COALESCE(r.planned_release_at,''),r.projected_balance,r.expedite,r.sources_json,r.supplies_json
		FROM mrp_rows r JOIN items it ON it.id=r.item_id WHERE r.run_id=? ORDER BY r.id`, id)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var r MRPRow
		var rel, sources, supplies string
		var exp int
		if err := rows.Scan(&r.ID, &r.ItemID, &r.ItemName, &r.UOM, &r.BucketAt, &r.GrossReq, &r.SafetyStock, &r.OnHand, &r.Reserved, &r.Quarantine,
			&r.InboundQty, &r.ReleasedSupply, &r.Shortage, &r.NetReq, &r.PlannedReceipt, &rel, &r.ProjectedBalance, &exp, &sources, &supplies); err != nil {
			rows.Close()
			return nil, err
		}
		r.RunID = id
		r.PlannedReleaseAt = rel
		r.Expedite = exp == 1
		r.Sources = []DemandSource{}
		r.Supplies = []SupplySource{}
		_ = json.Unmarshal([]byte(sources), &r.Sources)
		_ = json.Unmarshal([]byte(supplies), &r.Supplies)
		run.Rows = append(run.Rows, r)
	}
	rows.Close()
	run.Suggestions = []ReplenishmentSuggestion{}
	rows, err = s.DB.QueryContext(ctx, `SELECT sg.id,sg.run_id,COALESCE(sg.row_id,0),sg.item_id,it.name,sg.kind,sg.qty,sg.qty_converted,
		CASE WHEN sg.status IN ('open','partial') THEN sg.qty-sg.qty_converted ELSE 0 END,
		sg.need_at,sg.release_at,sg.expedite,sg.status,sg.converted_doc_type,sg.converted_doc_id,sg.reason
		FROM mrp_suggestions sg JOIN items it ON it.id=sg.item_id WHERE sg.run_id=? ORDER BY sg.id`, id)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var sg ReplenishmentSuggestion
		var exp int
		if err := rows.Scan(&sg.ID, &sg.RunID, &sg.RowID, &sg.ItemID, &sg.ItemName, &sg.Kind, &sg.Qty, &sg.QtyConverted,
			&sg.QtyOpen, &sg.NeedAt, &sg.ReleaseAt, &exp, &sg.Status, &sg.ConvertedDocType, &sg.ConvertedDocID, &sg.Reason); err != nil {
			rows.Close()
			return nil, err
		}
		sg.Expedite = exp == 1
		run.Suggestions = append(run.Suggestions, sg)
	}
	rows.Close()
	return &run, rows.Err()
}

func (s *Service) LatestMRPRun(ctx context.Context) (*MRPRun, error) {
	var id string
	err := s.DB.QueryRowContext(ctx, `SELECT id FROM mrp_runs ORDER BY run_no DESC LIMIT 1`).Scan(&id)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return s.GetMRPRun(ctx, id)
}

type SuggestionConversion struct {
	SuggestionID string `json:"suggestion_id"`
	Qty          int    `json:"qty"`
	DocType      string `json:"doc_type"`
	DocID        string `json:"doc_id"`
	Remaining    int    `json:"remaining"`
	Status       string `json:"status"`
}

func (s *Service) ConvertSuggestion(ctx context.Context, actorID, id string, qtyOpt *int) (*SuggestionConversion, error) {
	var out SuggestionConversion
	var version int
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		var runID, itemID, kind, needAt, releaseAt, status, rowSources string
		var rowID int64
		var qty, converted int
		err := tx.QueryRowContext(ctx, `SELECT sg.run_id,sg.item_id,sg.kind,sg.qty,sg.qty_converted,sg.need_at,sg.release_at,sg.status,COALESCE(sg.row_id,0),COALESCE(r.sources_json,'[]')
			FROM mrp_suggestions sg LEFT JOIN mrp_rows r ON r.id=sg.row_id WHERE sg.id=?`, id).
			Scan(&runID, &itemID, &kind, &qty, &converted, &needAt, &releaseAt, &status, &rowID, &rowSources)
		if err == sql.ErrNoRows {
			return E(404, "suggestion_not_found", "MRP 建议不存在")
		}
		if err != nil {
			return err
		}
		open := qty - converted
		if status == "dismissed" || status == "converted" || open <= 0 {
			return E(409, "suggestion_closed", "该建议没有可转单数量，当前状态："+status)
		}
		take := open
		if qtyOpt != nil {
			if *qtyOpt <= 0 || *qtyOpt > open {
				return fieldsE(400, "invalid_convert_qty", fmt.Sprintf("转单数量需在 1–%d 之间", open), map[string]any{"field": "qty"})
			}
			take = *qtyOpt
		}
		// Resolve a work order's owning order hint from the suggestion sources.
		// Direct order sources are exact. Subassembly suggestions fall back to
		// the earliest confirmed order; they remain shared supply via cross-WO
		// precedence, not a second independent demand.
		orderID, lineNo := s.orderHintFromSources(ctx, tx, runID, rowSources)
		var orderLineID any
		if orderID == "" {
			return E(409, "order_hint_missing", "没有已确认订单可承载该工单，不能转单")
		}
		if lineNo > 0 {
			var lid int64
			if err := tx.QueryRowContext(ctx, `SELECT id FROM order_lines WHERE order_id=? AND line_no=?`, orderID, lineNo).Scan(&lid); err == nil {
				orderLineID = lid
			}
		}
		st, err := s.state(ctx, tx)
		if err != nil {
			return err
		}
		var docID string
		var docType string
		if kind == "buy" {
			var supplierID sql.NullString
			if err := tx.QueryRowContext(ctx, `SELECT supplier_id FROM items WHERE id=?`, itemID).Scan(&supplierID); err != nil {
				return err
			}
			if !supplierID.Valid || supplierID.String == "" {
				return E(422, "supplier_missing", "采购建议对应物料未设置供应商，无法生成采购单")
			}
			docID, err = newDocID("PO")
			if err != nil {
				return err
			}
			docType = "purchase_order"
			if _, err := tx.ExecContext(ctx, `INSERT INTO purchase_orders(id,supplier_id,status,source,created_at,created_by,notes) VALUES(?,?,'confirmed','mrp',?,?,?)`,
				docID, supplierID.String, st.ClockAt, actorID, "由 MRP 建议 "+id+" 人工确认生成"); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO purchase_order_lines(po_id,line_no,item_id,qty_ordered,qty_received,promised_at,created_at) VALUES(?,1,?,?,0,?,?)`,
				docID, itemID, take, needAt, st.ClockAt); err != nil {
				return err
			}
		} else {
			var bomID, routeID int64
			if err := tx.QueryRowContext(ctx, `SELECT id FROM boms WHERE parent_item=? AND status='active'`, itemID).Scan(&bomID); err == sql.ErrNoRows {
				return E(422, "active_bom_missing", "物料没有启用的 BOM，无法生成自制工单："+itemID)
			} else if err != nil {
				return err
			}
			if err := tx.QueryRowContext(ctx, `SELECT id FROM routings WHERE item_id=? AND status='active'`, itemID).Scan(&routeID); err == sql.ErrNoRows {
				return E(422, "active_route_missing", "物料没有启用的工艺路线，无法生成自制工单："+itemID)
			} else if err != nil {
				return err
			}
			docID, err = newDocID("WO")
			if err != nil {
				return err
			}
			docType = "work_order"
			var queue int
			if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(queue_position),0)+1 FROM work_orders`).Scan(&queue); err != nil {
				return err
			}
			var weight int = 1
			if err := tx.QueryRowContext(ctx, `SELECT priority_weight FROM orders WHERE id=?`, orderID).Scan(&weight); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO work_orders(id,order_id,order_line_id,item_id,qty,due_at,priority_weight,queue_position,status,bom_id,routing_id,source,created_at,created_by,notes)
				VALUES(?,?,?,?,?,?,?,?,'planned',?,?,'mrp',?,?,?)`,
				docID, orderID, orderLineID, itemID, take, needAt, weight, queue, bomID, routeID, st.ClockAt, actorID, "由 MRP 建议 "+id+" 人工确认生成"); err != nil {
				return err
			}
			if err := copyRouteToWorkOrder(ctx, tx, docID, routeID); err != nil {
				return err
			}
			rows, err := tx.QueryContext(ctx, `SELECT child_item,qty_per FROM bom_lines WHERE bom_id=? ORDER BY child_item`, bomID)
			if err != nil {
				return err
			}
			type line struct {
				item string
				qty  int
			}
			ls := []line{}
			for rows.Next() {
				var l line
				if err := rows.Scan(&l.item, &l.qty); err != nil {
					rows.Close()
					return err
				}
				ls = append(ls, l)
			}
			rows.Close()
			for _, l := range ls {
				if _, err := tx.ExecContext(ctx, `INSERT INTO work_order_materials(work_order_id,item_id,qty_required,qty_issued) VALUES(?,?,?,0)`, docID, l.item, l.qty*take); err != nil {
					return err
				}
			}
		}
		newConverted := converted + take
		newStatus := "partial"
		if newConverted >= qty {
			newStatus = "converted"
		}
		if _, err := tx.ExecContext(ctx, `UPDATE mrp_suggestions SET qty_converted=?,status=?,converted_doc_type=?,converted_doc_id=? WHERE id=?`,
			newConverted, newStatus, docType, docID, id); err != nil {
			return err
		}
		version, err = s.bumpState(ctx, tx, actorID, "mrp.suggestion.converted", "mrp_suggestion", id, map[string]any{"qty": take, "doc_type": docType, "doc_id": docID, "status": newStatus})
		out = SuggestionConversion{SuggestionID: id, Qty: take, DocType: docType, DocID: docID, Remaining: qty - newConverted, Status: newStatus}
		return err
	})
	if err != nil {
		return nil, err
	}
	s.afterChange("mrp.suggestion.converted", "mrp_suggestion", id, version)
	return &out, nil
}

func (s *Service) orderHintFromSources(ctx context.Context, tx *sql.Tx, runID, raw string) (string, int) {
	var sources []DemandSource
	_ = json.Unmarshal([]byte(raw), &sources)
	for _, src := range sources {
		if src.SourceType == "order" {
			parts := strings.SplitN(src.SourceID, "/", 2)
			if len(parts) == 2 {
				var ln int
				fmt.Sscanf(parts[1], "%d", &ln)
				return parts[0], ln
			}
			return src.SourceID, 0
		}
	}
	// Try the parent suggestion row in this run (subassembly source).
	for _, src := range sources {
		if src.SourceType == "planned_make" && strings.HasPrefix(src.SourceID, "PLAN:") {
			body := strings.TrimPrefix(src.SourceID, "PLAN:")
			parent := strings.SplitN(body, "@", 2)[0]
			var parentRaw string
			if err := tx.QueryRowContext(ctx, `SELECT COALESCE(r.sources_json,'[]') FROM mrp_rows r WHERE r.run_id=?
				AND r.item_id=? AND r.planned_receipt>0 ORDER BY r.bucket_at LIMIT 1`, runID, parent).Scan(&parentRaw); err == nil {
				var psrc []DemandSource
				_ = json.Unmarshal([]byte(parentRaw), &psrc)
				for _, p := range psrc {
					if p.SourceType == "order" {
						parts := strings.SplitN(p.SourceID, "/", 2)
						if len(parts) == 2 {
							var ln int
							fmt.Sscanf(parts[1], "%d", &ln)
							return parts[0], ln
						}
						return p.SourceID, 0
					}
				}
			}
		}
	}
	// Last-resort deterministic owner: earliest confirmed order. Shared
	// subassemblies remain a single supply via cross-WO precedence.
	var oid string
	if err := tx.QueryRowContext(ctx, `SELECT id FROM orders WHERE status='confirmed' ORDER BY due_at,id LIMIT 1`).Scan(&oid); err == nil {
		return oid, 0
	}
	return "", 0
}

func copyRouteToWorkOrder(ctx context.Context, q Querier, workOrderID string, routingID int64) error {
	rows, err := q.QueryContext(ctx, `SELECT seq,code,name,work_center_id,setup_min,run_min_per_unit FROM route_operations WHERE routing_id=? ORDER BY seq`, routingID)
	if err != nil {
		return err
	}
	type op struct {
		seq            int
		code, name, wc string
		setup, run     int
	}
	ops := []op{}
	for rows.Next() {
		var o op
		if err := rows.Scan(&o.seq, &o.code, &o.name, &o.wc, &o.setup, &o.run); err != nil {
			rows.Close()
			return err
		}
		ops = append(ops, o)
	}
	rows.Close()
	if len(ops) == 0 {
		return E(422, "route_empty", "工艺路线没有工序，不能生成工单")
	}
	for _, o := range ops {
		if _, err := q.ExecContext(ctx, `INSERT INTO work_order_operations(work_order_id,seq,code,name,work_center_id,setup_min,run_min_per_unit,status) VALUES(?,?,?,?,?,?,?,'pending')`,
			workOrderID, o.seq, o.code, o.name, o.wc, o.setup, o.run); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) DismissSuggestion(ctx context.Context, actorID, id, reason string) error {
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return fieldsE(400, "reason_required", "忽略建议必须填写原因", map[string]any{"field": "reason"})
	}
	var version int
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		var status string
		var qty, converted int
		err := tx.QueryRowContext(ctx, `SELECT status,qty,qty_converted FROM mrp_suggestions WHERE id=?`, id).Scan(&status, &qty, &converted)
		if err == sql.ErrNoRows {
			return E(404, "suggestion_not_found", "MRP 建议不存在")
		}
		if err != nil {
			return err
		}
		if status == "converted" || status == "dismissed" {
			return E(409, "suggestion_closed", "该建议已关闭，当前状态："+status)
		}
		if _, err := tx.ExecContext(ctx, `UPDATE mrp_suggestions SET status='dismissed',reason=CASE WHEN reason='' THEN ? ELSE reason||'；人工忽略：'||? END WHERE id=?`, reason, reason, id); err != nil {
			return err
		}
		version, err = s.bumpState(ctx, tx, actorID, "mrp.suggestion.dismissed", "mrp_suggestion", id, map[string]any{"reason": reason, "remaining_open": qty - converted})
		return err
	})
	if err != nil {
		return err
	}
	s.afterChange("mrp.suggestion.dismissed", "mrp_suggestion", id, version)
	return nil
}

var _ = http.StatusOK
