package linepilot

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"strings"
)

type UrgentOrderInput struct {
	ID              string `json:"id"`
	Customer        string `json:"customer"`
	ItemID          string `json:"item_id"`
	Qty             int    `json:"qty"`
	DueAt           string `json:"due_at"`
	PriorityWeight  int    `json:"priority_weight"`
	ConfirmMaterial *bool  `json:"confirm_material"`
}

type UrgentOrderResult struct {
	Order         Order                  `json:"order"`
	MRPRunID      string                 `json:"mrp_run_id"`
	Converted     []SuggestionConversion `json:"converted"`
	OpenRemaining int                    `json:"open_remaining"`
	Message       string                 `json:"message"`
}

// CreateUrgentOrder is a deliberately explicit live insertion: the planner
// confirms a real new demand, the server reruns MRP and (when ConfirmMaterial
// is true) confirms all open suggestions from that run into work orders/POs.
// It is not a hypothetical snapshot mutation; the previously published plan
// remains untouched and the next trial is compared against it.
func (s *Service) CreateUrgentOrder(ctx context.Context, actorID string, in UrgentOrderInput) (*UrgentOrderResult, error) {
	id := strings.TrimSpace(in.ID)
	if id == "" {
		var err error
		id, err = newDocID("SO-URG")
		if err != nil {
			return nil, err
		}
	}
	customer := strings.TrimSpace(in.Customer)
	if customer == "" {
		customer = "急单客户（虚构）"
	}
	weight := in.PriorityWeight
	if weight <= 0 {
		weight = 5
	}
	itemID := strings.TrimSpace(in.ItemID)
	if itemID == "" {
		return nil, fieldsE(400, "invalid_item", "请选择急单物料", map[string]any{"field": "item_id"})
	}
	inItem, err := s.GetItem(ctx, itemID)
	if err != nil {
		return nil, err
	}
	if inItem.Kind != "make" {
		return nil, fieldsE(400, "invalid_urgent_item", "急单请选择自制成品；外购物料请直接生成采购建议", map[string]any{"field": "item_id"})
	}
	order, err := s.CreateOrder(ctx, actorID, CreateOrderInput{ID: id, Customer: customer, DueAt: in.DueAt, PriorityWeight: weight, Notes: "急单插入（本地模拟）", Lines: []OrderLineInput{{ItemID: itemID, Qty: in.Qty}}, Confirm: true})
	if err != nil {
		return nil, err
	}
	run, err := s.RunMRP(ctx, actorID, "急单插入后重算 MRP")
	if err != nil {
		return nil, fmt.Errorf("急单订单 %s 已创建并确认，但 MRP 重算失败：%w", id, err)
	}
	out := &UrgentOrderResult{Order: *order, MRPRunID: run.ID}
	confirmMaterial := true
	if in.ConfirmMaterial != nil {
		confirmMaterial = *in.ConfirmMaterial
	}
	if confirmMaterial {
		for _, sg := range run.Suggestions {
			if sg.QtyOpen <= 0 {
				continue
			}
			conv, cerr := s.ConvertSuggestion(ctx, actorID, sg.ID, nil)
			if cerr != nil {
				out.OpenRemaining = len(run.Suggestions) - len(out.Converted)
				out.Message = fmt.Sprintf("急单 %s 已创建，MRP %s 已运行；部分建议转单失败：%v。请到物料页重试。", id, run.ID, cerr)
				return out, fmt.Errorf("%s", out.Message)
			}
			out.Converted = append(out.Converted, *conv)
		}
	}
	after, _ := s.LatestMRPRun(ctx)
	if after != nil {
		for _, sg := range after.Suggestions {
			if sg.QtyOpen > 0 {
				out.OpenRemaining++
			}
		}
	}
	out.Message = fmt.Sprintf("急单 %s 已确认，MRP %s 已运行，并人工确认转单 %d 条建议；原已发布计划未自动改变。", id, run.ID, len(out.Converted))
	return out, nil
}

func (s *Service) GetItem(ctx context.Context, id string) (*Item, error) {
	md, err := s.ListMasterData(ctx)
	if err != nil {
		return nil, err
	}
	for i := range md.Items {
		if md.Items[i].ID == id {
			return &md.Items[i], nil
		}
	}
	return nil, E(http.StatusNotFound, "item_not_found", "物料不存在："+id)
}

type LockWorkOrderInput struct {
	Seq    *int `json:"seq"`
	Locked bool `json:"locked"`
}

// SetWorkOrderLock freezes/unfreezes pending operations at their published
// planned time. Executed or in-progress operations are already fixed and never
// become movable through this endpoint.
func (s *Service) SetWorkOrderLock(ctx context.Context, actorID, woID string, in LockWorkOrderInput) error {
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
		if status == "closed" || status == "cancelled" {
			return E(409, "work_order_state_conflict", "已关闭或取消的工单不能锁定")
		}
		query := `SELECT id,seq,status,COALESCE(planned_machine_id,''),COALESCE(planned_start,''),COALESCE(planned_end,''),locked FROM work_order_operations WHERE work_order_id=?`
		args := []any{woID}
		if in.Seq != nil {
			query += ` AND seq=?`
			args = append(args, *in.Seq)
		}
		query += ` ORDER BY seq`
		rows, err := tx.QueryContext(ctx, query, args...)
		if err != nil {
			return err
		}
		type opRow struct {
			id                  int64
			seq                 int
			status              string
			machine, start, end string
			locked              bool
		}
		ops := []opRow{}
		for rows.Next() {
			var o opRow
			if err := rows.Scan(&o.id, &o.seq, &o.status, &o.machine, &o.start, &o.end, &o.locked); err != nil {
				rows.Close()
				return err
			}
			ops = append(ops, o)
		}
		rows.Close()
		if len(ops) == 0 {
			return E(404, "operation_not_found", "工序不存在")
		}
		changed := 0
		for _, o := range ops {
			if o.status != "pending" {
				if in.Seq != nil {
					return E(409, "operation_locked_by_execution", fmt.Sprintf("工序 %d 已开工/已完工，执行中的时间不可通过锁定改变", o.seq))
				}
				continue
			}
			if in.Locked && (o.machine == "" || o.start == "" || o.end == "") {
				return E(409, "operation_not_planned", "只能锁定已发布计划中的未开工工序；请先发布计划")
			}
			if o.locked == in.Locked {
				continue
			}
			if _, err := tx.ExecContext(ctx, `UPDATE work_order_operations SET locked=? WHERE id=?`, boolInt(in.Locked), o.id); err != nil {
				return err
			}
			changed++
		}
		if changed == 0 {
			return nil
		}
		action := "operations.unlocked"
		if in.Locked {
			action = "operations.locked"
		}
		version, err = s.bumpState(ctx, tx, actorID, action, "work_order", woID, map[string]any{"seq": in.Seq, "locked": in.Locked, "changed": changed})
		return err
	})
	if err != nil {
		return err
	}
	if version > 0 {
		s.afterChange("plan.lock.changed", "work_order", woID, version)
	}
	return nil
}
