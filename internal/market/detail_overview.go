package market

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
)

type OverviewMetric struct {
	Label   string   `json:"label"`
	Value   string   `json:"value"`
	Sub     string   `json:"sub,omitempty"`
	SubSign *float64 `json:"sub_sign,omitempty"`
}

type CompanyProfile struct {
	FullName       string   `json:"full_name,omitempty"`
	ListedDate     string   `json:"listed_date,omitempty"`
	Industry       string   `json:"industry,omitempty"`
	Region         string   `json:"region,omitempty"`
	TotalShares    string   `json:"total_shares,omitempty"`
	FloatShares    string   `json:"float_shares,omitempty"`
	HolderCount    string   `json:"holder_count,omitempty"`
	AvgHolding     string   `json:"avg_holding,omitempty"`
	TotalMarketCap *float64 `json:"total_market_cap,omitempty"`
	Business       string   `json:"business,omitempty"`
}

type RevenueShare struct {
	Name    string  `json:"name"`
	Income  string  `json:"income"`
	Percent float64 `json:"percent"`
}

type RevenueGroup struct {
	Type  string         `json:"type"` // product | sector | region
	Label string         `json:"label"`
	Items []RevenueShare `json:"items"`
}

type RevenuePeriod struct {
	Date   string         `json:"date"`
	Groups []RevenueGroup `json:"groups"`
}

type IndustryCompareItem struct {
	Label      string   `json:"label"`
	Company    string   `json:"company"`
	Average    string   `json:"average"`
	Min        string   `json:"min"`
	Max        string   `json:"max"`
	CompanyVal *float64 `json:"company_val,omitempty"`
	AverageVal *float64 `json:"average_val,omitempty"`
	MinVal     *float64 `json:"min_val,omitempty"`
	MaxVal     *float64 `json:"max_val,omitempty"`
}

type DividendItem struct {
	Year    string `json:"year"`
	Date    string `json:"date"`
	Content string `json:"content"`
}

type ExecutiveItem struct {
	Name string `json:"name"`
	Role string `json:"role"`
}

type FinancePeriod struct {
	EndDate        int64    `json:"end_date"`
	Label          string   `json:"label"`
	Revenue        *float64 `json:"revenue,omitempty"`
	RevenueGrowth  *float64 `json:"revenue_growth,omitempty"`
	Profit         *float64 `json:"profit,omitempty"`
	ProfitGrowth   *float64 `json:"profit_growth,omitempty"`
	Deduct         *float64 `json:"deduct,omitempty"`
	DeductGrowth   *float64 `json:"deduct_growth,omitempty"`
	CashFlow       *float64 `json:"cash_flow,omitempty"`
	CashFlowGrowth *float64 `json:"cash_flow_growth,omitempty"`
	EPS            *float64 `json:"eps,omitempty"`
	EPSGrowth      *float64 `json:"eps_growth,omitempty"`
	ROE            *float64 `json:"roe,omitempty"`
	ROEGrowth      *float64 `json:"roe_growth,omitempty"`
	NetMargin      *float64 `json:"net_margin,omitempty"`
	NetMarginGrow  *float64 `json:"net_margin_growth,omitempty"`
}

type ShareholderCountPoint struct {
	Date        string   `json:"date"`
	CountText   string   `json:"count_text"`
	Count       *float64 `json:"count,omitempty"`
	ChangePct   *float64 `json:"change_pct,omitempty"`
	AvgCapText  string   `json:"avg_cap_text"`
	AvgCapValue *float64 `json:"avg_cap_value,omitempty"`
}

type ShareholderItem struct {
	Name    string  `json:"name"`
	Shares  string  `json:"shares"`
	Percent float64 `json:"percent"`
}

type ShareholderGroup struct {
	Key   string            `json:"key"` // top | float | fund
	Label string            `json:"label"`
	Date  string            `json:"date,omitempty"`
	Items []ShareholderItem `json:"items"`
}

type ConceptGroup struct {
	Label string   `json:"label"`
	Items []string `json:"items"`
}

type OverviewData struct {
	CoreMetrics      []OverviewMetric        `json:"core_metrics,omitempty"`
	Profile          CompanyProfile          `json:"profile,omitempty"`
	RevenuePeriods   []RevenuePeriod         `json:"revenue_periods,omitempty"`
	IndustryName     string                  `json:"industry_name,omitempty"`
	IndustryDate     string                  `json:"industry_date,omitempty"`
	IndustryCompare  []IndustryCompareItem   `json:"industry_compare,omitempty"`
	Dividends        []DividendItem          `json:"dividends,omitempty"`
	Executives       []ExecutiveItem         `json:"executives,omitempty"`
	FinancePeriods   []FinancePeriod         `json:"finance_periods,omitempty"`
	ProfitRatios     []OverviewMetric        `json:"profit_ratios,omitempty"`
	SolvencyRatios   []OverviewMetric        `json:"solvency_ratios,omitempty"`
	HolderCounts     []ShareholderCountPoint `json:"holder_counts,omitempty"`
	HolderGroups     []ShareholderGroup      `json:"holder_groups,omitempty"`
	IndustryTags     []PlateItem             `json:"industry_tags,omitempty"`
	ConceptGroups    []ConceptGroup          `json:"concept_groups,omitempty"`
	Areas            []string                `json:"areas,omitempty"`
	LegacyReport     *Report                 `json:"legacy_report,omitempty"`
}

type StockNotice struct {
	ArtCode  string `json:"art_code"`
	Date     string `json:"date"`
	Title    string `json:"title"`
	Category string `json:"category,omitempty"`
	URL      string `json:"url"`
}

type financeSeriesItem struct {
	EndDate json.RawMessage `json:"EndDate"`
	EndStr  string          `json:"EndStr"`
	Value   json.RawMessage `json:"value"`
	TBBD    json.RawMessage `json:"TBBD"`
}

func (d Data) StockOverview(ctx context.Context, stock Stock) (OverviewData, error) {
	if stock.Code == "" {
		return OverviewData{}, errSecurityNotFound
	}
	if canonical := SecurityByCode(stock.Code); canonical.Code != "" {
		if stock.Currency != "" && canonical.Currency == "" {
			canonical.Currency = stock.Currency
		}
		if stock.Listed != "" && canonical.Listed == "" {
			canonical.Listed = stock.Listed
		}
		stock = canonical
	}
	if stock.Exchange == "HK" {
		report, err := d.LatestReport(ctx, stock.Code)
		if err != nil && report == nil {
			return OverviewData{}, err
		}
		return OverviewData{
			Profile:      CompanyProfile{ListedDate: stock.Listed},
			LegacyReport: report,
		}, nil
	}

	var (
		jk        *tencentJiankuangRaw
		jkErr     error
		gdRaw     struct {
			GudongRenshu []struct {
				Date   string          `json:"date"`
				GDRS   json.RawMessage `json:"gdrs"`
				GDRSHB json.RawMessage `json:"gdrshb"`
				GJ     json.RawMessage `json:"gj"`
			} `json:"gudongrenshu"`
			Shida []struct {
				Date string `json:"date"`
				List []struct {
					GD  string          `json:"gd"`
					CGS string          `json:"cgs"`
					ZB  json.RawMessage `json:"zb"`
				} `json:"list"`
			} `json:"shidagudong"`
			Liutong []struct {
				Date string `json:"date"`
				List []struct {
					GD  string          `json:"gd"`
					CGS string          `json:"cgs"`
					ZB  json.RawMessage `json:"zb"`
				} `json:"list"`
			} `json:"liutonggudong"`
			Jijin []struct {
				Date string `json:"date"`
				List []struct {
					GD  string          `json:"gd"`
					CGS string          `json:"cgs"`
					ZB  json.RawMessage `json:"zb"`
				} `json:"list"`
			} `json:"jijinchigu"`
		}
		gdOK    bool
		finB    struct {
			LRB  map[string]map[string][]financeSeriesItem `json:"lrb"`
			XJLL map[string]map[string][]financeSeriesItem `json:"xjll"`
		}
		finBOK  bool
		finM    struct {
			Data struct {
				YLNL map[string]map[string][]financeSeriesItem      `json:"ylnl"`
				CWFX map[string]map[string][]map[string]json.RawMessage `json:"cwfx"`
				YYNL map[string]map[string][]map[string]json.RawMessage `json:"yynl"`
			} `json:"data"`
		}
		finMOK  bool
		snap    emSnapshot
		snapOK  bool
		wg      sync.WaitGroup
	)

	sym := providerSymbol(stock)
	wg.Go(func() { jk, jkErr = d.tencentJiankuang(ctx, stock) })
	wg.Go(func() {
		gdOK = d.tencentXCX(ctx, "/ifzqgtimg/appstock/app/stockinfo/gudong", map[string]string{"code": sym}, &gdRaw) == nil
	})
	wg.Go(func() {
		finBOK = d.tencentXCX(ctx, "/ifzqgtimg/stock/corp/finance/basic", map[string]string{"symbol": sym}, &finB) == nil
	})
	wg.Go(func() {
		finMOK = d.tencentXCX(ctx, "/ifzqgtimg/stock/corp/finance/main", map[string]string{"symbol": sym}, &finM) == nil
	})
	wg.Go(func() {
		if s, err := d.eastmoneyStockSnapshot(ctx, stock); err == nil {
			snap, snapOK = s, true
		}
	})
	wg.Wait()

	var out OverviewData
	if jk != nil {
		fillOverviewFromJiankuang(&out, jk, snap)
	} else if snapOK {
		out.Profile.Industry = snap.Industry
		out.Profile.Region = snap.Region
		out.Profile.TotalMarketCap = snap.TotalMarketCap
	}
	if out.Profile.TotalMarketCap == nil && snapOK {
		out.Profile.TotalMarketCap = snap.TotalMarketCap
	}
	if out.Profile.ListedDate == "" {
		out.Profile.ListedDate = stock.Listed
	}
	if finBOK || finMOK {
		fillOverviewFinance(&out, finB.LRB, finB.XJLL, finM.Data.YLNL, finM.Data.CWFX, finM.Data.YYNL)
	}
	if gdOK {
		for _, pt := range gdRaw.GudongRenshu {
			if strings.TrimSpace(pt.Date) == "" {
				continue
			}
			avgText := rawString(pt.GJ)
			if avgText != "" {
				avgText += "万"
			}
			out.HolderCounts = append(out.HolderCounts, ShareholderCountPoint{
				Date:        strings.TrimSpace(pt.Date),
				CountText:   rawString(pt.GDRS),
				Count:       rawFloatPtr(pt.GDRS),
				ChangePct:   rawFloatPtr(pt.GDRSHB),
				AvgCapText:  avgText,
				AvgCapValue: rawFloatPtr(pt.GJ),
			})
		}
		if len(out.HolderCounts) > 6 {
			out.HolderCounts = out.HolderCounts[len(out.HolderCounts)-6:]
		}
		slices.Reverse(out.HolderCounts)

		appendHolderGroup := func(key, label string, src []struct {
			Date string `json:"date"`
			List []struct {
				GD  string          `json:"gd"`
				CGS string          `json:"cgs"`
				ZB  json.RawMessage `json:"zb"`
			} `json:"list"`
		}) {
			if len(src) == 0 || len(src[0].List) == 0 {
				return
			}
			group := ShareholderGroup{Key: key, Label: label, Date: strings.TrimSpace(src[0].Date)}
			for _, item := range src[0].List {
				if len(group.Items) >= 10 {
					break
				}
				pct, _ := rawFloat(item.ZB)
				if name := strings.TrimSpace(item.GD); name != "" {
					group.Items = append(group.Items, ShareholderItem{
						Name:    name,
						Shares:  strings.TrimSpace(item.CGS),
						Percent: pct,
					})
				}
			}
			if len(group.Items) > 0 {
				out.HolderGroups = append(out.HolderGroups, group)
			}
		}
		appendHolderGroup("top", "十大股东", gdRaw.Shida)
		appendHolderGroup("float", "十大流通股东", gdRaw.Liutong)
		appendHolderGroup("fund", "基金持仓", gdRaw.Jijin)
	}

	if len(out.CoreMetrics) == 0 && len(out.FinancePeriods) == 0 && len(out.HolderGroups) == 0 && out.Profile.FullName == "" {
		if report, err := LatestReport(ctx, stock.Code); err == nil && report != nil {
			out.LegacyReport = report
			return out, nil
		}
		if jkErr != nil {
			return OverviewData{}, jkErr
		}
		return OverviewData{}, errors.New("暂无概览数据")
	}
	return out, nil
}

func fillOverviewFromJiankuang(out *OverviewData, jk *tencentJiankuangRaw, snap emSnapshot) {
	z := jk.ZYZB.Detail
	parseGrowth := func(s string) *float64 {
		return rawFloatPtr(json.RawMessage(`"` + strings.TrimSpace(s) + `"`))
	}
	sub := func(prefix, val string) string {
		if strings.TrimSpace(val) == "" {
			return ""
		}
		return prefix + strings.TrimSpace(val)
	}
	out.CoreMetrics = []OverviewMetric{
		{Label: "每股收益", Value: dashEmpty(z.MGSY), Sub: strings.TrimSpace(z.Date)},
		{Label: "营业收入", Value: dashEmpty(z.YYZSR), Sub: sub("同比 ", z.ZSRZZL), SubSign: parseGrowth(z.ZSRZZL)},
		{Label: "归母净利润", Value: dashEmpty(z.JLR), Sub: sub("同比 ", z.JLRZZL), SubSign: parseGrowth(z.JLRZZL)},
		{Label: "每股净资产", Value: dashEmpty(z.MGJZC)},
		{Label: "净资产收益率", Value: dashEmpty(z.JZCSYL)},
		{Label: "资产负债率", Value: dashEmpty(z.ZCFZL)},
		{Label: "市盈率(TTM)", Value: dashEmpty(z.SYL)},
		{Label: "市净率", Value: dashEmpty(z.SJL)},
	}

	var industryNames []string
	for _, p := range jk.GSJJ.Plate {
		if name := strings.TrimSpace(p.Name); name != "" {
			industryNames = append(industryNames, name)
			lvl, _ := rawFloat(p.Level)
			out.IndustryTags = append(out.IndustryTags, PlateItem{Name: name, Code: strings.TrimSpace(p.Code), Level: int(lvl)})
		}
	}
	industry := strings.Join(industryNames, " / ")
	if industry == "" {
		industry = snap.Industry
	}
	region := strings.TrimSpace(jk.GSJJ.DY)
	if region == "" {
		region = snap.Region
	}
	out.Profile = CompanyProfile{
		FullName:       strings.TrimSpace(jk.GSJJ.GSMZ),
		ListedDate:     strings.TrimSpace(jk.GSJJ.RiQi),
		Industry:       industry,
		Region:         region,
		TotalShares:    strings.TrimSpace(jk.GDGB.ZGB),
		FloatShares:    strings.TrimSpace(jk.GDGB.LTGB),
		HolderCount:    strings.TrimSpace(jk.GDGB.GDRS),
		AvgHolding:     strings.TrimSpace(jk.GDGB.RJCG),
		TotalMarketCap: snap.TotalMarketCap,
		Business:       strings.TrimSpace(jk.GSJJ.YW),
	}

	groupLabels := map[string]string{"product": "分产品", "sector": "分行业", "region": "分地区"}
	for _, period := range jk.ZYSR {
		var groups []RevenueGroup
		for _, g := range period.Detail {
			var shares []RevenueShare
			for _, item := range append(g.Detail, g.Others...) {
				pct, ok := rawFloat(item.ZB)
				if !ok || pct <= 0 || strings.TrimSpace(item.Name) == "" {
					continue
				}
				shares = append(shares, RevenueShare{
					Name:    strings.TrimSpace(item.Name),
					Income:  dashEmpty(item.Income),
					Percent: pct,
				})
			}
			slices.SortFunc(shares, func(a, b RevenueShare) int {
				if a.Percent > b.Percent {
					return -1
				}
				if a.Percent < b.Percent {
					return 1
				}
				return 0
			})
			if len(shares) > 0 {
				label := groupLabels[g.Type]
				if label == "" {
					label = "主营构成"
				}
				groups = append(groups, RevenueGroup{Type: g.Type, Label: label, Items: shares})
			}
		}
		if len(groups) > 0 {
			out.RevenuePeriods = append(out.RevenuePeriods, RevenuePeriod{Date: strings.TrimSpace(period.Date), Groups: groups})
		}
	}

	if hy := jk.HYDB; hy != nil && len(hy.Stock) > 0 {
		out.IndustryName = strings.TrimSpace(hy.HyName)
		out.IndustryDate = strings.TrimSpace(hy.Date)
		specs := []struct {
			label, field string
			percent      bool
		}{
			{"每股收益", "mgsy", false},
			{"净资产收益率", "jzcsyl", false},
			{"资产负债率", "Fzcfzl", true},
			{"毛利率", "Fmll", true},
			{"市盈率", "syl", false},
			{"市净率", "sjl", false},
		}
		fmtVal := func(raw json.RawMessage, percent bool) string {
			v, ok := rawFloat(raw)
			if !ok {
				if s := rawString(raw); s != "" {
					return s
				}
				return "—"
			}
			if percent {
				return strconv.FormatFloat(v, 'f', 2, 64) + "%"
			}
			return strconv.FormatFloat(v, 'f', 2, 64)
		}
		for _, sp := range specs {
			out.IndustryCompare = append(out.IndustryCompare, IndustryCompareItem{
				Label:      sp.label,
				Company:    fmtVal(hy.Stock[sp.field], sp.percent),
				Average:    fmtVal(hy.Hy[sp.field], sp.percent),
				Min:        fmtVal(hy.HyMin[sp.field], sp.percent),
				Max:        fmtVal(hy.HyMax[sp.field], sp.percent),
				CompanyVal: rawFloatPtr(hy.Stock[sp.field]),
				AverageVal: rawFloatPtr(hy.Hy[sp.field]),
				MinVal:     rawFloatPtr(hy.HyMin[sp.field]),
				MaxVal:     rawFloatPtr(hy.HyMax[sp.field]),
			})
		}
	}

	for i, d := range jk.FHSP {
		if i >= 5 {
			break
		}
		out.Dividends = append(out.Dividends, DividendItem{
			Year:    strings.TrimSpace(d.ND),
			Date:    strings.TrimSpace(d.Date),
			Content: dashEmpty(d.Content),
		})
	}
	for i, e := range jk.GGJJ {
		if i >= 6 {
			break
		}
		if strings.TrimSpace(e.GG) != "" {
			out.Executives = append(out.Executives, ExecutiveItem{Name: strings.TrimSpace(e.GG), Role: strings.TrimSpace(e.ZW)})
		}
	}

	var groupOrder []string
	grouped := make(map[string][]string)
	for _, c := range jk.GSJJ.Concept {
		name := strings.TrimSpace(c.Name)
		if name == "" {
			continue
		}
		tag := strings.TrimSpace(c.Tag)
		if tag == "" {
			tag = "其他概念"
		}
		if _, exists := grouped[tag]; !exists {
			groupOrder = append(groupOrder, tag)
		}
		grouped[tag] = append(grouped[tag], name)
	}
	for _, tag := range groupOrder {
		out.ConceptGroups = append(out.ConceptGroups, ConceptGroup{Label: tag, Items: grouped[tag]})
	}
	for _, a := range jk.GSJJ.Area {
		if name := strings.TrimSpace(a.Name); name != "" {
			out.Areas = append(out.Areas, name)
		}
	}
}

func fillOverviewFinance(
	out *OverviewData,
	lrb, xjll, ylnl map[string]map[string][]financeSeriesItem,
	cwfx, yynl map[string]map[string][]map[string]json.RawMessage,
) {
	rev := lrb["OperatingRevenue"]
	prof := lrb["NPParentCompanyOwners"]
	ded := lrb["NPDeductNonRecurringPL"]
	cf := xjll["NetOperateCashFlow"]
	eps := ylnl["EPS"]
	roe := ylnl["ROE"]
	nm := ylnl["NetProfitRatio"]

	labels := make(map[int64]string)
	for _, bucket := range []map[string][]financeSeriesItem{rev, prof, ded, cf, eps, roe, nm} {
		for _, arr := range bucket {
			for _, item := range arr {
				dt, ok := rawFloat(item.EndDate)
				if !ok {
					continue
				}
				key := int64(dt)
				if _, exists := labels[key]; !exists {
					lbl := strings.TrimSpace(item.EndStr)
					if lbl == "" {
						lbl = strconv.FormatInt(key, 10)
					}
					labels[key] = lbl
				}
			}
		}
	}
	dates := make([]int64, 0, len(labels))
	for dt := range labels {
		dates = append(dates, dt)
	}
	slices.SortFunc(dates, func(a, b int64) int {
		if a > b {
			return -1
		}
		if a < b {
			return 1
		}
		return 0
	})
	if len(dates) > 12 {
		dates = dates[:12]
	}

	findItem := func(bucket map[string][]financeSeriesItem, dt int64) *financeSeriesItem {
		for _, arr := range bucket {
			for i := range arr {
				if v, ok := rawFloat(arr[i].EndDate); ok && int64(v) == dt {
					return &arr[i]
				}
			}
		}
		return nil
	}
	valOf := func(item *financeSeriesItem) (*float64, *float64) {
		if item == nil {
			return nil, nil
		}
		return rawFloatPtr(item.Value), rawFloatPtr(item.TBBD)
	}

	for _, dt := range dates {
		p := FinancePeriod{EndDate: dt, Label: labels[dt]}
		p.Revenue, p.RevenueGrowth = valOf(findItem(rev, dt))
		p.Profit, p.ProfitGrowth = valOf(findItem(prof, dt))
		p.Deduct, p.DeductGrowth = valOf(findItem(ded, dt))
		p.CashFlow, p.CashFlowGrowth = valOf(findItem(cf, dt))
		p.EPS, p.EPSGrowth = valOf(findItem(eps, dt))
		p.ROE, p.ROEGrowth = valOf(findItem(roe, dt))
		p.NetMargin, p.NetMarginGrow = valOf(findItem(nm, dt))
		out.FinancePeriods = append(out.FinancePeriods, p)
	}

	fmtOpt := func(v *float64, suffix string) string {
		if v == nil {
			return "—"
		}
		return strconv.FormatFloat(*v, 'f', 2, 64) + suffix
	}
	latestROA := (*float64)(nil)
	if len(dates) > 0 {
		latestROA, _ = valOf(findItem(ylnl["ROA"], dates[0]))
	}
	if len(out.FinancePeriods) > 0 {
		latest := out.FinancePeriods[0]
		out.ProfitRatios = []OverviewMetric{
			{Label: "净资产收益率", Value: fmtOpt(latest.ROE, "%")},
			{Label: "总资产收益率", Value: fmtOpt(latestROA, "%")},
			{Label: "净利率", Value: fmtOpt(latest.NetMargin, "%")},
			{Label: "每股收益", Value: fmtOpt(latest.EPS, "")},
		}
	}

	latestRatio := func(bucket map[string][]map[string]json.RawMessage) string {
		var bestDate int64 = -1
		var bestVal *float64
		ignore := map[string]bool{"EndDate": true, "EndStr": true, "ReportType": true, "TBBD": true}
		for _, arr := range bucket {
			for _, row := range arr {
				dt, _ := rawFloat(row["EndDate"])
				if int64(dt) <= bestDate {
					continue
				}
				v := rawFloatPtr(row["value"])
				if v == nil {
					for k, rv := range row {
						if ignore[k] {
							continue
						}
						if parsed := rawFloatPtr(rv); parsed != nil {
							v = parsed
							break
						}
					}
				}
				if v != nil {
					bestDate = int64(dt)
					bestVal = v
				}
			}
		}
		return fmtOpt(bestVal, "")
	}
	out.SolvencyRatios = []OverviewMetric{
		{Label: "流动比率", Value: latestRatio(cwfx["ldbl"])},
		{Label: "速动比率", Value: latestRatio(cwfx["sdbl"])},
		{Label: "产权比率", Value: latestRatio(cwfx["qycs"])},
		{Label: "总资产周转率", Value: latestRatio(yynl["TotalAssetTRate"])},
		{Label: "存货周转率", Value: latestRatio(yynl["InventoryTRate"])},
		{Label: "营业周期(天)", Value: latestRatio(yynl["OperCycle"])},
	}
}

func dashEmpty(s string) string {
	s = strings.TrimSpace(s)
	if s == "" || s == "-" {
		return "—"
	}
	return s
}

func (d Data) StockNotices(ctx context.Context, code string, limit int) ([]StockNotice, error) {
	num := strings.Split(strings.TrimSpace(code), ".")[0]
	if num == "" {
		return nil, errSecurityNotFound
	}
	if limit <= 0 {
		limit = 12
	}
	params := url.Values{
		"sr":         {"-1"},
		"page_size":  {strconv.Itoa(limit)},
		"page_index": {"1"},
		"ann_type":   {"A"},
		"stock_list": {num},
	}
	endpoint := "https://np-anotice-stock.eastmoney.com/api/security/ann?" + params.Encode()
	body, err := d.publicGetWithTimeout(ctx, detailReadTimeout, "东方财富公告", endpoint, "https://data.eastmoney.com/")
	if err != nil {
		return nil, err
	}
	var resp struct {
		Data struct {
			List []struct {
				ArtCode     string `json:"art_code"`
				TitleCH     string `json:"title_ch"`
				Title       string `json:"title"`
				NoticeDate  string `json:"notice_date"`
				DisplayTime string `json:"display_time"`
				Columns     []struct {
					ColumnName string `json:"column_name"`
				} `json:"columns"`
			} `json:"list"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, errors.New("公告数据格式无效")
	}
	out := make([]StockNotice, 0, len(resp.Data.List))
	for _, item := range resp.Data.List {
		artCode := strings.TrimSpace(item.ArtCode)
		title := strings.TrimSpace(item.TitleCH)
		if title == "" {
			title = strings.TrimSpace(item.Title)
		}
		if artCode == "" || title == "" {
			continue
		}
		date := formatCompactDate(item.NoticeDate)
		if date == "" {
			date = formatCompactDate(item.DisplayTime)
		}
		cat := ""
		if len(item.Columns) > 0 {
			cat = strings.TrimSpace(item.Columns[0].ColumnName)
		}
		out = append(out, StockNotice{
			ArtCode:  artCode,
			Date:     date,
			Title:    title,
			Category: cat,
			URL:      "https://data.eastmoney.com/notices/detail/" + num + "/" + artCode + ".html",
		})
	}
	return out, nil
}
