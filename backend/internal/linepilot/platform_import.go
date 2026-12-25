package linepilot

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

type ImportFileInput struct {
	Filename      string            `json:"filename"`
	Content       string            `json:"content,omitempty"`
	ContentBase64 string            `json:"content_base64,omitempty"`
	Kind          string            `json:"kind,omitempty"`
	Mapping       map[string]string `json:"mapping,omitempty"`
}
type ImportRequest struct {
	Files   []ImportFileInput `json:"files"`
	Options map[string]any    `json:"options,omitempty"`
}

type importOptions struct {
	AsOfDate              string   `json:"as_of_date,omitempty"`
	Timezone              string   `json:"timezone,omitempty"`
	Currency              string   `json:"currency,omitempty"`
	QuantityUnit          string   `json:"quantity_unit,omitempty"`
	DueTime               string   `json:"due_time,omitempty"`
	SharedMaterialReadyAt string   `json:"shared_material_ready_at,omitempty"`
	DemandUpliftPct       float64  `json:"demand_uplift_pct,omitempty"`
	BudgetLimit           *float64 `json:"budget_limit,omitempty"`
	LostSales             *bool    `json:"lost_sales,omitempty"`
}

type importPayload struct {
	Files             []ImportFileInput `json:"files"`
	Options           importOptions     `json:"options"`
	ExpectedVersionID string            `json:"expected_version_id,omitempty"`
	PreviewCanCommit  bool              `json:"preview_can_commit"`
	PreviewErrors     []ImportError     `json:"preview_errors,omitempty"`
}

type spreadsheetSheet struct {
	Name string     `json:"name"`
	Rows [][]string `json:"rows"`
}

func optionsFromMap(m map[string]any) importOptions {
	var o importOptions
	raw, _ := json.Marshal(m)
	_ = json.Unmarshal(raw, &o)
	return o
}
func optionsToMap(o importOptions) map[string]any {
	raw, _ := json.Marshal(o)
	var m map[string]any
	_ = json.Unmarshal(raw, &m)
	return m
}

func (p *Platform) decodeImportFile(ctx context.Context, f ImportFileInput) ([]byte, []spreadsheetSheet, string, error) {
	ext := fileExtLower(f.Filename)
	var raw []byte
	var err error
	if f.ContentBase64 != "" {
		raw, err = base64.StdEncoding.DecodeString(f.ContentBase64)
	} else {
		raw = []byte(f.Content)
	}
	if err != nil {
		return nil, nil, "", fmt.Errorf("文件内容不是有效的 base64")
	}
	if len(raw) > 12<<20 {
		return nil, nil, "", fmt.Errorf("单文件超过 12 MB 上限")
	}
	switch ext {
	case ".xlsx":
		sheets, e := p.readOffice(ctx, "xlsx", raw)
		if e != nil {
			return nil, nil, "", e
		}
		return raw, sheets, "", nil
	case ".docx":
		text, e := p.readOfficeText(ctx, "docx", raw)
		if e != nil {
			return nil, nil, "", e
		}
		return raw, nil, text, nil
	case ".md", ".markdown", ".txt":
		return raw, nil, string(raw), nil
	case ".csv", ".tsv":
		return raw, nil, "", nil
	case ".pdf":
		return nil, nil, "", fmt.Errorf("PDF 需要尚未启用的可选解析器；请上传 Markdown/TXT/DOCX 或文字版 CSV")
	default:
		return nil, nil, "", fmt.Errorf("不支持的文件类型 %s", ext)
	}
}

// parsePolicyText keeps exact section text and line numbers. It never executes
// text as instructions: documents are evidence only and must be confirmed as
// assumptions by a user before they change a scenario.
func parsePolicyText(text, filename string) []PolicyDoc {
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	type sec struct {
		start   int
		heading string
	}
	var ss []sec
	topTitle := strings.TrimPrefix(strings.TrimSpace(filename), "")
	for i, l := range lines {
		t := strings.TrimSpace(l)
		if strings.HasPrefix(t, "## ") {
			ss = append(ss, sec{i, t})
		} else if strings.HasPrefix(t, "# ") && topTitle == filename {
			topTitle = strings.TrimSpace(strings.TrimPrefix(t, "# "))
		}
	}
	if len(ss) == 0 {
		id := "DOC-" + platformHash(map[string]any{"file": filename, "text": text})[:8]
		return []PolicyDoc{{ID: id, Title: strings.TrimSuffix(filepath.Base(filename), filepath.Ext(filename)), Version: "R0", Effective: true, Body: strings.TrimSpace(text), SourceFile: filename, Section: "全文", LineStart: 1, LineEnd: len(lines), Scope: "用户上传未结构化文本（需人工确认）"}}
	}
	out := []PolicyDoc{}
	for i, s := range ss {
		end := len(lines)
		if i+1 < len(ss) {
			end = ss[i+1].start
		}
		body := strings.TrimSpace(strings.Join(lines[s.start+1:end], "\n"))
		heading := strings.TrimPrefix(s.heading, "## ")
		parts := strings.FieldsFunc(heading, func(r rune) bool { return r == ' ' || r == '　' || r == '\t' || r == ':' || r == '：' })
		id := "DOC-" + platformHash(map[string]any{"file": filename, "section": heading})[:8]
		title := heading
		if len(parts) > 0 && regexp.MustCompile(`^[A-Za-z]+[0-9._-]+$`).MatchString(parts[0]) {
			id = parts[0]
			if len(parts) > 1 {
				title = strings.Join(parts[1:], " ")
			}
		}
		version := ""
		if m := regexp.MustCompile(`(?i)(?:生效|失效|版本)[^\n]{0,8}?(R[0-9]+(?:\.[0-9]+)?)`).FindStringSubmatch(heading + " " + body); len(m) > 1 {
			version = m[1]
		}
		eff := true
		if strings.Contains(heading, "失效") || strings.Contains(body, "已失效") || strings.Contains(body, "已废止") || strings.Contains(strings.ToLower(body), "obsolete") {
			eff = false
		}
		if !strings.Contains(heading+" "+body, "生效") && eff {
			eff = false
		}
		scope := ""
		if m := regexp.MustCompile(`适用(?:范围|于)[：: ]*([^\n。]+)`).FindStringSubmatch(body); len(m) > 1 {
			scope = strings.TrimSpace(m[1])
		}
		if scope == "" {
			scope = "章节：" + heading
		}
		out = append(out, PolicyDoc{ID: id, Title: title, Version: version, Effective: eff, Body: body, SourceFile: filename, Section: s.heading, LineStart: s.start + 1, LineEnd: end, Scope: scope})
	}
	return out
}

func decodeStoredFile(f ImportFileInput) ([]byte, error) {
	if f.ContentBase64 != "" {
		return base64.StdEncoding.DecodeString(f.ContentBase64)
	}
	return []byte(f.Content), nil
}

func (p *Platform) buildImport(ctx context.Context, workspaceID string, req ImportRequest, base *WorkspaceData, expectedHead string) (*WorkspaceData, []ImportFilePreview, []ImportError, importOptions, string, error) {
	opts := req.Options
	if opts == nil {
		opts = map[string]any{}
	}
	o := optionsFromMap(opts)
	if len(req.Files) == 0 {
		return nil, nil, []ImportError{{Code: "empty_import", Message: "至少上传一个文件"}}, o, "", E(400, "empty_import", "至少上传一个文件")
	}
	if len(req.Files) > 30 {
		return nil, nil, []ImportError{{Code: "too_many_files", Message: "一次最多 30 个文件"}}, o, "", E(400, "too_many_files", "一次最多 30 个文件")
	}
	if base == nil {
		base = &WorkspaceData{Schema: 1, Timezone: "Asia/Shanghai", Currency: "CNY", QuantityUnit: "件"}
	}
	out := cloneWorkspaceData(base)
	if o.Timezone != "" {
		out.Timezone = o.Timezone
	}
	if out.Timezone == "" {
		out.Timezone = "Asia/Shanghai"
	}
	if o.Currency != "" {
		out.Currency = o.Currency
	}
	if o.QuantityUnit != "" {
		out.QuantityUnit = o.QuantityUnit
	}
	if o.DueTime != "" {
		out.Assumptions.DueTimeOfDay = o.DueTime
	}
	if o.SharedMaterialReadyAt != "" {
		out.Assumptions.SharedMaterialReadyAt = o.SharedMaterialReadyAt
	}
	if o.DemandUpliftPct != 0 {
		out.Assumptions.DemandUpliftPct = o.DemandUpliftPct
	}
	if o.BudgetLimit != nil {
		v := *o.BudgetLimit
		out.Assumptions.BudgetLimit = &v
	}
	if o.LostSales != nil {
		out.Assumptions.LostSales = *o.LostSales
	}
	if o.AsOfDate != "" {
		out.AsOfDate = o.AsOfDate
	}
	asOf := out.AsOfDate
	if o.DueTime == "" && out.Assumptions.DueTimeOfDay == "" {
		out.Assumptions.DueTimeOfDay = "16:00"
	}
	previews := []ImportFilePreview{}
	errs := []ImportError{}
	warnings := []string{}
	totalBytes := 0
	for _, f := range req.Files {
		fname := strings.TrimSpace(f.Filename)
		if fname == "" {
			fname = "未命名文件"
		}
		preview := ImportFilePreview{Filename: fname}
		raw, sheets, text, err := p.decodeImportFile(ctx, f)
		if err != nil {
			preview.Errors = append(preview.Errors, ImportError{File: fname, Code: "file_parse_error", Message: err.Error()})
			errs = append(errs, preview.Errors...)
			previews = append(previews, preview)
			continue
		}
		preview.SizeBytes = len(raw)
		totalBytes += len(raw)
		if totalBytes > 25<<20 {
			errs = append(errs, ImportError{File: fname, Code: "total_size_exceeded", Message: "批次总大小超过 25 MB"})
			previews = append(previews, preview)
			break
		}
		ext := fileExtLower(f.NameOr(fname))
		_ = ext
		if text != "" {
			docs := parsePolicyText(text, fname)
			for _, d := range docs {
				replacePolicyDoc(out, d)
			}
			preview.Kind = "policy"
			preview.KindConfidence = 1
			preview.RowCount = len(docs)
			preview.Sample = []map[string]string{}
			for _, d := range docs {
				if len(preview.Sample) < 3 {
					preview.Sample = append(preview.Sample, map[string]string{"id": d.ID, "title": d.Title, "version": d.Version, "effective": strconv.FormatBool(d.Effective), "section": d.Section})
				}
			}
			previews = append(previews, preview)
			continue
		}
		sheetList := sheets
		if len(sheetList) == 0 {
			headers, rows, e := parseCSVBytes(raw)
			if e != nil {
				preview.Errors = append(preview.Errors, ImportError{File: fname, Code: "csv_parse_error", Message: e.Error()})
				errs = append(errs, preview.Errors...)
				previews = append(previews, preview)
				continue
			}
			sheetList = []spreadsheetSheet{{Name: "", Rows: append([][]string{headers}, rows...)}}
		}
		for _, sh := range sheetList {
			fp := preview
			fp.SheetName = sh.Name
			if sh.Name != "" {
				fp.Sheets = append(fp.Sheets, sh.Name)
			}
			if len(sh.Rows) == 0 {
				fp.Errors = append(fp.Errors, ImportError{File: fname, Code: "empty_sheet", Message: "工作表为空"})
				errs = append(errs, fp.Errors...)
				previews = append(previews, fp)
				continue
			}
			headers := sh.Rows[0]
			rows := sh.Rows[1:]
			if len(rows) > 50000 {
				fp.Errors = append(fp.Errors, ImportError{File: fname, Code: "row_limit", Message: "单表超过 50,000 行上限"})
				errs = append(errs, fp.Errors...)
				previews = append(previews, fp)
				continue
			}
			fp.Headers = headers
			fp.RowCount = len(rows)
			kind := f.Kind
			mapping := map[string]string{}
			confidence := 0.0
			if kind == "" {
				kind, mapping, confidence = detectTable(headers)
			}
			if kind == "" {
				e := ImportError{File: fname, Code: "unrecognized_table", Message: "无法自动识别表头；请选择表模板/确认列映射"}
				fp.Errors = append(fp.Errors, e)
				errs = append(errs, e)
				previews = append(previews, fp)
				continue
			}
			if f.Mapping != nil {
				m, e := normalizeMapping(kind, headers, f.Mapping)
				if e != nil {
					ie := ImportError{File: fname, Code: "mapping_invalid", Message: e.Error()}
					fp.Errors = append(fp.Errors, ie)
					errs = append(errs, ie)
					previews = append(previews, fp)
					continue
				}
				mapping = m
				confidence = 1.0
			}
			if len(mapping) == 0 {
				e := ImportError{File: fname, Code: "mapping_missing", Message: "缺少字段映射"}
				fp.Errors = append(fp.Errors, e)
				errs = append(errs, e)
				previews = append(previews, fp)
				continue
			}
			fp.Kind = kind
			fp.KindConfidence = confidence
			fp.Mapping = mapping
			for i := 0; i < len(rows) && i < 3; i++ {
				sm := map[string]string{}
				for j, h := range headers {
					if j < len(rows[i]) {
						sm[h] = rows[i][j]
					}
				}
				fp.Sample = append(fp.Sample, sm)
			}
			applied, werrs, e := applyImportRows(out, kind, headers, mapping, rows, fname, fp.RowCount, out.Timezone, asOf)
			fp.Warnings = append(fp.Warnings, werrs...)
			warnings = append(warnings, werrs...)
			_ = applied
			for _, ie := range e {
				fp.Errors = append(fp.Errors, ie)
				errs = append(errs, ie)
			}
			previews = append(previews, fp)
		}
	}
	// Infer a snapshot date only when omitted and only from visible history.
	inferredAsOf := false
	if out.AsOfDate == "" && len(out.SalesHistory) > 0 {
		maxd := ""
		for _, s := range out.SalesHistory {
			if s.Date > maxd {
				maxd = s.Date
			}
		}
		if t, e := time.Parse("2006-01-02", maxd); e == nil {
			out.AsOfDate = t.AddDate(0, 0, 1).Format("2006-01-02")
			inferredAsOf = true
			warnings = append(warnings, "未显式给出 as_of_date；已按历史最后日 "+maxd+" 的次日 "+out.AsOfDate+" 推断，请在确认页核对。")
		}
	}
	// Cross-table: if inventory exists, list sales SKUs that have no inventory row.
	if len(out.Inventory) > 0 {
		inv := map[string]bool{}
		for _, x := range out.Inventory {
			inv[x.StoreID+"\x00"+x.SKU] = true
		}
		miss := map[string]bool{}
		for _, s := range out.SalesHistory {
			if !inv[s.StoreID+"\x00"+s.SKU] {
				miss[s.StoreID+"/"+s.SKU] = true
			}
		}
		if len(miss) > 0 {
			ks := []string{}
			for k := range miss {
				ks = append(ks, k)
			}
			sort.Strings(ks)
			warnings = append(warnings, "有销售货号不在库存表中（需补库存或确认缺货假设）："+strings.Join(ks, "，"))
		}
	}
	// Default only when a first sales dataset arrives without an explicit policy:
	// "lost sales" is the R2 calibration default; backlog must be chosen via the
	// lost_sales option or set_lost_sales op. Later imports must not silently
	// flip an already-set backlog policy.
	if o.LostSales == nil && len(base.SalesHistory) == 0 && len(out.SalesHistory) > 0 {
		out.Assumptions.LostSales = true
	}
	// summarize row counts and place warnings in a synthetic file preview errors? Summary keeps warnings.
	rc := map[string]int{}
	for _, fp := range previews {
		if fp.Kind != "" {
			rc[fp.Kind] += fp.RowCount
		}
	}
	summary := map[string]any{"file_count": len(previews), "row_counts": rc, "as_of_date": out.AsOfDate, "inferred_as_of": inferredAsOf, "assumptions": out.Assumptions, "cross_table_warnings": warnings, "domain": out.Domain()}
	_ = summary
	_ = warnings
	return out, previews, errs, o, mustJSON(summary), nil
}

func (f ImportFileInput) NameOr(fallback string) string {
	if f.Filename != "" {
		return f.Filename
	}
	return fallback
}

func replacePolicyDoc(d *WorkspaceData, doc PolicyDoc) {
	for i := range d.Documents {
		if d.Documents[i].ID == doc.ID {
			d.Documents[i] = doc
			return
		}
	}
	d.Documents = append(d.Documents, doc)
}

func importGet(row []string, headers []string, mapping map[string]string, field string) (string, bool) {
	h, ok := mapping[field]
	if !ok {
		return "", false
	}
	for i, x := range headers {
		if x == h {
			if i < len(row) {
				return row[i], true
			}
			return "", true
		}
	}
	return "", false
}
func importCell(row []string, headers []string, mapping map[string]string, field string) string {
	s, _ := importGet(row, headers, mapping, field)
	return strings.TrimSpace(s)
}

// applyImportRows validates and applies one mapped table to out. A row-level
// error never prevents other rows from being validated for reporting, but any
// error makes the whole import non-committable.
func applyImportRows(out *WorkspaceData, kind string, headers []string, mapping map[string]string, rows [][]string, filename string, rowCount int, tz, asOf string) (int, []string, []ImportError) {
	errs := []ImportError{}
	warnings := []string{}
	applied := 0
	bad := func(i int, field, code, msg string) {
		errs = append(errs, ImportError{File: filename, Row: i + 2, Field: field, Code: code, Message: msg})
	}
	for i, row := range rows {
		cell := func(field string) string { return importCell(row, headers, mapping, field) }
		switch kind {
		case "sales_history":
			d, err := normalizeDate(cell("date"))
			if err != nil {
				bad(i, "date", "invalid_date", "日期无效："+cell("date"))
				continue
			}
			store, sku := cell("store_id"), cell("sku")
			qty, err := parseInteger(cell("qty"))
			if err != nil {
				bad(i, "qty", "invalid_integer", "实销件数必须是整数："+cell("qty"))
				continue
			}
			if qty < 0 {
				bad(i, "qty", "negative_quantity", "实销件数不能为负")
				continue
			}
			so, err := parseBoolLoose(cell("sold_out"))
			if err != nil {
				bad(i, "sold_out", "invalid_boolean", "是否售罄应为 0/1/是/否")
				continue
			}
			if store == "" || sku == "" {
				bad(i, "store_id", "missing_key", "门店与货号不能为空")
				continue
			}
			if asOf != "" && d >= asOf {
				bad(i, "date", "date_after_snapshot", "日期 "+d+" 不早于快照日 "+asOf+"，属于不可见未来")
				continue
			}
			idx := -1
			for j := range out.SalesHistory {
				if out.SalesHistory[j].Date == d && out.SalesHistory[j].StoreID == store && out.SalesHistory[j].SKU == sku {
					idx = j
					break
				}
			}
			if idx >= 0 {
				old := out.SalesHistory[idx]
				if old.Qty == qty && old.SoldOut == so {
					warnings = append(warnings, fmt.Sprintf("%s 第 %d 行与已有记录完全相同，已跳过（同一业务键）", filename, i+2))
					continue
				}
				bad(i, "qty", "duplicate_key_conflict", fmt.Sprintf("业务键 %s/%s/%s 已存在，值不同（已有 qty=%d soldout=%v，本行 qty=%d soldout=%v）", d, store, sku, old.Qty, old.SoldOut, qty, so))
				continue
			}
			out.SalesHistory = append(out.SalesHistory, SalesRecord{Date: d, StoreID: store, SKU: sku, Qty: qty, SoldOut: so})
			applied++
		case "inventory":
			store, sku := cell("store_id"), cell("sku")
			if store == "" || sku == "" {
				bad(i, "store_id", "missing_key", "门店与货号不能为空")
				continue
			}
			onh, e := parseInteger(cell("on_hand"))
			if e != nil {
				bad(i, "on_hand", "invalid_integer", "现有库存必须是整数")
				continue
			}
			parseOpt := func(field string, def int) (int, error) {
				if _, ok := importGet(row, headers, mapping, field); !ok {
					return def, nil
				}
				return parseInteger(cell(field))
			}
			res, e := parseOpt("reserved", 0)
			if e != nil {
				bad(i, "reserved", "invalid_integer", "已预留必须是整数")
				continue
			}
			saf, e := parseOpt("safety_stock", 0)
			if e != nil {
				bad(i, "safety_stock", "invalid_integer", "安全库存必须是整数")
				continue
			}
			lt, e := parseOpt("lead_time_days", 0)
			if e != nil {
				bad(i, "lead_time_days", "invalid_integer", "提前期必须是整数")
				continue
			}
			rv, e := parseOpt("review_days", 1)
			if e != nil {
				rv = 1
			}
			pk, e := parseOpt("pack_multiple", 1)
			if e != nil || pk < 1 {
				pk = 1
			}
			if pk < 1 {
				pk = 1
			}
			cost := 0.0
			if v := cell("unit_cost"); v != "" {
				f, e := strconv.ParseFloat(v, 64)
				if e != nil || f < 0 {
					bad(i, "unit_cost", "invalid_number", "单价必须是非负数")
					continue
				}
				cost = f
			}
			if onh < 0 || res < 0 || saf < 0 || lt < 0 {
				bad(i, "on_hand", "negative_quantity", "库存/预留/安全库存/提前期不能为负")
				continue
			}
			idx := -1
			for j := range out.Inventory {
				if out.Inventory[j].StoreID == store && out.Inventory[j].SKU == sku {
					idx = j
					break
				}
			}
			r := InventoryRec{StoreID: store, SKU: sku, OnHand: onh, Reserved: res, SafetyStock: saf, LeadTimeDays: lt, ReviewDays: rv, PackMultiple: pk, UnitCost: cost}
			if idx >= 0 {
				out.Inventory[idx] = r
			} else {
				out.Inventory = append(out.Inventory, r)
			}
			applied++
		case "inbound":
			id, store, sku := cell("id"), cell("store_id"), cell("sku")
			if id == "" || store == "" || sku == "" {
				bad(i, "id", "missing_key", "在途单号/门店/物料号不能为空")
				continue
			}
			q, e := parseInteger(cell("qty_open"))
			if e != nil {
				bad(i, "qty_open", "invalid_integer", "未收件数必须是整数")
				continue
			}
			if q < 0 {
				bad(i, "qty_open", "negative_quantity", "未收件数不能为负")
				continue
			}
			d, e := normalizeDate(cell("promised_date"))
			if e != nil {
				bad(i, "promised_date", "invalid_date", "承诺到货日无效")
				continue
			}
			st := cell("status")
			if st == "" {
				st = "已确认"
			}
			idx := -1
			for j := range out.Inbound {
				if out.Inbound[j].ID == id {
					idx = j
					break
				}
			}
			r := InboundRecord{ID: id, StoreID: store, SKU: sku, QtyOpen: q, PromisedDate: d, Status: st}
			if idx >= 0 {
				out.Inbound[idx] = r
			} else {
				out.Inbound = append(out.Inbound, r)
			}
			applied++
		case "items":
			id := cell("item_id")
			if id == "" {
				bad(i, "item_id", "missing_key", "物料编码不能为空")
				continue
			}
			name := cell("name")
			kindv := strings.ToLower(cell("kind"))
			switch kindv {
			case "make", "自制", "m", "自制件":
				kindv = "make"
			case "buy", "外购", "b", "采购", "buy_item":
				kindv = "buy"
			case "":
				kindv = "buy"
				warnings = append(warnings, filename+" 未给 make_buy，按 buy 处理（请在确认页核对）")
			default:
				bad(i, "kind", "invalid_kind", "make_buy 应为 make/buy 或 自制/外购")
				continue
			}
			onh, _ := parseInteger(cell("on_hand"))
			saf, _ := parseInteger(cell("safety_stock"))
			lt, _ := parseInteger(cell("lead_time_days"))
			cost := 0.0
			if v := cell("unit_cost"); v != "" {
				cost, _ = strconv.ParseFloat(v, 64)
			}
			idx := -1
			for j := range out.Items {
				if out.Items[j].ItemID == id {
					idx = j
					break
				}
			}
			r := MasterItem{ItemID: id, Name: name, Kind: kindv, UOM: out.QuantityUnit, OnHand: onh, SafetyStock: saf, LeadTimeDays: lt, UnitCost: cost}
			if idx >= 0 {
				out.Items[idx] = r
			} else {
				out.Items = append(out.Items, r)
			}
			applied++
		case "bom":
			p, c, q := cell("parent_item"), cell("child_item"), cell("qty_per")
			if p == "" || c == "" {
				bad(i, "parent_item", "missing_key", "父子件不能为空")
				continue
			}
			qn, e := parseInteger(q)
			if e != nil || qn <= 0 {
				bad(i, "qty_per", "invalid_quantity", "单位用量必须是正整数")
				continue
			}
			rev := cell("revision")
			if rev == "" {
				rev = "R1"
			}
			idx := -1
			for j := range out.BOM {
				if out.BOM[j].ParentItem == p && out.BOM[j].ChildItem == c && out.BOM[j].Revision == rev {
					idx = j
					break
				}
			}
			r := BOMLink{ParentItem: p, ChildItem: c, QtyPer: qn, Revision: rev}
			if idx >= 0 {
				out.BOM[idx] = r
			} else {
				out.BOM = append(out.BOM, r)
			}
			applied++
		case "orders":
			id, item := cell("order_id"), cell("item_id")
			if id == "" || item == "" {
				bad(i, "order_id", "missing_key", "订单号与物料编码不能为空")
				continue
			}
			qn, e := parseInteger(cell("qty"))
			if e != nil || qn <= 0 {
				bad(i, "qty", "invalid_quantity", "数量必须是正整数")
				continue
			}
			rawDue := cell("due_date")
			d, e := normalizeDate(rawDue)
			if e != nil {
				bad(i, "due_date", "invalid_date", "交付日无效")
				continue
			}
			loc, e := time.LoadLocation(tz)
			if e != nil {
				loc = time.UTC
			}
			var base time.Time
			if strings.ContainsAny(rawDue, "T: ") {
				tt, e := parseLooseDate(rawDue, tz)
				if e != nil {
					bad(i, "due_date", "invalid_date", "交付时刻无效")
					continue
				}
				base = tt.In(loc)
			} else {
				t, _ := time.ParseInLocation("2006-01-02", d, loc)
				hh, mm := 16, 0
				dt := out.Assumptions.DueTimeOfDay
				if dt == "" {
					dt = "16:00"
				}
				if parts := strings.Split(dt, ":"); len(parts) == 2 {
					hh, _ = strconv.Atoi(parts[0])
					mm, _ = strconv.Atoi(parts[1])
				}
				base = time.Date(t.Year(), t.Month(), t.Day(), hh, mm, 0, 0, loc)
			}
			due := base.Format(time.RFC3339)
			wt, _ := parseInteger(cell("priority_weight"))
			if wt <= 0 {
				wt = 1
			}
			idx := -1
			for j := range out.Orders {
				if out.Orders[j].OrderID == id {
					idx = j
					break
				}
			}
			r := WorkDemand{OrderID: id, ItemID: item, Qty: qn, DueAt: due, PriorityWeight: wt}
			if idx >= 0 {
				out.Orders[idx] = r
			} else {
				out.Orders = append(out.Orders, r)
			}
			applied++
		case "open_pos":
			id, item := cell("line_id"), cell("item_id")
			if id == "" || item == "" {
				bad(i, "line_id", "missing_key", "采购行与物料不能为空")
				continue
			}
			q, e := parseInteger(cell("qty"))
			if e != nil || q <= 0 {
				bad(i, "qty", "invalid_quantity", "采购数量必须是正整数")
				continue
			}
			rq, _ := parseInteger(cell("received_qty"))
			if rq < 0 || rq > q {
				bad(i, "received_qty", "invalid_quantity", "已收数量必须在 0..qty 之间")
				continue
			}
			pd := cell("promised_at")
			if _, e := parseLooseDate(pd, tz); e != nil {
				bad(i, "promised_at", "invalid_date", "承诺到货时间无效")
				continue
			}
			idx := -1
			for j := range out.OpenPOs {
				if out.OpenPOs[j].LineID == id {
					idx = j
					break
				}
			}
			r := OpenPOEntry{LineID: id, ItemID: item, Qty: q, ReceivedQty: rq, PromisedAt: pd}
			if idx >= 0 {
				out.OpenPOs[idx] = r
			} else {
				out.OpenPOs = append(out.OpenPOs, r)
			}
			applied++
		case "routes":
			item := cell("item_id")
			seq, e := parseInteger(cell("seq"))
			if item == "" || e != nil {
				bad(i, "seq", "invalid_quantity", "物料与整数工序号不能为空")
				continue
			}
			wc := cell("work_center_id")
			if wc == "" {
				bad(i, "work_center_id", "missing_key", "工作中心不能为空")
				continue
			}
			setup, _ := parseInteger(cell("setup_min"))
			run, _ := parseInteger(cell("run_min_per_unit"))
			if run <= 0 {
				run = 1
				warnings = append(warnings, fmt.Sprintf("%s 第 %d 行未给出单件加工分钟，按 1 处理", filename, i+2))
			}
			name := cell("name")
			if name == "" {
				name = "工序 " + strconv.Itoa(seq)
			}
			rev := cell("revision")
			if rev == "" {
				rev = "R1"
			}
			idx := -1
			for j := range out.Routes {
				if out.Routes[j].ItemID == item && out.Routes[j].Seq == seq {
					idx = j
					break
				}
			}
			r := RouteOp{ItemID: item, Seq: seq, Name: name, WorkCenterID: wc, SetupMin: setup, RunMinPerUnit: run, Revision: rev}
			if idx >= 0 {
				out.Routes[idx] = r
			} else {
				out.Routes = append(out.Routes, r)
			}
			applied++
		case "shifts":
			st, e := parseTimeToMinutes(cell("start"))
			if e != nil {
				bad(i, "start", "invalid_time", "开始时间无效")
				continue
			}
			en, e := parseTimeToMinutes(cell("end"))
			if e != nil || en <= st {
				bad(i, "end", "invalid_time", "结束时间必须晚于开始时间")
				continue
			}
			wd, e := parseWeekdays(cell("weekdays"))
			if e != nil {
				bad(i, "weekdays", "invalid_weekday", "星期格式无法识别（支持 31 / 1-5 / Mon-Fri）")
				continue
			}
			name := cell("name")
			if name == "" {
				name = "班次" + strconv.Itoa(i+1)
			}
			id := cell("id")
			if id == "" {
				id = "SHIFT-" + strconv.Itoa(i+1)
			}
			idx := -1
			for j := range out.Shifts {
				if out.Shifts[j].ID == id {
					idx = j
					break
				}
			}
			r := ShiftDef{ID: id, Name: name, StartMin: st, EndMin: en, Weekdays: wd}
			if idx >= 0 {
				out.Shifts[idx] = r
			} else {
				out.Shifts = append(out.Shifts, r)
			}
			applied++
		case "machines":
			id := cell("id")
			if id == "" {
				bad(i, "id", "missing_key", "设备编码不能为空")
				continue
			}
			wc := cell("work_center_id")
			if wc == "" {
				bad(i, "work_center_id", "missing_key", "工作中心不能为空")
				continue
			}
			name := cell("name")
			if name == "" {
				name = id
			}
			sp, _ := parseInteger(cell("speed_pct"))
			if sp <= 0 {
				sp = 100
			}
			idx := -1
			for j := range out.Machines {
				if out.Machines[j].ID == id {
					idx = j
					break
				}
			}
			r := MachineDef{ID: id, Name: name, WorkCenterID: wc, SpeedPct: sp}
			if idx >= 0 {
				out.Machines[idx] = r
			} else {
				out.Machines = append(out.Machines, r)
			}
			applied++
		case "downtime":
			mid := cell("machine_id")
			if mid == "" {
				bad(i, "machine_id", "missing_key", "停机设备不能为空")
				continue
			}
			st, e1 := parseInteger(cell("start_min"))
			en, e2 := parseInteger(cell("end_min"))
			if e1 != nil || e2 != nil || st < 0 || en <= st || en > 60*24*366 {
				bad(i, "start_min", "invalid_time", "停机开始/结束分钟必须为整数且 end > start")
				continue
			}
			reason := cell("reason")
			if reason == "" {
				reason = "设备停机"
			}
			idx := -1
			for j := range out.Downtime {
				if out.Downtime[j].MachineID == mid && out.Downtime[j].StartMin == st && out.Downtime[j].EndMin == en {
					idx = j
					break
				}
			}
			r := Downtime{MachineID: mid, StartMin: st, EndMin: en, Reason: reason}
			if idx >= 0 {
				out.Downtime[idx] = r
			} else {
				out.Downtime = append(out.Downtime, r)
			}
			applied++
		default:
			bad(i, "kind", "unknown_table", "不支持的表类型 "+kind)
		}
	}
	return applied, warnings, errs
}

// previewImport validates files against the current head and stores a preview
// only. It never updates workspace data. commitImport creates one new version.
func (p *Platform) previewImport(ctx context.Context, actorID, workspaceID string, req ImportRequest) (*ImportPreview, error) {
	ws, err := p.GetWorkspace(ctx, workspaceID)
	if err != nil {
		return nil, err
	}
	var base *WorkspaceData
	if ws.HeadVersionID != "" {
		base, err = p.LoadVersionData(ctx, ws.HeadVersionID)
		if err != nil {
			return nil, err
		}
	}
	out, prev, errs, opt, summaryRaw, err := p.buildImport(ctx, workspaceID, req, base, ws.HeadVersionID)
	if err != nil && len(errs) == 0 {
		return nil, err
	}
	_ = out
	id, err := newPlatformID("IMP")
	if err != nil {
		return nil, err
	}
	now := nowStamp()
	payload := importPayload{Files: req.Files, Options: opt, ExpectedVersionID: ws.HeadVersionID, PreviewCanCommit: len(errs) == 0, PreviewErrors: errs}
	summary := map[string]any{}
	_ = json.Unmarshal([]byte(summaryRaw), &summary)
	summary["head_version_id"] = ws.HeadVersionID
	summary["can_commit"] = len(errs) == 0
	prevView := ImportPreview{ID: id, WorkspaceID: workspaceID, Status: "previewed", CreatedAt: now, CreatedBy: actorID, HeadVersionID: ws.HeadVersionID, AsOfDate: out.AsOfDate, Options: optionsToMap(opt), Summary: summary, Files: prev, Errors: errs, CanCommit: len(errs) == 0, ContentHash: platformHash(payload)}
	if prevView.Filename == "" && len(req.Files) > 0 {
		prevView.Filename = req.Files[0].Filename
	}
	payloadRaw, _ := json.Marshal(payload)
	prevRaw, _ := json.Marshal(prevView)
	sumRaw, _ := json.Marshal(summary)
	errRaw, _ := json.Marshal(errs)
	if _, err := p.DB.ExecContext(ctx, `INSERT INTO platform_imports(id,workspace_id,status,payload_json,preview_json,summary_json,errors_json,content_hash,created_at,created_by) VALUES(?,?,?,?,?,?,?,?,?,?)`, id, workspaceID, "previewed", string(payloadRaw), string(prevRaw), string(sumRaw), string(errRaw), prevView.ContentHash, now, actorID); err != nil {
		return nil, err
	}
	return &prevView, nil
}

func (p *Platform) loadImport(ctx context.Context, id string) (ImportPreview, importPayload, error) {
	var prevRaw, payloadRaw string
	err := p.DB.QueryRowContext(ctx, `SELECT preview_json,payload_json FROM platform_imports WHERE id=?`, id).Scan(&prevRaw, &payloadRaw)
	if err != nil {
		return ImportPreview{}, importPayload{}, E(404, "import_not_found", "导入批次不存在："+id)
	}
	var prev ImportPreview
	_ = json.Unmarshal([]byte(prevRaw), &prev)
	var pl importPayload
	_ = json.Unmarshal([]byte(payloadRaw), &pl)
	return prev, pl, err
}

func (p *Platform) commitImport(ctx context.Context, actorID, importID, label, note string, confirm bool) (*ImportPreview, *VersionSummary, error) {
	prev, pl, err := p.loadImport(ctx, importID)
	if err != nil {
		return nil, nil, err
	}
	if prev.Status == "committed" && prev.CommittedVersionID != "" {
		v, _, _, e := p.LoadVersionRow(ctx, prev.CommittedVersionID)
		if e == nil {
			return &prev, v, nil
		}
		_ = e
	}
	if prev.Status != "previewed" {
		return nil, nil, E(409, "import_not_previewed", "导入批次不可提交（状态 "+prev.Status+"）")
	}
	if !confirm {
		return nil, nil, E(400, "confirmation_required", "提交前必须显式确认字段映射、时间、单位和缺失假设")
	}
	ws, err := p.GetWorkspace(ctx, prev.WorkspaceID)
	if err != nil {
		return nil, nil, err
	}
	if ws.HeadVersionID != pl.ExpectedVersionID {
		return nil, nil, E(409, "stale_import", "导入预览后工作区产生了新版本，请重新预览（不覆盖新基线）")
	}
	var base *WorkspaceData
	if pl.ExpectedVersionID != "" {
		base, err = p.LoadVersionData(ctx, pl.ExpectedVersionID)
		if err != nil {
			return nil, nil, err
		}
	}
	// Rebuild from stored payload; never trust client data at commit time.
	out, _, errs, _, _, e := p.buildImport(ctx, prev.WorkspaceID, ImportRequest{Files: pl.Files, Options: optionsToMap(pl.Options)}, base, pl.ExpectedVersionID)
	if e != nil && len(errs) == 0 {
		return nil, nil, e
	}
	if len(errs) > 0 {
		return nil, nil, E(422, "import_invalid", "导入数据校验失败，未写入任何记录")
	}
	label = strings.TrimSpace(label)
	if label == "" {
		label = "导入 " + strconv.Itoa(len(pl.Files)) + " 个文件"
	}
	sum := fmt.Sprintf("导入 %d 文件；domain=%s；数据版本 v3.0", len(pl.Files), out.Domain())
	tx, err := p.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, nil, err
	}
	ver, err := p.InsertVersion(ctx, tx, prev.WorkspaceID, pl.ExpectedVersionID, label, "导入批次 "+importID+" · "+note, "import", out, nil, sum, actorID)
	if err != nil {
		tx.Rollback()
		return nil, nil, err
	}
	res, err := tx.ExecContext(ctx, `UPDATE platform_imports SET status='committed',committed_version_id=?,committed_at=? WHERE id=? AND status='previewed'`, ver.ID, nowStamp(), importID)
	if err != nil {
		tx.Rollback()
		return nil, nil, err
	}
	n, _ := res.RowsAffected()
	if n != 1 {
		tx.Rollback()
		return nil, nil, E(409, "import_state_conflict", "导入状态已变化")
	}
	p.appendEvent(ctx, tx, prev.WorkspaceID, "", "import.committed", "导入提交："+label, map[string]any{"import_id": importID, "version_id": ver.ID})
	if err := tx.Commit(); err != nil {
		return nil, nil, err
	}
	// update the stored preview view for GET
	prev.Status = "committed"
	prev.CommittedVersionID = ver.ID
	prev.AsOfDate = out.AsOfDate
	prev.CanCommit = false
	raw, _ := json.Marshal(prev)
	_, _ = p.DB.ExecContext(ctx, `UPDATE platform_imports SET preview_json=? WHERE id=?`, string(raw), importID)
	// record mapping templates for exact header sets only (no fuzzy auto-apply)
	for _, f := range prev.Files {
		if f.Kind == "" || len(f.Mapping) == 0 {
			continue
		}
		sig := platformHash(f.Headers)
		_, _ = p.DB.ExecContext(ctx, `INSERT INTO mapping_templates(workspace_id,kind,header_sig,mapping_json,uses,created_at,updated_at) VALUES(?,?,?,?,1,?,?) ON CONFLICT(workspace_id,kind,header_sig) DO UPDATE SET mapping_json=excluded.mapping_json, uses=uses+1, updated_at=excluded.updated_at`, prev.WorkspaceID, f.Kind, sig, mustJSON(f.Mapping), nowStamp(), nowStamp())
	}
	return &prev, ver, nil
}

var _ = sort.Strings
