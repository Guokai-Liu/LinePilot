package linepilot

import (
	"encoding/csv"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type importFieldSpec struct {
	Field    string
	Required bool
	Aliases  []string
}
type importTableSpec struct {
	Kind   string
	Label  string
	Fields []importFieldSpec
}

func f(field string, req bool, aliases ...string) importFieldSpec {
	return importFieldSpec{Field: field, Required: req, Aliases: aliases}
}

var importTableSpecs = []importTableSpec{
	{Kind: "sales_history", Label: "销售历史", Fields: []importFieldSpec{
		f("date", true, "业务日期", "日期", "销售日期", "成交日期", "date", "sale_date", "transaction_date"),
		f("store_id", true, "门店", "店铺", "位置", "门店编码", "店号", "store", "store_id", "位置编码"),
		f("sku", true, "货号", "商品编码", "物料号", "物料编码", "商品编号", "sku", "item_id", "product_id", "商品代码"),
		f("qty", true, "实销件数", "销量", "销售量", "销售数量", "销量件数", "qty", "quantity", "sales_qty"),
		f("sold_out", false, "是否售罄", "售罄", "售罄标记", "soldout", "sold_out", "stockout"),
	}},
	{Kind: "inventory", Label: "门店/物料库存", Fields: []importFieldSpec{
		f("store_id", true, "门店", "店铺", "位置", "门店编码", "store", "store_id"),
		f("sku", true, "商品编码", "货号", "物料号", "物料编码", "sku", "item_id"),
		f("on_hand", true, "现有库存", "库存", "库存量", "期初库存", "on_hand", "onhand", "stock"),
		f("reserved", false, "已预留件数", "已预留", "预留", "reserved", "reserved_qty"),
		f("safety_stock", false, "安全库存件数", "安全库存", "safety_stock", "safety"),
		f("lead_time_days", false, "采购提前天数", "采购提前期", "提前期天数", "lead_time_days", "leadtime", "提前天数"),
		f("review_days", false, "复审间隔天数", "复审间隔", "review_days"),
		f("pack_multiple", false, "整箱件数", "整箱", "包装倍数", "pack_multiple", "pack", "箱规"),
		f("unit_cost", false, "单件进价元", "单件进价", "采购单价", "进价", "unit_cost", "单价"),
	}},
	{Kind: "inbound", Label: "在途采购", Fields: []importFieldSpec{
		f("id", true, "单据ID", "单据id", "单号", "在途单号", "inbound_id", "po_id", "po_line"),
		f("store_id", true, "位置", "门店", "门店编码", "store", "store_id"),
		f("sku", true, "物料号", "商品编码", "货号", "sku", "item_id"),
		f("qty_open", true, "未收件数", "未交数量", "未到货数量", "在途数量", "qty", "qty_open"),
		f("promised_date", true, "承诺到货日", "承诺到货日期", "预计到货日", "promised_at", "promised_date", "eta"),
		f("status", false, "状态", "status"),
	}},
	{Kind: "items", Label: "物料主数据", Fields: []importFieldSpec{
		f("item_id", true, "item_id", "物料编码", "物料号", "商品编码", "产品编码", "物料id", "sku"),
		f("name", true, "name", "名称", "物料名称", "品名"),
		f("kind", false, "make_buy", "类型", "自制外购", "kind"),
		f("on_hand", false, "on_hand", "现有库存", "库存", "期初库存"),
		f("safety_stock", false, "safety_stock", "安全库存"),
		f("lead_time_days", false, "lead_time_days", "提前期天数", "采购提前天数"),
		f("unit_cost", false, "unit_cost", "单件进价", "采购单价", "单价"),
	}},
	{Kind: "bom", Label: "BOM", Fields: []importFieldSpec{
		f("parent_item", true, "parent_id", "父项", "父件", "父级物料", "上级物料", "parent", "parent_item"),
		f("child_item", true, "child_id", "子件", "子项", "子级物料", "child", "child_item"),
		f("qty_per", true, "qty_per", "单位用量", "用量", "单台用量", "数量", "qty"),
		f("revision", false, "revision", "版本", "物料清单版本"),
	}},
	{Kind: "orders", Label: "订单/渠道订单", Fields: []importFieldSpec{
		f("order_id", true, "order_id", "单号", "订单号", "订单编号", "客户订单号"),
		f("item_id", true, "item_id", "产品编码", "商品编码", "物料号", "物料编码", "产品", "sku"),
		f("qty", true, "qty", "数量", "订单数量", "需求数量"),
		f("due_date", true, "due_at", "交付日", "交期", "交付日期", "交货日期", "交付时刻", "due_date", "due"),
		f("priority_weight", false, "priority_weight", "订单权重", "权重", "优先级", "weight"),
	}},
	{Kind: "open_pos", Label: "采购在途(制造)", Fields: []importFieldSpec{
		f("line_id", true, "po_line", "采购行", "采购行号", "单据ID", "行号", "line_id"),
		f("item_id", true, "item_id", "物料号", "物料编码", "商品编码"),
		f("qty", true, "qty", "数量", "采购数量", "未收件数"),
		f("received_qty", false, "received_qty", "已收数量", "已收件数", "已收货数量"),
		f("promised_at", true, "promised_at", "承诺到货日", "承诺到货日期", "预计到货日", "交期"),
	}},
	{Kind: "routes", Label: "工艺路线", Fields: []importFieldSpec{
		f("item_id", true, "item_id", "物料编码", "产品编码", "物料号"),
		f("seq", true, "seq", "工序号", "序号", "工序顺序"),
		f("name", true, "name", "工序名称", "工序名称", "工序", "名称", "operation"),
		f("work_center_id", true, "work_center", "work_center_id", "工作中心", "工作中心编码", "工作中心ID", "center"),
		f("setup_min", false, "setup_min", "准备分钟", "准备时间", "换型分钟", "setup"),
		f("run_min_per_unit", false, "run_min_per_unit", "单件分钟", "单件加工分钟", "节拍", "单位工时", "run"),
		f("revision", false, "revision", "版本"),
	}},
	{Kind: "shifts", Label: "班次", Fields: []importFieldSpec{
		f("id", false, "id", "班次编码", "班次ID"),
		f("name", true, "name", "班次名称", "班次", "名称"),
		f("start", true, "start", "开始", "开始时间", "上班时间"),
		f("end", true, "end", "结束", "结束时间", "下班时间"),
		f("weekdays", true, "weekdays", "星期", "工作日", "周几", "星期几"),
	}},
	{Kind: "machines", Label: "设备", Fields: []importFieldSpec{
		f("id", true, "id", "machine_id", "设备编码", "设备ID", "设备号"),
		f("name", false, "name", "设备名称", "名称"),
		f("work_center_id", true, "work_center_id", "work_center", "工作中心", "工作中心编码", "工作中心ID"),
		f("speed_pct", false, "speed_pct", "效率", "速度", "速度倍率", "倍率", "效率百分比"),
	}},
	{Kind: "downtime", Label: "设备停机", Fields: []importFieldSpec{
		f("machine_id", true, "machine_id", "resource", "设备", "设备编码", "设备ID", "设备号"),
		f("start_min", true, "start_min", "开始分钟", "停机开始分钟", "开始"),
		f("end_min", true, "end_min", "结束分钟", "停机结束分钟", "结束"),
		f("reason", false, "reason", "原因", "停机原因"),
	}},
}

func normHeader(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	s = strings.TrimPrefix(s, "\ufeff")
	r := strings.NewReplacer(" ", "", "\t", "", "_", "", "-", "", "（", "", "）", "", "(", "", ")", "", "：", "", ":", "", "/", "", "\\", "")
	return r.Replace(s)
}

// detectTable returns the best table kind for a header row. All required
// fields must be mapped. The score counts mapped optional fields so more
// specific tables (e.g. inbound has store+status) win over generic ones.
func detectTable(headers []string) (string, map[string]string, float64) {
	normalized := make([]string, len(headers))
	for i, h := range headers {
		normalized[i] = normHeader(h)
	}
	bestKind, bestMap, bestScore := "", map[string]string{}, -1.0
	for _, sp := range importTableSpecs {
		mapping := map[string]string{}
		reqMatched, total := 0, 0
		used := map[int]bool{}
		for _, fld := range sp.Fields {
			idx := -1
			for _, a := range fld.Aliases {
				na := normHeader(a)
				for i, h := range normalized {
					if h == na && !used[i] {
						idx = i
						break
					}
				}
				if idx >= 0 {
					break
				}
			}
			if idx >= 0 {
				mapping[fld.Field] = headers[idx]
				used[idx] = true
				total++
				if fld.Required {
					reqMatched++
				}
			}
		}
		reqCount := 0
		for _, fld := range sp.Fields {
			if fld.Required {
				reqCount++
			}
		}
		if reqMatched < reqCount {
			continue
		}
		score := float64(total) + float64(reqMatched)*0.1
		if score > bestScore {
			bestKind, bestMap, bestScore = sp.Kind, mapping, score
		}
	}
	conf := 0.0
	if bestScore > 0 {
		req := 0
		for _, sp := range importTableSpecs {
			if sp.Kind == bestKind {
				for _, fld := range sp.Fields {
					if fld.Required {
						req++
					}
				}
			}
		}
		conf = 1.0
		if len(bestMap) < req {
			conf = 0
		}
		_ = req
	}
	return bestKind, bestMap, conf
}
func tableLabel(kind string) string {
	for _, s := range importTableSpecs {
		if s.Kind == kind {
			return s.Label
		}
	}
	return kind
}

func tableRequired(kind string) []string {
	for _, s := range importTableSpecs {
		if s.Kind == kind {
			out := []string{}
			for _, f := range s.Fields {
				if f.Required {
					out = append(out, f.Field)
				}
			}
			return out
		}
	}
	return nil
}

// normalizeMapping accepts a user-confirmed canonical→header map (or aliases
// header→canonical, which the UI sends in one of two forms).
func normalizeMapping(kind string, headers []string, provided map[string]string) (map[string]string, error) {
	if len(provided) == 0 {
		k, m, _ := detectTable(headers)
		if k != kind {
			return nil, E(400, "mapping_invalid", "表头只能识别为 "+k+"，无法按 "+kind+" 映射")
		}
		return m, nil
	}
	headerSet := map[string]bool{}
	for _, h := range headers {
		headerSet[h] = true
	}
	out := map[string]string{}
	// Accept canonical→header exactly, or header→canonical when canonical names appear as values.
	for k, v := range provided {
		if headerSet[v] {
			out[k] = v
			continue
		}
		if headerSet[k] {
			out[v] = k
			continue
		}
		out[k] = v
	}
	// check required fields mapped to an actual header
	for _, rf := range tableRequired(kind) {
		h := out[rf]
		if h == "" {
			return nil, E(400, "mapping_missing", "缺少必填映射："+rf)
		}
		if !headerSet[h] {
			return nil, E(400, "mapping_invalid", "映射列不存在："+h)
		}
	}
	return out, nil
}

func parseCSVBytes(data []byte) ([]string, [][]string, error) {
	data = []byte(strings.TrimPrefix(string(data), "\ufeff"))
	if len(data) == 0 {
		return nil, nil, fmt.Errorf("文件为空")
	}
	// sniff delimiter from the first non-empty line
	line := data
	for i, b := range data {
		if b == '\n' {
			line = data[:i]
			break
		}
	}
	delim := ','
	if strings.Count(string(line), "    ") > 0 {
		delim = '\t'
	} else if strings.Count(string(line), "|") > strings.Count(string(line), ",") {
		delim = '|'
	} else if strings.Count(string(line), ";") > strings.Count(string(line), ",") {
		delim = ';'
	}
	r := csv.NewReader(strings.NewReader(string(data)))
	r.Comma = delim
	r.FieldsPerRecord = -1
	r.LazyQuotes = true
	rows, err := r.ReadAll()
	if err != nil {
		return nil, nil, fmt.Errorf("CSV 解析失败：%v", err)
	}
	if len(rows) == 0 {
		return nil, nil, fmt.Errorf("没有表头")
	}
	headers := rows[0]
	for i, h := range headers {
		headers[i] = strings.TrimSpace(strings.TrimPrefix(h, "\ufeff"))
	}
	return headers, rows[1:], nil
}

func parseInteger(s string) (int, error) {
	t := strings.TrimSpace(s)
	if t == "" {
		return 0, fmt.Errorf("为空")
	}
	if f, err := strconv.ParseFloat(t, 64); err == nil {
		if f != float64(int64(f)) {
			return 0, fmt.Errorf("不是整数")
		}
		return int(f), nil
	}
	return 0, fmt.Errorf("不是整数")
}
func parseBoolLoose(s string) (bool, error) {
	switch strings.ToLower(strings.TrimSpace(strings.TrimPrefix(s, "\ufeff"))) {
	case "1", "true", "yes", "y", "是", "售罄", "已售罄":
		return true, nil
	case "0", "false", "no", "n", "否", "未售罄", "":
		return false, nil
	}
	return false, fmt.Errorf("不是可识别的布尔值")
}
func normalizeDate(s string) (string, error) {
	t := strings.TrimSpace(s)
	if t == "" {
		return "", fmt.Errorf("日期为空")
	}
	// Explicitly reject impossible calendar dates by checking Parse errors.
	for _, layout := range []string{"2006-01-02", "2006/01/02", "2006/1/2", "2006-1-2", "2006-01-02 15:04:05", "2006-01-02 15:04", "2006-01-02T15:04:05", "2006-01-02T15:04"} {
		if tv, err := time.ParseInLocation(layout, t, time.UTC); err == nil {
			return tv.Format("2006-01-02"), nil
		}
	}
	if tv, err := time.Parse(time.RFC3339, t); err == nil {
		return tv.Format("2006-01-02"), nil
	}
	return "", fmt.Errorf("无效日期")
}
func isDecimal(t string) bool { _, e := strconv.ParseFloat(strings.TrimSpace(t), 64); return e == nil }

// parseTimeToMinutes supports 08:00, 8:00, 480, and Excel fractional day.
func parseTimeToMinutes(s string) (int, error) {
	t := strings.TrimSpace(s)
	if i, err := strconv.Atoi(t); err == nil {
		if i >= 0 && i <= 1440 {
			return i, nil
		}
	}
	if tv, err := time.Parse("15:04", t); err == nil {
		return tv.Hour()*60 + tv.Minute(), nil
	}
	if tv, err := time.Parse("15:04:05", t); err == nil {
		return tv.Hour()*60 + tv.Minute(), nil
	}
	if f, err := strconv.ParseFloat(t, 64); err == nil && f >= 0 && f < 1 {
		return int(f*1440 + 0.5), nil
	}
	return 0, fmt.Errorf("无法解析时间")
}
func parseWeekdays(s string) (int, error) {
	t := strings.ToLower(strings.TrimSpace(s))
	if n, err := strconv.Atoi(t); err == nil {
		if n > 0 && n <= 127 {
			return n, nil
		}
	}
	names := map[string]int{"mon": 1, "tue": 2, "wed": 4, "thu": 8, "fri": 16, "sat": 32, "sun": 64, "一": 1, "二": 2, "三": 4, "四": 8, "五": 16, "六": 32, "日": 64}
	// "1-5" / "Mon-Fri" / "1,2,3" / 周一至周五
	t = strings.NewReplacer("周一", "一", "周二", "二", "周三", "三", "周四", "四", "周五", "五", "周六", "六", "周日", "日", "星期", "", "至", "-", "到", "-", "，", ",").Replace(t)
	mask := 0
	for _, part := range strings.Split(t, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if strings.Contains(part, "-") {
			seg := strings.SplitN(part, "-", 2)
			a, e1 := weekdayNum(seg[0])
			b, e2 := weekdayNum(seg[1])
			if e1 != nil || e2 != nil || a > b {
				return 0, fmt.Errorf("无法解析星期范围")
			}
			for w := a; w <= b; w++ {
				mask |= 1 << (w - 1)
			}
		} else {
			if n, err := weekdayNum(part); err == nil {
				mask |= 1 << (n - 1)
			} else if v, ok := names[part]; ok {
				mask |= v
			} else {
				return 0, fmt.Errorf("无法解析星期")
			}
		}
	}
	if mask == 0 {
		return 0, fmt.Errorf("星期为空")
	}
	return mask, nil
}
func weekdayNum(s string) (int, error) {
	t := strings.ToLower(strings.TrimSpace(s))
	switch t {
	case "mon", "mo", "m", "1":
		return 1, nil
	case "tue", "tu", "t", "2":
		return 2, nil
	case "wed", "we", "w", "3":
		return 3, nil
	case "thu", "th", "4":
		return 4, nil
	case "fri", "fr", "f", "5":
		return 5, nil
	case "sat", "sa", "6":
		return 6, nil
	case "sun", "su", "7":
		return 7, nil
	}
	var n int
	if _, e := fmt.Sscanf(t, "%d", &n); e == nil && n >= 1 && n <= 7 {
		return n, nil
	}
	return 0, fmt.Errorf("bad weekday")
}

func fileExtLower(name string) string { return strings.ToLower(filepath.Ext(name)) }
