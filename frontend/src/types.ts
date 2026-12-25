export type Role = 'planner' | 'warehouse' | 'operator' | 'qc' | 'manager'

export interface User {
  id: string
  name: string
  role: Role
  title: string
  permissions?: string[]
}

export interface ScenarioState {
  name: string
  timezone: string
  anchor_at: string
  clock_at: string
  horizon_min: number
  state_version: number
  created_at: string
}

export interface ScenarioInfo {
  id: string
  name: string
  created_at: string
  is_current: boolean
  description?: string
}

export interface BootstrapData {
  user: User
  users: User[]
  scenarios: ScenarioInfo[]
  current_scenario_id: string
  state: ScenarioState
}

export interface Supplier { id: string; name: string; lead_time_days: number }
export interface Item {
  id: string
  name: string
  kind: 'make' | 'buy'
  uom: string
  safety_stock: number
  lead_time_days: number
  min_order_qty: number
  pack_multiple: number
  supplier_id?: string
  active: boolean
  on_hand?: number
  quarantine?: number
  reserved?: number
  available_to_promise?: number
  shortage?: number
}
export interface BomLineView { child_item_id: string; child_name: string; child_kind: string; qty_per: number }
export interface BomView { id: number; parent_item: string; parent_name: string; revision: string; name: string; status: string; lines: BomLineView[] }
export interface MachineView { id: string; name: string; work_center_id: string; work_center: string; speed_pct: number; active: boolean }
export interface ShiftView { id: string; name: string; start_min: number; end_min: number; weekdays: number }
export interface RouteOperationView { seq: number; code: string; name: string; work_center_id: string; work_center_name: string; setup_min: number; run_min_per_unit: number }
export interface RouteView { id: number; item_id: string; revision: string; name: string; status: string; operations: RouteOperationView[] }
export interface WorkCenterView { id: string; name: string; kind: string; machines: MachineView[] }
export interface MasterData {
  items: Item[]
  boms: BomView[]
  suppliers: Supplier[]
  work_centers: WorkCenterView[]
  machines: MachineView[]
  shifts: ShiftView[]
  routes: RouteView[]
  state: ScenarioState
}

export interface OrderLine {
  id: number
  order_id: string
  line_no: number
  item_id: string
  item_name: string
  qty: number
  shipped_qty: number
  remaining_qty: number
}
export interface Order {
  id: string
  customer: string
  status: 'draft' | 'confirmed' | 'closed' | 'cancelled'
  due_at: string
  priority_weight: number
  revision: number
  created_at: string
  confirmed_at?: string
  notes?: string
  lines: OrderLine[]
  total_qty: number
  shipped_qty: number
  actual_delivery_at?: string
  plan_completion_at?: string
  plan_version_id?: string
  is_late?: boolean
  lateness_min?: number
}

export interface DemandSource { source_type: string; source_id: string; label: string; item_id?: string; qty: number; time?: string }
export interface SupplySource { source_type: string; source_id: string; label: string; qty: number; time?: string }
export interface MRPRow {
  id: number
  run_id: string
  item_id: string
  item_name: string
  uom: string
  bucket_at: string
  gross_req: number
  safety_stock: number
  on_hand: number
  reserved: number
  quarantine: number
  inbound_qty: number
  released_supply: number
  shortage: number
  net_req: number
  planned_receipt: number
  planned_release_at?: string
  projected_balance: number
  expedite: boolean
  sources: DemandSource[]
  supplies: SupplySource[]
}
export interface Suggestion {
  id: string
  run_id: string
  row_id: number
  item_id: string
  item_name: string
  kind: 'make' | 'buy'
  qty: number
  qty_converted: number
  qty_open: number
  need_at: string
  release_at: string
  expedite: boolean
  status: 'open' | 'partial' | 'converted' | 'dismissed'
  converted_doc_type?: string
  converted_doc_id?: string
  reason?: string
}
export interface MRPRun {
  id: string
  run_no: number
  created_at: string
  created_by: string
  business_at: string
  input_hash: string
  notes?: string
  policy?: Record<string, unknown>
  rows: MRPRow[]
  suggestions: Suggestion[]
}

export interface Lot {
  id: number
  item_id: string
  item_name: string
  lot_code: string
  source_type: string
  source_id?: string
  work_order_id?: string
  supplier_id?: string
  created_at: string
  frozen: boolean
  frozen_reason?: string
  frozen_by?: string
  available: number
  quarantine: number
  hold: number
  rejected: number
  reserved: number
  available_to_promise: number
}
export interface PurchaseOrderLine {
  id: number
  po_id: string
  line_no: number
  item_id: string
  item_name: string
  qty_ordered: number
  qty_received: number
  qty_open: number
  promised_at: string
  source_suggestion_id?: string
}
export interface PurchaseOrder {
  id: string
  supplier_id: string
  supplier_name?: string
  status: string
  source: string
  created_at: string
  notes?: string
  lines: PurchaseOrderLine[]
}
export interface Receipt {
  id: string
  po_line_id: number
  po_id?: string
  item_id?: string
  qty: number
  lot_id: number
  lot_code?: string
  received_at: string
  received_by: string
  inspection_id?: number
  po_qty_open?: number
}
export interface Inspection {
  id: number
  kind: 'incoming' | 'final' | 'recheck'
  status: 'pending' | 'completed'
  work_order_id?: string
  receipt_id?: string
  item_id?: string
  item_name?: string
  qty_inspected: number
  qty_pass: number
  qty_rework: number
  qty_reject: number
  inspector_id?: string
  inspected_at?: string
  created_at: string
  rework_record_id?: number
  notes?: string
}
export interface ReworkRecord {
  id: number
  work_order_id: string
  inspection_id: number
  qty: number
  status: 'open' | 'completed'
  created_at: string
  completed_at?: string
  completed_by?: string
}
export interface InventoryOverview {
  lots: Lot[]
  purchase_orders: PurchaseOrder[]
  receipts: Receipt[]
  inspections: Inspection[]
  rework_records: ReworkRecord[]
}

export interface WorkOrderMaterialView {
  item_id: string
  item_name: string
  qty_required: number
  qty_issued: number
  qty_reserved: number
  qty_remaining: number
  gap: number
}
export interface WorkOrderOperationView {
  id: number
  work_order_id: string
  seq: number
  code: string
  name: string
  work_center_id: string
  work_center_name: string
  setup_min: number
  run_min_per_unit: number
  planned_machine_id?: string
  planned_start?: string
  planned_end?: string
  planned_min?: number
  locked: boolean
  status: 'pending' | 'in_progress' | 'paused' | 'done' | 'cancelled'
  actual_machine_id?: string
  actual_start?: string
  actual_end?: string
  completed_good: number
  scrap_qty: number
  remaining_qty: number
}
export interface WorkOrder {
  id: string
  order_id: string
  order_line_id?: number
  item_id: string
  item_name: string
  qty: number
  due_at: string
  priority_weight: number
  queue_position: number
  status: 'planned' | 'released' | 'in_progress' | 'paused' | 'awaiting_qc' | 'rework' | 'awaiting_receipt' | 'closed' | 'cancelled'
  bom_id: number
  bom_revision: string
  routing_id: number
  routing_revision: string
  source: string
  created_at: string
  released_at?: string
  qualified_qty: number
  received_qty: number
  closed_at?: string
  operations: WorkOrderOperationView[]
  materials: WorkOrderMaterialView[]
  next_action?: string
}

export interface Assignment { task_id: string; machine_id: string; start_min: number; end_min: number }
export interface ScheduleMetrics {
  weighted_tardiness: number
  makespan: number
  on_time_orders: number
  total_orders: number
  tardiness_orders: number
  total_tasks: number
  scheduled_tasks: number
}
export interface SnapshotOrder { order_id: string; customer: string; due_min: number; weight: number; terminal_task_ids: string[] }
export interface SnapshotResource { id: string; name: string; work_center_id: string; work_center_name: string; windows: [number, number][] }
export interface TaskMaterialSource { item_id: string; qty: number; source_type: string; source_id: string; label: string; available_at_min: number }
export interface SnapshotTask {
  task_id: string
  work_order_id: string
  order_id: string
  order_line_id?: number
  item_id: string
  item_name: string
  seq: number
  code: string
  name: string
  work_center_id: string
  work_center_name: string
  qty: number
  completed_good: number
  scrap_qty: number
  candidates: string[]
  durations: Record<string, number>
  predecessors: string[]
  min_start: number
  material_ready_min: number
  material_blocked: boolean
  due_min: number
  weight: number
  queue_position: number
  locked: boolean
  fixed_start?: number
  fixed_end?: number
  fixed_machine_id?: string
  status: string
  material_sources?: TaskMaterialSource[]
}
export interface SnapshotWOMaterial {
  item_id: string
  item_name: string
  qty_required: number
  qty_issued: number
  qty_reserved: number
  qty_remaining: number
  qty_short: number
  ready_min: number
  blocked: boolean
  blocked_reason?: string
  sources?: TaskMaterialSource[]
}
export interface SnapshotWorkOrder {
  work_order_id: string
  order_id: string
  item_id: string
  item_name: string
  qty: number
  status: string
  queue_position: number
  material_ready_min: number
  material_blocked: boolean
  materials: SnapshotWOMaterial[]
  task_ids: string[]
}
export interface SnapshotDowntime { id?: number; machine_id: string; reason: string; start_min: number; end_min: number; start_at?: string; end_at?: string }
export interface ScheduleSnapshot {
  protocol_version: number
  instance_id: string
  name: string
  time_origin: string
  business_time: string
  timezone: string
  horizon_min: number
  generated_at: string
  state_version: number
  orders: SnapshotOrder[]
  resources: SnapshotResource[]
  tasks: SnapshotTask[]
  work_orders: SnapshotWorkOrder[]
  downtime?: SnapshotDowntime[]
  shifts?: ShiftView[]
  meta?: Record<string, unknown>
}
export interface Unscheduled { task_id: string; reason: string }
export interface OrderMetric { order_id: string; completion_min: number; due_min: number; weight: number; tardiness_min: number }
export interface ScheduleResult {
  protocol_version: number
  method: string
  status: string
  feasible: boolean
  optimal: boolean
  assignments: Assignment[]
  unscheduled?: Unscheduled[]
  metrics: ScheduleMetrics
  orders?: OrderMetric[]
  solve_ms: number
  solver: { name: string; version?: string; workers?: number; seed?: number; time_limit_sec?: number; objective?: string }
  reason_codes?: string[]
  diagnostics?: string
  metric_verified?: boolean
}
export interface CandidateSummary {
  id: string
  case_id?: string
  base_plan_id?: string
  method: string
  state_version: number
  status: string
  feasible: boolean
  optimal: boolean
  weighted_tardiness?: number
  makespan?: number
  solve_ms: number
  created_at: string
  created_by?: string
  name?: string
  status_note?: string
  stale: boolean
  current_version: number
  source_job_id?: string
  published: boolean
}
export interface CandidateDetail { summary: CandidateSummary; snapshot: ScheduleSnapshot; result: ScheduleResult }
export interface PlanVersionSummary {
  id: string
  version_no: number
  name: string
  method: string
  state_version: number
  is_current: boolean
  published_at: string
  published_by: string
  source_candidate_id?: string
  metrics: ScheduleMetrics
  stale: boolean
}
export interface PlanVersionDetail { summary: PlanVersionSummary; snapshot: ScheduleSnapshot; assignments: Assignment[] }
export interface PlanningCaseSummary {
  id: string
  name: string
  kind: 'downtime' | 'material_delay' | 'urgent_order'
  base_plan_id?: string
  state_version: number
  status: string
  created_at: string
  created_by?: string
  changes?: Record<string, unknown>
}
export interface SolveJobSummary {
  id: string
  method: string
  case_id?: string
  state_version: number
  status: 'queued' | 'running' | 'succeeded' | 'failed' | 'cancelled' | 'interrupted'
  progress: number
  error?: string
  candidate_id?: string
  created_at: string
  started_at?: string
  finished_at?: string
}
export interface SchedulingState {
  state: ScenarioState
  current_plan?: PlanVersionDetail
  plan_versions: PlanVersionSummary[]
  current_version: number
  candidates: CandidateSummary[]
  planning_cases: PlanningCaseSummary[]
  jobs: SolveJobSummary[]
}

export interface Alert {
  key: string
  kind: string
  severity: 'high' | 'medium' | 'low'
  title: string
  evidence: string
  action_path: string
  closure_rule: string
  closed?: boolean
  closed_by?: string
  close_note?: string
}
export interface MetricDefinition { key: string; label: string; definition: string; denominator: string; window: string }
export interface DeliveryRow {
  order_id: string
  customer: string
  status: string
  due_at: string
  total_qty: number
  shipped_qty: number
  due: boolean
  not_due: boolean
  actual_delivery_at?: string
  plan_completion_at?: string
  actual_on_time?: boolean
  plan_on_time?: boolean
  lateness_min?: number
  planned_lateness_min?: number
}
export interface DeliveryMetrics {
  due_orders: number
  on_time_in_full: number
  late_orders: number
  not_due_orders: number
  on_time_rate_pct?: number
  planned_due_orders: number
  planned_on_time: number
  planned_on_time_rate_pct?: number
  max_lateness_min: number
  avg_lateness_min?: number
  planned_weighted_tardiness?: number
  rows: DeliveryRow[]
}
export interface KittingRow { work_order_id: string; order_id: string; item_id: string; item_name: string; status: string; due_at: string; kitted: boolean; qty_required: number; qty_issued: number; qty_reserved: number; qty_gap: number; coverage_pct: number }
export interface KittingMetrics { open_work_orders: number; kitted_work_orders: number; kitted_rate_pct?: number; coverage_rate_pct?: number; rows: KittingRow[] }
export interface WOProgressRow { work_order_id: string; order_id: string; item_id: string; item_name: string; status: string; due_at: string; qty: number; qualified_qty: number; received_qty: number; ops_done: number; ops_total: number; ops_pct?: number }
export interface WorkOrderProgress { total_work_orders: number; by_status: Record<string, number>; operation_done: number; operation_total: number; operation_completion_pct?: number; rows: WOProgressRow[] }
export interface MachineLoadRow { machine_id: string; machine_name: string; work_center_id: string; work_center_name: string; available_min: number; planned_min: number; load_rate_pct?: number; task_count: number }
export interface EquipmentLoad { plan_version_id?: string; available_min: number; planned_min: number; load_rate_pct?: number; rows: MachineLoadRow[] }
export interface QualityRow { inspection_id: number; kind: string; status: string; work_order_id?: string; receipt_id?: string; item_id?: string; item_name?: string; qty_inspected: number; qty_pass: number; qty_rework: number; qty_reject: number; inspected_at?: string; is_first_pass: boolean }
export interface QualityMetrics { first_pass_yield_pct?: number; first_inspection_qty: number; first_inspection_pass_qty: number; recheck_pass_qty: number; rework_qty: number; reject_qty: number; pending_inspections: number; completed_inspections: number; rows: QualityRow[] }
export interface InventoryExceptionRow { kind: string; item_id?: string; item_name?: string; lot_id?: number; lot_code?: string; qty: number; detail: string }
export interface InventoryMetrics { total_available_qty: number; frozen_lot_count: number; frozen_qty: number; quarantine_lot_count: number; quarantine_qty: number; below_safety_count: number; rows: InventoryExceptionRow[] }
export interface AnalyticsSummary {
  filters: Record<string, string>
  business_at: string
  plan_version_id?: string
  delivery: DeliveryMetrics
  kitting: KittingMetrics
  work_orders: WorkOrderProgress
  equipment_load: EquipmentLoad
  quality: QualityMetrics
  inventory: InventoryMetrics
  alerts: Alert[]
  definitions: MetricDefinition[]
}

export interface ExperimentRow {
  instance_id: string
  scenario: string
  seed: number
  method: string
  orders: number
  tasks: number
  complete: boolean
  feasible: boolean
  optimal?: boolean
  status: string
  solve_ms: number
  weighted_tardiness?: number | null
  makespan?: number | null
  on_time_orders?: number | null
  scheduled_tasks?: number | null
  gap_pct?: number | null
  changed_tasks?: number | null
  time_limit_sec?: number
  workers?: number
  random_seed?: number
}
export interface ExperimentMeta {
  generated_at?: string
  hardware?: string
  os?: string
  go_version?: string
  python_version?: string
  ortools_version?: string
  solver_budget_sec?: number
  workers?: number
  random_seed?: number
  total_instances?: number
  methods?: string[]
  note?: string
}
export interface ExperimentData {
  meta: ExperimentMeta
  rows: ExperimentRow[]
  summary?: Array<Record<string, unknown>>
  comparisons?: Array<Record<string, unknown>>
  charts?: Record<string, unknown>
  edge_cases?: ExperimentEdgeCase[]
}

export interface ImportIssue { row: number; field: string; code: string; message: string; value?: string }
export interface ImportBatchView {
  id: string
  kind: string
  filename: string
  status: string
  row_count: number
  valid_rows: number
  order_count: number
  errors: ImportIssue[]
  rows: Record<string, unknown>[]
  can_commit: boolean
  state_version: number
  receipt?: Record<string, unknown>
  created_at: string
}

export interface SupplierDelayGap {
  item_id: string
  item_name: string
  gross_req: number
  planned_before: number
  planned_after: number
  shortage_before: number
  shortage_after: number
  net_before: number
  net_after: number
  delta_planned: number
  delta_shortage: number
  delta_net: number
}
export interface SupplierDelayAffectedOrder {
  order_id: string
  customer: string
  item_id: string
  item_name: string
  qty: number
  due_at: string
  required_item_qty: number
  estimated_gap_qty: number
}
export interface SupplierDelayOption {
  id: 'expedite' | 'split' | 'reschedule'
  title: string
  description: string
  suggested_on_time_qty?: number
  default_target_at?: string
  default_shift_min?: number
  available: boolean
}
export interface SupplierDelayPreview {
  id: string
  status: string
  po_line_id: number
  po_id: string
  item_id: string
  item_name: string
  supplier_name?: string
  qty_open: number
  old_promised_at: string
  new_promised_at: string
  baseline_run_id?: string
  affected_orders: SupplierDelayAffectedOrder[]
  gaps: SupplierDelayGap[]
  options: SupplierDelayOption[]
  message: string
  state_version: number
}

export interface TraceNode {
  id: string
  kind: 'lot' | 'work_order' | 'shipment' | 'order'
  label: string
  item_id?: string
  item_name?: string
  lot_code?: string
  status?: string
  qty?: number
  frozen?: boolean
  detail?: string
}
export interface TraceEdge { from: string; to: string; kind: string; qty?: number }
export interface TraceResult {
  root_lot: Lot
  nodes: TraceNode[]
  edges: TraceEdge[]
  work_orders: WorkOrder[]
  orders: Order[]
  shipments: ShipmentView[]
  inspections: Inspection[]
  summary: string
}
export interface ShipmentLineView { order_line_id: number; item_id: string; item_name: string; qty: number; remaining: number }
export interface ShipmentView { id: string; order_id: string; shipped_at: string; shipped_by: string; note?: string; lines: ShipmentLineView[] }
export interface ShipResult { shipment: ShipmentView; order_status: string; shipped_qty: number; remaining_qty: number; completed: boolean; delivered_on_time?: boolean }

export interface ExperimentEdgeCase {
  id: string
  kind: string
  label: string
  status: string
  feasible: boolean
  optimal?: boolean
  weighted_tardiness?: number | null
  makespan?: number | null
  solve_ms?: number
  note?: string
  task_count?: number
}
