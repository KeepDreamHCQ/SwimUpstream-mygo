package market

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/text/encoding/simplifiedchinese"
)

func publicTestFeed(t *testing.T, transport marketTransport) Data {
	t.Helper()
	return Data{
		httpClient: &http.Client{Transport: transport},
		bridge: func(_ context.Context, _ any, args ...string) error {
			t.Fatalf("unexpected legacy request: %v", args)
			return nil
		},
	}
}

func wireQuote(t *testing.T, variable, separator string, count int, values map[int]string) *http.Response {
	t.Helper()
	fields := make([]string, count)
	for idx, value := range values {
		fields[idx] = value
	}
	text := fmt.Sprintf("%s=\"%s\";\n", variable, strings.Join(fields, separator))
	body, err := simplifiedchinese.GB18030.NewEncoder().String(text)
	if err != nil {
		t.Fatal(err)
	}
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}
}

func TestPublicSnapshotsUseTheCorrectMarketsAndCurrencies(t *testing.T) {
	date := "2026-11-25"
	for _, tc := range []struct {
		name, code, symbol, currency string
	}{
		{"农业银行", "601288", "sh601288", ""},
		{"平安银行", "000001", "sz000001", ""},
		{"成电光信", "920008", "bj920008", ""},
		{"沪深300ETF", "510300", "sh510300", ""},
		{"腾讯控股", "00700.HK", "hk00700", "HKD"},
		{"腾讯控股-R", "80700.HK", "hk80700", "CNY"},
		{"A中金美元-U", "09011.HK", "hk09011", "USD"},
	} {
		t.Run(tc.code, func(t *testing.T) {
			feed := publicTestFeed(t, func(req *http.Request) (*http.Response, error) {
				if tc.currency == "" {
					if req.URL.Host != "hq.sinajs.cn" || req.URL.Path != "/list="+tc.symbol || req.Referer() != "http://finance.sina.com.cn/" {
						t.Fatalf("unexpected Sina request: %s, referer=%s", req.URL, req.Referer())
					}
					return wireQuote(t, "var hq_str_"+tc.symbol, ",", 32, map[int]string{
						0: tc.name, 1: "4.010", 2: "4.005", 3: "4.1256", 4: "4.143", 5: "3.958",
						8: "247800", 9: "1023769.79", 30: date, 31: "14:13:19",
					}), nil
				}
				if req.URL.Host != "qt.gtimg.cn" || req.URL.Path != "/q=r_"+tc.symbol {
					t.Fatalf("unexpected Tencent quote request: %s", req.URL)
				}
				return wireQuote(t, "v_r_"+tc.symbol, "~", 78, map[int]string{
					1: tc.name, 2: tc.symbol[2:], 3: "4.1256", 4: "4.005", 5: "4.010", 30: "2026/11/25 14:13:19",
					33: "4.143", 34: "3.958", 36: "247800.0", 37: "1023769.79", 63: "GP", 75: tc.currency,
				}), nil
			})
			stock := SecurityByCode(tc.code)
			stock.Currency = tc.currency
			quote, err := feed.LatestQuoteWithOpen(t.Context(), stock.Instrument())
			source := SinaSource
			if tc.currency != "" {
				source = TencentSource
				meta, err := feed.HongKongStock(t.Context(), tc.code)
				if err != nil || meta.Code != tc.code || meta.Name != tc.name || meta.Currency != tc.currency {
					t.Fatalf("incorrect HK metadata: %+v, %v", meta, err)
				}
				stock.Currency = "EUR"
				if _, err := feed.LatestQuote(t.Context(), stock.Instrument()); err == nil {
					t.Fatal("mixed HK trading currencies")
				}
			}
			if err != nil || quote.Source != source || quote.Latest().Price != 41_256 || quote.Open != 40_100 || quote.PreviousClose != 40_050 ||
				quote.High != 41_430 || quote.Low != 39_580 || quote.Latest().At.Format(time.DateTime) != date+" 14:13:19" ||
				quote.Volume == nil || *quote.Volume != 247800 || quote.Amount == nil || *quote.Amount != 1023769.79 {
				t.Fatalf("invalid quote: %+v, %v", quote, err)
			}
		})
	}
}

func TestLatestQuotesUsesOneSnapshotPerCanonicalCodeAndKeepsPartialResults(t *testing.T) {
	var calls []string
	feed := publicTestFeed(t, func(req *http.Request) (*http.Response, error) {
		calls = append(calls, req.URL.Host+req.URL.Path)
		switch req.URL.Host {
		case "hq.sinajs.cn":
			if req.Referer() != "http://finance.sina.com.cn/" {
				t.Fatalf("missing Sina referer: %s", req.Referer())
			}
			response := wireQuote(t, "var hq_str_sh601288", ",", 32, map[int]string{
				0: "农业银行", 1: "8.00", 2: "8.02", 3: "7.89", 30: "2026-11-25", 31: "14:13:19",
			})
			response.Body = io.NopCloser(io.MultiReader(response.Body, strings.NewReader(`var hq_str_sz000001="";`)))
			return response, nil
		case "qt.gtimg.cn":
			return wireQuote(t, "v_r_hk80700", "~", 78, map[int]string{
				1: "腾讯控股-R", 2: "80700", 3: "410", 5: "405", 30: "2026/11/25 14:13:23", 63: "GP", 75: "CNY",
			}), nil
		default:
			t.Fatalf("unexpected request: %s", req.URL)
			return nil, nil
		}
	})
	results := feed.LatestQuotes(t.Context(), []string{"601288.SH", "601288", "000001", "700.HK", "00700.HK", "80700.HK"})
	if !slices.Equal(calls, []string{"hq.sinajs.cn/list=sh601288,sz000001", "qt.gtimg.cn/q=r_hk00700,r_hk80700"}) {
		t.Fatalf("requests = %v", calls)
	}
	if len(results) != 4 || results["000001"].Err == nil || results["00700.HK"].Err == nil {
		t.Fatalf("missing per-security errors: %+v", results)
	}
	if got := results["601288"]; got.Err != nil || got.Quote.Latest().Price != 78_900 || len(got.Quote.Minutes) != 0 {
		t.Fatalf("A-share snapshot = %+v", got)
	}
	if got := results["80700.HK"]; got.Err != nil || got.Quote.Latest().Price != 4_100_000 || got.Quote.Currency != "CNY" {
		t.Fatalf("Hong Kong snapshot = %+v", got)
	}
}

func TestLatestQuotesBoundsBatchSize(t *testing.T) {
	var sizes []int
	feed := publicTestFeed(t, func(req *http.Request) (*http.Response, error) {
		sizes = append(sizes, len(strings.Split(strings.TrimPrefix(req.URL.Path, "/list="), ",")))
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(""))}, nil
	})
	codes := make([]string, 32)
	for i := range codes {
		codes[i] = fmt.Sprintf("%06d", 600000+i)
	}
	if results := feed.LatestQuotes(t.Context(), codes); len(results) != len(codes) || !slices.Equal(sizes, []int{30, 2}) {
		t.Fatalf("got %d results across batches %v", len(results), sizes)
	}
}

func TestTencentIntradayKeepsSinaSnapshotAndMatchesItsDate(t *testing.T) {
	stamp := "20261125"
	minuteCalls := 0
	feed := publicTestFeed(t, func(req *http.Request) (*http.Response, error) {
		if req.URL.Host == "hq.sinajs.cn" {
			return wireQuote(t, "var hq_str_sh601288", ",", 32, map[int]string{
				0: "农业银行", 1: "8.00", 2: "8.02", 3: "7.89", 30: "2026-11-25", 31: "14:13:19",
			}), nil
		}
		if req.URL.Path != "/appstock/app/minute/query" || req.URL.Query().Get("code") != "sh601288" {
			t.Fatalf("unexpected minute request: %s", req.URL)
		}
		minuteCalls++
		return stabilityResponse(fmt.Sprintf(`{"sh601288":{"data":{"date":%q,"data":["1414 7.91 3138306 2490528939","0930 8.00 31200 24960000.00","1200 1.0","123x 10.0","0931 0"]}}}`, stamp)), nil
	})
	security := StockByCode("601288").Instrument()
	quote, err := feed.Intraday(t.Context(), security)
	if err != nil || quote.Source != SinaSource || quote.Latest().Price != 78_900 || quote.MinuteError != nil || len(quote.Minutes) != 2 ||
		quote.Minutes[0].Average != 80_000 || quote.Minutes[0].At.Format("15:04") != "09:30" || quote.Minutes[1].Price != 79_100 {
		t.Fatalf("invalid combined quote: %+v, %v", quote, err)
	}
	stamp = "20261124"
	quote, err = feed.Intraday(t.Context(), security)
	if err != nil || quote.Latest().Price != 78_900 || len(quote.Minutes) != 0 || quote.MinuteError == nil {
		t.Fatalf("other day's minutes should leave the snapshot usable: %+v, %v", quote, err)
	}
	quote, err = feed.AlertQuote(t.Context(), security)
	entry := WatchEntry{Stock: StockByCode(security.Code), Rules: [2]PriceAlert{{Target: 70_000}}}
	if err != nil || minuteCalls != 2 || !quote.Latest().At.Equal(time.Date(2026, 11, 25, 14, 13, 19, 0, Beijing)) ||
		len(entry.ApplyQuote(quote.Latest().At.Add(3*time.Minute), quote)) != 0 ||
		len(entry.ApplyQuote(quote.Latest().At.Add(time.Minute), quote)) != 1 {
		t.Fatalf("alerts did not use the snapshot's actual timestamp: %+v, %v", quote, err)
	}
}

func TestTencentSearchLimitsSecuritiesToTheSupportedMarkets(t *testing.T) {
	const query = "农行 & ETF"
	feed := publicTestFeed(t, func(req *http.Request) (*http.Response, error) {
		if req.URL.Query().Get("q") != query || req.URL.Host != "proxy.finance.qq.com" {
			t.Fatalf("unexpected search request: %s", req.URL)
		}
		return stabilityResponse(`{"stock":[
  ["sh","601288","农业银行","农行","GP-A"],["hk","01288","农业银行","农行","GP"],
  ["us","ACGBY.PS","农业银行 ADR","","GP"],["hk","18986","农行摩通","","QZ"],
  ["sh","000001","上证指数","","ZS"],["sh","900901","云赛 B 股","","GP-B"],
  ["bj","920008","成电光信","","GP"],["sh","513180","恒生科技ETF","","QDII-ETF"],
  ["hk","03033","南方恒生科技","","GP-FUND"],["sh","601288","重复数据","","GP-A"]]}`), nil
	})
	stocks, err := feed.SearchSecurities(t.Context(), query)
	var codes []string
	for _, stock := range stocks {
		codes = append(codes, stock.Code)
	}
	if err != nil || !slices.Equal(codes, []string{"601288", "01288.HK", "920008", "513180", "03033.HK"}) {
		t.Fatalf("search result = %+v, %v", stocks, err)
	}
}

func TestTencentSeriesUsesTheRequestedAdjustmentAndTradingDates(t *testing.T) {
	day := time.Date(2026, 1, 5, 0, 0, 0, 0, Beijing)
	feed := publicTestFeed(t, func(req *http.Request) (*http.Response, error) {
		if req.URL.Query().Get("param") != "sh601288,week,2026-01-05,2026-01-12,640,hfq" {
			t.Fatalf("unexpected historical query: %s", req.URL)
		}
		return stabilityResponse(`{"sh601288":{"hfqweek":[
  ["2026-01-09","5","5.5","6","4.9","200",{}],
  ["2026-01-02","4","4","5","3","100"],
  ["2026-01-05","4","4.5","5","3.9",100],
  ["2026-01-10","5","8","6","5","10"]],"week":[["2026-01-09","1","1","1","1",0]]}}`), nil
	})
	bars, err := feed.Series(t.Context(), "601288.SH", Week, BackwardAdjusted, day, day.AddDate(0, 0, 7))
	if err != nil || len(bars) != 2 || !bars[0].At.Equal(day) || bars[1].Open != 5 || bars[1].Close != 5.5 ||
		bars[1].High != 6 || bars[1].Low != 4.9 || bars[1].Volume == nil || *bars[1].Volume != 20_000 {
		t.Fatalf("invalid Tencent series: %+v, %v", bars, err)
	}
}

func TestTencentKeepsNegativeForwardAdjustedBarsAndClipsExtraHongKongHistory(t *testing.T) {
	start := time.Date(2020, 1, 4, 0, 0, 0, 0, Beijing)
	end := start.AddDate(0, 0, 5)
	feed := publicTestFeed(t, func(req *http.Request) (*http.Response, error) {
		param := req.URL.Query().Get("param")
		if strings.HasPrefix(param, "sh601288,") {
			return stabilityResponse(`{"sh601288":{"qfqday":[["2020-01-06","-0.3","-0.2","0.01","-0.4",200]]}}`), nil
		}
		if req.URL.Path != "/appstock/app/hkfqkline/get" || !strings.HasPrefix(param, "hk00700,day,") {
			t.Fatalf("unexpected Hong Kong history request: %s", req.URL)
		}
		prior := strings.Repeat(`["2020-01-03","200","201","202","198",100],`, tencentHistoryLimit-2)
		return stabilityResponse(`{"hk00700":{"qfqday":[` + prior + `
			["2020-01-06","210","211","212","208",123],
			["2020-01-10","220","221","222","218",345]]}}`), nil
	})
	bars, err := feed.Series(t.Context(), "601288", Day, ForwardAdjusted, start, end)
	if err != nil || len(bars) != 1 || bars[0].Low != -0.4 || bars[0].Close != -0.2 {
		t.Fatalf("valid negative forward-adjusted history was lost: %+v, %v", bars, err)
	}
	bars, err = feed.Series(t.Context(), "00700.HK", Day, ForwardAdjusted, start, end)
	if err != nil || len(bars) != 1 || bars[0].Close != 211 || bars[0].Volume == nil || *bars[0].Volume != 123 {
		t.Fatalf("extra Hong Kong history should be clipped: %+v, %v", bars, err)
	}
}

func TestTencentIncompleteHistoryFallsBackAndOpeningPriceChecksItsDate(t *testing.T) {
	now := time.Now().In(Beijing)
	today := now.Format(time.DateOnly)
	fallbacks := 0
	feed := publicTestFeed(t, func(req *http.Request) (*http.Response, error) {
		param := strings.Split(req.URL.Query().Get("param"), ",")
		if len(param) != 6 || param[0] != "bj920008" || param[1] != "day" || param[3] != "" || param[5] != "" {
			t.Fatalf("unexpected unadjusted intraday history parameters: %s", req.URL)
		}
		return stabilityResponse(fmt.Sprintf(`{"bj920008":{"day":[[%q,"14.44","15.66","15.80","14.44","7779"]]}}`, today)), nil
	})
	feed.bridge = func(_ context.Context, result any, args ...string) error {
		if args[0] != "finshare-series" {
			t.Fatalf("unexpected fallback for short Tencent history: %v", args)
		}
		fallbacks++
		*result.(*[]Bar) = []Bar{{At: now.AddDate(0, 0, -1), Open: 14, High: 15, Low: 13, Close: 14.5}}
		return nil
	}
	instrument := StockByCode("920008").Instrument()
	bars, err := feed.Series(t.Context(), instrument.Code, Day, Unadjusted, now.AddDate(0, 0, -45), now)
	if err != nil || len(bars) != 1 || bars[0].Close != 14.5 || fallbacks != 1 {
		t.Fatalf("expected full-range fallback: %v, %v, calls=%d", bars, err, fallbacks)
	}
	open, err := feed.OpeningPrice(t.Context(), instrument, now)
	if err != nil || open != 144_400 || fallbacks != 1 {
		t.Fatalf("expected today's actual opening price: %v, %v, fallbacks=%d", open, err, fallbacks)
	}
}
