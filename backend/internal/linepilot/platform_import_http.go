package linepilot

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
)

func decodeV2Body(w http.ResponseWriter, r *http.Request, dst any) error {
	if r.Body == nil {
		return E(400, "empty_body", "请求体不能为空")
	}
	b, err := io.ReadAll(io.LimitReader(r.Body, 30<<20))
	if err != nil {
		return err
	}
	if len(strings.TrimSpace(string(b))) == 0 {
		return E(400, "empty_body", "请求体不能为空")
	}
	if err := json.Unmarshal(b, dst); err != nil {
		return E(400, "invalid_json", "请求体不是有效 JSON")
	}
	return nil
}
func (s *Server) handleV2ImportPreview(w http.ResponseWriter, r *http.Request, u *User) {
	var req ImportRequest
	if err := decodeV2Body(w, r, &req); err != nil {
		writeError(w, err)
		return
	}
	pv, err := s.platform().previewImport(r.Context(), u.ID, r.PathValue("id"), req)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, 201, map[string]any{"import": pv})
}
func (s *Server) handleV2GetImport(w http.ResponseWriter, r *http.Request, _ *User) {
	pv, _, err := s.platform().loadImport(r.Context(), r.PathValue("id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"import": pv})
}
func (s *Server) handleV2ImportCommit(w http.ResponseWriter, r *http.Request, u *User) {
	var in struct {
		Confirm bool   `json:"confirm"`
		Label   string `json:"label"`
		Note    string `json:"note"`
	}
	if err := decodeV2Body(w, r, &in); err != nil {
		writeError(w, err)
		return
	}
	pv, ver, err := s.platform().commitImport(r.Context(), u.ID, r.PathValue("id"), in.Label, in.Note, in.Confirm)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"import": pv, "version": ver})
}
func (s *Server) handleV2ImportDiscard(w http.ResponseWriter, r *http.Request, _ *User) {
	pv, _, err := s.platform().loadImport(r.Context(), r.PathValue("id"))
	if err != nil {
		writeError(w, err)
		return
	}
	if pv.Status == "committed" {
		writeError(w, E(409, "import_already_committed", "已提交的导入不能撤销"))
		return
	}
	pv.Status = "discarded"
	raw, _ := json.Marshal(pv)
	if _, err := s.platform().DB.ExecContext(r.Context(), `UPDATE platform_imports SET status='discarded',preview_json=? WHERE id=?`, string(raw), r.PathValue("id")); err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "import": pv})
}

func (s *Server) handleV2ApproveJob(w http.ResponseWriter, r *http.Request, u *User) {
	var in struct {
		Decision   string `json:"decision"`
		Note       string `json:"note"`
		ParamsHash string `json:"params_hash"`
		ResultHash string `json:"result_hash"`
	}
	if err := decodeV2Body(w, r, &in); err != nil {
		writeError(w, err)
		return
	}
	a, replayed, err := s.platform().ApproveJob(r.Context(), u.ID, r.PathValue("id"), in.Decision, in.Note, in.ParamsHash, in.ResultHash)
	if err != nil {
		writeError(w, err)
		return
	}
	if replayed {
		writeJSON(w, 200, map[string]any{"approval": a, "replayed": true})
		return
	}
	writeJSON(w, 201, map[string]any{"approval": a})
}
func (s *Server) handleV2ListApprovals(w http.ResponseWriter, r *http.Request, _ *User) {
	q := `SELECT id,workspace_id,job_id,version_id,decision,note,params_hash,result_hash,decided_by,decided_at FROM platform_approvals WHERE (?='' OR workspace_id=?) AND (?='' OR job_id=?) ORDER BY id DESC LIMIT 100`
	rows, err := s.platform().DB.QueryContext(r.Context(), q, r.URL.Query().Get("workspace_id"), r.URL.Query().Get("workspace_id"), r.URL.Query().Get("job_id"), r.URL.Query().Get("job_id"))
	if err != nil {
		writeError(w, err)
		return
	}
	defer rows.Close()
	out := []Approval{}
	for rows.Next() {
		var a Approval
		if err := rows.Scan(&a.ID, &a.WorkspaceID, &a.JobID, &a.VersionID, &a.Decision, &a.Note, &a.ParamsHash, &a.ResultHash, &a.DecidedBy, &a.DecidedAt); err != nil {
			writeError(w, err)
			return
		}
		out = append(out, a)
	}
	writeJSON(w, 200, map[string]any{"approvals": out})
}

var _ = decodeV2Body
