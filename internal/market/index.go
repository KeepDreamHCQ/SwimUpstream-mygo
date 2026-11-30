package market

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/url"
	"slices"
	"strings"
	"time"
)

// ShanghaiIndex is the SSE Composite Index (sh000001 / EastMoney 1.000001).
// Kept separate from StockByCode/SecurityByCode so 000001 always resolves to Ping An Bank (SZ).
var ShanghaiIndex = Stock{Code: "000001", Name: "上证指数", Exchange: "SH"}

// ShanghaiIndexIntraday returns the latest trading session snapshot and minute series for SSE Composite.
func (d Data) ShanghaiIndexIntraday(ctx context.Context) (Quote, error) {
	ctx, done := context.WithTimeout(ctx, ReadTimeout)
	defer done()

	var primaryErr error
	_, quote, snapErr := d.publicSnapshot(ctx, ShanghaiIndex)
	if snapErr == nil {
		snapErr = quote.validateSnapshot()
	}
	if snapErr == nil {
		minutes, minErr := d.tencentMinutes(ctx, ShanghaiIndex, quote.Last.At)
		if minErr == nil && len(minutes) > 0 {
			quote.Minutes = minutes
			return quote, nil
		}
		primaryErr = minErr
	} else {
		primaryErr = snapErr
	}
	if ctx.Err() != nil {
		return Quote{}, ctx.Err()
	}

	emQuote, emErr := d.eastmoneyIndexIntraday(ctx, ShanghaiIndex)
	if emErr == nil {
		return emQuote, nil
	}
	return Quote{}, errors.Join(primaryErr, emErr)
}

func (d Data) eastmoneyIndexIntraday(ctx context.Context, stock Stock) (Quote, error) {
	secid := eastmoneySecID(stock)
	if secid == "" {
		return Quote{}, errSecurityNotFound
	}
	params := url.Values{
		"secid":   {secid},
		"fields1": {"f1,f2,f3,f4,f5,f6,f7,f8,f9,f10,f11,f12,f13"},
		"fields2": {"f51,f52,f53,f54,f55,f56,f57,f58"},
		"iscr":    {"0"},
		"ndays":   {"1"},
	}
	body, err := d.publicGetWithTimeout(ctx, detailReadTimeout, "东方财富", "https://push2delay.eastmoney.com/api/qt/stock/trends2/get?"+params.Encode(), "https://quote.eastmoney.com/")
	if err != nil {
		return Quote{}, err
	}
	var resp struct {
		Data *struct {
			PreClose json.RawMessage `json:"preClose"`
			Trends   []string        `json:"trends"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &resp); err != nil || resp.Data == nil {
		return Quote{}, errors.New("东方财富指数分时格式无效")
	}
	byTime := make(map[time.Time]MinuteQuote, len(resp.Data.Trends))
	for _, row := range resp.Data.Trends {
		parts := strings.Split(row, ",")
		if len(parts) < 3 {
			continue
		}
		at, parseErr := time.ParseInLocation("2006-01-02 15:04", parts[0][:min(len(parts[0]), 16)], Beijing)
		price := priceUnits(parts[2])
		if parseErr != nil || price <= 0 || TradingSessionFor(stock.Code, at) < 0 {
			continue
		}
		point := MinuteQuote{At: at, Price: price}
		if len(parts) >= 8 {
			point.Average = priceUnits(parts[7])
		}
		byTime[at] = point
	}
	if len(byTime) == 0 {
		return Quote{}, errors.New("东方财富未返回有效指数分时")
	}
	minutes := make([]MinuteQuote, 0, len(byTime))
	for _, point := range byTime {
		minutes = append(minutes, point)
	}
	slices.SortFunc(minutes, func(a, b MinuteQuote) int { return a.At.Compare(b.At) })
	var preClose int64
	if pc, ok := rawFloat(resp.Data.PreClose); ok && pc > 0 {
		if scaled := math.Round(pc * PriceScale); scaled > 0 && scaled < math.MaxInt64 {
			preClose = int64(scaled)
		}
	}
	return Quote{
		Source:        "东方财富",
		PreviousClose: preClose,
		Open:          minutes[0].Price,
		Minutes:       minutes,
		Last:          minutes[len(minutes)-1],
	}, nil
}

// ShanghaiIndexSeries returns unadjusted OHLC bars for SSE Composite across day/week/month and minute periods.
func (d Data) ShanghaiIndexSeries(ctx context.Context, period Period, start, end time.Time) ([]Bar, error) {
	if period != Day && period != Week && period != Month && period != OneMinute && period != FiveMinutes {
		return nil, errors.New("未知行情周期")
	}
	if start.In(Beijing).Format(time.DateOnly) > end.In(Beijing).Format(time.DateOnly) {
		return nil, errors.New("开始日期不能晚于结束日期")
	}
	ctx, done := context.WithTimeout(ctx, ReadTimeout)
	defer done()

	if period == OneMinute || period == FiveMinutes {
		return d.eastmoneySeries(ctx, ShanghaiIndex, period, start, end)
	}
	readCtx, cancel := context.WithTimeout(ctx, tencentHistoryTimeout)
	bars, tencentErr := d.tencentSeries(readCtx, ShanghaiIndex, period, Unadjusted, start, end)
	cancel()
	if tencentErr == nil {
		return bars, nil
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	bars, emErr := d.eastmoneySeries(ctx, ShanghaiIndex, period, start, end)
	if emErr == nil {
		return bars, nil
	}
	return nil, errors.Join(tencentErr, emErr)
}
