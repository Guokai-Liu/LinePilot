package linepilot

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"errors"
	"net/http"
	"strings"
	"time"
)

const sessionCookie = "lp_session"

var demoUsers = []User{
	{ID: "planner", Name: "林晓岚", Role: "planner", Title: "计划员"},
	{ID: "warehouse", Name: "周铭", Role: "warehouse", Title: "仓管员"},
	{ID: "operator", Name: "陈工", Role: "operator", Title: "操作员"},
	{ID: "qc", Name: "许宁", Role: "qc", Title: "质检员"},
	{ID: "manager", Name: "顾总", Role: "manager", Title: "主管"},
	{ID: "analyst", Name: "沈知微", Role: "analyst", Title: "只读分析"},
	{ID: "approver", Name: "韩策", Role: "approver", Title: "发布审批"},
}

// rolePermissions is the server-side authority. The UI only mirrors this matrix
// to disable actions; every write handler checks it again.
var rolePermissions = map[string]map[string]bool{
	"planner": {
		"orders:write": true, "imports:write": true, "mrp:run": true, "mrp:convert": true,
		"schedule:run": true, "schedule:publish": true, "planning_case:write": true,
		"master:write": true, "clock:advance": true, "plan:lock": true, "alerts:ack": true,
		"scenario:write": true, "workspace:write": true, "import:write": true, "analysis:run": true,
	},
	"warehouse": {
		"receipt:write": true, "wo:reserve": true, "wo:issue": true, "wo:receive": true,
		"shipment:write": true, "inventory:adjust": true, "alerts:ack": true,
	},
	"operator": {
		"op:start": true, "op:pause": true, "op:resume": true, "op:report": true,
		"rework:complete": true, "alerts:ack": true,
	},
	"qc": {
		"inspection:write": true, "lot:freeze": true, "lot:unfreeze": true, "alerts:ack": true,
	},
	"manager":  {"alerts:ack": true},
	"analyst":  {"analysis:run": true, "alerts:ack": true},
	"approver": {"decision:approve": true, "alerts:ack": true},
}

func can(user *User, permission string) bool {
	if user == nil {
		return false
	}
	if permission == "read" {
		return true
	}
	return rolePermissions[user.Role][permission]
}

func roleLabel(role string) string {
	for _, u := range demoUsers {
		if u.Role == role {
			return u.Title
		}
	}
	return role
}

func migrateUsersRoleCheck(ctx context.Context, db *sql.DB) error {
	// V1 databases used a narrower CHECK constraint. SQLite cannot ALTER a
	// CHECK in place: rebuild the tiny local-users table on the same connection.
	var createSQL string
	if err := db.QueryRowContext(ctx, `SELECT sql FROM sqlite_master WHERE type='table' AND name='users'`).Scan(&createSQL); err != nil {
		return err
	}
	if strings.Contains(createSQL, "'analyst'") {
		return nil
	}
	conn, err := db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, `PRAGMA foreign_keys=OFF`); err != nil {
		return err
	}
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM sessions`); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `CREATE TABLE users_v2 (id TEXT PRIMARY KEY, name TEXT NOT NULL, role TEXT NOT NULL CHECK (role IN ('planner','warehouse','operator','qc','manager','analyst','approver')), title TEXT NOT NULL, active INTEGER NOT NULL DEFAULT 1)`); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO users_v2(id,name,role,title,active) SELECT id,name,role,title,active FROM users`); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DROP TABLE users`); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `ALTER TABLE users_v2 RENAME TO users`); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	_, _ = conn.ExecContext(ctx, `PRAGMA foreign_keys=ON`)
	return nil
}

func seedRegistryUsers(db *sql.DB) error {
	if err := migrateUsersRoleCheck(context.Background(), db); err != nil {
		return err
	}
	for _, u := range demoUsers {
		if _, err := db.Exec(`INSERT OR IGNORE INTO users(id,name,role,title,active) VALUES(?,?,?,?,1)`, u.ID, u.Name, u.Role, u.Title); err != nil {
			return err
		}
	}
	return nil
}

func newSessionToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func (m *Manager) userForToken(token string) (*User, error) {
	if strings.TrimSpace(token) == "" {
		return nil, nil
	}
	var u User
	err := m.registry.QueryRow(`SELECT u.id, u.name, u.role, u.title FROM sessions s JOIN users u ON u.id=s.user_id WHERE s.token=? AND u.active=1`, token).Scan(&u.ID, &u.Name, &u.Role, &u.Title)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &u, nil
}

func (m *Manager) authenticate(r *http.Request) (*User, string, error) {
	c, err := r.Cookie(sessionCookie)
	if err != nil {
		return nil, "", nil
	}
	u, err := m.userForToken(c.Value)
	return u, c.Value, err
}

func (m *Manager) defaultScenarioID(ctx context.Context) (string, error) {
	var id string
	if err := m.registry.QueryRowContext(ctx, `SELECT id FROM registry_scenarios WHERE id=?`, defaultScenarioID).Scan(&id); err == nil {
		return id, nil
	}
	if err := m.registry.QueryRowContext(ctx, `SELECT id FROM registry_scenarios ORDER BY created_at,id LIMIT 1`).Scan(&id); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", nil
		}
		return "", err
	}
	return id, nil
}

// sessionScenario returns the scenario bound to a cookie token, or "" if the
// session has no valid binding yet. It never reads the installation-global
// pointer; the global value is only a legacy default for brand-new sessions.
func (m *Manager) sessionScenario(token string) string {
	if token == "" {
		return ""
	}
	var sid string
	if err := m.registry.QueryRow(`SELECT scenario_id FROM sessions WHERE token=?`, token).Scan(&sid); err != nil {
		return ""
	}
	if sid == "" {
		return ""
	}
	var n int
	if err := m.registry.QueryRow(`SELECT COUNT(*) FROM registry_scenarios WHERE id=?`, sid).Scan(&n); err != nil || n == 0 {
		return ""
	}
	return sid
}

func (m *Manager) scenarioForSession(ctx context.Context, token string) (string, error) {
	if sid := m.sessionScenario(token); sid != "" {
		return sid, nil
	}
	sid, err := m.defaultScenarioID(ctx)
	if err != nil {
		return "", err
	}
	if sid != "" && token != "" {
		if _, e := m.registry.ExecContext(ctx, `UPDATE sessions SET scenario_id=? WHERE token=?`, sid, token); e != nil {
			return "", e
		}
	}
	return sid, nil
}

func (m *Manager) SetSessionScenario(ctx context.Context, token, id string) error {
	if token == "" {
		return E(401, "unauthenticated", "未找到当前会话")
	}
	var n int
	if err := m.registry.QueryRowContext(ctx, `SELECT COUNT(*) FROM registry_scenarios WHERE id=?`, id).Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		return E(404, "scenario_not_found", "场景不存在")
	}
	res, err := m.registry.ExecContext(ctx, `UPDATE sessions SET scenario_id=? WHERE token=?`, id, token)
	if err != nil {
		return err
	}
	if k, _ := res.RowsAffected(); k == 0 {
		return E(401, "unauthenticated", "会话不存在，请重新加载页面")
	}
	return nil
}

func (m *Manager) createSessionWithScenario(w http.ResponseWriter, userID, scenarioID string) (*User, string, error) {
	if w == nil {
		return nil, "", errors.New("nil response writer")
	}
	var u User
	if err := m.registry.QueryRow(`SELECT id,name,role,title FROM users WHERE id=? AND active=1`, userID).Scan(&u.ID, &u.Name, &u.Role, &u.Title); err != nil {
		return nil, "", E(http.StatusBadRequest, "unknown_identity", "未知或已停用的演示身份")
	}
	if scenarioID == "" {
		sid, err := m.defaultScenarioID(context.Background())
		if err != nil {
			return nil, "", err
		}
		scenarioID = sid
	}
	if scenarioID != "" {
		var n int
		if err := m.registry.QueryRow(`SELECT COUNT(*) FROM registry_scenarios WHERE id=?`, scenarioID).Scan(&n); err != nil || n == 0 {
			return nil, "", E(404, "scenario_not_found", "场景不存在")
		}
	}
	token, err := newSessionToken()
	if err != nil {
		return nil, "", err
	}
	if _, err := m.registry.Exec(`INSERT INTO sessions(token,user_id,created_at,scenario_id) VALUES(?,?,?,?)`, token, u.ID, time.Now().UTC().Format(time.RFC3339), scenarioID); err != nil {
		return nil, "", err
	}
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: token, Path: "/", HttpOnly: true, SameSite: http.SameSiteLaxMode, MaxAge: 7 * 24 * 3600})
	return &u, token, nil
}

func (m *Manager) createSession(w http.ResponseWriter, userID string) (*User, error) {
	u, _, err := m.createSessionWithScenario(w, userID, "")
	return u, err
}

func (m *Manager) switchIdentity(w http.ResponseWriter, r *http.Request, userID string) (*User, error) {
	// Switching the demo identity on the same cookie keeps that session's
	// selected scenario; it must never move another cookie's scenario.
	scenario := ""
	if c, err := r.Cookie(sessionCookie); err == nil && c.Value != "" {
		scenario = m.sessionScenario(c.Value)
		_, _ = m.registry.Exec(`DELETE FROM sessions WHERE token=?`, c.Value)
	}
	u, _, err := m.createSessionWithScenario(w, userID, scenario)
	return u, err
}

func (m *Manager) listUsers() ([]User, error) {
	rows, err := m.registry.Query(`SELECT id,name,role,title FROM users WHERE active=1 ORDER BY CASE role WHEN 'planner' THEN 0 WHEN 'warehouse' THEN 1 WHEN 'operator' THEN 2 WHEN 'qc' THEN 3 ELSE 4 END`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]User, 0, 5)
	for rows.Next() {
		var u User
		if err := rows.Scan(&u.ID, &u.Name, &u.Role, &u.Title); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}
