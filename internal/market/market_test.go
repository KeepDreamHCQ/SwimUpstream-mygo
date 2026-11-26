package market

import (
	"encoding/json"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func TestSeriesBridgeNormalizesADataRows(t *testing.T) {
	python, err := projectPython()
	if err != nil {
		t.Fatal(err)
	}
	script := `
import runpy
from datetime import date
from types import SimpleNamespace as NS
import pandas as pd
from requests.exceptions import ConnectionError

bridge = runpy.run_path("bridge.py")
urls = []
def transport(**args):
    urls.append(args["url"])
    if len(urls) == 1:
        raise ConnectionError("first route unavailable")
    return NS(status_code=200)
url = "http://push2his.eastmoney.com/api/qt/stock/kline/get"
assert bridge["series_request"](transport, "get", url).status_code == 200
assert urls == [url.replace("http:", "https:", 1), url]
def etf_transport(method, url, params, headers):
    assert url.startswith("https:") and params == {"secid": "1.510300", "klt": 101}
    assert headers["Referer"] == "https://quote.eastmoney.com/"
    return NS(status_code=200)
legacy = {"secid": "0.510300", "klt": 101, "_": "1623766962675"}
assert bridge["series_request"](etf_transport, "get", url, params=legacy).status_code == 200
assert legacy["secid"] == "0.510300" and "_" in legacy
def get_market(**args):
    assert args == dict(stock_code="601288", start_date="2026-11-23", end_date="2026-11-24",
                        k_type=5, adjust_type=0)
    return pd.DataFrame([
        dict(trade_time="2026-11-24 06:05:00+00:00", open=7.8, high=7.9, low=7.7, close=7.85, volume=400, amount=3050),
        dict(trade_time="2026-11-24 14:00:00", open=7.9, high=7.95, low=7.8, close=7.8, volume=None, amount="--"),
        dict(trade_time="2026-11-24 14:15:00", open=7.9, high=7.1, low=7.8, close=7.8),
    ])
source = NS(stock=NS(market=NS(get_market=get_market)))
print(bridge["series"](source, NS(code="601288", start=date(2026,11,23), end=date(2026,11,24), period=5, adjust=0)))
`
	out, err := exec.CommandContext(t.Context(), python, "-I", "-B", "-c", script).CombinedOutput()
	if err != nil {
		t.Fatalf("series bridge: %v\n%s", err, out)
	}
	var bars []Bar
	if err := json.Unmarshal(out, &bars); err != nil {
		t.Fatal(err)
	}
	if len(bars) != 2 || bars[0].At.In(Beijing).Format("15:04") != "14:00" || bars[1].At.In(Beijing).Format("15:04") != "14:05" ||
		bars[0].Volume != nil || bars[0].Amount != nil || bars[1].Volume == nil || *bars[1].Volume != 400 {
		t.Fatalf("incorrect normalized rows: %s", out)
	}
}

func TestSeriesBridgeUsesSameAdjustmentWhenEastmoneyFails(t *testing.T) {
	python, err := projectPython()
	if err != nil {
		t.Fatal(err)
	}
	script := `
import json
import runpy
from datetime import date, datetime
from functools import partial
from types import SimpleNamespace as NS

import py_mini_racer
py_mini_racer.py_mini_racer = py_mini_racer
import adata
from adata.common import requests
from requests.exceptions import ConnectionError

bridge = runpy.run_path("bridge.py")

class Clock(datetime):
    @classmethod
    def now(cls, tz):
        return cls(2026, 11, 25, 11, tzinfo=tz)

bridge["ths_series"].__globals__["datetime"] = Clock
code = "601288"
base = "https://d.10jqka.com.cn/v6/line/hs_601288/"
start, end = date(2026, 11, 24), date(2026, 11, 25)

def test(period, adjust, fail_current=False):
    mode = f"{period - 1}{adjust}"
    calls = []

    def transport(method, url, **kwargs):
        calls.append(url)
        if url.startswith("https://push2his.eastmoney.com/"):
            assert kwargs["params"]["fqt"] == adjust
            raise ConnectionError("Eastmoney disconnected")
        if url == f"{base}{mode}/last36000.js":
            row = "20261124,7.68,7.95,7.62,7.93,425826770,3329976000.00"
            return NS(text=f"history_{code}({json.dumps(dict(total=1, data=row))})")
        assert url == f"{base}{mode}/today.js" and period == 1, url
        if fail_current:
            raise ConnectionError("today feed unavailable")
        row = {"1": "20261125", "dt": "1100", "7": "7.94", "8": "7.96", "9": "7.74",
               "11": "7.82", "13": 193868500, "19": "1518538000.00"}
        return NS(text=f"today_{code}({json.dumps({f'hs_{code}': row})})")

    requests.request = partial(bridge["series_request"], transport, adjust=adjust)
    rows = json.loads(bridge["series"](adata, NS(code=code, period=period, adjust=adjust, start=start, end=end)))
    assert calls[0].startswith("https://push2his.eastmoney.com/")
    assert calls[1:] == [base + mode + "/last36000.js"] + ([base + mode + "/today.js"] if period == 1 else [])
    assert rows[0]["at"] == "2026-11-24T00:00:00+08:00" and rows[0]["volume"] == 425826770
    if period == 1 and not fail_current:
        assert len(rows) == 2 and rows[1]["at"] == "2026-11-25T11:00:00+08:00"
        assert rows[1]["open"] == 7.94 and rows[1]["amount"] == 1518538000 and rows[1]["volume"] == 193868500
    else:
        assert len(rows) == 1

test(1, 0)
test(1, 1)
test(1, 2, fail_current=True)
test(2, 1)
test(3, 2)
`
	if out, err := exec.CommandContext(t.Context(), python, "-I", "-B", "-c", script).CombinedOutput(); err != nil {
		t.Fatalf("AData history fallback: %v\n%s", err, out)
	}
}

func TestOpeningPriceBridgeMatchesTradeDate(t *testing.T) {
	python, err := projectPython()
	if err != nil {
		t.Fatal(err)
	}
	script := `
import runpy
from datetime import date
from types import SimpleNamespace as NS
import pandas as pd

read = runpy.run_path("bridge.py")["opening_price"]
def stock_bars(**args):
    assert args == dict(stock_code="601288", start_date="2026-11-24", end_date="2026-11-24", k_type=1, adjust_type=0)
    return pd.DataFrame([
        dict(trade_date="2026-11-23", open=6.72),
        dict(trade_date="2026-11-24", open="7.059"),
    ])
def current_quote(code):
    opened = {"600000": "6.049", "510300": "4.1234", "601288": "6.72"}
    stamp = "2026-11-23" if code == "601288" else "2026-11-24"
    return pd.DataFrame([dict(trade_date=stamp, open=opened[code])])
source = NS(stock=NS(market=NS(get_market=stock_bars)), fund=NS(market=NS(get_market_etf_current=current_quote)))
assert read(source, NS(kind="stock", code="601288", day=date(2026, 11, 24))) == 70590
assert read(source, NS(kind="stock", code="600000", day=date(2026, 11, 24))) == 60490
assert read(source, NS(kind="etf", code="510300", day=date(2026, 11, 24))) == 41234
assert read(source, NS(kind="etf", code="510300", day=date(2026, 11, 25))) == 0
`
	if out, err := exec.CommandContext(t.Context(), python, "-I", "-B", "-c", script).CombinedOutput(); err != nil {
		t.Fatalf("opening price bridge: %v\n%s", err, out)
	}
}

func TestStocks(t *testing.T) {
	stocks, err := Stocks(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	want := Stock{Code: "000001", Name: "平安银行", Exchange: "SZ", Listed: "1991-04-03"}
	for _, stock := range stocks {
		if stock.Code == want.Code {
			if stock != want {
				t.Errorf("stock = %+v, want %+v", stock, want)
			}
			return
		}
	}
	t.Fatalf("missing %s from %d stocks", want.Code, len(stocks))
}

func TestETFBridgeReadsCatalogNames(t *testing.T) {
	python, err := projectPython()
	if err != nil {
		t.Fatal(err)
	}
	script := `
import runpy
parse = runpy.run_path("bridge.py")["parse_etfs"]
page = '''<a href="//fund.eastmoney.com/161725.html">场外基金</a>
<table class="dbtable" id="oTable"><tr>
<td><a href="http://fund.eastmoney.com/512880.html"> 证券ETF国泰 </a></td>
<td><a href="https://fund.eastmoney.com/159915.html">创业板ETF&amp;测试</a></td>
</tr></table>'''
assert parse(page) == [
    {"stock_code": "159915", "short_name": "创业板ETF&测试"},
    {"stock_code": "512880", "short_name": "证券ETF国泰"},
]
try:
    parse("<table id='another-table'></table>")
except ValueError:
    pass
else:
    raise AssertionError("expected an error for a missing ETF table")
`
	if out, err := exec.CommandContext(t.Context(), python, "-I", "-B", "-c", script).CombinedOutput(); err != nil {
		t.Fatalf("ETF catalog: %v\n%s", err, out)
	}
}

func TestDailyRejectsInvalidQuery(t *testing.T) {
	start := time.Date(2026, time.January, 5, 0, 0, 0, 0, time.UTC)
	end := start.AddDate(0, 0, 4)
	for _, test := range []struct {
		name, code, message string
		start, end          time.Time
	}{
		{"code", "12345", "请输入 6 位数字股票代码", start, end},
		{"dates", "000001", "开始日期不能晚于结束日期", end, start},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, err := Daily(t.Context(), test.code, test.start, test.end)
			if err == nil || !strings.Contains(err.Error(), test.message) {
				t.Fatalf("error = %v, want %q", err, test.message)
			}
		})
	}
}
