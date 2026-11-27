package main

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"swimupstream/internal/market"
	"swimupstream/internal/portfolio"
)

func TestStockSearchOpensDetailAndRestoresResults(t *testing.T) {
	stocks, err := market.Stocks(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	a := &app{ctx: t.Context(), market: marketPage{catalog: marketRead[[]market.Stock]{value: stocks}}}
	view := ui.NewTester(a.view, windowWidth, windowHeight)
	search := func(query string, enter bool) {
		t.Helper()
		a.market.query = query
		view.Frame()
		if enter {
			field, ok := view.AccessByRole(ui.RoleTextField, "股票代码或简称")
			if !ok {
				t.Fatal("search field missing")
			}
			view.ClickAt(field.Bounds.X+10, field.Bounds.Y+field.Bounds.H/2)
			view.Key(0, ui.KeyEnter)
		} else if err := view.Click("搜索"); err != nil {
			t.Fatal(err)
		}
	}
	back := func() {
		t.Helper()
		if err := view.Click("返回"); err != nil {
			t.Fatal(err)
		}
		if a.market.detail != nil {
			t.Fatal("detail is still open")
		}
	}
	for i, query := range []string{"601288", "农业银行"} {
		search(query, i == 1)
		if d := a.market.detail; d == nil || d.stock.Code != "601288" || !view.HasText("农业银行") {
			t.Fatalf("%s did not open the requested detail: %q", query, view.Texts())
		}
		back()
		if a.market.query != query {
			t.Fatalf("query lost on return: %q", a.market.query)
		}
	}
	search("建行农业银行都没有", false)
	if a.market.mode != marketLanding || !view.HasText("沪深港行情") || view.HasText("搜索结果") ||
		!view.HasText("没有匹配的股票") || a.market.detail != nil {
		t.Fatalf("failed search left landing page or missed error: mode=%v texts=%q", a.market.mode, view.Texts())
	}
	a.showStockSearch(nil, errors.New("连接失败"))
	view.Frame()
	if a.market.mode != marketLanding || view.HasText("搜索结果") || !view.HasText("证券搜索失败 · 连接失败") {
		t.Fatalf("search error left landing page: mode=%v texts=%q", a.market.mode, view.Texts())
	}
	search("银行", false)
	if len(a.market.matches) < 2 || a.market.detail != nil {
		t.Fatal("multiple results should require selection")
	}
	for _, size := range [][2]int{{windowWidth, windowHeight}, {minWindowWidth, minWindowHeight}} {
		view.SetSize(size[0], size[1])
		for _, item := range []struct {
			role  ui.Role
			label string
		}{
			{ui.RoleButton, "返回首页"},
			{ui.RoleTextField, "股票代码或简称"},
			{ui.RoleButton, "搜索"},
			{ui.RoleMenuButton, "搜索记录"},
			{ui.RoleButton, "打开详情"},
			{ui.RoleTable, "搜索结果明细"},
		} {
			node, ok := view.AccessByRole(item.role, item.label)
			if !ok || node.Offscreen || node.Bounds.H < controlHeight ||
				node.Bounds.X < 0 || node.Bounds.X+node.Bounds.W > float32(size[0]) ||
				node.Bounds.Y+node.Bounds.H > float32(size[1]) {
				t.Fatalf("%s out of bounds at %dx%d: %+v", item.label, size[0], size[1], node)
			}
		}
	}
	view.SetSize(windowWidth, windowHeight)
	first := a.market.matches[0]
	if err := view.Click(first.Code); err != nil {
		t.Fatal(err)
	}
	view.Key(0, ui.KeyEnter)
	if a.market.detail == nil || a.market.detail.stock.Code != first.Code {
		t.Fatalf("Enter did not open the selected row: %q", view.Texts())
	}
	back()
	if a.market.query != "银行" || a.market.mode != marketMatches || a.market.selected != 0 {
		t.Fatalf("result position lost: mode=%v selected=%d query=%q", a.market.mode, a.market.selected, a.market.query)
	}
	if err := view.Click("打开详情"); err != nil || a.market.detail == nil {
		t.Fatalf("open button failed: %v", err)
	}
	back()
	search("建行农业银行都没有", false)
	if a.market.mode != marketMatches || len(a.market.matches) < 2 || !view.HasText("没有匹配的股票") {
		t.Fatalf("failed search on results page did not preserve results and show error: mode=%v len=%d texts=%q",
			a.market.mode, len(a.market.matches), view.Texts())
	}
	if err := view.Click("返回首页"); err != nil {
		t.Fatal(err)
	}
	if a.market.mode != marketLanding || len(a.market.matches) != 0 || a.market.err != nil ||
		!view.HasText("沪深港行情") || view.HasText("搜索结果") || view.HasText("没有匹配的股票") {
		t.Fatalf("return home failed: mode=%v matches=%d err=%v texts=%q",
			a.market.mode, len(a.market.matches), a.market.err, view.Texts())
	}
	if !view.Focused("股票代码或简称") {
		t.Fatal("return home did not focus the search input")
	}
}

func TestMarketReadKeepsOnlyMatchingResult(t *testing.T) {
	old, cancel := context.WithCancel(t.Context())
	cancel()
	current, done := context.WithCancel(t.Context())
	defer done()
	read := marketRead[string]{value: "上一份", pending: current, at: time.Unix(10, 0)}
	if read.finish(old, "其他股票", nil, time.Unix(20, 0)) || read.value != "上一份" || !read.busy() {
		t.Fatal("obsolete response replaced the active result")
	}
	failed := errors.New("断网")
	if !read.finish(current, "", failed, time.Unix(21, 0)) || read.err != failed || read.value != "上一份" || read.at.Unix() != 10 {
		t.Fatalf("refresh dropped the last good result: %+v", read)
	}
	read.pending = current
	if !read.finish(current, "新数据", nil, time.Unix(22, 0)) || read.err != nil || read.value != "新数据" {
		t.Fatalf("retry failed: %+v", read)
	}
}

func TestHongKongDayChartBeforeCurrencyConfirmation(t *testing.T) {
	for _, size := range [][2]int{{windowWidth, windowHeight}, {minWindowWidth, minWindowHeight}} {
		t.Run(fmt.Sprintf("%dx%d", size[0], size[1]), func(t *testing.T) {
			a := &app{ctx: t.Context(), market: marketPage{query: "00700.HK"}}
			a.searchStocks()
			detail := a.market.detail
			if detail == nil || detail.stock.Code != "00700.HK" || !detail.needsCurrency() {
				t.Fatal("Hong Kong code did not open the detail before currency confirmation")
			}
			failure := errors.New("长桥连接失败")
			detail.security.err, detail.quote.err = failure, failure
			view := ui.NewTester(a.view, size[0], size[1])
			if !view.HasText("最新价（币种待确认）") || !view.HasText("—") {
				t.Fatalf("missing cold-start quote state: %q", view.Texts())
			}
			for _, label := range []string{"加自选", "提醒", "加持仓"} {
				button, ok := view.AccessByRole(ui.RoleButton, label)
				if !ok || !button.Disabled || button.Bounds.Y+button.Bounds.H > float32(size[1]) {
					t.Fatalf("expected visible disabled %s: %+v", label, button)
				}
			}
			day := time.Date(2026, 11, 24, 0, 0, 0, 0, market.Beijing)
			bars := []market.Bar{{At: day, Open: 430, High: 435, Low: 429, Close: 432}}
			detail.raw.value, detail.raw.at = bars, day
			slot := detail.chartSlot()
			slot.value, slot.at, slot.err = candleData(bars), day, failure
			view.Frame()
			if !view.HasText("日线报价（币种待确认）") || !view.HasText("432.0000") || !view.HasText("2026-11-24 北京时间") {
				t.Fatalf("missing dated daily fallback: %q", view.Texts())
			}
			view.Scroll(float32(size[0])/2, float32(size[1])-30, 0, 420)
			if _, ok := view.AccessByRole(ui.RoleImage, "日 K图"); !ok {
				t.Fatalf("last successful chart was not rendered: %q", view.Texts())
			}
			if retry, ok := view.AccessByRole(ui.RoleButton, "重试走势"); !ok || retry.Disabled {
				t.Fatalf("chart retry unavailable: %+v", retry)
			}
			detail.quote.value = market.Quote{
				Last: market.MinuteQuote{At: day.Add(14 * time.Hour), Price: 4_310_000}, Source: market.LongbridgeSource,
			}
			view.Scroll(float32(size[0])/2, float32(size[1])-30, 0, -420)
			view.Frame()
			if !view.HasText("431.0000") || !view.HasText("2026-11-24 14:00 北京时间") {
				t.Fatalf("refresh failure lost the timestamped quote: %q", view.Texts())
			}
			detail.stock.Currency = "HKD"
			view.Frame()
			if button, ok := view.AccessByRole(ui.RoleButton, "加持仓"); !ok || button.Disabled {
				t.Fatalf("confirmed currency did not enable actions: %+v", button)
			}
		})
	}
}

func TestQuoteSummaryUsesOneTradingDay(t *testing.T) {
	at := time.Date(2026, 11, 24, 13, 34, 0, 0, market.Beijing)
	bars := []market.Bar{{At: at.AddDate(0, 0, -1), Close: 7.83}}
	quote := market.Quote{PreviousClose: 78_300, Minutes: []market.MinuteQuote{{At: at, Price: 78_800}}}
	got := quoteSummary(quote, bars)
	if got.bar != nil || got.price == nil || *got.price != 7.88 || !got.at.Equal(at) {
		t.Fatalf("summary mixes trading dates: %+v", got)
	}
	change, percent := got.change()
	if math.Abs(*change-0.05) > 1e-8 || scalar(percent, "%", true) != "+0.64%" {
		t.Fatalf("wrong change: %v %v", *change, *percent)
	}
	bars = append(bars, market.Bar{At: at, Close: 7.92})
	if after := quoteSummary(market.Quote{}, bars); !after.closingBar || *after.price != 7.92 {
		t.Fatalf("daily fallback missing: %+v", after)
	}
}

func sampleStockBars(now time.Time) []market.Bar {
	var bars []market.Bar
	for day := -425; day <= 0; day++ {
		at := now.AddDate(0, 0, day)
		if at.Weekday() == time.Sunday || at.Weekday() == time.Saturday {
			continue
		}
		progress := float64(day+425) / 425
		base := 7.6 - 1.12*math.Sin(progress*math.Pi) + progress*0.26
		opened := base + 0.11*math.Sin(float64(day)/6)
		closed := opened + 0.07*math.Sin(float64(day)*1.49)
		volume := 1.7e6 + 1.2e6*math.Pow(math.Sin(float64(day)*2.14), 4)
		amount, previous, turnover := volume*closed, closed-0.05, 0.09
		bars = append(bars, market.Bar{
			At: at, Open: opened, Close: closed, High: max(opened, closed) + 0.05, Low: min(opened, closed) - 0.04,
			Volume: &volume, Amount: &amount, PreviousClose: &previous, Turnover: &turnover,
		})
	}
	return bars
}

func stockDetailFixture(t *testing.T) *app {
	t.Helper()
	now := time.Date(2026, 11, 24, 13, 34, 0, 0, market.Beijing)
	stock := market.Stock{Code: "601288", Name: "农业银行", Exchange: "SH", Listed: "2010-07-15"}
	watch, err := market.OpenWatch(filepath.Join(t.TempDir(), "watch.json"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { watch.Close() })
	a := &app{ctx: t.Context(), market: marketPage{watch: watch}}
	a.openStock(&a.market.stockBrowser, stock)
	d := a.market.detail
	bars := sampleStockBars(now)
	d.chartSlot().value = candleData(bars)
	d.chartSlot().at = now
	d.raw.value, d.raw.at = bars[len(bars)-1:], now
	d.quote = marketRead[market.Quote]{at: now, value: market.Quote{
		PreviousClose: 78_300, Minutes: []market.MinuteQuote{{At: now, Price: 78_800}},
	}}
	d.sectors = marketRead[[]market.Sector]{at: now, value: []market.Sector{{Name: "银行", Kind: "行业", Code: "BK0475"}}}
	return a
}

func TestStockDetailChartAtBothWindowSizes(t *testing.T) {
	for _, size := range [][2]int{{windowWidth, windowHeight}, {minWindowWidth, minWindowHeight}} {
		t.Run(fmt.Sprintf("%dx%d", size[0], size[1]), func(t *testing.T) {
			a := stockDetailFixture(t)
			d := a.market.detail
			w, h := float32(size[0]), float32(size[1])
			view := ui.NewTester(a.view, size[0], size[1])
			back, ok := view.AccessByRole(ui.RoleButton, "返回")
			if !ok || back.Bounds.Y+back.Bounds.H > h || !view.HasText("7.88") {
				t.Fatalf("header is not usable at %v: %+v %q", size, back, view.Texts())
			}
			if size[0] == windowWidth {
				plot, ok := view.AccessByRole(ui.RoleImage, "日 K图")
				if !ok {
					t.Fatal("chart is not visible")
				}
				view.ClickAt(plot.Bounds.X+plot.Bounds.W/2, plot.Bounds.Y+plot.Bounds.H/2)
				view.Key(0, ui.KeyLeft)
				if d.cursor < 0 {
					t.Fatal("chart has no keyboard cursor")
				}
				if period, ok := view.AccessByRole(ui.RoleTab, "5 分"); !ok || period.Bounds.Y+period.Bounds.H > h-spaceXL {
					t.Fatalf("period controls overflow default window: %+v", period)
				}
			}
			view.Scroll(w/2, h-30, 0, 850)
			plot, ok := view.AccessByRole(ui.RoleImage, "日 K图")
			if !ok || plot.Bounds.W <= 0 {
				t.Fatalf("chart missing: %q", view.Texts())
			}
			if err := view.Click("5 分"); err != nil {
				t.Fatal(err)
			}
			if d.period != fiveMinuteChart {
				t.Fatalf("period=%v, want five minutes", d.period)
			}
			view.Scroll(w/2, h-30, 0, 850)
			if err := view.Click("周 K"); err != nil {
				t.Fatal(err)
			}
			if d.period != weekChart {
				t.Fatalf("period=%v, want week", d.period)
			}
			view.Scroll(w/2, h-30, 0, 850)
			if err := view.Click("恢复默认"); err != nil {
				t.Fatal(err)
			}
			if d.period != dayChart || !d.indicators.macd || !d.indicators.ma[3] || d.adjust != market.ForwardAdjusted {
				t.Fatal("default chart settings were not restored")
			}
		})
	}
}

func TestStockDetailCandleZoomAtBothWindowSizes(t *testing.T) {
	for _, size := range [][2]int{{windowWidth, windowHeight}, {minWindowWidth, minWindowHeight}} {
		t.Run(fmt.Sprintf("%dx%d", size[0], size[1]), func(t *testing.T) {
			a := stockDetailFixture(t)
			d := a.market.detail
			points := d.chartSlot().value.points
			total := len(points)
			if total <= defaultCandleCount {
				t.Fatal("chart discarded the older candles")
			}
			view := ui.NewTester(a.view, size[0], size[1])
			w, h := float32(size[0]), float32(size[1])
			if size[0] == minWindowWidth {
				view.Scroll(w/2, h-30, 0, 90)
			}
			assertRange := func(count, end int) {
				t.Helper()
				want := fmt.Sprintf("%d 根 · %s", count, chartDate(points[end-1].bar.At, dayChart))
				if _, ok := view.Find(want); !ok {
					t.Fatalf("expected %q, got %q", want, view.Texts())
				}
			}
			assertButton := func(label string, disabled bool) {
				t.Helper()
				button, ok := view.AccessByRole(ui.RoleButton, label)
				if !ok || button.Disabled != disabled || (!disabled && !button.Focusable) || button.Bounds.H < fieldHeight {
					t.Fatalf("%s disabled=%t: %+v", label, disabled, button)
				}
			}
			click := func(label string) {
				t.Helper()
				if err := view.Click(label); err != nil {
					t.Fatal(err)
				}
			}
			const zoomIn, zoomOut = "放大 K 线", "缩小 K 线"
			assertRange(240, total)
			assertButton(zoomIn, false)
			assertButton(zoomOut, false)
			click(zoomIn)
			assertRange(192, total)
			click(zoomOut)
			assertRange(240, total)

			view.Pinch(w/2, 42, 2)
			assertRange(240, total)
			plot, ok := view.AccessByRole(ui.RoleImage, "日 K图")
			if !ok || plot.Bounds.H <= 0 {
				t.Fatalf("chart is not reachable at %v: %+v", size, plot)
			}
			x := plot.Bounds.X + chartLeft + (plot.Bounds.W-chartLeft-chartRight)/2
			y := plot.Bounds.Y + plot.Bounds.H/2
			view.Pinch(x, y, 2)
			assertRange(120, total-60)
			view.Pinch(x, y, 0.5)
			assertRange(240, total)
			view.Pinch(x, y, 1.002)
			assertRange(240, total)
			view.Pinch(x, y, 1.002)
			assertRange(239, total)
			view.Pinch(x, y, 0.125)
			assertRange(total, total)
			assertButton(zoomOut, true)
			view.Pinch(x, y, 1024)
			assertButton(zoomIn, true)
			click(zoomOut)
			assertButton(zoomIn, false)
			click(zoomIn)
			assertButton(zoomIn, true)

			view.Scroll(w/2, h-30, 0, 850)
			click("恢复默认")
			view.Scroll(w/2, h-30, 0, -850)
			assertRange(240, total)
		})
	}
}

func TestStockDetailCandlePanAtBothWindowSizes(t *testing.T) {
	for _, size := range [][2]int{{windowWidth, windowHeight}, {minWindowWidth, minWindowHeight}} {
		t.Run(fmt.Sprintf("%dx%d", size[0], size[1]), func(t *testing.T) {
			a := stockDetailFixture(t)
			d := a.market.detail
			points := d.chartSlot().value.points
			total := len(points)
			view := ui.NewTester(a.view, size[0], size[1])
			w, h := float32(size[0]), float32(size[1])
			if size[0] == minWindowWidth {
				view.Scroll(w/2, h-30, 0, 120)
			}
			assertRange := func(count, end int) {
				t.Helper()
				want := fmt.Sprintf("%d 根 · %s", count, chartDate(points[end-1].bar.At, dayChart))
				if _, ok := view.Find(want); !ok {
					t.Fatalf("expected %q, got %q", want, view.Texts())
				}
			}
			plot, ok := view.AccessByRole(ui.RoleImage, "日 K图")
			if !ok || plot.Bounds.H <= 0 {
				t.Fatalf("chart is not reachable at %v: %+v", size, plot)
			}
			plotWidth := plot.Bounds.W - chartLeft - chartRight
			x := plot.Bounds.X + chartLeft + plotWidth/2
			y := plot.Bounds.Y + plot.Bounds.H/2
			assertRange(240, total)

			// Dragging right pulls older candles into view; dragging left returns toward latest.
			step := plotWidth / 8 // 30 candles when showing 240 candles
			view.Press(x, y)
			view.Move(x+step, y)
			view.Release(x+step, y)
			assertRange(240, total-30)

			// Secondary button drag must not pan.
			view.PressButton(1, x, y)
			view.Move(x+step, y)
			view.ReleaseButton(1, x+step, y)
			assertRange(240, total-30)

			// Dragging far right clamps at the oldest loaded candle; far left clamps at latest.
			view.Press(x, y)
			view.Move(x+plotWidth*2, y)
			view.Release(x+plotWidth*2, y)
			assertRange(240, 240)

			view.Press(x, y)
			view.Move(x-plotWidth*2, y)
			view.Release(x-plotWidth*2, y)
			assertRange(240, total)

			// Horizontal scroll over the plot pans; vertical scroll and outside scroll do not.
			view.Scroll(w/2, 42, -step, 0)
			assertRange(240, total)
			view.Scroll(x, y, -step, 4)
			assertRange(240, total-30)
			view.Scroll(x, y, step/2, 0)
			assertRange(240, total-15)
			beforeY := plot.Bounds.Y
			view.Scroll(x, y, 0, 30)
			assertRange(240, total-15)
			if size[0] == minWindowWidth {
				scrolled, _ := view.AccessByRole(ui.RoleImage, "日 K图")
				if scrolled.Bounds.Y >= beforeY {
					t.Fatalf("vertical scroll over chart did not scroll detail page: before=%v after=%v", beforeY, scrolled.Bounds.Y)
				}
				view.Scroll(w/2, h/2, 0, -30)
			}

			// Panning scales with zoomed candle count and stops when all candles are visible.
			view.Pinch(x, y, 2)
			assertRange(120, total-75)
			view.Press(x, y)
			view.Move(x+plotWidth/4, y) // 30 candles at 120 visible
			view.Release(x+plotWidth/4, y)
			assertRange(120, total-105)

			// Keyboard arrows pan one candle at the visible edges.
			view.ClickAt(x, y)
			d.cursor = 0
			view.Key(0, ui.KeyLeft)
			assertRange(120, total-106)
			if d.cursor != 0 {
				t.Fatalf("cursor=%d after left-edge pan, want 0", d.cursor)
			}
			d.cursor = 119
			view.Key(0, ui.KeyRight)
			assertRange(120, total-105)
			if d.cursor != 119 {
				t.Fatalf("cursor=%d after right-edge pan, want 119", d.cursor)
			}

			view.Pinch(x, y, 0.125)
			assertRange(total, total)
			view.Press(x, y)
			view.Move(x+step, y)
			view.Release(x+step, y)
			assertRange(total, total)

			view.Scroll(w/2, h-30, 0, 850)
			if err := view.Click("恢复默认"); err != nil {
				t.Fatal(err)
			}
			view.Scroll(w/2, h-30, 0, -850)
			assertRange(240, total)
		})
	}
}

func TestStockChartAggregationAndIndicators(t *testing.T) {
	at := time.Date(2026, 11, 24, 10, 30, 0, 0, market.Beijing)
	volume := 50.0
	bars := []market.Bar{
		{At: at, Open: 7.1, High: 7.5, Low: 7.0, Close: 7.4, Volume: &volume},
		{At: at.Add(time.Hour), Open: 7.4, High: 7.6, Low: 7.3, Close: 7.5, Volume: &volume},
		{At: at.Add(210 * time.Minute), Open: 7.2, High: 7.3, Low: 7.0, Close: 7.1},
		{At: at.AddDate(0, 0, 1), Open: 7.0, High: 7.1, Low: 6.9, Close: 7.1},
	}
	sessions := aggregateBars(bars, func(at time.Time) (int, bool) {
		return minuteBucket(at, 120, "")
	})
	if len(sessions) != 3 || sessions[0].Open != 7.1 || sessions[0].High != 7.6 || sessions[0].Low != 7.0 ||
		sessions[0].Close != 7.5 || *sessions[0].Volume != 100 || sessions[1].Volume != nil {
		t.Fatalf("incorrect aggregates: %+v", sessions)
	}
	years := aggregateBars([]market.Bar{bars[0], bars[1], {At: at.AddDate(1, 0, 0), Open: 8, Close: 9}}, func(at time.Time) (int, bool) {
		return at.Year(), true
	})
	if len(years) != 2 || years[0].Close != 7.5 || years[1].Open != 8 {
		t.Fatalf("incorrect year groups: %+v", years)
	}
	var days []market.Bar
	for i := range 7 {
		days = append(days, market.Bar{At: at.AddDate(0, 0, i), Close: 7.5})
	}
	if five := fiveDayData(days, ""); five.sessions != 5 || !five.points[0].bar.At.Equal(days[2].At) {
		t.Fatalf("five-day chart has the wrong dates: %+v", five)
	}
	var minutes []market.Bar
	for _, open := range []time.Time{at.Add(-time.Hour), at.Add(150 * time.Minute)} {
		for offset := 5; offset <= 120; offset += 5 {
			minutes = append(minutes, market.Bar{
				At: open.Add(time.Duration(offset) * time.Minute), Open: 7, High: 8, Low: 6, Close: 7,
				Volume: &volume,
			})
		}
	}
	periods := minuteCharts(minutes, "")
	for i, count := range []int{2, 4, 8, 16, 48} {
		points := periods[twoHourChart+i].points
		if len(points) != count || *points[0].bar.Volume != float64(48/count)*volume {
			t.Fatalf("%s groups split a market session: count=%d", chartPeriods[twoHourChart+i], len(points))
		}
	}
	flat := make([]market.Bar, 65)
	for i := range flat {
		flat[i].Close, flat[i].Volume = 10, &volume
	}
	flat[63].Volume = nil
	flat[64].Close = 11
	values := calculateIndicators(flat)
	last := values[64]
	wantDiff := 2.0/13 - 2.0/27
	if !math.IsNaN(values[0].ma[0]) || values[59].ma[3] != 10 ||
		last.ma[0] != 10.2 || last.boll != 10.05 || !math.IsNaN(last.volumeMA) ||
		math.Abs(last.dif-wantDiff) > 1e-12 || math.Abs(last.histogram-1.6*wantDiff) > 1e-12 {
		t.Fatalf("incorrect indicators: %+v", last)
	}
}

func TestStockFavoritesAndAlertEditor(t *testing.T) {
	a := stockDetailFixture(t)
	view := ui.NewTester(a.view, minWindowWidth, minWindowHeight)
	click := func(label string) {
		t.Helper()
		if err := view.Click(label); err != nil {
			t.Fatal(err)
		}
	}
	click("加自选")
	if !a.market.watch.Entry("601288").Favorite || !view.HasText("✓ 已自选") {
		t.Fatal("favorite state was not saved")
	}
	click("提醒")
	if !view.HasText("价格提醒") {
		t.Fatal("price alert editor is missing")
	}
	d := a.market.detail
	d.alertInput[market.AlertAbove] = "8.125"
	view.Frame()
	click("保存")
	if !d.editingAlerts || d.alertFormError == "" {
		t.Fatal("invalid threshold passed validation")
	}
	d.alertInput[market.AlertAbove] = "8.12"
	view.Frame()
	click("保存")
	if d.editingAlerts || a.market.watch.Entry("601288").Rules[market.AlertAbove].Target != 81_200 {
		t.Fatal("price rule was not saved")
	}
	click("自选")
	list, ok := view.AccessByRole(ui.RoleTable, "自选明细")
	if !ok || list.Bounds.H <= 0 || list.Bounds.Y+list.Bounds.H > minWindowHeight ||
		!view.HasText("农业银行") || view.HasText("返回") || view.HasText("搜索") {
		t.Fatalf("favorite list is not usable at the minimum window size: %+v %q", list, view.Texts())
	}
	if _, ok := view.AccessByRole(ui.RoleButton, "打开详情"); ok {
		t.Fatal("the favorite list should open details directly on row click")
	}
	click("601288")
	favorite := a.favorites.detail
	if favorite == nil || favorite.stock.Code != "601288" || !view.HasText("✓ 已自选") {
		t.Fatalf("clicking a favorite did not open its detail: %q", view.Texts())
	}
	click("行情")
	if a.market.detail != d || !view.HasText("✓ 已自选") {
		t.Fatalf("switching tabs lost the market detail: %q", view.Texts())
	}
	click("自选")
	click("返回")
	row, ok := view.AccessByRole(ui.RoleRow, "农业银行 601288")
	if a.favorites.detail != nil || favorite.scope.Err() != context.Canceled || d.scope.Err() != nil ||
		!ok || !row.Selected || !row.Focused || !view.HasText("农业银行") {
		t.Fatalf("returning from a favorite did not restore focus on its row: ok=%v row=%+v texts=%q", ok, row, view.Texts())
	}
	view.Key(0, ui.KeyEnter)
	if a.favorites.detail == nil || a.favorites.detail.stock.Code != "601288" {
		t.Fatalf("Enter did not reopen the focused favorite: %q", view.Texts())
	}
	click("✓ 已自选")
	click("返回")
	if !view.HasText("暂无自选股票") || a.market.watch.Entry("601288").Rules[market.AlertAbove].Target != 81_200 {
		t.Fatalf("removing the favorite did not preserve its price alert: %q", view.Texts())
	}
}

func TestFavoritesTabOpeningPriceAndChangeAtBothWindowSizes(t *testing.T) {
	watch, err := market.OpenWatch(filepath.Join(t.TempDir(), "watch.json"))
	if err != nil {
		t.Fatal(err)
	}
	defer watch.Close()
	now := time.Now().In(market.Beijing).Truncate(time.Minute)
	oldTime := now.AddDate(0, 0, -1)
	stocks := []market.Stock{
		{Code: "000001", Name: "平安银行", Exchange: "SZ"},
		{Code: "00700.HK", Name: "腾讯控股", Exchange: "HK", Currency: "HKD"},
		{Code: "600000", Name: "浦发银行", Exchange: "SH"},
		{Code: "601288", Name: "农业银行", Exchange: "SH"},
		{Code: "601398", Name: "工商银行", Exchange: "SH"},
	}
	for _, stock := range stocks {
		if err := watch.Update(market.WatchEntry{Stock: stock, Favorite: true}); err != nil {
			t.Fatal(err)
		}
	}
	a := &app{ctx: t.Context(), tab: favoritesTab, market: marketPage{watch: watch}}
	instruments := make([]market.Instrument, len(stocks))
	for i, stock := range stocks {
		instruments[i] = stock.Instrument()
	}
	mergeMenuQuoteFixtures(&a.menuBar, instruments, []quoteResult{
		{quote: market.Quote{PreviousClose: 120_000, Open: 100_000, Last: market.MinuteQuote{Price: 112_500, At: now}}},
		{quote: market.Quote{PreviousClose: 3_950_000, Open: 4_000_000, Last: market.MinuteQuote{Price: 4_100_000, At: now}}},
		{quote: market.Quote{PreviousClose: 90_000, Open: 125_000, Last: market.MinuteQuote{Price: 100_000, At: now}}},
		{quote: market.Quote{PreviousClose: 80_000, Open: 80_000, Last: market.MinuteQuote{Price: 80_000, At: now}}},
		{quote: market.Quote{PreviousClose: 170_000, Open: 180_000, Last: market.MinuteQuote{Price: 190_000, At: oldTime}}},
	})
	// Simulate a partial refresh failure on 00700.HK while keeping today's quote.
	mergeMenuQuoteFixtures(&a.menuBar, instruments, []quoteResult{
		{quote: market.Quote{PreviousClose: 120_000, Open: 100_000, Last: market.MinuteQuote{Price: 112_500, At: now}}},
		{err: errors.New("长桥行情读取失败")},
		{quote: market.Quote{PreviousClose: 90_000, Last: market.MinuteQuote{Price: 100_000, At: now}}},
		{quote: market.Quote{PreviousClose: 80_000, Open: 80_000, Last: market.MinuteQuote{Price: 80_000, At: now}}},
		{quote: market.Quote{PreviousClose: 170_000, Open: 180_000, Last: market.MinuteQuote{Price: 190_000, At: oldTime}}},
	})

	view := ui.NewTester(a.view, windowWidth, windowHeight)
	for _, size := range [][2]int{{windowWidth, windowHeight}, {minWindowWidth, minWindowHeight}} {
		view.SetSize(size[0], size[1])
		table, ok := view.AccessByRole(ui.RoleTable, "自选明细")
		if !ok || table.Offscreen || table.Bounds.H <= 0 || table.Bounds.X+table.Bounds.W > float32(size[0]) ||
			table.Bounds.Y+table.Bounds.H > float32(size[1]) {
			t.Fatalf("favorites table out of bounds at %dx%d: %+v", size[0], size[1], table)
		}
		for _, header := range []string{"代码", "简称", "交易所", "开盘价", "涨跌幅"} {
			bounds, found := view.Find(header)
			if !found || bounds.W <= 0 || bounds.X < table.Bounds.X || bounds.X+bounds.W > table.Bounds.X+table.Bounds.W ||
				bounds.Y < table.Bounds.Y || bounds.Y+bounds.H > table.Bounds.Y+table.Bounds.H {
				t.Fatalf("header %q outside table at %dx%d: bounds=%+v table=%+v", header, size[0], size[1], bounds, table.Bounds)
			}
		}
		refresh, ok := view.AccessByRole(ui.RoleButton, "刷新")
		if !ok || refresh.Disabled || refresh.Offscreen || refresh.Bounds.X+refresh.Bounds.W > float32(size[0]) {
			t.Fatalf("refresh button unusable at %dx%d: %+v", size[0], size[1], refresh)
		}
		for _, want := range []string{
			"5 只股票 · 1 只证券行情更新失败",
			"10 元", "-6.25%",
			"400 港元", "+3.80%", now.Format("01-02 15:04"),
			"12.5 元", "+11.11%",
			"8 元", "0.00%",
		} {
			if !view.HasText(want) {
				t.Fatalf("missing %q at %dx%d in %q", want, size[0], size[1], view.Texts())
			}
		}
		open, _ := view.Find("10 元")
		change, _ := view.Find("-6.25%")
		if open.W <= 0 || change.W <= 0 || open.X+open.W >= change.X ||
			change.X+change.W > table.Bounds.X+table.Bounds.W {
			t.Fatalf("opening price and change cells misaligned at %dx%d: open=%+v change=%+v table=%+v",
				size[0], size[1], open, change, table.Bounds)
		}
		// Ensure opening-price changes and previous-day opening price are not shown.
		for _, unintended := range []string{"+12.50%", "+2.50%", "-20.00%", "18 元", "+5.56%"} {
			if view.HasText(unintended) {
				t.Fatalf("unexpected %q at %dx%d in %q", unintended, size[0], size[1], view.Texts())
			}
		}
		if err := view.Click("+3.80%"); err != nil {
			t.Fatalf("click favorite row at %dx%d: %v", size[0], size[1], err)
		}
		if a.favorites.detail == nil || a.favorites.detail.stock.Code != "00700.HK" || !view.HasText("最新价（港元）") {
			t.Fatalf("clicking a favorite quote cell did not open its detail at %dx%d: %q", size[0], size[1], view.Texts())
		}
		if err := view.Click("返回"); err != nil {
			t.Fatalf("return from favorite detail at %dx%d: %v", size[0], size[1], err)
		}
		if row, ok := view.AccessByRole(ui.RoleRow, "腾讯控股 00700.HK"); !ok || !row.Selected || !row.Focused {
			t.Fatalf("returning from favorite detail at %dx%d lost row focus: ok=%v row=%+v", size[0], size[1], ok, row)
		}
	}

	// Scroll to verify the last row with yesterday's quote hides yesterday's open but still shows previous-close change and stale timestamp.
	table, _ := view.AccessByRole(ui.RoleTable, "自选明细")
	view.Scroll(table.Bounds.X+60, table.Bounds.Y+60, 0, 400)
	for _, want := range []string{"601398", "—", "+11.76%", oldTime.Format("01-02 15:04")} {
		if !view.HasText(want) {
			t.Fatalf("missing stale row text %q after scroll: %q", want, view.Texts())
		}
	}

	// Loading state disables refresh and displays progress.
	a.menuBar.refreshing = true
	view.Frame()
	refresh, ok := view.AccessByRole(ui.RoleButton, "刷新")
	if !ok || !refresh.Disabled || !view.HasText("5 只股票 · 正在更新行情…") {
		t.Fatalf("missing loading state: button=%+v texts=%q", refresh, view.Texts())
	}
	a.menuBar.refreshing = false

	// Watch error state shows retry action.
	a.market.watchError = errors.New("无法读取自选和提醒")
	view.Frame()
	if retry, ok := view.AccessByRole(ui.RoleButton, "重试"); !ok || retry.Disabled || !view.HasText("无法读取自选和提醒") {
		t.Fatalf("missing watch error recovery: retry=%+v texts=%q", retry, view.Texts())
	}
}

func TestAddHoldingFromStockDetail(t *testing.T) {
	for _, tc := range []struct{ tab, width, height int }{
		{marketTab, windowWidth, windowHeight},
		{favoritesTab, minWindowWidth, minWindowHeight},
	} {
		t.Run(fmt.Sprintf("%dx%d", tc.width, tc.height), func(t *testing.T) {
			a := stockDetailFixture(t)
			d := a.market.detail
			dir := t.TempDir()
			a.settings.path = filepath.Join(dir, "settings.json")
			rate, err := portfolio.ParseFeeRate("0.025")
			if err != nil {
				t.Fatal(err)
			}
			if err := a.settings.saveFile(settingsFile{FeeRate: rate.String()}); err != nil {
				t.Fatal(err)
			}
			ledger, err := portfolio.Open(filepath.Join(dir, "trades.json"))
			if err != nil {
				t.Fatal(err)
			}
			defer ledger.Close()
			a.portfolio.ledger = ledger
			a.tab = tc.tab
			if tc.tab == favoritesTab {
				a.favorites.detail = d
			}
			view := ui.NewTester(a.view, tc.width, tc.height)
			click := func(label string) {
				t.Helper()
				if err := view.Click(label); err != nil {
					t.Fatalf("click %q: %v\n%q", label, err, view.Texts())
				}
			}
			click("加持仓")
			f := &a.portfolio.form
			if !view.HasText("新增成交") || f.code != d.stock.Code || f.side != portfolio.Buy || f.price != "" {
				t.Fatalf("wrong defaults for the trade editor: %+v", f)
			}
			if _, ok := view.AccessByRole(ui.RoleTextField, "手续费（元）"); ok {
				t.Fatal("add holding should not expose a manual fee field")
			}
			view.Key(0, ui.KeyEscape)
			if a.portfolio.editing || len(ledger.Trades()) != 0 || a.tab != tc.tab {
				t.Fatal("Escape should close the form and keep the stock detail open")
			}
			click("加持仓")
			click("保存成交")
			if !view.HasText("成交数量必须是正整数") || len(ledger.Trades()) != 0 {
				t.Fatal("an incomplete trade should stay in the editor")
			}
			for _, field := range [][2]string{{"数量（股 / 份）", "1000"}, {"成交价（元）", "10"}} {
				input, ok := view.AccessByRole(ui.RoleTextField, field[0])
				if !ok || input.Bounds.H <= 0 {
					t.Fatalf("form field not visible: %s", field[0])
				}
				view.ClickAt(input.Bounds.X+input.Bounds.W/2, input.Bounds.Y+input.Bounds.H/2)
				view.Type(field[1])
			}
			click("保存成交")
			trades := ledger.Trades()
			if len(trades) != 1 || trades[0].Instrument != d.stock.Instrument() || trades[0].Side != portfolio.Buy ||
				trades[0].Name != d.stock.Name || trades[0].Quantity != 1000 || trades[0].Price != 100_000 || trades[0].Fee != 25_000 {
				t.Fatalf("unexpected saved trade: %+v", trades)
			}
			if a.tab != tc.tab || !view.HasText("已保存成交") {
				t.Fatalf("missing confirmation in stock detail: %q", view.Texts())
			}
			click("持仓")
			if !view.HasText(d.stock.Name) || !view.HasText("10.0025") {
				t.Fatalf("saved trade did not appear in holdings: %q", view.Texts())
			}
		})
	}
}

type recordedNotification struct {
	id, title, body string
}

type fakeAlertNotifier struct {
	mu     sync.Mutex
	shown  chan recordedNotification
	closed []string
}

func newFakeAlertNotifier() *fakeAlertNotifier {
	return &fakeAlertNotifier{shown: make(chan recordedNotification, 32)}
}

func (f *fakeAlertNotifier) Show(_ context.Context, id, title, body string) error {
	f.shown <- recordedNotification{id: id, title: title, body: body}
	return nil
}

func (f *fakeAlertNotifier) Close(id string) {
	f.mu.Lock()
	f.closed = append(f.closed, id)
	f.mu.Unlock()
}

func (f *fakeAlertNotifier) wasClosed(id string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, item := range f.closed {
		if item == id {
			return true
		}
	}
	return false
}

func TestOpeningPricePercentAlertsAndRepeatingNotifications(t *testing.T) {
	for _, size := range [][2]int{{windowWidth, windowHeight}, {minWindowWidth, minWindowHeight}} {
		t.Run(fmt.Sprintf("%dx%d", size[0], size[1]), func(t *testing.T) {
			a := stockDetailFixture(t)
			d := a.market.detail
			notifier := newFakeAlertNotifier()
			a.market.notifier = notifier
			a.market.repeatEvery = 20 * time.Millisecond

			view := ui.NewTester(a.view, size[0], size[1])
			click := func(label string) {
				t.Helper()
				if err := view.Click(label); err != nil {
					t.Fatalf("click %q: %v\n%q", label, err, view.Texts())
				}
			}

			click("提醒")
			for _, label := range []string{"取消", "保存"} {
				btn, ok := view.AccessByRole(ui.RoleButton, label)
				if !ok || btn.Offscreen || btn.Bounds.Y+btn.Bounds.H > float32(size[1]) {
					t.Fatalf("%s button out of bounds at %v: %+v", label, size, btn)
				}
			}

			// Validate invalid open-% inputs and Escape/Cancel recovery.
			for _, bad := range [][2]string{
				{"0", "较今开涨的幅度须大于 0"},
				{"1.234", "最多 2 位小数"},
			} {
				d.openAlertInput[market.AlertAbove] = bad[0]
				view.Frame()
				click("保存")
				if !d.editingAlerts || !strings.Contains(d.alertFormError, bad[1]) {
					t.Fatalf("expected error %q, got %q", bad[1], d.alertFormError)
				}
			}
			d.openAlertInput[market.AlertAbove] = ""
			d.openAlertInput[market.AlertBelow] = "100"
			view.Frame()
			click("保存")
			if !d.editingAlerts || !strings.Contains(d.alertFormError, "小于 100%") {
				t.Fatalf("expected <100%% error, got %q", d.alertFormError)
			}

			// Save both a price rule and an opening-price percentage rule.
			d.alertInput[market.AlertBelow] = "7.50"
			d.openAlertInput[market.AlertAbove] = "5"
			d.openAlertInput[market.AlertBelow] = "3.5"
			view.Frame()
			click("保存")
			entry := a.market.watch.Entry("601288")
			if d.editingAlerts || entry.Rules[market.AlertBelow].Target != 75_000 ||
				entry.OpenRules[market.AlertAbove].Target != 50_000 ||
				entry.OpenRules[market.AlertBelow].Target != 35_000 {
				t.Fatalf("rules were not saved: %+v", entry)
			}

			now := time.Date(2026, 11, 25, 14, 3, 0, 0, market.Beijing)
			// Quote without opening price warns without firing open-% rule.
			a.applyAlertQuotes([]market.Stock{d.stock}, []quoteResult{{
				quote: market.Quote{Last: market.MinuteQuote{At: now, Price: 120_000}},
			}}, now)
			if a.market.alertError == nil || !strings.Contains(a.market.alertError.Error(), "暂无今日开盘价") {
				t.Fatalf("missing open warning not reported: %v", a.market.alertError)
			}

			// Fresh quote +5.20% vs open (10.52 vs 10.00) triggers upward open-% rule and repeats until acknowledged.
			a.applyAlertQuotes([]market.Stock{d.stock}, []quoteResult{{
				quote: market.Quote{Open: 100_000, Last: market.MinuteQuote{At: now, Price: 105_200}},
			}}, now)
			waitNext := func() recordedNotification {
				t.Helper()
				select {
				case got := <-notifier.shown:
					return got
				case <-time.After(time.Second):
					t.Fatal("timed out waiting for alert notification")
					return recordedNotification{}
				}
			}
			first := waitNext()
			second := waitNext() // Repeat fires automatically because user has not clicked "我知道了".
			wantID := alertNotificationID("601288", market.AlertID{Kind: market.OpenPercentRule, Direction: market.AlertAbove})
			if first.id != wantID || second.id != wantID || first.title != "农业银行 · 价格提醒" ||
				!strings.Contains(first.body, "较今开涨 5%（+5.20%）· 报价 10.52 元 · 今开 10.00 元 · 14:03 北京时间") {
				t.Fatalf("unexpected notifications: first=%+v second=%+v", first, second)
			}

			// Open modal: verify triggered state and in-app / system "我知道了" acknowledgement stops repeating.
			click("提醒")
			if size[0] == minWindowWidth {
				view.Scroll(float32(size[0])/2, float32(size[1])/2, 0, 260)
			}
			if !view.HasText("已触发 · 11-25 14:03 · +5.20%（10.52 元）") {
				t.Fatalf("missing triggered open-percent status: %q", view.Texts())
			}
			// Simulate clicking "我知道了" on the system notification.
			a.acknowledgeAlert(wantID)
			if !notifier.wasClosed(wantID) || a.hasPendingAlert(wantID) {
				t.Fatal("acknowledging alert did not close and clear pending state")
			}
			// Drain any notification that raced before cancel, then assert silence across 3 intervals.
			for len(notifier.shown) > 0 {
				<-notifier.shown
			}
			select {
			case extra := <-notifier.shown:
				t.Fatalf("notification repeated after clicking 我知道了: %+v", extra)
			case <-time.After(65 * time.Millisecond):
			}

			click("取消")
			if d.editingAlerts {
				t.Fatal("cancel did not close alert editor")
			}
		})
	}
}

func TestPreviousClosePercentAlertsAndBaseSwitching(t *testing.T) {
	for _, size := range [][2]int{{windowWidth, windowHeight}, {minWindowWidth, minWindowHeight}} {
		t.Run(fmt.Sprintf("%dx%d", size[0], size[1]), func(t *testing.T) {
			a := stockDetailFixture(t)
			d := a.market.detail
			notifier := newFakeAlertNotifier()
			a.market.notifier = notifier
			a.market.repeatEvery = 20 * time.Millisecond

			view := ui.NewTester(a.view, size[0], size[1])
			click := func(label string) {
				t.Helper()
				if err := view.Click(label); err != nil {
					t.Fatalf("click %q: %v\n%q", label, err, view.Texts())
				}
			}
			scrollModal := func(dy float32) {
				if size[0] == minWindowWidth {
					view.Scroll(float32(size[0])/2, float32(size[1])/2, 0, dy)
				}
			}
			requireBase := func(selected string) {
				t.Helper()
				openRadio, openOK := view.AccessByRole(ui.RoleRadio, alertBaseOpenLabel)
				prevRadio, prevOK := view.AccessByRole(ui.RoleRadio, alertBasePrevCloseLabel)
				if !openOK || !prevOK ||
					openRadio.Checked != (selected == alertBaseOpenLabel) ||
					prevRadio.Checked != (selected == alertBasePrevCloseLabel) {
					t.Fatalf("expected base %q selected at %v, got open=%v (%v) prev=%v (%v)",
						selected, size, openRadio.Checked, openOK, prevRadio.Checked, prevOK)
				}
			}

			// Default base is 开盘价.
			click("提醒")
			scrollModal(200)
			requireBase(alertBaseOpenLabel)
			if !view.HasText("较今开涨（%）") || !view.HasText("较今开跌（%）") {
				t.Fatalf("default open labels missing at %v: %q", size, view.Texts())
			}

			// Switching to 昨收盘价 updates labels & validation errors; cancel discards draft base.
			click(alertBasePrevCloseLabel)
			requireBase(alertBasePrevCloseLabel)
			if !view.HasText("较昨收涨（%）") || !view.HasText("较昨收跌（%）") {
				t.Fatalf("previous-close labels missing at %v: %q", size, view.Texts())
			}
			d.openAlertInput[market.AlertBelow] = "100"
			view.Frame()
			click("保存")
			if !d.editingAlerts || !strings.Contains(d.alertFormError, "较昨收跌的幅度须小于 100%") {
				t.Fatalf("expected previous-close <100%% error, got %q", d.alertFormError)
			}
			click("取消")
			if d.editingAlerts || a.market.watch.Entry("601288").PercentBase != market.AlertBaseOpen {
				t.Fatal("cancel did not discard unsaved base switch")
			}

			// Save an open-base rule, trigger it, then switch base to 昨收盘价 and verify rearm + ack.
			click("提醒")
			scrollModal(200)
			requireBase(alertBaseOpenLabel)
			d.openAlertInput[market.AlertAbove] = "5"
			view.Frame()
			click("保存")
			now := time.Date(2026, 11, 25, 14, 3, 0, 0, market.Beijing)
			a.applyAlertQuotes([]market.Stock{d.stock}, []quoteResult{{
				quote: market.Quote{Open: 100_000, Last: market.MinuteQuote{At: now, Price: 105_200}},
			}}, now)
			waitNext := func() recordedNotification {
				t.Helper()
				select {
				case got := <-notifier.shown:
					return got
				case <-time.After(time.Second):
					t.Fatal("timed out waiting for alert notification")
					return recordedNotification{}
				}
			}
			first := waitNext()
			wantID := alertNotificationID("601288", market.AlertID{Kind: market.OpenPercentRule, Direction: market.AlertAbove})
			if first.id != wantID {
				t.Fatalf("unexpected open notification: %+v", first)
			}

			click("提醒")
			scrollModal(200)
			click(alertBasePrevCloseLabel)
			view.Frame()
			click("保存")
			entry := a.market.watch.Entry("601288")
			if d.editingAlerts || entry.PercentBase != market.AlertBasePreviousClose ||
				entry.OpenRules[market.AlertAbove].Target != 50_000 ||
				entry.OpenRules[market.AlertAbove].Hit != nil {
				t.Fatalf("switching base did not save and rearm rule: %+v", entry)
			}
			if !notifier.wasClosed(wantID) || a.hasPendingAlert(wantID) {
				t.Fatal("switching base did not stop pending notification")
			}
			for len(notifier.shown) > 0 {
				<-notifier.shown
			}

			// Missing previous close warns without firing.
			a.applyAlertQuotes([]market.Stock{d.stock}, []quoteResult{{
				quote: market.Quote{Open: 100_000, Last: market.MinuteQuote{At: now, Price: 120_000}},
			}}, now)
			if a.market.alertError == nil || !strings.Contains(a.market.alertError.Error(), "暂无昨收盘价") {
				t.Fatalf("missing previous-close warning not reported: %v", a.market.alertError)
			}

			// Quote with PreviousClose (even when Open == 0) triggers without warning and formats 昨收 copy.
			a.applyAlertQuotes([]market.Stock{d.stock}, []quoteResult{{
				quote: market.Quote{PreviousClose: 100_000, Last: market.MinuteQuote{At: now, Price: 105_200}},
			}}, now)
			if a.market.alertError != nil {
				t.Fatalf("unexpected alertError with previous close available: %v", a.market.alertError)
			}
			prevNotif := waitNext()
			if prevNotif.id != wantID || prevNotif.title != "农业银行 · 价格提醒" ||
				!strings.Contains(prevNotif.body, "较昨收涨 5%（+5.20%）· 报价 10.52 元 · 昨收 10.00 元 · 14:03 北京时间") {
				t.Fatalf("unexpected previous-close notification: %+v", prevNotif)
			}
			a.acknowledgeAlert(wantID)

			// Reopen modal: restores 昨收盘价, shows triggered status, and toggling radio before saving stays safe.
			click("提醒")
			scrollModal(260)
			requireBase(alertBasePrevCloseLabel)
			if !view.HasText("已触发 · 11-25 14:03 · +5.20%（10.52 元）") {
				t.Fatalf("missing triggered previous-close status at %v: %q", size, view.Texts())
			}
			click(alertBaseOpenLabel)
			requireBase(alertBaseOpenLabel)

			// Clearing all percentage rules resets PercentBase back to default AlertBaseOpen.
			click(alertBasePrevCloseLabel)
			d.openAlertInput = [2]string{}
			view.Frame()
			click("保存")
			if got := a.market.watch.Entry("601288"); got.PercentBase != market.AlertBaseOpen {
				t.Fatalf("clearing percentage rules did not reset percent base: %+v", got)
			}
		})
	}
}

func TestStockDetailPersistenceAndRealtimeQuoteAtBothWindowSizes(t *testing.T) {
	now := time.Now().In(market.Beijing).Truncate(time.Minute)
	today := now.Format(time.DateOnly)
	billDay := now.AddDate(0, 0, -1).Format(time.DateOnly)
	cacheDir := t.TempDir()

	writer := &app{ctx: t.Context()}
	writer.openDetailCacheAt(cacheDir)
	stock := market.Stock{Code: "601288", Name: "农业银行", Exchange: "SH", Listed: "2010-07-15"}
	writer.openStock(&writer.market.stockBrowser, stock)
	wd := writer.market.detail
	vol, amt, turn, prev := 2.4e8, 1.89e9, 0.08, 7.83
	wd.quote = marketRead[market.Quote]{
		at: now,
		value: market.Quote{
			PreviousClose: 78_300,
			Open:          78_500,
			High:          79_900,
			Low:           77_700,
			Minutes: []market.MinuteQuote{
				{At: now.Add(-5 * time.Minute), Price: 78_500, Average: 78_500},
				{At: now, Price: 78_800, Average: 78_650},
			},
			Last: market.MinuteQuote{At: now, Price: 78_800},
		},
	}
	wd.raw = marketRead[[]market.Bar]{
		at: now,
		value: []market.Bar{{
			At: now, Open: 7.85, High: 7.99, Low: 7.77, Close: 7.88,
			Volume: &vol, Amount: &amt, PreviousClose: &prev, Turnover: &turn,
		}},
	}
	writer.recordRealtimeQuote(wd)

	dayBars := sampleStockBars(now)
	monthBars := []market.Bar{
		{At: time.Date(2025, 12, 31, 0, 0, 0, 0, market.Beijing), Open: 6.8, High: 7.2, Low: 6.7, Close: 7.1, Volume: &vol},
		{At: now, Open: 7.5, High: 8.0, Low: 7.4, Close: 7.88, Volume: &vol},
	}
	fiveMinBars := []market.Bar{
		{At: now.Add(-5 * time.Minute), Open: 7.84, High: 7.86, Low: 7.83, Close: 7.85, Volume: &vol},
		{At: now, Open: 7.85, High: 7.89, Low: 7.84, Close: 7.88, Volume: &vol},
	}
	writer.detailCache.saveSeries(stock.Code, market.Day, market.ForwardAdjusted, dayBars, now)
	writer.detailCache.saveSeries(stock.Code, market.Month, market.ForwardAdjusted, monthBars, now)
	writer.detailCache.saveSeries(stock.Code, market.FiveMinutes, market.Unadjusted, fiveMinBars, now)
	writer.detailCache.saveSectors(stock.Code, []market.Sector{
		{Code: "BK0475", Name: "银行", Kind: "行业"},
		{Code: "BK0500", Name: "高股息", Kind: "概念"},
	}, now)
	inflow := 1.25e8
	writer.detailCache.saveFlows(stock.Code, []market.Flow{{Date: today, Main: &inflow}}, now)
	writer.detailCache.saveCalendar(now.Year(), []string{billDay, today}, now)
	writer.detailCache.saveCalendar(now.Year()-1, []string{fmt.Sprintf("%d-12-30", now.Year()-1)}, now)
	buyAmt, sellAmt, netAmt := 5.2e7, 2.1e7, 3.1e7
	writer.detailCache.saveBillboard(stock.Code, billDay, market.Billboard{
		Published: true,
		Records:   []market.Listing{{Reason: "日涨幅偏离值达7%", Buy: &buyAmt, Sell: &sellAmt, Net: &netAmt}},
		Seats:     []market.Seat{{Name: "机构专用", Listing: market.Listing{Reason: "日涨幅偏离值达7%", Buy: &buyAmt, Sell: &sellAmt, Net: &netAmt}}},
	}, now)
	chg := 1.28
	writer.detailCache.savePopular([]market.PopularStock{{Rank: 3, Code: stock.Code, Name: stock.Name, Change: &chg, Heat: "98.5万"}}, now)
	eps, roe := 0.72, 10.45
	writer.detailCache.saveReport(stock.Code, &market.Report{Date: "2026-09-30", Notice: "2026-10-30", EPS: &eps, ROE: &roe}, now)

	hk := market.Stock{Code: "00700.HK", Name: "腾讯控股", Exchange: "HK", Currency: "HKD"}
	writer.detailCache.saveStockInfo(hk.Code, hk, now)
	writer.detailCache.saveReport(hk.Code, &market.Report{
		Statements: []market.ReportStatement{{
			Title:   "利润表 · FY2025",
			Metrics: []market.ReportMetric{{Name: "营业收入", Value: 6.6e11, Unit: "元"}},
		}},
	}, now)

	for _, size := range [][2]int{{windowWidth, windowHeight}, {minWindowWidth, minWindowHeight}} {
		t.Run(fmt.Sprintf("%dx%d", size[0], size[1]), func(t *testing.T) {
			watch, err := market.OpenWatch(filepath.Join(t.TempDir(), "watch.json"))
			if err != nil {
				t.Fatal(err)
			}
			defer watch.Close()
			if err := watch.Update(market.WatchEntry{Stock: market.Stock{Code: stock.Code, Exchange: stock.Exchange}, Favorite: true}); err != nil {
				t.Fatal(err)
			}

			restarted := &app{ctx: t.Context(), market: marketPage{watch: watch}}
			restarted.openDetailCacheAt(cacheDir)
			// Open from Favorites with only Code+Exchange to verify cross-tab hydration of Name, Listed, and cached sections.
			restarted.openStock(&restarted.favorites, market.Stock{Code: stock.Code, Exchange: stock.Exchange})
			restarted.tab = favoritesTab
			d := restarted.favorites.detail
			view := ui.NewTester(restarted.view, size[0], size[1])
			w, h := float32(size[0]), float32(size[1])

			// Cached metadata, industry, same-session open/prevClose, and Day K chart appear immediately.
			for _, want := range []string{"农业银行", "行业 银行", "7.85", "7.83"} {
				if !view.HasText(want) {
					t.Fatalf("missing persisted field %q at %v: %q", want, size, view.Texts())
				}
			}
			// Latest price, intraday high, intraday low, change %, and amplitude MUST NOT come from disk cache.
			for _, forbidden := range []string{"7.88", "7.99", "7.77", "+0.64%", "2.81%"} {
				if view.HasText(forbidden) {
					t.Fatalf("stale realtime field %q leaked from disk cache: %q", forbidden, view.Texts())
				}
			}
			if size[0] == minWindowWidth {
				view.Scroll(w/2, h-30, 0, 120)
			}
			if _, ok := view.AccessByRole(ui.RoleImage, "日 K图"); !ok {
				t.Fatalf("persisted Day K chart not rendered: %q", view.Texts())
			}

			// Simulate realtime quote arrival with new price, high, and low.
			d.quote = marketRead[market.Quote]{
				at: now,
				value: market.Quote{
					PreviousClose: 78_300,
					Open:          78_500,
					High:          80_500,
					Low:           78_100,
					Last:          market.MinuteQuote{At: now, Price: 80_200},
					Source:        market.LongbridgeSource,
				},
			}
			if size[0] == minWindowWidth {
				view.Scroll(w/2, h-30, 0, -120)
			}
			view.Frame()
			for _, live := range []string{"8.02", "+0.19  +2.43%", "8.05", "7.81", "3.07%"} {
				if !view.HasText(live) {
					t.Fatalf("missing realtime value %q after quote update: %q", live, view.Texts())
				}
			}

			// Verify cached intraday, 5-min, and aggregated Year K charts work without network.
			click := func(label string) {
				t.Helper()
				if err := view.Click(label); err != nil {
					t.Fatalf("click %q: %v\n%q", label, err, view.Texts())
				}
			}
			view.Scroll(w/2, h-30, 0, 850)
			click("分时")
			view.Scroll(w/2, h-30, 0, -300)
			if _, ok := view.AccessByRole(ui.RoleImage, "分时图"); !ok {
				t.Fatalf("persisted intraday chart not rendered: %q", view.Texts())
			}
			view.Scroll(w/2, h-30, 0, 850)
			click("5 分")
			view.Scroll(w/2, h-30, 0, -300)
			if _, ok := view.AccessByRole(ui.RoleImage, "5 分图"); !ok {
				t.Fatalf("persisted 5-min chart not rendered: %q", view.Texts())
			}
			view.Scroll(w/2, h-30, 0, 850)
			click("年 K")
			view.Scroll(w/2, h-30, 0, -300)
			if _, ok := view.AccessByRole(ui.RoleImage, "年 K图"); !ok {
				t.Fatalf("Year K chart was not hydrated from persisted Month bars: %q", view.Texts())
			}

			// Verify persisted analysis sections.
			view.Scroll(w/2, h-30, 0, -850)
			click("板块分析")
			if !view.HasText("高股息") {
				t.Fatalf("persisted sectors missing: %q", view.Texts())
			}
			click("资金分析")
			if !view.HasText("+1.25亿元") {
				t.Fatalf("persisted money flows missing: %q", view.Texts())
			}
			click("龙虎榜")
			d.billDate = billDay
			view.Frame()
			if !view.HasText("日涨幅偏离值达7%") || !view.HasText("机构专用") {
				t.Fatalf("persisted billboard missing: %q", view.Texts())
			}
			for _, tabName := range []string{"热度排名", "涨停分析"} {
				if _, ok := view.AccessByRole(ui.RoleTab, tabName); !ok {
					t.Fatalf("missing detail tab %q: %q", tabName, view.Texts())
				}
			}
			click("概览")
			for _, want := range []string{"2010-07-15", "报告期 2026-09-30", "0.72元", "10.45%"} {
				if !view.HasText(want) {
					t.Fatalf("persisted overview missing %q: %q", want, view.Texts())
				}
			}

			// Verify persisted popularity ranking opens from market home without network.
			restarted.tab = marketTab
			view.Frame()
			click("热度排名")
			for _, want := range []string{"同花顺热股 · 共 1 只", "农业银行", "+1.28%", "98.5万"} {
				if !view.HasText(want) {
					t.Fatalf("persisted popularity missing %q: %q", want, view.Texts())
				}
			}
			click("返回首页")

			// Verify HK stock opened by bare code immediately restores currency, name, enabled actions, and HK report.
			restarted.market.query = "00700"
			restarted.searchStocks()
			view.Frame()
			if !view.HasText("腾讯控股") || !view.HasText("最新价（港元）") || view.HasText("币种待确认") {
				t.Fatalf("persisted HK currency/name not restored: %q", view.Texts())
			}
			if addBtn, ok := view.AccessByRole(ui.RoleButton, "加持仓"); !ok || addBtn.Disabled {
				t.Fatalf("persisted HK currency should enable holding button immediately: %+v", addBtn)
			}
			click("概览")
			if !view.HasText("利润表 · FY2025") || !view.HasText("6600.00亿元") {
				t.Fatalf("persisted HK financial statements missing: %q", view.Texts())
			}
		})
	}
}

func TestStockDetailCacheFreshnessAndPruning(t *testing.T) {
	tueTrade := time.Date(2026, 11, 24, 10, 0, 0, 0, market.Beijing)
	if !sessionFresh("601288", tueTrade, tueTrade.Add(4*time.Minute), shortSeriesCacheTTL, sessionCacheMaxAge) {
		t.Fatal("intraday cache within 5m should be fresh")
	}
	if sessionFresh("601288", tueTrade, tueTrade.Add(6*time.Minute), shortSeriesCacheTTL, sessionCacheMaxAge) {
		t.Fatal("intraday cache past 5m during trading hours should expire")
	}

	// Fetched just before close must refresh once after close, then stay valid overnight.
	preClose := time.Date(2026, 11, 24, 14, 55, 0, 0, market.Beijing)
	postClose := time.Date(2026, 11, 24, 15, 20, 0, 0, market.Beijing)
	if sessionFresh("601288", preClose, postClose, shortSeriesCacheTTL, sessionCacheMaxAge) {
		t.Fatal("pre-close cache should refresh after market close")
	}
	nextMorningPreOpen := time.Date(2026, 11, 25, 9, 10, 0, 0, market.Beijing)
	if !sessionFresh("601288", postClose, nextMorningPreOpen, shortSeriesCacheTTL, sessionCacheMaxAge) {
		t.Fatal("post-close cache should stay fresh until next morning trading window")
	}
	if sessionFresh("601288", postClose, time.Date(2026, 11, 25, 9, 20, 0, 0, market.Beijing), shortSeriesCacheTTL, sessionCacheMaxAge) {
		t.Fatal("post-close cache should expire once next trading day opens")
	}

	// Friday post-close stays valid across the weekend until Monday pre-open (both A-share and HK).
	friCloseCN := time.Date(2026, 11, 20, 15, 20, 0, 0, market.Beijing)
	if !sessionFresh("601288", friCloseCN, time.Date(2026, 11, 23, 9, 10, 0, 0, market.Beijing), shortSeriesCacheTTL, sessionCacheMaxAge) {
		t.Fatal("weekend cache should stay valid until Monday 09:15 for A-shares")
	}
	friCloseHK := time.Date(2026, 11, 20, 16, 20, 0, 0, market.Beijing)
	if !sessionFresh("00700.HK", friCloseHK, time.Date(2026, 11, 23, 8, 55, 0, 0, market.Beijing), shortSeriesCacheTTL, sessionCacheMaxAge) ||
		sessionFresh("00700.HK", friCloseHK, time.Date(2026, 11, 23, 9, 5, 0, 0, market.Beijing), shortSeriesCacheTTL, sessionCacheMaxAge) {
		t.Fatal("HK weekend cache boundary at Monday 09:00 failed")
	}

	// Same-session cached day quote never populates price/high/low and expires on the next trading day.
	openVal, prevVal := 7.85, 7.83
	day := &cachedDayQuote{Date: "2026-11-24", At: tueTrade, Open: &openVal, PreviousClose: &prevVal}
	sameDay := (stockQuoteSummary{}).withCachedDay("601288", day, tueTrade.Add(2*time.Hour))
	if sameDay.open == nil || *sameDay.open != 7.85 || sameDay.previous == nil || *sameDay.previous != 7.83 ||
		sameDay.price != nil || sameDay.high != nil || sameDay.low != nil {
		t.Fatalf("unexpected same-session day quote summary: %+v", sameDay)
	}
	nextDay := (stockQuoteSummary{}).withCachedDay("601288", day, time.Date(2026, 11, 25, 9, 30, 0, 0, market.Beijing))
	if nextDay.open != nil || nextDay.previous != nil {
		t.Fatalf("stale day quote leaked into next trading day: %+v", nextDay)
	}

	// Billboard freshness: historical published is long-lived; SeatError or unsettled same-day expires quickly.
	hist := cachedEntry[market.Billboard]{At: tueTrade, Value: market.Billboard{Published: true}}
	if !billboardFresh("2026-11-23", hist, tueTrade.Add(48*time.Hour)) {
		t.Fatal("historical published billboard should remain fresh")
	}
	if billboardFresh("2026-11-23", cachedEntry[market.Billboard]{
		At: tueTrade, Value: market.Billboard{Published: true, SeatError: "失败"},
	}, tueTrade.Add(time.Minute)) {
		t.Fatal("billboard with seat error must not be cached as fresh")
	}
	earlyToday := time.Date(2026, 11, 24, 16, 10, 0, 0, market.Beijing)
	if billboardFresh("2026-11-24", cachedEntry[market.Billboard]{
		At: earlyToday, Value: market.Billboard{Published: true},
	}, earlyToday.Add(15*time.Minute)) {
		t.Fatal("same-day billboard fetched before 18:30 should recheck after 10 minutes")
	}

	// Corrupt cache file degrades gracefully and >64 stock files prune oldest entries while keeping shared.json.
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "601288.json"), []byte("{not-json"), 0o600); err != nil {
		t.Fatal(err)
	}
	a := &app{ctx: t.Context()}
	a.openDetailCacheAt(dir)
	if a.detailCache.stock("601288") != nil {
		t.Fatal("corrupt cache file should be ignored")
	}
	a.detailCache.savePopular([]market.PopularStock{{Rank: 1, Code: "601288", Name: "农业银行", Heat: "100万"}}, tueTrade)
	base := time.Now().Add(-2 * time.Hour)
	for i := range maxCachedStocks + 5 {
		code := fmt.Sprintf("60%04d", i)
		a.detailCache.saveStockInfo(code, market.Stock{Code: code, Name: "测试", Exchange: "SH"}, tueTrade)
		ts := base.Add(time.Duration(i) * time.Second)
		if err := os.Chtimes(filepath.Join(dir, code+".json"), ts, ts); err != nil {
			t.Fatal(err)
		}
	}
	a.detailCache.pruneDiskStocks()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var stockFiles int
	hasShared := false
	for _, entry := range entries {
		if entry.Name() == "shared.json" {
			hasShared = true
		} else if strings.HasSuffix(entry.Name(), ".json") {
			stockFiles++
		}
	}
	if !hasShared || stockFiles != maxCachedStocks {
		t.Fatalf("expected shared.json and %d stock files, got hasShared=%v stockFiles=%d", maxCachedStocks, hasShared, stockFiles)
	}
	if _, err := os.Stat(filepath.Join(dir, "600000.json")); !os.IsNotExist(err) {
		t.Fatalf("oldest stock cache file was not pruned: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, fmt.Sprintf("60%04d.json", maxCachedStocks+4))); err != nil {
		t.Fatalf("newest stock cache file missing: %v", err)
	}
}

func TestMarketPopularPageAtBothWindowSizes(t *testing.T) {
	now := time.Date(2026, 11, 27, 10, 30, 0, 0, market.Beijing)
	chgUp, chgDown := 5.23, -1.45
	rows := []market.PopularStock{
		{Rank: 1, Code: "601288", Name: "农业银行", Change: &chgUp, Heat: "120.5万"},
		{Rank: 2, Code: "000001", Name: "平安银行", Change: &chgDown, Heat: "88.2万"},
	}

	a := &app{ctx: t.Context()}
	a.market.catalog.value = []market.Stock{
		{Code: "601288", Name: "农业银行", Exchange: "SH", Listed: "2010-07-15"},
		{Code: "000001", Name: "平安银行", Exchange: "SZ", Listed: "1991-04-03"},
	}
	view := ui.NewTester(a.view, windowWidth, windowHeight)
	inBounds := func(role ui.Role, label string, w, h int) bool {
		t.Helper()
		node, ok := view.AccessByRole(role, label)
		if !ok || node.Offscreen || node.Bounds.H < controlHeight ||
			node.Bounds.X < 0 || node.Bounds.X+node.Bounds.W > float32(w) ||
			node.Bounds.Y < 0 || node.Bounds.Y+node.Bounds.H > float32(h) {
			t.Fatalf("%s out of bounds at %dx%d: ok=%v node=%+v", label, w, h, ok, node)
		}
		return node.Disabled
	}

	// Home market landing exposes the 热度排名 button cleanly at both window sizes.
	for _, size := range [][2]int{{windowWidth, windowHeight}, {minWindowWidth, minWindowHeight}} {
		view.SetSize(size[0], size[1])
		if inBounds(ui.RoleButton, "热度排名", size[0], size[1]) {
			t.Fatalf("热度排名 button disabled at %dx%d", size[0], size[1])
		}
	}

	// Click enters the standalone 热度排名 page (empty state when no data yet).
	if err := view.Click("热度排名"); err != nil {
		t.Fatal(err)
	}
	if a.market.mode != marketPopular || !view.HasText("热度排名") || !view.HasText("暂无热度排名数据") {
		t.Fatalf("expected empty popular page, mode=%v texts=%q", a.market.mode, view.Texts())
	}

	// Loading state disables Refresh and shows loading status.
	pending, cancel := context.WithCancel(t.Context())
	defer cancel()
	a.market.popular.pending = pending
	view.Frame()
	if refresh, ok := view.AccessByRole(ui.RoleButton, "刷新"); !ok || !refresh.Disabled {
		t.Fatalf("refresh should be disabled while loading: ok=%v node=%+v", ok, refresh)
	}
	if !view.HasText("正在加载热度排名…") {
		t.Fatalf("missing loading state text: %q", view.Texts())
	}

	// Error state with no cached rows shows error and retry button.
	a.market.popular.pending = nil
	a.market.popular.err = errors.New("网络超时")
	view.Frame()
	if !view.HasText("热度排名加载失败 · 网络超时") || !view.HasText("暂无热度排名数据") {
		t.Fatalf("missing error state feedback: %q", view.Texts())
	}
	if retry, ok := view.AccessByRole(ui.RoleButton, "重试热度排名"); !ok || retry.Disabled {
		t.Fatalf("retry button unavailable on error: ok=%v node=%+v", ok, retry)
	}

	// Populated state renders cleanly at both default and minimum window sizes.
	a.market.popular = marketRead[[]market.PopularStock]{value: rows, at: now}
	for _, size := range [][2]int{{windowWidth, windowHeight}, {minWindowWidth, minWindowHeight}} {
		view.SetSize(size[0], size[1])
		inBounds(ui.RoleButton, "返回首页", size[0], size[1])
		if inBounds(ui.RoleButton, "刷新", size[0], size[1]) {
			t.Fatalf("refresh button disabled in populated state at %dx%d", size[0], size[1])
		}
		inBounds(ui.RoleTable, "同花顺热股百强", size[0], size[1])
		for _, want := range []string{"同花顺热股 · 共 2 只 · 11-27 10:30 获取（北京时间）", "农业银行", "601288", "+5.23%", "120.5万", "平安银行", "-1.45%", "88.2万"} {
			if !view.HasText(want) {
				t.Fatalf("missing %q at %dx%d: %q", want, size[0], size[1], view.Texts())
			}
		}
	}

	// Refresh error keeps cached rows visible alongside retry recovery.
	a.market.popular.err = errors.New("暂时不可用")
	view.Frame()
	if !view.HasText("热度排名加载失败 · 暂时不可用") || !view.HasText("农业银行") || !view.HasText("上次成功读取 2026-11-27 10:30 北京时间") {
		t.Fatalf("refresh error should keep cached data and show recovery: %q", view.Texts())
	}
	a.market.popular.err = nil
	view.SetSize(windowWidth, windowHeight)

	// Clicking a row opens stock detail with per-stock 热度排名 tab, and 返回 restores the popular page with table focus.
	if err := view.Click("农业银行"); err != nil {
		t.Fatal(err)
	}
	if a.market.detail == nil || a.market.detail.stock.Code != "601288" {
		t.Fatalf("clicking popular row did not open stock detail: %+v", a.market.detail)
	}
	if _, ok := view.AccessByRole(ui.RoleTab, "热度排名"); !ok {
		t.Fatalf("stock detail should contain per-stock 热度排名 tab: %q", view.Texts())
	}
	if err := view.Click("返回"); err != nil {
		t.Fatal(err)
	}
	if a.market.detail != nil || a.market.mode != marketPopular || !view.Focused("同花顺热股百强") {
		t.Fatalf("returning from stock detail lost popular page or focus: detail=%v mode=%v", a.market.detail, a.market.mode)
	}

	// Returning home restores landing view and focuses the search input.
	if err := view.Click("返回首页"); err != nil {
		t.Fatal(err)
	}
	if a.market.mode != marketLanding || !view.HasText("沪深港行情") || !view.Focused("股票代码或简称") {
		t.Fatalf("returning home from popular page failed: mode=%v texts=%q", a.market.mode, view.Texts())
	}
}

func floatPtr(v float64) *float64 { return &v }
func intPtr(v int) *int           { return &v }

func TestStockDetailSevenSectionsAndOverlaysAtBothWindowSizes(t *testing.T) {
	now := time.Date(2026, 11, 26, 14, 30, 0, 0, market.Beijing)
	for _, size := range [][2]int{{windowWidth, windowHeight}, {minWindowWidth, minWindowHeight}} {
		t.Run(fmt.Sprintf("%dx%d", size[0], size[1]), func(t *testing.T) {
			a := stockDetailFixture(t)
			d := a.market.detail
			w, h := float32(size[0]), float32(size[1])

			// Populate quote meta, 5-level order book, 1m bars, quarter bars, and all 6 analysis tabs.
			d.quote.value.OrderBook = &market.OrderBook{
				At:   now,
				Buy:  [5]market.OrderLevel{{Price: 78_700, Volume: 120_000}, {Price: 78_600, Volume: 80_000}},
				Sell: [5]market.OrderLevel{{Price: 78_800, Volume: 90_000}, {Price: 78_900, Volume: 60_000}},
			}
			d.quoteMeta = marketRead[market.QuoteMeta]{
				at: now,
				value: market.QuoteMeta{
					VolumeRatio:    floatPtr(1.35),
					PE:             floatPtr(6.42),
					PB:             floatPtr(0.78),
					TotalMarketCap: floatPtr(2.6e12),
				},
			}
			d.oneMinute = marketRead[chartData]{
				at: now,
				value: candleData([]market.Bar{
					{At: now.Add(-time.Minute), Open: 7.85, High: 7.88, Low: 7.84, Close: 7.87, Volume: floatPtr(50000)},
					{At: now, Open: 7.87, High: 7.90, Low: 7.86, Close: 7.88, Volume: floatPtr(60000)},
				}),
			}
			d.plate = marketRead[market.PlateAnalysis]{
				at: now,
				value: market.PlateAnalysis{
					Primary: &market.PlateItem{Name: "银行", Code: "BK0475.BK", Change: floatPtr(1.85), UpCount: intPtr(38), DownCount: intPtr(4)},
					Industries: []market.PlateItem{
						{Name: "金融", Code: "BK0001.BK", Change: floatPtr(1.2), Level: 1},
						{Name: "银行", Code: "BK0475.BK", Change: floatPtr(1.85), UpCount: intPtr(38), DownCount: intPtr(4), Level: 2},
					},
					Concepts: []market.PlateItem{
						{Name: "高股息", Code: "BK0500.BK", Change: floatPtr(2.15), UpCount: intPtr(45), DownCount: intPtr(12), Tag: "核心5"},
						{Name: "中字头", Code: "BK0501.BK", Change: floatPtr(-0.65), UpCount: intPtr(10), DownCount: intPtr(22)},
					},
					Areas: []market.PlateItem{{Name: "北京板块", Code: "BK0600.BK", Change: floatPtr(0.55)}},
				},
			}
			d.fund = marketRead[market.FundAnalysis]{
				at: now,
				value: market.FundAnalysis{
					Today: &market.FundToday{
						MainNetIn: floatPtr(1.25e8), MainIn: floatPtr(4.5e8), MainInRate: floatPtr(32.5),
						MainOut: floatPtr(3.25e8), MainOutRate: floatPtr(23.5),
						RetailIn: floatPtr(2.0e8), RetailInRate: floatPtr(14.5),
						RetailOut: floatPtr(2.1e8), RetailOutRate: floatPtr(15.2),
						MarketRank: "12/5100", FloatShare: "0.18%",
					},
					Net3D: floatPtr(2.1e8), Net5D: floatPtr(3.2e8), Net10D: floatPtr(5.1e8), Net20D: floatPtr(8.4e8),
					StreakDays: 3,
					Intraday: []market.FundIntradayPoint{
						{Time: "09:31", MainNetInflow: 1.5e7, Price: floatPtr(7.85), ChangePercent: 0.25},
						{Time: "10:00", MainNetInflow: 1.25e8, Price: floatPtr(7.88), ChangePercent: 0.64},
					},
					Daily: []market.FundDailyPoint{
						{Date: "2026-11-25", MainNetIn: 8.5e7, Price: floatPtr(7.83)},
						{Date: "2026-11-26", MainNetIn: 1.25e8, Price: floatPtr(7.88)},
					},
					Margin: []market.MarginPoint{
						{Date: "2026-11-25", FinancingBalance: floatPtr(9.5e9), FinancingNetBuy: floatPtr(4.2e7), ShortBalance: floatPtr(8.1e7)},
						{Date: "2026-11-26", FinancingBalance: floatPtr(9.6e9), FinancingNetBuy: floatPtr(6.8e7), ShortBalance: floatPtr(7.9e7)},
					},
				},
			}
			d.billDates = marketRead[[]market.BillboardHistoryDate]{
				at: now,
				value: []market.BillboardHistoryDate{
					{Date: "2026-11-26", RangeDays: 1},
					{Date: "2026-11-20", RangeDays: 3},
				},
			}
			d.billDate = "2026-11-26"
			d.stockBill["2026-11-26"] = &marketRead[market.StockBillboard]{
				at: now,
				value: market.StockBillboard{
					Date:     "2026-11-26",
					Concepts: []string{"高股息"},
					Ranges: []market.BillboardRange{
						{
							RangeType: "1", StartDate: "2026-11-26", EndDate: "2026-11-26",
							Reasons:          []string{"日涨幅偏离值达7%"},
							NetValue:         floatPtr(9.5e7),
							BuyValue:         floatPtr(1.8e8),
							SellValue:        floatPtr(8.5e7),
							OrgNetValue:      floatPtr(6.2e7),
							HotMoneyNetValue: floatPtr(3.3e7),
							BuySeats: []market.BillboardSeat{
								{OrgID: "1001", Name: "国泰君安上海江苏路", ShortName: "江苏路", Rank: 1, Buy: floatPtr(8.2e7), Sell: floatPtr(1.0e6), Net: floatPtr(8.1e7), HotMoney: []string{"章盟主"}},
							},
							SellSeats: []market.BillboardSeat{
								{OrgID: "1002", Name: "机构专用", ShortName: "机构专用", Rank: 1, Buy: floatPtr(0), Sell: floatPtr(4.5e7), Net: floatPtr(-4.5e7)},
							},
						},
						{RangeType: "3", StartDate: "2026-11-24", EndDate: "2026-11-26", NetValue: floatPtr(1.5e8)},
					},
				},
			}
			d.hotRank = marketRead[market.StockHotRank]{
				at: now,
				value: market.StockHotRank{
					Source:  "eastmoney",
					Current: &market.HotRankCurrent{Rank: 18, RankChange: intPtr(7), CalcTime: "2026-11-26 15:00"},
					History: []market.HotRankPoint{{Date: "2026-11-25", Rank: 25}, {Date: "2026-11-26", Rank: 18}},
				},
			}
			d.limitUps = marketRead[[]market.LimitUpRecord]{
				at: now,
				value: []market.LimitUpRecord{
					{
						Date: "2026-11-26", Boards: 2, BoardsText: "3天2板", Reason: "高股息+央企改革",
						FirstLimitTime: "09:42:10", LastLimitTime: "10:15:00", LimitType: "换手板",
						SealMoney: floatPtr(2.4e8), Price: floatPtr(7.88), ChangePercent: floatPtr(10.0),
						TurnoverRate: floatPtr(2.15), MarketValue: floatPtr(2.5e12),
					},
				},
			}
			d.overview = marketRead[market.OverviewData]{
				at: now,
				value: market.OverviewData{
					CoreMetrics: []market.OverviewMetric{{Label: "每股收益", Value: "0.72", Sub: "2026三季报"}, {Label: "市盈率(TTM)", Value: "6.42"}},
					Profile:     market.CompanyProfile{FullName: "中国农业银行股份有限公司", ListedDate: "2010-07-15", Industry: "银行", Region: "北京", Business: "商业银行业务"},
					RevenuePeriods: []market.RevenuePeriod{{
						Date: "2026中报",
						Groups: []market.RevenueGroup{{Type: "product", Label: "分产品", Items: []market.RevenueShare{{Name: "公司金融", Income: "1800亿", Percent: 52.4}}}},
					}},
					IndustryName: "银行",
					IndustryCompare: []market.IndustryCompareItem{{Label: "市盈率", Company: "6.42", Average: "6.90", Min: "4.50", Max: "12.00", CompanyVal: floatPtr(6.42), AverageVal: floatPtr(6.90), MinVal: floatPtr(4.50), MaxVal: floatPtr(12.00)}},
					Dividends:    []market.DividendItem{{Year: "2025", Date: "2026-06-18", Content: "10派2.41元"}},
					Executives:   []market.ExecutiveItem{{Name: "谷澍", Role: "董事长"}},
					FinancePeriods: []market.FinancePeriod{
						{EndDate: 20260930, Label: "2026三季报", Revenue: floatPtr(5.4e11), RevenueGrowth: floatPtr(3.2), Profit: floatPtr(2.1e11), ProfitGrowth: floatPtr(4.5), ROE: floatPtr(10.45), NetMargin: floatPtr(38.5)},
					},
					ProfitRatios:   []market.OverviewMetric{{Label: "净资产收益率", Value: "10.45%"}},
					SolvencyRatios: []market.OverviewMetric{{Label: "流动比率", Value: "1.35"}},
					HolderCounts:   []market.ShareholderCountPoint{{Date: "2026-09-30", CountText: "32.5万", Count: floatPtr(325000), AvgCapText: "800万", AvgCapValue: floatPtr(800)}},
					HolderGroups:   []market.ShareholderGroup{{Key: "top", Label: "十大股东", Date: "2026-09-30", Items: []market.ShareholderItem{{Name: "中央汇金", Shares: "1400亿股", Percent: 40.03}}}},
					IndustryTags:   []market.PlateItem{{Name: "银行", Level: 2}},
					ConceptGroups:  []market.ConceptGroup{{Label: "核心", Items: []string{"高股息"}}},
					Areas:          []string{"北京板块"},
				},
			}
			d.notices = marketRead[[]market.StockNotice]{
				at:    now,
				value: []market.StockNotice{{ArtCode: "AN1", Date: "2026-11-26", Title: "2026年度利润分配公告", Category: "分红派息", URL: "https://data.eastmoney.com/notices/detail/601288/AN1.html"}},
			}

			view := ui.NewTester(a.view, size[0], size[1])
			// 1. Header valuation metrics & 7 tabs visible
			for _, want := range []string{"1.35", "6.42", "0.78", "2.60万亿元"} {
				if !view.HasText(want) {
					t.Fatalf("missing quote meta %q: %q", want, view.Texts())
				}
			}
			for _, tabName := range stockSections {
				if _, ok := view.AccessByRole(ui.RoleTab, tabName); !ok {
					t.Fatalf("missing A-share tab %q: %q", tabName, view.Texts())
				}
			}

			// 2. Intraday 5-level order book toggle + 1m period + history replay modal
			view.Scroll(w/2, h-30, 0, 850)
			if err := view.Click("分时"); err != nil {
				t.Fatal(err)
			}
			view.Scroll(w/2, h-30, 0, -500)
			if !view.HasText("五档") || !view.HasText("7.87") || !view.HasText("7.88") {
				t.Fatalf("missing 5-level order book in intraday view: %q", view.Texts())
			}
			if err := view.Click("收起五档"); err != nil {
				t.Fatal(err)
			}
			if !d.orderBookCollapsed {
				t.Fatal("order book did not collapse")
			}
			view.Scroll(w/2, h-30, 0, 850)
			if err := view.Click("1 分"); err != nil {
				t.Fatal(err)
			}
			view.Scroll(w/2, h-30, 0, -400)
			if _, ok := view.AccessByRole(ui.RoleImage, "1 分图"); !ok {
				t.Fatalf("1-minute chart missing: %q", view.Texts())
			}
			// History replay dialog
			d.replay = marketRead[market.HistoryIntraday]{
				at: now,
				value: market.HistoryIntraday{
					Date: "2026-11-24", PreviousClose: 78_000, HasAverage: true,
					Points: []market.HistoryIntradayPoint{
						{At: time.Date(2026, 11, 24, 9, 31, 0, 0, market.Beijing), Price: 78_200, Average: 78_200, Volume: 10000, Amount: 78200},
						{At: time.Date(2026, 11, 24, 15, 0, 0, 0, market.Beijing), Price: 78_800, Average: 78_500, Volume: 15000, Amount: 118200},
					},
				},
			}
			d.replayDate, d.replayOpen = "2026-11-24", true
			view.Frame()
			if _, ok := view.AccessByRole(ui.RoleImage, "历史分时图 2026-11-24"); !ok {
				t.Fatalf("history replay modal chart missing: %q", view.Texts())
			}
			if err := view.Click("关闭"); err != nil || d.replayOpen {
				t.Fatalf("closing history replay failed: err=%v open=%v", err, d.replayOpen)
			}

			// 3. Sector tab & board members dialog
			view.Scroll(w/2, h-30, 0, -900)
			if err := view.Click("板块分析"); err != nil {
				t.Fatal(err)
			}
			for _, want := range []string{"+1.85%", "高股息", "北京板块"} {
				if !view.HasText(want) {
					t.Fatalf("sector view missing %q: %q", want, view.Texts())
				}
			}
			d.boardName, d.boardCode, d.boardOpen = "银行", "BK0475.BK", true
			d.boardMembers = marketRead[[]market.BoardMember]{
				at:    now,
				value: []market.BoardMember{{Code: "000001", Exchange: "SZ", Name: "平安银行", Price: floatPtr(11.5), ChangePercent: floatPtr(2.1)}},
			}
			view.Frame()
			if !view.HasText("银行 · 成分股") || !view.HasText("平安银行") {
				t.Fatalf("board members modal missing content: %q", view.Texts())
			}
			if err := view.Click("关闭"); err != nil || d.boardOpen {
				t.Fatalf("closing board modal failed: err=%v open=%v", err, d.boardOpen)
			}

			// 4. Fund tab
			if err := view.Click("资金分析"); err != nil {
				t.Fatal(err)
			}
			for _, want := range []string{"市场排名 12/5100", "连续 3 日净流入", "主力散户博弈", "融资融券"} {
				if !view.HasText(want) {
					t.Fatalf("fund view missing %q: %q", want, view.Texts())
				}
			}

			// 5. Billboard tab & seat modal
			view.Scroll(w/2, h-30, 0, -900)
			if err := view.Click("龙虎榜"); err != nil {
				t.Fatal(err)
			}
			for _, want := range []string{"第 1 / 2 次", "日涨幅偏离值达7%", "江苏路", "章盟主"} {
				if !view.HasText(want) {
					t.Fatalf("billboard view missing %q: %q", want, view.Texts())
				}
			}
			d.seatOrgID, d.seatName, d.seatPage, d.seatOpen = "1001", "国泰君安上海江苏路", 1, true
			d.seatDetail = marketRead[market.SeatDetail]{
				at:    now,
				value: market.SeatDetail{OrgID: "1001", Name: "国泰君安上海江苏路", DeptCount: intPtr(42), Trades: []market.SeatTrade{{Code: "601288", Exchange: "SH", Name: "农业银行", TradeDate: "2026-11-26", ChangePct: floatPtr(10.0), NetBuy: floatPtr(8.1e7)}}},
			}
			view.Frame()
			if !view.HasText("42 次") || !view.HasText("农业银行 601288") {
				t.Fatalf("seat modal missing content: %q", view.Texts())
			}
			if err := view.Click("关闭"); err != nil || d.seatOpen {
				t.Fatalf("closing seat modal failed: err=%v open=%v", err, d.seatOpen)
			}

			// 6. Hot rank tab (per-stock)
			view.Scroll(w/2, h-30, 0, -900)
			if err := view.Click("热度排名"); err != nil {
				t.Fatal(err)
			}
			for _, want := range []string{"当前第 18 名", "↑ 上升 7", "近 30 天", "人气排名走势"} {
				if !view.HasText(want) {
					t.Fatalf("hot rank view missing %q: %q", want, view.Texts())
				}
			}
			if _, ok := view.AccessByRole(ui.RoleImage, "当前股票人气排名走势图"); !ok {
				t.Fatalf("hot rank chart missing: %q", view.Texts())
			}

			// 7. Limit-up tab
			view.Scroll(w/2, h-30, 0, -900)
			if err := view.Click("涨停分析"); err != nil {
				t.Fatal(err)
			}
			for _, want := range []string{"3天2板", "高股息+央企改革", "首封 09:42:10", "查看更多交易日"} {
				if !view.HasText(want) {
					t.Fatalf("limit-up view missing %q: %q", want, view.Texts())
				}
			}

			// 8. Overview 5 sub-tabs
			view.Scroll(w/2, h-30, 0, -900)
			if err := view.Click("概览"); err != nil {
				t.Fatal(err)
			}
			for _, want := range []string{"中国农业银行股份有限公司", "公司金融", "10派2.41元", "谷澍"} {
				if !view.HasText(want) {
					t.Fatalf("overview basic missing %q: %q", want, view.Texts())
				}
			}
			if err := view.Click("财务分析"); err != nil || !view.HasText("2026三季报") || !view.HasText("偿债与运营能力") {
				t.Fatalf("overview finance failed: err=%v texts=%q", err, view.Texts())
			}
			if err := view.Click("股本股东"); err != nil || !view.HasText("中央汇金") || !view.HasText("32.5万") {
				t.Fatalf("overview holders failed: err=%v texts=%q", err, view.Texts())
			}
			if err := view.Click("题材概念"); err != nil || !view.HasText("北京板块") {
				t.Fatalf("overview concepts failed: err=%v texts=%q", err, view.Texts())
			}
			if err := view.Click("公司公告"); err != nil || !view.HasText("2026年度利润分配公告") {
				t.Fatalf("overview notices failed: err=%v texts=%q", err, view.Texts())
			}

			// 9. Verify ETF hides A-share company tabs and shows 溢价率
			a.openStock(&a.market.stockBrowser, market.Stock{Code: "510300", Name: "沪深300ETF", Exchange: "SH"})
			a.market.detail.quoteMeta = marketRead[market.QuoteMeta]{at: now, value: market.QuoteMeta{PremiumRate: floatPtr(0.12)}}
			view.Frame()
			if !view.HasText("溢价率") || !view.HasText("+0.12%") {
				t.Fatalf("ETF premium rate missing: %q", view.Texts())
			}
			if _, ok := view.AccessByRole(ui.RoleTab, "涨停分析"); ok {
				t.Fatalf("ETF should hide 涨停分析 tab: %q", view.Texts())
			}

			// 10. Verify HK shows 行情走势 / 资金分析 / 概览 only
			a.openStock(&a.market.stockBrowser, market.Stock{Code: "00700.HK", Name: "腾讯控股", Exchange: "HK", Currency: "HKD"})
			view.Frame()
			for _, tabName := range []string{"行情走势", "资金分析", "概览"} {
				if _, ok := view.AccessByRole(ui.RoleTab, tabName); !ok {
					t.Fatalf("HK missing tab %q: %q", tabName, view.Texts())
				}
			}
			if _, ok := view.AccessByRole(ui.RoleTab, "龙虎榜"); ok {
				t.Fatalf("HK should hide 龙虎榜 tab: %q", view.Texts())
			}
		})
	}

	// Verify disk persistence round-trip for new detail cache fields and shared limit-up pools.
	cacheDir := t.TempDir()
	writer := &app{ctx: t.Context()}
	writer.openDetailCacheAt(cacheDir)
	writer.detailCache.saveQuoteMeta("601288", market.QuoteMeta{PE: floatPtr(6.42), TotalMarketCap: floatPtr(2.6e12)}, now)
	writer.detailCache.savePlate("601288", market.PlateAnalysis{Primary: &market.PlateItem{Name: "银行", Code: "BK0475.BK", Change: floatPtr(1.85)}}, now)
	writer.detailCache.saveFund("601288", market.FundAnalysis{Today: &market.FundToday{MainNetIn: floatPtr(1.25e8), MarketRank: "12/5100"}}, now)
	writer.detailCache.saveBillDates("601288", []market.BillboardHistoryDate{{Date: "2026-11-26", RangeDays: 1}}, now)
	writer.detailCache.saveStockBillboard("601288", "2026-11-26", market.StockBillboard{Date: "2026-11-26", Ranges: []market.BillboardRange{{RangeType: "1", NetValue: floatPtr(9.5e7)}}}, now)
	writer.detailCache.saveHotRank("601288", market.StockHotRank{Source: "eastmoney", Current: &market.HotRankCurrent{Rank: 18}}, now)
	writer.detailCache.saveLimitUps("601288", []market.LimitUpRecord{{Date: "2026-11-26", Boards: 2, BoardsText: "3天2板"}}, now)
	writer.detailCache.saveOverview("601288", market.OverviewData{Profile: market.CompanyProfile{FullName: "中国农业银行股份有限公司"}}, now)
	writer.detailCache.saveNotices("601288", []market.StockNotice{{ArtCode: "AN1", Date: "2026-11-26", Title: "2026年度利润分配公告"}}, now)
	writer.detailCache.saveTHSTradeDays([]string{"2026-11-25", "2026-11-26"}, now)
	writer.detailCache.saveLimitPool("2026-11-25", []market.LimitUpPoolEntry{{Code: "601288", LimitUpRecord: market.LimitUpRecord{Date: "2026-11-25", Boards: 1}}}, now)

	reader := &app{ctx: t.Context()}
	reader.openDetailCacheAt(cacheDir)
	d := newStockDetail(market.Stock{Code: "601288", Name: "农业银行", Exchange: "SH"})
	reader.hydrateStockDetail(d)
	if d.quoteMeta.value.PE == nil || *d.quoteMeta.value.PE != 6.42 ||
		d.plate.value.Primary == nil || d.plate.value.Primary.Name != "银行" ||
		d.fund.value.Today == nil || d.fund.value.Today.MarketRank != "12/5100" ||
		len(d.billDates.value) != 1 || d.stockBill["2026-11-26"] == nil ||
		d.hotRank.value.Current == nil || d.hotRank.value.Current.Rank != 18 ||
		len(d.limitUps.value) != 1 || d.overview.value.Profile.FullName == "" ||
		len(d.notices.value) != 1 {
		t.Fatalf("new detail cache fields did not hydrate cleanly")
	}
	if days, ok := reader.detailCache.thsTradeDays(now); !ok || len(days) != 2 {
		t.Fatalf("shared ths trade days did not persist: %v %v", days, ok)
	}
	if pool, ok := reader.detailCache.limitPool("2026-11-25", now); !ok || len(pool) != 1 || pool[0].Code != "601288" {
		t.Fatalf("shared settled limit pool did not persist: %+v %v", pool, ok)
	}
}
