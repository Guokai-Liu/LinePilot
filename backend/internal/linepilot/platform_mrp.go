package linepilot

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"time"
)

type WSMRPRow struct {
	ItemID       string   `json:"item_id"`
	Name         string   `json:"name"`
	Kind         string   `json:"kind"`
	Depth        int      `json:"depth"`
	GrossReq     int      `json:"gross_req"`
	OnHand       int      `json:"on_hand"`
	SafetyStock  int      `json:"safety_stock"`
	OnTimeSupply int      `json:"on_time_supply"`
	LateSupply   int      `json:"late_supply"`
	NetNeed      int      `json:"net_need"`
	PlannedMake  int      `json:"planned_make,omitempty"`
	SuggestedBuy int      `json:"suggested_buy,omitempty"`
	OnTimePOs    []string `json:"on_time_pos,omitempty"`
	LatePOs      []string `json:"late_pos,omitempty"`
	BOMChildren  int      `json:"bom_children,omitempty"`
	Formula      string   `json:"formula"`
}
type WSMRPResult struct {
	AsOfDate     string     `json:"as_of_date"`
	NeedAt       string     `json:"need_at"`
	NeedAtSource string     `json:"need_at_source"`
	Rows         []WSMRPRow `json:"rows"`
	Warnings     []string   `json:"warnings,omitempty"`
	Note         string     `json:"note"`
}

func wsNeedTime(d *WorkspaceData) (time.Time, string, error) {
	tz := d.Timezone
	if tz == "" {
		tz = "Asia/Shanghai"
	}
	if d.Assumptions.SharedMaterialReadyAt != "" {
		t, e := parseLooseDate(d.Assumptions.SharedMaterialReadyAt, tz)
		if e == nil {
			return t, "assumptions.shared_material_ready_at", nil
		}
	}
	if d.SnapshotAt != "" {
		t, e := parseLooseDate(d.SnapshotAt, tz)
		if e == nil {
			return t, "snapshot_at", nil
		}
	}
	if d.AsOfDate != "" {
		t, e := parseLooseDate(d.AsOfDate, tz)
		if e == nil {
			return t, "as_of_date", nil
		}
	}
	return time.Time{}, "", fmt.Errorf("缺少备料时点（请在导入选项里确认 shared_material_ready_at）")
}

// WorkspaceMaterialPlan is the V3 multi-level material requirement view.
// It reuses the same BOM/MRP rules as V1 in a workspace (not the execution ledger).
func WorkspaceMaterialPlan(d *WorkspaceData) (*WSMRPResult, error) {
	if len(d.Items) == 0 {
		return nil, E(400, "items_required", "物料主数据为空，无法计算净需求")
	}
	if len(d.Orders) == 0 {
		return nil, E(400, "orders_required", "订单为空，无法计算毛需求")
	}
	needAt, src, err := wsNeedTime(d)
	if err != nil {
		return nil, E(400, "need_time_missing", err.Error())
	}
	items := map[string]MasterItem{}
	for _, it := range d.Items {
		items[it.ItemID] = it
	}
	children := map[string][]BOMLink{}
	for _, b := range d.BOM {
		children[b.ParentItem] = append(children[b.ParentItem], b)
	}
	// Kahn topological order: every parent is processed before children, so all
	// parents' exploded gross demand is aggregated before a child is netted.
	indeg := map[string]int{}
	for _, it := range d.Items {
		indeg[it.ItemID] = 0
	}
	adj := map[string][]string{}
	for _, b := range d.BOM {
		if _, ok := items[b.ParentItem]; !ok {
			return nil, E(400, "unknown_bom_parent", "BOM 父件不存在："+b.ParentItem)
		}
		if _, ok := items[b.ChildItem]; !ok {
			return nil, E(400, "unknown_bom_child", "BOM 子件不存在："+b.ChildItem)
		}
		if b.QtyPer <= 0 {
			return nil, E(400, "invalid_bom_quantity", "BOM 用量必须为正："+b.ParentItem+"→"+b.ChildItem)
		}
		adj[b.ParentItem] = append(adj[b.ParentItem], b.ChildItem)
		indeg[b.ChildItem]++
	}
	queue := []string{}
	for _, it := range d.Items {
		if indeg[it.ItemID] == 0 {
			queue = append(queue, it.ItemID)
		}
	}
	sort.Strings(queue)
	order := make([]string, 0, len(d.Items))
	for len(queue) > 0 {
		id := queue[0]
		queue = queue[1:]
		order = append(order, id)
		children := append([]string(nil), adj[id]...)
		sort.Strings(children)
		for _, ch := range children {
			indeg[ch]--
			if indeg[ch] == 0 {
				queue = append(queue, ch)
				sort.Strings(queue)
			}
		}
	}
	if len(order) != len(d.Items) {
		return nil, E(400, "bom_cycle", "BOM 存在环，无法展开净需求")
	}
	for _, o := range d.Orders {
		if _, ok := items[o.ItemID]; !ok {
			return nil, E(400, "unknown_order_item", "订单 "+o.OrderID+" 引用了未知物料 "+o.ItemID)
		}
	}
	gross := map[string]int{}
	uplift := d.Assumptions.DemandUpliftPct / 100.0
	for _, o := range d.Orders {
		q := o.Qty
		if uplift != 0 {
			q = int(math.Ceil(float64(o.Qty)*(1+uplift) - 1e-9))
		}
		gross[o.ItemID] += q
	}
	depth := map[string]int{}
	for _, o := range d.Orders {
		if _, ok := depth[o.ItemID]; !ok {
			depth[o.ItemID] = 0
		}
	}
	for _, id := range order {
		for _, ch := range adj[id] {
			if _, ok := depth[ch]; !ok {
				depth[ch] = depth[id] + 1
			}
		}
	}
	rows := []WSMRPRow{}
	warnings := []string{}
	for _, id := range order {
		it, ok := items[id]
		if !ok {
			continue
		}
		g := gross[id]
		if g == 0 && it.SafetyStock == 0 && it.OnHand == 0 {
			continue
		}
		onTime, late := 0, 0
		otPO, ltPO := []string{}, []string{}
		for _, po := range d.OpenPOs {
			if po.ItemID != id {
				continue
			}
			q := po.Qty - po.ReceivedQty
			if q <= 0 {
				continue
			}
			pt, e := parseLooseDate(po.PromisedAt, d.Timezone)
			if e != nil {
				warnings = append(warnings, "采购行 "+po.LineID+" 到货时间无法解析，未计入按期供给")
				continue
			}
			if pt.After(needAt) {
				late += q
				ltPO = append(ltPO, fmt.Sprintf("%s(%s)", po.LineID, po.PromisedAt))
			} else {
				onTime += q
				otPO = append(otPO, po.LineID)
			}
		}
		net := g + it.SafetyStock - it.OnHand - onTime
		if net < 0 {
			net = 0
		}
		row := WSMRPRow{ItemID: id, Name: it.Name, Kind: it.Kind, Depth: depth[id], GrossReq: g, OnHand: it.OnHand, SafetyStock: it.SafetyStock, OnTimeSupply: onTime, LateSupply: late, NetNeed: net, OnTimePOs: otPO, LatePOs: ltPO, BOMChildren: len(adj[id])}
		if it.Kind == "make" {
			row.PlannedMake = net
			for _, b := range children[id] {
				gross[b.ChildItem] += net * b.QtyPer
			}
			row.Formula = fmt.Sprintf("%d + %d − %d − %d = %d → 计划制造 %d，按 BOM 展开", g, it.SafetyStock, it.OnHand, onTime, net, net)
		} else {
			row.SuggestedBuy = net
			row.Formula = fmt.Sprintf("%d + %d − %d − %d = %d → 建议采购 %d", g, it.SafetyStock, it.OnHand, onTime, net, net)
		}
		rows = append(rows, row)
	}
	return &WSMRPResult{AsOfDate: d.AsOfDate, NeedAt: needAt.Format(time.RFC3339), NeedAtSource: src, Rows: rows, Warnings: warnings, Note: "计划净需求，不是实际缺货或采购承诺；共享备料时点由用户确认。安全库存作为计划目标，不是硬冻结。"}, nil
}

var _ = strings.TrimSpace
