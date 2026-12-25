package linepilot

import (
	"math"
	"testing"
)

func r2AcceptanceData() *WorkspaceData {
	qty := []int{8, 12, 10, 11, 7, 13, 9, 12, 11, 12, 10, 12, 8, 10}
	d := &WorkspaceData{Schema: 1, Timezone: "Asia/Shanghai", AsOfDate: "2027-03-15", Currency: "CNY", QuantityUnit: "件"}
	for i, q := range qty {
		d.SalesHistory = append(d.SalesHistory, SalesRecord{Date: "2027-03-" + pad2(i+1), StoreID: "南区01", SKU: "K-17", Qty: q, SoldOut: i == 4})
	}
	d.Inventory = []InventoryRec{{StoreID: "南区01", SKU: "K-17", OnHand: 30, Reserved: 6, SafetyStock: 4, LeadTimeDays: 2, ReviewDays: 1, PackMultiple: 10, UnitCost: 5}}
	d.Inbound = []InboundRecord{{ID: "PO-X1", StoreID: "南区01", SKU: "K-17", QtyOpen: 10, PromisedDate: "2027-03-16", Status: "已确认"}}
	d.Assumptions = Assumptions{DueTimeOfDay: "16:00", LostSales: true}
	return d
}

func pad2(n int) string {
	if n < 10 {
		return "0" + string(rune('0'+n))
	}
	return string(rune('0'+n/10)) + string(rune('0'+n%10))
}

func TestForecastAndReplenishAcceptance(t *testing.T) {
	d := r2AcceptanceData()
	fr, err := ForecastSales(d, map[string]any{"method": "moving_average", "window": 7, "horizon_days": 3})
	if err != nil {
		t.Fatal(err)
	}
	if len(fr.Series) != 1 {
		t.Fatalf("series=%d", len(fr.Series))
	}
	s := fr.Series[0]
	if math.Abs(s.AverageDaily-10.7142857) > 0.0001 {
		t.Fatalf("average=%v", s.AverageDaily)
	}
	if s.TotalRaw < 32.14 || s.TotalRaw > 32.15 || s.TotalRounded != 33 {
		t.Fatalf("forecast raw=%v rounded=%d", s.TotalRaw, s.TotalRounded)
	}
	if s.HistorySoldOut != 1 {
		t.Fatalf("soldout=%d", s.HistorySoldOut)
	}
	if len(s.Warnings) == 0 {
		t.Fatal("expected soldout warning")
	}
	rr, err := ReplenishSales(d, map[string]any{"method": "moving_average", "window": 7})
	if err != nil {
		t.Fatal(err)
	}
	row := rr.Rows[0]
	if row.ForecastRounded != 33 || row.Available != 24 || row.InboundOnTime != 10 || row.NetNeed != 3 || row.SuggestedUnits != 10 || row.PurchaseCost != 50 || row.InboundLate != 0 {
		t.Fatalf("base row mismatch: %+v", row)
	}
	// Branch A: one inbound delayed by 3 days (from 3/16 to 3/19)
	a := r2AcceptanceData()
	a.Inbound[0].PromisedDate = "2027-03-19"
	ra, _ := ReplenishSales(a, map[string]any{"method": "moving_average", "window": 7})
	if ra.Rows[0].InboundOnTime != 0 || ra.Rows[0].InboundLate != 10 || ra.Rows[0].NetNeed != 13 || ra.Rows[0].SuggestedUnits != 20 || ra.Rows[0].PurchaseCost != 100 {
		t.Fatalf("branch A mismatch: %+v", ra.Rows[0])
	}
	// Branch B: delayed + demand uplift 30% + budget 100
	b := r2AcceptanceData()
	b.Inbound[0].PromisedDate = "2027-03-19"
	b.Assumptions.DemandUpliftPct = 30
	budget := 100.0
	b.Assumptions.BudgetLimit = &budget
	rb, _ := ReplenishSales(b, map[string]any{"method": "moving_average", "window": 7})
	rb0 := rb.Rows[0]
	if rb0.ForecastRounded != 42 || rb0.NetNeed != 22 || rb0.SuggestedUnits != 30 || rb0.PurchaseCost != 150 || !rb0.BudgetLimited || rb0.BudgetAffordable != 20 || rb0.BudgetAppliedUnits != 20 || rb0.BudgetShortfall != 2 {
		t.Fatalf("branch B mismatch: %+v", rb0)
	}
}

func TestWorkspaceMaterialPlanExpectations(t *testing.T) {
	d := demoFactoryData()
	mp, err := WorkspaceMaterialPlan(d)
	if err != nil {
		t.Fatal(err)
	}
	rows := map[string]WSMRPRow{}
	for _, r := range mp.Rows {
		rows[r.ItemID] = r
	}
	if rows["IC"].GrossReq != 44 || rows["IC"].OnHand != 20 || rows["IC"].SafetyStock != 4 || rows["IC"].OnTimeSupply != 12 || rows["IC"].NetNeed != 16 || rows["IC"].SuggestedBuy != 16 {
		t.Fatalf("base IC mismatch: %+v", rows["IC"])
	}
	if rows["CTRL-A"].GrossReq != 10 || rows["CTRL-B"].GrossReq != 8 || rows["MOD"].GrossReq != 26 || rows["MOD"].NetNeed != 22 {
		t.Fatalf("top/mid mismatch: %+v %+v %+v", rows["CTRL-A"], rows["CTRL-B"], rows["MOD"])
	}
	d2 := demoFactoryData()
	d2.OpenPOs[0].PromisedAt = "2027-03-03T09:00:00+08:00"
	mp2, _ := WorkspaceMaterialPlan(d2)
	for _, r := range mp2.Rows {
		if r.ItemID == "IC" {
			if r.OnTimeSupply != 0 || r.LateSupply != 12 || r.NetNeed != 28 || r.SuggestedBuy != 28 {
				t.Fatalf("delayed IC mismatch: %+v", r)
			}
		}
	}
}

func TestImpactGraphCandidates(t *testing.T) {
	g, err := ImpactGraphFor(demoFactoryData(), "IC", "upstream", 8)
	if err != nil {
		t.Fatal(err)
	}
	if len(g.OrderIDs) != 2 || g.OrderIDs[0] != "DEMO-A" || g.OrderIDs[1] != "DEMO-B" {
		t.Fatalf("order ids=%v", g.OrderIDs)
	}
	if g.MaxDepth != 3 {
		t.Fatalf("max depth=%d", g.MaxDepth)
	}
	if _, err := ImpactGraphFor(demoFactoryData(), "NOPE", "upstream", 8); err == nil {
		t.Fatal("expected 404-style error for missing item")
	}
}
