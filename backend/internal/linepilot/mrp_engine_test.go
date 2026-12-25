package linepilot

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func acceptanceModel(t *testing.T) MRPModel {
	t.Helper()
	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}
	parse := func(s string) time.Time {
		v, err := time.Parse(time.RFC3339, s)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	items := map[string]MRPItem{
		"CTRL-A":  {ID: "CTRL-A", Name: "标准控制器", Kind: "make", UOM: "件", MinOrderQty: 1, PackMultiple: 1},
		"CTRL-B":  {ID: "CTRL-B", Name: "双通道控制器", Kind: "make", UOM: "件", MinOrderQty: 1, PackMultiple: 1},
		"MOD":     {ID: "MOD", Name: "控制模组", Kind: "make", UOM: "件", MinOrderQty: 1, PackMultiple: 1},
		"IC":      {ID: "IC", Name: "主控芯片", Kind: "buy", UOM: "件", SafetyStock: 4, MinOrderQty: 1, PackMultiple: 1},
		"PCB":     {ID: "PCB", Name: "电路板", Kind: "buy", UOM: "件", MinOrderQty: 1, PackMultiple: 1},
		"SHELL-A": {ID: "SHELL-A", Name: "标准外壳", Kind: "buy", UOM: "件", MinOrderQty: 1, PackMultiple: 1},
		"SHELL-B": {ID: "SHELL-B", Name: "双通道外壳", Kind: "buy", UOM: "件", MinOrderQty: 1, PackMultiple: 1},
	}
	model := MRPModel{
		Now: parse("2027-03-01T08:00:00+08:00"), Loc: loc, WorkdayMask: 31,
		Items: items,
		BOM: map[string][]MRPBOMLine{
			"CTRL-A": {{ChildItem: "MOD", QtyPer: 1, Revision: "R1"}, {ChildItem: "SHELL-A", QtyPer: 1, Revision: "R1"}},
			"CTRL-B": {{ChildItem: "MOD", QtyPer: 2, Revision: "R1"}, {ChildItem: "SHELL-B", QtyPer: 1, Revision: "R1"}},
			"MOD":    {{ChildItem: "IC", QtyPer: 2, Revision: "R1"}, {ChildItem: "PCB", QtyPer: 1, Revision: "R1"}},
		},
		Demands: map[string][]MRPDemand{
			"CTRL-A": {{Qty: 10, NeedAt: parse("2027-03-02T08:00:00+08:00"), SourceType: "order", SourceID: "SO-101", Label: "SO-101"}},
			"CTRL-B": {{Qty: 8, NeedAt: parse("2027-03-02T08:00:00+08:00"), SourceType: "order", SourceID: "SO-102", Label: "SO-102"}},
		},
		Supplies: map[string][]MRPSupply{
			"IC": {{Qty: 12, AvailableAt: parse("2027-03-01T09:00:00+08:00"), SourceType: "po", SourceID: "PO-301-1", Label: "PO-301-1"}},
		},
		Stock:      map[string]int{"MOD": 4, "IC": 20, "PCB": 22, "SHELL-A": 10, "SHELL-B": 8},
		Reserved:   map[string]int{},
		Quarantine: map[string]int{},
	}
	return model
}

type mrpTotals struct {
	Gross                int
	OpenIn               int
	MissingForProduction int
	NetPlan              int
	Safety               int
}

func totalsByItem(rows []MRPRow) map[string]mrpTotals {
	out := map[string]mrpTotals{}
	for _, r := range rows {
		v := out[r.ItemID]
		v.Gross += r.GrossReq
		v.OpenIn += r.InboundQty + r.ReleasedSupply
		v.MissingForProduction += r.Shortage
		v.NetPlan += r.PlannedReceipt
		if r.SafetyStock > v.Safety {
			v.Safety = r.SafetyStock
		}
		out[r.ItemID] = v
	}
	return out
}

func TestMRPManualAcceptance(t *testing.T) {
	res, err := RunMRP(acceptanceModel(t))
	if err != nil {
		t.Fatal(err)
	}
	got := totalsByItem(res.Rows)
	expected := map[string]mrpTotals{
		"CTRL-A":  {Gross: 10, MissingForProduction: 10, NetPlan: 10},
		"CTRL-B":  {Gross: 8, MissingForProduction: 8, NetPlan: 8},
		"MOD":     {Gross: 26, MissingForProduction: 22, NetPlan: 22},
		"IC":      {Gross: 44, OpenIn: 12, MissingForProduction: 12, NetPlan: 16, Safety: 4},
		"PCB":     {Gross: 22},
		"SHELL-A": {Gross: 10},
		"SHELL-B": {Gross: 8},
	}
	for id, want := range expected {
		if got[id] != want {
			t.Errorf("%s: got %+v want %+v", id, got[id], want)
		}
	}
	// Compare against the generated independent reference fixture in a separate
	// test-only layer, never imported by the engine.
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "fixtures", "acceptance", "manual_expected.json"))
	if err != nil {
		t.Fatal(err)
	}
	var ref struct {
		MRP map[string]struct {
			Gross   int `json:"gross"`
			OpenIn  int `json:"open_in"`
			Missing int `json:"missing_for_production"`
			NetPlan int `json:"net_plan"`
		} `json:"mrp"`
	}
	if err := json.Unmarshal(raw, &ref); err != nil {
		t.Fatal(err)
	}
	for id, want := range ref.MRP {
		g := got[id]
		if g.Gross != want.Gross || g.OpenIn != want.OpenIn || g.MissingForProduction != want.Missing || g.NetPlan != want.NetPlan {
			t.Errorf("fixture %s mismatch: engine %+v vs fixture %+v", id, g, want)
		}
	}
}

func TestMRPIncomingDelayKeepsLateSupply(t *testing.T) {
	m := acceptanceModel(t)
	m.Supplies["IC"][0].AvailableAt, _ = time.Parse(time.RFC3339, "2027-03-03T09:00:00+08:00")
	res, err := RunMRP(m)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range res.Rows {
		if r.ItemID == "IC" && r.BucketAt == "2027-03-02T00:00:00Z" {
			if r.GrossReq != 44 || r.InboundQty != 0 || r.Shortage != 24 || r.NetReq != 28 || r.PlannedReceipt != 28 || r.ProjectedBalance != 4 {
				t.Fatalf("delayed IC demand row = %+v", r)
			}
		}
	}
	foundFuture := false
	for _, r := range res.Rows {
		if r.ItemID == "IC" && r.InboundQty == 12 && r.GrossReq == 0 && r.ProjectedBalance == 16 {
			foundFuture = true
		}
	}
	if !foundFuture {
		t.Fatal("late confirmation must stay visible as future projected surplus 16")
	}
}

func TestMRPReceiptAndQuarantineStates(t *testing.T) {
	// 8 of 12 received and released; 4 still due on time.
	m := acceptanceModel(t)
	m.Stock["IC"] = 28
	m.Supplies["IC"][0].Qty = 4
	res, _ := RunMRP(m)
	if g := totalsByItem(res.Rows)["IC"]; g.NetPlan != 16 || g.MissingForProduction != 12 || g.OpenIn != 4 {
		t.Fatalf("released 8: %+v", g)
	}
	// 8 received into quarantine only: physically not usable and removed from incoming.
	m = acceptanceModel(t)
	m.Supplies["IC"][0].Qty = 4
	m.Quarantine["IC"] = 8
	res, _ = RunMRP(m)
	if g := totalsByItem(res.Rows)["IC"]; g.NetPlan != 24 || g.OpenIn != 4 {
		t.Fatalf("quarantine-only: %+v", g)
	}
	// 4 delayed beyond demand after the 8 released; then a new confirmed 16 on-time.
	m = acceptanceModel(t)
	m.Stock["IC"] = 28
	m.Supplies["IC"][0].AvailableAt, _ = time.Parse(time.RFC3339, "2027-03-03T09:00:00+08:00")
	res, _ = RunMRP(m)
	for _, r := range res.Rows {
		if r.ItemID == "IC" && r.GrossReq == 44 && r.NetReq != 20 {
			t.Fatalf("4 delayed: %+v", r)
		}
	}
	m.Supplies["IC"] = append(m.Supplies["IC"], MRPSupply{Qty: 16, AvailableAt: m.Now.Add(3 * time.Hour), SourceType: "po", SourceID: "PO-NEW", Label: "new"})
	res, _ = RunMRP(m)
	for _, r := range res.Rows {
		if r.ItemID == "IC" && r.GrossReq == 44 && r.NetReq != 4 {
			t.Fatalf("new 16 on-time: %+v", r)
		}
	}
}

func TestMRPChangedDemandAndLots(t *testing.T) {
	m := acceptanceModel(t)
	m.Demands["CTRL-B"][0].Qty = 9
	res, err := RunMRP(m)
	if err != nil {
		t.Fatal(err)
	}
	got := totalsByItem(res.Rows)
	if got["MOD"].Gross != 28 || got["MOD"].NetPlan != 24 {
		t.Fatalf("MOD after B=9: %+v", got["MOD"])
	}
	if got["IC"].Gross != 48 || got["IC"].NetPlan != 20 {
		t.Fatalf("IC after B=9: %+v", got["IC"])
	}
	if got["PCB"].Gross != 24 || got["PCB"].NetPlan != 2 {
		t.Fatalf("PCB after B=9: %+v", got["PCB"])
	}
	if got["SHELL-B"].Gross != 9 || got["SHELL-B"].NetPlan != 1 {
		t.Fatalf("SHELL-B after B=9: %+v", got["SHELL-B"])
	}
}

func TestMRPBOMCycle(t *testing.T) {
	m := acceptanceModel(t)
	m.BOM["IC"] = []MRPBOMLine{{ChildItem: "MOD", QtyPer: 1, Revision: "R1"}}
	if _, err := RunMRP(m); err == nil {
		t.Fatal("BOM cycle must fail, not produce an optimistic plan")
	}
}

func TestLotSizeRules(t *testing.T) {
	cases := []struct{ need, moq, pack, want int }{
		{0, 10, 2, 0}, {1, 10, 2, 10}, {11, 10, 2, 12}, {16, 10, 1, 16}, {28, 10, 5, 30},
	}
	for _, c := range cases {
		if got := lotSize(c.need, c.moq, c.pack); got != c.want {
			t.Errorf("lotSize(%d,%d,%d)=%d want %d", c.need, c.moq, c.pack, got, c.want)
		}
	}
}
