package market

import (
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"golang.org/x/text/encoding/simplifiedchinese"
)

func jsonResponse(body string) *http.Response {
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": {"application/json"}},
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

func gbkResponse(t *testing.T, body string) *http.Response {
	t.Helper()
	encoded, err := simplifiedchinese.GB18030.NewEncoder().Bytes([]byte(body))
	if err != nil {
		t.Fatal(err)
	}
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": {"text/plain"}},
		Body:       io.NopCloser(strings.NewReader(string(encoded))),
	}
}

func TestTencentXCXAndHistoryMinuteSigning(t *testing.T) {
	if got := strings.ToUpper(md5Hex("zxg_xcxGET")); got != tencentXCXSignKey {
		t.Fatalf("sign key mismatch: got %s, want %s", got, tencentXCXSignKey)
	}
	at := time.UnixMilli(1700000000123)
	rawURL := tencentXCXURL("/cgi/cgi-bin/fundflow/hsfundtab", map[string]string{
		"code":      "sh600519",
		"stockType": "GP-A",
	}, at)
	parsed, err := url.Parse(rawURL)
	if err != nil {
		t.Fatal(err)
	}
	q := parsed.Query()
	wantSign := md5Hex("app=zxg_xcx&code=sh600519&openid=stockfe&stockType=GP-A&t=1700000000123&key=" + tencentXCXSignKey)
	if q.Get("x-sa-sign") != wantSign || q.Get("x-appid") != "zxg_xcx" || q.Get("x-sa-v") != "2" || q.Get("x-timestamp") != "1700000000" {
		t.Fatalf("unexpected signed query: %s", rawURL)
	}

	histURL := tencentHistoryMinuteURL("sh600519", "20261126")
	hp, err := url.Parse(histURL)
	if err != nil {
		t.Fatal(err)
	}
	if hp.Query().Get("sign") != md5Hex("date=20261126&stockCode=sh600519") {
		t.Fatalf("unexpected history minute sign: %s", histURL)
	}
}

func TestSinaOrderBookAndQuoteMetaAndHistoryIntraday(t *testing.T) {
	// Build a 32-field Sina snapshot with 5-level order book.
	sinaFields := make([]string, 32)
	sinaFields[0] = "贵州茅台"
	sinaFields[1], sinaFields[2], sinaFields[3], sinaFields[4], sinaFields[5] = "1500.00", "1490.00", "1510.00", "1520.00", "1495.00"
	sinaFields[8], sinaFields[9] = "120000", "180000000"
	sinaFields[10], sinaFields[11] = "500", "1509.00"
	sinaFields[20], sinaFields[21] = "800", "1510.50"
	sinaFields[30], sinaFields[31] = "2026-11-26", "14:55:00"

	qtFields := make([]string, 80)
	qtFields[1], qtFields[2], qtFields[3], qtFields[4] = "贵州茅台", "600519", "1510.00", "1490.00"
	qtFields[9], qtFields[10] = "1509.00", "5"
	qtFields[19], qtFields[20] = "1510.50", "8"
	qtFields[30] = "20261126145500"
	qtFields[38], qtFields[39], qtFields[44], qtFields[45], qtFields[46], qtFields[49] = "0.28", "22.5", "18900.0", "19000.0", "8.1", "1.32"

	feed := publicTestFeed(t, func(req *http.Request) (*http.Response, error) {
		switch {
		case req.URL.Host == "hq.sinajs.cn":
			return gbkResponse(t, `var hq_str_sh600519="`+strings.Join(sinaFields, ",")+`";`), nil
		case req.URL.Host == "qt.gtimg.cn":
			return gbkResponse(t, `v_sh600519="`+strings.Join(qtFields, "~")+`";`), nil
		case strings.Contains(req.URL.Path, "generalminute/history/minute"):
			return jsonResponse(`{"code":0,"data":{"preClose":1490.0,"minList":["0930 1500.00 10 1500000","0931 1505.00 25 3757500"]}}`), nil
		case strings.Contains(req.URL.Path, "kline/get"):
			return jsonResponse(`{"data":{"klines":["2026-11-26 09:31,1500.0,1502.0,1503.0,1499.0,12,1802000,0.13,0.01"]}}`), nil
		default:
			t.Fatalf("unexpected request: %s", req.URL)
			return nil, nil
		}
	})

	stock := StockByCode("600519")
	quote, err := feed.LatestQuote(t.Context(), stock.Instrument())
	if err != nil || !quote.OrderBook.Valid() || quote.OrderBook.Buy[0].Price != 15_090_000 || quote.OrderBook.Buy[0].Volume != 500 || quote.OrderBook.Sell[0].Price != 15_105_000 {
		t.Fatalf("unexpected sina order book: %+v, err=%v", quote.OrderBook, err)
	}
	meta, err := feed.QuoteMeta(t.Context(), stock)
	if err != nil || meta.PE == nil || *meta.PE != 22.5 || meta.PB == nil || *meta.PB != 8.1 || meta.VolumeRatio == nil || *meta.VolumeRatio != 1.32 || meta.TotalMarketCap == nil || *meta.TotalMarketCap != 1.9e12 {
		t.Fatalf("unexpected quote meta: %+v, err=%v", meta, err)
	}
	hist, err := feed.HistoryIntraday(t.Context(), stock, "2026-11-26")
	if err != nil || hist.Date != "2026-11-26" || len(hist.Points) != 2 || hist.Points[0].Price != 15_000_000 || hist.Points[1].Volume != 1500 {
		t.Fatalf("unexpected history intraday: %+v, err=%v", hist, err)
	}
	day := time.Date(2026, 11, 26, 0, 0, 0, 0, Beijing)
	bars, err := feed.Series(t.Context(), stock.Code, OneMinute, Unadjusted, day, day)
	if err != nil || len(bars) != 1 || bars[0].Close != 1502 || bars[0].Volume == nil || *bars[0].Volume != 1200 {
		t.Fatalf("unexpected 1m bars: %+v, err=%v", bars, err)
	}
}

func TestPlateFundBillboardHotRankLimitUpOverviewProviders(t *testing.T) {
	feed := publicTestFeed(t, func(req *http.Request) (*http.Response, error) {
		path := req.URL.Path
		switch {
		case strings.Contains(path, "stockinfo/jiankuang"):
			return jsonResponse(`{"code":0,"data":{
				"gsjj":{"gsmz":"贵州茅台酒股份有限公司","riqi":"2001-08-27","dy":"贵州","yw":"白酒生产销售",
					"plate":[{"id":"01","code":"BK0477","name":"食品饮料","level":1},{"id":"02","code":"BK0896","name":"白酒","level":2}],
					"concept":[{"name":"融资融券","tag":""},{"name":"高股息","tag":"核心10"},{"name":"核心资产","tag":""}],
					"area":[{"name":"贵州板块"}]},
				"gdgb":{"zgb":"12.56亿股","ltgb":"12.56亿股","gdrs":"18.2万","rjcg":"6900股"},
				"zyzb":{"detail":{"date":"2026三季报","mgsy":"48.50","yyzsr":"1200亿","zsrzzl":"12.5%","jlr":"608亿","jlrzzl":"11.2%","mgjzc":"180.5","jzcsyl":"28.1%","zcfzl":"18.5%","syl":"22.5","sjl":"8.1"}},
				"zysr":[{"date":"2026中报","detail":[{"type":"product","detail":[{"name":"茅台酒","income":"700亿","zb":"85.2"}]}]}],
				"hydb":{"hyname":"白酒","date":"2026-09-30","stock":{"syl":"22.5"},"hy":{"syl":"25.0"},"hymin":{"syl":"12.0"},"hymax":{"syl":"60.0"}},
				"fhsp":[{"nd":"2025","date":"2026-06-20","content":"10派308.76元"}],
				"ggjj":[{"gg":"张德芹","zw":"董事长"}]
			}}`), nil
		case strings.Contains(path, "Fundflow/getHyRank"):
			return jsonResponse(`{"code":0,"data":{"data":[{"code":"pt012047","name":"白酒","zdf":"2.35","zgb":"18/2"}]}}`), nil
		case strings.Contains(path, "Fundflow/getGnRank"):
			return jsonResponse(`{"code":0,"data":{"data":[{"code":"pt020500","name":"高股息","zdf":"1.12","zgb":"40/10"}]}}`), nil
		case strings.Contains(path, "Fundflow/getAreaRank"):
			return jsonResponse(`{"code":0,"data":{"data":[{"code":"pt030024","name":"贵州板块","zdf":"0.88","zgb":"20/12"}]}}`), nil
		case strings.Contains(path, "getBoardRankList"):
			return jsonResponse(`{"code":0,"data":{"rank_list":[{"code":"sh600519","name":"贵州茅台","zxj":"1510","zdf":"1.34","turnover":"4500000000","hsl":"0.28","zsz":"1900000000000"}]}}`), nil
		case strings.Contains(path, "fundflow/hsfundtab"):
			return jsonResponse(`{"code":0,"data":{
				"todayFundFlow":{"mainNetIn":125000000,"mainIn":500000000,"mainInRate":35.5,"mainOut":375000000,"mainOutRate":26.6,"retailIn":250000000,"retailInRate":17.7,"retailOut":285000000,"retailOutRate":20.2,"summary":{"s0":"主力净流入市场排名 12 / 5100，占流通市值 0.15%"}},
				"todayFundTrend":{"minList":[{"time":"202611260931","MainNetInflow":10000000,"MainInflow":45000000,"MainOutflow":35000000,"Price":1500},{"time":"202611260932","MainNetInflow":25000000,"MainInflow":80000000,"MainOutflow":55000000,"Price":1515}]},
				"fiveDayFundFlow":{"fiveDayMainNetIn":320000000,"DayMainNetInList":[{"date":"20261124","mainNetIn":100000000},{"date":"20261125","mainNetIn":95000000},{"date":"20261126","mainNetIn":125000000}]},
				"historyFundFlow":{"oneDayKlineList":[{"date":"20261125","mainNetIn":95000000,"price":1490},{"date":"20261126","mainNetIn":125000000,"price":1510}]}
			}}`), nil
		case strings.Contains(path, "fundflow/hspublic"):
			return jsonResponse(`{"code":0,"data":{"rzrq":{"data":[{"date":"20261126","rzye":18000000000,"rzmr":500000000,"rzjmr":80000000,"rqye":120000000}]}}}`), nil
		case strings.Contains(path, "transaction/stock/v1/history_date"):
			return jsonResponse(`{"status_code":0,"data":[{"date":"2026-11-26","range_days":1,"buy_value":200000000,"sell_value":100000000}]}`), nil
		case strings.Contains(path, "transaction/stock/v1/info"):
			return jsonResponse(`{"status_code":0,"data":{"concept_list":[{"name":"白酒"}],"details":{"one":[{"range_type":"1","start_date":"2026-11-26","end_date":"2026-11-26","net_value":100000000,"buy_value":200000000,"sell_value":100000000,"org_net_value":60000000,"hot_money_net_value":40000000,"reason":[{"id":"1","content":"日涨幅偏离值达7%"}],"buy_items":[{"id":"1","org_id":"1001","name":"国泰君安上海江苏路","short_name":"江苏路","rank_value":1,"buy_value":90000000,"sell_value":5000000,"net_value":85000000,"hot_money":["章盟主"]}],"sell_items":[]}]}}}`), nil
		case strings.Contains(path, "lhb/info/v1/basic_info"):
			return jsonResponse(`{"status_code":0,"data":{"id":"1001","trade_amount":900000000,"net_amount":150000000,"dept_count":42,"sales_dept_info":{"org_id":"1001","full_name":"国泰君安上海江苏路"},"stock_info":{"name":"贵州茅台","few_days_boards":"2连板"}}}`), nil
		case strings.Contains(path, "lhb_service/trade/v1/operation"):
			return jsonResponse(`{"status_code":0,"data":{"total":1,"list":[{"code":"600519.SH","stock_code":"600519","market_id":"17","name":"贵州茅台","trade_date":"20261126","change":10.0,"net_buy_amount":85000000}]}}`), nil
		case strings.Contains(path, "stockrank/getCurrentLatest"):
			return jsonResponse(`{"status":0,"code":0,"data":{"rank":18,"rankChange":7,"marketAllCount":5100,"calcTime":"2026-11-26 15:00"}}`), nil
		case strings.Contains(path, "stockrank/getHisList"):
			return jsonResponse(`{"status":0,"code":0,"data":[{"rank":25,"calcTime":"2026-11-25"},{"rank":18,"calcTime":"2026-11-26"}]}`), nil
		case strings.Contains(path, "transaction/market/v1/trade_day"):
			return jsonResponse(`{"status_code":0,"data":{"trade_day_list":["2026-11-25","2026-11-26"]}}`), nil
		case strings.Contains(path, "limit_up/limit_up_pool"):
			if req.URL.Query().Get("date") == "20261126" {
				return jsonResponse(`{"status_code":0,"data":{"page":{"count":1},"info":[{"code":"600519","high_days":"3天2板","high_days_value":131075,"reason_type":"白酒+消费","first_limit_up_time":1795657800,"last_limit_up_time":1795658400,"limit_up_type":"换手板","order_amount":250000000,"latest":1650.0,"change_rate":10.0,"turnover_rate":1.2,"currency_value":2000000000000}]}}`), nil
			}
			return jsonResponse(`{"status_code":0,"data":{"page":{"count":1},"info":[]}}`), nil
		case strings.Contains(path, "stockinfo/gudong"):
			return jsonResponse(`{"code":0,"data":{"gudongrenshu":[{"date":"2026-09-30","gdrs":"182000","gdrshb":"-2.5","gj":"980"}],"shidagudong":[{"date":"2026-09-30","list":[{"gd":"茅台集团","cgs":"6.78亿股","zb":"54.07"}]}]}}`), nil
		case strings.Contains(path, "finance/basic"):
			return jsonResponse(`{"code":0,"data":{"lrb":{"OperatingRevenue":{"q3":[{"EndDate":20260930,"EndStr":"2026三季报","value":120000000000,"TBBD":12.5}]},"NPParentCompanyOwners":{"q3":[{"EndDate":20260930,"EndStr":"2026三季报","value":60800000000,"TBBD":11.2}]}}}}`), nil
		case strings.Contains(path, "finance/main"):
			return jsonResponse(`{"code":0,"data":{"data":{"ylnl":{"ROE":{"q3":[{"EndDate":20260930,"EndStr":"2026三季报","value":28.1}]}},"cwfx":{"ldbl":{"q3":[{"EndDate":20260930,"value":4.8}]}}}}}`), nil
		case strings.Contains(path, "api/security/ann"):
			return jsonResponse(`{"data":{"list":[{"art_code":"AN20261126","title_ch":"贵州茅台2026年分红实施公告","notice_date":"2026-11-26","columns":[{"column_name":"分红派息"}]}]}}`), nil
		case strings.Contains(path, "api/qt/stock/get"):
			return jsonResponse(`{"data":{"f116":1900000000000,"f127":"白酒","f128":"贵州"}}`), nil
		default:
			t.Fatalf("unexpected request: %s", req.URL)
			return nil, nil
		}
	})

	stock := StockByCode("600519")
	plate, err := feed.PlateAnalysis(t.Context(), stock.Code)
	if err != nil || plate.Primary == nil || plate.Primary.Name != "白酒" || plate.Primary.Change == nil || *plate.Primary.Change != 2.35 || len(plate.Concepts) != 2 || plate.Concepts[0].Name != "高股息" {
		t.Fatalf("unexpected plate analysis: %+v, err=%v", plate, err)
	}
	members, err := feed.BoardMembers(t.Context(), plate.Primary.Code, plate.Primary.Name)
	if err != nil || len(members) != 1 || members[0].Code != "600519" {
		t.Fatalf("unexpected board members: %+v, err=%v", members, err)
	}
	fund, err := feed.FundAnalysis(t.Context(), stock)
	if err != nil || fund.Today == nil || fund.Today.MarketRank != "12/5100" || fund.Today.FloatShare != "0.15%" || fund.StreakDays != 2 || len(fund.Margin) != 1 {
		t.Fatalf("unexpected fund analysis: %+v, err=%v", fund, err)
	}
	if len(fund.Intraday) != 2 || fund.Intraday[0].Date != "2026-11-26" || fund.Intraday[0].Time != "09:31" ||
		fund.Intraday[0].MainInflow == nil || *fund.Intraday[0].MainInflow != 45000000 ||
		fund.Intraday[0].MainOutflow == nil || *fund.Intraday[0].MainOutflow != 35000000 {
		t.Fatalf("unexpected fund intraday points: %+v", fund.Intraday)
	}
	dates, err := feed.BillboardDates(t.Context(), stock.Code)
	if err != nil || len(dates) != 1 || dates[0].Date != "2026-11-26" {
		t.Fatalf("unexpected billboard dates: %+v, err=%v", dates, err)
	}
	lhb, err := feed.StockBillboard(t.Context(), stock.Code, "2026-11-26")
	if err != nil || len(lhb.Ranges) != 1 || len(lhb.Ranges[0].BuySeats) != 1 || lhb.Ranges[0].BuySeats[0].HotMoney[0] != "章盟主" {
		t.Fatalf("unexpected stock billboard: %+v, err=%v", lhb, err)
	}
	seat, err := feed.SeatDetail(t.Context(), "1001", 1)
	if err != nil || seat.DeptCount == nil || *seat.DeptCount != 42 || len(seat.Trades) != 1 {
		t.Fatalf("unexpected seat detail: %+v, err=%v", seat, err)
	}
	hot, err := feed.StockHotRank(t.Context(), stock.Code)
	if err != nil || hot.Current == nil || hot.Current.Rank != 18 || *hot.Current.RankChange != 7 || len(hot.History) != 2 {
		t.Fatalf("unexpected hot rank: %+v, err=%v", hot, err)
	}
	limits, days, err := feed.StockLimitUpHistory(t.Context(), stock.Code, 20, nil, nil, nil)
	if err != nil || len(days) != 2 || len(limits) != 1 || limits[0].Boards != 2 || limits[0].BoardsText != "3天2板" {
		t.Fatalf("unexpected limit-up history: %+v, days=%v, err=%v", limits, days, err)
	}
	overview, err := feed.StockOverview(t.Context(), stock)
	if err != nil || overview.Profile.FullName == "" || len(overview.FinancePeriods) != 1 || len(overview.HolderGroups) != 1 || len(overview.RevenuePeriods) != 1 {
		t.Fatalf("unexpected overview: %+v, err=%v", overview, err)
	}
	notices, err := feed.StockNotices(t.Context(), stock.Code, 12)
	if err != nil || len(notices) != 1 || !strings.Contains(notices[0].URL, "AN20261126") {
		t.Fatalf("unexpected notices: %+v, err=%v", notices, err)
	}

	// Verify Eastmoney hot-rank failure gracefully falls back to Tonghuashun hourly hot list.
	fallbackFeed := publicTestFeed(t, func(req *http.Request) (*http.Response, error) {
		if req.URL.Host == "emappdata.eastmoney.com" {
			return &http.Response{StatusCode: http.StatusServiceUnavailable, Body: io.NopCloser(strings.NewReader("busy"))}, nil
		}
		return jsonResponse(`{"data":{"stock_list":[{"code":"600519","order":7,"hot_rank_chg":-2,"rate":88000,"tag":{"popularity_tag":"白酒龙头"}}]}}`), nil
	})
	fbHot, err := fallbackFeed.StockHotRank(t.Context(), stock.Code)
	if err != nil || fbHot.Source != "ths" || fbHot.Current == nil || fbHot.Current.Rank != 7 || fbHot.Current.Tag != "白酒龙头" {
		t.Fatalf("unexpected ths fallback hot rank: %+v, err=%v", fbHot, err)
	}
}

func TestDailyMainFlow(t *testing.T) {
	var gotSecIDs []string
	feed := publicTestFeed(t, func(req *http.Request) (*http.Response, error) {
		if req.URL.Host != "push2his.eastmoney.com" || req.URL.Path != "/api/qt/stock/fflow/daykline/get" {
			t.Fatalf("unexpected request: %s", req.URL)
		}
		secid := req.URL.Query().Get("secid")
		gotSecIDs = append(gotSecIDs, secid)
		switch secid {
		case "1.600519", "1.510300", "116.00700":
			return jsonResponse(`{"data":{"klines":[
				"2026-11-27,-99238944.0,-393239.0,99632176.0,-22303072.0,-76935872.0",
				"bad-date,100",
				"2026-11-26,not-a-number",
				"2026-11-25,125000000.0,0,0,0,0",
				"2026-11-27,-88000000.0,0,0,0,0"
			]}}`), nil
		default:
			return jsonResponse(`{"data":{"klines":[]}}`), nil
		}
	})

	cases := []struct {
		stock     Stock
		wantSecID string
	}{
		{StockByCode("600519"), "1.600519"},
		{Stock{Code: "510300", Name: "沪深300ETF", Exchange: "SH"}, "1.510300"},
		{Stock{Code: "00700.HK", Name: "腾讯控股", Exchange: "HK"}, "116.00700"},
	}
	for _, tc := range cases {
		rows, err := feed.DailyMainFlow(t.Context(), tc.stock)
		if err != nil {
			t.Fatalf("DailyMainFlow(%s) failed: %v", tc.stock.Code, err)
		}
		if len(rows) != 2 || rows[0].Date != "2026-11-25" || rows[0].MainNetIn != 125000000 ||
			rows[1].Date != "2026-11-27" || rows[1].MainNetIn != -88000000 {
			t.Fatalf("DailyMainFlow(%s) = %+v", tc.stock.Code, rows)
		}
	}
	if len(gotSecIDs) != 3 || gotSecIDs[0] != "1.600519" || gotSecIDs[1] != "1.510300" || gotSecIDs[2] != "116.00700" {
		t.Fatalf("unexpected secids: %v", gotSecIDs)
	}
	if _, err := feed.DailyMainFlow(t.Context(), Stock{Code: "000001", Exchange: "SZ"}); err == nil {
		t.Fatal("expected error for empty klines")
	}
}
