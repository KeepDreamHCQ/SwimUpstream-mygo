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

func TestStockDetailHighLowPercentAtBothWindowSizes(t *testing.T) {
	f := func(v float64) *float64 { return &v }
	cases := []struct {
		value, prev *float64
		digits      int
		want        string
	}{
		{nil, f(7.83), 2, "—"},
		{f(8.05), nil, 2, "8.05"},
		{f(8.05), f(0), 2, "8.05"},
		{f(8.05), f(7.83), 2, "8.05(+2.81%)"},
		{f(7.81), f(7.83), 2, "7.81(-0.26%)"},
		{f(7.83), f(7.83), 2, "7.83(0.00%)"},
		{f(435), f(430), 4, "435.0000(+1.16%)"},
	}
	for _, tc := range cases {
		if got := priceWithPercent(tc.value, tc.prev, tc.digits); got != tc.want {
			t.Fatalf("priceWithPercent(%v, %v, %d) = %q, want %q", tc.value, tc.prev, tc.digits, got, tc.want)
		}
	}

	now := time.Date(2026, 11, 24, 13, 34, 0, 0, market.Beijing)
	for _, size := range [][2]int{{windowWidth, windowHeight}, {minWindowWidth, minWindowHeight}} {
		t.Run(fmt.Sprintf("%dx%d", size[0], size[1]), func(t *testing.T) {
			a := stockDetailFixture(t)
			d := a.market.detail
			d.raw.value = nil
			d.quote = marketRead[market.Quote]{at: now, value: market.Quote{
				PreviousClose: 78_300,
				Open:          78_500,
				High:          80_500,
				Low:           78_100,
				Last:          market.MinuteQuote{At: now, Price: 80_200},
			}}
			view := ui.NewTester(a.view, size[0], size[1])
			for _, want := range []string{"8.05(+2.81%)", "7.81(-0.26%)"} {
				if !view.HasText(want) {
					t.Fatalf("missing high/low percentage %q at %v: %q", want, size, view.Texts())
				}
			}
			for _, label := range []string{"今开", "昨收", "最高", "最低"} {
				node, ok := view.AccessByRole(ui.RoleStatus, label)
				if !ok || node.Offscreen || node.Bounds.W < 20 || node.Bounds.X+node.Bounds.W > float32(size[0]) {
					t.Fatalf("%s label layout broken at %v: %+v", label, size, node)
				}
			}

			// Long HK 4-decimal high/low values must not squash labels or overflow the row at minimum width.
			d.stock = market.Stock{Code: "00700.HK", Exchange: "HK", Currency: "HKD", Name: "腾讯控股"}
			d.quote.value = market.Quote{
				PreviousClose: 4_300_000,
				Open:          4_310_000,
				High:          4_350_000,
				Low:           4_280_000,
				Last:          market.MinuteQuote{At: now, Price: 4_320_000},
			}
			view.Frame()
			for _, want := range []string{"435.0000(+1.16%)", "428.0000(-0.47%)"} {
				if !view.HasText(want) {
					t.Fatalf("missing HK high/low percentage %q at %v: %q", want, size, view.Texts())
				}
			}
			for _, label := range []string{"最高", "最低"} {
				node, ok := view.AccessByRole(ui.RoleStatus, label)
				if !ok || node.Offscreen || node.Bounds.W < 20 || node.Bounds.X+node.Bounds.W > float32(size[0]) {
					t.Fatalf("%s label squashed with HK value at %v: %+v", label, size, node)
				}
			}

			// Without previous close, high/low fall back to bare prices without parentheses.
			d.quote.value.PreviousClose = 0
			view.Frame()
			if !view.HasText("435.0000") || !view.HasText("428.0000") || view.HasText("435.0000(") || view.HasText("428.0000(") {
				t.Fatalf("unexpected percentage without previous close at %v: %q", size, view.Texts())
			}
		})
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
			if size[0] == minWindowWidth {
				view.Scroll(w/2, h-30, 0, 155)
			}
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
			if err := view.Click("周 K"); err != nil {
				t.Fatal(err)
			}
			if d.period != weekChart {
				t.Fatalf("period=%v, want week", d.period)
			}
			if err := view.Click("恢复默认"); err != nil {
				t.Fatal(err)
			}
			if d.period != dayChart || !d.indicators.macd || d.indicators.ma != [len(averages)]bool{} || d.indicators.extremes || !d.showSHIndex || !d.showMainFlow || d.adjust != market.ForwardAdjusted {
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
				view.Scroll(w/2, h-30, 0, 275)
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

			if size[0] == minWindowWidth {
				view.Scroll(w/2, h-30, 0, -120)
			}
			click("恢复默认")
			if size[0] == minWindowWidth {
				view.Scroll(w/2, h-30, 0, 120)
			}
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
				view.Scroll(w/2, h-30, 0, 275)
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

			if size[0] == minWindowWidth {
				view.Scroll(w/2, h-30, 0, -120)
			}
			if err := view.Click("恢复默认"); err != nil {
				t.Fatal(err)
			}
			if size[0] == minWindowWidth {
				view.Scroll(w/2, h-30, 0, 120)
			}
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
				view.Scroll(w/2, h-30, 0, 220)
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
				view.Scroll(w/2, h-30, 0, -220)
			}
			view.Frame()
			for _, live := range []string{"8.02", "+0.19  +2.43%", "8.05(+2.81%)", "7.81(-0.26%)", "3.07%"} {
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
			if size[0] == minWindowWidth {
				view.Scroll(w/2, h-30, 0, 155)
			}
			click("分时")
			if _, ok := view.AccessByRole(ui.RoleImage, "分时图"); !ok {
				t.Fatalf("persisted intraday chart not rendered: %q", view.Texts())
			}
			click("5 分")
			if _, ok := view.AccessByRole(ui.RoleImage, "5 分图"); !ok {
				t.Fatalf("persisted 5-min chart not rendered: %q", view.Texts())
			}
			click("年 K")
			if _, ok := view.AccessByRole(ui.RoleImage, "年 K图"); !ok {
				t.Fatalf("Year K chart was not hydrated from persisted Month bars: %q", view.Texts())
			}

			// Verify persisted analysis sections.
			if size[0] == minWindowWidth {
				view.Scroll(w/2, h-30, 0, -155)
			}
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
			if size[0] == minWindowWidth {
				view.Scroll(w/2, h-30, 0, 180)
			}
			if err := view.Click("分时"); err != nil {
				t.Fatal(err)
			}
			if size[0] == minWindowWidth {
				view.Scroll(w/2, h-30, 0, 280)
			}
			if !view.HasText("五档") || !view.HasText("7.87") || !view.HasText("7.88") {
				t.Fatalf("missing 5-level order book in intraday view: %q", view.Texts())
			}
			if size[0] == minWindowWidth {
				view.Scroll(w/2, h-30, 0, -280)
			}
			if err := view.Click("收起五档"); err != nil {
				t.Fatal(err)
			}
			if !d.orderBookCollapsed {
				t.Fatal("order book did not collapse")
			}
			if err := view.Click("1 分"); err != nil {
				t.Fatal(err)
			}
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

func TestOrderBookModeTabsStayOnSingleRow(t *testing.T) {
	now := time.Date(2026, 11, 30, 9, 56, 0, 0, market.Beijing)
	books := []struct {
		name  string
		weibi string
		book  market.OrderBook
	}{
		{
			name:  "normal",
			weibi: "委 +25.93%",
			book: market.OrderBook{
				At:   now,
				Buy:  [5]market.OrderLevel{{Price: 41_060, Volume: 800}, {Price: 41_040, Volume: 300}, {Price: 41_030, Volume: 400}, {Price: 41_010, Volume: 3400}, {Price: 41_000, Volume: 1900}},
				Sell: [5]market.OrderLevel{{Price: 41_070, Volume: 1000}, {Price: 41_090, Volume: 1500}, {Price: 41_100, Volume: 100}, {Price: 41_130, Volume: 500}, {Price: 41_160, Volume: 900}},
			},
		},
		{
			name:  "extreme_weibi",
			weibi: "委 -100.00%",
			book: market.OrderBook{
				At:   now,
				Sell: [5]market.OrderLevel{{Price: 41_070, Volume: 1000}},
			},
		},
	}
	for _, tc := range books {
		for _, size := range [][2]int{{windowWidth, windowHeight}, {minWindowWidth, minWindowHeight}} {
			t.Run(fmt.Sprintf("%s/%dx%d", tc.name, size[0], size[1]), func(t *testing.T) {
				a := stockDetailFixture(t)
				d := a.market.detail
				d.period = intradayChart
				book := tc.book
				d.quote.value.OrderBook = &book

				view := ui.NewTester(a.view, size[0], size[1])
				w, h := float32(size[0]), float32(size[1])
				if size[0] < 780 {
					view.Scroll(w/2, h-30, 0, 480)
				}
				tabList, listOK := view.AccessByRole(ui.RoleTabList, "盘口口径")
				volTab, volOK := view.AccessByRole(ui.RoleTab, "量")
				amtTab, amtOK := view.AccessByRole(ui.RoleTab, "额")
				titleBounds, titleOK := view.Find("五档")
				weibiBounds, weibiOK := view.Find(tc.weibi)
				if !listOK || !volOK || !amtOK || !titleOK || !weibiOK {
					t.Fatalf("missing order book header elements: list=%v vol=%v amt=%v title=%v weibi=%v texts=%q",
						listOK, volOK, amtOK, titleOK, weibiOK, view.Texts())
				}
				if volTab.Bounds.Y != amtTab.Bounds.Y || amtTab.Bounds.X < volTab.Bounds.X+volTab.Bounds.W ||
					tabList.Bounds.H != fieldHeight {
					t.Fatalf("量/额 tabs wrapped or overlapped: vol=%+v amt=%+v list=%+v",
						volTab.Bounds, amtTab.Bounds, tabList.Bounds)
				}
				if titleBounds.W == 0 || weibiBounds.W == 0 ||
					titleBounds.X+titleBounds.W > weibiBounds.X || weibiBounds.X+weibiBounds.W > tabList.Bounds.X {
					t.Fatalf("order book header clipped or overlapped: title=%+v weibi=%+v list=%+v",
						titleBounds, weibiBounds, tabList.Bounds)
				}
				// Verify period tabs still fit one row at default width and wrap cleanly at min width.
				if periodList, ok := view.AccessByRole(ui.RoleTabList, "行情周期"); !ok {
					t.Fatalf("missing 行情周期 tab list")
				} else if size[0] == windowWidth && periodList.Bounds.H != fieldHeight {
					t.Fatalf("行情周期 wrapped at default width: %+v", periodList.Bounds)
				} else if size[0] == minWindowWidth && periodList.Bounds.H <= fieldHeight {
					t.Fatalf("行情周期 should wrap at min width: %+v", periodList.Bounds)
				}
			})
		}
	}
}

func TestAlignIndexOverlayAcrossPeriods(t *testing.T) {
	t.Run("intraday aligns on previous close and leaves HK non-A hours blank", func(t *testing.T) {
		day := time.Date(2026, 11, 30, 0, 0, 0, 0, market.Beijing)
		stockPoints := []chartPoint{
			{bar: market.Bar{At: day.Add(9*time.Hour + 30*time.Minute), Close: 10.05}},
			{bar: market.Bar{At: day.Add(9*time.Hour + 31*time.Minute), Close: 10.20}},
			{bar: market.Bar{At: day.Add(11*time.Hour + 45*time.Minute), Close: 10.30}}, // HK-only session
		}
		idxQuote := market.Quote{
			PreviousClose: 36_000_000, // 3600.00
			Minutes: []market.MinuteQuote{
				{At: day.Add(9*time.Hour + 30*time.Minute), Price: 36_000_000}, // 3600.00 (0%)
				{At: day.Add(9*time.Hour + 31*time.Minute), Price: 36_360_000}, // 3636.00 (+1%)
			},
		}
		ov := alignIndexOverlay(stockPoints, intradayChart, 10.0, idxQuote, nil)
		if !ov.hasAny || len(ov.points) != 3 {
			t.Fatalf("unexpected overlay: %+v", ov)
		}
		if !ov.points[0].valid || math.Abs(ov.points[0].mapped-10.0) > 1e-6 || math.Abs(ov.points[0].pct) > 1e-6 {
			t.Fatalf("point 0 = %+v, want mapped=10.0 pct=0", ov.points[0])
		}
		if !ov.points[1].valid || math.Abs(ov.points[1].mapped-10.10) > 1e-6 || math.Abs(ov.points[1].pct-0.01) > 1e-6 {
			t.Fatalf("point 1 = %+v, want mapped=10.10 pct=+0.01", ov.points[1])
		}
		if ov.points[2].valid {
			t.Fatalf("HK-only minute should remain unmatched: %+v", ov.points[2])
		}
		// Different trading dates should not align.
		otherDay := day.AddDate(0, 0, -1)
		staleIdx := market.Quote{
			PreviousClose: 36_000_000,
			Minutes:       []market.MinuteQuote{{At: otherDay.Add(9*time.Hour + 30*time.Minute), Price: 36_000_000}},
		}
		if mismatch := alignIndexOverlay(stockPoints, intradayChart, 10.0, staleIdx, nil); mismatch.hasAny {
			t.Fatalf("mismatched intraday date should not align: %+v", mismatch)
		}
	})

	t.Run("daily kline re-anchors on visible window slice", func(t *testing.T) {
		d1 := time.Date(2026, 11, 24, 0, 0, 0, 0, market.Beijing)
		d2 := time.Date(2026, 11, 25, 0, 0, 0, 0, market.Beijing)
		d3 := time.Date(2026, 11, 26, 0, 0, 0, 0, market.Beijing)
		allPoints := []chartPoint{
			{bar: market.Bar{At: d1, Close: 10.0}},
			{bar: market.Bar{At: d2, Close: 20.0}},
			{bar: market.Bar{At: d3, Close: 22.0}},
		}
		idxBars := []market.Bar{
			{At: d1, Open: 3000, High: 3000, Low: 3000, Close: 3000},
			{At: d2, Open: 3600, High: 3600, Low: 3600, Close: 3600},
			{At: d3, Open: 3600, High: 3780, Low: 3600, Close: 3780}, // +5% vs d2
		}
		// Slice to [d2, d3] simulating candle zoom/pan.
		ov := alignIndexOverlay(allPoints[1:], dayChart, 0, market.Quote{}, idxBars)
		if !ov.hasAny || len(ov.points) != 2 {
			t.Fatalf("unexpected zoomed overlay: %+v", ov)
		}
		if math.Abs(ov.points[0].mapped-20.0) > 1e-6 || math.Abs(ov.points[0].pct) > 1e-6 {
			t.Fatalf("first visible point should anchor at stock close: %+v", ov.points[0])
		}
		if math.Abs(ov.points[1].pct-0.05) > 1e-6 || math.Abs(ov.points[1].mapped-21.0) > 1e-6 {
			t.Fatalf("second visible point = %+v, want pct=+0.05 mapped=21.0", ov.points[1])
		}
	})

	t.Run("week ISOWeek, quarter, year and 60m aggregation align", func(t *testing.T) {
		// Week: HK finishes Thursday 2026-11-26, SSE finishes Friday 2026-11-27 (same ISO week).
		wkStock := []chartPoint{
			{bar: market.Bar{At: time.Date(2026, 11, 20, 0, 0, 0, 0, market.Beijing), Close: 100}},
			{bar: market.Bar{At: time.Date(2026, 11, 26, 0, 0, 0, 0, market.Beijing), Close: 110}},
		}
		wkIdx := []market.Bar{
			{At: time.Date(2026, 11, 20, 0, 0, 0, 0, market.Beijing), Close: 3500},
			{At: time.Date(2026, 11, 27, 0, 0, 0, 0, market.Beijing), Close: 3570}, // +2%
		}
		wkOv := alignIndexOverlay(wkStock, weekChart, 0, market.Quote{}, wkIdx)
		if !wkOv.hasAny || !wkOv.points[1].valid || math.Abs(wkOv.points[1].pct-0.02) > 1e-6 {
			t.Fatalf("week ISOWeek alignment failed: %+v", wkOv)
		}

		// Quarter & Year derived from monthly index bars.
		monthIdx := []market.Bar{
			{At: time.Date(2025, 3, 31, 0, 0, 0, 0, market.Beijing), Open: 3000, High: 3100, Low: 2950, Close: 3000},
			{At: time.Date(2025, 6, 30, 0, 0, 0, 0, market.Beijing), Open: 3000, High: 3350, Low: 2980, Close: 3300}, // +10%
			{At: time.Date(2026, 3, 31, 0, 0, 0, 0, market.Beijing), Open: 3300, High: 3700, Low: 3200, Close: 3630}, // +10% YoY vs 2025 close 3300
		}
		qPoints := []chartPoint{
			{bar: market.Bar{At: time.Date(2025, 3, 31, 0, 0, 0, 0, market.Beijing), Close: 50}},
			{bar: market.Bar{At: time.Date(2025, 6, 30, 0, 0, 0, 0, market.Beijing), Close: 52}},
		}
		qOv := alignIndexOverlay(qPoints, quarterChart, 0, market.Quote{}, monthIdx)
		if !qOv.hasAny || math.Abs(qOv.points[1].pct-0.10) > 1e-6 {
			t.Fatalf("quarter alignment failed: %+v", qOv)
		}
		yPoints := []chartPoint{
			{bar: market.Bar{At: time.Date(2025, 12, 31, 0, 0, 0, 0, market.Beijing), Close: 50}},
			{bar: market.Bar{At: time.Date(2026, 11, 30, 0, 0, 0, 0, market.Beijing), Close: 60}},
		}
		yOv := alignIndexOverlay(yPoints, yearChart, 0, market.Quote{}, monthIdx)
		if !yOv.hasAny || math.Abs(yOv.points[1].pct-0.10) > 1e-6 {
			t.Fatalf("year alignment failed: %+v", yOv)
		}

		// 60m derived from 5m index bars.
		day := time.Date(2026, 11, 30, 0, 0, 0, 0, market.Beijing)
		fiveIdx := []market.Bar{
			{At: day.Add(10*time.Hour + 30*time.Minute), Open: 3600, High: 3610, Low: 3590, Close: 3600},
			{At: day.Add(11*time.Hour + 30*time.Minute), Open: 3600, High: 3650, Low: 3595, Close: 3636}, // +1%
		}
		hPoints := []chartPoint{
			{bar: market.Bar{At: day.Add(10*time.Hour + 30*time.Minute), Close: 20}},
			{bar: market.Bar{At: day.Add(11*time.Hour + 30*time.Minute), Close: 20.5}},
		}
		hOv := alignIndexOverlay(hPoints, hourChart, 0, market.Quote{}, fiveIdx)
		if !hOv.hasAny || math.Abs(hOv.points[1].pct-0.01) > 1e-6 {
			t.Fatalf("60m alignment failed: %+v", hOv)
		}
	})
}

func TestShanghaiIndexSharedCachePersistence(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 11, 30, 11, 0, 0, 0, market.Beijing)
	writer := &app{ctx: t.Context()}
	writer.openDetailCacheAt(dir)
	writer.detailCache.saveIndexIntraday(cachedIntraday{
		PreviousClose: 36_000_000,
		Minutes: []market.MinuteQuote{
			{At: time.Date(2026, 11, 30, 9, 30, 0, 0, market.Beijing), Price: 36_100_000},
			{At: time.Date(2026, 11, 30, 9, 31, 0, 0, market.Beijing), Price: 36_360_000},
		},
	}, now)
	writer.detailCache.saveIndexSeries(market.Day, []market.Bar{
		{At: time.Date(2026, 11, 27, 0, 0, 0, 0, market.Beijing), Open: 3580, High: 3610, Low: 3570, Close: 3600},
		{At: time.Date(2026, 11, 30, 0, 0, 0, 0, market.Beijing), Open: 3600, High: 3640, Low: 3590, Close: 3636},
	}, now)

	reader := &app{ctx: t.Context()}
	reader.openDetailCacheAt(dir)
	reader.hydrateShanghaiIndex(intradayChart)
	reader.hydrateShanghaiIndex(dayChart)
	if len(reader.shIndex.intraday.value.Minutes) != 2 || reader.shIndex.intraday.value.PreviousClose != 36_000_000 {
		t.Fatalf("index intraday did not hydrate from shared cache: %+v", reader.shIndex.intraday)
	}
	daySlot := reader.shIndex.seriesSlot(market.Day)
	if len(daySlot.value) != 2 || daySlot.value[1].Close != 3636 {
		t.Fatalf("index day series did not hydrate from shared cache: %+v", daySlot)
	}
}

func TestShanghaiIndexOverlayUIAtBothWindowSizes(t *testing.T) {
	for _, size := range [][2]int{{windowWidth, windowHeight}, {minWindowWidth, minWindowHeight}} {
		t.Run(fmt.Sprintf("%dx%d", size[0], size[1]), func(t *testing.T) {
			a := stockDetailFixture(t)
			d := a.market.detail
			// Populate shared index series matching fixture daily candles.
			daySlot := d.chartSlot().value
			var idxBars []market.Bar
			for i, pt := range daySlot.points {
				closeVal := 3500.0
				if i == len(daySlot.points)-1 {
					closeVal = 3535.0 // +1.00% vs first visible bar at 3500.0
				}
				idxBars = append(idxBars, market.Bar{
					At: pt.bar.At, Open: closeVal, High: closeVal, Low: closeVal, Close: closeVal,
				})
			}
			a.shIndex.seriesSlot(market.Day).value = idxBars
			a.shIndex.seriesSlot(market.Day).at = time.Now()
			// Populate shared intraday matching fixture intraday quote.
			firstMin := d.quote.value.Minutes[0].At
			lastMin := d.quote.value.Minutes[len(d.quote.value.Minutes)-1].At
			a.shIndex.intraday.value = market.Quote{
				PreviousClose: 36_000_000,
				Minutes: []market.MinuteQuote{
					{At: firstMin, Price: 36_000_000},
					{At: lastMin, Price: 36_360_000}, // +1.00%
				},
				Last: market.MinuteQuote{At: lastMin, Price: 36_360_000},
			}
			a.shIndex.intraday.at = time.Now()

			view := ui.NewTester(a.view, size[0], size[1])
			w, h := float32(size[0]), float32(size[1])
			if size[0] == minWindowWidth {
				view.Scroll(w/2, h-30, 0, 120)
				view.Move(0, 0)
			}

			// Default on: unified 指标 button replaces standalone 叠加上证, SSE overlay renders immediately.
			if !d.showSHIndex || !view.HasText("上证指数 ---") || view.HasText("叠加上证") {
				t.Fatalf("overlay should be on by default without standalone button: %q", view.Texts())
			}
			plot, ok := view.AccessByRole(ui.RoleImage, "日 K图")
			if !ok || !strings.Contains(plot.Description, "上证 3535.00 (同期 +1.00%)") {
				t.Fatalf("day chart description missing default SSE overlay: %+v", plot)
			}
			// Toggling off and back on inside the unified popover updates chart cleanly.
			if err := view.Click("指标"); err != nil {
				t.Fatalf("click 指标 failed at %dx%d: %v", size[0], size[1], err)
			}
			if !d.indicatorMenuOpen {
				t.Fatalf("indicator popover did not open at %dx%d", size[0], size[1])
			}
			clickIndicatorCheckbox(t, view, "上证指数")
			if d.showSHIndex || view.HasText("上证指数 ---") {
				t.Fatalf("overlay did not turn off cleanly at %dx%d: %q", size[0], size[1], view.Texts())
			}
			clickIndicatorCheckbox(t, view, "上证指数")
			if !d.showSHIndex || !view.HasText("上证指数 ---") {
				t.Fatalf("overlay did not turn back on cleanly at %dx%d: %q", size[0], size[1], view.Texts())
			}
			view.Key(0, ui.KeyEscape)
			view.Move(0, 0)
			if d.indicatorMenuOpen {
				t.Fatalf("Escape did not close indicator popover at %dx%d", size[0], size[1])
			}

			// Switch to intraday and verify previous-close alignment readout.
			d.period = intradayChart
			view.Frame()
			intraPlot, ok := view.AccessByRole(ui.RoleImage, "分时图")
			if !ok || !strings.Contains(intraPlot.Description, "上证 3636.00 (+1.00%)") {
				t.Fatalf("intraday description missing SSE overlay: %+v", intraPlot)
			}

			// Error state surfaces message and adjacent retry button.
			a.shIndex.intraday.value = market.Quote{}
			a.shIndex.intraday.err = errors.New("网络异常")
			view.Frame()
			if !view.HasText("上证指数获取失败 · 网络异常") {
				t.Fatalf("missing index error label: %q", view.Texts())
			}
			if retry, ok := view.AccessByRole(ui.RoleButton, "重试上证指数"); !ok || retry.Disabled {
				t.Fatalf("missing retry button for index error: %+v", retry)
			}

			// Loading state shows loading indicator when no data is cached.
			pending, cancel := context.WithCancel(t.Context())
			defer cancel()
			a.shIndex.intraday.err = nil
			a.shIndex.intraday.pending = pending
			view.Frame()
			if !view.HasText("上证指数加载中…") {
				t.Fatalf("missing index loading status: %q", view.Texts())
			}
			a.shIndex.intraday.pending = nil

			// Reset chart restores SSE overlay to default on.
			d.showSHIndex = false
			d.resetChart()
			view.Frame()
			if !d.showSHIndex || !view.HasText("上证指数 ---") {
				t.Fatalf("resetChart did not restore default SSE overlay: %q", view.Texts())
			}
		})
	}
}

func TestAlignMainFlowOverlayAcrossPeriods(t *testing.T) {
	t.Run("intraday matches date, preserves inflow/outflow, handles legacy cache", func(t *testing.T) {
		day := time.Date(2026, 11, 30, 0, 0, 0, 0, market.Beijing)
		in1, out1 := 1_970_381_149.0, 2_221_957_005.0
		points := []chartPoint{
			{bar: market.Bar{At: day.Add(9*time.Hour + 30*time.Minute), Close: 1458}},
			{bar: market.Bar{At: day.Add(9*time.Hour + 31*time.Minute), Close: 1465}},
			{bar: market.Bar{At: day.Add(9*time.Hour + 32*time.Minute), Close: 1466}},
		}
		fund := market.FundAnalysis{
			Intraday: []market.FundIntradayPoint{
				{Time: "09:30", Date: "2026-11-30", MainNetInflow: 50_000_000},
				{Time: "09:31", Date: "2026-11-30", MainNetInflow: -251_575_856, MainInflow: &in1, MainOutflow: &out1},
			},
		}
		ov := alignMainFlowOverlay(points, intradayChart, fund, day, nil)
		if !ov.hasAny || !ov.intraday || len(ov.points) != 3 {
			t.Fatalf("unexpected intraday overlay: %+v", ov)
		}
		if !ov.points[0].valid || ov.points[0].net != 50_000_000 {
			t.Fatalf("point 0 mismatch: %+v", ov.points[0])
		}
		if !ov.points[1].valid || ov.points[1].net != -251_575_856 || ov.points[1].inflow == nil || *ov.points[1].inflow != in1 || ov.points[1].outflow == nil || *ov.points[1].outflow != out1 {
			t.Fatalf("point 1 mismatch: %+v", ov.points[1])
		}
		if ov.points[2].valid {
			t.Fatalf("unmatched minute should remain invalid: %+v", ov.points[2])
		}

		// Mismatched date is rejected.
		staleFund := market.FundAnalysis{
			Intraday: []market.FundIntradayPoint{{Time: "09:30", Date: "2026-11-27", MainNetInflow: 100}},
		}
		if stale := alignMainFlowOverlay(points, intradayChart, staleFund, day, nil); stale.hasAny {
			t.Fatalf("mismatched trading day should not align: %+v", stale)
		}

		// Legacy cache without Date falls back to fundAt Beijing date.
		legacyFund := market.FundAnalysis{
			Intraday: []market.FundIntradayPoint{{Time: "09:30", MainNetInflow: 12_000_000}},
		}
		if okOv := alignMainFlowOverlay(points, intradayChart, legacyFund, day.Add(10*time.Hour), nil); !okOv.hasAny || !okOv.points[0].valid {
			t.Fatalf("legacy intraday cache on same day should align: %+v", okOv)
		}
		if badOv := alignMainFlowOverlay(points, intradayChart, legacyFund, day.AddDate(0, 0, -1), nil); badOv.hasAny {
			t.Fatalf("legacy intraday cache from previous day should not align: %+v", badOv)
		}
	})

	t.Run("daily merges EastMoney history with Tencent live today and slices cleanly", func(t *testing.T) {
		d1 := time.Date(2026, 11, 25, 0, 0, 0, 0, market.Beijing)
		d2 := time.Date(2026, 11, 26, 0, 0, 0, 0, market.Beijing)
		d3 := time.Date(2026, 11, 27, 0, 0, 0, 0, market.Beijing)
		d4 := time.Date(2026, 11, 30, 0, 0, 0, 0, market.Beijing)
		points := []chartPoint{
			{bar: market.Bar{At: d1, Close: 10}},
			{bar: market.Bar{At: d2, Close: 11}},
			{bar: market.Bar{At: d3, Close: 12}},
			{bar: market.Bar{At: d4, Close: 12.5}},
		}
		emDaily := []market.FundDailyPoint{
			{Date: "2026-11-26", MainNetIn: 80_000_000},
			{Date: "2026-11-27", MainNetIn: -90_000_000},
		}
		fund := market.FundAnalysis{
			Daily: []market.FundDailyPoint{
				{Date: "2026-11-27", MainNetIn: -95_000_000}, // Tencent overrides overlap
				{Date: "2026-11-30", MainNetIn: 125_000_000}, // Today live bar
			},
		}
		ov := alignMainFlowOverlay(points[1:], dayChart, fund, d4, emDaily)
		if !ov.hasAny || ov.intraday || len(ov.points) != 3 {
			t.Fatalf("unexpected daily overlay: %+v", ov)
		}
		if ov.points[0].net != 80_000_000 || ov.points[1].net != -95_000_000 || ov.points[2].net != 125_000_000 {
			t.Fatalf("daily merge values wrong: %+v", ov.points)
		}
	})

	t.Run("week and month aggregate daily flows and drop stubby leading bucket", func(t *testing.T) {
		// Build 26 daily points: 1 stub day at end of Sep (2026-09-30, Wed) + 25 days across Oct & Nov.
		var emDaily []market.FundDailyPoint
		emDaily = append(emDaily, market.FundDailyPoint{Date: "2026-09-30", MainNetIn: 999_000_000})
		for d := 1; d <= 20; d++ {
			emDaily = append(emDaily, market.FundDailyPoint{
				Date:      fmt.Sprintf("2026-10-%02d", d),
				MainNetIn: 10_000_000,
			})
		}
		for d := 2; d <= 6; d++ {
			emDaily = append(emDaily, market.FundDailyPoint{
				Date:      fmt.Sprintf("2026-11-%02d", d),
				MainNetIn: -5_000_000,
			})
		}
		monthPoints := []chartPoint{
			{bar: market.Bar{At: time.Date(2026, 9, 30, 0, 0, 0, 0, market.Beijing), Close: 10}},
			{bar: market.Bar{At: time.Date(2026, 10, 30, 0, 0, 0, 0, market.Beijing), Close: 11}},
			{bar: market.Bar{At: time.Date(2026, 11, 6, 0, 0, 0, 0, market.Beijing), Close: 12}},
		}
		mOv := alignMainFlowOverlay(monthPoints, monthChart, market.FundAnalysis{}, time.Now(), emDaily)
		if !mOv.hasAny || mOv.points[0].valid {
			t.Fatalf("stubby leading month bucket should be dropped: %+v", mOv.points)
		}
		if !mOv.points[1].valid || mOv.points[1].net != 200_000_000 {
			t.Fatalf("October month sum mismatch: %+v", mOv.points[1])
		}
		if !mOv.points[2].valid || mOv.points[2].net != -25_000_000 {
			t.Fatalf("November in-progress month sum mismatch: %+v", mOv.points[2])
		}

		// Week aggregation across ISOWeek boundary (HK Thu vs A-share Fri in same week).
		wkDaily := []market.FundDailyPoint{
			{Date: "2026-11-23", MainNetIn: 30_000_000},
			{Date: "2026-11-27", MainNetIn: -10_000_000},
		}
		wkPoints := []chartPoint{
			{bar: market.Bar{At: time.Date(2026, 11, 26, 0, 0, 0, 0, market.Beijing), Close: 100}},
		}
		wkOv := alignMainFlowOverlay(wkPoints, weekChart, market.FundAnalysis{}, time.Now(), wkDaily)
		if !wkOv.hasAny || !wkOv.points[0].valid || wkOv.points[0].net != 20_000_000 {
			t.Fatalf("weekly ISOWeek aggregation mismatch: %+v", wkOv.points)
		}
	})

	t.Run("unsupported periods return false and empty overlay", func(t *testing.T) {
		pts := []chartPoint{{bar: market.Bar{At: time.Date(2026, 11, 30, 10, 0, 0, 0, market.Beijing), Close: 10}}}
		for _, p := range []int{fiveDayChart, quarterChart, yearChart, twoHourChart, hourChart, halfHourChart, quarterHourChart, fiveMinuteChart, oneMinuteChart} {
			if supportsMainFlowPeriod(p) {
				t.Fatalf("period %d should not support main flow", p)
			}
			if ov := alignMainFlowOverlay(pts, p, market.FundAnalysis{}, time.Now(), nil); ov.hasAny {
				t.Fatalf("unsupported period %d returned non-empty overlay: %+v", p, ov)
			}
		}
	})
}

func TestDailyFlowCachePersistence(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 11, 30, 11, 0, 0, 0, market.Beijing)
	writer := &app{ctx: t.Context()}
	writer.openDetailCacheAt(dir)
	writer.detailCache.saveDailyFlow("600519", []market.FundDailyPoint{
		{Date: "2026-11-26", MainNetIn: 50_000_000},
		{Date: "bad", MainNetIn: 1},
		{Date: "2026-11-27", MainNetIn: -99_238_944},
	}, now)

	reader := &app{ctx: t.Context()}
	reader.openDetailCacheAt(dir)
	d := newStockDetail(market.StockByCode("600519"))
	reader.hydrateStockDetail(d)
	if len(d.dailyFlow.value) != 2 || d.dailyFlow.value[0].Date != "2026-11-26" || d.dailyFlow.value[1].MainNetIn != -99_238_944 {
		t.Fatalf("daily flow did not hydrate cleanly from disk cache: %+v", d.dailyFlow)
	}
}

func TestMainFlowOverlayUIAtBothWindowSizes(t *testing.T) {
	for _, size := range [][2]int{{windowWidth, windowHeight}, {minWindowWidth, minWindowHeight}} {
		t.Run(fmt.Sprintf("%dx%d", size[0], size[1]), func(t *testing.T) {
			a := stockDetailFixture(t)
			d := a.market.detail
			daySlot := d.chartSlot().value
			lastDay := daySlot.points[len(daySlot.points)-1].bar.At.In(market.Beijing).Format(time.DateOnly)
			prevDay := daySlot.points[len(daySlot.points)-2].bar.At.In(market.Beijing).Format(time.DateOnly)

			// Populate SSE index + daily & intraday main flow matching fixture.
			var idxBars []market.Bar
			for i, pt := range daySlot.points {
				closeVal := 3500.0
				if i == len(daySlot.points)-1 {
					closeVal = 3535.0
				}
				idxBars = append(idxBars, market.Bar{At: pt.bar.At, Open: closeVal, High: closeVal, Low: closeVal, Close: closeVal})
			}
			a.shIndex.seriesSlot(market.Day).value = idxBars
			a.shIndex.seriesSlot(market.Day).at = time.Now()

			d.dailyFlow.value = []market.FundDailyPoint{
				{Date: prevDay, MainNetIn: -60_000_000},
				{Date: lastDay, MainNetIn: 125_000_000},
			}
			d.dailyFlow.at = time.Now()

			firstMin := d.quote.value.Minutes[0].At.In(market.Beijing)
			lastMin := d.quote.value.Minutes[len(d.quote.value.Minutes)-1].At.In(market.Beijing)
			inVal, outVal := 1_970_000_000.0, 2_222_000_000.0
			d.fund.value = market.FundAnalysis{
				Intraday: []market.FundIntradayPoint{
					{Time: firstMin.Format("15:04"), Date: firstMin.Format(time.DateOnly), MainNetInflow: 40_000_000},
					{Time: lastMin.Format("15:04"), Date: lastMin.Format(time.DateOnly), MainNetInflow: -252_000_000, MainInflow: &inVal, MainOutflow: &outVal},
				},
				Daily: []market.FundDailyPoint{
					{Date: lastDay, MainNetIn: 125_000_000},
				},
			}
			d.fund.at = time.Now()

			view := ui.NewTester(a.view, size[0], size[1])
			w, h := float32(size[0]), float32(size[1])
			if size[0] == minWindowWidth {
				view.Scroll(w/2, h-30, 0, 120)
				view.Move(0, 0)
			}

			// Default on for both overlays, with no standalone overlay buttons.
			if !d.showMainFlow || !d.showSHIndex || !view.HasText("主力净流入") || !view.HasText("主力净流出") || view.HasText("叠加主力") || view.HasText("叠加上证") {
				t.Fatalf("main flow and SSE overlays should be on by default without standalone buttons: %q", view.Texts())
			}
			bothPlot, ok := view.AccessByRole(ui.RoleImage, "日 K图")
			if !ok || !strings.Contains(bothPlot.Description, "上证 3535.00") || !strings.Contains(bothPlot.Description, "主力净 +1.25亿元") {
				t.Fatalf("default combined SSE + main flow description incomplete: %+v", bothPlot)
			}
			// Toggle both off and back on inside a single open popover session.
			if err := view.Click("指标"); err != nil {
				t.Fatalf("click 指标 failed at %dx%d: %v", size[0], size[1], err)
			}
			clickIndicatorCheckbox(t, view, "主力资金")
			if d.showMainFlow || !d.indicatorMenuOpen || view.HasText("主力净流入") {
				t.Fatalf("main flow overlay did not turn off while keeping popover open at %dx%d: open=%v texts=%q", size[0], size[1], d.indicatorMenuOpen, view.Texts())
			}
			clickIndicatorCheckbox(t, view, "上证指数")
			if d.showSHIndex || !d.indicatorMenuOpen {
				t.Fatalf("multi-select SSE checkbox failed or closed popover prematurely at %dx%d", size[0], size[1])
			}
			clickIndicatorCheckbox(t, view, "主力资金")
			clickIndicatorCheckbox(t, view, "上证指数")
			if !d.showMainFlow || !d.showSHIndex || !d.indicatorMenuOpen {
				t.Fatalf("re-enabling overlays in popover failed at %dx%d", size[0], size[1])
			}
			view.Key(0, ui.KeyEscape)
			view.Move(0, 0)

			// Fault isolation: transient EastMoney error does not block Tencent daily data.
			d.dailyFlow.err = errors.New("东财连接重置")
			view.Frame()
			if view.HasText("主力资金更新失败") || view.HasText("主力资金获取失败") {
				t.Fatalf("transient EastMoney error should not show error banner when Tencent daily data exists: %q", view.Texts())
			}
			d.dailyFlow.err = nil

			// Intraday shows signed net inflow + inflow/outflow breakdown.
			d.period = intradayChart
			view.Frame()
			intraPlot, ok := view.AccessByRole(ui.RoleImage, "分时图")
			if !ok || !strings.Contains(intraPlot.Description, "主力净 -2.52亿元 (入 19.70亿 / 出 22.22亿)") {
				t.Fatalf("intraday description missing main flow breakdown: %+v", intraPlot)
			}

			// Unsupported period displays clear status text.
			d.period = fiveDayChart
			d.minutes.value[fiveDayChart] = d.charts[chartChoice{period: dayChart, adjust: market.ForwardAdjusted}].value
			d.minutes.at = time.Now()
			view.Frame()
			if !view.HasText("当前周期暂不支持主力资金") {
				t.Fatalf("unsupported period should indicate status: %q", view.Texts())
			}

			// Weekly period displays aggregated legend label.
			d.period = weekChart
			d.charts[chartChoice{period: weekChart, adjust: d.adjust}] = d.charts[chartChoice{period: dayChart, adjust: d.adjust}]
			view.Frame()
			if !view.HasText("主力净流入(日汇总)") {
				t.Fatalf("week chart should show daily-aggregated legend: %q", view.Texts())
			}

			// HK daily uses 港元 currency; HK intraday shows clean empty state without error.
			origStock := d.stock
			origFund := d.fund
			d.stock = market.Stock{Code: "00700.HK", Name: "腾讯控股", Exchange: "HK", Currency: "HKD"}
			d.fund = marketRead[market.FundAnalysis]{}
			d.period = dayChart
			d.dailyFlow.value = []market.FundDailyPoint{{Date: lastDay, MainNetIn: 167_000_000}}
			view.Frame()
			hkPlot, ok := view.AccessByRole(ui.RoleImage, "日 K图")
			if !ok || !strings.Contains(hkPlot.Description, "主力净 +1.67亿港元") {
				t.Fatalf("HK day chart should format currency as 港元: %+v", hkPlot)
			}
			d.period = intradayChart
			view.Frame()
			if !view.HasText("暂无同期主力数据") || view.HasText("主力资金获取失败") {
				t.Fatalf("HK intraday should show clean empty status without error: %q", view.Texts())
			}
			d.stock = origStock
			d.fund = origFund

			// Error & retry button state on A-share intraday.
			d.fund.value = market.FundAnalysis{}
			d.fund.err = errors.New("网络超时")
			view.Frame()
			if !view.HasText("主力资金获取失败 · 网络超时") {
				t.Fatalf("missing main flow error label: %q", view.Texts())
			}
			if retry, ok := view.AccessByRole(ui.RoleButton, "重试主力资金"); !ok || retry.Disabled {
				t.Fatalf("missing retry button for main flow error: %+v", retry)
			}

			// Loading state.
			pending, cancel := context.WithCancel(t.Context())
			defer cancel()
			d.fund.err = nil
			d.fund.pending = pending
			view.Frame()
			if !view.HasText("主力资金加载中…") {
				t.Fatalf("missing main flow loading status: %q", view.Texts())
			}
			d.fund.pending = nil

			// Reset restores both overlays to default on.
			d.showMainFlow = false
			d.showSHIndex = false
			d.resetChart()
			view.Frame()
			if !d.showMainFlow || !d.showSHIndex || !view.HasText("主力净流入") {
				t.Fatalf("resetChart did not restore default main flow & SSE overlays: %q", view.Texts())
			}
		})
	}
}

func clickIndicatorCheckbox(t *testing.T, view *ui.Tester, label string) {
	t.Helper()
	cb, ok := view.AccessByRole(ui.RoleCheckBox, label)
	if !ok {
		t.Fatalf("indicator checkbox %q not found in accessibility tree; texts=%q", label, view.Texts())
	}
	if cb.Disabled {
		t.Fatalf("indicator checkbox %q is unexpectedly disabled: %+v", label, cb)
	}
	if popup, found := view.AccessByRole(ui.RolePopup, ""); found {
		clipTop := popup.Bounds.Y + spaceSM
		clipBot := popup.Bounds.Y + popup.Bounds.H - spaceSM
		cx, cy := popup.Bounds.X+popup.Bounds.W/2, popup.Bounds.Y+popup.Bounds.H/2
		for range 8 {
			if !cb.Offscreen && cb.Bounds.Y >= clipTop && cb.Bounds.Y+cb.Bounds.H <= clipBot {
				break
			}
			dy := float32(80)
			if cb.Bounds.Y < clipTop {
				dy = -80
			}
			view.Scroll(cx, cy, 0, dy)
			cb, _ = view.AccessByRole(ui.RoleCheckBox, label)
		}
	}
	if cb.Offscreen || cb.Bounds.W <= 0 || cb.Bounds.H <= 0 {
		t.Fatalf("indicator checkbox %q remained offscreen/empty: %+v", label, cb)
	}
	view.ClickAt(cb.Bounds.X+cb.Bounds.W/2, cb.Bounds.Y+cb.Bounds.H/2)
}

func countText(texts []string, target string) int {
	n := 0
	for _, s := range texts {
		if s == target {
			n++
		}
	}
	return n
}

func TestChartIndicatorPopoverAtBothWindowSizes(t *testing.T) {
	for _, size := range [][2]int{{windowWidth, windowHeight}, {minWindowWidth, minWindowHeight}} {
		t.Run(fmt.Sprintf("%dx%d", size[0], size[1]), func(t *testing.T) {
			a := stockDetailFixture(t)
			d := a.market.detail
			now := d.quote.value.Minutes[0].At
			d.quote.value.Minutes = []market.MinuteQuote{
				{At: now.Add(-time.Minute), Price: 78_400, Average: 78_350},
				{At: now, Price: 78_800, Average: 78_500},
			}
			vol := 120_000.0
			d.minutes.value[fiveDayChart] = fiveDayData([]market.Bar{
				{At: now.AddDate(0, 0, -1), Open: 7.80, High: 7.90, Low: 7.75, Close: 7.85, Volume: &vol},
				{At: now, Open: 7.85, High: 7.92, Low: 7.80, Close: 7.88, Volume: &vol},
			}, d.stock.Code)
			d.minutes.at = now
			d.charts[chartChoice{period: quarterChart, adjust: d.adjust}] = d.charts[chartChoice{period: dayChart, adjust: d.adjust}]

			view := ui.NewTester(a.view, size[0], size[1])
			w, h := float32(size[0]), float32(size[1])
			if size[0] == minWindowWidth {
				view.Scroll(w/2, h-30, 0, 120)
			}

			// 1. Day K: default enables 上证指数/主力资金/成交量/MAVOL5/MACD and keeps MA5-60/BOLL/高低价标注 off.
			if view.HasText("MA5") || view.HasText("MA10") || view.HasText("MA30") || view.HasText("MA60") {
				t.Fatalf("MA lines should be off by default on day K: %q", view.Texts())
			}
			if err := view.Click("指标"); err != nil {
				t.Fatalf("open indicator popover on day K: %v", err)
			}
			popup, ok := view.AccessByRole(ui.RolePopup, "")
			if !ok || popup.Bounds.X < 0 || popup.Bounds.Y < 0 || popup.Bounds.X+popup.Bounds.W > w+1 || popup.Bounds.Y+popup.Bounds.H > h+1 {
				t.Fatalf("indicator popover out of window bounds at %dx%d: %+v", size[0], size[1], popup)
			}
			for _, want := range []string{"MA5", "MA10", "MA30", "MA60", "BOLL", "高低价标注", "买卖标识", "上证指数", "成交量", "MAVOL5", "MACD", "主力资金"} {
				if _, found := view.AccessByRole(ui.RoleCheckBox, want); !found {
					t.Fatalf("missing day K checkbox %q at %dx%d", want, size[0], size[1])
				}
			}
			for _, absent := range []string{"均价", "昨收"} {
				if _, found := view.AccessByRole(ui.RoleCheckBox, absent); found {
					t.Fatalf("unexpected intraday checkbox %q on day K", absent)
				}
			}

			clickIndicatorCheckbox(t, view, "BOLL")
			clickIndicatorCheckbox(t, view, "MA5")
			clickIndicatorCheckbox(t, view, "高低价标注")
			clickIndicatorCheckbox(t, view, "MACD")
			clickIndicatorCheckbox(t, view, "成交量")
			if !d.indicatorMenuOpen {
				t.Fatal("popover closed prematurely during multi-select")
			}
			if !d.indicators.boll || !d.indicators.ma[0] || !d.indicators.extremes || d.indicators.macd || d.indicators.volume {
				t.Fatalf("unexpected day K indicator flags after multi-select: %+v", d.indicators)
			}
			if mavol, ok := view.AccessByRole(ui.RoleCheckBox, "MAVOL5"); !ok || !mavol.Disabled || !view.HasText("需开启成交量") {
				t.Fatalf("MAVOL5 should disable when volume is unchecked: %+v texts=%q", mavol, view.Texts())
			}
			// Re-clicking trigger closes popover; legend reflects toggled indicators.
			if err := view.Click("指标"); err != nil {
				t.Fatalf("toggle indicator button to close: %v", err)
			}
			if d.indicatorMenuOpen {
				t.Fatal("re-clicking 指标 did not close popover")
			}
			if !view.HasText("BOLL") || !view.HasText("MA5") || view.HasText("MA10") || view.HasText("MACD") || view.HasText("成交量（股）") {
				t.Fatalf("day K legend did not reflect toggled indicators: %q", view.Texts())
			}

			// 2. Intraday: only intraday items appear; 均价 and 昨收 toggle legends without breaking pct readout.
			d.period = intradayChart
			view.Frame()
			if !view.HasText("均价") || countText(view.Texts(), "昨收") < 2 {
				t.Fatalf("intraday legends should show 均价 and 昨收 by default: %q", view.Texts())
			}
			if err := view.Click("指标"); err != nil {
				t.Fatalf("open indicator popover on intraday: %v", err)
			}
			for _, want := range []string{"均价", "昨收", "买卖标识", "上证指数", "主力资金"} {
				if _, found := view.AccessByRole(ui.RoleCheckBox, want); !found {
					t.Fatalf("missing intraday checkbox %q", want)
				}
			}
			for _, absent := range []string{"MA5", "BOLL", "高低价标注", "成交量", "MAVOL5", "MACD"} {
				if _, found := view.AccessByRole(ui.RoleCheckBox, absent); found {
					t.Fatalf("unexpected K-line checkbox %q on intraday", absent)
				}
			}
			clickIndicatorCheckbox(t, view, "均价")
			clickIndicatorCheckbox(t, view, "昨收")
			view.Key(0, ui.KeyEscape)
			view.Move(0, 0)
			// Quote header still has one "昨收" metric label; chart legend's "均价" and "昨收" must be gone.
			if d.indicators.average || d.indicators.prevClose || view.HasText("均价") || countText(view.Texts(), "昨收") != 1 {
				t.Fatalf("intraday 均价/昨收 did not hide cleanly: ind=%+v texts=%q", d.indicators, view.Texts())
			}
			if intraPlot, ok := view.AccessByRole(ui.RoleImage, "分时图"); !ok || !strings.Contains(intraPlot.Description, "价格 7.88") {
				t.Fatalf("hiding intraday indicators should preserve price readout: %+v", intraPlot)
			}

			// HK intraday shows note and disables 主力资金 once unchecked (while allowing user to uncheck carried-over default).
			origStock := d.stock
			d.stock = market.Stock{Code: "00700.HK", Name: "腾讯控股", Exchange: "HK", Currency: "HKD"}
			view.Frame()
			if err := view.Click("指标"); err != nil {
				t.Fatalf("open indicator popover on HK intraday: %v", err)
			}
			if flowCB, ok := view.AccessByRole(ui.RoleCheckBox, "主力资金"); !ok || flowCB.Disabled || !view.HasText("港股暂不支持") {
				t.Fatalf("HK intraday with default 主力资金 on should remain uncheckable with note: %+v texts=%q", flowCB, view.Texts())
			}
			clickIndicatorCheckbox(t, view, "主力资金")
			if flowCB, ok := view.AccessByRole(ui.RoleCheckBox, "主力资金"); !ok || d.showMainFlow || !flowCB.Disabled {
				t.Fatalf("HK intraday should disable 主力资金 once unchecked: flow=%v cb=%+v", d.showMainFlow, flowCB)
			}
			view.Key(0, ui.KeyEscape)
			d.stock = origStock

			// 3. Five-day: exposes 成交量 toggle and disables 主力资金 (or lets user uncheck carried-over state).
			d.period = fiveDayChart
			d.indicators.volume = true
			d.showMainFlow = true
			view.Frame()
			if !view.HasText("成交量（股）") {
				t.Fatalf("five-day chart should display volume legend when enabled: %q", view.Texts())
			}
			if err := view.Click("指标"); err != nil {
				t.Fatalf("open indicator popover on five-day: %v", err)
			}
			if _, found := view.AccessByRole(ui.RoleCheckBox, "买卖标识"); found {
				t.Fatalf("unexpected trade marker checkbox on five-day")
			}
			if flowCB, ok := view.AccessByRole(ui.RoleCheckBox, "主力资金"); !ok || flowCB.Disabled || !view.HasText("五日暂不支持") {
				t.Fatalf("carried-over enabled 主力资金 on five-day should remain uncheckable: %+v texts=%q", flowCB, view.Texts())
			}
			clickIndicatorCheckbox(t, view, "主力资金")
			if flowCB, ok := view.AccessByRole(ui.RoleCheckBox, "主力资金"); !ok || d.showMainFlow || !flowCB.Disabled {
				t.Fatalf("unchecking 主力资金 on five-day should turn it off and disable it: flow=%v cb=%+v", d.showMainFlow, flowCB)
			}
			clickIndicatorCheckbox(t, view, "成交量")
			view.Key(0, ui.KeyEscape)
			if d.indicators.volume || view.HasText("成交量（股）") {
				t.Fatalf("five-day volume did not hide: ind=%+v texts=%q", d.indicators, view.Texts())
			}

			// 4. Quarter K disables 主力资金 with 仅日/周/月K reason.
			d.period = quarterChart
			view.Frame()
			if err := view.Click("指标"); err != nil {
				t.Fatalf("open indicator popover on quarter K: %v", err)
			}
			if _, found := view.AccessByRole(ui.RoleCheckBox, "买卖标识"); found {
				t.Fatalf("unexpected trade marker checkbox on quarter K")
			}
			if flowCB, ok := view.AccessByRole(ui.RoleCheckBox, "主力资金"); !ok || !flowCB.Disabled || !view.HasText("仅日/周/月K") {
				t.Fatalf("quarter K should disable 主力资金 with reason: %+v texts=%q", flowCB, view.Texts())
			}

			// 5. resetChart restores every flag and closes popover.
			d.resetChart()
			view.Frame()
			if d.indicators != defaultChartIndicators() || !d.showSHIndex || !d.showMainFlow || d.indicatorMenuOpen {
				t.Fatalf("resetChart did not restore default indicator state: ind=%+v idx=%v flow=%v open=%v",
					d.indicators, d.showSHIndex, d.showMainFlow, d.indicatorMenuOpen)
			}
		})
	}
}

func TestChartPopupSpecAndPlacement(t *testing.T) {
	// 2026-10-08 is a Thursday.
	day0 := time.Date(2026, 10, 8, 0, 0, 0, 0, market.Beijing)
	bars := make([]market.Bar, 70)
	for i := range bars {
		base := 50.0 + float64(i)*0.2
		vol := 11_350_000.0
		amt := 668_000_000.0
		turn := 4.88
		bars[i] = market.Bar{
			At:       day0.AddDate(0, 0, i-60),
			Open:     base - 0.5,
			High:     base + 1.0,
			Low:      base - 1.0,
			Close:    base,
			Volume:   &vol,
			Amount:   &amt,
			Turnover: &turn,
		}
	}
	// Make index 60 match 2026-10-08 with exact close=59, prev=56.92, latest=43.26.
	bars[59].Close = 56.92
	bars[60].At = day0
	bars[60].Open = 57.00
	bars[60].Close = 59.00
	bars[60].High = 60.33
	bars[60].Low = 56.57
	bars[69].Close = 43.26

	full := candleData(bars)
	// Slice starting at index 60 so zoomed-in leftmost candle must rely on prevBeforeStart and latestClose.
	sliced := full
	sliced.points = full.points[60:65]
	chartCtx := chartWindowContext{
		total:           len(full.points),
		prevBeforeStart: full.points[59].bar.Close,
		latestClose:     full.points[69].bar.Close,
	}
	stock := market.Stock{Code: "601288", Name: "农业银行", Exchange: "SH"}
	ind := defaultChartIndicators()
	ind.ma = [len(averages)]bool{true, true, true, true}
	ind.boll = true
	spec := buildStockPopupSpec("test-popup", stock, dayChart, sliced, indexOverlay{}, mainFlowOverlay{}, tradeMarkerOverlay{}, ind, 0, chartCtx, 2, ui.Hex("#F5F5F5"), 720, 220, ui.Rect{X: 24, Y: 160, W: 992, H: 236})
	if spec.title != "2026-10-08" || spec.subtitle != "周四" {
		t.Fatalf("unexpected popup header: title=%q subtitle=%q", spec.title, spec.subtitle)
	}
	rowsByLabel := map[string]chartPopupRow{}
	for _, g := range spec.groups {
		for _, r := range g {
			rowsByLabel[r.label] = r
		}
	}
	for _, want := range []string{"涨跌幅", "至今涨幅", "开盘", "收盘", "最高", "最低", "MA5", "MA10", "MA30", "MA60", "BOLL上", "BOLL中", "BOLL下", "MACD", "DIF", "DEA", "成交量", "MAVOL5", "成交额", "换手率"} {
		if _, ok := rowsByLabel[want]; !ok {
			t.Fatalf("missing popup row %q in %+v", want, rowsByLabel)
		}
	}
	if rowsByLabel["涨跌幅"].value != "+3.65%" || rowsByLabel["涨跌幅"].valueColor != gainColor {
		t.Fatalf("unexpected change row: %+v", rowsByLabel["涨跌幅"])
	}
	if rowsByLabel["至今涨幅"].value != "-26.68%" || rowsByLabel["至今涨幅"].valueColor != lossColor {
		t.Fatalf("unexpected since-change row: %+v", rowsByLabel["至今涨幅"])
	}
	if rowsByLabel["成交量"].value != "11.35万手" || rowsByLabel["成交额"].value != "6.68亿" || rowsByLabel["换手率"].value != "4.88%" {
		t.Fatalf("unexpected volume/amount/turnover rows: vol=%q amt=%q turn=%q", rowsByLabel["成交量"].value, rowsByLabel["成交额"].value, rowsByLabel["换手率"].value)
	}

	// HK stocks keep shares unit (股) and omit Amount/Turnover when nil.
	hkSlice := sliced
	hkPoints := append([]chartPoint(nil), sliced.points...)
	hkPoints[0].bar.Amount = nil
	hkPoints[0].bar.Turnover = nil
	hkSlice.points = hkPoints
	hkStock := market.Stock{Code: "00700.HK", Name: "腾讯控股", Exchange: "HK", Currency: "HKD"}
	hkSpec := buildStockPopupSpec("hk-popup", hkStock, dayChart, hkSlice, indexOverlay{}, mainFlowOverlay{}, tradeMarkerOverlay{}, defaultChartIndicators(), 0, chartCtx, 2, ui.Hex("#F5F5F5"), 180, 220, ui.Rect{X: 24, Y: 160, W: 992, H: 236})
	hkRows := map[string]string{}
	for _, g := range hkSpec.groups {
		for _, r := range g {
			hkRows[r.label] = r.value
		}
	}
	if !strings.HasSuffix(hkRows["成交量"], "股") {
		t.Fatalf("HK volume should use 股, got %q", hkRows["成交量"])
	}
	if _, hasAmt := hkRows["成交额"]; hasAmt {
		t.Fatalf("nil Amount should be omitted: %+v", hkRows)
	}
	if _, hasTurn := hkRows["换手率"]; hasTurn {
		t.Fatalf("nil Turnover should be omitted: %+v", hkRows)
	}

	// Placement at default 1040x700: flips left when crosshair is near right edge, stays right when near left edge.
	rightSpec := spec
	rightSpec.anchorX = 840
	rightSide := placeChartPopup(rightSpec, windowWidth, windowHeight)
	if rightSide.twoColumns {
		t.Fatalf("default window should use single-column popup: %+v", rightSide)
	}
	if rightSide.x+rightSide.w > rightSpec.anchorX-chartPopupGapX+0.5 || rightSide.x < chartPopupMargin || rightSide.y < chartPopupMargin || rightSide.y+rightSide.h > windowHeight-chartPopupMargin+0.5 {
		t.Fatalf("popup did not flip left cleanly at 1040x700: %+v", rightSide)
	}
	leftSpec := spec
	leftSpec.anchorX = 180
	leftSide := placeChartPopup(leftSpec, windowWidth, windowHeight)
	if leftSide.x < leftSpec.anchorX+chartPopupGapX-0.5 || leftSide.x+leftSide.w > windowWidth-chartPopupMargin+0.5 {
		t.Fatalf("popup did not sit right of left crosshair at 1040x700: %+v", leftSide)
	}

	// Placement at minimum 600x360: automatically switches to balanced two-column compact mode within window bounds.
	narrowSpec := spec
	narrowSpec.plotRect = ui.Rect{X: 24, Y: 110, W: 552, H: 222}
	narrowSpec.anchorX = 480
	narrow := placeChartPopup(narrowSpec, minWindowWidth, minWindowHeight)
	if !narrow.twoColumns {
		t.Fatalf("tall Day K popup should switch to two-column mode in 600x360 window: %+v", narrow)
	}
	if narrow.x < chartPopupMargin || narrow.y < chartPopupMargin || narrow.x+narrow.w > minWindowWidth-chartPopupMargin+0.5 || narrow.y+narrow.h > minWindowHeight-chartPopupMargin+0.5 {
		t.Fatalf("two-column popup overflowed 600x360 window: %+v", narrow)
	}
}

func TestChartHoverPopupUIAtBothWindowSizes(t *testing.T) {
	for _, size := range [][2]int{{windowWidth, windowHeight}, {minWindowWidth, minWindowHeight}} {
		t.Run(fmt.Sprintf("%dx%d", size[0], size[1]), func(t *testing.T) {
			a := stockDetailFixture(t)
			d := a.market.detail
			// Populate Amount and Turnover on all day K bars so all popup groups render.
			slot := d.chartSlot()
			for i := range slot.value.points {
				amt := 668_000_000.0
				turn := 4.88
				slot.value.points[i].bar.Amount = &amt
				slot.value.points[i].bar.Turnover = &turn
			}
			now := d.quote.value.Minutes[0].At
			d.quote.value.Minutes = []market.MinuteQuote{
				{At: now.Add(-time.Minute), Price: 78_400, Average: 78_350},
				{At: now, Price: 78_800, Average: 78_500},
			}
			price := 7.88
			d.fund = marketRead[market.FundAnalysis]{
				at: now,
				value: market.FundAnalysis{
					Daily: []market.FundDailyPoint{
						{Date: "2026-11-27", MainNetIn: -12_000_000, Price: &price},
						{Date: "2026-11-30", MainNetIn: 35_000_000, Price: &price},
					},
				},
			}

			view := ui.NewTester(a.view, size[0], size[1])
			w, h := float32(size[0]), float32(size[1])
			if size[0] == minWindowWidth {
				view.Scroll(w/2, h-30, 0, 275)
				view.Move(0, 0)
			}

			// At rest, popup is hidden.
			if view.HasText("至今涨幅") {
				t.Fatalf("hover popup should not show at rest: %q", view.Texts())
			}

			plot, ok := view.AccessByRole(ui.RoleImage, "日 K图")
			if !ok {
				t.Fatal("day K chart not found")
			}

			// Hover on the left side of the chart -> popup shows to the right of pointer and stays inside window.
			leftX := plot.Bounds.X + chartLeft + (plot.Bounds.W-chartLeft-chartRight)*0.25
			midY := plot.Bounds.Y + plot.Bounds.H*0.5
			view.Move(leftX, midY)
			for _, want := range []string{"涨跌幅", "至今涨幅", "开盘", "收盘", "最高", "最低", "MACD", "DIF", "DEA", "成交量", "MAVOL5", "成交额", "换手率"} {
				if !view.HasText(want) {
					t.Fatalf("hover popup missing %q at %dx%d: texts=%q", want, size[0], size[1], view.Texts())
				}
			}
			if view.HasText("MA5") {
				t.Fatalf("default hover popup should not show MA5 while MA5 is off by default: %q", view.Texts())
			}
			sinceRect, ok := view.Find("至今涨幅")
			if !ok || sinceRect.X < 0 || sinceRect.Y < 0 || sinceRect.X+sinceRect.W > w+1 || sinceRect.Y+sinceRect.H > h+1 {
				t.Fatalf("popup text out of window bounds at %dx%d: %+v", size[0], size[1], sinceRect)
			}
			if size[0] == windowWidth && sinceRect.X <= leftX {
				t.Fatalf("popup should sit right of left crosshair at 1040x700: sinceRect=%+v leftX=%v", sinceRect, leftX)
			}

			// Hover on the right side -> popup flips to the left side of crosshair and remains inside window.
			rightX := plot.Bounds.X + chartLeft + (plot.Bounds.W-chartLeft-chartRight)*0.82
			view.Move(rightX, midY)
			sinceRight, ok := view.Find("至今涨幅")
			if !ok || sinceRight.X < 0 || sinceRight.Y < 0 || sinceRight.X+sinceRight.W > w+1 || sinceRight.Y+sinceRight.H > h+1 {
				t.Fatalf("flipped popup out of bounds at %dx%d: %+v", size[0], size[1], sinceRight)
			}
			if size[0] == windowWidth && sinceRight.X >= rightX {
				t.Fatalf("popup should flip left of right crosshair at 1040x700: sinceRight=%+v rightX=%v", sinceRight, rightX)
			}

			// Dragging horizontally while popup is visible still pans candles (IgnoreInput pass-through).
			startBefore, endBefore := d.candleZoom.bounds(len(slot.value.points))
			view.Press(rightX, midY)
			view.Move(rightX+80, midY)
			view.Release(rightX+80, midY)
			startAfter, endAfter := d.candleZoom.bounds(len(slot.value.points))
			if startAfter >= startBefore && endAfter >= endBefore {
				t.Fatalf("dragging with hover popup did not pan candles at %dx%d: before=[%d,%d] after=[%d,%d]", size[0], size[1], startBefore, endBefore, startAfter, endAfter)
			}

			// Opening indicator popover suppresses hover popup; turning off MACD removes MACD rows on next hover.
			if err := view.Click("指标"); err != nil {
				t.Fatalf("open indicator popover: %v", err)
			}
			if view.HasText("至今涨幅") {
				t.Fatalf("hover popup must hide while indicator popover is open at %dx%d", size[0], size[1])
			}
			clickIndicatorCheckbox(t, view, "MACD")
			view.Key(0, ui.KeyEscape)
			view.Move(rightX, midY)
			if !view.HasText("至今涨幅") || view.HasText("DIF") || view.HasText("DEA") {
				t.Fatalf("disabled MACD should disappear from hover popup at %dx%d: texts=%q", size[0], size[1], view.Texts())
			}

			// Moving pointer away hides popup.
			view.Move(0, 0)
			if view.HasText("至今涨幅") {
				t.Fatalf("hover popup should hide after pointer leaves plot at %dx%d", size[0], size[1])
			}

			// Keyboard navigation shows popup; Escape clears cursor and hides popup.
			view.ClickAt(rightX, midY)
			view.Move(0, 0)
			view.Key(0, ui.KeyLeft)
			if d.cursor < 0 || !view.HasText("至今涨幅") {
				t.Fatalf("keyboard cursor should show popup at %dx%d: cursor=%d", size[0], size[1], d.cursor)
			}
			view.Key(0, ui.KeyEscape)
			if d.cursor != -1 || view.HasText("至今涨幅") {
				t.Fatalf("Escape should clear keyboard cursor and hide popup at %dx%d: cursor=%d", size[0], size[1], d.cursor)
			}

			// Intraday hover shows intraday popup fields.
			d.period = intradayChart
			view.Frame()
			intraPlot, ok := view.AccessByRole(ui.RoleImage, "分时图")
			if !ok {
				t.Fatalf("intraday chart not found at %dx%d", size[0], size[1])
			}
			view.Move(intraPlot.Bounds.X+intraPlot.Bounds.W*0.5, intraPlot.Bounds.Y+intraPlot.Bounds.H*0.5)
			if !view.HasText("价格") || !view.HasText("均价") || !view.HasText("涨跌幅") {
				t.Fatalf("intraday hover popup missing expected fields at %dx%d: texts=%q", size[0], size[1], view.Texts())
			}
			view.Move(0, 0)

			// History replay dialog chart also shows hover popup above modal.
			d.replayOpen = true
			d.replayDate = "2026-11-24"
			d.replay = marketRead[market.HistoryIntraday]{
				at: now,
				value: market.HistoryIntraday{
					Date:          "2026-11-24",
					PreviousClose: 78_300,
					Points: []market.HistoryIntradayPoint{
						{At: now.Add(-time.Minute), Price: 78_400, Average: 78_350, Volume: 12000, Amount: 94080},
						{At: now, Price: 78_900, Average: 78_600, Volume: 18000, Amount: 142020},
					},
				},
			}
			view.Frame()
			replayPlot, ok := view.AccessByRole(ui.RoleImage, "历史分时图 2026-11-24")
			if !ok {
				t.Fatalf("history replay chart not found at %dx%d", size[0], size[1])
			}
			view.Move(replayPlot.Bounds.X+replayPlot.Bounds.W*0.5, replayPlot.Bounds.Y+replayPlot.Bounds.H*0.5)
			if !view.HasText("价格") || !view.HasText("均价") || !view.HasText("涨跌幅") {
				t.Fatalf("history replay hover popup missing fields at %dx%d: texts=%q", size[0], size[1], view.Texts())
			}
			d.replayOpen = false
			view.Move(0, 0)

			// Analysis seriesPlot (资金分析 -> 近20日主力净流入) also shows hover popup inside bounds.
			d.tab = flowSection
			view.Frame()
			if size[0] == minWindowWidth {
				view.Scroll(w/2, h-30, 0, 260)
			}
			fundPlot, ok := view.AccessByRole(ui.RoleImage, "近20日主力净流入与股价图")
			if !ok {
				t.Fatalf("fund daily seriesPlot not found at %dx%d", size[0], size[1])
			}
			view.Move(fundPlot.Bounds.X+fundPlot.Bounds.W*0.75, fundPlot.Bounds.Y+fundPlot.Bounds.H*0.5)
			dateRect, ok := view.Find("2026-11-30")
			if !ok || dateRect.X < 0 || dateRect.Y < 0 || dateRect.X+dateRect.W > w+1 || dateRect.Y+dateRect.H > h+1 {
				t.Fatalf("seriesPlot hover popup missing or out of bounds at %dx%d: %+v texts=%q", size[0], size[1], dateRect, view.Texts())
			}
		})
	}
}

func TestStockDetailTradeHistoryAtBothWindowSizes(t *testing.T) {
	now := time.Now().In(market.Beijing).Truncate(time.Second)
	stock := market.Stock{Code: "601288", Name: "农业银行", Exchange: "SH"}
	emptyStock := market.Stock{Code: "000001", Name: "平安银行", Exchange: "SZ"}
	etf := market.Stock{Code: "512880", Name: "证券ETF", Exchange: "SH"}
	hk := market.Stock{Code: "00700.HK", Name: "腾讯控股", Exchange: "HK", Currency: "HKD"}

	newFixture := func(t *testing.T) (*app, *portfolio.Ledger) {
		t.Helper()
		dir := t.TempDir()
		ledger, err := portfolio.Open(filepath.Join(dir, "trades.json"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { ledger.Close() })
		for _, trade := range []portfolio.Trade{
			{Instrument: stock.Instrument(), Name: stock.Name, At: now.Add(-2 * time.Hour), Side: portfolio.Buy, Quantity: 1000, Price: 100_000, Fee: 25_000},
			{Instrument: stock.Instrument(), Name: stock.Name, At: now.Add(-1 * time.Hour), Side: portfolio.Sell, Quantity: 400, Price: 112_500, Fee: 15_000},
			{Instrument: etf.Instrument(), Name: etf.Name, At: now.Add(-30 * time.Minute), Side: portfolio.Buy, Quantity: 100, Price: 7_030, Fee: 700},
			{Instrument: hk.Instrument(), Name: hk.Name, At: now.Add(-15 * time.Minute), Side: portfolio.Buy, Quantity: 200, Price: 4_301_250, Fee: 125_000},
		} {
			if err := ledger.Upsert(trade); err != nil {
				t.Fatal(err)
			}
		}
		a := stockDetailFixture(t)
		a.portfolio.ledger = ledger
		a.portfolio.revalue(now)
		return a, ledger
	}

	for _, size := range [][2]int{{windowWidth, windowHeight}, {minWindowWidth, minWindowHeight}} {
		t.Run(fmt.Sprintf("%dx%d", size[0], size[1]), func(t *testing.T) {
			a, _ := newFixture(t)
			d := a.market.detail
			view := ui.NewTester(a.view, size[0], size[1])
			click := func(label string) {
				t.Helper()
				if err := view.Click(label); err != nil {
					t.Fatalf("click %q: %v\n%q", label, err, view.Texts())
				}
			}
			w, h := float32(size[0]), float32(size[1])

			btn, ok := view.AccessByRole(ui.RoleButton, "成交记录")
			if !ok || btn.Disabled || btn.Offscreen || btn.Bounds.Y+btn.Bounds.H > h {
				t.Fatalf("toolbar button 成交记录 unusable at %dx%d: %+v", size[0], size[1], btn)
			}
			click("成交记录")

			dlg, ok := view.AccessByRole(ui.RoleDialog, "个股成交记录")
			if !ok || dlg.Bounds.W > w || dlg.Bounds.H > h {
				t.Fatalf("trade modal missing or oversized at %dx%d: %+v", size[0], size[1], dlg)
			}
			tbl, ok := view.AccessByRole(ui.RoleTable, "个股成交记录")
			if !ok {
				t.Fatalf("missing trade table inside modal: %q", view.Texts())
			}
			if !view.HasText("601288 · 共 2 笔成交（买入 1，卖出 1）") || !view.HasText("成交金额") {
				t.Fatalf("missing summary or amount column: %q", view.Texts())
			}
			if !view.HasText("10000.00") || !view.HasText("4500.00") {
				t.Fatalf("missing expected trade amounts: %q", view.Texts())
			}
			sellPos, sellOK := view.Find("4500.00")
			buyPos, buyOK := view.Find("10000.00")
			if !sellOK || !buyOK || sellPos.Y >= buyPos.Y {
				t.Fatalf("expected newest trade first: sell=%+v (%v) buy=%+v (%v)", sellPos, sellOK, buyPos, buyOK)
			}
			if view.HasText("70.30") || view.HasText("86025.00") || view.HasText("512880") || view.HasText("00700.HK") {
				t.Fatalf("other securities leaked into stock trade modal: %q", view.Texts())
			}
			if view.HasText("新增成交") || view.HasText("修改") || view.HasText("删除") {
				t.Fatalf("read-only modal exposed write actions: %q", view.Texts())
			}
			for _, node := range view.AccessAll() {
				if node.Role == ui.RoleMenuButton && strings.Contains(node.Name, "更多操作") {
					t.Fatalf("read-only modal exposed row menu button: %+v", node)
				}
			}

			click("关闭")
			if d.tradesOpen || a.market.detail == nil {
				t.Fatal("closing modal should return to stock detail")
			}
			click("成交记录")
			if !d.tradesOpen {
				t.Fatal("reopening modal failed")
			}
			view.Key(0, ui.KeyEscape)
			if d.tradesOpen || a.market.detail == nil {
				t.Fatal("Escape should close trade modal and keep stock detail open")
			}

			// Portfolio tab uses gold theme and also supports the read-only modal.
			a.tab = portfolioTab
			a.openStock(&a.portfolio.positions, stock)
			view.Frame()
			click("成交记录")
			if !a.portfolio.positions.detail.tradesOpen || !view.HasText("4500.00") {
				t.Fatalf("portfolio detail trade modal failed: %q", view.Texts())
			}
			a.resetMainOverlays()
			if a.portfolio.positions.detail.tradesOpen {
				t.Fatal("resetMainOverlays should close trade modal")
			}
			view.Frame()

			// Empty state on a stock with no trades.
			a.tab = marketTab
			a.openStock(&a.market.stockBrowser, emptyStock)
			view.Frame()
			click("成交记录")
			if !view.HasText("暂无该证券的成交记录") {
				t.Fatalf("missing empty state in trade modal: %q", view.Texts())
			}
			click("关闭")

			// ETF detail (no section tabs) has 成交记录 button and displays trade amount.
			a.openStock(&a.market.stockBrowser, etf)
			view.Frame()
			click("成交记录")
			if !view.HasText("512880 · 共 1 笔成交（买入 1，卖出 0）") || !view.HasText("70.30") {
				t.Fatalf("missing ETF trade record: %q", view.Texts())
			}
			a.market.stockBrowser.closeStock()
			if a.market.detail != nil {
				t.Fatal("closeStock should clear detail")
			}

			// HK stock before live currency confirmation can still view recorded HKD trades.
			a.openStock(&a.market.stockBrowser, market.Stock{Code: "00700.HK", Exchange: "HK", Name: "腾讯控股"})
			view.Frame()
			hkBtn, ok := view.AccessByRole(ui.RoleButton, "成交记录")
			if !ok || hkBtn.Disabled {
				t.Fatalf("HK 成交记录 should stay enabled before currency confirmation: %+v", hkBtn)
			}
			click("成交记录")
			if tbl, ok := view.AccessByRole(ui.RoleTable, "个股成交记录"); ok && size[0] == minWindowWidth {
				view.Scroll(tbl.Bounds.X+tbl.Bounds.W/2, tbl.Bounds.Y+tbl.Bounds.H/2, 240, 0)
			}
			if !view.HasText("430.125 港元") || !view.HasText("86025.00 港元") || !view.HasText("12.50 港元") {
				t.Fatalf("missing HKD trade fields: %q", view.Texts())
			}
			_ = tbl
		})
	}

	// Verify openLedger failure surfaces an actionable error in the toolbar without opening the modal.
	t.Run("ledger error", func(t *testing.T) {
		tmpHome := t.TempDir()
		t.Setenv("HOME", tmpHome)
		t.Setenv("XDG_CONFIG_HOME", filepath.Join(tmpHome, ".config"))
		t.Setenv("APPDATA", filepath.Join(tmpHome, "AppData", "Roaming"))
		path, err := portfolio.DefaultPath()
		if err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("{invalid json"), 0o600); err != nil {
			t.Fatal(err)
		}

		a := stockDetailFixture(t)
		view := ui.NewTester(a.view, windowWidth, windowHeight)
		if err := view.Click("成交记录"); err != nil {
			t.Fatal(err)
		}
		if a.market.detail.tradesOpen || a.market.detail.actionError == nil || !view.HasText(a.market.detail.actionError.Error()) {
			t.Fatalf("expected ledger open error in detail toolbar, got open=%v err=%v texts=%q",
				a.market.detail.tradesOpen, a.market.detail.actionError, view.Texts())
		}
	})
}

func TestAlignTradeMarkers(t *testing.T) {
	day0 := time.Date(2026, 11, 24, 0, 0, 0, 0, market.Beijing)
	dayPoints := []chartPoint{
		{bar: market.Bar{At: day0.AddDate(0, 0, -1), Close: 7.80}},
		{bar: market.Bar{At: day0, Close: 7.90}},
		{bar: market.Bar{At: day0.AddDate(0, 0, 1), Close: 8.00}},
	}
	inst := market.Instrument{Kind: market.StockKind, Code: "601288"}
	// Unordered / newest-first input should sort chronologically per matched bar.
	dayTrades := []portfolio.Trade{
		{ID: 4, Instrument: inst, At: day0.Add(14*time.Hour + 10*time.Minute), Side: portfolio.Sell, Quantity: 400, Price: 80_500},
		{ID: 3, Instrument: inst, At: day0.Add(9*time.Hour + 40*time.Minute), Side: portfolio.Buy, Quantity: 1000, Price: 78_500},
		{ID: 2, Instrument: inst, At: day0.AddDate(0, 0, -1).Add(10 * time.Hour), Side: portfolio.Buy, Quantity: 500, Price: 77_000},
		{ID: 1, Instrument: inst, At: day0.AddDate(0, 0, -4).Add(10 * time.Hour), Side: portfolio.Buy, Quantity: 200, Price: 75_000},
	}

	dayOverlay := alignTradeMarkers(dayPoints, dayChart, dayTrades)
	if !dayOverlay.hasAny || !dayOverlay.hasBuy || !dayOverlay.hasSell {
		t.Fatalf("expected buy and sell flags on day overlay: %+v", dayOverlay)
	}
	if len(dayOverlay.points[0].trades) != 1 || dayOverlay.points[0].trades[0].ID != 2 || !dayOverlay.points[0].hasBuy || dayOverlay.points[0].hasSell {
		t.Fatalf("unexpected day[0] marker state: %+v", dayOverlay.points[0])
	}
	if len(dayOverlay.points[1].trades) != 2 || dayOverlay.points[1].trades[0].ID != 3 || dayOverlay.points[1].trades[1].ID != 4 || !dayOverlay.points[1].hasBuy || !dayOverlay.points[1].hasSell {
		t.Fatalf("unexpected day[1] T+0 marker state: %+v", dayOverlay.points[1])
	}
	if len(dayOverlay.points[2].trades) != 0 {
		t.Fatalf("unexpected day[2] markers: %+v", dayOverlay.points[2])
	}

	for _, period := range []int{fiveDayChart, weekChart, monthChart, fiveMinuteChart} {
		if got := alignTradeMarkers(dayPoints, period, dayTrades); got.hasAny {
			t.Fatalf("unsupported period %d should not align markers: %+v", period, got)
		}
	}

	intraPoints := []chartPoint{
		{bar: market.Bar{At: day0.Add(9*time.Hour + 30*time.Minute), Close: 7.80}},
		{bar: market.Bar{At: day0.Add(10*time.Hour + 15*time.Minute), Close: 7.86}},
		{bar: market.Bar{At: day0.Add(11*time.Hour + 30*time.Minute), Close: 7.88}},
		{bar: market.Bar{At: day0.Add(13*time.Hour + 0*time.Minute), Close: 7.90}},
		{bar: market.Bar{At: day0.Add(15*time.Hour + 0*time.Minute), Close: 7.95}},
	}
	intraTrades := []portfolio.Trade{
		{ID: 10, Instrument: inst, At: day0.AddDate(0, 0, -1).Add(10*time.Hour + 15*time.Minute), Side: portfolio.Buy, Quantity: 100, Price: 78_000}, // wrong day
		{ID: 11, Instrument: inst, At: day0.Add(9*time.Hour + 25*time.Minute), Side: portfolio.Buy, Quantity: 500, Price: 78_000},                     // pre-open -> index 0
		{ID: 12, Instrument: inst, At: day0.Add(10*time.Hour + 15*time.Minute + 42*time.Second), Side: portfolio.Buy, Quantity: 300, Price: 78_600}, // exact minute ignoring seconds -> index 1
		{ID: 13, Instrument: inst, At: day0.Add(11*time.Hour + 31*time.Minute), Side: portfolio.Sell, Quantity: 200, Price: 78_800},                   // midday break -> index 2
		{ID: 14, Instrument: inst, At: day0.Add(12*time.Hour + 55*time.Minute), Side: portfolio.Buy, Quantity: 100, Price: 79_000},                    // midday break -> index 3
		{ID: 15, Instrument: inst, At: day0.Add(15*time.Hour + 5*time.Minute), Side: portfolio.Sell, Quantity: 100, Price: 79_500},                    // post-close -> index 4
		{ID: 16, Instrument: inst, At: day0.Add(16*time.Hour + 8*time.Minute), Side: portfolio.Sell, Quantity: 100, Price: 79_500},                    // HK CAS / after-hours -> index 4
	}
	intraOverlay := alignTradeMarkers(intraPoints, intradayChart, intraTrades)
	if !intraOverlay.hasAny || !intraOverlay.hasBuy || !intraOverlay.hasSell {
		t.Fatalf("expected buy and sell flags on intraday overlay: %+v", intraOverlay)
	}
	wantIDs := [][]uint64{{11}, {12}, {13}, {14}, {15, 16}}
	for idx, want := range wantIDs {
		got := intraOverlay.points[idx].trades
		if len(got) != len(want) {
			t.Fatalf("intraday point %d got %d trades, want %d: %+v", idx, len(got), len(want), got)
		}
		for j, id := range want {
			if got[j].ID != id {
				t.Fatalf("intraday point %d trade %d got ID=%d want %d", idx, j, got[j].ID, id)
			}
		}
	}
}

func TestStockDetailTradeMarkersAtBothWindowSizes(t *testing.T) {
	stock := market.Stock{Code: "601288", Name: "农业银行", Exchange: "SH"}
	emptyStock := market.Stock{Code: "000001", Name: "平安银行", Exchange: "SZ"}
	etf := market.Stock{Code: "512880", Name: "证券ETF", Exchange: "SH"}
	hk := market.Stock{Code: "00700.HK", Name: "腾讯控股", Exchange: "HK", Currency: "HKD"}

	newFixture := func(t *testing.T) (*app, time.Time, time.Time, time.Time) {
		t.Helper()
		a := stockDetailFixture(t)
		d := a.market.detail
		pts := d.chartSlot().value.points
		d0 := pts[len(pts)-1].bar.At.In(market.Beijing)
		d1 := pts[len(pts)-2].bar.At.In(market.Beijing)
		d2 := pts[len(pts)-3].bar.At.In(market.Beijing)
		dayStart := func(day time.Time) time.Time {
			return time.Date(day.Year(), day.Month(), day.Day(), 0, 0, 0, 0, market.Beijing)
		}
		d0Start, d1Start, d2Start := dayStart(d0), dayStart(d1), dayStart(d2)

		// Enrich intraday quote minutes for d0 to test exact minute match and 09:25 pre-open snap.
		d.quote.value.Minutes = []market.MinuteQuote{
			{At: d0Start.Add(9*time.Hour + 30*time.Minute), Price: 78_200, Average: 78_200},
			{At: d0Start.Add(10*time.Hour + 15*time.Minute), Price: 79_000, Average: 78_600},
			{At: d0Start.Add(13*time.Hour + 34*time.Minute), Price: 78_800, Average: 78_700},
			{At: d0Start.Add(15*time.Hour + 0*time.Minute), Price: 78_900, Average: 78_750},
		}

		ledger, err := portfolio.Open(filepath.Join(t.TempDir(), "trades.json"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { ledger.Close() })
		trades := []portfolio.Trade{
			// d2: >3 trades (3 buys + 1 sell) to verify aggregation in hover popup.
			{Instrument: stock.Instrument(), Name: stock.Name, At: d2Start.Add(9*time.Hour + 35*time.Minute), Side: portfolio.Buy, Quantity: 100, Price: 77_000},
			{Instrument: stock.Instrument(), Name: stock.Name, At: d2Start.Add(10*time.Hour + 5*time.Minute), Side: portfolio.Buy, Quantity: 200, Price: 78_000},
			{Instrument: stock.Instrument(), Name: stock.Name, At: d2Start.Add(11*time.Hour + 5*time.Minute), Side: portfolio.Buy, Quantity: 300, Price: 79_000},
			{Instrument: stock.Instrument(), Name: stock.Name, At: d2Start.Add(14*time.Hour + 20*time.Minute), Side: portfolio.Sell, Quantity: 100, Price: 80_000},
			// d1: same-day Buy + Sell (做 T).
			{Instrument: stock.Instrument(), Name: stock.Name, At: d1Start.Add(9*time.Hour + 40*time.Minute), Side: portfolio.Buy, Quantity: 1000, Price: 78_500},
			{Instrument: stock.Instrument(), Name: stock.Name, At: d1Start.Add(14*time.Hour + 10*time.Minute), Side: portfolio.Sell, Quantity: 400, Price: 80_500},
			// d0: intraday pre-open (09:25 -> snaps to 09:30) and exact minute (10:15:30 -> 10:15).
			{Instrument: stock.Instrument(), Name: stock.Name, At: d0Start.Add(9*time.Hour + 25*time.Minute), Side: portfolio.Buy, Quantity: 500, Price: 78_200},
			{Instrument: stock.Instrument(), Name: stock.Name, At: d0Start.Add(10*time.Hour + 15*time.Minute + 30*time.Second), Side: portfolio.Sell, Quantity: 200, Price: 79_200},
			// ETF & HK trades.
			{Instrument: etf.Instrument(), Name: etf.Name, At: d1Start.Add(10 * time.Hour), Side: portfolio.Buy, Quantity: 100, Price: 7_030},
			{Instrument: hk.Instrument(), Name: hk.Name, At: d1Start.Add(11 * time.Hour), Side: portfolio.Buy, Quantity: 200, Price: 4_301_250},
		}
		for _, tr := range trades {
			if err := ledger.Upsert(tr); err != nil {
				t.Fatal(err)
			}
		}
		a.portfolio.ledger = ledger
		a.portfolio.revalue(d0Start.Add(15 * time.Hour))
		return a, d0Start, d1Start, d2Start
	}

	for _, size := range [][2]int{{windowWidth, windowHeight}, {minWindowWidth, minWindowHeight}} {
		t.Run(fmt.Sprintf("%dx%d", size[0], size[1]), func(t *testing.T) {
			a, d0Start, _, _ := newFixture(t)
			d := a.market.detail
			view := ui.NewTester(a.view, size[0], size[1])
			w, h := float32(size[0]), float32(size[1])
			if size[0] == minWindowWidth {
				view.Scroll(w/2, h-30, 0, 220)
			}

			// 1. Day K shows B 买入 / S 卖出 legend by default.
			if !d.indicators.tradeMarkers || !view.HasText("B 买入") || !view.HasText("S 卖出") {
				t.Fatalf("day K should display trade marker legends by default at %dx%d: ind=%v texts=%q", size[0], size[1], d.indicators.tradeMarkers, view.Texts())
			}

			slot := d.chartSlot()
			dayData := slot.value
			start, end := d.candleZoom.bounds(len(dayData.points))
			visible := dayData
			visible.points = visible.points[start:end]
			d1Idx := len(visible.points) - 2
			d2Idx := len(visible.points) - 3

			dayPlot, ok := view.AccessByRole(ui.RoleImage, "日 K图")
			if !ok {
				t.Fatalf("day K chart missing at %dx%d", size[0], size[1])
			}
			hoverBar := func(plot ui.AccessInfo, data chartData, idx int) {
				x := plot.Bounds.X + chartLeft + data.xAt(idx)*(plot.Bounds.W-chartLeft-chartRight)
				y := plot.Bounds.Y + plot.Bounds.H*0.35
				view.Move(x, y)
			}

			// Hover d1 (same-day Buy + Sell) -> popup shows individual trade rows inside bounds and description summarizes both.
			hoverBar(dayPlot, visible, d1Idx)
			if !view.HasText("买入 09:40") || !view.HasText("7.85 × 1000股") || !view.HasText("卖出 14:10") || !view.HasText("8.05 × 400股") {
				t.Fatalf("day K hover popup missing T+0 trade rows at %dx%d: texts=%q", size[0], size[1], view.Texts())
			}
			if buyRect, ok := view.Find("7.85 × 1000股"); !ok || buyRect.X < 0 || buyRect.Y < 0 || buyRect.X+buyRect.W > w+1 || buyRect.Y+buyRect.H > h+1 {
				t.Fatalf("day K trade popup row out of bounds at %dx%d: %+v", size[0], size[1], buyRect)
			}
			if img, ok := view.AccessByRole(ui.RoleImage, "日 K图"); !ok || !strings.Contains(img.Description, "买入 1000股@7.85") || !strings.Contains(img.Description, "卖出 400股@8.05") {
				t.Fatalf("day K description missing trade summary at %dx%d: %+v", size[0], size[1], img)
			}

			// Hover d2 (>3 trades) -> popup aggregates per side.
			hoverBar(dayPlot, visible, d2Idx)
			if !view.HasText("买入 3笔") || !view.HasText("均7.83 × 600股") || !view.HasText("卖出 1笔") || !view.HasText("均8.00 × 100股") {
				t.Fatalf("day K >3 trade bar did not aggregate cleanly at %dx%d: texts=%q", size[0], size[1], view.Texts())
			}
			view.Move(0, 0)

			// 2. Toggle 买卖标识 off in 指标 popover -> legend, popup rows, and description summary vanish; 恢复默认 restores.
			if err := view.Click("指标"); err != nil {
				t.Fatalf("open indicator popover: %v", err)
			}
			clickIndicatorCheckbox(t, view, "买卖标识")
			view.Key(0, ui.KeyEscape)
			if d.indicators.tradeMarkers || view.HasText("B 买入") || view.HasText("S 卖出") {
				t.Fatalf("unchecking 买卖标识 did not hide legends: ind=%v texts=%q", d.indicators.tradeMarkers, view.Texts())
			}
			hoverBar(dayPlot, visible, d1Idx)
			if view.HasText("买入 09:40") || view.HasText("7.85 × 1000股") {
				t.Fatalf("disabled trade markers still appeared in popup: %q", view.Texts())
			}
			if img, ok := view.AccessByRole(ui.RoleImage, "日 K图"); !ok || strings.Contains(img.Description, "买入 1000股") {
				t.Fatalf("disabled trade markers still appeared in description: %+v", img)
			}
			view.Move(0, 0)

			if size[0] == minWindowWidth {
				view.Scroll(w/2, h-30, 0, -100)
			}
			if err := view.Click("恢复默认"); err != nil {
				t.Fatalf("click 恢复默认: %v", err)
			}
			if !d.indicators.tradeMarkers || !view.HasText("B 买入") || !view.HasText("S 卖出") {
				t.Fatalf("恢复默认 did not restore 买卖标识: ind=%v texts=%q", d.indicators.tradeMarkers, view.Texts())
			}

			// 3. Intraday chart shows d0 markers including pre-open 09:25 snap to 09:30 and exact 10:15 match.
			d.period = intradayChart
			view.Frame()
			if size[0] == minWindowWidth {
				view.Scroll(w/2, h-30, 0, 100)
			}
			if !view.HasText("B 买入") || !view.HasText("S 卖出") {
				t.Fatalf("intraday chart missing trade legends at %dx%d: texts=%q", size[0], size[1], view.Texts())
			}
			intraPlot, ok := view.AccessByRole(ui.RoleImage, "分时图")
			if !ok {
				t.Fatalf("intraday plot missing at %dx%d", size[0], size[1])
			}
			intra := intradayData(d.quote.value, d.stock.Code)
			hoverBar(intraPlot, intra, 0)
			if !view.HasText("买入 09:25") || !view.HasText("7.82 × 500股") {
				t.Fatalf("intraday 09:30 hover missing snapped 09:25 trade at %dx%d: texts=%q", size[0], size[1], view.Texts())
			}
			hoverBar(intraPlot, intra, 1)
			if !view.HasText("卖出") || !view.HasText("7.92 × 200股") {
				t.Fatalf("intraday 10:15 hover missing exact trade at %dx%d: texts=%q", size[0], size[1], view.Texts())
			}
			view.Move(0, 0)

			// 4. History replay dialog renders trade markers for the replayed date.
			d.replayOpen = true
			d.replayDate = d0Start.Format(time.DateOnly)
			d.replay = marketRead[market.HistoryIntraday]{
				at: d0Start.Add(15 * time.Hour),
				value: market.HistoryIntraday{
					Date:          d.replayDate,
					PreviousClose: 78_000,
					Points: []market.HistoryIntradayPoint{
						{At: d0Start.Add(9*time.Hour + 30*time.Minute), Price: 78_200, Average: 78_200, Volume: 10000, Amount: 78200},
						{At: d0Start.Add(10*time.Hour + 15*time.Minute), Price: 79_000, Average: 78_600, Volume: 12000, Amount: 94800},
					},
				},
			}
			view.Frame()
			replayPlot, ok := view.AccessByRole(ui.RoleImage, "历史分时图 "+d.replayDate)
			if !ok {
				t.Fatalf("history replay chart missing at %dx%d", size[0], size[1])
			}
			replay := intradayData(market.Quote{PreviousClose: 78_000, Minutes: []market.MinuteQuote{
				{At: d0Start.Add(9*time.Hour + 30*time.Minute), Price: 78_200},
				{At: d0Start.Add(10*time.Hour + 15*time.Minute), Price: 79_000},
			}}, d.stock.Code)
			hoverBar(replayPlot, replay, 0)
			if !view.HasText("买入 09:25") || !view.HasText("7.82 × 500股") {
				t.Fatalf("history replay hover missing 09:25 trade at %dx%d: texts=%q", size[0], size[1], view.Texts())
			}
			d.replayOpen = false
			view.Move(0, 0)

			// 5. Stock with no trades shows no trade marker legends.
			a.openStock(&a.market.stockBrowser, emptyStock)
			a.market.detail.chartSlot().value = dayData
			view.Frame()
			if view.HasText("B 买入") || view.HasText("S 卖出") {
				t.Fatalf("stock without trades should not show B/S legends: %q", view.Texts())
			}

			// 6. ETF and unconfirmed-currency HK stock both display markers.
			a.openStock(&a.market.stockBrowser, etf)
			a.market.detail.chartSlot().value = dayData
			view.Frame()
			if !view.HasText("B 买入") {
				t.Fatalf("ETF chart missing trade marker legend: %q", view.Texts())
			}

			a.openStock(&a.market.stockBrowser, market.Stock{Code: "00700.HK", Exchange: "HK", Name: "腾讯控股"})
			a.market.detail.chartSlot().value = dayData
			view.Frame()
			if !view.HasText("B 买入") {
				t.Fatalf("HK chart before currency confirmation missing trade marker legend: %q", view.Texts())
			}
		})
	}
}

func TestStockDetailIntradayKeepsPeriodTabsVisible(t *testing.T) {
	for _, size := range [][2]int{{windowWidth, windowHeight}, {720, windowHeight}, {minWindowWidth, minWindowHeight}} {
		t.Run(fmt.Sprintf("%dx%d", size[0], size[1]), func(t *testing.T) {
			a := stockDetailFixture(t)
			d := a.market.detail
			daySlot := d.chartSlot().value
			lastDay := daySlot.points[len(daySlot.points)-1].bar.At.In(market.Beijing)
			dayDate := lastDay.Format(time.DateOnly)
			dayStart := time.Date(lastDay.Year(), lastDay.Month(), lastDay.Day(), 0, 0, 0, 0, market.Beijing)

			d.quoteMeta = marketRead[market.QuoteMeta]{
				at: lastDay,
				value: market.QuoteMeta{
					VolumeRatio:    floatPtr(1.35),
					PE:             floatPtr(6.42),
					PB:             floatPtr(0.78),
					TotalMarketCap: floatPtr(2.6e12),
				},
			}
			d.quote.value.Minutes = []market.MinuteQuote{
				{At: dayStart.Add(9*time.Hour + 30*time.Minute), Price: 78_200, Average: 78_200},
				{At: dayStart.Add(10*time.Hour + 30*time.Minute), Price: 78_500, Average: 78_350},
				{At: dayStart.Add(13*time.Hour + 34*time.Minute), Price: 78_800, Average: 78_550},
				{At: dayStart.Add(15*time.Hour + 0*time.Minute), Price: 78_900, Average: 78_650},
			}
			d.quote.value.OrderBook = &market.OrderBook{
				At: lastDay,
				Buy: [5]market.OrderLevel{
					{Price: 78_800, Volume: 120_000},
					{Price: 78_700, Volume: 90_000},
					{Price: 78_600, Volume: 70_000},
					{Price: 78_500, Volume: 50_000},
					{Price: 78_400, Volume: 40_000},
				},
				Sell: [5]market.OrderLevel{
					{Price: 78_900, Volume: 110_000},
					{Price: 79_000, Volume: 80_000},
					{Price: 79_100, Volume: 60_000},
					{Price: 79_200, Volume: 45_000},
					{Price: 79_300, Volume: 35_000},
				},
			}
			d.dailyFlow = marketRead[[]market.FundDailyPoint]{
				at:    lastDay,
				value: []market.FundDailyPoint{{Date: dayDate, MainNetIn: 125_000_000}},
			}
			inVal, outVal := 1_970_000_000.0, 1_845_000_000.0
			d.fund = marketRead[market.FundAnalysis]{
				at: lastDay,
				value: market.FundAnalysis{
					Intraday: []market.FundIntradayPoint{
						{Time: "09:30", Date: dayDate, MainNetInflow: 30_000_000},
						{Time: "15:00", Date: dayDate, MainNetInflow: 125_000_000, MainInflow: &inVal, MainOutflow: &outVal},
					},
					Daily: []market.FundDailyPoint{{Date: dayDate, MainNetIn: 125_000_000}},
				},
			}

			view := ui.NewTester(a.view, size[0], size[1])
			w, h := float32(size[0]), float32(size[1])
			if size[0] == minWindowWidth {
				view.Scroll(w/2, h-30, 0, 180)
			}

			assertTabVisible := func(label string) ui.AccessInfo {
				t.Helper()
				tab, ok := view.AccessByRole(ui.RoleTab, label)
				if !ok || tab.Offscreen || tab.Bounds.W <= 0 || tab.Bounds.H <= 0 ||
					tab.Bounds.Y < 0 || tab.Bounds.Y+tab.Bounds.H > h-spaceXL {
					t.Fatalf("period tab %q not visible at %dx%d: ok=%v tab=%+v", label, size[0], size[1], ok, tab)
				}
				return tab
			}

			beforeIntraday := assertTabVisible("分时")
			assertTabVisible("日 K")

			if err := view.Click("分时"); err != nil {
				t.Fatalf("click 分时 at %dx%d: %v", size[0], size[1], err)
			}
			if d.period != intradayChart {
				t.Fatalf("period=%v at %dx%d, want intradayChart", d.period, size[0], size[1])
			}
			intraPlot, ok := view.AccessByRole(ui.RoleImage, "分时图")
			if !ok {
				t.Fatalf("intraday chart missing at %dx%d: texts=%q", size[0], size[1], view.Texts())
			}
			if !view.HasText("五档") {
				t.Fatalf("order book missing after switching to intraday at %dx%d: texts=%q", size[0], size[1], view.Texts())
			}
			if size[0] == windowWidth {
				if intraPlot.Bounds.Y+intraPlot.Bounds.H > h-spaceXL {
					t.Fatalf("intraday plot bottom overflows default window: %+v", intraPlot.Bounds)
				}
				if obTabs, ok := view.AccessByRole(ui.RoleTabList, "盘口口径"); !ok || obTabs.Bounds.Y+obTabs.Bounds.H > h-spaceXL {
					t.Fatalf("order book overflows default window: %+v", obTabs)
				}
			}

			afterIntraday := assertTabVisible("分时")
			assertTabVisible("日 K")
			if afterIntraday.Bounds.Y != beforeIntraday.Bounds.Y {
				t.Fatalf("period bar shifted vertically on intraday switch at %dx%d: before=%v after=%v",
					size[0], size[1], beforeIntraday.Bounds.Y, afterIntraday.Bounds.Y)
			}

			if err := view.Click("日 K"); err != nil {
				t.Fatalf("click 日 K without scrolling after intraday at %dx%d: %v", size[0], size[1], err)
			}
			if d.period != dayChart {
				t.Fatalf("period=%v at %dx%d, want dayChart", d.period, size[0], size[1])
			}
		})
	}
}
