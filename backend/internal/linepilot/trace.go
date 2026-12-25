package linepilot

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"sort"
	"strings"
)

type TraceNode struct {
	ID       string `json:"id"`
	Kind     string `json:"kind"` // lot | work_order | shipment | order
	Label    string `json:"label"`
	ItemID   string `json:"item_id,omitempty"`
	ItemName string `json:"item_name,omitempty"`
	LotCode  string `json:"lot_code,omitempty"`
	Status   string `json:"status,omitempty"`
	Qty      int    `json:"qty,omitempty"`
	Frozen   bool   `json:"frozen,omitempty"`
	Detail   string `json:"detail,omitempty"`
}

type TraceEdge struct {
	From string `json:"from"`
	To   string `json:"to"`
	Kind string `json:"kind"` // consumed_by | produced | shipped | for_order
	Qty  int    `json:"qty,omitempty"`
}

type TraceResult struct {
	RootLot     Lot            `json:"root_lot"`
	Nodes       []TraceNode    `json:"nodes"`
	Edges       []TraceEdge    `json:"edges"`
	WorkOrders  []WorkOrder    `json:"work_orders"`
	Orders      []Order        `json:"orders"`
	Shipments   []ShipmentView `json:"shipments"`
	Inspections []Inspection   `json:"inspections"`
	Summary     string         `json:"summary"`
}

func (s *Service) GetLotTrace(ctx context.Context, lotID int64) (*TraceResult, error) {
	root, err := getLotByID(ctx, s.DB, lotID)
	if err != nil {
		return nil, err
	}
	lots, err := s.ListLots(ctx)
	if err != nil {
		return nil, err
	}
	lotByID := map[int64]Lot{}
	for _, l := range lots {
		lotByID[l.ID] = l
	}
	lotTotal := func(l Lot) int { return l.Available + l.Quarantine + l.Hold + l.Rejected }

	reachedLots := map[int64]bool{lotID: true}
	reachedWOs := map[string]bool{}
	edges := []TraceEdge{}
	seenEdges := map[string]bool{}
	addEdge := func(e TraceEdge) {
		key := e.From + "|" + e.To + "|" + e.Kind
		if seenEdges[key] {
			return
		}
		seenEdges[key] = true
		edges = append(edges, e)
	}
	queue := []int64{lotID}
	consumers := map[int64][]struct {
		woID string
		qty  int
	}{}
	producers := map[int64]string{} // lot -> wo
	woInputs := map[string][]struct {
		lotID int64
		qty   int
	}{}
	woOutputs := map[string][]int64{}

	rows, err := s.DB.QueryContext(ctx, `SELECT lot_id,work_order_id,COALESCE(SUM(qty),0) FROM work_order_inputs GROUP BY lot_id,work_order_id ORDER BY lot_id,work_order_id`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var lid int64
		var wid string
		var q int
		if err := rows.Scan(&lid, &wid, &q); err != nil {
			rows.Close()
			return nil, err
		}
		consumers[lid] = append(consumers[lid], struct {
			woID string
			qty  int
		}{wid, q})
		woInputs[wid] = append(woInputs[wid], struct {
			lotID int64
			qty   int
		}{lid, q})
	}
	rows.Close()
	rows, err = s.DB.QueryContext(ctx, `SELECT id,COALESCE(work_order_id,'') FROM lots WHERE COALESCE(work_order_id,'')<>''`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var lid int64
		var wid string
		if err := rows.Scan(&lid, &wid); err != nil {
			rows.Close()
			return nil, err
		}
		producers[lid] = wid
		woOutputs[wid] = append(woOutputs[wid], lid)
	}
	rows.Close()

	for len(queue) > 0 {
		lid := queue[0]
		queue = queue[1:]
		lot := lotByID[lid]
		// lot -> consuming work order -> all output lots of that WO
		for _, c := range consumers[lid] {
			if !reachedWOs[c.woID] {
				reachedWOs[c.woID] = true
				for _, out := range woOutputs[c.woID] {
					if !reachedLots[out] {
						reachedLots[out] = true
						queue = append(queue, out)
					}
				}
			}
			addEdge(TraceEdge{From: fmt.Sprintf("lot:%d", lid), To: "wo:" + c.woID, Kind: "consumed_by", Qty: c.qty})
			for _, out := range woOutputs[c.woID] {
				addEdge(TraceEdge{From: "wo:" + c.woID, To: fmt.Sprintf("lot:%d", out), Kind: "produced", Qty: lotTotal(lotByID[out])})
			}
		}
		// lot -> producing work order -> all input lots (backward trace)
		if wid, ok := producers[lid]; ok {
			if !reachedWOs[wid] {
				reachedWOs[wid] = true
				for _, in := range woInputs[wid] {
					if !reachedLots[in.lotID] {
						reachedLots[in.lotID] = true
						queue = append(queue, in.lotID)
					}
				}
			}
			addEdge(TraceEdge{From: "wo:" + wid, To: fmt.Sprintf("lot:%d", lid), Kind: "produced", Qty: lotTotal(lot)})
			for _, in := range woInputs[wid] {
				addEdge(TraceEdge{From: fmt.Sprintf("lot:%d", in.lotID), To: "wo:" + wid, Kind: "consumed_by", Qty: in.qty})
			}
		}
	}

	allocs, err := s.ListShipmentAllocations(ctx)
	if err != nil {
		return nil, err
	}
	shipSet := map[string]bool{}
	for _, a := range allocs {
		if reachedLots[a.LotID] {
			shipSet[a.ShipmentID] = true
			addEdge(TraceEdge{From: fmt.Sprintf("lot:%d", a.LotID), To: "ship:" + a.ShipmentID, Kind: "shipped", Qty: a.Qty})
		}
	}
	shipments, err := s.ListShipments(ctx)
	if err != nil {
		return nil, err
	}
	shipmentsOut := []ShipmentView{}
	orderByID := map[string]Order{}
	ordersAll, err := s.ListOrders(ctx)
	if err != nil {
		return nil, err
	}
	for _, o := range ordersAll {
		orderByID[o.ID] = o
	}
	shipOrderIDs := map[string]bool{}
	for _, sh := range shipments {
		if !shipSet[sh.ID] {
			continue
		}
		shipmentsOut = append(shipmentsOut, sh)
		shipOrderIDs[sh.OrderID] = true
		addEdge(TraceEdge{From: "ship:" + sh.ID, To: "order:" + sh.OrderID, Kind: "for_order"})
	}
	workOrdersAll, err := s.ListWorkOrders(ctx)
	if err != nil {
		return nil, err
	}
	wosOut := []WorkOrder{}
	affectedOrderIDs := map[string]bool{}
	for k := range shipOrderIDs {
		affectedOrderIDs[k] = true
	}
	for _, w := range workOrdersAll {
		if reachedWOs[w.ID] {
			wosOut = append(wosOut, w)
			affectedOrderIDs[w.OrderID] = true
		}
	}
	ordersOut := []Order{}
	for id := range affectedOrderIDs {
		if o, ok := orderByID[id]; ok {
			ordersOut = append(ordersOut, o)
		}
	}
	sort.Slice(ordersOut, func(i, j int) bool { return ordersOut[i].DueAt < ordersOut[j].DueAt })
	inspectionsAll, err := s.ListInspections(ctx)
	if err != nil {
		return nil, err
	}
	receipts, err := s.ListReceipts(ctx)
	if err != nil {
		return nil, err
	}
	receiptByLot := map[int64]string{}
	receiptSet := map[string]bool{}
	for _, r := range receipts {
		if reachedLots[r.LotID] {
			receiptByLot[r.LotID] = r.ID
			receiptSet[r.ID] = true
		}
	}
	inspOut := []Inspection{}
	for _, in := range inspectionsAll {
		if (in.WorkOrderID != "" && reachedWOs[in.WorkOrderID]) || (in.ReceiptID != "" && receiptSet[in.ReceiptID]) {
			inspOut = append(inspOut, in)
		}
	}

	nodes := []TraceNode{}
	lotIDs := make([]int64, 0, len(reachedLots))
	for id := range reachedLots {
		lotIDs = append(lotIDs, id)
	}
	sort.Slice(lotIDs, func(i, j int) bool { return lotIDs[i] < lotIDs[j] })
	for _, lid := range lotIDs {
		l := lotByID[lid]
		q := lotTotal(l)
		status := "可用/待检/冻结"
		if l.Frozen {
			status = "已冻结"
		}
		nodes = append(nodes, TraceNode{ID: fmt.Sprintf("lot:%d", lid), Kind: "lot", Label: l.LotCode, ItemID: l.ItemID, ItemName: l.ItemName, LotCode: l.LotCode, Qty: q, Frozen: l.Frozen, Status: status, Detail: fmt.Sprintf("可用 %d · 待检 %d · 冻结 %v", l.Available, l.Quarantine, l.Frozen)})
	}
	for id := range reachedWOs {
		w := (WorkOrder{})
		for _, x := range workOrdersAll {
			if x.ID == id {
				w = x
				break
			}
		}
		nodes = append(nodes, TraceNode{ID: "wo:" + id, Kind: "work_order", Label: id, ItemID: w.ItemID, ItemName: w.ItemName, Qty: w.Qty, Status: w.Status, Detail: fmt.Sprintf("订单 %s · %s", w.OrderID, w.Status)})
	}
	for _, sh := range shipmentsOut {
		nodes = append(nodes, TraceNode{ID: "ship:" + sh.ID, Kind: "shipment", Label: sh.ID, Status: "已发", Detail: fmt.Sprintf("订单 %s · %s", sh.OrderID, sh.ShippedAt)})
	}
	for _, o := range ordersOut {
		nodes = append(nodes, TraceNode{ID: "order:" + o.ID, Kind: "order", Label: o.ID, Status: o.Status, Detail: fmt.Sprintf("应发 %d · 已发 %d · 客户 %s", o.TotalQty, o.ShippedQty, o.Customer)})
	}
	sort.SliceStable(nodes, func(i, j int) bool {
		if nodes[i].Kind == nodes[j].Kind {
			return nodes[i].ID < nodes[j].ID
		}
		order := map[string]int{"lot": 0, "work_order": 1, "shipment": 2, "order": 3}
		return order[nodes[i].Kind] < order[nodes[j].Kind]
	})
	summary := fmt.Sprintf("批次 %s → %d 个受影响工单 → %d 个订单；已关联 %d 张发货单", root.LotCode, len(wosOut), len(ordersOut), len(shipmentsOut))
	if root.Frozen {
		summary += "；该批次已冻结，禁止继续发料/发货"
	}
	return &TraceResult{RootLot: *root, Nodes: nodes, Edges: edges, WorkOrders: wosOut, Orders: ordersOut, Shipments: shipmentsOut, Inspections: inspOut, Summary: summary}, nil
}

func (s *Service) SetLotFrozen(ctx context.Context, actorID string, lotID int64, frozen bool, reason string) (*Lot, error) {
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return nil, fieldsE(400, "reason_required", "冻结或解冻批次必须填写原因", map[string]any{"field": "reason"})
	}
	var version int
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		lot, err := getLotByID(ctx, tx, lotID)
		if err != nil {
			return err
		}
		if lot.Frozen == frozen {
			if frozen {
				return E(409, "lot_already_frozen", "批次已经冻结："+lot.LotCode)
			}
			return E(409, "lot_not_frozen", "批次尚未冻结："+lot.LotCode)
		}
		st, err := s.state(ctx, tx)
		if err != nil {
			return err
		}
		if frozen {
			_, err = tx.ExecContext(ctx, `UPDATE lots SET frozen=1,frozen_reason=?,frozen_by=?,frozen_at=? WHERE id=?`, reason, actorID, st.ClockAt, lotID)
		} else {
			_, err = tx.ExecContext(ctx, `UPDATE lots SET frozen=0,frozen_reason=?,frozen_by=?,frozen_at=? WHERE id=?`, "", actorID, st.ClockAt, lotID)
		}
		if err != nil {
			return err
		}
		action := "lot.frozen"
		if !frozen {
			action = "lot.unfrozen"
		}
		version, err = s.bumpState(ctx, tx, actorID, action, "lot", fmt.Sprintf("%d", lotID), map[string]any{"lot_code": lot.LotCode, "reason": reason})
		return err
	})
	if err != nil {
		return nil, err
	}
	s.afterChange("lot.frozen.changed", "lot", fmt.Sprintf("%d", lotID), version)
	return getLotByID(ctx, s.DB, lotID)
}

var _ = http.StatusOK
