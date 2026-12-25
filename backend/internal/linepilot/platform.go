package linepilot

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

//go:embed platform_schema.sql
var platformSchemaSQL string

// Platform owns the V2+ "decision platform" domain: workspaces, immutable data
// versions, imports, jobs and events. It is a separate SQLite file from the V1
// execution ledger. A simulation or branch can never mutate the execution ledger.
type Platform struct {
	DB           *sql.DB
	Path         string
	Manager      *Manager
	Solver       SolverConfig
	EnginePath   string
	AgentPath    string
	Workers      int
	AgentWorkers int
	ctx          context.Context
	cancel       context.CancelFunc
	wg           sync.WaitGroup
	wake         chan struct{}
	agentWake    chan struct{}
	mu           sync.Mutex
	jobCancels   map[string]context.CancelFunc
	startedAt    time.Time
	workerSeq    int
}

func openPlatformDB(path string) (*sql.DB, error) {
	if strings.TrimSpace(path) == "" {
		return nil, fmt.Errorf("platform database path is empty")
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", sqliteDSN(abs))
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(8)
	db.SetMaxIdleConns(4)
	db.SetConnMaxLifetime(30 * time.Minute)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("open platform sqlite: %w", err)
	}
	if _, err := db.ExecContext(ctx, platformSchemaSQL); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("apply platform schema: %w", err)
	}
	if _, err := db.Exec(`INSERT OR IGNORE INTO platform_meta(key,value) VALUES('schema_version','1')`); err != nil {
		_ = db.Close()
		return nil, err
	}
	if err := migratePlatformDB(ctx, db); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("migrate platform schema: %w", err)
	}
	_, _ = db.Exec(`INSERT OR REPLACE INTO platform_meta(key,value) VALUES('schema_version','2')`)
	return db, nil
}

func NewPlatform(registryPath string, m *Manager) (*Platform, error) {
	dir := filepath.Dir(registryPath)
	db, err := openPlatformDB(filepath.Join(dir, "platform-v2.db"))
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	p := &Platform{DB: db, Path: filepath.Join(dir, "platform-v2.db"), Manager: m, Solver: m.solver, EnginePath: platformEnginePath(m), AgentPath: platformAgentPath(m), Workers: 4, AgentWorkers: 4, ctx: ctx, cancel: cancel, wake: make(chan struct{}, 1), agentWake: make(chan struct{}, 1), jobCancels: make(map[string]context.CancelFunc), startedAt: time.Now()}
	if err := p.recoverJobs(context.Background()); err != nil {
		_ = db.Close()
		cancel()
		return nil, err
	}
	for i := 0; i < p.Workers; i++ {
		p.wg.Add(1)
		go p.workerLoop(i+1, false)
	}
	for i := 0; i < p.AgentWorkers; i++ {
		p.wg.Add(1)
		go p.workerLoop(i+1, true)
	}
	return p, nil
}

func platformEnginePath(m *Manager) string {
	if v := os.Getenv("LINE_PILOT_DECISION_SCRIPT"); v != "" {
		return v
	}
	return filepath.Join(filepath.Dir(m.solver.Script), "decision_engine.py")
}
func platformAgentPath(m *Manager) string {
	if v := os.Getenv("LINE_PILOT_AGENT_SCRIPT"); v != "" {
		return v
	}
	return filepath.Join(filepath.Dir(m.solver.Script), "..", "agents", "workflow.py")
}

func (p *Platform) Close() {
	if p == nil {
		return
	}
	p.cancel()
	p.mu.Lock()
	for _, c := range p.jobCancels {
		c()
	}
	p.mu.Unlock()
	p.wg.Wait()
	_ = p.DB.Close()
}

func (p *Platform) wakeWorker() {
	// Notify both pools: a new compute job should wake a solver slot, and a
	// new agent job (or a child result) should wake an orchestrator slot.
	select {
	case p.wake <- struct{}{}:
	default:
	}
	if p.agentWake != nil {
		select {
		case p.agentWake <- struct{}{}:
		default:
		}
	}
}

func nowStamp() string { return time.Now().UTC().Format(time.RFC3339Nano) }

func newPlatformID(prefix string) (string, error) {
	b := make([]byte, 4)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return fmt.Sprintf("%s-%s-%s", prefix, time.Now().UTC().Format("01021504"), hex.EncodeToString(b)), nil
}

func platformHash(v any) string {
	raw, _ := json.Marshal(v)
	h := sha256.Sum256(raw)
	return hex.EncodeToString(h[:])
}

// ---- workspace & version persistence ----

func scanVersionSummary(sc interface{ Scan(...any) error }, headID string) (VersionSummary, error) {
	var v VersionSummary
	var dataRaw, changesRaw, assumptionsRaw, note, parent, kind, summary, status, createdBy, algo string
	var wsID string
	var createdAt string
	err := sc.Scan(&v.ID, &wsID, &parent, &v.Label, &note, &kind, &v.Domain, &v.ContentHash, &summary, &changesRaw, &assumptionsRaw, &status, &createdAt, &createdBy, &algo, &dataRaw)
	if err != nil {
		return v, err
	}
	v.WorkspaceID, v.ParentID, v.Note, v.Kind, v.ChangeSummary, v.Status, v.CreatedAt, v.CreatedBy, v.AlgorithmVersion = wsID, parent, note, kind, summary, status, createdAt, createdBy, algo
	v.IsHead = v.ID == headID
	_ = json.Unmarshal([]byte(changesRaw), &v.Changes)
	var d WorkspaceData
	_ = json.Unmarshal([]byte(dataRaw), &d)
	v.Counts = dataCounts(&d)
	return v, nil
}

func dataCounts(d *WorkspaceData) map[string]int {
	return map[string]int{"sales_history": len(d.SalesHistory), "inventory": len(d.Inventory), "inbound": len(d.Inbound), "items": len(d.Items), "bom": len(d.BOM), "orders": len(d.Orders), "open_pos": len(d.OpenPOs), "routes": len(d.Routes), "shifts": len(d.Shifts), "machines": len(d.Machines), "downtime": len(d.Downtime), "documents": len(d.Documents)}
}

func (p *Platform) ListWorkspaces(ctx context.Context) ([]PlatformWorkspace, error) {
	rows, err := p.DB.QueryContext(ctx, `SELECT w.id,w.name,w.description,w.template,w.created_at,w.created_by,w.archived,w.head_version_id,COALESCE((SELECT COUNT(*) FROM workspace_versions v WHERE v.workspace_id=w.id AND v.status='active'),0) FROM workspaces w ORDER BY w.archived, w.created_at DESC, w.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PlatformWorkspace{}
	for rows.Next() {
		var w PlatformWorkspace
		var archived int
		if err := rows.Scan(&w.ID, &w.Name, &w.Description, &w.Template, &w.CreatedAt, &w.CreatedBy, &archived, &w.HeadVersionID, &w.VersionCount); err != nil {
			return nil, err
		}
		w.Archived = archived != 0
		if w.HeadVersionID != "" {
			if d, err := p.LoadVersionData(ctx, w.HeadVersionID); err == nil {
				w.Domain = d.Domain()
				w.Capabilities = []Capability{d.SalesCapability(), d.MfgCapability()}
			}
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

func (p *Platform) GetWorkspace(ctx context.Context, id string) (*PlatformWorkspace, error) {
	var w PlatformWorkspace
	var archived int
	err := p.DB.QueryRowContext(ctx, `SELECT w.id,w.name,w.description,w.template,w.created_at,w.created_by,w.archived,w.head_version_id,COALESCE((SELECT COUNT(*) FROM workspace_versions v WHERE v.workspace_id=w.id AND v.status='active'),0) FROM workspaces w WHERE w.id=?`, id).Scan(&w.ID, &w.Name, &w.Description, &w.Template, &w.CreatedAt, &w.CreatedBy, &archived, &w.HeadVersionID, &w.VersionCount)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, E(404, "workspace_not_found", "工作区不存在："+id)
	}
	if err != nil {
		return nil, err
	}
	w.Archived = archived != 0
	if w.HeadVersionID != "" {
		if d, err := p.LoadVersionData(ctx, w.HeadVersionID); err == nil {
			w.Domain = d.Domain()
			w.Capabilities = []Capability{d.SalesCapability(), d.MfgCapability()}
		}
	}
	return &w, nil
}

func (p *Platform) LoadVersionData(ctx context.Context, versionID string) (*WorkspaceData, error) {
	var raw string
	err := p.DB.QueryRowContext(ctx, `SELECT data_json FROM workspace_versions WHERE id=?`, versionID).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, E(404, "version_not_found", "数据版本不存在："+versionID)
	}
	if err != nil {
		return nil, err
	}
	var d WorkspaceData
	if err := json.Unmarshal([]byte(raw), &d); err != nil {
		return nil, err
	}
	d.EnsureDefaults()
	return &d, nil
}

func (p *Platform) LoadVersionRow(ctx context.Context, versionID string) (*VersionSummary, *WorkspaceData, string, error) {
	var wsID, headID, dataRaw string
	err := p.DB.QueryRowContext(ctx, `SELECT v.workspace_id, COALESCE(w.head_version_id,''), v.data_json FROM workspace_versions v JOIN workspaces w ON w.id=v.workspace_id WHERE v.id=?`, versionID).Scan(&wsID, &headID, &dataRaw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil, "", E(404, "version_not_found", "数据版本不存在："+versionID)
	}
	if err != nil {
		return nil, nil, "", err
	}
	// Reuse the full select through a simplified scan to avoid interface tricks.
	row := p.DB.QueryRowContext(ctx, `SELECT id,workspace_id,parent_id,label,note,kind,domain,content_hash,change_summary,changes_json,assumptions_json,status,created_at,created_by,algorithm_version,data_json FROM workspace_versions WHERE id=?`, versionID)
	v, err := scanVersionSummary(row, headID)
	if err != nil {
		return nil, nil, "", err
	}
	var d WorkspaceData
	if err := json.Unmarshal([]byte(dataRaw), &d); err != nil {
		return nil, nil, "", err
	}
	d.EnsureDefaults()
	return &v, &d, headID, nil
}

func (p *Platform) ListVersions(ctx context.Context, workspaceID string) ([]VersionSummary, error) {
	tx, err := p.DB.QueryContext(ctx, `SELECT v.id,v.workspace_id,v.parent_id,v.label,v.note,v.kind,v.domain,v.content_hash,v.change_summary,v.changes_json,v.assumptions_json,v.status,v.created_at,v.created_by,v.algorithm_version,v.data_json, w.head_version_id FROM workspace_versions v JOIN workspaces w ON w.id=v.workspace_id WHERE v.workspace_id=? ORDER BY v.rowid`, workspaceID)
	if err != nil {
		return nil, err
	}
	defer tx.Close()
	out := []VersionSummary{}
	for tx.Next() {
		var v VersionSummary
		var wsID, parent, note, kind, domain, hash, summary, changes, assumptions, status, created, createdBy, algo, data, head string
		if err := tx.Scan(&v.ID, &wsID, &parent, &v.Label, &note, &kind, &domain, &hash, &summary, &changes, &assumptions, &status, &created, &createdBy, &algo, &data, &head); err != nil {
			return nil, err
		}
		v.WorkspaceID, v.ParentID, v.Note, v.Kind, v.Domain, v.ContentHash, v.ChangeSummary, v.Status, v.CreatedAt, v.CreatedBy, v.AlgorithmVersion = wsID, parent, note, kind, domain, hash, summary, status, created, createdBy, algo
		v.IsHead = v.ID == head
		_ = json.Unmarshal([]byte(changes), &v.Changes)
		var d WorkspaceData
		_ = json.Unmarshal([]byte(data), &d)
		v.Counts = dataCounts(&d)
		out = append(out, v)
	}
	return out, tx.Err()
}

func (p *Platform) InsertVersion(ctx context.Context, tx *sql.Tx, workspaceID, parentID, label, note, kind string, data *WorkspaceData, changes []VersionChange, summary, actor string) (*VersionSummary, error) {
	data.EnsureDefaults()
	raw, err := json.Marshal(data)
	if err != nil {
		return nil, err
	}
	hash := platformHash(struct {
		Data      WorkspaceData `json:"data"`
		Algorithm string        `json:"algorithm"`
	}{*data, "linepilot-v3.0"})
	changesRaw, _ := json.Marshal(changes)
	assumptionsRaw, _ := json.Marshal(data.Assumptions)
	id, err := newPlatformID("VER")
	if err != nil {
		return nil, err
	}
	created := nowStamp()
	_, err = tx.ExecContext(ctx, `INSERT INTO workspace_versions(id,workspace_id,parent_id,label,note,kind,domain,data_json,content_hash,change_summary,changes_json,assumptions_json,status,created_at,created_by,algorithm_version) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, id, workspaceID, parentID, label, note, kind, data.Domain(), string(raw), hash, summary, string(changesRaw), string(assumptionsRaw), "active", created, actor, "linepilot-v3.0")
	if err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE workspaces SET head_version_id=? WHERE id=?`, id, workspaceID); err != nil {
		return nil, err
	}
	v := &VersionSummary{ID: id, WorkspaceID: workspaceID, ParentID: parentID, Label: label, Note: note, Kind: kind, Domain: data.Domain(), ContentHash: hash, ChangeSummary: summary, Status: "active", CreatedAt: created, CreatedBy: actor, AlgorithmVersion: "linepilot-v3.0", IsHead: true, Changes: changes, Counts: dataCounts(data)}
	return v, nil
}

func (p *Platform) CreateWorkspace(ctx context.Context, actorID, name, description, template string) (*PlatformWorkspace, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, E(400, "name_required", "工作区名称不能为空")
	}
	if len([]rune(name)) > 80 {
		return nil, E(400, "name_too_long", "工作区名称最长 80 字")
	}
	if template == "" {
		template = "blank"
	}
	id, err := newPlatformID("WS")
	if err != nil {
		return nil, err
	}
	created := nowStamp()
	tx, err := p.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO workspaces(id,name,description,template,created_at,created_by) VALUES(?,?,?,?,?,?)`, id, name, description, template, created, actorID); err != nil {
		tx.Rollback()
		return nil, err
	}
	if template != "blank" {
		data, err := loadDemoWorkspaceData(template)
		if err != nil {
			tx.Rollback()
			return nil, err
		}
		v, err := p.InsertVersion(ctx, tx, id, "", "V01 · 示例数据", "由显式操作创建示例工作区；不改 V1 执行账", "demo", data, nil, "示例工作区已创建", actorID)
		_ = v
		if err != nil {
			tx.Rollback()
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return p.GetWorkspace(ctx, id)
}

func (p *Platform) CreateBranch(ctx context.Context, actorID, workspaceID, parentID, label, note string, ops []map[string]any) (*VersionSummary, error) {
	if strings.TrimSpace(label) == "" {
		label = "分支"
	}
	// Validate all ops before writing.
	base, err := p.LoadVersionData(ctx, parentID)
	if err != nil {
		return nil, err
	}
	parent, _, _, err := p.LoadVersionRow(ctx, parentID)
	if err != nil {
		return nil, err
	}
	if parent.WorkspaceID != workspaceID {
		return nil, E(409, "version_workspace_mismatch", "父版本不属于该工作区")
	}
	data, changes, err := applyVersionOps(base, ops)
	if err != nil {
		return nil, err
	}
	summary := summarizeChanges(changes)
	tx, err := p.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	v, err := p.InsertVersion(ctx, tx, workspaceID, parentID, label, note, "branch", data, changes, summary, actorID)
	if err != nil {
		tx.Rollback()
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO platform_events(workspace_id,job_id,kind,message,data_json,at) VALUES(?,?,?,?,?,?)`, workspaceID, "", "version.created", "创建分支： "+label, mustJSON(map[string]any{"version_id": v.ID, "parent_id": parentID, "changes": len(changes)}), nowStamp()); err != nil {
		tx.Rollback()
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return v, nil
}
