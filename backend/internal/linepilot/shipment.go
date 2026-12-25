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

type ShipLineInput struct {
	OrderLineID int64 `json:"order_line_id"`
	Qty         int   `json:"qty"`
}

type ShipOrderInput struct {
	Lines []ShipLineInput `json:"lines"`
	Note  string          `json:"note"`
}

type ShipmentLineView struct {
	OrderLineID int64  `json:"order_line_id"`
	ItemID      string `json:"item_id"`
	ItemName    string `json:"item_name"`
	Qty         int    `json:"qty"`
	Remaining   int    `json:"remaining"`
}

type ShipmentView struct {
	ID        string             `json:"id"`
	OrderID   string             `json:"order_id"`
	ShippedAt string             `json:"shipped_at"`
	ShippedBy string             `json:"shipped_by"`
	Note      string             `json:"note,omitempty"`
	Lines     []ShipmentLineView `json:"lines"`
}

type ShipResult struct {
	Shipment        ShipmentView `json:"shipment"`
	OrderStatus     string       `json:"order_status"`
	ShippedQty      int          `json:"shipped_qty"`
	RemainingQty    int          `json:"remaining_qty"`
	Completed       bool         `json:"completed"`
	DeliveredOnTime *bool        `json:"delivered_on_time,omitempty"`
}

type ShipmentAllocationView struct {
	ShipmentID  string `json:"shipment_id"`
	OrderID     string `json:"order_id"`
	OrderLineID int64  `json:"order_line_id"`
	ItemID      string `json:"item_id"`
	LotID       int64  `json:"lot_id"`
	LotCode     string `json:"lot_code"`
	Qty         int    `json:"qty"`
	ShippedAt   string `json:"shipped_at"`
}

func (s *Service) ShipOrder(ctx context.Context, actorID, orderID string, in ShipOrderInput, idemKey string) (*ShipResult, error) {
	var out ShipResult
	action := "ship_order:" + orderID
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		if raw, ok, err := idempotencyLookup(ctx, tx, idemKey, action); err != nil {
			return err
		} else if ok {
			return json.Unmarshal(raw, &out)
		}
		var status, customer, due string
		err := tx.QueryRowContext(ctx, `SELECT status,customer,due_at FROM orders WHERE id=?`, orderID).Scan(&status, &customer, &due)
		if err == sql.ErrNoRows {
			return E(404, "order_not_found", "订单不存在")
		}
		if err != nil {
			return err
		}
		if status != "confirmed" {
			return E(409, "order_not_shippable", "只有已确认且未关闭的订单可发货，当前状态："+status)
		}
		type lineInfo struct {
			id               int64
			itemID, itemName string
			qty, shipped     int
		}
		lines := []lineInfo{}
		rows, err := tx.QueryContext(ctx, `SELECT ol.id,ol.item_id,it.name,ol.qty,
			COALESCE((SELECT SUM(sl.qty) FROM shipment_lines sl WHERE sl.order_line_id=ol.id),0)
			FROM order_lines ol JOIN items it ON it.id=ol.item_id WHERE ol.order_id=? ORDER BY ol.line_no`, orderID)
		if err != nil {
			return err
		}
		for rows.Next() {
			var l lineInfo
			if err := rows.Scan(&l.id, &l.itemID, &l.itemName, &l.qty, &l.shipped); err != nil {
				rows.Close()
				return err
			}
			lines = append(lines, l)
		}
		rows.Close()
		byLine := map[int64]*lineInfo{}
		for i := range lines {
			byLine[lines[i].id] = &lines[i]
		}
		req := map[int64]int{}
		if len(in.Lines) == 0 {
			for _, l := range lines {
				if l.qty-l.shipped > 0 {
					req[l.id] = l.qty - l.shipped
				}
			}
		} else {
			for _, r := range in.Lines {
				if r.Qty <= 0 {
					return fieldsE(400, "invalid_ship_qty", "发货数量必须为正整数", map[string]any{"order_line_id": r.OrderLineID})
				}
				if _, ok := byLine[r.OrderLineID]; !ok {
					return fieldsE(400, "invalid_order_line", "订单行不属于该订单", map[string]any{"order_line_id": r.OrderLineID})
				}
				req[r.OrderLineID] += r.Qty
			}
		}
		if len(req) == 0 {
			return E(409, "nothing_to_ship", "订单没有剩余可发数量")
		}
		for lid, q := range req {
			l := byLine[lid]
			if q > l.qty-l.shipped {
				return fieldsE(409, "over_shipment", fmt.Sprintf("发货数量 %d 超过订单行可交余额 %d，超发已拒绝", q, l.qty-l.shipped), map[string]any{"order_line_id": lid, "remaining": l.qty - l.shipped})
			}
		}
		st, err := s.state(ctx, tx)
		if err != nil {
			return err
		}
		shipID, err := newDocID("SHP")
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO shipments(id,order_id,shipped_at,shipped_by,status,note,idempotency_key) VALUES(?,?,?,?,'shipped',?,?)`,
			shipID, orderID, st.ClockAt, actorID, strings.TrimSpace(in.Note), nullIfEmpty(idemKey)); err != nil {
			return err
		}
		// Stable iteration order for deterministic allocations.
		lineIDs := make([]int64, 0, len(req))
		for lid := range req {
			lineIDs = append(lineIDs, lid)
		}
		sort.Slice(lineIDs, func(i, j int) bool { return lineIDs[i] < lineIDs[j] })
		viewLines := []ShipmentLineView{}
		allocTotal := 0
		for _, lid := range lineIDs {
			l := byLine[lid]
			need := req[lid]
			if _, err := tx.ExecContext(ctx, `INSERT INTO shipment_lines(shipment_id,order_line_id,qty) VALUES(?,?,?)`, shipID, lid, need); err != nil {
				return err
			}
			// Allocate finished-goods lots FIFO among non-frozen available stock
			// not already reserved for a production work order.
			lrows, err := tx.QueryContext(ctx, `SELECT l.id,l.lot_code,
				COALESCE((SELECT SUM(sl.qty_delta) FROM stock_ledger sl WHERE sl.lot_id=l.id AND sl.bucket='available'),0) AS avail,
				COALESCE((SELECT SUM(r.qty) FROM reservations r WHERE r.lot_id=l.id AND r.status='active'),0) AS reserved
				FROM lots l WHERE l.item_id=? AND l.frozen=0 ORDER BY l.created_at,l.id`, l.itemID)
			if err != nil {
				return err
			}
			type lotInfo struct {
				id   int64
				code string
				free int
			}
			lots := []lotInfo{}
			for lrows.Next() {
				var li lotInfo
				var avail, reserved int
				if err := lrows.Scan(&li.id, &li.code, &avail, &reserved); err != nil {
					lrows.Close()
					return err
				}
				li.free = avail - reserved
				if li.free > 0 {
					lots = append(lots, li)
				}
			}
			lrows.Close()
			for _, lot := range lots {
				if need <= 0 {
					break
				}
				take := minInt(need, lot.free)
				if take <= 0 {
					continue
				}
				if err := addLedger(ctx, tx, l.itemID, lot.id, "available", -take, "shipment", "shipment", shipID, actorID, st.ClockAt, fmt.Sprintf("ship:%s:%d:%d", shipID, lid, lot.id)); err != nil {
					return err
				}
				if _, err := tx.ExecContext(ctx, `INSERT INTO shipment_allocations(shipment_id,order_line_id,lot_id,qty) VALUES(?,?,?,?)`, shipID, lid, lot.id, take); err != nil {
					return err
				}
				need -= take
				allocTotal += take
			}
			if need > 0 {
				return fieldsE(409, "finished_stock_insufficient", fmt.Sprintf("成品 %s 可发库存不足，仍缺 %d 件（冻结、待检、预留库存不能发货）", l.itemName, need), map[string]any{"item_id": l.itemID, "shortage": need})
			}
			l.shipped += req[lid]
			viewLines = append(viewLines, ShipmentLineView{OrderLineID: lid, ItemID: l.itemID, ItemName: l.itemName, Qty: req[lid], Remaining: l.qty - l.shipped})
		}
		totalOrdered, totalShipped := 0, 0
		for _, l := range lines {
			totalOrdered += l.qty
			totalShipped += l.shipped
		}
		newOrderStatus := status
		completed := false
		if totalShipped >= totalOrdered && totalOrdered > 0 {
			completed = true
			newOrderStatus = "closed"
			if _, err := tx.ExecContext(ctx, `UPDATE orders SET status='closed',revision=revision+1 WHERE id=?`, orderID); err != nil {
				return err
			}
		}
		dueT, _ := parseTimeValue(due)
		shipT, _ := parseTimeValue(st.ClockAt)
		ontime := !shipT.After(dueT)
		out = ShipResult{
			Shipment:    ShipmentView{ID: shipID, OrderID: orderID, ShippedAt: st.ClockAt, ShippedBy: actorID, Note: strings.TrimSpace(in.Note), Lines: viewLines},
			OrderStatus: newOrderStatus, ShippedQty: totalShipped, RemainingQty: maxInt(0, totalOrdered-totalShipped), Completed: completed,
		}
		if completed {
			out.DeliveredOnTime = &ontime
		}
		if version, err := s.bumpState(ctx, tx, actorID, "order.shipped", "shipment", shipID, map[string]any{"order_id": orderID, "qty": allocTotal, "completed": completed, "order_status": newOrderStatus}); err != nil {
			return err
		} else {
			_ = version
		}
		return idempotencyStore(ctx, tx, idemKey, action, out)
	})
	if err != nil {
		return nil, err
	}
	var v int
	_ = s.DB.QueryRowContext(ctx, `SELECT state_version FROM scenario_state WHERE id=1`).Scan(&v)
	s.afterChange("order.shipped", "shipment", out.Shipment.ID, v)
	return &out, nil
}

func (s *Service) ListShipments(ctx context.Context) ([]ShipmentView, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id,order_id,shipped_at,shipped_by,note FROM shipments ORDER BY shipped_at DESC,id DESC`)
	if err != nil {
		return nil, err
	}
	out := []ShipmentView{}
	idx := map[string]int{}
	for rows.Next() {
		var sh ShipmentView
		if err := rows.Scan(&sh.ID, &sh.OrderID, &sh.ShippedAt, &sh.ShippedBy, &sh.Note); err != nil {
			rows.Close()
			return nil, err
		}
		sh.Lines = []ShipmentLineView{}
		idx[sh.ID] = len(out)
		out = append(out, sh)
	}
	rows.Close()
	lrows, err := s.DB.QueryContext(ctx, `SELECT sl.shipment_id,sl.order_line_id,ol.item_id,it.name,sl.qty
		FROM shipment_lines sl JOIN order_lines ol ON ol.id=sl.order_line_id JOIN items it ON it.id=ol.item_id ORDER BY sl.id`)
	if err != nil {
		return nil, err
	}
	for lrows.Next() {
		var sid string
		var l ShipmentLineView
		if err := lrows.Scan(&sid, &l.OrderLineID, &l.ItemID, &l.ItemName, &l.Qty); err != nil {
			lrows.Close()
			return nil, err
		}
		if i, ok := idx[sid]; ok {
			out[i].Lines = append(out[i].Lines, l)
		}
	}
	lrows.Close()
	return out, lrows.Err()
}

func (s *Service) ListShipmentAllocations(ctx context.Context) ([]ShipmentAllocationView, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT sa.shipment_id,sh.order_id,sa.order_line_id,ol.item_id,sa.lot_id,l.lot_code,sa.qty,sh.shipped_at
		FROM shipment_allocations sa JOIN shipments sh ON sh.id=sa.shipment_id JOIN order_lines ol ON ol.id=sa.order_line_id JOIN lots l ON l.id=sa.lot_id
		ORDER BY sh.shipped_at,sa.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ShipmentAllocationView{}
	for rows.Next() {
		var a ShipmentAllocationView
		if err := rows.Scan(&a.ShipmentID, &a.OrderID, &a.OrderLineID, &a.ItemID, &a.LotID, &a.LotCode, &a.Qty, &a.ShippedAt); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

var _ = http.StatusOK
var _ = strconv.Itoa
