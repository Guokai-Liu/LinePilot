-- LinePilot schema, SQLite. All times are UTC RFC3339 strings; domain times are
-- converted from the scenario timezone. Quantity columns are integer pieces.
CREATE TABLE IF NOT EXISTS schema_migrations (
  version INTEGER PRIMARY KEY,
  applied_at TEXT NOT NULL
);

-- Installation-level registry and local demonstration identities. These tables
-- live in the primary database, which is also the first scenario database.
CREATE TABLE IF NOT EXISTS app_state (
  key TEXT PRIMARY KEY,
  value TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS users (
  id TEXT PRIMARY KEY,
  name TEXT NOT NULL,
  role TEXT NOT NULL CHECK (role IN ('planner','warehouse','operator','qc','manager','analyst','approver')),
  title TEXT NOT NULL,
  active INTEGER NOT NULL DEFAULT 1
);
CREATE TABLE IF NOT EXISTS sessions (
  token TEXT PRIMARY KEY,
  user_id TEXT NOT NULL REFERENCES users(id),
  created_at TEXT NOT NULL,
  scenario_id TEXT NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS registry_scenarios (
  id TEXT PRIMARY KEY,
  name TEXT NOT NULL,
  db_file TEXT NOT NULL,
  template TEXT NOT NULL DEFAULT 'demo',
  created_at TEXT NOT NULL,
  created_by TEXT
);

CREATE TABLE IF NOT EXISTS scenario_state (
  id INTEGER PRIMARY KEY CHECK (id = 1),
  name TEXT NOT NULL,
  timezone TEXT NOT NULL,
  anchor_at TEXT NOT NULL,
  clock_at TEXT NOT NULL,
  horizon_min INTEGER NOT NULL CHECK (horizon_min > 0),
  state_version INTEGER NOT NULL DEFAULT 0,
  created_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS suppliers (
  id TEXT PRIMARY KEY,
  name TEXT NOT NULL,
  lead_time_days INTEGER NOT NULL DEFAULT 0 CHECK (lead_time_days >= 0)
);

CREATE TABLE IF NOT EXISTS items (
  id TEXT PRIMARY KEY,
  name TEXT NOT NULL,
  kind TEXT NOT NULL CHECK (kind IN ('make','buy')),
  uom TEXT NOT NULL DEFAULT '件',
  safety_stock INTEGER NOT NULL DEFAULT 0 CHECK (safety_stock >= 0),
  lead_time_days INTEGER NOT NULL DEFAULT 0 CHECK (lead_time_days >= 0),
  min_order_qty INTEGER NOT NULL DEFAULT 1 CHECK (min_order_qty >= 1),
  pack_multiple INTEGER NOT NULL DEFAULT 1 CHECK (pack_multiple >= 1),
  supplier_id TEXT REFERENCES suppliers(id),
  active INTEGER NOT NULL DEFAULT 1
);

CREATE TABLE IF NOT EXISTS boms (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  parent_item TEXT NOT NULL REFERENCES items(id),
  revision TEXT NOT NULL,
  name TEXT NOT NULL DEFAULT '',
  status TEXT NOT NULL CHECK (status IN ('draft','active','obsolete')),
  created_at TEXT NOT NULL,
  created_by TEXT,
  UNIQUE (parent_item, revision)
);
CREATE UNIQUE INDEX IF NOT EXISTS one_active_bom_per_parent
  ON boms(parent_item) WHERE status = 'active';
CREATE TABLE IF NOT EXISTS bom_lines (
  bom_id INTEGER NOT NULL REFERENCES boms(id) ON DELETE CASCADE,
  child_item TEXT NOT NULL REFERENCES items(id),
  qty_per INTEGER NOT NULL CHECK (qty_per > 0),
  PRIMARY KEY (bom_id, child_item)
);

CREATE TABLE IF NOT EXISTS work_centers (
  id TEXT PRIMARY KEY,
  name TEXT NOT NULL,
  kind TEXT NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS machines (
  id TEXT PRIMARY KEY,
  work_center_id TEXT NOT NULL REFERENCES work_centers(id),
  name TEXT NOT NULL,
  speed_pct INTEGER NOT NULL DEFAULT 100 CHECK (speed_pct > 0),
  active INTEGER NOT NULL DEFAULT 1
);
CREATE TABLE IF NOT EXISTS shifts (
  id TEXT PRIMARY KEY,
  name TEXT NOT NULL,
  start_min INTEGER NOT NULL CHECK (start_min >= 0 AND start_min < 1440),
  end_min INTEGER NOT NULL CHECK (end_min > start_min AND end_min <= 1440),
  weekdays INTEGER NOT NULL CHECK (weekdays BETWEEN 1 AND 127)
);
CREATE TABLE IF NOT EXISTS downtime_windows (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  machine_id TEXT NOT NULL REFERENCES machines(id),
  start_at TEXT NOT NULL,
  end_at TEXT NOT NULL,
  reason TEXT NOT NULL,
  created_at TEXT NOT NULL,
  created_by TEXT,
  CHECK (end_at > start_at)
);
CREATE INDEX IF NOT EXISTS idx_downtime_machine_start
  ON downtime_windows(machine_id, start_at);

CREATE TABLE IF NOT EXISTS routings (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  item_id TEXT NOT NULL REFERENCES items(id),
  revision TEXT NOT NULL,
  name TEXT NOT NULL,
  status TEXT NOT NULL CHECK (status IN ('draft','active','obsolete')),
  UNIQUE (item_id, revision)
);
CREATE UNIQUE INDEX IF NOT EXISTS one_active_route_per_item
  ON routings(item_id) WHERE status = 'active';
CREATE TABLE IF NOT EXISTS route_operations (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  routing_id INTEGER NOT NULL REFERENCES routings(id) ON DELETE CASCADE,
  seq INTEGER NOT NULL,
  code TEXT NOT NULL,
  name TEXT NOT NULL,
  work_center_id TEXT NOT NULL REFERENCES work_centers(id),
  setup_min INTEGER NOT NULL DEFAULT 0 CHECK (setup_min >= 0),
  run_min_per_unit INTEGER NOT NULL CHECK (run_min_per_unit > 0),
  UNIQUE (routing_id, seq)
);

CREATE TABLE IF NOT EXISTS orders (
  id TEXT PRIMARY KEY,
  customer TEXT NOT NULL,
  status TEXT NOT NULL CHECK (status IN ('draft','confirmed','closed','cancelled')),
  due_at TEXT NOT NULL,
  priority_weight INTEGER NOT NULL CHECK (priority_weight > 0),
  revision INTEGER NOT NULL DEFAULT 1,
  created_at TEXT NOT NULL,
  created_by TEXT,
  confirmed_at TEXT,
  notes TEXT NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS order_lines (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  order_id TEXT NOT NULL REFERENCES orders(id) ON DELETE CASCADE,
  line_no INTEGER NOT NULL,
  item_id TEXT NOT NULL REFERENCES items(id),
  qty INTEGER NOT NULL CHECK (qty > 0),
  UNIQUE (order_id, line_no)
);

CREATE TABLE IF NOT EXISTS purchase_orders (
  id TEXT PRIMARY KEY,
  supplier_id TEXT NOT NULL REFERENCES suppliers(id),
  status TEXT NOT NULL CHECK (status IN ('draft','confirmed','partially_received','received','cancelled')),
  source TEXT NOT NULL DEFAULT 'manual',
  created_at TEXT NOT NULL,
  created_by TEXT,
  notes TEXT NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS purchase_order_lines (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  po_id TEXT NOT NULL REFERENCES purchase_orders(id) ON DELETE CASCADE,
  line_no INTEGER NOT NULL,
  item_id TEXT NOT NULL REFERENCES items(id),
  qty_ordered INTEGER NOT NULL CHECK (qty_ordered > 0),
  qty_received INTEGER NOT NULL DEFAULT 0 CHECK (qty_received >= 0),
  promised_at TEXT NOT NULL,
  created_at TEXT NOT NULL,
  UNIQUE (po_id, line_no),
  CHECK (qty_received <= qty_ordered)
);

CREATE TABLE IF NOT EXISTS work_orders (
  id TEXT PRIMARY KEY,
  order_id TEXT NOT NULL REFERENCES orders(id),
  order_line_id INTEGER REFERENCES order_lines(id),
  item_id TEXT NOT NULL REFERENCES items(id),
  qty INTEGER NOT NULL CHECK (qty > 0),
  due_at TEXT NOT NULL,
  priority_weight INTEGER NOT NULL CHECK (priority_weight > 0),
  queue_position INTEGER NOT NULL DEFAULT 0,
  status TEXT NOT NULL CHECK (status IN ('planned','released','in_progress','paused','awaiting_qc','rework','awaiting_receipt','closed','cancelled')),
  bom_id INTEGER NOT NULL REFERENCES boms(id),
  routing_id INTEGER NOT NULL REFERENCES routings(id),
  source TEXT NOT NULL DEFAULT 'manual',
  created_at TEXT NOT NULL,
  created_by TEXT,
  released_at TEXT,
  qualified_qty INTEGER NOT NULL DEFAULT 0 CHECK (qualified_qty >= 0),
  received_qty INTEGER NOT NULL DEFAULT 0 CHECK (received_qty >= 0),
  closed_at TEXT,
  notes TEXT NOT NULL DEFAULT '',
  CHECK (qualified_qty <= qty),
  CHECK (received_qty <= qualified_qty)
);
CREATE TABLE IF NOT EXISTS work_order_materials (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  work_order_id TEXT NOT NULL REFERENCES work_orders(id) ON DELETE CASCADE,
  item_id TEXT NOT NULL REFERENCES items(id),
  qty_required INTEGER NOT NULL CHECK (qty_required > 0),
  qty_issued INTEGER NOT NULL DEFAULT 0 CHECK (qty_issued >= 0),
  UNIQUE (work_order_id, item_id),
  CHECK (qty_issued <= qty_required)
);
CREATE TABLE IF NOT EXISTS work_order_operations (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  work_order_id TEXT NOT NULL REFERENCES work_orders(id) ON DELETE CASCADE,
  seq INTEGER NOT NULL,
  code TEXT NOT NULL,
  name TEXT NOT NULL,
  work_center_id TEXT NOT NULL REFERENCES work_centers(id),
  setup_min INTEGER NOT NULL DEFAULT 0,
  run_min_per_unit INTEGER NOT NULL,
  planned_machine_id TEXT REFERENCES machines(id),
  planned_start TEXT,
  planned_end TEXT,
  planned_min INTEGER,
  plan_version_id TEXT,
  locked INTEGER NOT NULL DEFAULT 0,
  status TEXT NOT NULL CHECK (status IN ('pending','in_progress','paused','done','cancelled')),
  actual_machine_id TEXT REFERENCES machines(id),
  actual_start TEXT,
  actual_end TEXT,
  completed_good INTEGER NOT NULL DEFAULT 0 CHECK (completed_good >= 0),
  scrap_qty INTEGER NOT NULL DEFAULT 0 CHECK (scrap_qty >= 0),
  started_by TEXT,
  UNIQUE (work_order_id, seq)
);
CREATE INDEX IF NOT EXISTS idx_wo_ops_wo ON work_order_operations(work_order_id, seq);

CREATE TABLE IF NOT EXISTS lots (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  item_id TEXT NOT NULL REFERENCES items(id),
  lot_code TEXT NOT NULL UNIQUE,
  source_type TEXT NOT NULL CHECK (source_type IN ('opening','purchase','production','adjustment')),
  source_id TEXT,
  work_order_id TEXT REFERENCES work_orders(id),
  supplier_id TEXT REFERENCES suppliers(id),
  created_at TEXT NOT NULL,
  frozen INTEGER NOT NULL DEFAULT 0,
  frozen_reason TEXT NOT NULL DEFAULT '',
  frozen_by TEXT,
  frozen_at TEXT,
  note TEXT NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS inspections (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  kind TEXT NOT NULL CHECK (kind IN ('incoming','final','recheck')),
  status TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending','completed')),
  work_order_id TEXT REFERENCES work_orders(id),
  qty_inspected INTEGER NOT NULL CHECK (qty_inspected > 0),
  qty_pass INTEGER NOT NULL DEFAULT 0,
  qty_rework INTEGER NOT NULL DEFAULT 0,
  qty_reject INTEGER NOT NULL DEFAULT 0,
  inspector_id TEXT,
  inspected_at TEXT,
  created_at TEXT NOT NULL,
  created_by TEXT,
  rework_record_id INTEGER,
  notes TEXT NOT NULL DEFAULT '',
  CHECK (qty_pass >= 0 AND qty_rework >= 0 AND qty_reject >= 0),
  CHECK (status = 'pending' OR qty_pass + qty_rework + qty_reject = qty_inspected)
);
CREATE TABLE IF NOT EXISTS receipts (
  id TEXT PRIMARY KEY,
  po_line_id INTEGER NOT NULL REFERENCES purchase_order_lines(id),
  qty INTEGER NOT NULL CHECK (qty > 0),
  lot_id INTEGER NOT NULL REFERENCES lots(id),
  received_at TEXT NOT NULL,
  received_by TEXT NOT NULL,
  inspection_id INTEGER REFERENCES inspections(id),
  note TEXT NOT NULL DEFAULT '',
  idempotency_key TEXT UNIQUE
);
CREATE INDEX IF NOT EXISTS idx_receipts_po_line ON receipts(po_line_id);

CREATE TABLE IF NOT EXISTS stock_ledger (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  item_id TEXT NOT NULL REFERENCES items(id),
  lot_id INTEGER NOT NULL REFERENCES lots(id),
  bucket TEXT NOT NULL CHECK (bucket IN ('available','quarantine','hold','rejected')),
  qty_delta INTEGER NOT NULL CHECK (qty_delta <> 0),
  reason TEXT NOT NULL,
  ref_type TEXT NOT NULL DEFAULT '',
  ref_id TEXT NOT NULL DEFAULT '',
  actor_id TEXT NOT NULL DEFAULT '',
  occurred_at TEXT NOT NULL,
  event_key TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_ledger_lot_bucket ON stock_ledger(lot_id, bucket);
CREATE INDEX IF NOT EXISTS idx_ledger_item ON stock_ledger(item_id, bucket);
CREATE INDEX IF NOT EXISTS idx_ledger_event_key ON stock_ledger(event_key);

CREATE TABLE IF NOT EXISTS reservations (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  work_order_id TEXT NOT NULL REFERENCES work_orders(id),
  item_id TEXT NOT NULL REFERENCES items(id),
  lot_id INTEGER NOT NULL REFERENCES lots(id),
  qty INTEGER NOT NULL CHECK (qty > 0),
  status TEXT NOT NULL CHECK (status IN ('active','consumed','released')),
  created_at TEXT NOT NULL,
  created_by TEXT,
  consumed_at TEXT,
  released_at TEXT
);
CREATE INDEX IF NOT EXISTS idx_reservations_wo ON reservations(work_order_id, item_id, status);

CREATE TABLE IF NOT EXISTS work_order_inputs (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  work_order_id TEXT NOT NULL REFERENCES work_orders(id),
  lot_id INTEGER NOT NULL REFERENCES lots(id),
  item_id TEXT NOT NULL REFERENCES items(id),
  qty INTEGER NOT NULL CHECK (qty > 0),
  issued_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS operation_reports (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  operation_id INTEGER NOT NULL REFERENCES work_order_operations(id),
  work_order_id TEXT NOT NULL REFERENCES work_orders(id),
  qty_good INTEGER NOT NULL CHECK (qty_good >= 0),
  qty_scrap INTEGER NOT NULL DEFAULT 0 CHECK (qty_scrap >= 0),
  reported_at TEXT NOT NULL,
  reported_by TEXT NOT NULL,
  note TEXT NOT NULL DEFAULT '',
  idempotency_key TEXT UNIQUE
);

CREATE TABLE IF NOT EXISTS rework_records (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  work_order_id TEXT NOT NULL REFERENCES work_orders(id),
  inspection_id INTEGER NOT NULL REFERENCES inspections(id),
  qty INTEGER NOT NULL CHECK (qty > 0),
  status TEXT NOT NULL CHECK (status IN ('open','completed')),
  created_at TEXT NOT NULL,
  completed_at TEXT,
  completed_by TEXT
);

CREATE TABLE IF NOT EXISTS shipments (
  id TEXT PRIMARY KEY,
  order_id TEXT NOT NULL REFERENCES orders(id),
  shipped_at TEXT NOT NULL,
  shipped_by TEXT NOT NULL,
  status TEXT NOT NULL DEFAULT 'shipped',
  note TEXT NOT NULL DEFAULT '',
  idempotency_key TEXT UNIQUE
);
CREATE TABLE IF NOT EXISTS shipment_lines (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  shipment_id TEXT NOT NULL REFERENCES shipments(id) ON DELETE CASCADE,
  order_line_id INTEGER NOT NULL REFERENCES order_lines(id),
  qty INTEGER NOT NULL CHECK (qty > 0)
);
CREATE TABLE IF NOT EXISTS shipment_allocations (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  shipment_id TEXT NOT NULL REFERENCES shipments(id) ON DELETE CASCADE,
  order_line_id INTEGER NOT NULL REFERENCES order_lines(id),
  lot_id INTEGER NOT NULL REFERENCES lots(id),
  qty INTEGER NOT NULL CHECK (qty > 0)
);

CREATE TABLE IF NOT EXISTS mrp_runs (
  id TEXT PRIMARY KEY,
  run_no INTEGER NOT NULL,
  created_at TEXT NOT NULL,
  created_by TEXT,
  business_at TEXT NOT NULL,
  input_hash TEXT NOT NULL,
  notes TEXT NOT NULL DEFAULT '',
  policy_json TEXT NOT NULL DEFAULT '{}'
);
CREATE TABLE IF NOT EXISTS mrp_rows (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  run_id TEXT NOT NULL REFERENCES mrp_runs(id) ON DELETE CASCADE,
  item_id TEXT NOT NULL REFERENCES items(id),
  bucket_at TEXT NOT NULL,
  gross_req INTEGER NOT NULL,
  safety_stock INTEGER NOT NULL DEFAULT 0,
  on_hand INTEGER NOT NULL DEFAULT 0,
  reserved INTEGER NOT NULL DEFAULT 0,
  quarantine INTEGER NOT NULL DEFAULT 0,
  inbound_qty INTEGER NOT NULL DEFAULT 0,
  released_supply INTEGER NOT NULL DEFAULT 0,
  shortage INTEGER NOT NULL DEFAULT 0,
  net_req INTEGER NOT NULL DEFAULT 0,
  planned_receipt INTEGER NOT NULL DEFAULT 0,
  planned_release_at TEXT,
  projected_balance INTEGER NOT NULL DEFAULT 0,
  expedite INTEGER NOT NULL DEFAULT 0,
  sources_json TEXT NOT NULL DEFAULT '[]',
  supplies_json TEXT NOT NULL DEFAULT '[]'
);
CREATE INDEX IF NOT EXISTS idx_mrp_rows_run ON mrp_rows(run_id, item_id, bucket_at);
CREATE TABLE IF NOT EXISTS mrp_suggestions (
  id TEXT PRIMARY KEY,
  run_id TEXT NOT NULL REFERENCES mrp_runs(id) ON DELETE CASCADE,
  row_id INTEGER REFERENCES mrp_rows(id),
  item_id TEXT NOT NULL REFERENCES items(id),
  kind TEXT NOT NULL CHECK (kind IN ('make','buy')),
  qty INTEGER NOT NULL CHECK (qty > 0),
  qty_converted INTEGER NOT NULL DEFAULT 0 CHECK (qty_converted >= 0),
  need_at TEXT NOT NULL,
  release_at TEXT NOT NULL,
  expedite INTEGER NOT NULL DEFAULT 0,
  status TEXT NOT NULL CHECK (status IN ('open','partial','converted','dismissed')),
  converted_doc_type TEXT NOT NULL DEFAULT '',
  converted_doc_id TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL,
  source_row_id INTEGER,
  reason TEXT NOT NULL DEFAULT '',
  CHECK (qty_converted <= qty)
);

CREATE TABLE IF NOT EXISTS planning_cases (
  id TEXT PRIMARY KEY,
  name TEXT NOT NULL,
  kind TEXT NOT NULL CHECK (kind IN ('downtime','material_delay','urgent_order')),
  base_plan_id TEXT,
  base_snapshot_json TEXT NOT NULL,
  snapshot_json TEXT NOT NULL,
  changes_json TEXT NOT NULL DEFAULT '{}',
  state_version INTEGER NOT NULL,
  status TEXT NOT NULL DEFAULT 'open' CHECK (status IN ('open','closed','discarded')),
  created_at TEXT NOT NULL,
  created_by TEXT
);
CREATE TABLE IF NOT EXISTS supplier_delay_cases (
  id TEXT PRIMARY KEY,
  po_line_id INTEGER NOT NULL REFERENCES purchase_order_lines(id),
  item_id TEXT NOT NULL,
  po_id TEXT NOT NULL,
  qty_open INTEGER NOT NULL,
  old_promised_at TEXT NOT NULL,
  new_promised_at TEXT NOT NULL,
  baseline_run_id TEXT NOT NULL DEFAULT '',
  preview_json TEXT NOT NULL,
  affected_order_ids TEXT NOT NULL DEFAULT '[]',
  state_version INTEGER NOT NULL,
  status TEXT NOT NULL CHECK (status IN ('open','executed','dismissed')),
  executed_option TEXT NOT NULL DEFAULT '',
  executed_at TEXT,
  execution_note TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL,
  created_by TEXT
);
CREATE TABLE IF NOT EXISTS solve_jobs (
  id TEXT PRIMARY KEY,
  batch_id TEXT NOT NULL DEFAULT '',
  method TEXT NOT NULL CHECK (method IN ('fcfs','edd','spt','cpsat')),
  case_id TEXT REFERENCES planning_cases(id),
  base_plan_id TEXT,
  state_version INTEGER NOT NULL,
  snapshot_json TEXT NOT NULL,
  status TEXT NOT NULL CHECK (status IN ('queued','running','succeeded','failed','cancelled','interrupted')),
  progress INTEGER NOT NULL DEFAULT 0,
  error TEXT NOT NULL DEFAULT '',
  candidate_id TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL,
  started_at TEXT,
  finished_at TEXT,
  created_by TEXT
);
CREATE TABLE IF NOT EXISTS schedule_candidates (
  id TEXT PRIMARY KEY,
  batch_id TEXT NOT NULL DEFAULT '',
  case_id TEXT REFERENCES planning_cases(id),
  base_plan_id TEXT,
  method TEXT NOT NULL CHECK (method IN ('fcfs','edd','spt','cpsat')),
  state_version INTEGER NOT NULL,
  snapshot_json TEXT NOT NULL,
  result_json TEXT NOT NULL,
  status TEXT NOT NULL,
  feasible INTEGER NOT NULL DEFAULT 0,
  optimal INTEGER NOT NULL DEFAULT 0,
  weighted_tardiness INTEGER,
  makespan INTEGER,
  solve_ms INTEGER NOT NULL DEFAULT 0,
  created_at TEXT NOT NULL,
  created_by TEXT,
  NAME TEXT NOT NULL DEFAULT '',
  source_job_id TEXT NOT NULL DEFAULT '',
  status_note TEXT NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS plan_versions (
  id TEXT PRIMARY KEY,
  version_no INTEGER NOT NULL,
  name TEXT NOT NULL,
  method TEXT NOT NULL,
  snapshot_json TEXT NOT NULL,
  assignments_json TEXT NOT NULL,
  metrics_json TEXT NOT NULL,
  state_version INTEGER NOT NULL,
  is_current INTEGER NOT NULL DEFAULT 0,
  published_at TEXT NOT NULL,
  published_by TEXT,
  source_candidate_id TEXT,
  notes TEXT NOT NULL DEFAULT '',
  UNIQUE (version_no)
);
CREATE UNIQUE INDEX IF NOT EXISTS one_current_plan_version
  ON plan_versions(is_current) WHERE is_current = 1;
CREATE TABLE IF NOT EXISTS plan_assignments (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  plan_version_id TEXT NOT NULL REFERENCES plan_versions(id) ON DELETE CASCADE,
  task_id TEXT NOT NULL,
  operation_id INTEGER,
  work_order_id TEXT NOT NULL,
  order_id TEXT NOT NULL,
  item_id TEXT NOT NULL,
  machine_id TEXT NOT NULL,
  start_min INTEGER NOT NULL,
  end_min INTEGER NOT NULL,
  start_at TEXT NOT NULL,
  end_at TEXT NOT NULL,
  locked INTEGER NOT NULL DEFAULT 0,
  UNIQUE (plan_version_id, task_id)
);

CREATE TABLE IF NOT EXISTS audit_logs (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  actor_id TEXT NOT NULL,
  at TEXT NOT NULL,
  action TEXT NOT NULL,
  entity_type TEXT NOT NULL,
  entity_id TEXT NOT NULL,
  detail_json TEXT NOT NULL DEFAULT '{}'
);
CREATE INDEX IF NOT EXISTS idx_audit_at ON audit_logs(at);

CREATE TABLE IF NOT EXISTS import_batches (
  id TEXT PRIMARY KEY,
  kind TEXT NOT NULL,
  filename TEXT NOT NULL DEFAULT '',
  content_hash TEXT NOT NULL,
  idempotency_key TEXT NOT NULL,
  status TEXT NOT NULL CHECK (status IN ('invalid','previewed','committed','stale')),
  rows_json TEXT NOT NULL DEFAULT '[]',
  errors_json TEXT NOT NULL DEFAULT '[]',
  created_at TEXT NOT NULL,
  created_by TEXT,
  state_version INTEGER NOT NULL DEFAULT 0,
  committed_at TEXT,
  receipt_json TEXT NOT NULL DEFAULT '{}',
  UNIQUE (kind, idempotency_key)
);
CREATE TABLE IF NOT EXISTS idempotency_receipts (
  key TEXT PRIMARY KEY,
  action TEXT NOT NULL,
  response_json TEXT NOT NULL,
  created_at TEXT NOT NULL
);

INSERT OR IGNORE INTO schema_migrations(version, applied_at) VALUES (1, '2027-03-01T00:00:00Z');
