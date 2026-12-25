package linepilot

import "fmt"

// loadDemoWorkspaceData is called only by an explicit "体验示例" action. It is
// synthetic sample data, never mixed into a blank workspace or an import.
func loadDemoWorkspaceData(template string) (*WorkspaceData, error) {
	switch template {
	case "demo_sales":
		return demoSalesData(), nil
	case "demo_factory", "demo_manufacturing":
		return demoFactoryData(), nil
	default:
		return nil, E(400, "unknown_template", "未知示例模板："+template)
	}
}

func demoSalesData() *WorkspaceData {
	d := &WorkspaceData{Schema: 1, Timezone: "Asia/Shanghai", AsOfDate: "2027-03-15", Currency: "CNY", QuantityUnit: "件"}
	d.Assumptions = Assumptions{DueTimeOfDay: "16:00", LostSales: true}
	for i := 0; i < 28; i++ {
		day := fmt.Sprintf("2027-02-%02d", 15+i)
		if i >= 14 {
			day = fmt.Sprintf("2027-03-%02d", i-13)
		}
		q1 := 9 + (i*3+1)%5
		q2 := 5 + (i*2+3)%4
		d.SalesHistory = append(d.SalesHistory,
			SalesRecord{Date: day, StoreID: "S-DEMO-01", SKU: "DEMO-001", Qty: q1, SoldOut: i == 10},
			SalesRecord{Date: day, StoreID: "S-DEMO-01", SKU: "DEMO-002", Qty: q2, SoldOut: false},
		)
	}
	d.Inventory = []InventoryRec{
		{StoreID: "S-DEMO-01", SKU: "DEMO-001", OnHand: 42, Reserved: 8, SafetyStock: 5, LeadTimeDays: 2, ReviewDays: 1, PackMultiple: 10, UnitCost: 8},
		{StoreID: "S-DEMO-01", SKU: "DEMO-002", OnHand: 18, Reserved: 2, SafetyStock: 3, LeadTimeDays: 3, ReviewDays: 1, PackMultiple: 6, UnitCost: 6},
	}
	d.Inbound = []InboundRecord{
		{ID: "PO-DEMO-01", StoreID: "S-DEMO-01", SKU: "DEMO-001", QtyOpen: 20, PromisedDate: "2027-03-16", Status: "已确认"},
		{ID: "PO-DEMO-02", StoreID: "S-DEMO-01", SKU: "DEMO-002", QtyOpen: 12, PromisedDate: "2027-03-19", Status: "已确认"},
	}
	return d
}

func demoFactoryData() *WorkspaceData {
	d := &WorkspaceData{Schema: 1, Timezone: "Asia/Shanghai", AsOfDate: "2027-03-01", SnapshotAt: "2027-03-01T08:00:00+08:00", Currency: "CNY", QuantityUnit: "件"}
	d.Assumptions = Assumptions{DueTimeOfDay: "16:00", SharedMaterialReadyAt: "2027-03-02T08:00:00+08:00", LostSales: true}
	d.Items = []MasterItem{
		{ItemID: "CTRL-A", Name: "标准控制器", Kind: "make", UOM: "台"},
		{ItemID: "CTRL-B", Name: "双通道控制器", Kind: "make", UOM: "台"},
		{ItemID: "MOD", Name: "控制模组", Kind: "make", UOM: "件", OnHand: 4},
		{ItemID: "IC", Name: "主控芯片", Kind: "buy", UOM: "件", OnHand: 20, SafetyStock: 4, LeadTimeDays: 1, MinOrderQty: 12, PackMultiple: 1, UnitCost: 5},
		{ItemID: "PCB", Name: "电路板", Kind: "buy", UOM: "件", OnHand: 22},
		{ItemID: "SHELL-A", Name: "标准外壳", Kind: "buy", UOM: "件", OnHand: 10},
		{ItemID: "SHELL-B", Name: "双通道外壳", Kind: "buy", UOM: "件", OnHand: 8},
	}
	d.BOM = []BOMLink{{ParentItem: "CTRL-A", ChildItem: "MOD", QtyPer: 1, Revision: "R1"}, {ParentItem: "CTRL-A", ChildItem: "SHELL-A", QtyPer: 1, Revision: "R1"}, {ParentItem: "CTRL-B", ChildItem: "MOD", QtyPer: 2, Revision: "R1"}, {ParentItem: "CTRL-B", ChildItem: "SHELL-B", QtyPer: 1, Revision: "R1"}, {ParentItem: "MOD", ChildItem: "IC", QtyPer: 2, Revision: "R1"}, {ParentItem: "MOD", ChildItem: "PCB", QtyPer: 1, Revision: "R1"}}
	d.Orders = []WorkDemand{{OrderID: "DEMO-A", ItemID: "CTRL-A", Qty: 10, DueAt: "2027-03-04T16:00:00+08:00", PriorityWeight: 2}, {OrderID: "DEMO-B", ItemID: "CTRL-B", Qty: 8, DueAt: "2027-03-05T16:00:00+08:00", PriorityWeight: 1}}
	d.OpenPOs = []OpenPOEntry{{LineID: "PO-DEMO-IC-01", ItemID: "IC", Qty: 12, ReceivedQty: 0, PromisedAt: "2027-03-01T09:00:00+08:00"}}
	d.Machines = []MachineDef{{ID: "MOD-01", Name: "模组装配台 A", WorkCenterID: "WC-MODULE", SpeedPct: 100}, {ID: "ASSY-01", Name: "整机装配线 A", WorkCenterID: "WC-ASSY", SpeedPct: 100}, {ID: "ASSY-02", Name: "整机装配线 B（快线）", WorkCenterID: "WC-ASSY", SpeedPct: 125}, {ID: "TEST-01", Name: "系统测试台 A（瓶颈）", WorkCenterID: "WC-TEST", SpeedPct: 100}, {ID: "PACK-01", Name: "包装工位 A", WorkCenterID: "WC-PACK", SpeedPct: 100}}
	d.Shifts = []ShiftDef{{ID: "S1", Name: "早班 08:00–12:00", StartMin: 480, EndMin: 720, Weekdays: 31}, {ID: "S2", Name: "午班 13:00–17:00", StartMin: 780, EndMin: 1020, Weekdays: 31}}
	d.Routes = []RouteOp{
		{ItemID: "MOD", Seq: 10, Name: "模组装配", WorkCenterID: "WC-MODULE", SetupMin: 15, RunMinPerUnit: 2, Revision: "R1"},
		{ItemID: "MOD", Seq: 20, Name: "模组测试", WorkCenterID: "WC-TEST", SetupMin: 10, RunMinPerUnit: 3, Revision: "R1"},
		{ItemID: "CTRL-A", Seq: 10, Name: "整机装配", WorkCenterID: "WC-ASSY", SetupMin: 20, RunMinPerUnit: 4, Revision: "R1"},
		{ItemID: "CTRL-A", Seq: 20, Name: "系统测试", WorkCenterID: "WC-TEST", SetupMin: 15, RunMinPerUnit: 5, Revision: "R1"},
		{ItemID: "CTRL-A", Seq: 30, Name: "包装", WorkCenterID: "WC-PACK", SetupMin: 5, RunMinPerUnit: 1, Revision: "R1"},
		{ItemID: "CTRL-B", Seq: 10, Name: "整机装配", WorkCenterID: "WC-ASSY", SetupMin: 25, RunMinPerUnit: 6, Revision: "R1"},
		{ItemID: "CTRL-B", Seq: 20, Name: "系统测试", WorkCenterID: "WC-TEST", SetupMin: 20, RunMinPerUnit: 8, Revision: "R1"},
		{ItemID: "CTRL-B", Seq: 30, Name: "包装", WorkCenterID: "WC-PACK", SetupMin: 5, RunMinPerUnit: 2, Revision: "R1"},
	}
	return d
}
