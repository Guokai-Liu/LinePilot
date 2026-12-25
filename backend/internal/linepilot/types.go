package linepilot

import (
	"encoding/json"
	"net/http"
	"strings"
)

type ScenarioState struct {
	Name         string `json:"name"`
	Timezone     string `json:"timezone"`
	AnchorAt     string `json:"anchor_at"`
	ClockAt      string `json:"clock_at"`
	HorizonMin   int    `json:"horizon_min"`
	StateVersion int    `json:"state_version"`
	CreatedAt    string `json:"created_at"`
}

type ScenarioInfo struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	CreatedAt   string `json:"created_at"`
	IsCurrent   bool   `json:"is_current"`
	Description string `json:"description,omitempty"`
}

type User struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Role  string `json:"role"`
	Title string `json:"title"`
}

type Supplier struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	LeadTimeDays int    `json:"lead_time_days"`
}

type Item struct {
	ID                 string  `json:"id"`
	Name               string  `json:"name"`
	Kind               string  `json:"kind"`
	UOM                string  `json:"uom"`
	SafetyStock        int     `json:"safety_stock"`
	LeadTimeDays       int     `json:"lead_time_days"`
	MinOrderQty        int     `json:"min_order_qty"`
	PackMultiple       int     `json:"pack_multiple"`
	SupplierID         *string `json:"supplier_id,omitempty"`
	Active             bool    `json:"active"`
	OnHand             int     `json:"on_hand,omitempty"`
	Quarantine         int     `json:"quarantine,omitempty"`
	Reserved           int     `json:"reserved,omitempty"`
	AvailableToPromise int     `json:"available_to_promise,omitempty"`
	Shortage           int     `json:"shortage,omitempty"`
}

type BomLineView struct {
	ChildItemID string `json:"child_item_id"`
	ChildName   string `json:"child_name"`
	ChildKind   string `json:"child_kind"`
	QtyPer      int    `json:"qty_per"`
}

type BomView struct {
	ID         int64         `json:"id"`
	ParentItem string        `json:"parent_item"`
	ParentName string        `json:"parent_name"`
	Revision   string        `json:"revision"`
	Name       string        `json:"name"`
	Status     string        `json:"status"`
	Lines      []BomLineView `json:"lines"`
}

type MachineView struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	WorkCenterID string `json:"work_center_id"`
	WorkCenter   string `json:"work_center"`
	SpeedPct     int    `json:"speed_pct"`
	Active       bool   `json:"active"`
}

type ShiftView struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	StartMin int    `json:"start_min"`
	EndMin   int    `json:"end_min"`
	Weekdays int    `json:"weekdays"`
}

type RouteOperationView struct {
	Seq            int    `json:"seq"`
	Code           string `json:"code"`
	Name           string `json:"name"`
	WorkCenterID   string `json:"work_center_id"`
	WorkCenterName string `json:"work_center_name"`
	SetupMin       int    `json:"setup_min"`
	RunMinPerUnit  int    `json:"run_min_per_unit"`
}

type RouteView struct {
	ID       int64                `json:"id"`
	ItemID   string               `json:"item_id"`
	Revision string               `json:"revision"`
	Name     string               `json:"name"`
	Status   string               `json:"status"`
	Ops      []RouteOperationView `json:"operations"`
}

type OrderLine struct {
	ID         int64  `json:"id"`
	OrderID    string `json:"order_id"`
	LineNo     int    `json:"line_no"`
	ItemID     string `json:"item_id,omitempty"`
	ItemName   string `json:"item_name,omitempty"`
	Qty        int    `json:"qty"`
	ShippedQty int    `json:"shipped_qty"`
	Remaining  int    `json:"remaining_qty"`
}

type Order struct {
	ID               string      `json:"id"`
	Customer         string      `json:"customer"`
	Status           string      `json:"status"`
	DueAt            string      `json:"due_at"`
	PriorityWeight   int         `json:"priority_weight"`
	Revision         int         `json:"revision"`
	CreatedAt        string      `json:"created_at"`
	ConfirmedAt      string      `json:"confirmed_at,omitempty"`
	Notes            string      `json:"notes,omitempty"`
	Lines            []OrderLine `json:"lines"`
	TotalQty         int         `json:"total_qty"`
	ShippedQty       int         `json:"shipped_qty"`
	ActualDeliveryAt *string     `json:"actual_delivery_at,omitempty"`
	PlanCompletionAt *string     `json:"plan_completion_at,omitempty"`
	PlanVersionID    string      `json:"plan_version_id,omitempty"`
	IsLate           *bool       `json:"is_late,omitempty"`
	LatenessMin      *int        `json:"lateness_min,omitempty"`
}

type PurchaseOrderLine struct {
	ID           int64  `json:"id"`
	POID         string `json:"po_id"`
	LineNo       int    `json:"line_no"`
	ItemID       string `json:"item_id"`
	ItemName     string `json:"item_name,omitempty"`
	QtyOrdered   int    `json:"qty_ordered"`
	QtyReceived  int    `json:"qty_received"`
	QtyOpen      int    `json:"qty_open"`
	PromisedAt   string `json:"promised_at"`
	SourceSuggID string `json:"source_suggestion_id,omitempty"`
}

type PurchaseOrder struct {
	ID         string              `json:"id"`
	SupplierID string              `json:"supplier_id"`
	Supplier   string              `json:"supplier_name,omitempty"`
	Status     string              `json:"status"`
	Source     string              `json:"source"`
	CreatedAt  string              `json:"created_at"`
	Notes      string              `json:"notes,omitempty"`
	Lines      []PurchaseOrderLine `json:"lines"`
}

type Lot struct {
	ID                 int64  `json:"id"`
	ItemID             string `json:"item_id"`
	ItemName           string `json:"item_name,omitempty"`
	LotCode            string `json:"lot_code"`
	SourceType         string `json:"source_type"`
	SourceID           string `json:"source_id,omitempty"`
	WorkOrderID        string `json:"work_order_id,omitempty"`
	SupplierID         string `json:"supplier_id,omitempty"`
	CreatedAt          string `json:"created_at"`
	Frozen             bool   `json:"frozen"`
	FrozenReason       string `json:"frozen_reason,omitempty"`
	FrozenBy           string `json:"frozen_by,omitempty"`
	Available          int    `json:"available"`
	Quarantine         int    `json:"quarantine"`
	Hold               int    `json:"hold"`
	Rejected           int    `json:"rejected"`
	Reserved           int    `json:"reserved"`
	AvailableToPromise int    `json:"available_to_promise"`
}

type WorkOrderMaterialView struct {
	ItemID       string `json:"item_id"`
	ItemName     string `json:"item_name"`
	QtyRequired  int    `json:"qty_required"`
	QtyIssued    int    `json:"qty_issued"`
	QtyReserved  int    `json:"qty_reserved"`
	QtyRemaining int    `json:"qty_remaining"`
	Gap          int    `json:"gap"`
}

type WorkOrderOperationView struct {
	ID               int64  `json:"id"`
	WorkOrderID      string `json:"work_order_id"`
	Seq              int    `json:"seq"`
	Code             string `json:"code"`
	Name             string `json:"name"`
	WorkCenterID     string `json:"work_center_id"`
	WorkCenterName   string `json:"work_center_name"`
	SetupMin         int    `json:"setup_min"`
	RunMinPerUnit    int    `json:"run_min_per_unit"`
	PlannedMachineID string `json:"planned_machine_id,omitempty"`
	PlannedStart     string `json:"planned_start,omitempty"`
	PlannedEnd       string `json:"planned_end,omitempty"`
	PlannedMin       int    `json:"planned_min,omitempty"`
	Locked           bool   `json:"locked"`
	Status           string `json:"status"`
	ActualMachineID  string `json:"actual_machine_id,omitempty"`
	ActualStart      string `json:"actual_start,omitempty"`
	ActualEnd        string `json:"actual_end,omitempty"`
	CompletedGood    int    `json:"completed_good"`
	ScrapQty         int    `json:"scrap_qty"`
	RemainingQty     int    `json:"remaining_qty"`
}

type WorkOrder struct {
	ID              string                   `json:"id"`
	OrderID         string                   `json:"order_id"`
	OrderLineID     *int64                   `json:"order_line_id,omitempty"`
	ItemID          string                   `json:"item_id"`
	ItemName        string                   `json:"item_name"`
	Qty             int                      `json:"qty"`
	DueAt           string                   `json:"due_at"`
	PriorityWeight  int                      `json:"priority_weight"`
	QueuePosition   int                      `json:"queue_position"`
	Status          string                   `json:"status"`
	BomID           int64                    `json:"bom_id"`
	BomRevision     string                   `json:"bom_revision"`
	RoutingID       int64                    `json:"routing_id"`
	RoutingRevision string                   `json:"routing_revision"`
	Source          string                   `json:"source"`
	CreatedAt       string                   `json:"created_at"`
	ReleasedAt      string                   `json:"released_at,omitempty"`
	QualifiedQty    int                      `json:"qualified_qty"`
	ReceivedQty     int                      `json:"received_qty"`
	ClosedAt        string                   `json:"closed_at,omitempty"`
	Operations      []WorkOrderOperationView `json:"operations,omitempty"`
	Materials       []WorkOrderMaterialView  `json:"materials,omitempty"`
	NextAction      string                   `json:"next_action,omitempty"`
}

type Inspection struct {
	ID             int64  `json:"id"`
	Kind           string `json:"kind"`
	Status         string `json:"status"`
	WorkOrderID    string `json:"work_order_id,omitempty"`
	ReceiptID      string `json:"receipt_id,omitempty"`
	ItemID         string `json:"item_id,omitempty"`
	ItemName       string `json:"item_name,omitempty"`
	QtyInspected   int    `json:"qty_inspected"`
	QtyPass        int    `json:"qty_pass"`
	QtyRework      int    `json:"qty_rework"`
	QtyReject      int    `json:"qty_reject"`
	InspectorID    string `json:"inspector_id,omitempty"`
	InspectedAt    string `json:"inspected_at,omitempty"`
	CreatedAt      string `json:"created_at"`
	ReworkRecordID int64  `json:"rework_record_id,omitempty"`
	Notes          string `json:"notes,omitempty"`
}

type Receipt struct {
	ID           string `json:"id"`
	POLineID     int64  `json:"po_line_id"`
	POID         string `json:"po_id,omitempty"`
	ItemID       string `json:"item_id,omitempty"`
	Qty          int    `json:"qty"`
	LotID        int64  `json:"lot_id"`
	LotCode      string `json:"lot_code,omitempty"`
	ReceivedAt   string `json:"received_at"`
	ReceivedBy   string `json:"received_by"`
	InspectionID int64  `json:"inspection_id,omitempty"`
	POQtyOpen    int    `json:"po_qty_open,omitempty"`
}

type ReplenishmentSuggestion struct {
	ID               string `json:"id"`
	RunID            string `json:"run_id"`
	RowID            int64  `json:"row_id"`
	ItemID           string `json:"item_id"`
	ItemName         string `json:"item_name"`
	Kind             string `json:"kind"`
	Qty              int    `json:"qty"`
	QtyConverted     int    `json:"qty_converted"`
	QtyOpen          int    `json:"qty_open"`
	NeedAt           string `json:"need_at"`
	ReleaseAt        string `json:"release_at"`
	Expedite         bool   `json:"expedite"`
	Status           string `json:"status"`
	ConvertedDocType string `json:"converted_doc_type,omitempty"`
	ConvertedDocID   string `json:"converted_doc_id,omitempty"`
	Reason           string `json:"reason,omitempty"`
}

type DemandSource struct {
	SourceType string `json:"source_type"`
	SourceID   string `json:"source_id"`
	Label      string `json:"label"`
	ItemID     string `json:"item_id,omitempty"`
	Qty        int    `json:"qty"`
	Time       string `json:"time,omitempty"`
}

type SupplySource struct {
	SourceType string `json:"source_type"`
	SourceID   string `json:"source_id"`
	Label      string `json:"label"`
	Qty        int    `json:"qty"`
	Time       string `json:"time,omitempty"`
}

type MRPRow struct {
	ID               int64          `json:"id"`
	RunID            string         `json:"run_id"`
	ItemID           string         `json:"item_id"`
	ItemName         string         `json:"item_name"`
	UOM              string         `json:"uom"`
	BucketAt         string         `json:"bucket_at"`
	GrossReq         int            `json:"gross_req"`
	SafetyStock      int            `json:"safety_stock"`
	OnHand           int            `json:"on_hand"`
	Reserved         int            `json:"reserved"`
	Quarantine       int            `json:"quarantine"`
	InboundQty       int            `json:"inbound_qty"`
	ReleasedSupply   int            `json:"released_supply"`
	Shortage         int            `json:"shortage"`
	NetReq           int            `json:"net_req"`
	PlannedReceipt   int            `json:"planned_receipt"`
	PlannedReleaseAt string         `json:"planned_release_at,omitempty"`
	ProjectedBalance int            `json:"projected_balance"`
	Expedite         bool           `json:"expedite"`
	Sources          []DemandSource `json:"sources"`
	Supplies         []SupplySource `json:"supplies"`
}

type MRPRun struct {
	ID          string                    `json:"id"`
	RunNo       int                       `json:"run_no"`
	CreatedAt   string                    `json:"created_at"`
	CreatedBy   string                    `json:"created_by"`
	BusinessAt  string                    `json:"business_at"`
	InputHash   string                    `json:"input_hash"`
	Notes       string                    `json:"notes,omitempty"`
	Policy      map[string]any            `json:"policy,omitempty"`
	Rows        []MRPRow                  `json:"rows,omitempty"`
	Suggestions []ReplenishmentSuggestion `json:"suggestions,omitempty"`
}

type Assignment struct {
	TaskID    string `json:"task_id"`
	MachineID string `json:"machine_id"`
	StartMin  int    `json:"start_min"`
	EndMin    int    `json:"end_min"`
}

type OrderMetric struct {
	OrderID       string `json:"order_id"`
	CompletionMin int    `json:"completion_min"`
	DueMin        int    `json:"due_min"`
	Weight        int    `json:"weight"`
	TardinessMin  int    `json:"tardiness_min"`
}

type ScheduleResult struct {
	ProtocolVersion int             `json:"protocol_version"`
	Method          string          `json:"method"`
	Status          string          `json:"status"`
	Feasible        bool            `json:"feasible"`
	Optimal         bool            `json:"optimal"`
	Assignments     []Assignment    `json:"assignments"`
	Unscheduled     []Unscheduled   `json:"unscheduled,omitempty"`
	Metrics         ScheduleMetrics `json:"metrics"`
	Orders          []OrderMetric   `json:"orders,omitempty"`
	SolveMS         int64           `json:"solve_ms"`
	Solver          SolverInfo      `json:"solver"`
	ReasonCodes     []string        `json:"reason_codes,omitempty"`
	Diagnostics     string          `json:"diagnostics,omitempty"`
	Verified        bool            `json:"metric_verified,omitempty"`
}

type Unscheduled struct {
	TaskID string `json:"task_id"`
	Reason string `json:"reason"`
}

type ScheduleMetrics struct {
	WeightedTardiness int     `json:"weighted_tardiness"`
	Makespan          int     `json:"makespan"`
	OnTimeOrders      int     `json:"on_time_orders"`
	TotalOrders       int     `json:"total_orders"`
	TardinessOrders   int     `json:"tardiness_orders"`
	TotalTasks        int     `json:"total_tasks"`
	ScheduledTasks    int     `json:"scheduled_tasks"`
	AverageFlowMin    float64 `json:"average_flow_min,omitempty"`
}

type SolverInfo struct {
	Name         string `json:"name"`
	Version      string `json:"version,omitempty"`
	Workers      int    `json:"workers,omitempty"`
	Seed         int    `json:"seed,omitempty"`
	TimeLimitSec int    `json:"time_limit_sec,omitempty"`
	Objective    string `json:"objective,omitempty"`
}

type PlanVersionSummary struct {
	ID                string          `json:"id"`
	VersionNo         int             `json:"version_no"`
	Name              string          `json:"name"`
	Method            string          `json:"method"`
	StateVersion      int             `json:"state_version"`
	IsCurrent         bool            `json:"is_current"`
	PublishedAt       string          `json:"published_at"`
	PublishedBy       string          `json:"published_by"`
	SourceCandidateID string          `json:"source_candidate_id,omitempty"`
	Metrics           ScheduleMetrics `json:"metrics"`
	Stale             bool            `json:"stale"`
}

type CandidateSummary struct {
	ID                string `json:"id"`
	CaseID            string `json:"case_id,omitempty"`
	BasePlanID        string `json:"base_plan_id,omitempty"`
	Method            string `json:"method"`
	StateVersion      int    `json:"state_version"`
	Status            string `json:"status"`
	Feasible          bool   `json:"feasible"`
	Optimal           bool   `json:"optimal"`
	WeightedTardiness *int   `json:"weighted_tardiness,omitempty"`
	Makespan          *int   `json:"makespan,omitempty"`
	SolveMS           int    `json:"solve_ms"`
	CreatedAt         string `json:"created_at"`
	CreatedBy         string `json:"created_by,omitempty"`
	Name              string `json:"name,omitempty"`
	StatusNote        string `json:"status_note,omitempty"`
	Stale             bool   `json:"stale"`
	CurrentVersion    int    `json:"current_version"`
	JobID             string `json:"source_job_id,omitempty"`
	Published         bool   `json:"published"`
}

type PlanningCaseSummary struct {
	ID           string          `json:"id"`
	Name         string          `json:"name"`
	Kind         string          `json:"kind"`
	BasePlanID   string          `json:"base_plan_id,omitempty"`
	StateVersion int             `json:"state_version"`
	Status       string          `json:"status"`
	CreatedAt    string          `json:"created_at"`
	CreatedBy    string          `json:"created_by,omitempty"`
	Changes      json.RawMessage `json:"changes,omitempty"`
}

type SolveJobSummary struct {
	ID           string `json:"id"`
	Method       string `json:"method"`
	CaseID       string `json:"case_id,omitempty"`
	StateVersion int    `json:"state_version"`
	Status       string `json:"status"`
	Progress     int    `json:"progress"`
	Error        string `json:"error,omitempty"`
	CandidateID  string `json:"candidate_id,omitempty"`
	CreatedAt    string `json:"created_at"`
	StartedAt    string `json:"started_at,omitempty"`
	FinishedAt   string `json:"finished_at,omitempty"`
}

type Alert struct {
	Key        string `json:"key"`
	Kind       string `json:"kind"`
	Severity   string `json:"severity"`
	Title      string `json:"title"`
	Evidence   string `json:"evidence"`
	ActionPath string `json:"action_path"`
	Closure    string `json:"closure_rule"`
	Closed     bool   `json:"closed"`
	ClosedBy   string `json:"closed_by,omitempty"`
	CloseNote  string `json:"close_note,omitempty"`
}

type BusinessError struct {
	Status  int
	Code    string
	Message string
	Fields  map[string]any `json:"fields,omitempty"`
}

func (e *BusinessError) Error() string { return e.Message }

func E(status int, code, message string) *BusinessError {
	return &BusinessError{Status: status, Code: code, Message: message}
}

func fieldsE(status int, code, message string, fields map[string]any) *BusinessError {
	return &BusinessError{Status: status, Code: code, Message: message, Fields: fields}
}

func asBusinessError(err error) *BusinessError {
	if err == nil {
		return nil
	}
	if be, ok := err.(*BusinessError); ok {
		return be
	}
	return &BusinessError{Status: http.StatusInternalServerError, Code: "internal_error", Message: err.Error()}
}

func nullString(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func asInt64(v any) int64 {
	switch t := v.(type) {
	case int:
		return int64(t)
	case int64:
		return t
	case float64:
		return int64(t)
	case json.Number:
		i, _ := t.Int64()
		return i
	}
	return 0
}

func normaliseKey(s string) string {
	return strings.ToLower(strings.TrimSpace(s))
}

func nullIfEmpty(s string) any {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	return s
}
