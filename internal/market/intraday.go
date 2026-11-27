package market

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

type InstrumentKind string

const (
	StockKind InstrumentKind = "stock"
	ETFKind   InstrumentKind = "etf"

	// PriceScale is the number of price units in one unit of the quote currency.
	PriceScale    = 10_000
	PriceDecimals = 4
)

var Beijing = time.FixedZone("Asia/Shanghai", 8*60*60)

func SessionBounds(code string) [2][2]int {
	if IsHongKong(code) {
		return [2][2]int{{570, 720}, {780, 960}}
	}
	return [2][2]int{{570, 690}, {780, 900}}
}

// TradingSessionFor returns 0 or 1 for the morning or afternoon trading hours.
// The caller checks the exchange calendar separately.
func TradingSessionFor(code string, at time.Time) int {
	at = at.In(Beijing)
	minute := at.Hour()*60 + at.Minute()
	for session, bounds := range SessionBounds(code) {
		if bounds[0] <= minute && minute <= bounds[1] {
			return session
		}
	}
	return -1
}

type Instrument struct {
	Kind InstrumentKind `json:"kind"`
	Code string         `json:"code"`
	// Currency is stored on Hong Kong positions because the exchange has several counters.
	Currency string `json:"currency,omitempty"`
}

func IsHongKong(code string) bool { return strings.HasSuffix(code, ".HK") }

func (s Instrument) Validate() error {
	if s.Kind != StockKind && s.Kind != ETFKind {
		return errors.New("请选择股票或场内 ETF")
	}
	if IsHongKong(s.Code) {
		if StockByCode(s.Code).Code != s.Code {
			return errors.New("请输入有效港股代码")
		}
		return nil
	}
	if len(s.Code) != 6 || !numericCode(s.Code) || s.Currency != "" {
		return errors.New("请输入六位 A 股代码或港股代码（如 00700.HK）")
	}
	return nil
}

func numericCode(code string) bool {
	for _, digit := range code {
		if digit < '0' || digit > '9' {
			return false
		}
	}
	return true
}

func (s Instrument) CurrencyCode() string {
	if IsHongKong(s.Code) {
		return s.Currency
	}
	return "CNY"
}

func CurrencyUnit(currency string) string {
	switch currency {
	case "CNY":
		return "元"
	case "HKD":
		return "港元"
	case "USD":
		return "美元"
	default:
		return currency
	}
}

func ValidCurrency(currency string) bool {
	if len(currency) != 3 {
		return false
	}
	for _, char := range currency {
		if char < 'A' || char > 'Z' {
			return false
		}
	}
	return true
}

type MinuteQuote struct {
	At            time.Time `json:"at"`
	Price         int64     `json:"price"`
	Average       int64     `json:"average"`
	Open          int64     `json:"open,omitempty"`
	PreviousClose int64     `json:"previous_close,omitempty"`
}

type OrderLevel struct {
	Price  int64   `json:"price"`
	Volume float64 `json:"volume"` // Shares (1 lot = 100 shares on A-shares/ETFs).
}

type OrderBook struct {
	Buy  [5]OrderLevel `json:"buy"`
	Sell [5]OrderLevel `json:"sell"`
	At   time.Time     `json:"at,omitempty"`
}

func (b *OrderBook) Valid() bool {
	if b == nil {
		return false
	}
	for _, lv := range b.Buy {
		if lv.Price > 0 {
			return true
		}
	}
	for _, lv := range b.Sell {
		if lv.Price > 0 {
			return true
		}
	}
	return false
}

type QuoteMeta struct {
	Turnover       *float64 `json:"turnover,omitempty"`
	VolumeRatio    *float64 `json:"volume_ratio,omitempty"`
	PE             *float64 `json:"pe,omitempty"`
	PB             *float64 `json:"pb,omitempty"`
	TotalMarketCap *float64 `json:"total_market_cap,omitempty"`
	FloatMarketCap *float64 `json:"float_market_cap,omitempty"`
	PremiumRate    *float64 `json:"premium_rate,omitempty"`
	OrderBook      *OrderBook `json:"-"`
}

type HistoryIntradayPoint struct {
	At      time.Time `json:"at"`
	Price   int64     `json:"price"`
	Average int64     `json:"average"`
	Volume  float64   `json:"volume"`
	Amount  float64   `json:"amount"`
}

type HistoryIntraday struct {
	Date          string                 `json:"date"`
	PreviousClose int64                  `json:"previous_close"`
	Points        []HistoryIntradayPoint `json:"points"`
	HasAverage    bool                   `json:"has_average"`
}

type Quote struct {
	PreviousClose int64         `json:"previous_close"`
	Open          int64         `json:"open"` // Opening price for the latest quote's session, or zero if unavailable.
	High          int64         `json:"high,omitempty"`
	Low           int64         `json:"low,omitempty"`
	Volume        *float64      `json:"volume,omitempty"`
	Amount        *float64      `json:"amount,omitempty"`
	OrderBook     *OrderBook    `json:"-"`
	Minutes       []MinuteQuote `json:"minutes"`
	Last          MinuteQuote   `json:"-"`
	Source        string        `json:"-"`
	Currency      string        `json:"-"` // Trading currency returned by the Hong Kong quote provider.
	MinuteError   error         `json:"-"`
}

var ErrQuoteCurrency = errors.New("港股报价币种与记录不一致或暂不可用")

func (q Quote) MatchesCurrency(instrument Instrument) bool {
	return instrument.Currency == "" || q.Currency == instrument.Currency
}

func (q Quote) validateSnapshot() error {
	if q.Last.Price <= 0 || q.Last.At.IsZero() {
		return fmt.Errorf("%s未返回有效报价", q.Source)
	}
	return nil
}

func (q Quote) Latest() MinuteQuote {
	if q.Last.Price > 0 || len(q.Minutes) == 0 {
		return q.Last
	}
	return q.Minutes[len(q.Minutes)-1]
}

// OpeningPriceOn returns the opening price on the given date in Beijing, or zero if unavailable.
func (q Quote) OpeningPriceOn(day time.Time) int64 {
	if q.Open <= 0 || day.IsZero() || q.Latest().At.In(Beijing).Format(time.DateOnly) != day.In(Beijing).Format(time.DateOnly) {
		return 0
	}
	return q.Open
}

const FinShareSource = "FinShare"

func (d Data) Intraday(ctx context.Context, instrument Instrument) (Quote, error) {
	return d.readQuote(ctx, instrument, true)
}

func (d Data) IntradayWithOpen(ctx context.Context, instrument Instrument) (Quote, error) {
	return d.quoteWithOpen(ctx, instrument, true)
}

func (d Data) LatestQuote(ctx context.Context, instrument Instrument) (Quote, error) {
	return d.readQuote(ctx, instrument, false)
}

func (d Data) AlertQuote(ctx context.Context, instrument Instrument) (Quote, error) {
	return d.LatestQuote(ctx, instrument)
}

func (d Data) LatestQuoteWithOpen(ctx context.Context, instrument Instrument) (Quote, error) {
	return d.quoteWithOpen(ctx, instrument, false)
}

func (d Data) quoteWithOpen(ctx context.Context, instrument Instrument, withMinutes bool) (Quote, error) {
	ctx, cancel := context.WithTimeout(ctx, ReadTimeout)
	defer cancel()
	quote, err := d.readQuote(ctx, instrument, withMinutes)
	if err != nil || quote.Open > 0 {
		return quote, err
	}
	at := quote.Latest().At
	if at.In(Beijing).Format(time.DateOnly) == time.Now().In(Beijing).Format(time.DateOnly) {
		// A failed supplemental request still leaves the latest quote usable.
		readCtx, done := context.WithTimeout(ctx, publicReadTimeout)
		defer done()
		if open, err := d.OpeningPrice(readCtx, instrument, at); err == nil {
			quote.Open = open
		}
	}
	return quote, nil
}

// OpeningPrice reads the unadjusted opening price on the given Beijing trade date.
func (d Data) OpeningPrice(ctx context.Context, instrument Instrument, day time.Time) (int64, error) {
	if err := instrument.Validate(); err != nil {
		return 0, err
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	bars, err := d.Series(ctx, instrument.Code, Day, Unadjusted, day, day)
	if err != nil {
		return 0, err
	}
	date := day.In(Beijing).Format(time.DateOnly)
	for _, bar := range bars {
		if bar.At.In(Beijing).Format(time.DateOnly) == date {
			if open := priceUnits(strconv.FormatFloat(bar.Open, 'f', PriceDecimals, 64)); open > 0 {
				return open, nil
			}
		}
	}
	return 0, errors.New("当日开盘价不可用")
}

func (d Data) readQuote(ctx context.Context, instrument Instrument, withMinutes bool) (Quote, error) {
	if err := instrument.Validate(); err != nil {
		return Quote{}, err
	}
	stock := SecurityByCode(instrument.Code)
	if stock.Code == "" {
		return Quote{}, errSecurityNotFound
	}
	stock, quote, err := d.publicSnapshot(ctx, stock)
	if err != nil {
		return Quote{}, err
	}
	if !quote.MatchesCurrency(instrument) {
		return Quote{}, ErrQuoteCurrency
	}
	if err := quote.validateSnapshot(); err != nil {
		return Quote{}, err
	}
	if withMinutes {
		quote.Minutes, quote.MinuteError = d.tencentMinutes(ctx, stock, quote.Last.At)
	}
	return quote, nil
}
