package linepilot

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

func (s *Server) platformRoutes() {
	m := s.mux
	m.HandleFunc("GET /api/v2/healthz", s.handleV2Health)
	m.HandleFunc("GET /api/v2/readyz", s.handleV2Ready)
	m.HandleFunc("GET /api/v2/meta", s.auth("", s.handleV2Meta))
	m.HandleFunc("GET /api/v2/workspaces", s.auth("", s.handleV2ListWorkspaces))
	m.HandleFunc("POST /api/v2/workspaces", s.auth("workspace:write", s.handleV2CreateWorkspace))
	m.HandleFunc("GET /api/v2/workspaces/{id}", s.auth("", s.handleV2GetWorkspace))
	m.HandleFunc("PATCH /api/v2/workspaces/{id}", s.auth("workspace:write", s.handleV2UpdateWorkspace))
	m.HandleFunc("POST /api/v2/workspaces/{id}/clone", s.auth("workspace:write", s.handleV2CloneWorkspace))
	m.HandleFunc("GET /api/v2/workspaces/{id}/versions", s.auth("", s.handleV2ListVersions))
	m.HandleFunc("POST /api/v2/workspaces/{id}/versions", s.auth("workspace:write", s.handleV2CreateVersion))
	m.HandleFunc("GET /api/v2/workspaces/{id}/events", s.auth("", s.handleV2WorkspaceEvents))
	m.HandleFunc("GET /api/v2/versions/{id}", s.auth("", s.handleV2GetVersion))
	m.HandleFunc("PATCH /api/v2/versions/{id}", s.auth("workspace:write", s.handleV2RenameVersion))
	m.HandleFunc("POST /api/v2/versions/{id}/discard", s.auth("workspace:write", s.handleV2DiscardVersion))
	m.HandleFunc("POST /api/v2/versions/{id}/replay", s.auth("workspace:write", s.handleV2ReplayVersion))
	m.HandleFunc("GET /api/v2/versions/{id}/diff", s.auth("", s.handleV2DiffVersion))
	m.HandleFunc("GET /api/v2/versions/{id}/impact", s.auth("", s.handleV2Impact))
	m.HandleFunc("POST /api/v2/workspaces/{id}/versions/{vid}/runs", s.auth("analysis:run", s.handleV2CreateRun))
	m.HandleFunc("GET /api/v2/jobs", s.auth("", s.handleV2ListJobs))
	m.HandleFunc("GET /api/v2/jobs/{id}", s.auth("", s.handleV2JobDetail))
	m.HandleFunc("POST /api/v2/jobs/{id}/cancel", s.auth("analysis:run", s.handleV2CancelJob))
	m.HandleFunc("GET /api/v2/jobs/{id}/events", s.auth("", s.handleV2JobEvents))
	m.HandleFunc("GET /api/v2/events", s.auth("", s.handleV2SSE))
	m.HandleFunc("GET /api/v2/metrics", s.auth("", s.handleV2Metrics))
	m.HandleFunc("GET /api/v2/imports/{id}", s.auth("", s.handleV2GetImport))
	m.HandleFunc("POST /api/v2/workspaces/{id}/imports/preview", s.auth("import:write", s.handleV2ImportPreview))
	m.HandleFunc("POST /api/v2/imports/{id}/commit", s.auth("import:write", s.handleV2ImportCommit))
	m.HandleFunc("POST /api/v2/imports/{id}/discard", s.auth("import:write", s.handleV2ImportDiscard))
	m.HandleFunc("POST /api/v2/jobs/{id}/approve", s.auth("decision:approve", s.handleV2ApproveJob))
	m.HandleFunc("GET /api/v2/approvals", s.auth("", s.handleV2ListApprovals))
}

func (s *Server) platform() *Platform { return s.manager.platform }

func (s *Server) handleV2Health(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, map[string]any{"ok": true, "service": "linepilot-v2", "version": "v5.0", "time": nowStamp(), "offline": true, "llm_calls": 0})
}
func (s *Server) handleV2Ready(w http.ResponseWriter, r *http.Request) {
	if s.platform() == nil {
		writeJSON(w, 503, map[string]any{"ready": false, "error": "platform not initialized"})
		return
	}
	if err := s.platform().DB.PingContext(r.Context()); err != nil {
		writeJSON(w, 503, map[string]any{"ready": false, "error": "platform database not ready"})
		return
	}
	var none int
	if err := s.platform().DB.QueryRowContext(r.Context(), `SELECT 1`).Scan(&none); err != nil {
		writeJSON(w, 503, map[string]any{"ready": false, "error": err.Error()})
		return
	}
	writeJSON(w, 200, map[string]any{"ready": true, "workers": s.platform().Workers, "agent_workers": s.platform().AgentWorkers, "storage": "sqlite", "time": nowStamp()})
}
func (s *Server) handleV2Meta(w http.ResponseWriter, r *http.Request, _ *User) {
	writeJSON(w, 200, map[string]any{"name": "LinePilot 企业运营仿真与智能决策平台", "version": "v5.0", "offline": true, "real_model_calls": 0, "embedding_calls": 0, "llm_mode": "offline-rule", "storage": "sqlite-local", "enhanced_mode": "not_ready_see_docs", "worker_count": s.platform().Workers, "capabilities": []string{"workspaces", "immutable_versions", "imports", "forecast", "replenishment", "simpy", "risk", "agent-offline", "mcp-stdio", "graph-retrieval"}})
}

func (s *Server) handleV2ListWorkspaces(w http.ResponseWriter, r *http.Request, _ *User) {
	ws, err := s.platform().ListWorkspaces(r.Context())
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"workspaces": ws})
}
func (s *Server) handleV2CreateWorkspace(w http.ResponseWriter, r *http.Request, u *User) {
	var in struct {
		Name        string `json:"name"`
		Description string `json:"description"`
		Template    string `json:"template"`
	}
	if err := decodeBody(w, r, &in); err != nil {
		writeError(w, err)
		return
	}
	wsp, err := s.platform().CreateWorkspace(r.Context(), u.ID, in.Name, in.Description, in.Template)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, 201, map[string]any{"workspace": wsp})
}
func (s *Server) handleV2GetWorkspace(w http.ResponseWriter, r *http.Request, _ *User) {
	id := r.PathValue("id")
	wspace, err := s.platform().GetWorkspace(r.Context(), id)
	if err != nil {
		writeError(w, err)
		return
	}
	vs, _ := s.platform().ListVersions(r.Context(), id)
	jobs, _ := s.platform().ListPlatformJobs(r.Context(), id, 20)
	writeJSON(w, 200, map[string]any{"workspace": wspace, "versions": vs, "jobs": jobs})
}
func (s *Server) handleV2UpdateWorkspace(w http.ResponseWriter, r *http.Request, _ *User) {
	var in struct {
		Name        string `json:"name"`
		Description string `json:"description"`
		Archived    *bool  `json:"archived"`
	}
	if err := decodeBody(w, r, &in); err != nil {
		writeError(w, err)
		return
	}
	if err := s.platform().UpdateWorkspace(r.Context(), "", r.PathValue("id"), in.Name, in.Description, in.Archived); err != nil {
		writeError(w, err)
		return
	}
	ws, err := s.platform().GetWorkspace(r.Context(), r.PathValue("id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"workspace": ws})
}
func (s *Server) handleV2CloneWorkspace(w http.ResponseWriter, r *http.Request, u *User) {
	ws, err := s.platform().CloneWorkspace(r.Context(), u.ID, r.PathValue("id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, 201, map[string]any{"workspace": ws})
}
func (s *Server) handleV2ListVersions(w http.ResponseWriter, r *http.Request, _ *User) {
	ws, err := s.platform().GetWorkspace(r.Context(), r.PathValue("id"))
	if err != nil {
		writeError(w, err)
		return
	}
	vs, err := s.platform().ListVersions(r.Context(), ws.ID)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"workspace_id": ws.ID, "versions": vs})
}
func (s *Server) handleV2CreateVersion(w http.ResponseWriter, r *http.Request, u *User) {
	var in struct {
		ParentID string           `json:"parent_id"`
		Label    string           `json:"label"`
		Note     string           `json:"note"`
		Ops      []map[string]any `json:"ops"`
	}
	if err := decodeBody(w, r, &in); err != nil {
		writeError(w, err)
		return
	}
	ws, err := s.platform().GetWorkspace(r.Context(), r.PathValue("id"))
	if err != nil {
		writeError(w, err)
		return
	}
	parent := in.ParentID
	if parent == "" {
		parent = ws.HeadVersionID
	}
	if parent == "" {
		writeError(w, E(409, "no_parent", "没有可用的父版本，请先导入数据"))
		return
	}
	v, err := s.platform().CreateBranch(r.Context(), u.ID, ws.ID, parent, in.Label, in.Note, in.Ops)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, 201, map[string]any{"version": v})
}
func (s *Server) handleV2GetVersion(w http.ResponseWriter, r *http.Request, _ *User) {
	v, d, _, err := s.platform().LoadVersionRow(r.Context(), r.PathValue("id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"version": v, "data": d, "capabilities": []Capability{d.SalesCapability(), d.MfgCapability()}})
}
func (s *Server) handleV2RenameVersion(w http.ResponseWriter, r *http.Request, u *User) {
	var in struct {
		Label string `json:"label"`
		Note  string `json:"note"`
	}
	if err := decodeBody(w, r, &in); err != nil {
		writeError(w, err)
		return
	}
	if err := s.platform().RenameVersion(r.Context(), u.ID, r.PathValue("id"), in.Label, in.Note); err != nil {
		writeError(w, err)
		return
	}
	v, _, _, err := s.platform().LoadVersionRow(r.Context(), r.PathValue("id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"version": v})
}
func (s *Server) handleV2DiscardVersion(w http.ResponseWriter, r *http.Request, u *User) {
	if err := s.platform().ArchiveVersion(r.Context(), u.ID, r.PathValue("id")); err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "discarded": r.PathValue("id"), "actor": u.ID})
}
func (s *Server) handleV2ReplayVersion(w http.ResponseWriter, r *http.Request, u *User) {
	v, err := s.platform().ReplayVersion(r.Context(), u.ID, r.PathValue("id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, 201, map[string]any{"version": v})
}
func (s *Server) handleV2DiffVersion(w http.ResponseWriter, r *http.Request, _ *User) {
	id := r.PathValue("id")
	against := r.URL.Query().Get("against")
	if against == "" {
		vs, _, _, err := s.platform().LoadVersionRow(r.Context(), id)
		if err != nil {
			writeError(w, err)
			return
		}
		against = vs.ParentID
		if against == "" {
			writeError(w, E(400, "against_required", "根版本没有父版本，请显式给出 against 查询参数"))
			return
		}
	}
	d, err := s.platform().DiffVersions(r.Context(), against, id)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, 200, d)
}
func (s *Server) handleV2CreateRun(w http.ResponseWriter, r *http.Request, u *User) {
	var in struct {
		Kind           string         `json:"kind"`
		Params         map[string]any `json:"params"`
		IdempotencyKey string         `json:"idempotency_key"`
		TimeoutSec     int            `json:"timeout_sec"`
		Reuse          bool           `json:"reuse"`
		ParentJobID    string         `json:"parent_job_id"`
	}
	if err := decodeBody(w, r, &in); err != nil {
		writeError(w, err)
		return
	}
	allowed := map[string]bool{"dataset_summary": true, "forecast": true, "replenish": true, "simulate_sales": true, "risk_sales": true, "manufacturing_plan": true, "simulate_manufacturing": true, "compare_manufacturing": true, "agent_decision": true, "diagnostic_pause": true}
	if !allowed[in.Kind] {
		writeError(w, E(400, "unknown_run_kind", "未知任务类型："+in.Kind))
		return
	}
	j, reused, err := s.platform().CreatePlatformJob(r.Context(), u.ID, u.Role, r.PathValue("id"), r.PathValue("vid"), in.Kind, strings.TrimSpace(in.IdempotencyKey), in.Params, in.TimeoutSec, in.Reuse, strings.TrimSpace(in.ParentJobID))
	if err != nil {
		writeError(w, err)
		return
	}
	status := 202
	if reused {
		status = 200
	}
	writeJSON(w, status, map[string]any{"job": j, "reused": reused})
}
func (s *Server) handleV2ListJobs(w http.ResponseWriter, r *http.Request, _ *User) {
	lim, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	jobs, err := s.platform().ListPlatformJobs(r.Context(), r.URL.Query().Get("workspace_id"), lim)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"jobs": jobs})
}
func (s *Server) handleV2JobDetail(w http.ResponseWriter, r *http.Request, _ *User) {
	d, err := s.platform().GetPlatformJobDetail(r.Context(), r.PathValue("id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, 200, d)
}
func (s *Server) handleV2CancelJob(w http.ResponseWriter, r *http.Request, u *User) {
	j, err := s.platform().CancelPlatformJob(r.Context(), u.ID, r.PathValue("id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"job": j})
}
func (s *Server) handleV2JobEvents(w http.ResponseWriter, r *http.Request, _ *User) {
	id := r.PathValue("id")
	j, err := s.platform().GetPlatformJob(r.Context(), id)
	if err != nil {
		writeError(w, err)
		return
	}
	after := queryInt64(r.URL.Query().Get("after"))
	ev, err := s.platform().ListPlatformEvents(r.Context(), j.WorkspaceID, after, 500, id)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"job_id": id, "events": ev})
}
func (s *Server) handleV2WorkspaceEvents(w http.ResponseWriter, r *http.Request, _ *User) {
	after := queryInt64(r.URL.Query().Get("after"))
	ev, err := s.platform().ListPlatformEvents(r.Context(), r.PathValue("id"), after, 500, "")
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"workspace_id": r.PathValue("id"), "events": ev})
}
func queryInt64(s string) int64 { n, _ := strconv.ParseInt(s, 10, 64); return n }
func (s *Server) handleV2SSE(w http.ResponseWriter, r *http.Request, _ *User) {
	wid := r.URL.Query().Get("workspace_id")
	if wid == "" {
		writeError(w, E(400, "workspace_required", "SSE 需要 workspace_id"))
		return
	}
	fl, ok := w.(http.Flusher)
	if !ok {
		writeError(w, E(500, "stream_unsupported", "流式响应不可用"))
		return
	}
	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	after := queryInt64(r.URL.Query().Get("after"))
	ticker := time.NewTicker(400 * time.Millisecond)
	defer ticker.Stop()
	first := true
	for {
		evs, err := s.platform().ListPlatformEvents(r.Context(), wid, after, 500, "")
		if err != nil {
			break
		}
		for _, e := range evs {
			raw, _ := json.Marshal(map[string]any{"seq": e.Seq, "kind": e.Kind, "message": e.Message, "at": e.At, "job_id": e.JobID})
			fmt.Fprintf(w, "id: %d\nevent: %s\ndata: %s\n\n", e.Seq, e.Kind, string(raw))
			after = e.Seq
		}
		if len(evs) > 0 || first {
			fl.Flush()
			first = false
		}
		select {
		case <-r.Context().Done():
			return
		case <-ticker.C:
		}
	}
}
func (s *Server) handleV2Metrics(w http.ResponseWriter, r *http.Request, _ *User) {
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	w.WriteHeader(200)
	_, _ = w.Write([]byte(s.platform().Metrics()))
}
