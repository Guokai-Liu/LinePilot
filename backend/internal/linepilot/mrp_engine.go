package linepilot

import (
	"fmt"
	"sort"
	"time"
)

type MRPModel struct {
	Now         time.Time
	Loc         *time.Location
	WorkdayMask int
	Items       map[string]MRPItem
	BOM         map[string][]MRPBOMLine
	Demands     map[string][]MRPDemand
	Supplies    map[string][]MRPSupply
	Stock       map[string]int // usable non-frozen available, including reserved
	Reserved    map[string]int // active non-frozen reservations
	Quarantine  map[string]int
}

type MRPItem struct {
	ID           string
	Name         string
	Kind         string
	UOM          string
	SafetyStock  int
	LeadTimeDays int
	MinOrderQty  int
	PackMultiple int
}

type MRPBOMLine struct {
	ChildItem string
	QtyPer    int
	Revision  string
}

type MRPDemand struct {
	Qty        int
	NeedAt     time.Time
	SourceType string
	SourceID   string
	Label      string
}

type MRPSupply struct {
	Qty         int
	AvailableAt time.Time
	SourceType  string // "po" or "work_order"
	SourceID    string
	Label       string
}

type MRPEngineResult struct {
	Rows        []MRPRow
	Suggestions []ReplenishmentSuggestion
	TopoOrder   []string
}

type mrpClosure struct {
	m       MRPModel
	demands map[string][]MRPDemand
	res     *MRPEngineResult
}

func (c *mrpClosure) explode(parent MRPItem, effectiveRelease time.Time, qty int) {
	if parent.Kind != "make" {
		return
	}
	lines := append([]MRPBOMLine(nil), c.m.BOM[parent.ID]...)
	sort.SliceStable(lines, func(i, j int) bool { return lines[i].ChildItem < lines[j].ChildItem })
	for _, bl := range lines {
		c.demands[bl.ChildItem] = append(c.demands[bl.ChildItem], MRPDemand{
			Qty: qty * bl.QtyPer, NeedAt: effectiveRelease, SourceType: "planned_make",
			SourceID: "PLAN:" + parent.ID + "@" + effectiveRelease.UTC().Format(time.RFC3339),
			Label:    fmt.Sprintf("建议制造 %s %d 件，按 BOM %s × %d 展开", parent.ID, qty, bl.Revision, bl.QtyPer),
		})
	}
}

// RunMRP is a pure material requirements planning pass. It uses exact
// requirement timestamps, netting only receipts promised on or before the
// requirement time, and keeps safety stock as an item-level target (not tied to
// an individual order). Planned production explodes to its children at release
// date = need date minus lead time in working days. If that release date is in
// the past the suggestion is flagged expedite and child demand is pulled to now.
// Planned purchase receipts never explode.
func RunMRP(m MRPModel) (*MRPEngineResult, error) {
	if m.Now.IsZero() {
		return nil, fmt.Errorf("MRP model has no snapshot time")
	}
	if m.Loc == nil {
		m.Loc = time.UTC
	}
	order, err := mrpTopoOrder(m.Items, m.BOM)
	if err != nil {
		return nil, err
	}
	demands := make(map[string][]MRPDemand, len(m.Items))
	for item, list := range m.Demands {
		demands[item] = append([]MRPDemand(nil), list...)
	}
	res := &MRPEngineResult{TopoOrder: order}
	c := &mrpClosure{m: m, demands: demands, res: res}

	for _, itemID := range order {
		item, ok := m.Items[itemID]
		if !ok {
			return nil, fmt.Errorf("MRP references unknown item %s", itemID)
		}
		ds := demands[itemID]
		available := m.Stock[itemID] - m.Reserved[itemID]
		if len(ds) == 0 {
			// A safety-only target is enforced once; it never repeats per order.
			if item.SafetyStock > 0 && available < item.SafetyStock {
				if item.Kind == "make" && len(m.BOM[itemID]) == 0 {
					return nil, fmt.Errorf("自制物料 %s 没有启用的 BOM；请先配置 BOM 再运行 MRP", itemID)
				}
				need := item.SafetyStock - available
				qty := lotSize(need, item.MinOrderQty, item.PackMultiple)
				now := m.Now.UTC()
				rel := subtractWorkingDaysOrDays(now, item.LeadTimeDays, m.Loc, m.WorkdayMask)
				row := MRPRow{ItemID: itemID, ItemName: item.Name, UOM: item.UOM, BucketAt: now.Format(time.RFC3339),
					SafetyStock: item.SafetyStock, OnHand: m.Stock[itemID], Reserved: m.Reserved[itemID], Quarantine: m.Quarantine[itemID],
					NetReq: need, PlannedReceipt: qty, ProjectedBalance: available + qty,
					Expedite: rel.Before(m.Now), Sources: []DemandSource{}, Supplies: []SupplySource{}}
				row.PlannedReleaseAt = rel.UTC().Format(time.RFC3339)
				res.Rows = append(res.Rows, row)
				res.Suggestions = append(res.Suggestions, ReplenishmentSuggestion{ItemID: itemID, ItemName: item.Name, Kind: item.Kind, Qty: qty,
					NeedAt: now.Format(time.RFC3339), ReleaseAt: rel.UTC().Format(time.RFC3339), Expedite: rel.Before(m.Now), Status: "open",
					Reason: fmt.Sprintf("安全库存目标 %d，当前可用 %d", item.SafetyStock, available)})
				if item.Kind == "make" {
					c.explode(item, maxTime(rel, m.Now), qty)
				}
			}
			continue
		}
		sort.SliceStable(ds, func(i, j int) bool { return ds[i].NeedAt.Before(ds[j].NeedAt) })
		type bucket struct {
			at  time.Time
			qty int
			src []DemandSource
		}
		buckets := []bucket{}
		for _, d := range ds {
			if d.Qty <= 0 {
				continue
			}
			at := d.NeedAt.UTC()
			src := DemandSource{SourceType: d.SourceType, SourceID: d.SourceID, Label: d.Label, ItemID: itemID, Qty: d.Qty, Time: at.Format(time.RFC3339)}
			if len(buckets) > 0 && buckets[len(buckets)-1].at.Equal(at) {
				buckets[len(buckets)-1].qty += d.Qty
				buckets[len(buckets)-1].src = append(buckets[len(buckets)-1].src, src)
			} else {
				buckets = append(buckets, bucket{at: at, qty: d.Qty, src: []DemandSource{src}})
			}
		}
		if len(buckets) == 0 {
			continue
		}
		supplies := append([]MRPSupply(nil), m.Supplies[itemID]...)
		sort.SliceStable(supplies, func(i, j int) bool {
			if supplies[i].AvailableAt.Equal(supplies[j].AvailableAt) {
				return supplies[i].SourceID < supplies[j].SourceID
			}
			return supplies[i].AvailableAt.Before(supplies[j].AvailableAt)
		})
		si := 0
		balance := available
		for bi, b := range buckets {
			row := MRPRow{ItemID: itemID, ItemName: item.Name, UOM: item.UOM, BucketAt: b.at.Format(time.RFC3339),
				GrossReq: b.qty, SafetyStock: item.SafetyStock, OnHand: m.Stock[itemID], Reserved: m.Reserved[itemID],
				Quarantine: m.Quarantine[itemID], Sources: append([]DemandSource(nil), b.src...), Supplies: []SupplySource{}}
			if bi > 0 {
				row.OnHand, row.Reserved, row.Quarantine = 0, 0, 0
			}
			for si < len(supplies) && !supplies[si].AvailableAt.After(b.at) {
				sp := supplies[si]
				if sp.Qty > 0 {
					balance += sp.Qty
					if sp.SourceType == "po" {
						row.InboundQty += sp.Qty
					} else {
						row.ReleasedSupply += sp.Qty
					}
					row.Supplies = append(row.Supplies, SupplySource{SourceType: sp.SourceType, SourceID: sp.SourceID, Label: sp.Label, Qty: sp.Qty, Time: sp.AvailableAt.UTC().Format(time.RFC3339)})
				}
				si++
			}
			row.Shortage = maxInt(0, b.qty-balance)
			netNeed := b.qty + item.SafetyStock - balance
			if netNeed < 0 {
				netNeed = 0
			}
			row.NetReq = netNeed
			if netNeed > 0 {
				if item.Kind == "make" && len(m.BOM[itemID]) == 0 {
					return nil, fmt.Errorf("自制物料 %s 没有启用的 BOM；请先配置 BOM 再运行 MRP", itemID)
				}
				qty := lotSize(netNeed, item.MinOrderQty, item.PackMultiple)
				row.PlannedReceipt = qty
				rel := subtractWorkingDaysOrDays(b.at, item.LeadTimeDays, m.Loc, m.WorkdayMask)
				row.PlannedReleaseAt = rel.UTC().Format(time.RFC3339)
				row.Expedite = rel.Before(m.Now)
				res.Suggestions = append(res.Suggestions, ReplenishmentSuggestion{ItemID: itemID, ItemName: item.Name, Kind: item.Kind, Qty: qty,
					NeedAt: b.at.Format(time.RFC3339), ReleaseAt: rel.UTC().Format(time.RFC3339), Expedite: row.Expedite, Status: "open",
					Reason: fmt.Sprintf("毛需求 %d + 安全库存 %d − 可用 %d = 净需求 %d；按 MOQ %d / 包装倍数 %d 取整", b.qty, item.SafetyStock, balance, netNeed, item.MinOrderQty, item.PackMultiple)})
				if item.Kind == "make" {
					effectiveRelease := rel
					if effectiveRelease.Before(m.Now) {
						effectiveRelease = m.Now
					}
					c.explode(item, effectiveRelease, qty)
				}
				balance += qty
			}
			balance -= b.qty
			row.ProjectedBalance = balance
			res.Rows = append(res.Rows, row)
		}
		// Keep late scheduled receipts visible as future projected surplus; they
		// do not net the earlier requirement and do not erase a suggestion.
		for si < len(supplies) {
			sp := supplies[si]
			si++
			if sp.Qty <= 0 {
				continue
			}
			balance += sp.Qty
			row := MRPRow{ItemID: itemID, ItemName: item.Name, UOM: item.UOM, BucketAt: sp.AvailableAt.UTC().Format(time.RFC3339),
				ProjectedBalance: balance, Supplies: []SupplySource{{SourceType: sp.SourceType, SourceID: sp.SourceID, Label: sp.Label, Qty: sp.Qty, Time: sp.AvailableAt.UTC().Format(time.RFC3339)}}, Sources: []DemandSource{}}
			if sp.SourceType == "po" {
				row.InboundQty = sp.Qty
			} else {
				row.ReleasedSupply = sp.Qty
			}
			res.Rows = append(res.Rows, row)
		}
	}
	return res, nil
}

func mrpTopoOrder(items map[string]MRPItem, bom map[string][]MRPBOMLine) ([]string, error) {
	parents := make(map[string]int, len(items))
	children := make(map[string][]string, len(items))
	for id := range items {
		parents[id] = 0
	}
	for parent, lines := range bom {
		if _, ok := items[parent]; !ok {
			return nil, fmt.Errorf("BOM references unknown parent item %s", parent)
		}
		for _, line := range lines {
			if _, ok := items[line.ChildItem]; !ok {
				return nil, fmt.Errorf("BOM of %s references unknown child item %s", parent, line.ChildItem)
			}
			if line.QtyPer <= 0 {
				return nil, fmt.Errorf("BOM of %s has non-positive quantity for %s", parent, line.ChildItem)
			}
			children[parent] = append(children[parent], line.ChildItem)
			parents[line.ChildItem]++
		}
	}
	roots := []string{}
	for id, n := range parents {
		if n == 0 {
			roots = append(roots, id)
		}
	}
	sort.Strings(roots)
	queue := append([]string(nil), roots...)
	order := make([]string, 0, len(items))
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		order = append(order, cur)
		kids := append([]string(nil), children[cur]...)
		sort.Strings(kids)
		for _, k := range kids {
			parents[k]--
			if parents[k] == 0 {
				queue = append(queue, k)
			}
		}
	}
	if len(order) != len(items) {
		return nil, E(422, "bom_cycle", "BOM 存在环，MRP 无法展开；请定位并修复 BOM 版本")
	}
	return order, nil
}

func lotSize(netNeed, minOrderQty, packMultiple int) int {
	if netNeed <= 0 {
		return 0
	}
	if minOrderQty < 1 {
		minOrderQty = 1
	}
	if packMultiple < 1 {
		packMultiple = 1
	}
	q := netNeed
	if q < minOrderQty {
		q = minOrderQty
	}
	if q%packMultiple != 0 {
		q += packMultiple - q%packMultiple
	}
	return q
}

func subtractWorkingDaysOrDays(t time.Time, days int, loc *time.Location, mask int) time.Time {
	if days <= 0 {
		return t
	}
	if mask == 0 {
		return t.AddDate(0, 0, -days)
	}
	return subtractWorkingDays(t, days, loc, mask)
}

func maxTime(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}
