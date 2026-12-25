package linepilot

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strconv"
	"strings"
)

const orderCSVTemplate = "\ufefforder_id,customer,line_no,item_id,qty,due_at,priority_weight\nSO-IMPORT-001,示例客户（虚构）,1,CTRL-A,2,2027-03-08T16:00:00+08:00,3\nSO-IMPORT-001,示例客户（虚构）,2,SHELL-A,2,2027-03-08T16:00:00+08:00,3\n"

var orderCSVColumns = []string{"order_id", "customer", "line_no", "item_id", "qty", "due_at", "priority_weight"}

type ImportIssue struct {
	Row     int    `json:"row"`
	Field   string `json:"field"`
	Code    string `json:"code"`
	Message string `json:"message"`
	Value   string `json:"value,omitempty"`
}

type ImportOrderRow struct {
	OrderID        string `json:"order_id"`
	Customer       string `json:"customer"`
	LineNo         int    `json:"line_no"`
	ItemID         string `json:"item_id"`
	Qty            int    `json:"qty"`
	DueAt          string `json:"due_at"`
	PriorityWeight int    `json:"priority_weight"`
}

type ImportBatchView struct {
	ID           string           `json:"id"`
	Kind         string           `json:"kind"`
	Filename     string           `json:"filename"`
	Status       string           `json:"status"`
	RowCount     int              `json:"row_count"`
	ValidRows    int              `json:"valid_rows"`
	OrderCount   int              `json:"order_count"`
	Errors       []ImportIssue    `json:"errors"`
	Rows         []ImportOrderRow `json:"rows"`
	CanCommit    bool             `json:"can_commit"`
	StateVersion int              `json:"state_version"`
	Receipt      json.RawMessage  `json:"receipt,omitempty"`
	CreatedAt    string           `json:"created_at"`
}

func (s *Service) PreviewOrderImport(ctx context.Context, actorID, filename, content, idemKey string) (*ImportBatchView, error) {
	content = strings.TrimPrefix(content, "\ufeff")
	if strings.TrimSpace(content) == "" {
		return nil, fieldsE(400, "empty_import", "CSV 内容为空", map[string]any{"field": "content"})
	}
	sum := sha256.Sum256([]byte(content))
	hash := hex.EncodeToString(sum[:])
	if strings.TrimSpace(idemKey) == "" {
		idemKey = "orders:" + hash
	}
	if len(idemKey) > 160 {
		return nil, fieldsE(400, "invalid_idempotency_key", "导入幂等键过长（最多 160 字符）", map[string]any{"field": "idempotency_key"})
	}
	var existingID, existingStatus, existingHash string
	err := s.DB.QueryRowContext(ctx, `SELECT id,status,content_hash FROM import_batches WHERE kind='orders' AND idempotency_key=?`, idemKey).Scan(&existingID, &existingStatus, &existingHash)
	if err == nil {
		if existingHash != hash {
			return nil, E(409, "import_key_reused", "同一导入幂等键已用于另一份文件，请使用新的幂等键")
		}
		return s.getImportBatch(ctx, existingID)
	}
	if err != sql.ErrNoRows {
		return nil, err
	}
	rows, issues, rowCount := s.parseOrderCSV(ctx, content)
	status := "previewed"
	if len(issues) > 0 {
		status = "invalid"
	}
	validRows := len(rows)
	if len(issues) > 0 {
		validRows = 0
	}
	if len(issues) == 0 {
		orders := map[string]bool{}
		for _, r := range rows {
			orders[r.OrderID] = true
		}
	}
	orderCount := 0
	seen := map[string]bool{}
	for _, r := range rows {
		if !seen[r.OrderID] {
			seen[r.OrderID] = true
			orderCount++
		}
	}
	rowsRaw, _ := json.Marshal(rows)
	issuesRaw, _ := json.Marshal(issues)
	if issues == nil {
		issues = []ImportIssue{}
	}
	batchID, err := newDocID("IMP")
	if err != nil {
		return nil, err
	}
	st, err := s.state(ctx, s.DB)
	if err != nil {
		return nil, err
	}
	_, err = s.DB.ExecContext(ctx, `INSERT INTO import_batches(id,kind,filename,content_hash,idempotency_key,status,rows_json,errors_json,created_at,created_by,state_version)
		VALUES(?,?,?,?,?,?,?,?,?,?,?)`, batchID, "orders", strings.TrimSpace(filename), hash, idemKey, status, string(rowsRaw), string(issuesRaw), nowUTC(), actorID, st.StateVersion)
	if err != nil {
		// A concurrent identical preview may have won the UNIQUE race.
		if strings.Contains(strings.ToLower(err.Error()), "unique") {
			if eid, ehash := s.findImportKey(ctx, idemKey); eid != "" && ehash == hash {
				return s.getImportBatch(ctx, eid)
			}
		}
		return nil, err
	}
	return &ImportBatchView{ID: batchID, Kind: "orders", Filename: strings.TrimSpace(filename), Status: status, RowCount: rowCount, ValidRows: validRows, OrderCount: orderCount, Errors: issues, Rows: rows, CanCommit: status == "previewed", StateVersion: st.StateVersion, CreatedAt: st.ClockAt}, nil
}

func (s *Service) findImportKey(ctx context.Context, key string) (string, string) {
	var id, hash string
	_ = s.DB.QueryRowContext(ctx, `SELECT id,content_hash FROM import_batches WHERE kind='orders' AND idempotency_key=?`, key).Scan(&id, &hash)
	return id, hash
}

func (s *Service) parseOrderCSV(ctx context.Context, content string) ([]ImportOrderRow, []ImportIssue, int) {
	issues := []ImportIssue{}
	rowsOut := []ImportOrderRow{}
	reader := csv.NewReader(strings.NewReader(content))
	reader.FieldsPerRecord = -1
	reader.TrimLeadingSpace = false
	all, err := reader.ReadAll()
	if err != nil {
		return rowsOut, []ImportIssue{{Row: 1, Field: "csv", Code: "csv_parse", Message: "CSV 解析失败：" + err.Error()}}, 0
	}
	if len(all) < 2 {
		return rowsOut, []ImportIssue{{Row: 1, Field: "csv", Code: "csv_empty", Message: "CSV 必须包含表头与至少一行数据"}}, 0
	}
	header := make([]string, len(all[0]))
	for i, h := range all[0] {
		header[i] = strings.ToLower(strings.TrimSpace(strings.TrimPrefix(h, "\ufeff")))
	}
	col := map[string]int{}
	for i, h := range header {
		col[h] = i
	}
	for _, req := range orderCSVColumns {
		if _, ok := col[req]; !ok {
			issues = append(issues, ImportIssue{Row: 1, Field: req, Code: "missing_column", Message: "缺少必需列：" + req})
		}
	}
	rowCount := len(all) - 1
	if len(issues) > 0 {
		return rowsOut, issues, rowCount
	}
	// Load valid item ids once for explicit field-level error messages.
	activeItems := map[string]bool{}
	irows, err := s.DB.QueryContext(ctx, `SELECT id FROM items WHERE active=1`)
	if err != nil {
		issues = append(issues, ImportIssue{Row: 1, Field: "csv", Code: "db_error", Message: err.Error()})
		return rowsOut, issues, rowCount
	}
	for irows.Next() {
		var id string
		if irows.Scan(&id) == nil {
			activeItems[id] = true
		}
	}
	irows.Close()
	seenKey := map[string]bool{}
	seenItem := map[string]bool{}
	orderMeta := map[string]ImportOrderRow{}
	existingOrder := map[string]bool{}
	for i, rec := range all[1:] {
		rowNo := i + 2
		get := func(name string) string {
			idx := col[name]
			if idx >= len(rec) {
				return ""
			}
			return strings.TrimSpace(rec[idx])
		}
		if len(rec) != len(header) {
			issues = append(issues, ImportIssue{Row: rowNo, Field: "row", Code: "field_count", Message: fmt.Sprintf("列数 %d 与表头 %d 不一致", len(rec), len(header))})
			continue
		}
		row := ImportOrderRow{OrderID: get("order_id"), Customer: get("customer"), ItemID: get("item_id")}
		bad := false
		add := func(field, code, msg string) {
			bad = true
			issues = append(issues, ImportIssue{Row: rowNo, Field: field, Code: code, Message: msg, Value: get(field)})
		}
		if !orderIDRE.MatchString(row.OrderID) {
			add("order_id", "invalid_order_id", "订单号需为 3–40 位字母、数字、点、下划线或连字符")
		}
		if row.Customer == "" {
			add("customer", "missing_customer", "客户不能为空")
		}
		if n, err := strconv.Atoi(get("line_no")); err != nil || n <= 0 {
			add("line_no", "invalid_line_no", "行号必须为正整数")
		} else {
			row.LineNo = n
		}
		if !activeItems[row.ItemID] {
			add("item_id", "unknown_or_inactive_item", "物料不存在或已停用")
		}
		if n, err := strconv.Atoi(get("qty")); err != nil || n <= 0 {
			add("qty", "invalid_qty", "数量必须为正整数")
		} else {
			row.Qty = n
		}
		if t, err := parseInputTime(get("due_at")); err != nil {
			add("due_at", "invalid_due_at", "交期必须为带时区的 RFC3339 时间")
		} else {
			row.DueAt = t
		}
		if w, err := strconv.Atoi(get("priority_weight")); err != nil || w <= 0 {
			add("priority_weight", "invalid_weight", "优先级权重必须为正整数")
		} else {
			row.PriorityWeight = w
		}
		if seenKey[row.OrderID+"/"+strconv.Itoa(row.LineNo)] {
			add("line_no", "duplicate_line", "同一订单内行号重复")
		}
		seenKey[row.OrderID+"/"+strconv.Itoa(row.LineNo)] = true
		if seenItem[row.OrderID+"/"+row.ItemID] {
			add("item_id", "duplicate_item", "同一订单内物料重复；请合并为一行数量")
		}
		seenItem[row.OrderID+"/"+row.ItemID] = true
		if prev, ok := orderMeta[row.OrderID]; ok && !bad {
			if prev.Customer != row.Customer {
				add("customer", "inconsistent_order_meta", "同一订单的客户必须一致")
			}
			if prev.DueAt != row.DueAt {
				add("due_at", "inconsistent_order_meta", "同一订单的交期必须一致")
			}
			if prev.PriorityWeight != row.PriorityWeight {
				add("priority_weight", "inconsistent_order_meta", "同一订单的优先级权重必须一致")
			}
		}
		if _, ok := orderMeta[row.OrderID]; !ok && !bad {
			orderMeta[row.OrderID] = row
		}
		if !existingOrder[row.OrderID] {
			var cnt int
			_ = s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM orders WHERE id=?`, row.OrderID).Scan(&cnt)
			existingOrder[row.OrderID] = cnt > 0
			if cnt > 0 {
				add("order_id", "order_exists", "订单号已存在，导入不会覆盖既有订单")
			}
		} else {
			add("order_id", "order_exists", "订单号已存在，导入不会覆盖既有订单")
		}
		if !bad {
			rowsOut = append(rowsOut, row)
		}
	}
	if len(all)-1 > 0 && len(rowsOut) == 0 && len(issues) == 0 {
		issues = append(issues, ImportIssue{Row: 2, Field: "csv", Code: "no_rows", Message: "没有可导入的数据行"})
	}
	return rowsOut, issues, rowCount
}

func (s *Service) getImportBatch(ctx context.Context, id string) (*ImportBatchView, error) {
	var b ImportBatchView
	var rowsRaw, errorsRaw, receiptRaw string
	var created string
	err := s.DB.QueryRowContext(ctx, `SELECT id,kind,filename,status,rows_json,errors_json,state_version,COALESCE(receipt_json,'{}'),created_at FROM import_batches WHERE id=?`, id).
		Scan(&b.ID, &b.Kind, &b.Filename, &b.Status, &rowsRaw, &errorsRaw, &b.StateVersion, &receiptRaw, &created)
	if err == sql.ErrNoRows {
		return nil, E(404, "import_not_found", "导入批次不存在")
	}
	if err != nil {
		return nil, err
	}
	b.CreatedAt = created
	b.Rows = []ImportOrderRow{}
	b.Errors = []ImportIssue{}
	_ = json.Unmarshal([]byte(rowsRaw), &b.Rows)
	_ = json.Unmarshal([]byte(errorsRaw), &b.Errors)
	b.RowCount = len(b.Rows) + len(b.Errors)
	// RowCount in preview counts physical rows including invalid; stored separately is not critical here.
	b.OrderCount = len(uniqueImportOrders(b.Rows))
	b.ValidRows = 0
	if b.Status != "invalid" {
		b.ValidRows = len(b.Rows)
	}
	b.CanCommit = b.Status == "previewed"
	if strings.TrimSpace(receiptRaw) != "" && receiptRaw != "{}" {
		b.Receipt = json.RawMessage(receiptRaw)
	}
	// retain row count stored in JSON is not available; use rows + unique error rows for display
	b.RowCount = len(b.Rows)
	seenRows := map[int]bool{}
	for _, e := range b.Errors {
		if e.Row > 0 && !seenRows[e.Row] {
			seenRows[e.Row] = true
			b.RowCount++
		}
	}
	return &b, nil
}

func uniqueImportOrders(rows []ImportOrderRow) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, r := range rows {
		if !seen[r.OrderID] {
			seen[r.OrderID] = true
			out = append(out, r.OrderID)
		}
	}
	sort.Strings(out)
	return out
}

type ImportCommitResult struct {
	BatchID    string   `json:"batch_id"`
	Status     string   `json:"status"`
	OrderIDs   []string `json:"order_ids"`
	OrderCount int      `json:"order_count"`
	LineCount  int      `json:"line_count"`
	Replayed   bool     `json:"replayed"`
	Message    string   `json:"message,omitempty"`
}

func (s *Service) CommitOrderImport(ctx context.Context, actorID, batchID string) (*ImportBatchView, error) {
	var status string
	var rowsRaw, receipt string
	var previewVersion int
	err := s.DB.QueryRowContext(ctx, `SELECT status,rows_json,receipt_json,state_version FROM import_batches WHERE id=?`, batchID).Scan(&status, &rowsRaw, &receipt, &previewVersion)
	if err == sql.ErrNoRows {
		return nil, E(404, "import_not_found", "导入批次不存在")
	}
	if err != nil {
		return nil, err
	}
	if status == "committed" {
		return s.getImportBatch(ctx, batchID)
	}
	if status == "invalid" {
		return nil, E(422, "import_invalid", "导入预览存在错误，不能提交；错误批次没有写入任何业务数据")
	}
	var rows []ImportOrderRow
	if err := json.Unmarshal([]byte(rowsRaw), &rows); err != nil {
		return nil, err
	}
	var version int
	err = s.withTx(ctx, func(tx *sql.Tx) error {
		// Re-read inside the write transaction to make duplicate concurrent commits harmless.
		var curStatus string
		var curReceipt string
		if err := tx.QueryRowContext(ctx, `SELECT status,receipt_json FROM import_batches WHERE id=?`, batchID).Scan(&curStatus, &curReceipt); err != nil {
			return err
		}
		if curStatus == "committed" {
			return nil
		}
		if curStatus != "previewed" {
			return E(409, "import_state", "导入批次状态不可提交："+curStatus)
		}
		st, err := s.state(ctx, tx)
		if err != nil {
			return err
		}
		if st.StateVersion != previewVersion {
			if _, uerr := tx.ExecContext(ctx, `UPDATE import_batches SET status='stale' WHERE id=?`, batchID); uerr != nil {
				return uerr
			}
			return E(409, "import_stale", "预览后现场数据已变化，请重新上传并预览，不能原子提交过期批次")
		}
		grouped := map[string][]ImportOrderRow{}
		for _, r := range rows {
			grouped[r.OrderID] = append(grouped[r.OrderID], r)
		}
		ids := make([]string, 0, len(grouped))
		for id := range grouped {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		for _, oid := range ids {
			lines := grouped[oid]
			sort.Slice(lines, func(i, j int) bool { return lines[i].LineNo < lines[j].LineNo })
			first := lines[0]
			var cnt int
			if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM orders WHERE id=?`, oid).Scan(&cnt); err != nil {
				return err
			}
			if cnt > 0 {
				return E(409, "order_exists", "订单号已存在，原子提交已回滚："+oid)
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO orders(id,customer,status,due_at,priority_weight,revision,created_at,created_by,confirmed_at,notes) VALUES(?,?,'confirmed',?,?,1,?,?,?,?)`,
				oid, first.Customer, first.DueAt, first.PriorityWeight, st.ClockAt, actorID, st.ClockAt, "CSV 导入批次 "+batchID); err != nil {
				return err
			}
			for _, l := range lines {
				if _, err := tx.ExecContext(ctx, `INSERT INTO order_lines(order_id,line_no,item_id,qty) VALUES(?,?,?,?)`, oid, l.LineNo, l.ItemID, l.Qty); err != nil {
					return err
				}
			}
		}
		receiptObj := ImportCommitResult{BatchID: batchID, Status: "committed", OrderIDs: ids, OrderCount: len(ids), LineCount: len(rows), Message: fmt.Sprintf("已原子提交 %d 张订单 / %d 行；重复提交不会新增订单", len(ids), len(rows))}
		receiptRaw, _ := json.Marshal(receiptObj)
		if _, err := tx.ExecContext(ctx, `UPDATE import_batches SET status='committed',committed_at=?,receipt_json=? WHERE id=?`, st.ClockAt, string(receiptRaw), batchID); err != nil {
			return err
		}
		version, err = s.bumpState(ctx, tx, actorID, "orders.imported", "import_batch", batchID, map[string]any{"order_ids": ids, "orders": len(ids), "lines": len(rows)})
		return err
	})
	if err != nil {
		return nil, err
	}
	if version > 0 {
		s.afterChange("orders.imported", "import_batch", batchID, version)
	}
	return s.getImportBatch(ctx, batchID)
}

// guardCSV prevents spreadsheet formula injection for any untrusted text cell.
func guardCSV(s string) string {
	if s == "" {
		return s
	}
	switch s[0] {
	case '=', '+', '-', '@', '\t', '\r', '\n':
		return "'" + s
	}
	return s
}

func csvSafe(records [][]string) ([]byte, error) {
	var b strings.Builder
	b.WriteString("\ufeff")
	w := csv.NewWriter(&b)
	for _, rec := range records {
		guarded := make([]string, len(rec))
		for i, v := range rec {
			guarded[i] = guardCSV(v)
		}
		if err := w.Write(guarded); err != nil {
			return nil, err
		}
	}
	w.Flush()
	if err := w.Error(); err != nil {
		return nil, err
	}
	return []byte(b.String()), nil
}

var _ = io.EOF
var _ = http.StatusOK
