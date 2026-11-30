package market

import (
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func indexJSONResponse(body string) *http.Response {
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}
}

func TestShanghaiIndexIntradayPrimaryAndFallback(t *testing.T) {
	t.Run("sina snapshot plus tencent minutes", func(t *testing.T) {
		var calls []string
		feed := publicTestFeed(t, func(req *http.Request) (*http.Response, error) {
			calls = append(calls, req.URL.Host+req.URL.Path)
			switch req.URL.Host {
			case "hq.sinajs.cn":
				if !strings.HasSuffix(req.URL.Path, "/list=sh000001") {
					t.Fatalf("unexpected sina request: %s", req.URL)
				}
				return wireQuote(t, "var hq_str_sh000001", ",", 33, map[int]string{
					0: "上证指数", 1: "3600.50", 2: "3600.00", 3: "3636.00",
					4: "3640.00", 5: "3595.00", 8: "328148436", 9: "570285412399",
					30: "2026-11-30", 31: "10:30:00",
				}), nil
			case "web.ifzq.gtimg.cn":
				if req.URL.Query().Get("code") != "sh000001" {
					t.Fatalf("unexpected tencent minute request: %s", req.URL)
				}
				return stabilityResponse(`{"sh000001":{"data":{"date":"20261130","data":["0930 3600.00 100 360000","0931 3636.00 200 723600"]}}}`), nil
			default:
				t.Fatalf("unexpected request: %s", req.URL)
				return nil, nil
			}
		})
		quote, err := feed.ShanghaiIndexIntraday(t.Context())
		if err != nil {
			t.Fatalf("ShanghaiIndexIntraday error: %v", err)
		}
		if quote.PreviousClose != 36_000_000 || len(quote.Minutes) != 2 || quote.Minutes[1].Price != 36_360_000 {
			t.Fatalf("unexpected quote: %+v", quote)
		}
		if len(calls) != 2 {
			t.Fatalf("calls = %v, want 2", calls)
		}
	})

	t.Run("fallback to eastmoney trends2 when tencent fails", func(t *testing.T) {
		feed := publicTestFeed(t, func(req *http.Request) (*http.Response, error) {
			switch req.URL.Host {
			case "hq.sinajs.cn":
				return wireQuote(t, "var hq_str_sh000001", ",", 33, map[int]string{
					0: "上证指数", 1: "3600.50", 2: "3600.00", 3: "3636.00",
					4: "3640.00", 5: "3595.00", 30: "2026-11-30", 31: "10:30:00",
				}), nil
			case "web.ifzq.gtimg.cn":
				return &http.Response{StatusCode: http.StatusBadGateway, Body: http.NoBody}, nil
			case "push2delay.eastmoney.com":
				if req.URL.Query().Get("secid") != "1.000001" {
					t.Fatalf("unexpected eastmoney secid: %s", req.URL)
				}
				return indexJSONResponse(`{"data":{"preClose":3600.00,"trends":["2026-11-30 09:30,3600.50,3600.50,3601,3599,100,360000,3600.20","2026-11-30 09:31,3600.50,3636.00,3637,3600,200,720000,3618.00"]}}`), nil
			default:
				t.Fatalf("unexpected request: %s", req.URL)
				return nil, nil
			}
		})
		quote, err := feed.ShanghaiIndexIntraday(t.Context())
		if err != nil {
			t.Fatalf("fallback ShanghaiIndexIntraday error: %v", err)
		}
		if quote.Source != "东方财富" || quote.PreviousClose != 36_000_000 || len(quote.Minutes) != 2 || quote.Minutes[1].Price != 36_360_000 {
			t.Fatalf("unexpected fallback quote: %+v", quote)
		}
	})
}

func TestShanghaiIndexSeriesAllPeriodsAndFallback(t *testing.T) {
	start := time.Date(2026, 11, 20, 0, 0, 0, 0, Beijing)
	end := time.Date(2026, 11, 30, 0, 0, 0, 0, Beijing)

	t.Run("day series uses tencent primary", func(t *testing.T) {
		feed := publicTestFeed(t, func(req *http.Request) (*http.Response, error) {
			if req.URL.Host != "web.ifzq.gtimg.cn" || !strings.HasPrefix(req.URL.Query().Get("param"), "sh000001,day,") {
				t.Fatalf("unexpected day request: %s", req.URL)
			}
			return stabilityResponse(`{"sh000001":{"day":[["2026-11-24","3550","3560","3570","3540","1000"],["2026-11-25","3560","3600","3610","3555","1200"]]}}`), nil
		})
		bars, err := feed.ShanghaiIndexSeries(t.Context(), Day, start, end)
		if err != nil || len(bars) != 2 || bars[1].Close != 3600 {
			t.Fatalf("day bars = %+v, err = %v", bars, err)
		}
	})

	t.Run("week series falls back to eastmoney", func(t *testing.T) {
		feed := publicTestFeed(t, func(req *http.Request) (*http.Response, error) {
			if req.URL.Host == "web.ifzq.gtimg.cn" {
				return &http.Response{StatusCode: http.StatusBadGateway, Body: http.NoBody}, nil
			}
			if req.URL.Host != "push2his.eastmoney.com" || req.URL.Query().Get("secid") != "1.000001" || req.URL.Query().Get("klt") != "102" {
				t.Fatalf("unexpected fallback request: %s", req.URL)
			}
			return indexJSONResponse(`{"data":{"klines":["2026-11-20,3500,3520,3530,3490,1000,500000,1.0,0.5","2026-11-27,3520,3600,3610,3510,1200,600000,2.2,0.6"]}}`), nil
		})
		bars, err := feed.ShanghaiIndexSeries(t.Context(), Week, start, end)
		if err != nil || len(bars) != 2 || bars[0].Close != 3520 || bars[1].Close != 3600 {
			t.Fatalf("week fallback bars = %+v, err = %v", bars, err)
		}
	})

	t.Run("five minute and one minute use eastmoney directly", func(t *testing.T) {
		for _, tc := range []struct {
			period Period
			klt    string
		}{{FiveMinutes, "5"}, {OneMinute, "1"}} {
			feed := publicTestFeed(t, func(req *http.Request) (*http.Response, error) {
				if req.URL.Host != "push2his.eastmoney.com" || req.URL.Query().Get("secid") != "1.000001" || req.URL.Query().Get("klt") != tc.klt {
					t.Fatalf("unexpected minute request: %s", req.URL)
				}
				return indexJSONResponse(`{"data":{"klines":["2026-11-30 09:35,3600,3610,3615,3598,100,50000,0.3,0.1","2026-11-30 09:40,3610,3620,3625,3608,120,60000,0.3,0.1"]}}`), nil
			})
			bars, err := feed.ShanghaiIndexSeries(t.Context(), tc.period, start, end)
			if err != nil || len(bars) != 2 || bars[1].Close != 3620 {
				t.Fatalf("period=%v bars = %+v, err = %v", tc.period, bars, err)
			}
		}
	})
}

func TestShanghaiIndexDoesNotAffectPingAnBank(t *testing.T) {
	if got := StockByCode("000001"); got.Code != "000001" || got.Exchange != "SZ" {
		t.Fatalf("StockByCode(000001) = %+v, want SZ", got)
	}
	if got := SecurityByCode("000001"); got.Code != "000001" || got.Exchange != "SZ" {
		t.Fatalf("SecurityByCode(000001) = %+v, want SZ", got)
	}
	if got := StockByCode("000001.SH"); got.Code != "" {
		t.Fatalf("StockByCode(000001.SH) = %+v, want empty", got)
	}
}
