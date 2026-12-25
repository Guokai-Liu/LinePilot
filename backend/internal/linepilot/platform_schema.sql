-- LinePilot V2+ platform domain. This database is separate from the V1 scenario
-- execution ledgers. Forecasts/simulations never write the execution ledger.
CREATE TABLE IF NOT EXISTS platform_meta (key TEXT PRIMARY KEY, value TEXT NOT NULL);

CREATE TABLE IF NOT EXISTS workspaces (
  id TEXT PRIMARY KEY,
  name TEXT NOT NULL,
  description TEXT NOT NULL DEFAULT '',
  template TEXT NOT NULL DEFAULT 'blank',
  created_at TEXT NOT NULL,
  created_by TEXT NOT NULL,
  archived INTEGER NOT NULL DEFAULT 0,
  head_version_id TEXT NOT NULL DEFAULT '',
  settings_json TEXT NOT NULL DEFAULT '{}'
);

CREATE TABLE IF NOT EXISTS workspace_versions (
  id TEXT PRIMARY KEY,
  workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
  parent_id TEXT NOT NULL DEFAULT '',
  label TEXT NOT NULL,
  note TEXT NOT NULL DEFAULT '',
  kind TEXT NOT NULL DEFAULT 'branch' CHECK(kind IN ('import','branch','demo','replay')),
  domain TEXT NOT NULL DEFAULT 'mixed',
  data_json TEXT NOT NULL,
  content_hash TEXT NOT NULL,
  change_summary TEXT NOT NULL DEFAULT '',
  changes_json TEXT NOT NULL DEFAULT '[]',
  assumptions_json TEXT NOT NULL DEFAULT '{}',
  status TEXT NOT NULL DEFAULT 'active' CHECK(status IN ('active','archived')),
  created_at TEXT NOT NULL,
  created_by TEXT NOT NULL,
  algorithm_version TEXT NOT NULL DEFAULT 'linepilot-v3.0'
);
CREATE INDEX IF NOT EXISTS idx_pv_ws ON workspace_versions(workspace_id, created_at);
CREATE INDEX IF NOT EXISTS idx_pv_parent ON workspace_versions(parent_id);

CREATE TABLE IF NOT EXISTS platform_jobs (
  id TEXT PRIMARY KEY,
  workspace_id TEXT NOT NULL,
  version_id TEXT NOT NULL DEFAULT '',
  kind TEXT NOT NULL,
  params_json TEXT NOT NULL DEFAULT '{}',
  request_hash TEXT NOT NULL,
  idempotency_key TEXT NOT NULL DEFAULT '',
  state TEXT NOT NULL CHECK(state IN ('queued','running','succeeded','failed','cancelled','interrupted')),
  progress INTEGER NOT NULL DEFAULT 0,
  attempt INTEGER NOT NULL DEFAULT 1,
  max_attempts INTEGER NOT NULL DEFAULT 2,
  generation INTEGER NOT NULL DEFAULT 0,
  lease_owner TEXT NOT NULL DEFAULT '',
  lease_expires_at TEXT NOT NULL DEFAULT '',
  parent_job_id TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL,
  created_by TEXT NOT NULL,
  started_at TEXT NOT NULL DEFAULT '',
  finished_at TEXT NOT NULL DEFAULT '',
  error_code TEXT NOT NULL DEFAULT '',
  error_message TEXT NOT NULL DEFAULT '',
  result_json TEXT NOT NULL DEFAULT 'null',
  result_hash TEXT NOT NULL DEFAULT '',
  cancel_requested INTEGER NOT NULL DEFAULT 0,
  timeout_sec INTEGER NOT NULL DEFAULT 60,
  resume_of_job_id TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_jobs_state ON platform_jobs(state, created_at);
CREATE INDEX IF NOT EXISTS idx_jobs_ws ON platform_jobs(workspace_id, created_at);
CREATE UNIQUE INDEX IF NOT EXISTS uq_jobs_idem ON platform_jobs(workspace_id, idempotency_key) WHERE idempotency_key <> '';

CREATE TABLE IF NOT EXISTS job_attempts (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  job_id TEXT NOT NULL REFERENCES platform_jobs(id) ON DELETE CASCADE,
  attempt_no INTEGER NOT NULL,
  worker_id TEXT NOT NULL,
  generation INTEGER NOT NULL,
  state TEXT NOT NULL,
  started_at TEXT NOT NULL,
  finished_at TEXT NOT NULL DEFAULT '',
  error TEXT NOT NULL DEFAULT '',
  queue_wait_ms INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS platform_events (
  seq INTEGER PRIMARY KEY AUTOINCREMENT,
  workspace_id TEXT NOT NULL,
  job_id TEXT NOT NULL DEFAULT '',
  kind TEXT NOT NULL,
  message TEXT NOT NULL DEFAULT '',
  data_json TEXT NOT NULL DEFAULT '{}',
  at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_events_ws_seq ON platform_events(workspace_id, seq);

CREATE TABLE IF NOT EXISTS platform_imports (
  id TEXT PRIMARY KEY,
  workspace_id TEXT NOT NULL,
  status TEXT NOT NULL CHECK(status IN ('previewed','committed','invalid','discarded')),
  payload_json TEXT NOT NULL,
  preview_json TEXT NOT NULL,
  summary_json TEXT NOT NULL DEFAULT '{}',
  errors_json TEXT NOT NULL DEFAULT '[]',
  content_hash TEXT NOT NULL,
  created_at TEXT NOT NULL,
  created_by TEXT NOT NULL,
  committed_version_id TEXT NOT NULL DEFAULT '',
  committed_at TEXT NOT NULL DEFAULT '',
  idempotency_key TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_imports_ws ON platform_imports(workspace_id, created_at);

CREATE TABLE IF NOT EXISTS platform_approvals (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  workspace_id TEXT NOT NULL,
  job_id TEXT NOT NULL,
  version_id TEXT NOT NULL,
  decision TEXT NOT NULL CHECK(decision IN ('approved','rejected')),
  note TEXT NOT NULL DEFAULT '',
  params_hash TEXT NOT NULL,
  result_hash TEXT NOT NULL DEFAULT '',
  decided_by TEXT NOT NULL,
  decided_at TEXT NOT NULL
);
-- Prior versions allowed multiple conflicting approvals for one job. Before a
-- unique index can be built, the migration moves those immutable historical
-- rows here (never silently deletes history) and quarantines the job.
CREATE TABLE IF NOT EXISTS platform_approval_conflicts (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  original_id INTEGER NOT NULL,
  workspace_id TEXT NOT NULL,
  job_id TEXT NOT NULL,
  version_id TEXT NOT NULL,
  decision TEXT NOT NULL,
  note TEXT NOT NULL DEFAULT '',
  params_hash TEXT NOT NULL,
  result_hash TEXT NOT NULL DEFAULT '',
  decided_by TEXT NOT NULL,
  decided_at TEXT NOT NULL,
  reason TEXT NOT NULL,
  quarantined_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS platform_result_cache (
  cache_key TEXT PRIMARY KEY,
  workspace_id TEXT NOT NULL,
  version_id TEXT NOT NULL,
  kind TEXT NOT NULL,
  params_json TEXT NOT NULL DEFAULT '{}',
  result_json TEXT NOT NULL,
  result_hash TEXT NOT NULL,
  created_at TEXT NOT NULL,
  used_count INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_cache_lookup ON platform_result_cache(workspace_id, version_id, kind);

CREATE TABLE IF NOT EXISTS platform_artifacts (
  id TEXT PRIMARY KEY,
  workspace_id TEXT NOT NULL,
  version_id TEXT NOT NULL DEFAULT '',
  job_id TEXT NOT NULL DEFAULT '',
  kind TEXT NOT NULL,
  filename TEXT NOT NULL,
  mime TEXT NOT NULL DEFAULT 'text/plain',
  content TEXT NOT NULL,
  sha256 TEXT NOT NULL,
  created_at TEXT NOT NULL,
  created_by TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_artifacts_ws ON platform_artifacts(workspace_id, created_at);

CREATE TABLE IF NOT EXISTS mapping_templates (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  workspace_id TEXT NOT NULL,
  kind TEXT NOT NULL,
  header_sig TEXT NOT NULL,
  mapping_json TEXT NOT NULL,
  uses INTEGER NOT NULL DEFAULT 0,
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL,
  UNIQUE(workspace_id, kind, header_sig)
);
