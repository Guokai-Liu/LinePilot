package linepilot

import (
	"context"
	"database/sql"
	"fmt"
	"regexp"
	"sort"
	"strings"
)

type WorkCenterView struct {
	ID       string        `json:"id"`
	Name     string        `json:"name"`
	Kind     string        `json:"kind"`
	Machines []MachineView `json:"machines"`
}

type MasterData struct {
	Items       []Item           `json:"items"`
	BOMs        []BomView        `json:"boms"`
	Suppliers   []Supplier       `json:"suppliers"`
	WorkCenters []WorkCenterView `json:"work_centers"`
	Machines    []MachineView    `json:"machines"`
	Shifts      []ShiftView      `json:"shifts"`
	Routes      []RouteView      `json:"routes"`
	State       ScenarioState    `json:"state"`
}

type StockSummary struct {
	OnHand     int
	Quarantine int
	Hold       int
	Rejected   int
	Reserved   int
}

func loadStockSummary(ctx context.Context, q Querier) (map[string]StockSummary, error) {
	out := map[string]StockSummary{}
	rows, err := q.QueryContext(ctx, `SELECT l.item_id,sl.bucket,COALESCE(SUM(sl.qty_delta),0)
		FROM lots l JOIN stock_ledger sl ON sl.lot_id=l.id WHERE l.frozen=0 GROUP BY l.item_id,sl.bucket`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var item, bucket string
		var qty int
		if err := rows.Scan(&item, &bucket, &qty); err != nil {
			rows.Close()
			return nil, err
		}
		s := out[item]
		switch bucket {
		case "available":
			s.OnHand += qty
		case "quarantine":
			s.Quarantine += qty
		case "hold":
			s.Hold += qty
		case "rejected":
			s.Rejected += qty
		}
		out[item] = s
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows, err = q.QueryContext(ctx, `SELECT r.item_id,COALESCE(SUM(r.qty),0) FROM reservations r JOIN lots l ON l.id=r.lot_id
		WHERE r.status='active' AND l.frozen=0 GROUP BY r.item_id`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var item string
		var qty int
		if err := rows.Scan(&item, &qty); err != nil {
			rows.Close()
			return nil, err
		}
		s := out[item]
		s.Reserved = qty
		out[item] = s
	}
	rows.Close()
	return out, rows.Err()
}

func (s *Service) ListMasterData(ctx context.Context) (*MasterData, error) {
	st, err := s.state(ctx, s.DB)
	if err != nil {
		return nil, err
	}
	summary, err := loadStockSummary(ctx, s.DB)
	if err != nil {
		return nil, err
	}
	md := &MasterData{State: st, Items: []Item{}, BOMs: []BomView{}, Suppliers: []Supplier{}, WorkCenters: []WorkCenterView{}, Machines: []MachineView{}, Shifts: []ShiftView{}, Routes: []RouteView{}}
	rows, err := s.DB.QueryContext(ctx, `SELECT id,name,kind,uom,safety_stock,lead_time_days,min_order_qty,pack_multiple,supplier_id,active FROM items ORDER BY id`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var it Item
		var sup sql.NullString
		var active int
		if err := rows.Scan(&it.ID, &it.Name, &it.Kind, &it.UOM, &it.SafetyStock, &it.LeadTimeDays, &it.MinOrderQty, &it.PackMultiple, &sup, &active); err != nil {
			rows.Close()
			return nil, err
		}
		if sup.Valid {
			v := sup.String
			it.SupplierID = &v
		}
		it.Active = active == 1
		ss := summary[it.ID]
		it.OnHand, it.Quarantine, it.Reserved, it.AvailableToPromise = ss.OnHand, ss.Quarantine, ss.Reserved, maxInt(0, ss.OnHand-ss.Reserved)
		md.Items = append(md.Items, it)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows, err = s.DB.QueryContext(ctx, `SELECT id,name,lead_time_days FROM suppliers ORDER BY id`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var sup Supplier
		if err := rows.Scan(&sup.ID, &sup.Name, &sup.LeadTimeDays); err != nil {
			rows.Close()
			return nil, err
		}
		md.Suppliers = append(md.Suppliers, sup)
	}
	rows.Close()
	boms, err := s.loadBOMViews(ctx)
	if err != nil {
		return nil, err
	}
	md.BOMs = boms
	routes, err := s.loadRouteViews(ctx)
	if err != nil {
		return nil, err
	}
	md.Routes = routes
	rows, err = s.DB.QueryContext(ctx, `SELECT m.id,m.name,m.work_center_id,COALESCE(w.name,''),m.speed_pct,m.active
		FROM machines m LEFT JOIN work_centers w ON w.id=m.work_center_id ORDER BY m.id`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var m MachineView
		var active int
		if err := rows.Scan(&m.ID, &m.Name, &m.WorkCenterID, &m.WorkCenter, &m.SpeedPct, &active); err != nil {
			rows.Close()
			return nil, err
		}
		m.Active = active == 1
		md.Machines = append(md.Machines, m)
	}
	rows.Close()
	rows, err = s.DB.QueryContext(ctx, `SELECT id,name,kind FROM work_centers ORDER BY id`)
	if err != nil {
		return nil, err
	}
	wcByID := map[string]*WorkCenterView{}
	for rows.Next() {
		var w WorkCenterView
		if err := rows.Scan(&w.ID, &w.Name, &w.Kind); err != nil {
			rows.Close()
			return nil, err
		}
		w.Machines = []MachineView{}
		md.WorkCenters = append(md.WorkCenters, w)
	}
	rows.Close()
	for i := range md.WorkCenters {
		wcByID[md.WorkCenters[i].ID] = &md.WorkCenters[i]
	}
	for _, m := range md.Machines {
		if wc := wcByID[m.WorkCenterID]; wc != nil {
			wc.Machines = append(wc.Machines, m)
		}
	}
	shifts, err := s.loadShifts(ctx)
	if err != nil {
		return nil, err
	}
	md.Shifts = shifts
	return md, nil
}

func (s *Service) loadBOMViews(ctx context.Context) ([]BomView, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT b.id,b.parent_item,it.name,b.revision,b.name,b.status
		FROM boms b JOIN items it ON it.id=b.parent_item ORDER BY b.status='active' DESC,b.parent_item,b.id`)
	if err != nil {
		return nil, err
	}
	out := []BomView{}
	idx := map[int64]int{}
	for rows.Next() {
		var b BomView
		if err := rows.Scan(&b.ID, &b.ParentItem, &b.ParentName, &b.Revision, &b.Name, &b.Status); err != nil {
			rows.Close()
			return nil, err
		}
		b.Lines = []BomLineView{}
		idx[b.ID] = len(out)
		out = append(out, b)
	}
	rows.Close()
	lineRows, err := s.DB.QueryContext(ctx, `SELECT bl.bom_id,bl.child_item,it.name,it.kind,bl.qty_per
		FROM bom_lines bl JOIN items it ON it.id=bl.child_item ORDER BY bl.bom_id,bl.child_item`)
	if err != nil {
		return nil, err
	}
	for lineRows.Next() {
		var bomID int64
		var l BomLineView
		if err := lineRows.Scan(&bomID, &l.ChildItemID, &l.ChildName, &l.ChildKind, &l.QtyPer); err != nil {
			lineRows.Close()
			return nil, err
		}
		if i, ok := idx[bomID]; ok {
			out[i].Lines = append(out[i].Lines, l)
		}
	}
	lineRows.Close()
	return out, lineRows.Err()
}

func (s *Service) loadRouteViews(ctx context.Context) ([]RouteView, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id,item_id,revision,name,status FROM routings ORDER BY item_id,id`)
	if err != nil {
		return nil, err
	}
	out := []RouteView{}
	idx := map[int64]int{}
	for rows.Next() {
		var r RouteView
		if err := rows.Scan(&r.ID, &r.ItemID, &r.Revision, &r.Name, &r.Status); err != nil {
			rows.Close()
			return nil, err
		}
		r.Ops = []RouteOperationView{}
		idx[r.ID] = len(out)
		out = append(out, r)
	}
	rows.Close()
	rows, err = s.DB.QueryContext(ctx, `SELECT ro.routing_id,ro.seq,ro.code,ro.name,ro.work_center_id,COALESCE(wc.name,''),ro.setup_min,ro.run_min_per_unit
		FROM route_operations ro LEFT JOIN work_centers wc ON wc.id=ro.work_center_id ORDER BY ro.routing_id,ro.seq`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var rid int64
		var op RouteOperationView
		if err := rows.Scan(&rid, &op.Seq, &op.Code, &op.Name, &op.WorkCenterID, &op.WorkCenterName, &op.SetupMin, &op.RunMinPerUnit); err != nil {
			rows.Close()
			return nil, err
		}
		if i, ok := idx[rid]; ok {
			out[i].Ops = append(out[i].Ops, op)
		}
	}
	rows.Close()
	return out, rows.Err()
}

type ItemUpdate struct {
	Name         *string `json:"name"`
	SafetyStock  *int    `json:"safety_stock"`
	LeadTimeDays *int    `json:"lead_time_days"`
	MinOrderQty  *int    `json:"min_order_qty"`
	PackMultiple *int    `json:"pack_multiple"`
	SupplierID   *string `json:"supplier_id"`
	Active       *bool   `json:"active"`
}

func (s *Service) UpdateItem(ctx context.Context, actorID, id string, in ItemUpdate) (*Item, error) {
	var version int
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		var cur Item
		var sup sql.NullString
		var active int
		err := tx.QueryRowContext(ctx, `SELECT id,name,kind,uom,safety_stock,lead_time_days,min_order_qty,pack_multiple,supplier_id,active FROM items WHERE id=?`, id).
			Scan(&cur.ID, &cur.Name, &cur.Kind, &cur.UOM, &cur.SafetyStock, &cur.LeadTimeDays, &cur.MinOrderQty, &cur.PackMultiple, &sup, &active)
		if err != nil {
			if err == sql.ErrNoRows {
				return E(404, "item_not_found", "物料不存在")
			}
			return err
		}
		if sup.Valid {
			v := sup.String
			cur.SupplierID = &v
		}
		if in.Name != nil {
			cur.Name = strings.TrimSpace(*in.Name)
			if cur.Name == "" {
				return fieldsE(400, "invalid_name", "物料名称不能为空", map[string]any{"field": "name"})
			}
		}
		if in.SafetyStock != nil {
			if *in.SafetyStock < 0 {
				return fieldsE(400, "invalid_safety_stock", "安全库存不能为负", map[string]any{"field": "safety_stock"})
			}
			cur.SafetyStock = *in.SafetyStock
		}
		if in.LeadTimeDays != nil {
			if *in.LeadTimeDays < 0 {
				return fieldsE(400, "invalid_lead_time", "提前期不能为负", map[string]any{"field": "lead_time_days"})
			}
			cur.LeadTimeDays = *in.LeadTimeDays
		}
		if in.MinOrderQty != nil {
			if *in.MinOrderQty < 1 {
				return fieldsE(400, "invalid_moq", "最小订货量必须至少为 1", map[string]any{"field": "min_order_qty"})
			}
			cur.MinOrderQty = *in.MinOrderQty
		}
		if in.PackMultiple != nil {
			if *in.PackMultiple < 1 {
				return fieldsE(400, "invalid_pack", "包装倍数必须至少为 1", map[string]any{"field": "pack_multiple"})
			}
			cur.PackMultiple = *in.PackMultiple
		}
		if in.SupplierID != nil {
			sid := strings.TrimSpace(*in.SupplierID)
			if sid == "" {
				sup = sql.NullString{}
			} else {
				var cnt int
				if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM suppliers WHERE id=?`, sid).Scan(&cnt); err != nil {
					return err
				}
				if cnt == 0 {
					return fieldsE(400, "invalid_supplier", "供应商不存在", map[string]any{"field": "supplier_id"})
				}
				sup = sql.NullString{String: sid, Valid: true}
			}
			cur.SupplierID = nil
			if sup.Valid {
				v := sup.String
				cur.SupplierID = &v
			}
		}
		if in.Active != nil {
			cur.Active = *in.Active
		}
		if _, err := tx.ExecContext(ctx, `UPDATE items SET name=?,safety_stock=?,lead_time_days=?,min_order_qty=?,pack_multiple=?,supplier_id=?,active=? WHERE id=?`,
			cur.Name, cur.SafetyStock, cur.LeadTimeDays, cur.MinOrderQty, cur.PackMultiple, nullIfEmptyPtr(cur.SupplierID), boolInt(cur.Active), id); err != nil {
			return err
		}
		version, err = s.bumpState(ctx, tx, actorID, "item.updated", "item", id, map[string]any{"name": cur.Name})
		return err
	})
	if err != nil {
		return nil, err
	}
	s.afterChange("item.updated", "item", id, version)
	md, err := s.ListMasterData(ctx)
	if err != nil {
		return nil, err
	}
	for i := range md.Items {
		if md.Items[i].ID == id {
			return &md.Items[i], nil
		}
	}
	return nil, E(404, "item_not_found", "物料不存在")
}

func nullIfEmptyPtr(p *string) any {
	if p == nil || *p == "" {
		return nil
	}
	return *p
}

type BomLineInput struct {
	ChildItemID string `json:"child_item_id"`
	QtyPer      int    `json:"qty_per"`
}

var bomRevisionRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,19}$`)

func (s *Service) CreateBOMRevision(ctx context.Context, actorID, parentID, revision, name string, lines []BomLineInput, activate bool) (*BomView, error) {
	parentID = strings.TrimSpace(parentID)
	revision = strings.TrimSpace(revision)
	fields := map[string]any{}
	if !bomRevisionRE.MatchString(revision) {
		return nil, fieldsE(400, "invalid_revision", "版本号非法：仅允许 1–20 位字母、数字、点、下划线或连字符", map[string]any{"field": "revision"})
	}
	if len(lines) == 0 {
		return nil, fieldsE(400, "empty_bom", "BOM 至少需要一条子件", map[string]any{"field": "lines"})
	}
	seen := map[string]bool{}
	for i, l := range lines {
		child := strings.TrimSpace(l.ChildItemID)
		if child == "" || seen[child] {
			fields[fmt.Sprintf("lines[%d].child_item_id", i)] = "子件为空或重复"
		}
		seen[child] = true
		if l.QtyPer <= 0 {
			fields[fmt.Sprintf("lines[%d].qty_per", i)] = "单位用量必须为正整数"
		}
	}
	if len(fields) > 0 {
		return nil, fieldsE(400, "invalid_bom_lines", "BOM 行校验失败", fields)
	}
	var version int
	var newID int64
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		var kind string
		var active int
		err := tx.QueryRowContext(ctx, `SELECT kind,active FROM items WHERE id=?`, parentID).Scan(&kind, &active)
		if err != nil {
			if err == sql.ErrNoRows {
				return fieldsE(400, "invalid_parent", "父件物料不存在："+parentID, map[string]any{"field": "parent_item"})
			}
			return err
		}
		if kind != "make" {
			return fieldsE(400, "invalid_parent_kind", "只有自制物料可以拥有 BOM："+parentID, map[string]any{"field": "parent_item"})
		}
		if active == 0 {
			return fieldsE(400, "inactive_parent", "父件物料已停用："+parentID, map[string]any{"field": "parent_item"})
		}
		var dup int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM boms WHERE parent_item=? AND revision=?`, parentID, revision).Scan(&dup); err != nil {
			return err
		}
		if dup > 0 {
			return fieldsE(409, "bom_revision_exists", "该物料已存在同版本 BOM："+revision, map[string]any{"field": "revision"})
		}
		for i, l := range lines {
			var cnt, act int
			if err := tx.QueryRowContext(ctx, `SELECT COUNT(*),COALESCE(MAX(active),0) FROM items WHERE id=?`, strings.TrimSpace(l.ChildItemID)).Scan(&cnt, &act); err != nil {
				return err
			}
			if cnt == 0 {
				return fieldsE(400, "invalid_child", "子件物料不存在："+l.ChildItemID, map[string]any{fmt.Sprintf("lines[%d].child_item_id", i): "无效物料"})
			}
			if act == 0 {
				return fieldsE(400, "inactive_child", "子件物料已停用："+l.ChildItemID, map[string]any{fmt.Sprintf("lines[%d].child_item_id", i): "物料停用"})
			}
			if strings.TrimSpace(l.ChildItemID) == parentID {
				return fieldsE(400, "bom_cycle", "BOM 不能直接引用自身："+parentID, map[string]any{fmt.Sprintf("lines[%d].child_item_id", i): "自引用形成环"})
			}
		}
		// Build candidate graph: the proposed revision replaces the active one
		// for cycle detection even if it is saved as draft (fail early).
		graph := map[string][]string{}
		rows, err := tx.QueryContext(ctx, `SELECT b.parent_item,bl.child_item FROM boms b JOIN bom_lines bl ON bl.bom_id=b.id WHERE b.status='active'`)
		if err != nil {
			return err
		}
		for rows.Next() {
			var p, c string
			if err := rows.Scan(&p, &c); err != nil {
				rows.Close()
				return err
			}
			graph[p] = append(graph[p], c)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		graph[parentID] = []string{}
		for _, l := range lines {
			graph[parentID] = append(graph[parentID], strings.TrimSpace(l.ChildItemID))
		}
		if cyc := findCycle(graph); len(cyc) > 0 {
			return fieldsE(400, "bom_cycle", "BOM 成环："+strings.Join(cyc, " → "), map[string]any{"cycle": cyc})
		}
		now := nowUTC()
		if st, err := s.state(ctx, tx); err == nil {
			now = st.ClockAt
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO boms(parent_item,revision,name,status,created_at,created_by) VALUES(?,?,?,?,?,?)`,
			parentID, revision, strings.TrimSpace(name), "draft", now, actorID)
		if err != nil {
			return err
		}
		newID, _ = res.LastInsertId()
		for _, l := range lines {
			if _, err := tx.ExecContext(ctx, `INSERT INTO bom_lines(bom_id,child_item,qty_per) VALUES(?,?,?)`, newID, strings.TrimSpace(l.ChildItemID), l.QtyPer); err != nil {
				return err
			}
		}
		if activate {
			if _, err := tx.ExecContext(ctx, `UPDATE boms SET status='obsolete' WHERE parent_item=? AND status='active' AND id<>?`, parentID, newID); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `UPDATE boms SET status='active' WHERE id=?`, newID); err != nil {
				return err
			}
		}
		version, err = s.bumpState(ctx, tx, actorID, "bom.created", "bom", fmt.Sprintf("%d", newID), map[string]any{"parent_item": parentID, "revision": revision, "activate": activate, "cycle_check": "passed"})
		return err
	})
	if err != nil {
		return nil, err
	}
	s.afterChange("bom.created", "bom", fmt.Sprintf("%d", newID), version)
	boms, err := s.loadBOMViews(ctx)
	if err != nil {
		return nil, err
	}
	for i := range boms {
		if boms[i].ID == newID {
			return &boms[i], nil
		}
	}
	return nil, E(404, "bom_not_found", "BOM 不存在")
}

// findCycle returns a cycle path with the repeated node at the end, or nil.
func findCycle(graph map[string][]string) []string {
	states := map[string]int{} // 0 unvisited, 1 visiting, 2 done
	stack := []string{}
	var dfs func(string) []string
	dfs = func(n string) []string {
		states[n] = 1
		stack = append(stack, n)
		children := append([]string(nil), graph[n]...)
		sort.Strings(children)
		for _, c := range children {
			if states[c] == 1 {
				idx := 0
				for i, v := range stack {
					if v == c {
						idx = i
						break
					}
				}
				out := append([]string(nil), stack[idx:]...)
				return append(out, c)
			}
			if states[c] == 0 {
				if cyc := dfs(c); len(cyc) > 0 {
					return cyc
				}
			}
		}
		stack = stack[:len(stack)-1]
		states[n] = 2
		return nil
	}
	nodes := make([]string, 0, len(graph))
	for n := range graph {
		nodes = append(nodes, n)
	}
	sort.Strings(nodes)
	for _, n := range nodes {
		if states[n] == 0 {
			if cyc := dfs(n); len(cyc) > 0 {
				return cyc
			}
		}
	}
	return nil
}

// buildActiveBOMGraph is used by MRP DB assembly and returns active revisions.
func (s *Service) buildActiveBOMGraph(ctx context.Context, q Querier) (map[string][]MRPBOMLine, error) {
	rows, err := q.QueryContext(ctx, `SELECT b.parent_item,b.revision,bl.child_item,bl.qty_per
		FROM boms b JOIN bom_lines bl ON bl.bom_id=b.id WHERE b.status='active' ORDER BY b.parent_item,bl.child_item`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]MRPBOMLine{}
	for rows.Next() {
		var parent, rev, child string
		var qty int
		if err := rows.Scan(&parent, &rev, &child, &qty); err != nil {
			return nil, err
		}
		out[parent] = append(out[parent], MRPBOMLine{ChildItem: child, QtyPer: qty, Revision: rev})
	}
	return out, rows.Err()
}

func validateBOMGraph(graph map[string][]string) error {
	if cyc := findCycle(graph); len(cyc) > 0 {
		return fieldsE(422, "bom_cycle", "BOM 成环："+strings.Join(cyc, " → "), map[string]any{"cycle": cyc})
	}
	return nil
}
