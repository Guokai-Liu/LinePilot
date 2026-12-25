package linepilot

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

type Server struct {
	manager *Manager
	webDir  string
	mux     *http.ServeMux
}

type apiUser struct {
	*User
	Permissions []string `json:"permissions"`
}

func permissionsFor(u *User) []string {
	out := []string{"read"}
	if u == nil {
		return out
	}
	for p := range rolePermissions[u.Role] {
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}

func NewServer(manager *Manager, webDir string) *Server {
	s := &Server{manager: manager, webDir: webDir, mux: http.NewServeMux()}
	s.routes()
	return s
}

func (s *Server) Handler() http.Handler {
	return s.mux
}

func (s *Server) routes() {
	m := s.mux
	m.HandleFunc("GET /api/health", s.handleHealth)
	m.HandleFunc("GET /api/bootstrap", s.handleBootstrap)
	m.HandleFunc("POST /api/session", s.handleSession)
	m.HandleFunc("GET /api/scenarios", s.auth("", s.handleScenarios))
	m.HandleFunc("POST /api/scenarios", s.auth("scenario:write", s.handleCreateScenario))
	m.HandleFunc("POST /api/scenarios/{id}/activate", s.auth("scenario:write", s.handleActivateScenario))
	m.HandleFunc("GET /api/events", s.handleSSE)

	m.HandleFunc("GET /api/master-data", s.auth("", s.handleMasterData))
	m.HandleFunc("PATCH /api/items/{id}", s.auth("master:write", s.handleUpdateItem))
	m.HandleFunc("POST /api/boms", s.auth("master:write", s.handleCreateBOM))

	m.HandleFunc("GET /api/orders", s.auth("", s.handleListOrders))
	m.HandleFunc("POST /api/orders", s.auth("orders:write", s.handleCreateOrder))
	m.HandleFunc("PATCH /api/orders/{id}", s.auth("orders:write", s.handleUpdateOrder))
	m.HandleFunc("POST /api/orders/{id}/confirm", s.auth("orders:write", s.handleConfirmOrder))
	m.HandleFunc("POST /api/orders/{id}/cancel", s.auth("orders:write", s.handleCancelOrder))
	m.HandleFunc("POST /api/orders/{id}/ship", s.auth("shipment:write", s.handleShipOrder))
	m.HandleFunc("POST /api/urgent-orders", s.auth("orders:write", s.handleUrgentOrder))

	m.HandleFunc("GET /api/mrp/latest", s.auth("", s.handleMRPLatest))
	m.HandleFunc("GET /api/mrp/runs/{id}", s.auth("", s.handleMRPRun))
	m.HandleFunc("POST /api/mrp/run", s.auth("mrp:run", s.handleMRPRunNow))
	m.HandleFunc("POST /api/mrp/suggestions/{id}/convert", s.auth("mrp:convert", s.handleConvertSuggestion))
	m.HandleFunc("POST /api/mrp/suggestions/{id}/dismiss", s.auth("mrp:convert", s.handleDismissSuggestion))

	m.HandleFunc("GET /api/inventory", s.auth("", s.handleInventory))
	m.HandleFunc("POST /api/purchase-order-lines/{id}/receive", s.auth("receipt:write", s.handleReceivePO))
	m.HandleFunc("POST /api/inspections/{id}/result", s.auth("inspection:write", s.handleInspectionResult))
	m.HandleFunc("POST /api/rework-records/{id}/complete", s.auth("rework:complete", s.handleCompleteRework))
	m.HandleFunc("GET /api/work-orders", s.auth("", s.handleListWorkOrders))
	m.HandleFunc("POST /api/work-orders/{id}/reserve", s.auth("wo:reserve", s.handleReserveMaterials))
	m.HandleFunc("POST /api/work-orders/{id}/issue", s.auth("wo:issue", s.handleIssueMaterials))
	m.HandleFunc("POST /api/work-orders/{id}/cancel", s.auth("plan:lock", s.handleCancelWorkOrder))
	m.HandleFunc("POST /api/work-orders/{id}/lock", s.auth("plan:lock", s.handleLockWorkOrder))
	m.HandleFunc("POST /api/work-orders/{id}/operations/{seq}/start", s.auth("op:start", s.handleStartOperation))
	m.HandleFunc("POST /api/work-orders/{id}/operations/{seq}/pause", s.auth("op:pause", s.handlePauseOperation))
	m.HandleFunc("POST /api/work-orders/{id}/operations/{seq}/resume", s.auth("op:resume", s.handleResumeOperation))
	m.HandleFunc("POST /api/work-orders/{id}/operations/{seq}/report", s.auth("op:report", s.handleReportOperation))
	m.HandleFunc("POST /api/work-orders/{id}/receive-finished", s.auth("wo:receive", s.handleReceiveFinished))
	m.HandleFunc("POST /api/lots/{id}/freeze", s.auth("lot:freeze", s.handleFreezeLot))
	m.HandleFunc("POST /api/lots/{id}/unfreeze", s.auth("lot:unfreeze", s.handleUnfreezeLot))
	m.HandleFunc("GET /api/trace/lot/{id}", s.auth("", s.handleTraceLot))
	m.HandleFunc("GET /api/shipments", s.auth("", s.handleListShipments))

	m.HandleFunc("GET /api/scheduling", s.auth("", s.handleScheduling))
	m.HandleFunc("GET /api/plan-versions/{id}", s.auth("", s.handlePlanVersion))
	m.HandleFunc("GET /api/candidates/{id}", s.auth("", s.handleCandidate))
	m.HandleFunc("POST /api/schedule-batches", s.auth("schedule:run", s.handleScheduleBatch))
	m.HandleFunc("POST /api/schedule-jobs/{id}/cancel", s.auth("schedule:run", s.handleCancelJob))
	m.HandleFunc("POST /api/candidates/{id}/publish", s.auth("schedule:publish", s.handlePublishCandidate))
	m.HandleFunc("POST /api/candidates/{id}/discard", s.auth("schedule:run", s.handleDiscardCandidate))
	m.HandleFunc("POST /api/planning-cases", s.auth("planning_case:write", s.handleCreatePlanCase))
	m.HandleFunc("POST /api/disruptions/supplier-delay/preview", s.auth("planning_case:write", s.handleSupplierDelayPreview))
	m.HandleFunc("POST /api/disruptions/supplier-delay/{id}/execute", s.auth("planning_case:write", s.handleSupplierDelayExecute))
	m.HandleFunc("GET /api/analytics/summary", s.auth("", s.handleAnalyticsSummary))
	m.HandleFunc("GET /api/analytics/detail", s.auth("", s.handleAnalyticsDetail))
	m.HandleFunc("GET /api/exports/{kind}", s.auth("", s.handleExport))
	m.HandleFunc("GET /api/experiments", s.auth("", s.handleExperiments))
	m.HandleFunc("POST /api/clock/advance", s.auth("clock:advance", s.handleAdvanceClock))
	m.HandleFunc("GET /api/imports/template/{kind}", s.auth("", s.handleImportTemplate))
	m.HandleFunc("POST /api/imports/orders/preview", s.auth("imports:write", s.handleImportOrdersPreview))
	m.HandleFunc("POST /api/imports/orders/{id}/commit", s.auth("imports:write", s.handleImportOrdersCommit))

	// V2+ decision platform domain (separate versioned SQLite; never writes the V1 ledger).
	s.platformRoutes()

	// SPA static hosting and client-side route fallback.
	m.HandleFunc("/", s.handleStatic)
}

type authedHandler func(http.ResponseWriter, *http.Request, *User)

func (s *Server) auth(perm string, fn authedHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		u, _, err := s.manager.authenticate(r)
		if err != nil {
			writeError(w, err)
			return
		}
		if u == nil {
			writeError(w, E(http.StatusUnauthorized, "unauthenticated", "请先选择本地演示身份"))
			return
		}
		if perm != "" && !can(u, perm) {
			writeError(w, E(http.StatusForbidden, "forbidden", "当前身份「"+u.Title+"」无权执行此操作（需要权限 "+perm+"）"))
			return
		}
		fn(w, r, u)
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	if v != nil {
		_ = json.NewEncoder(w).Encode(v)
	}
}

func writeError(w http.ResponseWriter, err error) {
	if err == nil {
		err = E(500, "internal_error", "未知错误")
	}
	be := asBusinessError(err)
	if be.Status == 0 {
		be.Status = 500
	}
	payload := map[string]any{"error": map[string]any{"code": be.Code, "message": be.Message}}
	if len(be.Fields) > 0 {
		payload["error"].(map[string]any)["fields"] = be.Fields
	}
	writeJSON(w, be.Status, payload)
}

func decodeBody(w http.ResponseWriter, r *http.Request, dst any) error {
	if r.Body == nil {
		return E(400, "empty_body", "请求体不能为空")
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 4<<20))
	if err != nil {
		return err
	}
	if len(strings.TrimSpace(string(body))) == 0 {
		return E(400, "empty_body", "请求体不能为空")
	}
	if err := json.Unmarshal(body, dst); err != nil {
		return E(400, "invalid_json", "请求体不是合法 JSON："+err.Error())
	}
	return nil
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, map[string]any{"ok": true, "service": "linepilot", "version": "1.0.0", "time": nowUTC()})
}

func (s *Server) handleBootstrap(w http.ResponseWriter, r *http.Request) {
	u, token, err := s.manager.authenticate(r)
	if err != nil {
		writeError(w, err)
		return
	}
	if u == nil {
		sid, e := s.manager.defaultScenarioID(r.Context())
		if e != nil {
			writeError(w, e)
			return
		}
		u, token, err = s.manager.createSessionWithScenario(w, "planner", sid)
		if err != nil {
			writeError(w, err)
			return
		}
	}
	currentID, err := s.manager.scenarioForSession(r.Context(), token)
	if err != nil {
		writeError(w, err)
		return
	}
	things, err := s.manager.ListScenarios(r.Context(), currentID)
	if err != nil {
		writeError(w, err)
		return
	}
	svc, err := s.manager.openScenario(r.Context(), currentID)
	if err != nil {
		writeError(w, err)
		return
	}
	st, err := svc.state(r.Context(), svc.DB)
	if err != nil {
		writeError(w, err)
		return
	}
	users, err := s.manager.listUsers()
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{
		"user": apiUser{User: u, Permissions: permissionsFor(u)}, "users": users, "scenarios": things,
		"current_scenario_id": currentID, "state": st,
	})
}

func (s *Server) handleSession(w http.ResponseWriter, r *http.Request) {
	var in struct {
		UserID string `json:"user_id"`
	}
	if err := decodeBody(w, r, &in); err != nil {
		writeError(w, err)
		return
	}
	u, err := s.manager.switchIdentity(w, r, in.UserID)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"user": apiUser{User: u, Permissions: permissionsFor(u)}})
}

func (s *Server) handleScenarios(w http.ResponseWriter, r *http.Request, _ *User) {
	things, err := s.manager.ListScenarios(r.Context(), s.sessionScenario(r))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, 200, things)
}

func (s *Server) handleCreateScenario(w http.ResponseWriter, r *http.Request, u *User) {
	var in struct {
		Name string `json:"name"`
	}
	if err := decodeBody(w, r, &in); err != nil {
		writeError(w, err)
		return
	}
	info, err := s.manager.CreateScenario(r.Context(), in.Name, u.ID)
	if err != nil {
		writeError(w, err)
		return
	}
	if token, e := s.sessionToken(r); e == nil {
		if e := s.manager.SetSessionScenario(r.Context(), token, info.ID); e != nil {
			writeError(w, e)
			return
		}
		info.IsCurrent = true
	}
	writeJSON(w, 201, info)
}

func (s *Server) handleActivateScenario(w http.ResponseWriter, r *http.Request, _ *User) {
	token, e := s.sessionToken(r)
	if e != nil {
		writeError(w, e)
		return
	}
	info, err := s.manager.ActivateScenario(r.Context(), token, r.PathValue("id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, 200, info)
}

func (s *Server) handleSSE(w http.ResponseWriter, r *http.Request) {
	u, _, err := s.manager.authenticate(r)
	if err != nil || u == nil {
		writeError(w, E(401, "unauthenticated", "请先选择本地演示身份"))
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, E(500, "stream_unsupported", "当前连接不支持流式刷新"))
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	_, token, _ := s.manager.authenticate(r)
	sid, _ := s.manager.scenarioForSession(r.Context(), token)
	_, ch, cancel := s.manager.Hub().Subscribe()
	defer cancel()
	fmt.Fprint(w, "event: ready\ndata: {\"ok\":true}\n\n")
	flusher.Flush()
	keep := time.NewTicker(20 * time.Second)
	defer keep.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case msg, ok := <-ch:
			if !ok {
				return
			}
			// The Hub is shared for delivery efficiency; authorization stays
			// per session. Drop frames whose owning scenario differs.
			if evSid := sseEventScenario(msg); evSid != "" && evSid != sid {
				continue
			}
			fmt.Fprint(w, msg)
			flusher.Flush()
		case <-keep.C:
			fmt.Fprint(w, ": keepalive\n\n")
			flusher.Flush()
		}
	}
}

func (s *Server) sessionToken(r *http.Request) (string, error) {
	_, token, err := s.manager.authenticate(r)
	if err != nil {
		return "", err
	}
	if token == "" {
		return "", E(401, "unauthenticated", "请先选择本地演示身份")
	}
	return token, nil
}

func (s *Server) sessionScenario(r *http.Request) string {
	if token, err := s.sessionToken(r); err == nil {
		if sid, e := s.manager.scenarioForSession(r.Context(), token); e == nil {
			return sid
		}
	}
	sid, _ := s.manager.defaultScenarioID(r.Context())
	return sid
}

// svcFor routes each request to the scenario bound to that cookie. It never
// consults the legacy installation-global current pointer.
func (s *Server) svcFor(r *http.Request) *Service {
	sid := s.sessionScenario(r)
	svc, err := s.manager.openScenario(r.Context(), sid)
	if err != nil {
		if def, e := s.manager.defaultScenarioID(r.Context()); e == nil {
			if fallback, e2 := s.manager.openScenario(r.Context(), def); e2 == nil {
				return fallback
			}
		}
		panic("scenario unavailable for session: " + err.Error())
	}
	return svc
}

// sseEventScenario extracts the scenario owner from a hub frame. Hub payloads
// carry scenario_id on change events and id on scenario lifecycle events.
func sseEventScenario(msg string) string {
	for _, line := range strings.Split(msg, "\n") {
		if !strings.HasPrefix(line, "data: ") {
			continue
		}
		var d map[string]any
		if json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &d) != nil {
			return ""
		}
		if v, ok := d["scenario_id"].(string); ok && v != "" {
			return v
		}
		if v, ok := d["id"].(string); ok && v != "" {
			return v
		}
		// Change frames in old tests may lack an id; do not broadcast them.
		return ""
	}
	return ""
}

func (s *Server) handleMasterData(w http.ResponseWriter, r *http.Request, _ *User) {
	md, err := s.svcFor(r).ListMasterData(r.Context())
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, 200, md)
}

func (s *Server) handleUpdateItem(w http.ResponseWriter, r *http.Request, u *User) {
	var in ItemUpdate
	if err := decodeBody(w, r, &in); err != nil {
		writeError(w, err)
		return
	}
	it, err := s.svcFor(r).UpdateItem(r.Context(), u.ID, r.PathValue("id"), in)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, 200, it)
}

func (s *Server) handleCreateBOM(w http.ResponseWriter, r *http.Request, u *User) {
	var in struct {
		ParentItem string         `json:"parent_item"`
		Revision   string         `json:"revision"`
		Name       string         `json:"name"`
		Lines      []BomLineInput `json:"lines"`
		Activate   bool           `json:"activate"`
	}
	if err := decodeBody(w, r, &in); err != nil {
		writeError(w, err)
		return
	}
	b, err := s.svcFor(r).CreateBOMRevision(r.Context(), u.ID, in.ParentItem, in.Revision, in.Name, in.Lines, in.Activate)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, 201, b)
}

func (s *Server) handleListOrders(w http.ResponseWriter, r *http.Request, _ *User) {
	o, err := s.svcFor(r).ListOrders(r.Context())
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, 200, o)
}

func (s *Server) handleCreateOrder(w http.ResponseWriter, r *http.Request, u *User) {
	var in CreateOrderInput
	if err := decodeBody(w, r, &in); err != nil {
		writeError(w, err)
		return
	}
	o, err := s.svcFor(r).CreateOrder(r.Context(), u.ID, in)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, 201, o)
}

func (s *Server) handleUpdateOrder(w http.ResponseWriter, r *http.Request, u *User) {
	var in UpdateOrderInput
	if err := decodeBody(w, r, &in); err != nil {
		writeError(w, err)
		return
	}
	o, err := s.svcFor(r).UpdateOrder(r.Context(), u.ID, r.PathValue("id"), in)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, 200, o)
}

func (s *Server) handleConfirmOrder(w http.ResponseWriter, r *http.Request, u *User) {
	o, err := s.svcFor(r).ConfirmOrder(r.Context(), u.ID, r.PathValue("id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, 200, o)
}

func (s *Server) handleCancelOrder(w http.ResponseWriter, r *http.Request, u *User) {
	o, err := s.svcFor(r).CancelOrder(r.Context(), u.ID, r.PathValue("id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, 200, o)
}

func (s *Server) handleShipOrder(w http.ResponseWriter, r *http.Request, u *User) {
	var in ShipOrderInput
	if err := decodeBody(w, r, &in); err != nil {
		writeError(w, err)
		return
	}
	res, err := s.svcFor(r).ShipOrder(r.Context(), u.ID, r.PathValue("id"), in, r.Header.Get("Idempotency-Key"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, 200, res)
}

func (s *Server) handleUrgentOrder(w http.ResponseWriter, r *http.Request, u *User) {
	var in UrgentOrderInput
	if err := decodeBody(w, r, &in); err != nil {
		writeError(w, err)
		return
	}
	res, err := s.svcFor(r).CreateUrgentOrder(r.Context(), u.ID, in)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, 201, res)
}

func (s *Server) handleMRPLatest(w http.ResponseWriter, r *http.Request, _ *User) {
	run, err := s.svcFor(r).LatestMRPRun(r.Context())
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"run": run})
}

func (s *Server) handleMRPRun(w http.ResponseWriter, r *http.Request, _ *User) {
	run, err := s.svcFor(r).GetMRPRun(r.Context(), r.PathValue("id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, 200, run)
}

func (s *Server) handleMRPRunNow(w http.ResponseWriter, r *http.Request, u *User) {
	var in struct {
		Notes string `json:"notes"`
	}
	if err := decodeBody(w, r, &in); err != nil {
		writeError(w, err)
		return
	}
	run, err := s.svcFor(r).RunMRP(r.Context(), u.ID, in.Notes)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, 200, run)
}

func (s *Server) handleConvertSuggestion(w http.ResponseWriter, r *http.Request, u *User) {
	var in struct {
		Qty *int `json:"qty"`
	}
	if err := decodeBody(w, r, &in); err != nil {
		writeError(w, err)
		return
	}
	res, err := s.svcFor(r).ConvertSuggestion(r.Context(), u.ID, r.PathValue("id"), in.Qty)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, 200, res)
}

func (s *Server) handleDismissSuggestion(w http.ResponseWriter, r *http.Request, u *User) {
	var in struct {
		Reason string `json:"reason"`
	}
	if err := decodeBody(w, r, &in); err != nil {
		writeError(w, err)
		return
	}
	if err := s.svcFor(r).DismissSuggestion(r.Context(), u.ID, r.PathValue("id"), in.Reason); err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (s *Server) handleInventory(w http.ResponseWriter, r *http.Request, _ *User) {
	inv, err := s.svcFor(r).GetInventoryOverview(r.Context())
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, 200, inv)
}

func (s *Server) handleReceivePO(w http.ResponseWriter, r *http.Request, u *User) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, fieldsE(400, "invalid_id", "采购行 ID 无效", nil))
		return
	}
	var in ReceivePOInput
	if err := decodeBody(w, r, &in); err != nil {
		writeError(w, err)
		return
	}
	res, err := s.svcFor(r).ReceivePOLine(r.Context(), u.ID, id, in, r.Header.Get("Idempotency-Key"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, 200, res)
}

func (s *Server) handleInspectionResult(w http.ResponseWriter, r *http.Request, u *User) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, fieldsE(400, "invalid_id", "检验 ID 无效", nil))
		return
	}
	var in InspectionResultInput
	if err := decodeBody(w, r, &in); err != nil {
		writeError(w, err)
		return
	}
	res, err := s.svcFor(r).RecordInspectionResult(r.Context(), u.ID, id, in, r.Header.Get("Idempotency-Key"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, 200, res)
}

func (s *Server) handleCompleteRework(w http.ResponseWriter, r *http.Request, u *User) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, fieldsE(400, "invalid_id", "返工记录 ID 无效", nil))
		return
	}
	insp, err := s.svcFor(r).CompleteRework(r.Context(), u.ID, id)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, 200, insp)
}

func (s *Server) handleListWorkOrders(w http.ResponseWriter, r *http.Request, _ *User) {
	wos, err := s.svcFor(r).ListWorkOrders(r.Context())
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, 200, wos)
}

func (s *Server) handleReserveMaterials(w http.ResponseWriter, r *http.Request, u *User) {
	res, err := s.svcFor(r).ReserveWorkOrderMaterials(r.Context(), u.ID, r.PathValue("id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, 200, res)
}

func (s *Server) handleIssueMaterials(w http.ResponseWriter, r *http.Request, u *User) {
	res, err := s.svcFor(r).IssueWorkOrderMaterials(r.Context(), u.ID, r.PathValue("id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, 200, res)
}

func (s *Server) handleCancelWorkOrder(w http.ResponseWriter, r *http.Request, u *User) {
	if err := s.svcFor(r).CancelWorkOrder(r.Context(), u.ID, r.PathValue("id")); err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (s *Server) handleLockWorkOrder(w http.ResponseWriter, r *http.Request, u *User) {
	var in LockWorkOrderInput
	if err := decodeBody(w, r, &in); err != nil {
		writeError(w, err)
		return
	}
	if err := s.svcFor(r).SetWorkOrderLock(r.Context(), u.ID, r.PathValue("id"), in); err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

func pathSeq(r *http.Request) (int, error) {
	n, err := strconv.Atoi(r.PathValue("seq"))
	if err != nil || n <= 0 {
		return 0, fieldsE(400, "invalid_seq", "工序号无效", nil)
	}
	return n, nil
}

func (s *Server) handleStartOperation(w http.ResponseWriter, r *http.Request, u *User) {
	seq, err := pathSeq(r)
	if err != nil {
		writeError(w, err)
		return
	}
	var in struct {
		MachineID string `json:"machine_id"`
	}
	_ = json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&in)
	res, err := s.svcFor(r).StartOperation(r.Context(), u.ID, r.PathValue("id"), seq, in.MachineID)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, 200, res)
}

func (s *Server) handlePauseOperation(w http.ResponseWriter, r *http.Request, u *User) {
	seq, err := pathSeq(r)
	if err != nil {
		writeError(w, err)
		return
	}
	res, err := s.svcFor(r).PauseOperation(r.Context(), u.ID, r.PathValue("id"), seq)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, 200, res)
}

func (s *Server) handleResumeOperation(w http.ResponseWriter, r *http.Request, u *User) {
	seq, err := pathSeq(r)
	if err != nil {
		writeError(w, err)
		return
	}
	res, err := s.svcFor(r).ResumeOperation(r.Context(), u.ID, r.PathValue("id"), seq)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, 200, res)
}

func (s *Server) handleReportOperation(w http.ResponseWriter, r *http.Request, u *User) {
	seq, err := pathSeq(r)
	if err != nil {
		writeError(w, err)
		return
	}
	var in OperationReportInput
	if err := decodeBody(w, r, &in); err != nil {
		writeError(w, err)
		return
	}
	res, err := s.svcFor(r).ReportOperation(r.Context(), u.ID, r.PathValue("id"), seq, in, r.Header.Get("Idempotency-Key"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, 200, res)
}

func (s *Server) handleReceiveFinished(w http.ResponseWriter, r *http.Request, u *User) {
	res, err := s.svcFor(r).ReceiveFinishedGoods(r.Context(), u.ID, r.PathValue("id"), r.Header.Get("Idempotency-Key"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, 200, res)
}

func (s *Server) handleFreezeLot(w http.ResponseWriter, r *http.Request, u *User) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, fieldsE(400, "invalid_id", "批次 ID 无效", nil))
		return
	}
	var in struct {
		Reason string `json:"reason"`
	}
	if err := decodeBody(w, r, &in); err != nil {
		writeError(w, err)
		return
	}
	lot, err := s.svcFor(r).SetLotFrozen(r.Context(), u.ID, id, true, in.Reason)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, 200, lot)
}

func (s *Server) handleUnfreezeLot(w http.ResponseWriter, r *http.Request, u *User) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, fieldsE(400, "invalid_id", "批次 ID 无效", nil))
		return
	}
	var in struct {
		Reason string `json:"reason"`
	}
	if err := decodeBody(w, r, &in); err != nil {
		writeError(w, err)
		return
	}
	lot, err := s.svcFor(r).SetLotFrozen(r.Context(), u.ID, id, false, in.Reason)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, 200, lot)
}

func (s *Server) handleTraceLot(w http.ResponseWriter, r *http.Request, _ *User) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, fieldsE(400, "invalid_id", "批次 ID 无效", nil))
		return
	}
	tr, err := s.svcFor(r).GetLotTrace(r.Context(), id)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, 200, tr)
}

func (s *Server) handleListShipments(w http.ResponseWriter, r *http.Request, _ *User) {
	sh, err := s.svcFor(r).ListShipments(r.Context())
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, 200, sh)
}

func (s *Server) handleScheduling(w http.ResponseWriter, r *http.Request, _ *User) {
	st, err := s.svcFor(r).GetSchedulingState(r.Context())
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, 200, st)
}

func (s *Server) handlePlanVersion(w http.ResponseWriter, r *http.Request, _ *User) {
	d, err := s.svcFor(r).GetPlanVersion(r.Context(), r.PathValue("id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, 200, d)
}

func (s *Server) handleCandidate(w http.ResponseWriter, r *http.Request, _ *User) {
	d, err := s.svcFor(r).GetCandidate(r.Context(), r.PathValue("id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, 200, d)
}

func (s *Server) handleScheduleBatch(w http.ResponseWriter, r *http.Request, u *User) {
	var in struct {
		CaseID  string   `json:"case_id"`
		Methods []string `json:"methods"`
	}
	if err := decodeBody(w, r, &in); err != nil {
		writeError(w, err)
		return
	}
	jobs, err := s.svcFor(r).CreateScheduleBatch(r.Context(), u.ID, in.CaseID, in.Methods)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, 202, map[string]any{"jobs": jobs})
}

func (s *Server) handleCancelJob(w http.ResponseWriter, r *http.Request, u *User) {
	j, err := s.svcFor(r).CancelSolveJob(r.Context(), u.ID, r.PathValue("id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, 200, j)
}

func (s *Server) handlePublishCandidate(w http.ResponseWriter, r *http.Request, u *User) {
	res, err := s.svcFor(r).PublishCandidate(r.Context(), u.ID, r.PathValue("id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, 200, res)
}

func (s *Server) handleDiscardCandidate(w http.ResponseWriter, r *http.Request, u *User) {
	c, err := s.svcFor(r).DiscardCandidate(r.Context(), u.ID, r.PathValue("id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, 200, c)
}

func (s *Server) handleCreatePlanCase(w http.ResponseWriter, r *http.Request, u *User) {
	var in CreatePlanCaseInput
	if err := decodeBody(w, r, &in); err != nil {
		writeError(w, err)
		return
	}
	c, err := s.svcFor(r).CreatePlanCase(r.Context(), u.ID, in)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, 201, c)
}

func (s *Server) handleSupplierDelayPreview(w http.ResponseWriter, r *http.Request, u *User) {
	var in SupplierDelayPreviewInput
	if err := decodeBody(w, r, &in); err != nil {
		writeError(w, err)
		return
	}
	res, err := s.svcFor(r).PreviewSupplierDelay(r.Context(), u.ID, in)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, 200, res)
}

func (s *Server) handleSupplierDelayExecute(w http.ResponseWriter, r *http.Request, u *User) {
	var in SupplierDelayExecuteInput
	if err := decodeBody(w, r, &in); err != nil {
		writeError(w, err)
		return
	}
	res, err := s.svcFor(r).ExecuteSupplierDelay(r.Context(), u.ID, r.PathValue("id"), in)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, 200, res)
}

func (s *Server) handleAdvanceClock(w http.ResponseWriter, r *http.Request, u *User) {
	var in struct {
		Minutes int    `json:"minutes"`
		Note    string `json:"note"`
	}
	if err := decodeBody(w, r, &in); err != nil {
		writeError(w, err)
		return
	}
	res, err := s.svcFor(r).AdvanceClock(r.Context(), u.ID, in.Minutes, in.Note)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, 200, res)
}

func (s *Server) handleStatic(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/api/") {
		writeError(w, E(404, "route_not_found", "API 路径不存在"))
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if s.webDir == "" {
		http.Error(w, "LinePilot web assets not built; run make build", http.StatusNotFound)
		return
	}
	clean := filepath.Clean("/" + r.URL.Path)
	rel := strings.TrimPrefix(clean, "/")
	candidate := filepath.Join(s.webDir, filepath.FromSlash(rel))
	// Prevent path traversal and only serve regular build outputs.
	root, err := filepath.Abs(s.webDir)
	if err == nil {
		abs, _ := filepath.Abs(candidate)
		if strings.HasPrefix(abs, root+string(os.PathSeparator)) || abs == root {
			if st, err := os.Stat(candidate); err == nil && !st.IsDir() {
				ct := mime.TypeByExtension(filepath.Ext(candidate))
				if ct != "" {
					w.Header().Set("Content-Type", ct)
				}
				http.ServeFile(w, r, candidate)
				return
			}
		}
	}
	index := filepath.Join(s.webDir, "index.html")
	if _, err := os.Stat(index); err != nil {
		http.Error(w, "LinePilot web assets not built; run make build", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	http.ServeFile(w, r, index)
}

// AdvanceClock moves the simulated business clock only forward. It is the only
// way the demo changes time; real system time never affects scenario dates.
func (s *Service) AdvanceClock(ctx context.Context, actorID string, minutes int, note string) (*ScenarioState, error) {
	if minutes <= 0 || minutes > 14*24*60 {
		return nil, fieldsE(400, "invalid_clock_advance", "推进分钟数需在 1–20160 之间", map[string]any{"field": "minutes"})
	}
	var version int
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		st, err := s.state(ctx, tx)
		if err != nil {
			return err
		}
		clock, err := parseTimeValue(st.ClockAt)
		if err != nil {
			return err
		}
		next := clock.Add(time.Duration(minutes) * time.Minute).UTC().Format(time.RFC3339)
		if _, err := tx.ExecContext(ctx, `UPDATE scenario_state SET clock_at=? WHERE id=1`, next); err != nil {
			return err
		}
		version, err = s.bumpState(ctx, tx, actorID, "clock.advanced", "scenario", "clock", map[string]any{"minutes": minutes, "from": st.ClockAt, "to": next, "note": strings.TrimSpace(note)})
		return err
	})
	if err != nil {
		return nil, err
	}
	s.afterChange("clock.advanced", "scenario", "clock", version)
	st, err := s.state(ctx, s.DB)
	if err != nil {
		return nil, err
	}
	return &st, nil
}

func (s *Server) handleImportTemplate(w http.ResponseWriter, r *http.Request, _ *User) {
	if r.PathValue("kind") != "orders" {
		writeError(w, E(404, "template_not_found", "未找到模板"))
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="linepilot-orders-template.csv"`)
	_, _ = w.Write([]byte(orderCSVTemplate))
}

func (s *Server) handleImportOrdersPreview(w http.ResponseWriter, r *http.Request, u *User) {
	var in struct {
		Filename       string `json:"filename"`
		Content        string `json:"content"`
		IdempotencyKey string `json:"idempotency_key"`
	}
	if err := decodeBody(w, r, &in); err != nil {
		writeError(w, err)
		return
	}
	res, err := s.svcFor(r).PreviewOrderImport(r.Context(), u.ID, in.Filename, in.Content, in.IdempotencyKey)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, 200, res)
}

func (s *Server) handleImportOrdersCommit(w http.ResponseWriter, r *http.Request, u *User) {
	res, err := s.svcFor(r).CommitOrderImport(r.Context(), u.ID, r.PathValue("id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, 200, res)
}

func (s *Server) handleAnalyticsSummary(w http.ResponseWriter, r *http.Request, _ *User) {
	res, err := s.svcFor(r).AnalyticsSummary(r.Context(), r.URL.Query())
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, 200, res)
}

func (s *Server) handleAnalyticsDetail(w http.ResponseWriter, r *http.Request, _ *User) {
	res, err := s.svcFor(r).AnalyticsDetail(r.Context(), r.URL.Query())
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, 200, res)
}

func (s *Server) handleExport(w http.ResponseWriter, r *http.Request, _ *User) {
	kind := r.PathValue("kind")
	format := r.URL.Query().Get("format")
	if format == "" {
		format = "csv"
	}
	body, filename, contentType, err := s.svcFor(r).Export(r.Context(), kind, format)
	if err != nil {
		writeError(w, err)
		return
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Disposition", `attachment; filename="`+filename+`"`)
	_, _ = w.Write(body)
}

func (s *Server) handleExperiments(w http.ResponseWriter, r *http.Request, _ *User) {
	res, err := s.svcFor(r).GetExperiments(r.Context())
	if err != nil {
		writeError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(res)
}

var errNoSuchFile = errors.New("no such file")
var _ = context.Background
var _ = log.Printf
