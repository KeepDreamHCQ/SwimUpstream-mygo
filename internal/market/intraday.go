package market

import (
	"context"
	"errors"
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
	At      time.Time `json:"at"`
	Price   int64     `json:"price"`
	Average int64     `json:"average"`
	Open    int64     `json:"open,omitempty"`
}

type Quote struct {
	PreviousClose int64         `json:"previous_close"`
	Open          int64         `json:"open"` // Opening price for the latest quote's session, or zero if unavailable.
	High          int64         `json:"high,omitempty"`
	Low           int64         `json:"low,omitempty"`
	Volume        *float64      `json:"volume,omitempty"`
	Amount        *float64      `json:"amount,omitempty"`
	Minutes       []MinuteQuote `json:"minutes"`
	Last          MinuteQuote   `json:"-"`
	Source        string        `json:"-"`
	MinuteError   error         `json:"-"`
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

func (d Data) finShareQuote(ctx context.Context, instrument Instrument, withMinutes bool) (Quote, error) {
	minutesFlag := "0"
	if withMinutes {
		minutesFlag = "1"
	}
	var payload struct {
		Quote
		Last        MinuteQuote `json:"last"`
		MinuteError string      `json:"minute_error"`
	}
	if err := d.runBridge(ctx, &payload, "finshare-quote", string(instrument.Kind), instrument.Code, minutesFlag); err != nil {
		return Quote{}, err
	}
	quote := payload.Quote
	quote.Last = payload.Last
	if payload.MinuteError != "" {
		quote.MinuteError = errors.New(payload.MinuteError)
	}
	if quote.Latest().Price <= 0 || quote.Latest().At.IsZero() {
		return Quote{}, errors.New("FinShare 未返回有效报价")
	}
	quote.Source = FinShareSource
	return quote, nil
}

func (d Data) adataIntraday(ctx context.Context, instrument Instrument) (Quote, error) {
	var quote Quote
	if err := d.runBridge(ctx, &quote, "intraday", string(instrument.Kind), instrument.Code); err != nil {
		return Quote{}, err
	}
	if len(quote.Minutes) == 0 {
		return Quote{}, errors.New("AData 未返回分时行情")
	}
	quote.Source = "AData"
	return quote, nil
}
