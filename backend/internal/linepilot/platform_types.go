package linepilot

// WorkspaceData is the canonical, JSON-serialisable upload model used by the
// V3+ decision lab. It is intentionally independent from the V1 execution
// ledger: importing, branching or simulating a workspace never writes orders,
// lots, stock or schedules into the V1 execution database.
type WorkspaceData struct {
	Schema       int             `json:"schema"`
	Timezone     string          `json:"timezone"`
	AsOfDate     string          `json:"as_of_date,omitempty"`
	SnapshotAt   string          `json:"snapshot_at,omitempty"`
	Currency     string          `json:"currency,omitempty"`
	QuantityUnit string          `json:"quantity_unit,omitempty"`
	SalesHistory []SalesRecord   `json:"sales_history,omitempty"`
	Inventory    []InventoryRec  `json:"inventory,omitempty"`
	Inbound      []InboundRecord `json:"inbound,omitempty"`
	Items        []MasterItem    `json:"items,omitempty"`
	BOM          []BOMLink       `json:"bom,omitempty"`
	Orders       []WorkDemand    `json:"orders,omitempty"`
	OpenPOs      []OpenPOEntry   `json:"open_pos,omitempty"`
	Routes       []RouteOp       `json:"routes,omitempty"`
	Shifts       []ShiftDef      `json:"shifts,omitempty"`
	Machines     []MachineDef    `json:"machines,omitempty"`
	Downtime     []Downtime      `json:"downtime,omitempty"`
	Documents    []PolicyDoc     `json:"documents,omitempty"`
	Assumptions  Assumptions     `json:"assumptions"`
}

type SalesRecord struct {
	Date    string `json:"date"`
	StoreID string `json:"store_id"`
	SKU     string `json:"sku"`
	Qty     int    `json:"qty"`
	SoldOut bool   `json:"sold_out"`
}

type InventoryRec struct {
	StoreID      string  `json:"store_id"`
	SKU          string  `json:"sku"`
	OnHand       int     `json:"on_hand"`
	Reserved     int     `json:"reserved"`
	SafetyStock  int     `json:"safety_stock"`
	LeadTimeDays int     `json:"lead_time_days"`
	ReviewDays   int     `json:"review_days"`
	PackMultiple int     `json:"pack_multiple"`
	UnitCost     float64 `json:"unit_cost"`
}

type InboundRecord struct {
	ID           string `json:"id"`
	StoreID      string `json:"store_id"`
	SKU          string `json:"sku"`
	QtyOpen      int    `json:"qty_open"`
	PromisedDate string `json:"promised_date"`
	Status       string `json:"status"`
}

type MasterItem struct {
	ItemID       string  `json:"item_id"`
	Name         string  `json:"name"`
	Kind         string  `json:"kind"` // make | buy
	UOM          string  `json:"uom,omitempty"`
	OnHand       int     `json:"on_hand"`
	SafetyStock  int     `json:"safety_stock"`
	UnitCost     float64 `json:"unit_cost,omitempty"`
	LeadTimeDays int     `json:"lead_time_days,omitempty"`
	MinOrderQty  int     `json:"min_order_qty,omitempty"`
	PackMultiple int     `json:"pack_multiple,omitempty"`
}

type BOMLink struct {
	ParentItem string `json:"parent_item"`
	ChildItem  string `json:"child_item"`
	QtyPer     int    `json:"qty_per"`
	Revision   string `json:"revision,omitempty"`
}

type WorkDemand struct {
	OrderID        string `json:"order_id"`
	ItemID         string `json:"item_id"`
	Qty            int    `json:"qty"`
	DueAt          string `json:"due_at"`
	PriorityWeight int    `json:"priority_weight"`
}

type OpenPOEntry struct {
	LineID      string `json:"line_id"`
	ItemID      string `json:"item_id"`
	Qty         int    `json:"qty"`
	ReceivedQty int    `json:"received_qty"`
	PromisedAt  string `json:"promised_at"`
}

type RouteOp struct {
	ItemID        string `json:"item_id"`
	Seq           int    `json:"seq"`
	Name          string `json:"name"`
	WorkCenterID  string `json:"work_center_id"`
	SetupMin      int    `json:"setup_min"`
	RunMinPerUnit int    `json:"run_min_per_unit"`
	Revision      string `json:"revision,omitempty"`
}

type ShiftDef struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	StartMin int    `json:"start_min"`
	EndMin   int    `json:"end_min"`
	Weekdays int    `json:"weekdays"` // bitmask: Mon=1<<0 ... Sun=1<<6
}

type MachineDef struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	WorkCenterID string `json:"work_center_id"`
	SpeedPct     int    `json:"speed_pct"`
}

type Downtime struct {
	MachineID string `json:"machine_id"`
	StartMin  int    `json:"start_min"`
	EndMin    int    `json:"end_min"`
	Reason    string `json:"reason,omitempty"`
}

type PolicyDoc struct {
	ID         string `json:"id"`
	Title      string `json:"title"`
	Version    string `json:"version"`
	Effective  bool   `json:"effective"`
	Body       string `json:"body"`
	SourceFile string `json:"source_file,omitempty"`
	Section    string `json:"section,omitempty"`
	Scope      string `json:"scope,omitempty"`
	LineStart  int    `json:"line_start,omitempty"`
	LineEnd    int    `json:"line_end,omitempty"`
}

type Assumptions struct {
	DemandUpliftPct       float64  `json:"demand_uplift_pct"`
	BudgetLimit           *float64 `json:"budget_limit,omitempty"`
	DueTimeOfDay          string   `json:"due_time_of_day,omitempty"`
	SharedMaterialReadyAt string   `json:"shared_material_ready_at,omitempty"`
	LostSales             bool     `json:"lost_sales"`
	RecordedBy            string   `json:"recorded_by,omitempty"`
}

type Capability struct {
	Key     string   `json:"key"`
	Label   string   `json:"label"`
	Ready   bool     `json:"ready"`
	Missing []string `json:"missing,omitempty"`
	Reason  string   `json:"reason,omitempty"`
	CanRun  bool     `json:"can_run"`
}

type PlatformWorkspace struct {
	ID            string       `json:"id"`
	Name          string       `json:"name"`
	Description   string       `json:"description"`
	Template      string       `json:"template"`
	CreatedAt     string       `json:"created_at"`
	CreatedBy     string       `json:"created_by"`
	Archived      bool         `json:"archived"`
	HeadVersionID string       `json:"head_version_id"`
	SettingsJSON  string       `json:"-"`
	VersionCount  int          `json:"version_count,omitempty"`
	Capabilities  []Capability `json:"capabilities,omitempty"`
	Domain        string       `json:"domain,omitempty"`
}

type VersionSummary struct {
	ID               string          `json:"id"`
	WorkspaceID      string          `json:"workspace_id"`
	ParentID         string          `json:"parent_id"`
	Label            string          `json:"label"`
	Note             string          `json:"note"`
	Kind             string          `json:"kind"`
	Domain           string          `json:"domain"`
	ContentHash      string          `json:"content_hash"`
	ChangeSummary    string          `json:"change_summary"`
	Status           string          `json:"status"`
	CreatedAt        string          `json:"created_at"`
	CreatedBy        string          `json:"created_by"`
	AlgorithmVersion string          `json:"algorithm_version"`
	IsHead           bool            `json:"is_head"`
	Counts           map[string]int  `json:"counts,omitempty"`
	Changes          []VersionChange `json:"changes,omitempty"`
}

type VersionChange struct {
	Scope  string `json:"scope"`
	ID     string `json:"id,omitempty"`
	Field  string `json:"field,omitempty"`
	From   any    `json:"from,omitempty"`
	To     any    `json:"to,omitempty"`
	Change string `json:"change,omitempty"`
}

type PlatformJob struct {
	ID              string `json:"id"`
	WorkspaceID     string `json:"workspace_id"`
	VersionID       string `json:"version_id"`
	Kind            string `json:"kind"`
	ParamsJSON      string `json:"-"`
	State           string `json:"state"`
	Progress        int    `json:"progress"`
	Attempt         int    `json:"attempt"`
	MaxAttempts     int    `json:"max_attempts"`
	Generation      int    `json:"generation"`
	LeaseOwner      string `json:"lease_owner,omitempty"`
	LeaseExpiresAt  string `json:"lease_expires_at,omitempty"`
	ParentJobID     string `json:"parent_job_id,omitempty"`
	CreatedAt       string `json:"created_at"`
	CreatedBy       string `json:"created_by"`
	StartedAt       string `json:"started_at,omitempty"`
	FinishedAt      string `json:"finished_at,omitempty"`
	ErrorCode       string `json:"error_code,omitempty"`
	ErrorMessage    string `json:"error_message,omitempty"`
	ResultHash      string `json:"result_hash,omitempty"`
	CancelRequested bool   `json:"cancel_requested"`
	TimeoutSec      int    `json:"timeout_sec"`
	RequestHash     string `json:"request_hash"`
	IdempotencyKey  string `json:"idempotency_key,omitempty"`
	QueueWaitMS     int64  `json:"queue_wait_ms,omitempty"`
	RunMS           int64  `json:"run_ms,omitempty"`
	Result          any    `json:"result,omitempty"`
}

type JobAttemptView struct {
	ID          int64  `json:"id"`
	AttemptNo   int    `json:"attempt_no"`
	WorkerID    string `json:"worker_id"`
	Generation  int    `json:"generation"`
	State       string `json:"state"`
	StartedAt   string `json:"started_at"`
	FinishedAt  string `json:"finished_at"`
	Error       string `json:"error"`
	QueueWaitMS int64  `json:"queue_wait_ms"`
}

type PlatformEvent struct {
	Seq         int64  `json:"seq"`
	WorkspaceID string `json:"workspace_id"`
	JobID       string `json:"job_id,omitempty"`
	Kind        string `json:"kind"`
	Message     string `json:"message,omitempty"`
	DataJSON    string `json:"-"`
	At          string `json:"at"`
}

type ImportPreview struct {
	ID                 string              `json:"id"`
	WorkspaceID        string              `json:"workspace_id"`
	Status             string              `json:"status"`
	CreatedAt          string              `json:"created_at"`
	CreatedBy          string              `json:"created_by"`
	Filename           string              `json:"filename,omitempty"`
	HeadVersionID      string              `json:"head_version_id,omitempty"`
	AsOfDate           string              `json:"as_of_date,omitempty"`
	Options            map[string]any      `json:"options,omitempty"`
	Summary            map[string]any      `json:"summary,omitempty"`
	Files              []ImportFilePreview `json:"files,omitempty"`
	Errors             []ImportError       `json:"errors,omitempty"`
	CanCommit          bool                `json:"can_commit"`
	ContentHash        string              `json:"content_hash,omitempty"`
	CommittedVersionID string              `json:"committed_version_id,omitempty"`
}

type ImportFilePreview struct {
	Filename       string              `json:"filename"`
	SizeBytes      int                 `json:"size_bytes"`
	Kind           string              `json:"kind"`
	KindConfidence float64             `json:"kind_confidence"`
	Headers        []string            `json:"headers"`
	RowCount       int                 `json:"row_count"`
	Canonical      string              `json:"canonical,omitempty"`
	Mapping        map[string]string   `json:"mapping,omitempty"`
	Sample         []map[string]string `json:"sample,omitempty"`
	Errors         []ImportError       `json:"errors,omitempty"`
	Warnings       []string            `json:"warnings,omitempty"`
	Sheets         []string            `json:"sheets,omitempty"`
	SheetName      string              `json:"sheet_name,omitempty"`
}

type ImportError struct {
	File    string `json:"file,omitempty"`
	Row     int    `json:"row,omitempty"`
	Field   string `json:"field,omitempty"`
	Code    string `json:"code"`
	Message string `json:"message"`
	Value   any    `json:"value,omitempty"`
}

type Approval struct {
	ID          int64  `json:"id"`
	WorkspaceID string `json:"workspace_id"`
	JobID       string `json:"job_id"`
	VersionID   string `json:"version_id"`
	Decision    string `json:"decision"`
	Note        string `json:"note"`
	ParamsHash  string `json:"params_hash"`
	ResultHash  string `json:"result_hash,omitempty"`
	DecidedBy   string `json:"decided_by"`
	DecidedAt   string `json:"decided_at"`
}

func (d *WorkspaceData) EnsureDefaults() {
	if d.Schema == 0 {
		d.Schema = 1
	}
	if d.Timezone == "" {
		d.Timezone = "Asia/Shanghai"
	}
	if d.Currency == "" {
		d.Currency = "CNY"
	}
	if d.QuantityUnit == "" {
		d.QuantityUnit = "件"
	}
	for i := range d.Inventory {
		if d.Inventory[i].ReviewDays <= 0 {
			d.Inventory[i].ReviewDays = 1
		}
	}
}

func (d *WorkspaceData) Domain() string {
	hasSales := len(d.SalesHistory) > 0 || len(d.Inventory) > 0
	hasMfg := len(d.BOM) > 0 || len(d.Orders) > 0 || len(d.Routes) > 0
	if hasSales && hasMfg {
		return "mixed"
	}
	if hasMfg {
		return "manufacturing"
	}
	if hasSales {
		return "sales"
	}
	return "blank"
}

func (d *WorkspaceData) SalesCapability() Capability {
	c := Capability{Key: "sales", Label: "销售历史分析与补货"}
	if len(d.SalesHistory) == 0 {
		c.Missing = append(c.Missing, "sales_history")
	} else {
		c.Ready = true
	}
	if len(d.Inventory) == 0 {
		c.Missing = append(c.Missing, "inventory")
	}
	if len(d.Inventory) > 0 {
		// At least one row needs lead time + pack multiple to form a replenishment recommendation.
		ok := false
		for _, inv := range d.Inventory {
			if inv.LeadTimeDays > 0 {
				ok = true
				break
			}
		}
		if !ok {
			c.Missing = append(c.Missing, "lead_time_days")
		}
	}
	if len(c.Missing) > 0 {
		c.Reason = "销售分析需要历史销量+库存；补货建议还需采购提前期。"
		c.Ready = false
	}
	c.CanRun = len(d.SalesHistory) > 0 && len(d.Inventory) > 0
	return c
}

func (d *WorkspaceData) MfgCapability() Capability {
	c := Capability{Key: "manufacturing", Label: "制造净需求与有限产能排程"}
	need := []struct {
		key string
		ok  bool
	}{
		{"items", len(d.Items) > 0}, {"bom", len(d.BOM) > 0}, {"orders", len(d.Orders) > 0},
		{"routes", len(d.Routes) > 0}, {"shifts", len(d.Shifts) > 0}, {"machines", len(d.Machines) > 0},
	}
	for _, n := range need {
		if !n.ok {
			c.Missing = append(c.Missing, n.key)
		}
	}
	c.Ready = len(c.Missing) == 0
	if !c.Ready {
		c.Reason = "基础物料/订单可做净需求；工艺路线、班次、机器齐备后才允许有限产能精排。"
	}
	c.CanRun = len(d.BOM) > 0 && len(d.Orders) > 0 && len(d.Items) > 0
	return c
}
