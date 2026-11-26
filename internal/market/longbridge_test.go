package market

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/longbridge/openapi-go/config"
)

type marketTransport func(*http.Request) (*http.Response, error)

func (f marketTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestLongbridgeHongKongQuoteAndHistory(t *testing.T) {
	now := time.Date(2026, 11, 24, 15, 35, 0, 0, Beijing)
	cfg, err := config.New(config.WithConfigKey("test-key", "test-secret", "test-token"))
	if err != nil {
		t.Fatal(err)
	}
	cfg.HttpURL = "https://market.example"
	failMinutes := false
	cfg.Client = &http.Client{Transport: marketTransport(func(req *http.Request) (*http.Response, error) {
		var body []byte
		if req.Body != nil {
			var err error
			body, err = io.ReadAll(req.Body)
			if err != nil {
				return nil, err
			}
		}
		var data string
		switch req.URL.Path {
		case "/v1/quote/ai/screener/search":
			if !strings.Contains(string(body), `"market":"HK"`) {
				t.Fatalf("unexpected catalog request: %s", body)
			}
			data = `{"total":1,"items":[{"symbol":"700.HK","name":"腾讯控股"}]}`
		case "/v1/quote/financial-reports":
			if req.URL.Query().Get("symbol") != "700.HK" {
				t.Fatalf("unexpected report request: %s", req.URL)
			}
			data = `{"list":{"IS":{"indicators":[{"currency":"CNY","accounts":[{"name":"营业收入","values":[{"year":2024,"period":"FY2024","value":"2"},{"year":2025,"period":"FY2025","value":"3"}]}]}]}}}`
		case "/quote/markets/trading-days":
			data = `{"trade_day":["20261124"],"half_trade_day":["20261124"]}`
		default:
			if !strings.Contains(string(body), `"700.HK"`) {
				t.Fatalf("expected the Longbridge symbol in %s, got %s", req.URL.Path, body)
			}
			switch req.URL.Path {
			case "/quote/static-info":
				data = `{"secu_static_info":[{"symbol":"700.HK","name_cn":"腾讯控股","currency":"HKD"}]}`
			case "/quote/quotes":
				data = fmt.Sprintf(`{"secu_quote":[{"symbol":"00700.HK","last_done":"432.125","prev_close":"430.000","open":"430.15","high":"435.50","low":"429.80","volume":"200","turnover":"86200","timestamp":"%d"}]}`, now.Unix())
			case "/quote/intraday":
				if failMinutes {
					data = `{}`
				} else {
					data = fmt.Sprintf(`{"lines":[{"price":"431.8","avg_price":"431.7","timestamp":"%d"}]}`, now.Add(-time.Minute).Unix())
				}
			case "/quote/history-candlesticks":
				data = fmt.Sprintf(`{"candlesticks":[{"open":"430.1","high":"432.2","low":"430.0","close":"431.8","volume":"200","turnover":"86200","timestamp":"%d"}]}`, now.Unix())
			default:
				t.Fatalf("unexpected Longbridge request %s", req.URL.Path)
			}
		}
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}},
			Body: io.NopCloser(strings.NewReader(`{"code":0,"data":` + data + "}"))}, nil
	})}
	feed, err := newData(cfg)
	if err != nil {
		t.Fatal(err)
	}
	feed.bridge = func(context.Context, any, ...string) error {
		return errors.New("finshare unavailable")
	}
	stock, err := feed.HongKongStock(t.Context(), "00700")
	if err != nil || stock.Code != "00700.HK" || stock.Name != "腾讯控股" || stock.Currency != "HKD" {
		t.Fatalf("Hong Kong reference data: %+v, %v", stock, err)
	}
	stocks, err := feed.HongKongStocks(t.Context())
	if err != nil || len(stocks) != 1 || stocks[0].Code != stock.Code || stocks[0].Name != stock.Name {
		t.Fatalf("Hong Kong catalog: %+v, %v", stocks, err)
	}
	latest, err := feed.LatestQuoteWithOpen(t.Context(), stock.Instrument())
	if err != nil || latest.Open != 4_301_500 || latest.High != 4_355_000 || latest.Low != 4_298_000 ||
		latest.Volume == nil || *latest.Volume != 200 || latest.Amount == nil || *latest.Amount != 86200 ||
		latest.Latest().Price != 4_321_250 {
		t.Fatalf("Hong Kong latest quote and day range: %+v, %v", latest, err)
	}
	value, err := feed.Intraday(t.Context(), stock.Instrument())
	if err != nil || value.Latest().Price != 4_321_250 || value.PreviousClose != 4_300_000 ||
		!value.Latest().At.Equal(now) || len(value.Minutes) != 1 || value.Minutes[0].Average != 4_317_000 {
		t.Fatalf("Hong Kong quote: %+v, %v", value, err)
	}
	failMinutes = true
	value, err = feed.Intraday(t.Context(), stock.Instrument())
	if err != nil || value.MinuteError == nil || value.Latest().Price != 4_321_250 {
		t.Fatalf("a missing chart should preserve the current quote: %+v, %v", value, err)
	}
	bars, err := feed.Series(t.Context(), stock.Code, FiveMinutes, Unadjusted, now, now)
	if err != nil || len(bars) != 1 || !bars[0].At.Equal(now.Add(5*time.Minute)) || bars[0].Close != 431.8 {
		t.Fatalf("Hong Kong candles: %+v, %v", bars, err)
	}
	morning, afternoon, err := feed.HongKongTradingDay(t.Context(), now)
	if err != nil || !morning || afternoon {
		t.Fatalf("Hong Kong half day: %v, %v, %v", morning, afternoon, err)
	}
	report, err := feed.LatestReport(t.Context(), stock.Code)
	if err != nil || report == nil || len(report.Statements) != 1 || len(report.Statements[0].Metrics) != 1 {
		t.Fatalf("Hong Kong report: %+v, %v", report, err)
	}
	metric := report.Statements[0].Metrics[0]
	if metric.Value != 3 || metric.Unit != "元" {
		t.Fatalf("expected the latest report's own reporting currency: %+v", metric)
	}
	encoded, err := json.Marshal(report)
	if err != nil {
		t.Fatal(err)
	}
	var decoded Report
	if err := json.Unmarshal(encoded, &decoded); err != nil || !reflect.DeepEqual(*report, decoded) {
		t.Fatalf("Hong Kong report round-trip failed: got %+v, err=%v", decoded, err)
	}
}

func TestHongKongWatchRejectsDelayedQuote(t *testing.T) {
	list, err := OpenWatch(filepath.Join(t.TempDir(), "watch.json"))
	if err != nil {
		t.Fatal(err)
	}
	defer list.Close()
	stock := StockByCode("700.hk")
	stock.Currency = "HKD"
	entry := WatchEntry{Stock: stock, Favorite: true, Rules: [2]PriceAlert{{Target: 41}}}
	if err := list.Update(entry); err != nil {
		t.Fatal(err)
	}
	entry = list.Entry("00700.HK")
	now := time.Date(2026, 11, 24, 15, 38, 0, 0, Beijing)
	if hits := entry.ApplyQuote(now, Quote{Last: MinuteQuote{At: now.Add(-15 * time.Minute), Price: 45}}); len(hits) != 0 {
		t.Fatalf("delayed quote triggered: %v", hits)
	}
	if hits := entry.ApplyQuote(now, Quote{Last: MinuteQuote{At: now.Add(-time.Second), Price: 45}}); len(hits) != 1 {
		t.Fatalf("fresh afternoon Hong Kong quote did not trigger: %v", hits)
	}
}
