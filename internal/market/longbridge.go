package market

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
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
	"swimupstream/internal/localfile"
)

const LongbridgeSource = "长桥"
const finshareReadTimeout = 8 * time.Second
const longbridgeReadTimeout = 7 * time.Second

var errLongbridgeConfig = errors.New("请先配置长桥 OpenAPI 行情权限")

// Data reads public market quotes and uses the configured channels for historical and analysis data.
type Data struct {
	quotes      *lbquote.QuoteContext
	httpClient  *http.Client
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
	dir, err := localfile.ConfigDir()
	if err != nil {
		return Data{}, fmt.Errorf("无法定位长桥配置目录 · %w", err)
	}
	path := filepath.Join(dir, "longbridge.toml")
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
	reports, err := fundamental.NewFromCfg(cfg)
	if err != nil {
		return Data{}, errors.New("无法初始化长桥基本面")
	}
	return Data{quotes: quotes, fundamental: reports}, nil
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

func (d Data) Series(ctx context.Context, code string, period Period, adjust Adjustment, start, end time.Time) ([]Bar, error) {
	instrument := Instrument{Kind: StockKind, Code: code}
	security := SecurityByCode(code)
	if security.Code != "" {
		instrument = security.Instrument()
	}
	if err := instrument.Validate(); err != nil {
		return nil, err
	}
	if period != Day && period != Week && period != Month && period != OneMinute && period != FiveMinutes {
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
	if period == OneMinute && security.Code != "" {
		bars, emErr := d.eastmoneyMinuteSeries(ctx, security, start, end)
		if emErr == nil {
			return bars, nil
		}
		if symbol := longbridgeSymbol(instrument); d.HasLongbridge() && symbol != "" && ctx.Err() == nil {
			readCtx, cancel := context.WithTimeout(ctx, longbridgeReadTimeout)
			lbBars, lbErr := d.candles(readCtx, symbol, period, adjust, start, end)
			cancel()
			if lbErr == nil {
				return lbBars, nil
			}
			return nil, errors.Join(emErr, lbErr)
		}
		return nil, emErr
	}
	var tencentErr error
	if period != FiveMinutes && security.Code != "" {
		readCtx, cancel := context.WithTimeout(ctx, tencentHistoryTimeout)
		bars, err := d.tencentSeries(readCtx, security, period, adjust, start, end)
		cancel()
		if err == nil {
			return bars, nil
		}
		tencentErr = err
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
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
			return nil, errors.Join(tencentErr, finshareErr, errors.New("长桥港股 K 线支持不复权和前复权"))
		}
		return nil, errors.Join(tencentErr, finshareErr, longbridgeErr)
	}
	bars, err := d.adataSeries(ctx, code, period, adjust, start, end)
	if err != nil {
		return nil, errors.Join(tencentErr, finshareErr, err)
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
	case OneMinute:
		candlePeriod = lbquote.PeriodOneMinute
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
		} else if period == OneMinute {
			bar.At = bar.At.Add(time.Minute)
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
