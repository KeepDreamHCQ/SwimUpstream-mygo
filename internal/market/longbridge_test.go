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

func TestLongbridgeHongKongHistoryCalendarAndReport(t *testing.T) {
	now := time.Date(2026, 11, 24, 15, 35, 0, 0, Beijing)
	cfg, err := config.New(config.WithConfigKey("test-key", "test-secret", "test-token"))
	if err != nil {
		t.Fatal(err)
	}
	cfg.HttpURL = "https://market.example"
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
			if req.URL.Path != "/quote/history-candlesticks" {
				t.Fatalf("unexpected Longbridge request %s", req.URL.Path)
			}
			data = fmt.Sprintf(`{"candlesticks":[{"open":"430.1","high":"432.2","low":"430.0","close":"431.8","volume":"200","turnover":"86200","timestamp":"%d"}]}`, now.Unix())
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
	feed.httpClient = &http.Client{Transport: marketTransport(func(req *http.Request) (*http.Response, error) {
		t.Fatalf("Tencent five-minute history should not be requested: %s", req.URL)
		return nil, nil
	})}
	stock := StockByCode("00700")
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
