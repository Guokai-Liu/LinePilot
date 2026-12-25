package linepilot

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"
)

func mustJSON(v any) string { b, _ := json.Marshal(v); return string(b) }

func cloneWorkspaceData(d *WorkspaceData) *WorkspaceData {
	raw, _ := json.Marshal(d)
	var c WorkspaceData
	_ = json.Unmarshal(raw, &c)
	c.EnsureDefaults()
	return &c
}

func asFloat(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case float32:
		return float64(n), true
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	case json.Number:
		f, e := n.Float64()
		return f, e == nil
	case string:
		f, e := strconv.ParseFloat(strings.TrimSpace(n), 64)
		return f, e == nil
	default:
		return 0, false
	}
}
func asInt(v any) (int, bool) { f, ok := asFloat(v); return int(f), ok }
func asString(v any) string {
	if v == nil {
		return ""
	}
	switch x := v.(type) {
	case string:
		return strings.TrimSpace(x)
	default:
		return strings.TrimSpace(fmt.Sprint(x))
	}
}
func asBool(v any) bool {
	b, ok := v.(bool)
	if ok {
		return b
	}
	s := strings.ToLower(asString(v))
	return s == "true" || s == "1" || s == "是" || s == "yes"
}

func parseLooseDate(s string, tz string) (time.Time, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}, fmt.Errorf("日期为空")
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		if loc, e := time.LoadLocation(tz); e == nil {
			return t.In(loc), nil
		}
		return t, nil
	}
	loc := time.UTC
	if tz != "" {
		if l, e := time.LoadLocation(tz); e == nil {
			loc = l
		}
	}
	for _, layout := range []string{"2006-01-02 15:04:05", "2006-01-02 15:04", "2006-01-02", "2006/1/2", "2006/01/02", "2006-1-2"} {
		if t, err := time.ParseInLocation(layout, s, loc); err == nil {
			return t, nil
		}
	}
	return time.Time{}, fmt.Errorf("无法解析日期 %q", s)
}

func shiftDateString(s string, days int, tz string) (string, error) {
	t, err := parseLooseDate(s, tz)
	if err != nil {
		return "", err
	}
	t = t.AddDate(0, 0, days)
	if strings.Contains(s, "T") {
		return t.Format(time.RFC3339), nil
	}
	return t.Format("2006-01-02"), nil
}

func summarizeChanges(ch []VersionChange) string {
	if len(ch) == 0 {
		return "无字段变化"
	}
	parts := make([]string, 0, min(3, len(ch)))
	for i, c := range ch {
		if i >= 3 {
			break
		}
		if c.ID != "" {
			parts = append(parts, fmt.Sprintf("%s %s.%s: %v → %v", c.Scope, c.ID, c.Field, c.From, c.To))
		} else if c.Field != "" {
			parts = append(parts, fmt.Sprintf("%s: %v → %v", c.Field, c.From, c.To))
		} else {
			parts = append(parts, fmt.Sprintf("%s %s → %s", c.Scope, c.From, c.To))
		}
	}
	if len(ch) > 3 {
		parts = append(parts, fmt.Sprintf("等 %d 项", len(ch)))
	}
	return strings.Join(parts, "；")
}

// applyVersionOps mutates a deep copy. Every operation records a user-visible
// from/to change so the UI can show an exact preview of the branch.
func applyVersionOps(in *WorkspaceData, ops []map[string]any) (*WorkspaceData, []VersionChange, error) {
	d := cloneWorkspaceData(in)
	changes := []VersionChange{}
	add := func(c VersionChange) { changes = append(changes, c) }
	for i, op := range ops {
		kind := asString(op["op"])
		if kind == "" {
			kind = asString(op["type"])
		}
		switch kind {
		case "set_open_po_date", "delay_open_po_days":
			id := asString(op["line_id"])
			idx := -1
			for j := range d.OpenPOs {
				if d.OpenPOs[j].LineID == id {
					idx = j
					break
				}
			}
			if idx < 0 {
				return nil, nil, E(400, "open_po_not_found", fmt.Sprintf("采购行 %q 不存在", id))
			}
			old := d.OpenPOs[idx].PromisedAt
			newVal := ""
			if kind == "delay_open_po_days" {
				days, ok := asInt(op["days"])
				if !ok {
					return nil, nil, E(400, "invalid_operation", "delay_open_po_days 需要整数 days")
				}
				s, err := shiftDateString(old, days, d.Timezone)
				if err != nil {
					return nil, nil, E(400, "invalid_date", err.Error())
				}
				newVal = s
			} else {
				newVal = asString(op["date"])
				if newVal == "" {
					newVal = asString(op["promised_at"])
				}
			}
			if newVal == "" {
				return nil, nil, E(400, "invalid_operation", "缺少新承诺到货时间")
			}
			if _, err := parseLooseDate(newVal, d.Timezone); err != nil {
				return nil, nil, E(400, "invalid_date", err.Error())
			}
			d.OpenPOs[idx].PromisedAt = newVal
			add(VersionChange{Scope: "open_pos", ID: id, Field: "promised_at", From: old, To: newVal})
		case "set_inbound_date", "delay_inbound_days":
			id := asString(op["id"])
			idx := -1
			for j := range d.Inbound {
				if d.Inbound[j].ID == id {
					idx = j
					break
				}
			}
			if idx < 0 {
				return nil, nil, E(400, "inbound_not_found", fmt.Sprintf("在途单据 %q 不存在，无法应用第 %d 个操作", id, i+1))
			}
			old := d.Inbound[idx].PromisedDate
			newVal := ""
			if kind == "delay_inbound_days" {
				days, ok := asInt(op["days"])
				if !ok {
					return nil, nil, E(400, "invalid_operation", "delay_inbound_days 需要整数 days")
				}
				s, err := shiftDateString(old, days, d.Timezone)
				if err != nil {
					return nil, nil, E(400, "invalid_date", err.Error())
				}
				newVal = s
			} else {
				newVal = asString(op["date"])
				if newVal == "" {
					newVal = asString(op["promised_date"])
				}
			}
			if newVal == "" {
				return nil, nil, E(400, "invalid_operation", "缺少 new date")
			}
			if _, err := parseLooseDate(newVal, d.Timezone); err != nil {
				return nil, nil, E(400, "invalid_date", err.Error())
			}
			d.Inbound[idx].PromisedDate = newVal
			add(VersionChange{Scope: "inbound", ID: id, Field: "promised_date", From: old, To: newVal, Change: "changed"})
		case "set_demand_uplift":
			pct, ok := asFloat(op["pct"])
			if !ok {
				pct, ok = asFloat(op["value"])
				if !ok {
					pct, ok = asFloat(op["amount"])
				}
			}
			if !ok {
				return nil, nil, E(400, "invalid_operation", "set_demand_uplift 需要 pct")
			}
			old := d.Assumptions.DemandUpliftPct
			d.Assumptions.DemandUpliftPct = pct
			add(VersionChange{Scope: "assumptions", Field: "demand_uplift_pct", From: old, To: pct})
		case "set_budget_limit":
			amount, ok := asFloat(op["amount"])
			if !ok {
				amount, ok = asFloat(op["value"])
			}
			if !ok || amount < 0 {
				return nil, nil, E(400, "invalid_operation", "set_budget_limit 需要非负 amount")
			}
			var old any
			if d.Assumptions.BudgetLimit != nil {
				old = *d.Assumptions.BudgetLimit
			}
			x := amount
			d.Assumptions.BudgetLimit = &x
			add(VersionChange{Scope: "assumptions", Field: "budget_limit", From: old, To: amount})
		case "set_due_time":
			old := d.Assumptions.DueTimeOfDay
			d.Assumptions.DueTimeOfDay = asString(op["time"])
			add(VersionChange{Scope: "assumptions", Field: "due_time_of_day", From: old, To: d.Assumptions.DueTimeOfDay})
		case "set_shared_material_ready":
			old := d.Assumptions.SharedMaterialReadyAt
			d.Assumptions.SharedMaterialReadyAt = asString(op["at"])
			add(VersionChange{Scope: "assumptions", Field: "shared_material_ready_at", From: old, To: d.Assumptions.SharedMaterialReadyAt})
		case "set_lost_sales":
			old := d.Assumptions.LostSales
			d.Assumptions.LostSales = asBool(op["value"])
			add(VersionChange{Scope: "assumptions", Field: "lost_sales", From: old, To: d.Assumptions.LostSales})
		case "set_inventory":
			store, sku := asString(op["store_id"]), asString(op["sku"])
			idx := -1
			for j := range d.Inventory {
				if d.Inventory[j].SKU == sku && (store == "" || d.Inventory[j].StoreID == store) {
					idx = j
					break
				}
			}
			if idx < 0 {
				return nil, nil, E(400, "inventory_not_found", "找不到库存行："+store+"/"+sku)
			}
			row := &d.Inventory[idx]
			if v, ok := op["on_hand"]; ok {
				n, ok2 := asInt(v)
				if !ok2 {
					return nil, nil, E(400, "invalid_operation", "on_hand 需整数")
				}
				add(VersionChange{Scope: "inventory", ID: sku, Field: "on_hand", From: row.OnHand, To: n})
				row.OnHand = n
			}
			if v, ok := op["reserved"]; ok {
				n, _ := asInt(v)
				add(VersionChange{Scope: "inventory", ID: sku, Field: "reserved", From: row.Reserved, To: n})
				row.Reserved = n
			}
			if v, ok := op["safety_stock"]; ok {
				n, _ := asInt(v)
				add(VersionChange{Scope: "inventory", ID: sku, Field: "safety_stock", From: row.SafetyStock, To: n})
				row.SafetyStock = n
			}
			if v, ok := op["lead_time_days"]; ok {
				n, _ := asInt(v)
				add(VersionChange{Scope: "inventory", ID: sku, Field: "lead_time_days", From: row.LeadTimeDays, To: n})
				row.LeadTimeDays = n
			}
			if v, ok := op["review_days"]; ok {
				n, _ := asInt(v)
				add(VersionChange{Scope: "inventory", ID: sku, Field: "review_days", From: row.ReviewDays, To: n})
				row.ReviewDays = n
			}
			if v, ok := op["pack_multiple"]; ok {
				n, _ := asInt(v)
				add(VersionChange{Scope: "inventory", ID: sku, Field: "pack_multiple", From: row.PackMultiple, To: n})
				row.PackMultiple = n
			}
			if v, ok := op["unit_cost"]; ok {
				n, _ := asFloat(v)
				add(VersionChange{Scope: "inventory", ID: sku, Field: "unit_cost", From: row.UnitCost, To: n})
				row.UnitCost = n
			}
		case "set_item":
			id := asString(op["item_id"])
			idx := -1
			for j := range d.Items {
				if d.Items[j].ItemID == id {
					idx = j
					break
				}
			}
			if idx < 0 {
				return nil, nil, E(400, "item_not_found", "找不到物料："+id)
			}
			for _, f := range []string{"on_hand", "safety_stock", "lead_time_days", "min_order_qty", "pack_multiple"} {
				if v, ok := op[f]; ok {
					n, _ := asInt(v)
					old := 0
					switch f {
					case "on_hand":
						old = d.Items[idx].OnHand
						d.Items[idx].OnHand = n
					case "safety_stock":
						old = d.Items[idx].SafetyStock
						d.Items[idx].SafetyStock = n
					case "lead_time_days":
						old = d.Items[idx].LeadTimeDays
						d.Items[idx].LeadTimeDays = n
					case "min_order_qty":
						old = d.Items[idx].MinOrderQty
						d.Items[idx].MinOrderQty = n
					case "pack_multiple":
						old = d.Items[idx].PackMultiple
						d.Items[idx].PackMultiple = n
					}
					add(VersionChange{Scope: "items", ID: id, Field: f, From: old, To: n})
				}
			}
		case "set_order_weight":
			id := asString(op["order_id"])
			idx := -1
			for j := range d.Orders {
				if d.Orders[j].OrderID == id {
					idx = j
					break
				}
			}
			if idx < 0 {
				return nil, nil, E(400, "order_not_found", "找不到订单："+id)
			}
			n, ok := asInt(op["weight"])
			if !ok {
				return nil, nil, E(400, "invalid_operation", "weight 需整数")
			}
			old := d.Orders[idx].PriorityWeight
			d.Orders[idx].PriorityWeight = n
			add(VersionChange{Scope: "orders", ID: id, Field: "priority_weight", From: old, To: n})
		case "set_document_effective":
			id := asString(op["id"])
			idx := -1
			for j := range d.Documents {
				if d.Documents[j].ID == id {
					idx = j
					break
				}
			}
			if idx < 0 {
				return nil, nil, E(400, "document_not_found", "找不到制度文件："+id)
			}
			old := d.Documents[idx].Effective
			n := asBool(op["effective"])
			d.Documents[idx].Effective = n
			add(VersionChange{Scope: "documents", ID: id, Field: "effective", From: old, To: n})
		case "replace_sku":
			old, newv := asString(op["old"]), asString(op["new"])
			if old == "" || newv == "" {
				return nil, nil, E(400, "invalid_operation", "replace_sku 需要 old/new")
			}
			n := 0
			for i := range d.SalesHistory {
				if d.SalesHistory[i].SKU == old {
					d.SalesHistory[i].SKU = newv
					n++
				}
			}
			for i := range d.Inventory {
				if d.Inventory[i].SKU == old {
					d.Inventory[i].SKU = newv
					n++
				}
			}
			for i := range d.Inbound {
				if d.Inbound[i].SKU == old {
					d.Inbound[i].SKU = newv
					n++
				}
			}
			for i := range d.Items {
				if d.Items[i].ItemID == old {
					d.Items[i].ItemID = newv
					n++
				}
			}
			for i := range d.BOM {
				if d.BOM[i].ParentItem == old {
					d.BOM[i].ParentItem = newv
					n++
				}
				if d.BOM[i].ChildItem == old {
					d.BOM[i].ChildItem = newv
					n++
				}
			}
			for i := range d.Orders {
				if d.Orders[i].ItemID == old {
					d.Orders[i].ItemID = newv
					n++
				}
			}
			for i := range d.OpenPOs {
				if d.OpenPOs[i].ItemID == old {
					d.OpenPOs[i].ItemID = newv
					n++
				}
			}
			if n == 0 {
				return nil, nil, E(400, "invalid_operation", "old SKU 不在数据中")
			}
			add(VersionChange{Scope: "dataset", Field: "sku", From: old, To: newv, Change: fmt.Sprintf("替换 %d 处引用", n)})
		default:
			return nil, nil, E(400, "unknown_operation", fmt.Sprintf("不支持的操作 %q（第 %d 个）", kind, i+1))
		}
	}
	return d, changes, nil
}

// DiffVersions computed a field-level, deterministic diff against a common base.
func (p *Platform) DiffVersions(ctx context.Context, fromID, toID string) (map[string]any, error) {
	from, err := p.LoadVersionData(ctx, fromID)
	if err != nil {
		return nil, err
	}
	to, err := p.LoadVersionData(ctx, toID)
	if err != nil {
		return nil, err
	}
	a, _ := toMap(from)
	b, _ := toMap(to)
	changes := []VersionChange{}
	cmpMaps("", a, b, &changes)
	// Drop volatile metadata if any.
	filtered := changes[:0]
	for _, c := range changes {
		if c.Scope != "meta" {
			filtered = append(filtered, c)
		}
	}
	summary := map[string]int{}
	for _, c := range filtered {
		summary[c.Scope]++
	}
	return map[string]any{"from_version_id": fromID, "to_version_id": toID, "changes": filtered, "counts": summary, "summary": summarizeChanges(filtered)}, nil
}

func toMap(v any) (map[string]any, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	var m map[string]any
	err = json.Unmarshal(raw, &m)
	return m, err
}

func cmpMaps(prefix string, a, b map[string]any, out *[]VersionChange) {
	seen := map[string]bool{}
	for k, av := range a {
		seen[k] = true
		bv, ok := b[k]
		if !ok {
			*out = append(*out, VersionChange{Scope: "removed", Field: joinPath(prefix, k), From: av})
		} else {
			cmpAny(joinPath(prefix, k), av, bv, out)
		}
	}
	for k, bv := range b {
		if !seen[k] {
			*out = append(*out, VersionChange{Scope: "added", Field: joinPath(prefix, k), To: bv})
		}
	}
}
func joinPath(p, k string) string {
	if p == "" {
		return k
	}
	return p + "." + k
}
func cmpAny(path string, a, b any, out *[]VersionChange) {
	switch av := a.(type) {
	case map[string]any:
		if bv, ok := b.(map[string]any); ok {
			cmpMaps(path, av, bv, out)
			return
		}
	case []any:
		if bv, ok := b.([]any); ok {
			cmpArrays(path, av, bv, out)
			return
		}
	}
	if fmt.Sprint(a) != fmt.Sprint(b) {
		*out = append(*out, VersionChange{Scope: path, Field: path, From: a, To: b})
	}
}
func cmpArrays(path string, a, b []any, out *[]VersionChange) {
	if len(a) == len(b) {
		// Compare index-wise when element maps share an id; otherwise only report size/whole change.
		sameShape := true
		for i := range a {
			if _, ok := a[i].(map[string]any); !ok {
				sameShape = false
				break
			}
		}
		if sameShape {
			for i := range a {
				if fmt.Sprint(a[i]) != fmt.Sprint(b[i]) {
					*out = append(*out, VersionChange{Scope: path, Change: "changed", From: a[i], To: b[i]})
				}
			}
			return
		}
	}
	if fmt.Sprint(a) != fmt.Sprint(b) {
		*out = append(*out, VersionChange{Scope: path, Field: "array", From: fmt.Sprintf("%d rows", len(a)), To: fmt.Sprintf("%d rows", len(b)), Change: "replaced"})
	}
}

func (p *Platform) ArchiveVersion(ctx context.Context, actorID, versionID string) error {
	v, _, wsID, err := p.LoadVersionRow(ctx, versionID)
	if err != nil {
		return err
	}
	if v.Status == "archived" {
		return nil
	}
	var children int
	if err := p.DB.QueryRow(`SELECT COUNT(*) FROM workspace_versions WHERE parent_id=? AND status='active'`, versionID).Scan(&children); err != nil {
		return err
	}
	if children > 0 {
		return E(409, "version_has_children", "该版本仍有未归档的子分支，不能撤销")
	}
	tx, err := p.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE workspace_versions SET status='archived' WHERE id=? AND status='active'`, versionID); err != nil {
		tx.Rollback()
		return err
	}
	var head string
	_ = tx.QueryRowContext(ctx, `SELECT head_version_id FROM workspaces WHERE id=?`, wsID).Scan(&head)
	if head == versionID {
		var newHead string
		_ = tx.QueryRowContext(ctx, `SELECT id FROM workspace_versions WHERE workspace_id=? AND status='active' ORDER BY rowid DESC LIMIT 1`, wsID).Scan(&newHead)
		if _, err := tx.ExecContext(ctx, `UPDATE workspaces SET head_version_id=? WHERE id=?`, newHead, wsID); err != nil {
			tx.Rollback()
			return err
		}
	}
	_, _ = tx.ExecContext(ctx, `INSERT INTO platform_events(workspace_id,job_id,kind,message,data_json,at) VALUES(?,?,?,?,?,?)`, wsID, "", "version.archived", "已撤销未发布分支 "+v.Label, mustJSON(map[string]any{"version_id": versionID, "actor": actorID}), nowStamp())
	if err := tx.Commit(); err != nil {
		return err
	}
	return nil
}

func (p *Platform) RenameVersion(ctx context.Context, actorID, versionID, label, note string) error {
	if strings.TrimSpace(label) == "" {
		return E(400, "label_required", "版本标题不能为空")
	}
	res, err := p.DB.ExecContext(ctx, `UPDATE workspace_versions SET label=?, note=? WHERE id=?`, label, note, versionID)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return E(404, "version_not_found", "数据版本不存在")
	}
	return nil
}

func (p *Platform) UpdateWorkspace(ctx context.Context, actorID, id, name, description string, archived *bool) error {
	if name == "" && description == "" && archived == nil {
		return nil
	}
	tx, err := p.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if name != "" {
		if _, err := tx.ExecContext(ctx, `UPDATE workspaces SET name=? WHERE id=?`, strings.TrimSpace(name), id); err != nil {
			tx.Rollback()
			return err
		}
	}
	if description != "" {
		if _, err := tx.ExecContext(ctx, `UPDATE workspaces SET description=? WHERE id=?`, description, id); err != nil {
			tx.Rollback()
			return err
		}
	}
	if archived != nil {
		v := 0
		if *archived {
			v = 1
		}
		if _, err := tx.ExecContext(ctx, `UPDATE workspaces SET archived=? WHERE id=?`, v, id); err != nil {
			tx.Rollback()
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if _, err := p.GetWorkspace(ctx, id); err != nil {
		return err
	}
	return nil
}

// CloneWorkspace copies the current head into a new independent workspace.
func (p *Platform) CloneWorkspace(ctx context.Context, actorID, id string) (*PlatformWorkspace, error) {
	w, err := p.GetWorkspace(ctx, id)
	if err != nil {
		return nil, err
	}
	if w.HeadVersionID == "" {
		return nil, E(409, "no_version", "空白工作区没有可复制版本")
	}
	data, err := p.LoadVersionData(ctx, w.HeadVersionID)
	if err != nil {
		return nil, err
	}
	nw, err := p.CreateWorkspace(ctx, actorID, w.Name+"（副本）", w.Description, "blank")
	if err != nil {
		return nil, err
	}
	tx, err := p.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	if _, err := p.InsertVersion(ctx, tx, nw.ID, "", "V01 · 复制自 "+w.Name, "由工作区复制生成", "replay", data, nil, "工作区副本", actorID); err != nil {
		tx.Rollback()
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return p.GetWorkspace(ctx, nw.ID)
}

// ReplayVersion is a deterministic copy of an immutable version (same hash, new ID).
func (p *Platform) ReplayVersion(ctx context.Context, actorID, versionID string) (*VersionSummary, error) {
	v, d, wsID, err := p.LoadVersionRow(ctx, versionID)
	if err != nil {
		return nil, err
	}
	tx, err := p.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	nv, err := p.InsertVersion(ctx, tx, wsID, versionID, v.Label+"（重放副本）", "重放同一数据快照；模型/参数在运行记录中另行固定", "replay", d, nil, "重放副本", actorID)
	if err != nil {
		tx.Rollback()
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return nv, nil
}

var _ = sql.ErrNoRows
