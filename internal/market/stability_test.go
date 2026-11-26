package market

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/longbridge/openapi-go/config"
)

func stabilityFeed(t *testing.T, transport marketTransport) Data {
	t.Helper()
	cfg, err := config.New(config.WithConfigKey("test-key", "test-secret", "test-token"))
	if err != nil {
		t.Fatal(err)
	}
	cfg.HttpURL = "https://market.example"
	cfg.Client = &http.Client{Transport: transport}
	data, err := newData(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func stabilityResponse(data string) *http.Response {
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": {"application/json"}},
		Body:       io.NopCloser(strings.NewReader(`{"code":0,"data":` + data + `}`)),
	}
}

func TestSeriesPrefersFinShareAndFallsBack(t *testing.T) {
	day := time.Date(2026, 1, 5, 0, 0, 0, 0, Beijing)
	var lbCalls int
	lbFail := false
	d := stabilityFeed(t, func(req *http.Request) (*http.Response, error) {
		lbCalls++
		if deadline, ok := req.Context().Deadline(); !ok || time.Until(deadline) > longbridgeReadTimeout {
			t.Errorf("Longbridge did not receive its shorter deadline: %v", deadline)
		}
		if lbFail {
			return nil, context.DeadlineExceeded
		}
		body, _ := io.ReadAll(req.Body)
		if strings.Contains(string(body), `"700.HK"`) {
			return stabilityResponse(fmt.Sprintf(`{"candlesticks":[{"open":"490","high":"505","low":"488","close":"495","timestamp":"%d"}]}`, day.Unix())), nil
		}
		if strings.Contains(string(body), `"510300.SH"`) {
			return stabilityResponse(fmt.Sprintf(`{"candlesticks":[{"open":"4","high":"5","low":"3","close":"4","timestamp":"%d"}]}`, day.Unix())), nil
		}
		return nil, context.DeadlineExceeded
	})

	fsFail := false
	var bridgeCalls [][]string
	d.bridge = func(ctx context.Context, result any, args ...string) error {
		bridgeCalls = append(bridgeCalls, slices.Clone(args))
		switch args[0] {
		case "finshare-series":
			if deadline, ok := ctx.Deadline(); !ok || time.Until(deadline) > finshareReadTimeout {
				t.Errorf("FinShare did not receive its shorter deadline: %v", deadline)
			}
			if fsFail {
				return errors.New("finshare unavailable")
			}
			*result.(*[]Bar) = []Bar{{At: day, Open: 500, High: 501, Low: 499, Close: 500}}
			return nil
		case "series":
			if deadline, ok := ctx.Deadline(); !ok || time.Until(deadline) > ReadTimeout {
				t.Errorf("AData fallback did not inherit total deadline: %v", deadline)
			}
			*result.(*[]Bar) = []Bar{{At: day, Open: 4.1, High: 4.2, Low: 4.0, Close: 4.15}}
			return nil
		default:
			t.Fatalf("unexpected bridge query: %v", args)
			return nil
		}
	}

	// FinShare succeeds first for HK and mainland ETF without touching Longbridge.
	bars, err := d.Series(t.Context(), "00700.HK", Day, ForwardAdjusted, day, day)
	if err != nil || len(bars) != 1 || bars[0].Close != 500 || lbCalls != 0 {
		t.Fatalf("HK series should use FinShare first: %v, %v, lbCalls=%d", bars, err, lbCalls)
	}
	if !slices.Equal(bridgeCalls[0], []string{"finshare-series", "00700.HK", "2026-01-05", "2026-01-05", "1", "1"}) {
		t.Fatalf("unexpected FinShare series args: %v", bridgeCalls[0])
	}
	bars, err = d.Series(t.Context(), "510300.SH", Week, ForwardAdjusted, day, day)
	if err != nil || len(bars) != 1 || bars[0].Close != 500 || lbCalls != 0 {
		t.Fatalf("ETF series should use FinShare first: %v, %v, lbCalls=%d", bars, err, lbCalls)
	}

	// When FinShare fails, HK and ETF fall back to Longbridge.
	fsFail = true
	bars, err = d.Series(t.Context(), "00700.HK", Day, ForwardAdjusted, day, day)
	if err != nil || len(bars) != 1 || bars[0].Close != 495 || lbCalls != 1 {
		t.Fatalf("HK fallback to Longbridge failed: %v, %v, lbCalls=%d", bars, err, lbCalls)
	}
	bars, err = d.Series(t.Context(), "510300.SH", Day, ForwardAdjusted, day, day)
	if err != nil || len(bars) != 1 || bars[0].Close != 4 || lbCalls != 2 {
		t.Fatalf("ETF fallback to Longbridge failed: %v, %v, lbCalls=%d", bars, err, lbCalls)
	}

	// When both FinShare and Longbridge fail, mainland falls back to AData while HK errors.
	lbFail = true
	bars, err = d.Series(t.Context(), "510300.SH", Day, ForwardAdjusted, day, day)
	if err != nil || len(bars) != 1 || bars[0].Close != 4.15 {
		t.Fatalf("ETF fallback to AData failed: %v, %v", bars, err)
	}
	if bars, err := d.Series(t.Context(), "00700.HK", Day, ForwardAdjusted, day, day); len(bars) != 0 || err == nil || !strings.Contains(err.Error(), "finshare unavailable") {
		t.Fatalf("HK with both providers failed: %v, %v", bars, err)
	}
	// Backward-adjusted HK skips Longbridge and surfaces both FinShare and unsupported Longbridge errors.
	if _, err := d.Series(t.Context(), "00700.HK", Day, BackwardAdjusted, day, day); err == nil || !strings.Contains(err.Error(), "不复权和前复权") {
		t.Fatalf("HK backward-adjusted error: %v", err)
	}
}

func TestQuotePrefersFinShareAndFallsBackForMinutesAndAlerts(t *testing.T) {
	now := time.Date(2026, 11, 25, 13, 44, 0, 0, Beijing)
	old := now.Add(-3 * time.Minute)
	fresh := now.Add(-time.Minute)

	lbAt := fresh
	lbMinutes := []MinuteQuote{{At: fresh, Price: 13_995_000}}
	lbFail := false
	d := stabilityFeed(t, func(req *http.Request) (*http.Response, error) {
		if lbFail {
			return nil, context.DeadlineExceeded
		}
		switch req.URL.Path {
		case "/quote/quotes":
			return stabilityResponse(fmt.Sprintf(`{"secu_quote":[{"symbol":"600519.SH","last_done":"1401","open":"1390","timestamp":"%d"}]}`, lbAt.Unix())), nil
		case "/quote/intraday":
			if len(lbMinutes) == 0 {
				return stabilityResponse(`{}`), nil
			}
			return stabilityResponse(fmt.Sprintf(`{"lines":[{"price":"1399.5","avg_price":"1398","timestamp":"%d"}]}`, lbMinutes[0].At.Unix())), nil
		default:
			return nil, fmt.Errorf("unexpected quote request %s", req.URL.Path)
		}
	})

	fsFail := false
	fsAt := fresh
	fsMinuteErr := ""
	adataAt := fresh
	d.bridge = func(_ context.Context, result any, args ...string) error {
		switch args[0] {
		case "finshare-quote":
			if fsFail {
				return errors.New("finshare quote unavailable")
			}
			payload := fmt.Sprintf(`{"previous_close":13900000,"open":13950000,"high":14100000,"low":13880000,"last":{"at":"%s","price":14000000},"minutes":[],"minute_error":"%s"}`,
				fsAt.Format(time.RFC3339), fsMinuteErr)
			return json.Unmarshal([]byte(payload), result)
		case "intraday":
			if !slices.Equal(args, []string{"intraday", "stock", "600519"}) {
				t.Fatalf("unexpected AData backup query: %v", args)
			}
			*result.(*Quote) = Quote{Minutes: []MinuteQuote{{At: adataAt, Price: 13_990_000}}}
			return nil
		default:
			t.Fatalf("unexpected bridge query: %v", args)
			return nil
		}
	}

	instrument := StockByCode("600519").Instrument()
	// FinShare snapshot succeeds, missing minutes are backfilled from same-day Longbridge minutes.
	fsMinuteErr = "FinShare 未返回有效分时"
	quote, err := d.Intraday(t.Context(), instrument)
	if err != nil || quote.Source != FinShareSource || quote.Latest().Price != 14_000_000 || len(quote.Minutes) != 1 || quote.MinuteError != nil {
		t.Fatalf("FinShare snapshot with Longbridge backup minutes: %+v, %v", quote, err)
	}

	// If Longbridge minutes are empty, mainland backfills minutes from same-day AData while keeping FinShare snapshot.
	lbMinutes = nil
	quote, err = d.Intraday(t.Context(), instrument)
	if err != nil || quote.Source != FinShareSource || len(quote.Minutes) != 1 || quote.Minutes[0].Price != 13_990_000 || quote.MinuteError != nil {
		t.Fatalf("FinShare snapshot with AData backup minutes: %+v, %v", quote, err)
	}

	// Other day's backup minutes must not replace a valid snapshot's missing chart.
	adataAt = now.AddDate(0, 0, -1)
	quote, err = d.Intraday(t.Context(), instrument)
	if err != nil || quote.Source != FinShareSource || len(quote.Minutes) != 0 || quote.MinuteError == nil {
		t.Fatalf("other day's minutes must not attach to FinShare snapshot: %+v, %v", quote, err)
	}

	// AlertQuote switches from stale FinShare quote to fresh Longbridge quote, then AData if Longbridge is also stale.
	clock := func() time.Time { return now }
	fsAt = old
	quote, err = d.alertQuote(t.Context(), instrument, clock)
	if err != nil || quote.Source != LongbridgeSource || !quote.Latest().At.Equal(fresh) {
		t.Fatalf("stale FinShare did not switch to fresh Longbridge for alerts: %+v, %v", quote, err)
	}
	lbAt = old
	adataAt = fresh
	quote, err = d.alertQuote(t.Context(), instrument, clock)
	if err != nil || quote.Source != "AData" || !quote.Latest().At.Equal(fresh) || quote.Open != 13_950_000 {
		t.Fatalf("stale FinShare+Longbridge did not switch to fresh AData with open preserved: %+v, %v", quote, err)
	}
	adataAt = old
	quote, err = d.alertQuote(t.Context(), instrument, clock)
	entry := WatchEntry{Stock: StockByCode("600519"), Rules: [2]PriceAlert{{Target: 10_000_000}}}
	if err != nil || len(entry.ApplyQuote(now, quote)) != 0 {
		t.Fatalf("stale quotes triggered alert: %+v, %v", quote, err)
	}

	// When FinShare fails completely, fallback chain goes Longbridge -> AData.
	fsFail = true
	lbAt = fresh
	quote, err = d.LatestQuote(t.Context(), instrument)
	if err != nil || quote.Source != LongbridgeSource || quote.Latest().Price != 14_010_000 {
		t.Fatalf("FinShare failure did not fall back to Longbridge: %+v, %v", quote, err)
	}
	lbFail = true
	adataAt = fresh
	quote, err = d.LatestQuote(t.Context(), instrument)
	if err != nil || quote.Source != "AData" || quote.Latest().Price != 13_990_000 {
		t.Fatalf("FinShare+Longbridge failure did not fall back to AData: %+v, %v", quote, err)
	}
}

func TestIntradayWithOpenUsesSameDayFallback(t *testing.T) {
	now := time.Now().In(Beijing)
	instrument := Instrument{Kind: ETFKind, Code: "510300"}
	for _, tc := range []struct {
		name      string
		at        time.Time
		lookupErr error
		wantOpen  int64
		wantCalls int
	}{
		{name: "today", at: now, wantOpen: 40_100, wantCalls: 1},
		{name: "lookup failed", at: now, lookupErr: context.DeadlineExceeded, wantCalls: 1},
		{name: "old quote", at: now.AddDate(0, 0, -1)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			d := Data{bridge: func(_ context.Context, result any, args ...string) error {
				switch {
				case args[0] == "finshare-quote":
					return errors.New("finshare unavailable")
				case slices.Equal(args, []string{"intraday", "etf", "510300"}):
					*result.(*Quote) = Quote{Minutes: []MinuteQuote{{At: tc.at, Price: 40_500}}}
				case slices.Equal(args, []string{"opening-price", "etf", "510300", now.Format(time.DateOnly)}):
					calls++
					if tc.lookupErr != nil {
						return tc.lookupErr
					}
					*result.(*int64) = 40_100
				default:
					t.Fatalf("unexpected bridge query: %v", args)
				}
				return nil
			}}
			quote, err := d.IntradayWithOpen(t.Context(), instrument)
			if err != nil || quote.Open != tc.wantOpen || len(quote.Minutes) != 1 || quote.Latest().Price != 40_500 || calls != tc.wantCalls {
				t.Fatalf("intraday with opening price: %+v, %v, opening lookups=%d", quote, err, calls)
			}
		})
	}
}

func TestFinShareBridgeSeriesQuoteAndAnalysis(t *testing.T) {
	python, err := projectPython()
	if err != nil {
		t.Fatal(err)
	}
	script := `
import runpy
import sys
from datetime import date, datetime
from types import ModuleType, SimpleNamespace as NS
import pandas as pd

cfg_mod = ModuleType("finshare.config.settings")
cfg_mod.config = NS(data_source=NS(timeout=30, request_timeout=30, retry_times=3, request_interval=0.1))
sys.modules["finshare.config"] = ModuleType("finshare.config")
sys.modules["finshare.config.settings"] = cfg_mod

models_mod = ModuleType("finshare.models")
models_mod.AdjustmentType = NS(NONE="raw", PREVIOUS="qfq", POST="hfq")
sys.modules["finshare.models"] = models_mod

em_calls = []
em_response = {}
em_rows = []
em_etf_rows = []

class FakeEM:
    def __init__(self):
        self.request_interval = 0.1
    def _make_request(self, url, params=None, headers=None):
        em_calls.append((url, params, headers))
        return em_response.get(url)
    def get_historical_data(self, code, start, end, adjustment):
        self._make_request("hist", {"klt": 101, "code": code, "adj": adjustment})
        return em_rows
    def get_minutely_data(self, code, start, end, freq=5, adjustment=None):
        self._make_request(f"min{freq}", {"code": code, "freq": freq})
        return []
    def get_snapshot_data(self, code):
        self._make_request("snap", {"code": code})
        return None
    def get_money_flow_stock(self, code):
        self._make_request("flow", {"code": code})
        return pd.DataFrame()
    def get_etf_list(self):
        self._make_request("etf_list", {})
        return em_etf_rows

em_mod = ModuleType("finshare.sources.eastmoney_source")
em_mod.EastMoneyDataSource = FakeEM
sys.modules["finshare.sources.eastmoney_source"] = em_mod

sina_text = ""
sina_snap = None
class FakeSina:
    def __init__(self):
        self.request_interval = 0.1
    def _ensure_full_code(self, code):
        return code
    def _make_request(self, url, params=None, headers=None):
        return sina_text
    def get_snapshot_data(self, code):
        assert "." not in self._ensure_full_code(code)
        self._make_request("sina")
        return sina_snap

sina_mod = ModuleType("finshare.sources.sina_source")
sina_mod.SinaDataSource = FakeSina
sys.modules["finshare.sources.sina_source"] = sina_mod

bs_rows = []
class FakeBaoStock:
    def __init__(self):
        self.request_interval = 0.1
    def get_historical_data(self, code, start, end, adjustment):
        return bs_rows

bs_mod = ModuleType("finshare.sources.baostock_source")
bs_mod.BaoStockDataSource = FakeBaoStock
sys.modules["finshare.sources.baostock_source"] = bs_mod

tx_calls = []
tx_rows = []
class FakeTencent:
    def __init__(self):
        self.request_interval = 0.1
    def get_historical_data(self, code, start, end, adjustment):
        tx_calls.append(adjustment)
        return tx_rows

tx_mod = ModuleType("finshare.sources.tencent_source")
tx_mod.TencentDataSource = FakeTencent
sys.modules["finshare.sources.tencent_source"] = tx_mod

bridge = runpy.run_path("bridge.py")

# 1. EastMoney klines: A-share volume x100, HK volume x1, real turnover parts[10], pre_close, weekly klt=102, code mismatch guard.
day = date(2026, 11, 25)
em_response["hist"] = {
    "data": {
        "code": "600519", "market": 1,
        "klines": ["2026-11-25,1458.0,1468.8,1470.85,1447.0,27368,3998759326.0,1.63,0.60,8.80,0.22"],
    }
}
bars = bridge["finshare_series"](NS(code="600519", start=day, end=day, period=2, adjust=1))
assert len(bars) == 1 and bars[0]["volume"] == 2736800.0 and bars[0]["turnover_ratio"] == 0.22 and bars[0]["pre_close"] == 1460.0
assert em_calls[-1][1]["klt"] == 102 and em_calls[-1][2]["Referer"] == "https://quote.eastmoney.com/"

em_response["hist"] = {
    "data": {
        "code": "00700", "market": 116,
        "klines": ["2026-11-25,339.8,339.0,348.0,338.6,16630736,5698835712.0,2.75,-0.76,-2.6,0.18"],
    }
}
hk_bars = bridge["finshare_series"](NS(code="00700.HK", start=day, end=day, period=1, adjust=1))
assert len(hk_bars) == 1 and hk_bars[0]["volume"] == 16630736.0 and hk_bars[0]["pre_close"] == 341.6

# Security mismatch must be rejected.
em_response["hist"] = {"data": {"code": "00941", "market": 116, "klines": ["2026-11-25,80,81,82,79,100,8000,1,1,1,0.1"]}}
try:
    bridge["finshare_series"](NS(code="00700.HK", start=day, end=day, period=1, adjust=1))
except ValueError as err:
    assert "FinShare 未返回有效 K 线" in str(err)
else:
    raise AssertionError("accepted mismatched HK code")

# 2. Daily fallback inside FinShare: EastMoney empty -> BaoStock -> Tencent (only for adjusted, never raw).
em_response["hist"] = None
bs_rows.append(NS(code="600519.SH", trade_date=day, open_price=1458, high_price=1470, low_price=1447, close_price=1468, volume=100, amount=14680000, turnover_rate=0.22))
bars = bridge["finshare_series"](NS(code="600519", start=day, end=day, period=1, adjust=0))
assert len(bars) == 1 and bars[0]["volume"] == 10000.0 and bars[0]["turnover_ratio"] == 0.22

bs_rows.clear()
tx_rows.append(NS(code="600519.SH", trade_date=day, open_price=1458, high_price=1470, low_price=1447, close_price=1468, volume=100, amount=0.0, turnover_rate=None))
try:
    bridge["finshare_series"](NS(code="600519", start=day, end=day, period=1, adjust=0))
except ValueError:
    pass
else:
    raise AssertionError("unadjusted series must not fall back to Tencent")
assert tx_calls == []
bars = bridge["finshare_series"](NS(code="600519", start=day, end=day, period=1, adjust=1))
assert len(bars) == 1 and "amount" not in bars[0] and tx_calls == ["qfq"]

# 3. Quote: HK EastMoney uses f59=3 divisor (339.000, not 3390) + real f86 timestamp + 1-min VWAP.
ts = int(datetime(2026, 11, 25, 14, 31, 59, tzinfo=bridge["BEIJING"]).timestamp())
em_response["snap"] = {"data": {"f57": "00700", "f59": 3, "f43": 339000, "f44": 348000, "f45": 338600, "f46": 339800, "f47": 16647536, "f48": 5704530688.0, "f60": 341600, "f86": ts}}
em_response["min1"] = {"data": {"code": "00700", "market": 116, "preKPrice": 341.6, "klines": [
    "2026-11-25 09:30,339.8,340.0,340.2,339.6,1000,340000.0",
    "2026-11-25 09:31,340.0,338.0,340.0,338.0,1000,338000.0",
]}}
q = bridge["finshare_quote"](NS(kind="stock", code="00700.HK", minutes=1))
assert q["last"]["price"] == 3390000 and q["previous_close"] == 3416000 and q["volume"] == 16647536.0
assert q["last"]["at"] == "2026-11-25T14:31:59+08:00"
assert len(q["minutes"]) == 2 and q["minutes"][1]["average"] == 3390000 and q["minute_error"] == ""

# 4. Quote fallback to Sina: requires real date+time in payload, multiplies volume by 100.
em_response["snap"] = None
sina_snap = NS(last_price=1468.8, prev_close=1460.0, day_open=1458.0, day_high=1470.85, day_low=1447.0, volume=27367.0, amount=3998759326.0)
sina_text = 'var hq_str_sh600519="贵州茅台,' + ",".join(["0"] * 29) + ',2026-11-25,14:31:04,00";'
q = bridge["finshare_quote"](NS(kind="stock", code="600519", minutes=0))
assert q["last"]["price"] == 14688000 and q["last"]["at"] == "2026-11-25T14:31:04+08:00" and q["volume"] == 2736700.0

sina_text = 'var hq_str_sh600519="贵州茅台,' + ",".join(["0"] * 29) + ',,,00";'
try:
    bridge["finshare_quote"](NS(kind="stock", code="600519", minutes=0))
except ValueError:
    pass
else:
    raise AssertionError("accepted Sina snapshot without exchange timestamp")

# 5. Capital flows: maps EastMoney fflow klines into main/sm/mid/lg/max in reverse date order.
em_response["flow"] = {"data": {"code": "600519", "market": 1, "klines": [
    "2026-11-24,-294602960.0,-716281.0,295319248.0,-320184928.0,25581968.0",
    "2026-11-26,1,2,3,4,5",
]}}
fl = bridge["finshare_flows"](NS(code="600519", end=date(2026, 11, 25)))
assert len(fl) == 1 and fl[0]["trade_date"] == "2026-11-24" and fl[0]["main_net_inflow"] == -294602960.0 and fl[0]["max_net_inflow"] == 25581968.0

# 6. ETF list rejects partial page response when total > received.
em_response["etf_list"] = {"data": {"total": 1000}}
em_etf_rows.append({"code": "510300", "name": "沪深300ETF"})
try:
    bridge["finshare_etfs"]()
except ValueError as err:
    assert "未加载完整" in str(err)
else:
    raise AssertionError("accepted truncated ETF list")
em_response["etf_list"] = {"data": {"total": 1}}
assert bridge["finshare_etfs"]() == [{"stock_code": "510300", "short_name": "沪深300ETF"}]

# 7. Opening price and daily export reuse FinShare first.
em_response["snap"] = {"data": {"f57": "600519", "f59": 2, "f43": 146880, "f46": 145800, "f60": 146000, "f86": ts}}
assert bridge["finshare_opening_price"](NS(kind="stock", code="600519", day=date(2026, 11, 25))) == 14580000
em_response["hist"] = {
    "data": {
        "code": "600519", "market": 1,
        "klines": ["2026-11-25,1458.0,1468.8,1470.85,1447.0,27368,3998759326.0,1.63,0.60,8.80,0.22"],
    }
}
import json as _json
daily_rows = _json.loads(bridge["finshare_daily"](NS(code="600519", start=day, end=day)))
assert daily_rows == [{"trade_date": "2026-11-25", "open": 1458.0, "high": 1470.85, "low": 1447.0, "close": 1468.8, "volume": 2736800, "amount": 3998759326.0}]

# 8. Billboard and financial report use FinShare clients and fall back for missing seats.
class FakeFeatureClient:
    def __init__(self):
        self.request_interval = 0.5
        self.failed = False
    def get_lhb(self, start, end):
        return pd.DataFrame([dict(fs_code="000010.SZ", reason="日跌幅偏离值达7%", buy_amount=4.3e6, sell_amount=1.03e7, net_buy_amount=-6.0e6)])
    def get_lhb_detail(self, code, ymd):
        return pd.DataFrame()

feat_mod = ModuleType("finshare.stock.feature.client")
feat_mod.FeatureClient = FakeFeatureClient
sys.modules["finshare.stock"] = ModuleType("finshare.stock")
sys.modules["finshare.stock.feature"] = ModuleType("finshare.stock.feature")
sys.modules["finshare.stock.feature.client"] = feat_mod

adata_seat_calls = []
def fake_load_adata():
    def get_a_list_info(code, report_date=None):
        adata_seat_calls.append((code, report_date))
        return pd.DataFrame([dict(reason="日跌幅偏离值达7%", operate_code="1", operate_name="机构专用", a_buy_amount=2e6, a_sell_amount=1e6, a_net_amount=1e6)])
    return NS(sentiment=NS(hot=NS(get_a_list_info=get_a_list_info)))

bb = bridge["finshare_billboard"](NS(code="000010", date=date(2026, 11, 24)), fake_load_adata)
assert bb["published"] and len(bb["records"]) == 1 and bb["records"][0]["reason"] == "日跌幅偏离值达7%"
assert len(bb["seats"]) == 1 and bb["seats"][0]["operate_name"] == "机构专用" and adata_seat_calls == [("000010", "2026-11-24")]

class FakeFinancialClient:
    def __init__(self):
        self.request_interval = 0.5
        self.last_response = None
        self.failed = False
    def get_financial_indicator(self, code):
        self.last_response = {"result": {"data": [
            {"REPORT_DATE": "2026-06-30 00:00:00", "NOTICE_DATE": "2026-08-15 00:00:00", "EPSJB": 30.0, "BPS": 200.0, "TOTALOPERATEREVE": 8e10, "PARENTNETPROFIT": 4e10, "ROEJQ": 16.0},
            {"REPORT_DATE": "2026-09-30 00:00:00", "NOTICE_DATE": "2026-10-31 00:00:00", "EPSJB": 51.53, "BPS": 216.95, "TOTALOPERATEREVE": 1.33e11, "PARENTNETPROFIT": 6.45e10, "ROEJQ": 24.47},
        ]}}
        return pd.DataFrame()

fin_mod = ModuleType("finshare.stock.financial.client")
fin_mod.FinancialClient = FakeFinancialClient
sys.modules["finshare.stock.financial"] = ModuleType("finshare.stock.financial")
sys.modules["finshare.stock.financial.client"] = fin_mod

rep = bridge["finshare_report"](NS(code="600519"))
assert rep["report_date"] == "2026-09-30" and rep["notice_date"] == "2026-10-31" and rep["basic_eps"] == 51.53 and rep["net_asset_ps"] == 216.95 and rep["total_rev"] == 1.33e11 and rep["net_profit_attr_sh"] == 6.45e10 and rep["roe_wtd"] == 24.47
`
	if out, err := exec.CommandContext(t.Context(), python, "-I", "-B", "-c", script).CombinedOutput(); err != nil {
		t.Fatalf("FinShare bridge tests failed: %v\n%s", err, out)
	}
}

func TestStockCatalogKeepsCachedAndBundledEntries(t *testing.T) {
	path := filepath.Join(t.TempDir(), "stock-catalog.json")
	bank := Stock{Code: "000001", Name: "平安银行", Exchange: "SZ", Listed: "1991-04-03"}
	old := Stock{Code: "920001", Name: "上次股票", Exchange: "BJ"}
	cache, err := json.Marshal(stockCatalogCache{UpdatedAt: time.Now().Add(-25 * time.Hour), Stocks: []Stock{old}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, cache, 0o600); err != nil {
		t.Fatal(err)
	}
	base := []Stock{bank}
	_, _, err = refreshStockCatalog(t.Context(), path, base, func(context.Context) ([]Stock, error) {
		return nil, nil
	})
	if err == nil || !slices.Equal(readStockCatalog(path).Stocks, []Stock{old}) {
		t.Fatalf("empty update affected the cached catalog: %v", err)
	}
	updated, next, err := refreshStockCatalog(t.Context(), path, base, func(context.Context) ([]Stock, error) {
		return []Stock{
			{Code: "000001", Name: " 变更简称 ", Exchange: "SZ"},
			{Code: "600519", Name: "贵州茅台", Exchange: "SH"},
			{Code: "920001", Name: "错误市场", Exchange: "SH"},
			{Code: "510300", Name: "ETF", Exchange: "SH"},
		}, nil
	})
	if err != nil || next.Before(time.Now().Add(23*time.Hour)) || len(updated) != 3 || updated[0].Name != "变更简称" || updated[0].Listed != bank.Listed || updated[2] != old {
		t.Fatalf("partial update dropped or corrupted entries: %v, %v", updated, err)
	}
	_, _, err = refreshStockCatalog(t.Context(), path, base, func(context.Context) ([]Stock, error) {
		return nil, errors.New("refresh called for fresh cache")
	})
	if err != nil {
		t.Fatal(err)
	}
}
