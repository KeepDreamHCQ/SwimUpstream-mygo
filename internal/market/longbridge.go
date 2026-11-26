package market

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	openapi "github.com/longbridge/openapi-go"
	"github.com/longbridge/openapi-go/config"
	"github.com/longbridge/openapi-go/fundamental"
	lbquote "github.com/longbridge/openapi-go/quote"
	"github.com/longbridge/openapi-go/screener"
	"github.com/shopspring/decimal"
)

const LongbridgeSource = "长桥"
const finshareReadTimeout = 8 * time.Second
const longbridgeReadTimeout = 7 * time.Second

var errLongbridgeConfig = errors.New("请先配置长桥 OpenAPI 行情权限")

// Data uses the Longbridge SDK and the Python bridge for on-demand reads.
type Data struct {
	quotes      *lbquote.QuoteContext
	screener    *screener.ScreenerContext
	fundamental *fundamental.FundamentalContext
	bridge      func(context.Context, any, ...string) error
}

func (d Data) runBridge(ctx context.Context, result any, args ...string) error {
	if d.bridge != nil {
		return d.bridge(ctx, result, args...)
	}
	return run(ctx, result, args...)
}

func OpenData() (Data, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return Data{}, errors.New("无法定位长桥配置目录")
	}
	path := filepath.Join(dir, "aData", "longbridge.toml")
	var options []config.Option
	if _, err := os.Stat(path); err == nil {
		options = append(options, config.WithFilePath(path))
	} else if !errors.Is(err, os.ErrNotExist) {
		return Data{}, errors.New("无法读取长桥配置文件")
	} else if os.Getenv("LONGBRIDGE_APP_KEY") == "" && os.Getenv("LONGBRIDGE_APP_SECRET") == "" && os.Getenv("LONGBRIDGE_ACCESS_TOKEN") == "" {
		return Data{}, nil
	}
	cfg, err := config.New(options...)
	if err != nil || cfg.AppKey == "" || cfg.AppSecret == "" || cfg.AccessToken == "" {
		return Data{}, errors.New("请检查长桥配置中的 App Key、App Secret 和 Access Token")
	}
	return newData(cfg)
}

func newData(cfg *config.Config) (Data, error) {
	cfg.QuoteTransport = string(lbquote.TransportHTTP)
	cfg.Language = openapi.LanguageZHCN
	cfg.HTTPTimeout = 8 * time.Second
	quotes, err := lbquote.NewFromCfg(cfg)
	if err != nil {
		return Data{}, errors.New("无法初始化长桥行情")
	}
	selector, err := screener.NewFromCfg(cfg)
	if err != nil {
		return Data{}, errors.New("无法初始化长桥证券目录")
	}
	reports, err := fundamental.NewFromCfg(cfg)
	if err != nil {
		return Data{}, errors.New("无法初始化长桥基本面")
	}
	return Data{quotes: quotes, screener: selector, fundamental: reports}, nil
}

func (d Data) HasLongbridge() bool { return d.quotes != nil }

func longbridgeSymbol(instrument Instrument) string {
	if IsHongKong(instrument.Code) {
		return strings.TrimLeft(instrument.Code, "0")
	}
	exchange := StockByCode(instrument.Code).Exchange
	if instrument.Kind == ETFKind {
		switch {
		case strings.HasPrefix(instrument.Code, "5"):
			exchange = "SH"
		case strings.HasPrefix(instrument.Code, "1"):
			exchange = "SZ"
		}
	}
	if exchange == "SH" || exchange == "SZ" {
		return instrument.Code + "." + exchange
	}
	return ""
}

func longbridgeError(err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("长桥行情读取失败 · %w", err)
}

func (d Data) HongKongStock(ctx context.Context, code string) (Stock, error) {
	if !d.HasLongbridge() {
		return Stock{}, errLongbridgeConfig
	}
	stock := StockByCode(code)
	if stock.Exchange != "HK" {
		return Stock{}, errors.New("请输入有效港股代码")
	}
	ctx, cancel := context.WithTimeout(ctx, longbridgeReadTimeout)
	defer cancel()
	rows, err := d.quotes.StaticInfo(ctx, []string{longbridgeSymbol(stock.Instrument())})
	if err != nil {
		return Stock{}, longbridgeError(err)
	}
	for _, row := range rows {
		if row == nil || StockByCode(row.Symbol).Code != stock.Code {
			continue
		}
		stock.Name = row.NameCn
		if stock.Name == "" {
			stock.Name = row.NameHk
		}
		if stock.Name == "" {
			stock.Name = row.NameEn
		}
		stock.Currency = strings.ToUpper(strings.TrimSpace(row.Currency))
		if !ValidCurrency(stock.Currency) {
			return Stock{}, errors.New("长桥未返回有效交易币种")
		}
		return stock, nil
	}
	return Stock{}, errors.New("长桥未找到该港股")
}

func (d Data) HongKongStocks(ctx context.Context) ([]Stock, error) {
	if !d.HasLongbridge() {
		return nil, errLongbridgeConfig
	}
	const pageSize = 100
	var stocks []Stock
	var scanned int
	seen := make(map[string]bool)
	for page := uint32(0); page < 100; page++ {
		if page > 0 {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(150 * time.Millisecond):
			}
		}
		response, err := d.screener.ScreenerSearch(ctx, "HK", nil, nil, nil, page, pageSize)
		if err != nil {
			return nil, longbridgeError(err)
		}
		var data struct {
			Total int
			Items []struct {
				Symbol string
				Name   string
			}
		}
		if err := json.Unmarshal(response.Data, &data); err != nil {
			return nil, errors.New("无法读取长桥港股名单")
		}
		scanned += len(data.Items)
		for _, item := range data.Items {
			stock := StockByCode(item.Symbol)
			if stock.Exchange == "HK" && !seen[stock.Code] {
				stock.Name = item.Name
				stocks = append(stocks, stock)
				seen[stock.Code] = true
			}
		}
		if len(data.Items) == 0 || data.Total > 0 && scanned >= data.Total ||
			data.Total == 0 && len(data.Items) < pageSize {
			if len(stocks) == 0 {
				return nil, errors.New("长桥未返回港股名单，可按代码查询")
			}
			return stocks, nil
		}
	}
	return nil, errors.New("长桥港股名单未加载完整，可按代码查询")
}

func (d Data) snapshot(ctx context.Context, symbol string) (Quote, error) {
	rows, err := d.quotes.Quote(ctx, []string{symbol})
	if err != nil {
		return Quote{}, longbridgeError(err)
	}
	for _, row := range rows {
		if row == nil || !strings.EqualFold(symbol, row.Symbol) &&
			(!IsHongKong(symbol) || StockByCode(symbol).Code != StockByCode(row.Symbol).Code) {
			continue
		}
		price := fixedPrice(row.LastDone)
		if price > 0 && row.Timestamp > 0 {
			high, low := fixedPrice(row.High), fixedPrice(row.Low)
			if high > 0 && low > 0 && high < low {
				high, low = 0, 0
			}
			var volume, amount *float64
			if row.Volume > 0 {
				v := float64(row.Volume)
				volume = &v
			}
			if row.Turnover != nil && row.Turnover.Sign() > 0 {
				a := row.Turnover.InexactFloat64()
				amount = &a
			}
			return Quote{
				PreviousClose: fixedPrice(row.PrevClose),
				Open:          fixedPrice(row.Open),
				High:          high,
				Low:           low,
				Volume:        volume,
				Amount:        amount,
				Last:          MinuteQuote{At: time.Unix(row.Timestamp, 0).In(Beijing), Price: price},
				Source:        LongbridgeSource,
			}, nil
		}
	}
	return Quote{}, errors.New("长桥未返回有效报价")
}

func fixedPrice(value *decimal.Decimal) int64 {
	if value == nil || value.Sign() <= 0 {
		return 0
	}
	units := value.Shift(PriceDecimals).Round(0)
	if units.GreaterThan(decimal.NewFromInt(math.MaxInt64)) {
		return 0
	}
	return units.IntPart()
}

func (d Data) Intraday(ctx context.Context, instrument Instrument) (Quote, error) {
	return d.readQuote(ctx, instrument, true)
}

// IntradayWithOpen returns the intraday quote with the day's opening price when available.
func (d Data) IntradayWithOpen(ctx context.Context, instrument Instrument) (Quote, error) {
	return d.quoteWithOpen(ctx, instrument, true)
}

func (d Data) LatestQuote(ctx context.Context, instrument Instrument) (Quote, error) {
	return d.readQuote(ctx, instrument, false)
}

func (d Data) AlertQuote(ctx context.Context, instrument Instrument) (Quote, error) {
	return d.alertQuote(ctx, instrument, time.Now)
}

func (d Data) alertQuote(ctx context.Context, instrument Instrument, now func() time.Time) (Quote, error) {
	ctx, cancel := context.WithTimeout(ctx, ReadTimeout)
	defer cancel()
	quote, err := d.LatestQuote(ctx, instrument)
	if err != nil || freshAlertQuote(instrument.Code, now(), quote.Latest()) || ctx.Err() != nil {
		return quote, err
	}
	if quote.Source != LongbridgeSource && d.HasLongbridge() {
		if symbol := longbridgeSymbol(instrument); symbol != "" {
			readCtx, lbCancel := context.WithTimeout(ctx, longbridgeReadTimeout)
			backup, lbErr := d.snapshot(readCtx, symbol)
			lbCancel()
			if lbErr == nil && freshAlertQuote(instrument.Code, now(), backup.Latest()) {
				if backup.Open <= 0 {
					backup.Open = quote.OpeningPriceOn(backup.Latest().At)
				}
				return backup, nil
			}
		}
	}
	if !IsHongKong(instrument.Code) && quote.Source != "AData" && ctx.Err() == nil {
		backup, adataErr := d.adataIntraday(ctx, instrument)
		if adataErr == nil && freshAlertQuote(instrument.Code, now(), backup.Latest()) {
			if backup.Open <= 0 {
				backup.Open = quote.OpeningPriceOn(backup.Latest().At)
			}
			return backup, nil
		}
	}
	return quote, nil
}

// LatestQuoteWithOpen supplements mainland quotes with the day's opening price when needed.
func (d Data) LatestQuoteWithOpen(ctx context.Context, instrument Instrument) (Quote, error) {
	return d.quoteWithOpen(ctx, instrument, false)
}

func (d Data) quoteWithOpen(ctx context.Context, instrument Instrument, withMinutes bool) (Quote, error) {
	ctx, cancel := context.WithTimeout(ctx, ReadTimeout)
	defer cancel()
	quote, err := d.readQuote(ctx, instrument, withMinutes)
	if err != nil || quote.Open > 0 || IsHongKong(instrument.Code) {
		return quote, err
	}
	day := quote.Latest().At.In(Beijing).Format(time.DateOnly)
	if day != time.Now().In(Beijing).Format(time.DateOnly) {
		return quote, nil
	}
	// A failed supplemental request still leaves the latest quote usable.
	if open, err := d.OpeningPrice(ctx, instrument, quote.Latest().At); err == nil {
		quote.Open = open
	}
	return quote, nil
}

// OpeningPrice reads the opening price on the given Beijing trade date for a mainland security.
func (d Data) OpeningPrice(ctx context.Context, instrument Instrument, day time.Time) (int64, error) {
	if err := instrument.Validate(); err != nil {
		return 0, err
	}
	if IsHongKong(instrument.Code) {
		return 0, errors.New("港股开盘价由长桥实时报价返回")
	}
	readCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	var open int64
	err := d.runBridge(readCtx, &open, "opening-price", string(instrument.Kind), instrument.Code, day.In(Beijing).Format(time.DateOnly))
	return open, err
}

func (d Data) readQuote(ctx context.Context, instrument Instrument, withMinutes bool) (Quote, error) {
	if err := instrument.Validate(); err != nil {
		return Quote{}, err
	}
	ctx, done := context.WithTimeout(ctx, ReadTimeout)
	defer done()
	hk := IsHongKong(instrument.Code)
	symbol := longbridgeSymbol(instrument)

	fsCtx, fsCancel := context.WithTimeout(ctx, finshareReadTimeout)
	value, finshareErr := d.finShareQuote(fsCtx, instrument, withMinutes)
	fsCancel()
	if finshareErr == nil {
		if withMinutes && len(value.Minutes) == 0 && ctx.Err() == nil {
			d.fillQuoteMinutes(ctx, instrument, symbol, &value)
		}
		return value, nil
	}

	longbridgeErr := errLongbridgeConfig
	if d.HasLongbridge() && symbol != "" && ctx.Err() == nil {
		readCtx, cancel := context.WithTimeout(ctx, longbridgeReadTimeout)
		value, err := d.snapshot(readCtx, symbol)
		if err == nil && withMinutes {
			value.Minutes, value.MinuteError = d.minutes(readCtx, symbol)
		}
		cancel()
		if err == nil {
			if withMinutes && len(value.Minutes) == 0 && ctx.Err() == nil {
				d.fillQuoteMinutes(ctx, instrument, symbol, &value)
			}
			return value, nil
		}
		longbridgeErr = err
	}
	if hk {
		return Quote{}, errors.Join(finshareErr, longbridgeErr)
	}
	value, err := d.adataIntraday(ctx, instrument)
	if err != nil {
		return Quote{}, errors.Join(finshareErr, err)
	}
	return value, nil
}

func (d Data) fillQuoteMinutes(ctx context.Context, instrument Instrument, symbol string, quote *Quote) {
	day := quote.Latest().At.In(Beijing).Format(time.DateOnly)
	if quote.Source != LongbridgeSource && d.HasLongbridge() && symbol != "" && ctx.Err() == nil {
		readCtx, cancel := context.WithTimeout(ctx, longbridgeReadTimeout)
		mins, err := d.minutes(readCtx, symbol)
		cancel()
		if err == nil && len(mins) > 0 && mins[len(mins)-1].At.In(Beijing).Format(time.DateOnly) == day {
			quote.Minutes, quote.MinuteError = mins, nil
			return
		}
	}
	if !IsHongKong(instrument.Code) && ctx.Err() == nil {
		backup, err := d.adataIntraday(ctx, instrument)
		if err == nil && backup.Latest().At.In(Beijing).Format(time.DateOnly) == day {
			quote.Minutes, quote.MinuteError = backup.Minutes, nil
		}
	}
}

func (d Data) minutes(ctx context.Context, symbol string) ([]MinuteQuote, error) {
	rows, err := d.quotes.Intraday(ctx, symbol)
	if err != nil {
		return nil, longbridgeError(err)
	}
	minutes := make([]MinuteQuote, 0, len(rows))
	for _, row := range rows {
		if row == nil || row.Timestamp <= 0 {
			continue
		}
		if price := fixedPrice(row.Price); price > 0 {
			minutes = append(minutes, MinuteQuote{
				At: time.Unix(row.Timestamp, 0).In(Beijing), Price: price, Average: fixedPrice(row.AvgPrice),
			})
		}
	}
	if len(minutes) == 0 {
		return nil, errors.New("长桥未返回有效分时")
	}
	slices.SortFunc(minutes, func(a, b MinuteQuote) int { return a.At.Compare(b.At) })
	return minutes, nil
}

func (d Data) Series(ctx context.Context, code string, period Period, adjust Adjustment, start, end time.Time) ([]Bar, error) {
	instrument := Instrument{Kind: StockKind, Code: code}
	if security := SecurityByCode(code); security.Code != "" {
		instrument = security.Instrument()
	}
	if err := instrument.Validate(); err != nil {
		return nil, err
	}
	if period != Day && period != Week && period != Month && period != FiveMinutes {
		return nil, errors.New("未知行情周期")
	}
	if adjust < Unadjusted || adjust > BackwardAdjusted {
		return nil, errors.New("未知 K 线复权类型")
	}
	if start.In(Beijing).Format(time.DateOnly) > end.In(Beijing).Format(time.DateOnly) {
		return nil, errors.New("开始日期不能晚于结束日期")
	}
	ctx, done := context.WithTimeout(ctx, ReadTimeout)
	defer done()
	code = instrument.Code
	hk := IsHongKong(code)
	symbol := longbridgeSymbol(instrument)
	fsCtx, fsCancel := context.WithTimeout(ctx, finshareReadTimeout)
	bars, finshareErr := d.finShareSeries(fsCtx, code, period, adjust, start, end)
	fsCancel()
	if finshareErr == nil {
		return bars, nil
	}
	longbridgeErr := errLongbridgeConfig
	if d.HasLongbridge() && symbol != "" && adjust != BackwardAdjusted && ctx.Err() == nil {
		readCtx, cancel := context.WithTimeout(ctx, longbridgeReadTimeout)
		bars, err := d.candles(readCtx, symbol, period, adjust, start, end)
		cancel()
		if err == nil {
			return bars, nil
		}
		longbridgeErr = err
	}
	if hk {
		if adjust == BackwardAdjusted {
			return nil, errors.Join(finshareErr, errors.New("长桥港股 K 线支持不复权和前复权"))
		}
		return nil, errors.Join(finshareErr, longbridgeErr)
	}
	bars, err := d.adataSeries(ctx, code, period, adjust, start, end)
	if err != nil {
		return nil, errors.Join(finshareErr, err)
	}
	return bars, nil
}

func (d Data) candles(ctx context.Context, symbol string, period Period, adjust Adjustment, start, end time.Time) ([]Bar, error) {
	var candlePeriod lbquote.Period
	switch period {
	case Day:
		candlePeriod = lbquote.PeriodDay
	case Week:
		candlePeriod = lbquote.PeriodWeek
	case Month:
		candlePeriod = lbquote.PeriodMonth
	case FiveMinutes:
		candlePeriod = lbquote.PeriodFiveMinute
	default:
		return nil, errors.New("未知行情周期")
	}
	adjustType := lbquote.AdjustTypeNo
	if adjust == ForwardAdjusted {
		adjustType = lbquote.AdjustTypeForward
	}
	start, end = start.In(Beijing), end.In(Beijing)
	rows, err := d.quotes.HistoryCandlesticksByDate(ctx, symbol, candlePeriod, adjustType, &start, &end)
	if err != nil {
		return nil, longbridgeError(err)
	}
	bars := make([]Bar, 0, len(rows))
	for _, row := range rows {
		if row == nil || row.Timestamp <= 0 || row.Open == nil || row.High == nil || row.Low == nil || row.Close == nil ||
			row.Open.Sign() <= 0 || row.High.Sign() <= 0 || row.Low.Sign() <= 0 || row.Close.Sign() <= 0 {
			continue
		}
		volume := float64(row.Volume)
		bar := Bar{
			At: time.Unix(row.Timestamp, 0).In(Beijing), Open: row.Open.InexactFloat64(), High: row.High.InexactFloat64(),
			Low: row.Low.InexactFloat64(), Close: row.Close.InexactFloat64(), Volume: &volume,
		}
		if row.Turnover != nil {
			amount := row.Turnover.InexactFloat64()
			bar.Amount = &amount
		}
		if period == FiveMinutes {
			// Longbridge timestamps a minute candle at its opening time.
			bar.At = bar.At.Add(5 * time.Minute)
		}
		bars = append(bars, bar)
	}
	if len(bars) == 0 {
		return nil, errors.New("长桥未返回有效 K 线")
	}
	slices.SortFunc(bars, func(a, b Bar) int { return a.At.Compare(b.At) })
	return bars, nil
}

func (d Data) HongKongTradingDay(ctx context.Context, date time.Time) (morning, afternoon bool, err error) {
	if !d.HasLongbridge() {
		return false, false, errLongbridgeConfig
	}
	date = date.In(Beijing)
	days, err := d.quotes.TradingDays(ctx, openapi.MarketHK, &date, &date)
	if err != nil {
		return false, false, longbridgeError(err)
	}
	if days == nil {
		return false, false, errors.New("长桥未返回港股交易日历")
	}
	day := date.Format(time.DateOnly)
	for _, half := range days.HalfTradeDay {
		if half.Format(time.DateOnly) == day {
			return true, false, nil
		}
	}
	for _, full := range days.TradeDay {
		if full.Format(time.DateOnly) == day {
			return true, true, nil
		}
	}
	return false, false, nil
}

func (d Data) LatestReport(ctx context.Context, code string) (*Report, error) {
	if !IsHongKong(code) {
		return LatestReport(ctx, code)
	}
	if !d.HasLongbridge() {
		return nil, errLongbridgeConfig
	}
	period := fundamental.FinancialReportPeriodAnnual
	result, err := d.fundamental.FinancialReport(ctx, longbridgeSymbol(StockByCode(code).Instrument()),
		fundamental.FinancialReportKindAll, &period)
	if err != nil {
		return nil, fmt.Errorf("长桥财报读取失败 · %w", err)
	}
	return readLongbridgeReport(result.List)
}

func readLongbridgeReport(raw json.RawMessage) (*Report, error) {
	var statements map[string]struct {
		Indicators []struct {
			Currency string
			Accounts []struct {
				Name, Field string
				Percent     bool
				Values      []struct {
					Period, Value string
					Year          int
				}
			}
		}
	}
	if err := json.Unmarshal(raw, &statements); err != nil {
		return nil, errors.New("无法读取长桥财报格式")
	}
	report := &Report{}
	for _, statementKind := range []struct{ key, title string }{
		{"IS", "利润表"}, {"BS", "资产负债表"}, {"CF", "现金流量表"},
	} {
		statement := ReportStatement{Title: statementKind.title}
		for _, group := range statements[statementKind.key].Indicators {
			var latestYear int
			for _, account := range group.Accounts {
				for _, value := range account.Values {
					latestYear = max(latestYear, value.Year)
				}
			}
			for _, account := range group.Accounts {
				for _, entry := range account.Values {
					value, err := strconv.ParseFloat(entry.Value, 64)
					if entry.Year != latestYear || err != nil || math.IsNaN(value) || math.IsInf(value, 0) {
						continue
					}
					unit := CurrencyUnit(group.Currency)
					if account.Percent {
						unit = "%"
					}
					name := account.Name
					if name == "" {
						name = account.Field
					}
					if name != "" {
						statement.Metrics = append(statement.Metrics, ReportMetric{Name: name, Value: value, Unit: unit})
						if statement.Title == statementKind.title && entry.Period != "" {
							statement.Title += " · " + entry.Period
						}
					}
					break
				}
			}
		}
		if len(statement.Metrics) > 0 {
			report.Statements = append(report.Statements, statement)
		}
	}
	if len(report.Statements) == 0 {
		return nil, nil
	}
	return report, nil
}
