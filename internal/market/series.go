package market

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

type Period int

const (
	Day         Period = 1
	Week        Period = 2
	Month       Period = 3
	OneMinute   Period = 4
	FiveMinutes Period = 5
)

type Adjustment int

const (
	Unadjusted Adjustment = iota
	ForwardAdjusted
	BackwardAdjusted
)

type Bar struct {
	At            time.Time `json:"at"`
	Open          float64   `json:"open"`
	High          float64   `json:"high"`
	Low           float64   `json:"low"`
	Close         float64   `json:"close"`
	Volume        *float64  `json:"volume"`
	Amount        *float64  `json:"amount"`
	PreviousClose *float64  `json:"pre_close"`
	Turnover      *float64  `json:"turnover_ratio"`
}

const tencentHistoryTimeout = 3 * time.Second
const tencentHistoryLimit = 640

func (d Data) tencentSeries(ctx context.Context, stock Stock, period Period, adjust Adjustment, start, end time.Time) ([]Bar, error) {
	periodName := [...]string{Day: "day", Week: "week", Month: "month"}[period]
	adjustName := [...]string{ForwardAdjusted: "qfq", BackwardAdjusted: "hfq"}[adjust]
	from, through := start.In(Beijing).Format(time.DateOnly), end.In(Beijing).Format(time.DateOnly)
	today := time.Now().In(Beijing).Format(time.DateOnly)
	until := through
	if through >= today {
		// An explicit end date omits the session still in progress on mainland exchanges.
		until = ""
	}
	symbol := providerSymbol(stock)
	param := strings.Join([]string{symbol, periodName, from, until, strconv.Itoa(tencentHistoryLimit), adjustName}, ",")
	path := "fqkline/get"
	if stock.Exchange == "HK" && adjust != Unadjusted {
		path = "hkfqkline/get"
	}
	data, err := d.tencentJSON(ctx, tencentChartHost+path, url.Values{"param": {param}})
	if err != nil {
		return nil, err
	}
	var response map[string]map[string]json.RawMessage
	if json.Unmarshal(data, &response) != nil {
		return nil, errors.New("腾讯 K 线格式无效")
	}
	var rows [][]json.RawMessage
	if json.Unmarshal(response[symbol][adjustName+periodName], &rows) != nil || len(rows) == 0 {
		return nil, errors.New("腾讯未返回指定周期和复权的 K 线")
	}
	shareFactor := float64(100)
	if stock.Exchange == "HK" {
		shareFactor = 1
	}
	var earliest string
	byDate := make(map[time.Time]Bar, len(rows))
	for _, row := range rows {
		if len(row) < 6 {
			continue
		}
		var day string
		if json.Unmarshal(row[0], &day) != nil || day > through || day > today {
			continue
		}
		at, err := time.ParseInLocation(time.DateOnly, day, Beijing)
		if err != nil {
			continue
		}
		open, close, high, low := tencentNumber(row[1]), tencentNumber(row[2]), tencentNumber(row[3]), tencentNumber(row[4])
		if open == nil || close == nil || high == nil || low == nil || *low > min(*open, *close) || *high < max(*open, *close) {
			continue
		}
		// Cash dividends can make the oldest forward-adjusted prices negative.
		if adjust == Unadjusted && *low <= 0 {
			continue
		}
		if earliest == "" || day < earliest {
			earliest = day
		}
		if day < from {
			continue
		}
		volume := tencentNumber(row[5])
		if volume != nil {
			if *volume < 0 || *volume > math.MaxFloat64/shareFactor {
				volume = nil
			} else {
				*volume *= shareFactor
			}
		}
		byDate[at] = Bar{At: at, Open: *open, High: *high, Low: *low, Close: *close, Volume: volume}
	}
	if len(byDate) == 0 {
		return nil, errors.New("腾讯未返回请求日期内的有效 K 线")
	}
	bars := make([]Bar, 0, len(byDate))
	for _, bar := range byDate {
		bars = append(bars, bar)
	}
	slices.SortFunc(bars, func(a, b Bar) int { return a.At.Compare(b.At) })
	first := bars[0].At.Format(time.DateOnly)
	if len(rows) >= tencentHistoryLimit && earliest > from ||
		stock.Exchange == "BJ" && len(bars) == 1 && first == today && from < first {
		return nil, errors.New("腾讯 K 线未覆盖请求的历史区间")
	}
	if period == Day && adjust == Unadjusted {
		for i := 1; i < len(bars); i++ {
			bars[i].PreviousClose = &bars[i-1].Close
		}
		fillTencentDayMetrics(&bars[len(bars)-1], response[symbol]["qt"], stock)
	}
	return bars, nil
}

func tencentNumber(raw json.RawMessage) *float64 {
	return finiteNumber(strings.Trim(string(raw), "\""))
}

func fillTencentDayMetrics(bar *Bar, raw json.RawMessage, stock Stock) {
	var quote map[string][]string
	if json.Unmarshal(raw, &quote) != nil {
		return
	}
	fields := quote[providerSymbol(stock)]
	if len(fields) < 39 || fields[2] != strings.TrimSuffix(stock.Code, ".HK") {
		return
	}
	stamp := fields[30]
	if stock.Exchange == "HK" {
		stamp = strings.ReplaceAll(stamp, "/", "")
	}
	if !strings.HasPrefix(stamp, bar.At.Format("20060102")) {
		return
	}
	if previous := quoteNumber(fields[4]); previous != nil && *previous > 0 {
		bar.PreviousClose = previous
	}
	if stock.Exchange == "HK" {
		bar.Amount = quoteNumber(fields[37])
	} else {
		// The detail field carries the amount in yuan. Field 37 is rounded in ten-thousands.
		if values := strings.Split(fields[35], "/"); len(values) == 3 {
			bar.Amount = quoteNumber(values[2])
		}
		bar.Turnover = quoteNumber(fields[38])
	}
}

func (d Data) adataSeries(ctx context.Context, code string, period Period, adjust Adjustment, start, end time.Time) ([]Bar, error) {
	var bars []Bar
	err := d.runBridge(ctx, &bars, "series", code, start.In(Beijing).Format(time.DateOnly), end.In(Beijing).Format(time.DateOnly),
		strconv.Itoa(int(period)), strconv.Itoa(int(adjust)))
	if err == nil && len(bars) == 0 {
		err = errors.New("AData 未返回有效 K 线")
	}
	return bars, err
}

func (d Data) finShareSeries(ctx context.Context, code string, period Period, adjust Adjustment, start, end time.Time) ([]Bar, error) {
	var bars []Bar
	err := d.runBridge(ctx, &bars, "finshare-series", code, start.In(Beijing).Format(time.DateOnly), end.In(Beijing).Format(time.DateOnly),
		strconv.Itoa(int(period)), strconv.Itoa(int(adjust)))
	if err == nil && len(bars) == 0 {
		err = errors.New("FinShare 未返回有效 K 线")
	}
	return bars, err
}

func (d Data) eastmoneyMinuteSeries(ctx context.Context, stock Stock, start, end time.Time) ([]Bar, error) {
	return d.eastmoneySeries(ctx, stock, OneMinute, start, end)
}

func (d Data) eastmoneySeries(ctx context.Context, stock Stock, period Period, start, end time.Time) ([]Bar, error) {
	secid := eastmoneySecID(stock)
	if secid == "" {
		return nil, errSecurityNotFound
	}
	var klt, limit string
	var isMinute bool
	switch period {
	case OneMinute:
		klt, limit, isMinute = "1", "1200", true
	case FiveMinutes:
		klt, limit, isMinute = "5", "2500", true
	case Day:
		klt, limit = "101", "1000"
	case Week:
		klt, limit = "102", "1000"
	case Month:
		klt, limit = "103", "1000"
	default:
		return nil, errors.New("未知行情周期")
	}
	params := url.Values{
		"secid":   {secid},
		"klt":     {klt},
		"fqt":     {"0"},
		"end":     {end.In(Beijing).Format("20060102")},
		"iscca":   {"1"},
		"fields1": {"f1,f2,f3,f4,f5"},
		"fields2": {"f51,f52,f53,f54,f55,f56,f57,f59,f61"},
		"ut":      {"f057cbcbce2a86e2866ab8877db1d059"},
		"forcect": {"1"},
		"lmt":     {limit},
	}
	body, err := d.publicGetWithTimeout(ctx, detailReadTimeout, "东方财富", "https://push2his.eastmoney.com/api/qt/stock/kline/get?"+params.Encode(), "https://quote.eastmoney.com/")
	if err != nil {
		return nil, err
	}
	var resp struct {
		Data *struct {
			Klines []string `json:"klines"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &resp); err != nil || resp.Data == nil {
		return nil, errors.New("东方财富 K 线格式无效")
	}
	shareFactor := 100.0
	if stock.Exchange == "HK" {
		shareFactor = 1.0
	}
	from := start.In(Beijing)
	fromDay := from.Format(time.DateOnly)
	throughDay := end.In(Beijing).Format(time.DateOnly)
	byTime := make(map[time.Time]Bar, len(resp.Data.Klines))
	for _, row := range resp.Data.Klines {
		parts := strings.Split(row, ",")
		if len(parts) < 7 {
			continue
		}
		var at time.Time
		if isMinute {
			var parseErr error
			at, parseErr = time.ParseInLocation("2006-01-02 15:04", parts[0], Beijing)
			if parseErr != nil || at.Before(from) || at.Format(time.DateOnly) > throughDay {
				continue
			}
		} else {
			if parts[0] < fromDay || parts[0] > throughDay {
				continue
			}
			var parseErr error
			at, parseErr = time.ParseInLocation(time.DateOnly, parts[0], Beijing)
			if parseErr != nil {
				continue
			}
		}
		open, closeP, high, low := finiteNumber(parts[1]), finiteNumber(parts[2]), finiteNumber(parts[3]), finiteNumber(parts[4])
		if open == nil || closeP == nil || high == nil || low == nil || *low <= 0 || *low > min(*open, *closeP) || *high < max(*open, *closeP) {
			continue
		}
		bar := Bar{At: at, Open: *open, High: *high, Low: *low, Close: *closeP}
		if v := quoteNumber(parts[5]); v != nil {
			val := *v * shareFactor
			bar.Volume = &val
		}
		bar.Amount = quoteNumber(parts[6])
		if len(parts) > 8 {
			bar.Turnover = quoteNumber(parts[8])
		}
		byTime[at] = bar
	}
	if len(byTime) == 0 {
		return nil, errors.New("东方财富未返回有效 K 线")
	}
	bars := make([]Bar, 0, len(byTime))
	for _, bar := range byTime {
		bars = append(bars, bar)
	}
	slices.SortFunc(bars, func(a, b Bar) int { return a.At.Compare(b.At) })
	if period == Day {
		for i := 1; i < len(bars); i++ {
			bars[i].PreviousClose = &bars[i-1].Close
		}
	}
	return bars, nil
}
