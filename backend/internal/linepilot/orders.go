package linepilot

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"
)

var orderIDRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{2,39}$`)

type OrderLineInput struct {
	LineNo int    `json:"line_no"`
	ItemID string `json:"item_id"`
	Qty    int    `json:"qty"`
}

type CreateOrderInput struct {
	ID             string           `json:"id"`
	Customer       string           `json:"customer"`
	DueAt          string           `json:"due_at"`
	PriorityWeight int              `json:"priority_weight"`
	Notes          string           `json:"notes"`
	Lines          []OrderLineInput `json:"lines"`
	Confirm        bool             `json:"confirm"`
}

type UpdateOrderInput struct {
	Customer       *string `json:"customer"`
	DueAt          *string `json:"due_at"`
	PriorityWeight *int    `json:"priority_weight"`
	Notes          *string `json:"notes"`
}

func parseInputTime(s string) (string, error) {
	t, err := parseTimeValue(strings.TrimSpace(s))
	if err != nil {
		return "", err
	}
	return t.UTC().Truncate(time.Minute).Format(time.RFC3339), nil
}

func (s *Service) ListOrders(ctx context.Context) ([]Order, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id,customer,status,due_at,priority_weight,revision,created_at,COALESCE(confirmed_at,''),notes FROM orders ORDER BY due_at,id`)
	if err != nil {
		return nil, err
	}
	orders := []Order{}
	idx := map[string]int{}
	for rows.Next() {
		var o Order
		if err := rows.Scan(&o.ID, &o.Customer, &o.Status, &o.DueAt, &o.PriorityWeight, &o.Revision, &o.CreatedAt, &o.ConfirmedAt, &o.Notes); err != nil {
			rows.Close()
			return nil, err
		}
		o.Lines = []OrderLine{}
		idx[o.ID] = len(orders)
		orders = append(orders, o)
	}
	rows.Close()
	rows, err = s.DB.QueryContext(ctx, `SELECT ol.id,ol.order_id,ol.line_no,ol.item_id,it.name,ol.qty,
		COALESCE((SELECT SUM(sl.qty) FROM shipment_lines sl WHERE sl.order_line_id=ol.id),0)
		FROM order_lines ol JOIN items it ON it.id=ol.item_id ORDER BY ol.order_id,ol.line_no`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var l OrderLine
		if err := rows.Scan(&l.ID, &l.OrderID, &l.LineNo, &l.ItemID, &l.ItemName, &l.Qty, &l.ShippedQty); err != nil {
			rows.Close()
			return nil, err
		}
		l.Remaining = maxInt(0, l.Qty-l.ShippedQty)
		if i, ok := idx[l.OrderID]; ok {
			orders[i].Lines = append(orders[i].Lines, l)
		}
	}
	rows.Close()
	// Actual delivery time: the shipment at which cumulative shipped quantity
	// first reaches the full ordered quantity. Partial shipments remain nil.
	shRows, err := s.DB.QueryContext(ctx, `SELECT s.id,s.order_id,s.shipped_at,sl.order_line_id,sl.qty
		FROM shipments s JOIN shipment_lines sl ON sl.shipment_id=s.id ORDER BY s.order_id,s.shipped_at,s.id,sl.id`)
	if err != nil {
		return nil, err
	}
	type shipTmp struct {
		order, time string
		qty         int
	}
	shipments := []shipTmp{}
	for shRows.Next() {
		var sid string
		var t shipTmp
		var lineID int64
		if err := shRows.Scan(&sid, &t.order, &t.time, &lineID, &t.qty); err != nil {
			shRows.Close()
			return nil, err
		}
		shipments = append(shipments, t)
	}
	shRows.Close()
	for i := range orders {
		total, shipped := 0, 0
		for _, l := range orders[i].Lines {
			total += l.Qty
			shipped += l.ShippedQty
		}
		orders[i].TotalQty, orders[i].ShippedQty = total, shipped
		if shipped >= total && total > 0 {
			cum := 0
			for _, sh := range shipments {
				if sh.order != orders[i].ID {
					continue
				}
				cum += sh.qty
				if cum >= total {
					v := sh.time
					orders[i].ActualDeliveryAt = &v
					break
				}
			}
		}
	}
	// Current published plan order completion (planned on-time evidence).
	planID, completions, err := s.currentPlanCompletions(ctx)
	if err != nil {
		return nil, err
	}
	for i := range orders {
		if planID == "" {
			break
		}
		if ct, ok := completions[orders[i].ID]; ok {
			v := ct
			orders[i].PlanCompletionAt = &v
			orders[i].PlanVersionID = planID
			due, _ := parseTimeValue(orders[i].DueAt)
			comp, _ := parseTimeValue(ct)
			late := comp.After(due)
			orders[i].IsLate = &late
			lm := maxInt(0, relativeMinFloor(due, comp))
			orders[i].LatenessMin = &lm
		}
	}
	return orders, nil
}

func (s *Service) currentPlanCompletions(ctx context.Context) (string, map[string]string, error) {
	var id, snapJSON, assignJSON string
	err := s.DB.QueryRowContext(ctx, `SELECT id,snapshot_json,assignments_json FROM plan_versions WHERE is_current=1`).Scan(&id, &snapJSON, &assignJSON)
	if err == sql.ErrNoRows {
		return "", map[string]string{}, nil
	}
	if err != nil {
		return "", nil, err
	}
	var snap struct {
		TimeOrigin string          `json:"time_origin"`
		Orders     []SnapshotOrder `json:"orders"`
	}
	if err := json.Unmarshal([]byte(snapJSON), &snap); err != nil {
		return "", nil, err
	}
	var assigns []Assignment
	if err := json.Unmarshal([]byte(assignJSON), &assigns); err != nil {
		return "", nil, err
	}
	anchor, err := parseTimeValue(snap.TimeOrigin)
	if err != nil {
		return "", nil, err
	}
	end := map[string]int{}
	for _, a := range assigns {
		end[a.TaskID] = a.EndMin
	}
	out := map[string]string{}
	for _, o := range snap.Orders {
		comp := 0
		for _, tid := range o.TerminalTaskIDs {
			if end[tid] > comp {
				comp = end[tid]
			}
		}
		out[o.OrderID] = timeAtRelative(anchor, comp)
	}
	return id, out, nil
}

func (s *Service) CreateOrder(ctx context.Context, actorID string, in CreateOrderInput) (*Order, error) {
	in.ID = strings.TrimSpace(in.ID)
	in.Customer = strings.TrimSpace(in.Customer)
	if !orderIDRE.MatchString(in.ID) {
		return nil, fieldsE(400, "invalid_order_id", "订单号需为 3–40 位字母、数字、点、下划线或连字符", map[string]any{"field": "id"})
	}
	if in.Customer == "" {
		return nil, fieldsE(400, "invalid_customer", "客户名称不能为空", map[string]any{"field": "customer"})
	}
	if in.PriorityWeight < 1 {
		return nil, fieldsE(400, "invalid_weight", "优先级权重必须为正整数", map[string]any{"field": "priority_weight"})
	}
	due, err := parseInputTime(in.DueAt)
	if err != nil {
		return nil, fieldsE(400, "invalid_due_at", "交期必须是带时区的 RFC3339 时间", map[string]any{"field": "due_at"})
	}
	if len(in.Lines) == 0 {
		return nil, fieldsE(400, "empty_lines", "订单至少需要一行需求", map[string]any{"field": "lines"})
	}
	seenLineNo := map[int]bool{}
	seenItem := map[string]bool{}
	for i, l := range in.Lines {
		itemID := strings.TrimSpace(l.ItemID)
		if itemID == "" || seenItem[itemID] {
			return nil, fieldsE(400, "invalid_line_item", "订单物料为空或重复", map[string]any{fmt.Sprintf("lines[%d].item_id", i): "物料为空或重复"})
		}
		seenItem[itemID] = true
		if l.Qty <= 0 {
			return nil, fieldsE(400, "invalid_line_qty", "订单行数量必须为正整数", map[string]any{fmt.Sprintf("lines[%d].qty", i): "必须为正整数"})
		}
		if l.LineNo == 0 {
			in.Lines[i].LineNo = i + 1
		}
		if seenLineNo[in.Lines[i].LineNo] {
			return nil, fieldsE(400, "duplicate_line_no", "订单行号重复", map[string]any{fmt.Sprintf("lines[%d].line_no", i): "重复"})
		}
		seenLineNo[in.Lines[i].LineNo] = true
	}
	var version int
	err = s.withTx(ctx, func(tx *sql.Tx) error {
		var cnt int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM orders WHERE id=?`, in.ID).Scan(&cnt); err != nil {
			return err
		}
		if cnt > 0 {
			return fieldsE(409, "order_exists", "订单号已存在："+in.ID, map[string]any{"field": "id"})
		}
		for i, l := range in.Lines {
			var active int
			err := tx.QueryRowContext(ctx, `SELECT active FROM items WHERE id=?`, strings.TrimSpace(l.ItemID)).Scan(&active)
			if err == sql.ErrNoRows {
				return fieldsE(400, "invalid_item", "物料不存在："+l.ItemID, map[string]any{fmt.Sprintf("lines[%d].item_id", i): "无效物料"})
			}
			if err != nil {
				return err
			}
			if active == 0 {
				return fieldsE(400, "inactive_item", "物料已停用："+l.ItemID, map[string]any{fmt.Sprintf("lines[%d].item_id", i): "物料停用"})
			}
		}
		st, err := s.state(ctx, tx)
		if err != nil {
			return err
		}
		status := "draft"
		confirmed := any(nil)
		if in.Confirm {
			status = "confirmed"
			confirmed = st.ClockAt
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO orders(id,customer,status,due_at,priority_weight,revision,created_at,created_by,confirmed_at,notes) VALUES(?,?,?,?,?,1,?,?,?,?)`,
			in.ID, in.Customer, status, due, in.PriorityWeight, st.ClockAt, actorID, confirmed, strings.TrimSpace(in.Notes)); err != nil {
			return err
		}
		for _, l := range in.Lines {
			if _, err := tx.ExecContext(ctx, `INSERT INTO order_lines(order_id,line_no,item_id,qty) VALUES(?,?,?,?)`, in.ID, l.LineNo, strings.TrimSpace(l.ItemID), l.Qty); err != nil {
				return err
			}
		}
		version, err = s.bumpState(ctx, tx, actorID, "order.created", "order", in.ID, map[string]any{"status": status, "lines": len(in.Lines), "qty": sumLineQty(in.Lines)})
		return err
	})
	if err != nil {
		return nil, err
	}
	s.afterChange("order.created", "order", in.ID, version)
	return s.getOrder(ctx, in.ID)
}

func sumLineQty(lines []OrderLineInput) int {
	t := 0
	for _, l := range lines {
		t += l.Qty
	}
	return t
}

func (s *Service) getOrder(ctx context.Context, id string) (*Order, error) {
	orders, err := s.ListOrders(ctx)
	if err != nil {
		return nil, err
	}
	for i := range orders {
		if orders[i].ID == id {
			return &orders[i], nil
		}
	}
	return nil, E(404, "order_not_found", "订单不存在："+id)
}

func (s *Service) ConfirmOrder(ctx context.Context, actorID, id string) (*Order, error) {
	var version int
	changed := false
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		var status string
		err := tx.QueryRowContext(ctx, `SELECT status FROM orders WHERE id=?`, id).Scan(&status)
		if err == sql.ErrNoRows {
			return E(404, "order_not_found", "订单不存在："+id)
		}
		if err != nil {
			return err
		}
		if status == "confirmed" {
			return nil
		}
		if status != "draft" {
			return E(409, "invalid_order_state", "只有草稿订单可确认，当前状态："+status)
		}
		var lineCnt, bad int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*),COALESCE(SUM(CASE WHEN i.active=0 THEN 1 ELSE 0 END),0) FROM order_lines ol JOIN items i ON i.id=ol.item_id WHERE ol.order_id=?`, id).Scan(&lineCnt, &bad); err != nil {
			return err
		}
		if lineCnt == 0 {
			return E(422, "order_without_lines", "订单没有需求行，不能确认")
		}
		if bad > 0 {
			return E(422, "order_inactive_item", "订单含有已停用物料，不能确认")
		}
		st, err := s.state(ctx, tx)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE orders SET status='confirmed',confirmed_at=?,revision=revision+1 WHERE id=?`, st.ClockAt, id); err != nil {
			return err
		}
		changed = true
		version, err = s.bumpState(ctx, tx, actorID, "order.confirmed", "order", id, map[string]any{"revision": "confirmed"})
		return err
	})
	if err != nil {
		return nil, err
	}
	if changed {
		s.afterChange("order.confirmed", "order", id, version)
	}
	return s.getOrder(ctx, id)
}

func (s *Service) UpdateOrder(ctx context.Context, actorID, id string, in UpdateOrderInput) (*Order, error) {
	var version int
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		var customer, due string
		var weight int
		var status string
		err := tx.QueryRowContext(ctx, `SELECT customer,due_at,priority_weight,status FROM orders WHERE id=?`, id).Scan(&customer, &due, &weight, &status)
		if err == sql.ErrNoRows {
			return E(404, "order_not_found", "订单不存在："+id)
		}
		if err != nil {
			return err
		}
		if status != "draft" && status != "confirmed" {
			return E(409, "invalid_order_state", "当前订单状态不可变更："+status)
		}
		changes := map[string]any{}
		if in.Customer != nil {
			customer = strings.TrimSpace(*in.Customer)
			if customer == "" {
				return fieldsE(400, "invalid_customer", "客户名称不能为空", map[string]any{"field": "customer"})
			}
			changes["customer"] = customer
		}
		if in.DueAt != nil {
			v, err := parseInputTime(*in.DueAt)
			if err != nil {
				return fieldsE(400, "invalid_due_at", "交期必须是带时区的 RFC3339 时间", map[string]any{"field": "due_at"})
			}
			due = v
			changes["due_at"] = due
		}
		if in.PriorityWeight != nil {
			if *in.PriorityWeight < 1 {
				return fieldsE(400, "invalid_weight", "优先级权重必须为正整数", map[string]any{"field": "priority_weight"})
			}
			weight = *in.PriorityWeight
			changes["priority_weight"] = weight
		}
		if in.Notes != nil {
			changes["notes"] = *in.Notes
			if _, err := tx.ExecContext(ctx, `UPDATE orders SET notes=? WHERE id=?`, *in.Notes, id); err != nil {
				return err
			}
		}
		if len(changes) == 0 {
			return nil
		}
		if _, err := tx.ExecContext(ctx, `UPDATE orders SET customer=?,due_at=?,priority_weight=?,revision=revision+1 WHERE id=?`, customer, due, weight, id); err != nil {
			return err
		}
		version, err = s.bumpState(ctx, tx, actorID, "order.updated", "order", id, changes)
		return err
	})
	if err != nil {
		return nil, err
	}
	if version > 0 {
		s.afterChange("order.updated", "order", id, version)
	}
	return s.getOrder(ctx, id)
}

func (s *Service) CancelOrder(ctx context.Context, actorID, id string) (*Order, error) {
	var version int
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		var status string
		err := tx.QueryRowContext(ctx, `SELECT status FROM orders WHERE id=?`, id).Scan(&status)
		if err == sql.ErrNoRows {
			return E(404, "order_not_found", "订单不存在："+id)
		}
		if err != nil {
			return err
		}
		if status == "cancelled" {
			return nil
		}
		if status == "closed" {
			return E(409, "invalid_order_state", "已关闭订单不能取消")
		}
		var woCount, shipCount int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM work_orders WHERE order_id=?`, id).Scan(&woCount); err != nil {
			return err
		}
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM shipments WHERE order_id=?`, id).Scan(&shipCount); err != nil {
			return err
		}
		if woCount > 0 || shipCount > 0 {
			return E(409, "order_has_documents", "订单已生成工单或发货记录，不能直接取消；请走计划变更/冲销流程")
		}
		if _, err := tx.ExecContext(ctx, `UPDATE orders SET status='cancelled',revision=revision+1 WHERE id=?`, id); err != nil {
			return err
		}
		version, err = s.bumpState(ctx, tx, actorID, "order.cancelled", "order", id, map[string]any{})
		return err
	})
	if err != nil {
		return nil, err
	}
	if version > 0 {
		s.afterChange("order.cancelled", "order", id, version)
	}
	return s.getOrder(ctx, id)
}

var _ = http.StatusOK
