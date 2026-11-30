package market

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

type FundToday struct {
	MainNetIn    *float64 `json:"main_net_in,omitempty"`
	MainIn       *float64 `json:"main_in,omitempty"`
	MainInRate   *float64 `json:"main_in_rate,omitempty"`
	MainOut      *float64 `json:"main_out,omitempty"`
	MainOutRate  *float64 `json:"main_out_rate,omitempty"`
	RetailIn     *float64 `json:"retail_in,omitempty"`
	RetailInRate *float64 `json:"retail_in_rate,omitempty"`
	RetailOut    *float64 `json:"retail_out,omitempty"`
	RetailOutRate *float64 `json:"retail_out_rate,omitempty"`
	MarketRank   string   `json:"market_rank,omitempty"`
	FloatShare   string   `json:"float_share,omitempty"`
	Summary      string   `json:"summary,omitempty"`
}

type FundIntradayPoint struct {
	Time          string   `json:"time"`
	Date          string   `json:"date,omitempty"`
	MainNetInflow float64  `json:"main_net_inflow"`
	MainInflow    *float64 `json:"main_inflow,omitempty"`
	MainOutflow   *float64 `json:"main_outflow,omitempty"`
	Price         *float64 `json:"price,omitempty"`
	ChangePercent float64  `json:"change_percent"`
}

type FundDailyPoint struct {
	Date      string   `json:"date"`
	MainNetIn float64  `json:"main_net_in"`
	Price     *float64 `json:"price,omitempty"`
}

type MarginPoint struct {
	Date             string   `json:"date"`
	FinancingBalance *float64 `json:"financing_balance,omitempty"`
	FinancingBuy     *float64 `json:"financing_buy,omitempty"`
	FinancingNetBuy  *float64 `json:"financing_net_buy,omitempty"`
	ShortBalance     *float64 `json:"short_balance,omitempty"`
}

type FundAnalysis struct {
	Today       *FundToday          `json:"today,omitempty"`
	Net3D       *float64            `json:"net_3d,omitempty"`
	Net5D       *float64            `json:"net_5d,omitempty"`
	Net10D      *float64            `json:"net_10d,omitempty"`
	Net20D      *float64            `json:"net_20d,omitempty"`
	StreakDays  int                 `json:"streak_days,omitempty"` // >0 consecutive inflows, <0 outflows
	Intraday    []FundIntradayPoint `json:"intraday,omitempty"`
	Daily       []FundDailyPoint    `json:"daily,omitempty"`
	Margin      []MarginPoint       `json:"margin,omitempty"`
	LegacyFlows []Flow              `json:"legacy_flows,omitempty"`
}

var (
	fundRankPattern  = regexp.MustCompile(`排名\s*(\d+\s*/\s*\d+)`)
	fundSharePattern = regexp.MustCompile(`占流通市值(?:比例)?\s*([\d.]+%)`)
)

func formatFundMinuteTime(raw string) string {
	raw = strings.TrimSpace(raw)
	if len(raw) >= 12 {
		return raw[8:10] + ":" + raw[10:12]
	}
	return raw
}

func formatFundMinuteDate(raw string) string {
	raw = strings.TrimSpace(raw)
	if len(raw) >= 10 && raw[4] == '-' && raw[7] == '-' {
		return raw[:10]
	}
	if len(raw) >= 8 && numericCode(raw[:8]) {
		return formatCompactDate(raw[:8])
	}
	return ""
}

func (d Data) FundAnalysis(ctx context.Context, stock Stock) (FundAnalysis, error) {
	if stock.Code == "" {
		return FundAnalysis{}, errSecurityNotFound
	}
	if canonical := SecurityByCode(stock.Code); canonical.Code != "" {
		stock = canonical
	}
	stockType := "GP-A"
	if stock.Exchange == "HK" {
		stockType = "GP-HK"
	}

	var (
		tabResp struct {
			TodayFundFlow *struct {
				MainNetIn     json.RawMessage `json:"mainNetIn"`
				MainIn        json.RawMessage `json:"mainIn"`
				MainInRate    json.RawMessage `json:"mainInRate"`
				MainOut       json.RawMessage `json:"mainOut"`
				MainOutRate   json.RawMessage `json:"mainOutRate"`
				RetailIn      json.RawMessage `json:"retailIn"`
				RetailInRate  json.RawMessage `json:"retailInRate"`
				RetailOut     json.RawMessage `json:"retailOut"`
				RetailOutRate json.RawMessage `json:"retailOutRate"`
				Summary       struct {
					S0   json.RawMessage `json:"s0"`
					Rank json.RawMessage `json:"rank"`
				} `json:"summary"`
			} `json:"todayFundFlow"`
			TodayFundTrend *struct {
				MinList []struct {
					Time          string          `json:"time"`
					MainNetInflow json.RawMessage `json:"MainNetInflow"`
					MainInflow    json.RawMessage `json:"MainInflow"`
					MainOutflow   json.RawMessage `json:"MainOutflow"`
					Price         json.RawMessage `json:"Price"`
				} `json:"minList"`
			} `json:"todayFundTrend"`
			FiveDayFundFlow *struct {
				FiveDayMainNetIn json.RawMessage `json:"fiveDayMainNetIn"`
				DayMainNetInList []struct {
					Date      string          `json:"date"`
					MainNetIn json.RawMessage `json:"mainNetIn"`
				} `json:"DayMainNetInList"`
			} `json:"fiveDayFundFlow"`
			HistoryFundFlow *struct {
				OneDayKlineList []struct {
					Date      string          `json:"date"`
					MainNetIn json.RawMessage `json:"mainNetIn"`
					Price     json.RawMessage `json:"price"`
				} `json:"oneDayKlineList"`
			} `json:"historyFundFlow"`
		}
		tabErr  error
		margins []MarginPoint
		wg      sync.WaitGroup
	)

	wg.Go(func() {
		tabErr = d.tencentXCX(ctx, "/cgi/cgi-bin/fundflow/hsfundtab", map[string]string{
			"code":      providerSymbol(stock),
			"type":      "historyFundFlow,fiveDayFundFlow,todayFundTrend,todayFundFlow",
			"stockType": stockType,
		}, &tabResp)
	})
	if stock.Exchange != "HK" {
		wg.Go(func() {
			margins, _ = d.tencentMargin(ctx, stock)
		})
	}
	wg.Wait()

	var result FundAnalysis
	result.Margin = margins

	if tabErr == nil {
		if tf := tabResp.TodayFundFlow; tf != nil {
			summary := rawString(tf.Summary.S0)
			if summary == "" {
				summary = rawString(tf.Summary.Rank)
			}
			today := &FundToday{
				MainNetIn:     rawFloatPtr(tf.MainNetIn),
				MainIn:        rawFloatPtr(tf.MainIn),
				MainInRate:    rawFloatPtr(tf.MainInRate),
				MainOut:       rawFloatPtr(tf.MainOut),
				MainOutRate:   rawFloatPtr(tf.MainOutRate),
				RetailIn:      rawFloatPtr(tf.RetailIn),
				RetailInRate:  rawFloatPtr(tf.RetailInRate),
				RetailOut:     rawFloatPtr(tf.RetailOut),
				RetailOutRate: rawFloatPtr(tf.RetailOutRate),
				Summary:       summary,
			}
			if m := fundRankPattern.FindStringSubmatch(summary); len(m) == 2 {
				today.MarketRank = strings.ReplaceAll(m[1], " ", "")
			}
			if m := fundSharePattern.FindStringSubmatch(summary); len(m) == 2 {
				today.FloatShare = m[1]
			}
			result.Today = today
		}
		if tr := tabResp.TodayFundTrend; tr != nil && len(tr.MinList) > 0 {
			var basePrice float64
			for _, pt := range tr.MinList {
				if p, ok := rawFloat(pt.Price); ok && p > 0 {
					basePrice = p
					break
				}
			}
			for _, pt := range tr.MinList {
				inflow, _ := rawFloat(pt.MainNetInflow)
				price := rawFloatPtr(pt.Price)
				var pct float64
				if basePrice > 0 && price != nil && *price > 0 {
					pct = (*price - basePrice) / basePrice * 100
				}
				result.Intraday = append(result.Intraday, FundIntradayPoint{
					Time:          formatFundMinuteTime(pt.Time),
					Date:          formatFundMinuteDate(pt.Time),
					MainNetInflow: inflow,
					MainInflow:    rawFloatPtr(pt.MainInflow),
					MainOutflow:   rawFloatPtr(pt.MainOutflow),
					Price:         price,
					ChangePercent: pct,
				})
			}
		}
		if hist := tabResp.HistoryFundFlow; hist != nil {
			for _, row := range hist.OneDayKlineList {
				date := formatCompactDate(row.Date)
				if date == "" {
					continue
				}
				inflow, _ := rawFloat(row.MainNetIn)
				result.Daily = append(result.Daily, FundDailyPoint{
					Date:      date,
					MainNetIn: inflow,
					Price:     rawFloatPtr(row.Price),
				})
			}
		}

		// Compute 3/5/10/20-day aggregates matching 爱盯盘.
		sumTail := func(vals []float64, n int) *float64 {
			if len(vals) == 0 {
				return nil
			}
			start := max(0, len(vals)-n)
			total := 0.0
			for _, v := range vals[start:] {
				total += v
			}
			return &total
		}
		var fiveDayVals []float64
		if tabResp.FiveDayFundFlow != nil {
			for _, item := range tabResp.FiveDayFundFlow.DayMainNetInList {
				v, _ := rawFloat(item.MainNetIn)
				fiveDayVals = append(fiveDayVals, v)
			}
		}
		dailyVals := make([]float64, len(result.Daily))
		for i, pt := range result.Daily {
			dailyVals[i] = pt.MainNetIn
		}
		if len(fiveDayVals) > 0 {
			result.Net3D = sumTail(fiveDayVals, 3)
		} else {
			result.Net3D = sumTail(dailyVals, 3)
		}
		if tabResp.FiveDayFundFlow != nil {
			result.Net5D = rawFloatPtr(tabResp.FiveDayFundFlow.FiveDayMainNetIn)
		}
		if result.Net5D == nil {
			if len(fiveDayVals) > 0 {
				result.Net5D = sumTail(fiveDayVals, 5)
			} else {
				result.Net5D = sumTail(dailyVals, 5)
			}
		}
		result.Net10D = sumTail(dailyVals, 10)
		result.Net20D = sumTail(dailyVals, 20)

		streak, dir := 0, 0
		for i := len(result.Daily) - 1; i >= 0; i-- {
			v := result.Daily[i].MainNetIn
			if v == 0 {
				break
			}
			cur := 1
			if v < 0 {
				cur = -1
			}
			if dir == 0 {
				dir = cur
			} else if dir != cur {
				break
			}
			streak++
		}
		if streak >= 2 {
			result.StreakDays = streak * dir
		}
	}

	if result.Today == nil && len(result.Daily) == 0 && len(result.Intraday) == 0 && len(result.Margin) == 0 {
		if stock.Exchange != "HK" {
			if legacy, err := MoneyFlows(ctx, stock.Code, time.Now()); err == nil && len(legacy) > 0 {
				result.LegacyFlows = legacy
				return result, nil
			}
		}
		if tabErr != nil {
			return FundAnalysis{}, tabErr
		}
		return FundAnalysis{}, errors.New("暂无资金分析数据")
	}
	return result, nil
}

func (d Data) tencentMargin(ctx context.Context, stock Stock) ([]MarginPoint, error) {
	var resp struct {
		RZRQ struct {
			Data []struct {
				Date  string          `json:"date"`
				RZYE  json.RawMessage `json:"rzye"`
				RZMR  json.RawMessage `json:"rzmr"`
				RZJMR json.RawMessage `json:"rzjmr"`
				RQYE  json.RawMessage `json:"rqye"`
			} `json:"data"`
		} `json:"rzrq"`
	}
	err := d.tencentXCX(ctx, "/cgi/cgi-bin/fundflow/hspublic", map[string]string{
		"code":  providerSymbol(stock),
		"plate": "rzrq",
	}, &resp)
	if err != nil {
		return nil, err
	}
	out := make([]MarginPoint, 0, len(resp.RZRQ.Data))
	for _, row := range resp.RZRQ.Data {
		date := formatCompactDate(row.Date)
		if date == "" {
			continue
		}
		out = append(out, MarginPoint{
			Date:             date,
			FinancingBalance: rawFloatPtr(row.RZYE),
			FinancingBuy:     rawFloatPtr(row.RZMR),
			FinancingNetBuy:  rawFloatPtr(row.RZJMR),
			ShortBalance:     rawFloatPtr(row.RQYE),
		})
	}
	slices.SortFunc(out, func(a, b MarginPoint) int { return strings.Compare(a.Date, b.Date) })
	return out, nil
}

// DailyMainFlow fetches up to ~120 trading days of daily main-force net inflow
// from EastMoney (supporting A-shares, ETFs, and HK stocks).
func (d Data) DailyMainFlow(ctx context.Context, stock Stock) ([]FundDailyPoint, error) {
	if stock.Code == "" {
		return nil, errSecurityNotFound
	}
	if canonical := SecurityByCode(stock.Code); canonical.Code != "" {
		stock = canonical
	}
	secid := eastmoneySecID(stock)
	if secid == "" {
		return nil, errSecurityNotFound
	}
	params := url.Values{
		"lmt":     {"0"},
		"klt":     {"101"},
		"secid":   {secid},
		"fields1": {"f1,f2,f3,f7"},
		"fields2": {"f51,f52,f53,f54,f55,f56"},
		"ut":      {"b2884a393a59ad64002292a3e90d46a5"},
	}
	endpoint := "https://push2his.eastmoney.com/api/qt/stock/fflow/daykline/get?" + params.Encode()
	body, err := d.publicGetWithTimeout(ctx, detailReadTimeout, "东方财富", endpoint, "https://quote.eastmoney.com/")
	if err != nil {
		return nil, err
	}
	var resp struct {
		Data *struct {
			Klines []string `json:"klines"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &resp); err != nil || resp.Data == nil {
		return nil, errors.New("东方财富资金流格式无效")
	}
	byDate := make(map[string]FundDailyPoint, len(resp.Data.Klines))
	for _, row := range resp.Data.Klines {
		parts := strings.Split(row, ",")
		if len(parts) < 2 {
			continue
		}
		date := formatCompactDate(parts[0])
		if len(date) != len(time.DateOnly) {
			continue
		}
		if _, parseErr := time.ParseInLocation(time.DateOnly, date, Beijing); parseErr != nil {
			continue
		}
		net := finiteNumber(parts[1])
		if net == nil {
			continue
		}
		byDate[date] = FundDailyPoint{Date: date, MainNetIn: *net}
	}
	if len(byDate) == 0 {
		return nil, errors.New("东方财富未返回有效资金流向")
	}
	out := make([]FundDailyPoint, 0, len(byDate))
	for _, pt := range byDate {
		out = append(out, pt)
	}
	slices.SortFunc(out, func(a, b FundDailyPoint) int { return strings.Compare(a.Date, b.Date) })
	return out, nil
}
