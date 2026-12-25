package linepilot

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"time"
)

type ForecastDay struct {
	Date string  `json:"date"`
	Qty  float64 `json:"qty"`
}

type ForecastSeries struct {
	StoreID        string        `json:"store_id"`
	SKU            string        `json:"sku"`
	HistoryCount   int           `json:"history_count"`
	WindowCount    int           `json:"window_count"`
	WindowFrom     string        `json:"window_from,omitempty"`
	WindowTo       string        `json:"window_to,omitempty"`
	AverageDaily   float64       `json:"average_daily"`
	ForecastDays   []ForecastDay `json:"forecast_days"`
	TotalRaw       float64       `json:"total_raw"`
	TotalRounded   int           `json:"total_rounded"`
	ProtectionDays int           `json:"protection_days"`
	HistorySoldOut int           `json:"history_soldout_days"`
	Warnings       []string      `json:"warnings,omitempty"`
	Method         string        `json:"method"`
	Window         int           `json:"window"`
	Alpha          float64       `json:"alpha,omitempty"`
	Season         int           `json:"season,omitempty"`
}

type ForecastResult struct {
	AsOfDate    string           `json:"as_of_date"`
	Method      string           `json:"method"`
	HorizonDays int              `json:"horizon_days"`
	Window      int              `json:"window"`
	Series      []ForecastSeries `json:"series"`
	Warnings    []string         `json:"warnings,omitempty"`
	MethodNote  string           `json:"method_note"`
	Assumptions string           `json:"assumptions"`
}

type ReplenishRow struct {
	StoreID             string             `json:"store_id"`
	SKU                 string             `json:"sku"`
	Method              string             `json:"method"`
	HorizonDays         int                `json:"horizon_days"`
	DailyAvgHistorical  float64            `json:"daily_avg_historical"`
	DemandUpliftPct     float64            `json:"demand_uplift_pct"`
	DailyAvgScenario    float64            `json:"daily_avg_scenario"`
	ForecastTotalRaw    float64            `json:"forecast_total_raw"`
	ForecastRounded     int                `json:"forecast_rounded"`
	OnHand              int                `json:"on_hand"`
	Reserved            int                `json:"reserved"`
	Available           int                `json:"available"`
	SafetyStock         int                `json:"safety_stock"`
	InboundOnTime       int                `json:"inbound_on_time"`
	InboundLate         int                `json:"inbound_late"`
	Inbound             []ReplenishInbound `json:"inbound"`
	NetNeed             int                `json:"net_need"`
	PackMultiple        int                `json:"pack_multiple"`
	SuggestedUnits      int                `json:"suggested_units"`
	UnitCost            float64            `json:"unit_cost"`
	PurchaseCost        float64            `json:"purchase_cost"`
	BudgetLimit         *float64           `json:"budget_limit,omitempty"`
	BudgetAffordable    int                `json:"budget_affordable_units,omitempty"`
	BudgetAppliedUnits  int                `json:"budget_applied_units,omitempty"`
	BudgetShortfall     int                `json:"budget_shortfall,omitempty"`
	BudgetLimited       bool               `json:"budget_limited"`
	BudgetStatus        string             `json:"budget_status,omitempty"`
	BudgetNote          string             `json:"budget_note,omitempty"`
	BudgetAllocatedCost float64            `json:"budget_allocated_cost,omitempty"`
	ProtectionDays      int                `json:"protection_days"`
	ProtectionEnd       string             `json:"protection_end"`
	EarliestArrival     string             `json:"earliest_arrival,omitempty"`
	ArrivalWithinPeriod bool               `json:"arrival_within_period,omitempty"`
	Formula             string             `json:"formula"`
	Warnings            []string           `json:"warnings,omitempty"`
	ForecastDays        []ForecastDay      `json:"forecast_days,omitempty"`
	ShortfallNote       string             `json:"shortfall_note,omitempty"`
}

type ReplenishInbound struct {
	ID           string `json:"id"`
	Qty          int    `json:"qty"`
	PromisedDate string `json:"promised_date"`
	OnTime       bool   `json:"on_time"`
}

type ReplenishResult struct {
	AsOfDate              string         `json:"as_of_date"`
	Method                string         `json:"method"`
	Window                int            `json:"window"`
	Rows                  []ReplenishRow `json:"rows"`
	Warnings              []string       `json:"warnings,omitempty"`
	Assumptions           Assumptions    `json:"assumptions"`
	MethodNote            string         `json:"method_note"`
	ImportantNote         string         `json:"important_note"`
	BudgetScope           string         `json:"budget_scope,omitempty"`
	BudgetScopeNote       string         `json:"budget_scope_note,omitempty"`
	BudgetLimit           *float64       `json:"budget_limit,omitempty"`
	BudgetSpent           float64        `json:"budget_spent"`
	BudgetRemaining       float64        `json:"budget_remaining"`
	BudgetAllocationOrder string         `json:"budget_allocation_order,omitempty"`
	BudgetPolicy          string         `json:"budget_policy,omitempty"`
	BudgetAllocatedRows   int            `json:"budget_allocated_rows"`
	BudgetCostUnknownRows int            `json:"budget_cost_unknown_rows"`
}

func roundCeil(x float64) int  { return int(math.Ceil(x - 1e-9)) }
func round4(x float64) float64 { return math.Round(x*10000) / 10000 }

func forecastMethod(params map[string]any) (method string, window int, alpha float64, season int, horizon int) {
	method = strings.ToLower(asString(params["method"]))
	if method == "" {
		method = "moving_average"
	}
	window = 7
	if v, ok := asInt(params["window"]); ok && v > 0 {
		window = v
	}
	alpha = 0.3
	if v, ok := asFloat(params["alpha"]); ok && v > 0 && v < 1 {
		alpha = v
	}
	season = 7
	if v, ok := asInt(params["season"]); ok && v > 0 {
		season = v
	}
	if v, ok := asInt(params["horizon_days"]); ok && v > 0 {
		horizon = v
	}
	return
}
func methodNote(m string) string {
	switch m {
	case "naive":
		return "朴素法：未来每一天 = 最近一个历史日的实销；不假设趋势。"
	case "moving_average":
		return "移动平均：未来日预测 = 历史可见窗口内的日均实销（不把舍入后的日均再放大）。"
	case "ses":
		return "指数平滑：水平项递推 S_t = α*y_t + (1-α)*S_{t-1}，未来日预测为最后水平。"
	case "seasonal_naive":
		return "季节性朴素：未来日 = 7 天前同星期实销；历史不足时回退移动平均并明确警告。"
	}
	return "unknown method"
}

func foreSeries(rows []SalesRecord, store, sku, asOf string, method string, window int, alpha float64, season, horizon int, protection int) (ForecastSeries, error) {
	fs := ForecastSeries{StoreID: store, SKU: sku, Method: method, Window: window, Alpha: alpha, Season: season, ProtectionDays: protection}
	var hist []SalesRecord
	loc := time.UTC
	for _, r := range rows {
		if r.StoreID != store || r.SKU != sku {
			continue
		}
		if asOf != "" && r.Date >= asOf {
			continue
		}
		hist = append(hist, r)
	}
	sort.SliceStable(hist, func(i, j int) bool { return hist[i].Date < hist[j].Date })
	fs.HistoryCount = len(hist)
	for _, r := range hist {
		if r.SoldOut {
			fs.HistorySoldOut++
		}
	}
	if len(hist) == 0 {
		return fs, fmt.Errorf("no history for %s/%s", store, sku)
	}
	// Future dates start on as_of (the shop opens after the snapshot).
	start, err := time.ParseInLocation("2006-01-02", asOf, loc)
	if err != nil {
		start, err = parseLooseDate(asOf, "Asia/Shanghai")
		if err != nil {
			return fs, fmt.Errorf("invalid as_of_date")
		}
	}
	dates := make([]string, horizon)
	for i := 0; i < horizon; i++ {
		dates[i] = start.AddDate(0, 0, i).Format("2006-01-02")
	}
	recent := hist
	if len(recent) > window {
		recent = recent[len(recent)-window:]
	}
	var sum float64
	for _, r := range recent {
		sum += float64(r.Qty)
	}
	avg := sum / float64(len(recent))
	fs.WindowCount = len(recent)
	fs.WindowFrom, fs.WindowTo = recent[0].Date, recent[len(recent)-1].Date
	switch method {
	case "naive":
		last := float64(hist[len(hist)-1].Qty)
		for _, d := range dates {
			fs.ForecastDays = append(fs.ForecastDays, ForecastDay{Date: d, Qty: last})
		}
		fs.AverageDaily = last
	case "moving_average":
		if len(hist) < window {
			fs.Warnings = append(fs.Warnings, fmt.Sprintf("历史仅 %d 天，少于窗口 %d；使用可得日均", len(hist), window))
		}
		for _, d := range dates {
			fs.ForecastDays = append(fs.ForecastDays, ForecastDay{Date: d, Qty: round4(avg)})
		}
		fs.AverageDaily = avg
	case "ses":
		// Initialize at first observation; alpha is fixed by the caller (not fitted on the future).
		level := float64(hist[0].Qty)
		for _, r := range hist[1:] {
			level = alpha*float64(r.Qty) + (1-alpha)*level
		}
		fs.AverageDaily = level
		for _, d := range dates {
			fs.ForecastDays = append(fs.ForecastDays, ForecastDay{Date: d, Qty: round4(level)})
		}
	case "seasonal_naive":
		byDate := map[string]int{}
		for _, r := range hist {
			byDate[r.Date] = r.Qty
		}
		if len(hist) <= season {
			fs.Warnings = append(fs.Warnings, fmt.Sprintf("历史仅 %d 天，不足以做 %d 日季节朴素；回退移动平均", len(hist), season))
			fs.Method = "moving_average(fallback)"
			for _, d := range dates {
				fs.ForecastDays = append(fs.ForecastDays, ForecastDay{Date: d, Qty: round4(avg)})
			}
			fs.AverageDaily = avg
		} else {
			for _, d := range dates {
				t, _ := time.Parse("2006-01-02", d)
				seed := t.AddDate(0, 0, -season).Format("2006-01-02")
				q, ok := byDate[seed]
				if !ok {
					q = roundCeil(avg)
					fs.Warnings = append(fs.Warnings, "缺少同期历史日 "+seed+"，按移动平均补位")
				}
				fs.ForecastDays = append(fs.ForecastDays, ForecastDay{Date: d, Qty: float64(q)})
			}
			fs.AverageDaily = avg
		}
	default:
		return fs, fmt.Errorf("unsupported forecast method %q", method)
	}
	for _, fd := range fs.ForecastDays {
		fs.TotalRaw += fd.Qty
	}
	fs.TotalRounded = roundCeil(fs.TotalRaw)
	if fs.HistorySoldOut > 0 {
		fs.Warnings = append(fs.Warnings, fmt.Sprintf("历史中有 %d 个售罄日；实销被供给截断，可能低于真实需求，不能当作未满足需求真值", fs.HistorySoldOut))
	}
	return fs, nil
}

// ForecastSales produces a per store×SKU forecast. It uses no future rows
// (rows with date >= as_of are excluded) and all methods are deterministic.
func ForecastSales(data *WorkspaceData, params map[string]any) (*ForecastResult, error) {
	method, window, alpha, season, horizon := forecastMethod(params)
	if horizon <= 0 {
		return nil, E(400, "horizon_required", "需要 horizon_days；销售补货保护期=采购提前期+复审间隔")
	}
	asOf := asString(params["as_of_date"])
	if asOf == "" {
		asOf = data.AsOfDate
	}
	if asOf == "" {
		return nil, E(400, "as_of_required", "缺少 as_of_date")
	}
	// Build one series per store/SKU observed in inventory or sales.
	keys := map[string][2]string{}
	for _, r := range data.SalesHistory {
		k := r.StoreID + "\x00" + r.SKU
		keys[k] = [2]string{r.StoreID, r.SKU}
	}
	for _, r := range data.Inventory {
		k := r.StoreID + "\x00" + r.SKU
		keys[k] = [2]string{r.StoreID, r.SKU}
	}
	kk := make([]string, 0, len(keys))
	for k := range keys {
		kk = append(kk, k)
	}
	sort.Strings(kk)
	out := &ForecastResult{AsOfDate: asOf, Method: method, HorizonDays: horizon, Window: window, MethodNote: methodNote(method)}
	for _, k := range kk {
		ss := keys[k]
		protection := horizon
		for _, inv := range data.Inventory {
			if inv.StoreID == ss[0] && inv.SKU == ss[1] && inv.LeadTimeDays+inv.ReviewDays > 0 {
				protection = inv.LeadTimeDays + inv.ReviewDays
				break
			}
		}
		s, err := foreSeries(data.SalesHistory, ss[0], ss[1], asOf, method, window, alpha, season, horizon, protection)
		if err != nil {
			out.Warnings = append(out.Warnings, err.Error())
			continue
		}
		out.Series = append(out.Series, s)
	}
	if len(out.Series) == 0 {
		return nil, E(400, "no_series", "没有可预测的销售序列")
	}
	out.Assumptions = "以 as_of_date 之前的可见历史为训练；售罄标记仅作警示，不推断未满足需求真值。预测总量对 horizon 未舍入值向上取整。"
	return out, nil
}

// ReplenishSales computes forecast + safety + in-transit on-time − available − reserved.
// It is a planning gap, not actual demand or actual stockout.
func ReplenishSales(data *WorkspaceData, params map[string]any) (*ReplenishResult, error) {
	method, window, alpha, season, horizonParam := forecastMethod(params)
	asOf := asString(params["as_of_date"])
	if asOf == "" {
		asOf = data.AsOfDate
	}
	if asOf == "" {
		return nil, E(400, "as_of_required", "缺少 as_of_date")
	}
	loc, err := time.LoadLocation(data.Timezone)
	if err != nil {
		loc = time.UTC
	}
	asT, err := time.ParseInLocation("2006-01-02", asOf, loc)
	if err != nil {
		return nil, E(400, "invalid_as_of", "as_of_date 须为 YYYY-MM-DD")
	}
	out := &ReplenishResult{AsOfDate: asOf, Method: method, Window: window, Assumptions: data.Assumptions, MethodNote: methodNote(method), ImportantNote: "净需求、整箱建议、预算分配与缺口是计划口径，不是实际缺货；实际缺货由逐日事件仿真给出。"}
	// Deterministic row order: input order or shuffled file rows must not change
	// who receives shared budget. Allocation and display both use store_id, sku.
	invOrder := make([]int, len(data.Inventory))
	for i := range invOrder {
		invOrder[i] = i
	}
	sort.SliceStable(invOrder, func(i, j int) bool {
		a, b := data.Inventory[invOrder[i]], data.Inventory[invOrder[j]]
		if a.StoreID != b.StoreID {
			return a.StoreID < b.StoreID
		}
		if a.SKU != b.SKU {
			return a.SKU < b.SKU
		}
		return invOrder[i] < invOrder[j]
	})
	for _, idx := range invOrder {
		inv := &data.Inventory[idx]
		horizon := inv.LeadTimeDays + inv.ReviewDays
		if horizon <= 0 {
			horizon = horizonParam
		}
		if horizon <= 0 {
			horizon = 3
		}
		if v, ok := asInt(params["horizon_days"]); ok && v > 0 {
			horizon = v
		}
		protection := inv.LeadTimeDays + inv.ReviewDays
		if protection <= 0 {
			protection = horizon
		}
		fs, err := foreSeries(data.SalesHistory, inv.StoreID, inv.SKU, asOf, method, window, alpha, season, horizon, protection)
		if err != nil {
			out.Warnings = append(out.Warnings, err.Error())
			continue
		}
		uplift := data.Assumptions.DemandUpliftPct / 100.0
		dailyScenario := fs.AverageDaily * (1 + uplift)
		rawTotal := dailyScenario * float64(horizon)
		forecastNeed := roundCeil(rawTotal)
		avail := inv.OnHand - inv.Reserved
		if avail < 0 {
			avail = 0
		}
		protEndT := asT.AddDate(0, 0, protection-1)
		protEnd := protEndT.Format("2006-01-02")
		inboundOnTime, inboundLate := 0, 0
		var ibn []ReplenishInbound
		for _, ib := range data.Inbound {
			if ib.StoreID == inv.StoreID && ib.SKU == inv.SKU {
				st := strings.ToLower(strings.TrimSpace(ib.Status))
				if st != "" && st != "已确认" && st != "confirmed" && st != "open" && st != "在途" && st != "partially_received" {
					continue
				}
				d, _ := parseLooseDate(ib.PromisedDate, data.Timezone)
				onTime := !d.After(protEndT.Add(23*time.Hour + 59*time.Minute))
				if d.Before(asT) {
					onTime = true
				}
				ibn = append(ibn, ReplenishInbound{ID: ib.ID, Qty: ib.QtyOpen, PromisedDate: ib.PromisedDate, OnTime: onTime})
				if onTime {
					inboundOnTime += ib.QtyOpen
				} else {
					inboundLate += ib.QtyOpen
				}
			}
		}
		net := forecastNeed + inv.SafetyStock - avail - inboundOnTime
		if net < 0 {
			net = 0
		}
		pack := inv.PackMultiple
		if pack < 1 {
			pack = 1
		}
		sug := 0
		if net > 0 {
			sug = roundCeil(float64(net)/float64(pack)) * pack
		}
		row := ReplenishRow{StoreID: inv.StoreID, SKU: inv.SKU, Method: method, HorizonDays: horizon, DailyAvgHistorical: round4(fs.AverageDaily), DemandUpliftPct: data.Assumptions.DemandUpliftPct, DailyAvgScenario: round4(dailyScenario), ForecastTotalRaw: round4(rawTotal), ForecastRounded: forecastNeed, OnHand: inv.OnHand, Reserved: inv.Reserved, Available: avail, SafetyStock: inv.SafetyStock, InboundOnTime: inboundOnTime, InboundLate: inboundLate, Inbound: ibn, NetNeed: net, PackMultiple: pack, SuggestedUnits: sug, UnitCost: inv.UnitCost, PurchaseCost: float64(sug) * inv.UnitCost, BudgetLimit: data.Assumptions.BudgetLimit, ProtectionDays: protection, ProtectionEnd: protEnd, ForecastDays: fs.ForecastDays, Warnings: fs.Warnings}
		if inv.LeadTimeDays > 0 {
			row.EarliestArrival = asT.AddDate(0, 0, inv.LeadTimeDays).Format("2006-01-02")
			row.ArrivalWithinPeriod = inv.LeadTimeDays <= horizon-1
		}
		row.Formula = fmt.Sprintf("max(0, ceil(%.4f×(1+%.1f%%)×%d)=%d + 安全库存%d − 可用%d − 按期在途%d)=%d；整箱%d → %d；金额 %.2f 元", fs.AverageDaily, data.Assumptions.DemandUpliftPct, horizon, forecastNeed, inv.SafetyStock, avail, inboundOnTime, net, pack, sug, row.PurchaseCost)
		out.Rows = append(out.Rows, row)
	}
	applyBudgetAllocation(out, data.Assumptions.BudgetLimit)
	return out, nil
}

// applyBudgetAllocation shares one budget across ALL inventory rows of this
// workspace version (not per row). Deterministic first-fit in store_id, sku
// order, pack-rounded down; leftover is not spent. unit_cost<=0 is explicitly
// "cost_unknown": no fake cost=1, no budget approval, suggestion remains plan.
func applyBudgetAllocation(out *ReplenishResult, limit *float64) {
	if limit == nil {
		return
	}
	lim := *limit
	if lim < 0 {
		lim = 0
	}
	out.BudgetScope = "workspace_version_total_all_rows"
	out.BudgetScopeNote = "总预算由当前数据版本的全部门店/SKU 行共享，按 store_id、sku 升序首次适配，整箱向下取整；不是每行独立预算"
	out.BudgetLimit = &lim
	out.BudgetSpent = 0
	out.BudgetRemaining = lim
	out.BudgetAllocationOrder = "store_id ASC, sku ASC"
	out.BudgetPolicy = "first_fit_pack_rounded_down"
	remaining := lim
	for i := range out.Rows {
		row := &out.Rows[i]
		row.BudgetLimit = out.BudgetLimit
		if row.SuggestedUnits <= 0 {
			row.BudgetStatus = "no_need"
			continue
		}
		if row.UnitCost <= 0 {
			row.BudgetStatus = "cost_unknown"
			row.BudgetNote = "单位成本缺失：预算约束未应用，不能把建议量当作预算内可采购量，也不得用虚构成本换算"
			out.BudgetCostUnknownRows++
			continue
		}
		pack := row.PackMultiple
		if pack < 1 {
			pack = 1
		}
		aff := int(math.Floor(remaining/row.UnitCost + 1e-9))
		aff = (aff / pack) * pack
		if aff > row.SuggestedUnits {
			aff = row.SuggestedUnits
		}
		row.BudgetAffordable = aff
		row.BudgetAppliedUnits = aff
		row.BudgetAllocatedCost = float64(aff) * row.UnitCost
		if aff < row.SuggestedUnits {
			row.BudgetLimited = true
			row.BudgetStatus = "limited"
			row.BudgetShortfall = row.NetNeed - aff
			if row.BudgetShortfall < 0 {
				row.BudgetShortfall = 0
			}
			row.ShortfallNote = "总预算不足导致建议量受限；未满足目标（计划口径）不是实际缺货；请用逐日仿真检查提前期内的断货风险。"
			if aff == 0 {
				row.BudgetNote = "总预算已分配完或不足一个整箱，本行未分配预算内采购量"
			}
		} else {
			row.BudgetStatus = "within_budget"
		}
		remaining -= row.BudgetAllocatedCost
		if remaining < 0 {
			remaining = 0
		}
		out.BudgetAllocatedRows++
	}
	out.BudgetSpent = math.Round((lim-remaining)*100) / 100
	out.BudgetRemaining = math.Round(remaining*100) / 100
	out.BudgetLimit = &lim
}
