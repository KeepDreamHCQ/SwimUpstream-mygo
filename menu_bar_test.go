package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"swimupstream/internal/market"
	"swimupstream/internal/portfolio"
)

func newMenuBarFixture(t *testing.T) *app {
	t.Helper()
	dir := t.TempDir()
	ledger, err := portfolio.Open(filepath.Join(dir, "trades.json"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ledger.Close() })
	watch, err := market.OpenWatch(filepath.Join(dir, "watch.json"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = watch.Close() })
	a := &app{
		ctx: t.Context(), settings: appSettings{path: filepath.Join(dir, "settings.json")},
		portfolio: portfolioPage{ledger: ledger}, market: marketPage{watch: watch},
	}
	if err := a.loadMenuBarPreferences(); err != nil {
		t.Fatal(err)
	}
	return a
}

func mergeMenuQuoteFixtures(menu *menuBar, instruments []market.Instrument, results []quoteResult) {
	for i, result := range results {
		instrument := instruments[i]
		result.quote.Currency = instrument.Currency
		menu.mergeQuote(instrument, result, true)
	}
}

func TestMenuBarDisclosurePersists(t *testing.T) {
	a := newMenuBarFixture(t)
	options := ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}}
	view := ui.NewTesterWith(a.menuBarView, menuBarWidth, menuBarMaxHeight, options)
	requireSection := func(name string, expanded bool) {
		t.Helper()
		section, ok := view.AccessByRole(ui.RoleDisclosure, name)
		if !ok || section.Expanded != expanded || section.Offscreen {
			t.Fatalf("disclosure %q, want expanded %v: %+v", name, expanded, section)
		}
	}
	requireHidden := func(name string) {
		t.Helper()
		if _, ok := view.AccessByRole(ui.RoleDisclosure, name); ok || view.HasText("暂无"+name) {
			t.Fatalf("empty section %q is still visible: %q", name, view.Texts())
		}
	}
	requireHidden("持仓")
	requireHidden("自选")

	stock := market.Stock{Code: "601288", Name: "农业银行", Exchange: "SH"}
	trade := portfolio.Trade{
		Instrument: stock.Instrument(), Name: stock.Name, Side: portfolio.Buy,
		At: time.Now().AddDate(0, 0, -1), Quantity: 100, Price: 100_000,
	}
	if err := a.portfolio.ledger.Upsert(trade); err != nil {
		t.Fatal(err)
	}
	a.refreshPortfolio()
	view.Frame()
	requireSection("持仓", true)
	requireHidden("自选")

	favorite := market.WatchEntry{Stock: stock, Favorite: true, Rules: [2]market.PriceAlert{{Target: 110_000}}}
	if err := a.market.watch.Update(favorite); err != nil {
		t.Fatal(err)
	}
	view.Frame()
	requireSection("自选", true)
	if err := view.Click("持仓"); err != nil {
		t.Fatal(err)
	}
	requireSection("持仓", false)
	requireSection("自选", true)
	if _, ok := view.AccessByRole(ui.RoleList, "菜单栏持仓明细"); ok {
		t.Fatal("collapsed holdings are still visible")
	}

	view = ui.NewTesterWith(a.menuBarView, menuBarWidth, menuBarMaxHeight, options)
	requireSection("持仓", false)
	if err := view.Click("自选"); err != nil {
		t.Fatal(err)
	}
	view.Key(0, ui.KeySpace)
	requireSection("自选", true)
	view.Key(0, ui.KeyEnter)
	requireSection("自选", false)
	if err := view.Click("持仓"); err != nil {
		t.Fatal(err)
	}

	if err := a.portfolio.ledger.Delete(a.portfolio.ledger.Trades()[0].ID); err != nil {
		t.Fatal(err)
	}
	a.refreshPortfolio()
	view.Frame()
	requireHidden("持仓")
	requireSection("自选", false)

	favorite.Favorite = false
	if err := a.market.watch.Update(favorite); err != nil {
		t.Fatal(err)
	}
	view.Frame()
	requireHidden("自选")

	favorite.Favorite = true
	if err := a.market.watch.Update(favorite); err != nil {
		t.Fatal(err)
	}
	view.Frame()
	requireSection("自选", false)
	if err := a.portfolio.ledger.Upsert(trade); err != nil {
		t.Fatal(err)
	}
	restarted := &app{
		ctx: t.Context(), settings: appSettings{path: a.settings.path},
		portfolio: portfolioPage{ledger: a.portfolio.ledger}, market: marketPage{watch: a.market.watch},
	}
	if err := restarted.loadMenuBarPreferences(); err != nil {
		t.Fatal(err)
	}
	view = ui.NewTesterWith(restarted.menuBarView, menuBarWidth, menuBarMaxHeight, options)
	requireSection("持仓", true)
	requireSection("自选", false)
}

func TestMenuBarSummaryAndQuotes(t *testing.T) {
	if menuBarWidth != 270 {
		t.Fatalf("menuBarWidth = %v, want 270", menuBarWidth)
	}
	a := newMenuBarFixture(t)
	now := time.Now().In(market.Beijing)
	cny := market.Stock{Code: "601288", Name: "农业银行", Exchange: "SH"}
	hkd := market.Stock{Code: "00700.HK", Name: "腾讯控股", Exchange: "HK", Currency: "HKD"}
	for _, stock := range []market.Stock{cny, hkd} {
		trade := portfolio.Trade{
			Instrument: stock.Instrument(), Name: stock.Name, Side: portfolio.Buy,
			At: now.AddDate(0, 0, -1), Quantity: 100, Price: 100_000,
		}
		if stock == hkd {
			trade.Fee = 50_000
		}
		if err := a.portfolio.ledger.Upsert(trade); err != nil {
			t.Fatal(err)
		}
	}
	a.portfolio.quotes = map[market.Instrument]market.Quote{
		cny.Instrument(): {PreviousClose: 110_000, Open: 115_000, Last: market.MinuteQuote{Price: 120_000, At: now}},
		hkd.Instrument(): {PreviousClose: 195_000, Open: 187_500, Last: market.MinuteQuote{Price: 200_000, At: now}},
	}
	unheld := market.Stock{Code: "600000", Name: "浦发银行", Exchange: "SH"}
	for _, stock := range []market.Stock{hkd, unheld} {
		if err := a.market.watch.Update(market.WatchEntry{Stock: stock, Favorite: true}); err != nil {
			t.Fatal(err)
		}
	}
	oldTime := now.AddDate(0, 0, -1)
	instruments := []market.Instrument{hkd.Instrument(), unheld.Instrument()}
	mergeMenuQuoteFixtures(&a.menuBar, instruments, []quoteResult{
		{quote: market.Quote{PreviousClose: 200_000, Open: 180_000, Last: market.MinuteQuote{Price: 190_000, At: oldTime}}},
		{quote: market.Quote{PreviousClose: 90_000, Open: 125_000, Last: market.MinuteQuote{Price: 110_000, At: now}}},
	})
	mergeMenuQuoteFixtures(&a.menuBar, instruments, []quoteResult{
		{err: errors.New("行情暂不可用")},
		{quote: market.Quote{PreviousClose: 90_000, Last: market.MinuteQuote{Price: 100_000, At: now}}},
	})
	view := ui.NewTester(a.menuBarView, menuBarWidth, menuBarMaxHeight)
	refresh, ok := view.AccessByRole(ui.RoleButton, "刷新")
	if !ok || refresh.Offscreen || refresh.Bounds.H != menuBarButtonHeight {
		t.Fatalf("refresh button should be visible at native compact height: %+v", refresh)
	}
	openMain, ok := view.AccessByRole(ui.RoleButton, "打开主窗口")
	if !ok || openMain.Offscreen || openMain.Bounds.X+openMain.Bounds.W > menuBarWidth {
		t.Fatalf("open main window button out of bounds: %+v", openMain)
	}
	assertText := func(want string) {
		t.Helper()
		if !view.HasText(want) {
			t.Fatalf("missing %q in %q", want, view.Texts())
		}
	}

	// Verify 2-tier summary hierarchy and native font sizing (not shrunk by 50%).
	totalVal, found := view.Find("1200.00")
	floatingVal, foundFloating := view.Find("+200.00")
	dayVal, foundDay := view.Find("+100.00")
	if !found || !foundFloating || !foundDay || totalVal.H < 20 || floatingVal.H < 14 ||
		totalVal.Y+totalVal.H >= floatingVal.Y || floatingVal.Y != dayVal.Y {
		t.Fatalf("summary card hierarchy broken: total=%+v floating=%+v day=%+v", totalVal, floatingVal, dayVal)
	}

	for _, label := range []string{
		"总市值（元）", "浮动盈亏", "当日盈亏", "+9.09%",
		"1 只 · 元", "农业银行", "601288", "12", "+20.00%", "成本 10", "今开 11.5",
		"2 只", "00700.HK · 港元 · " + oldTime.Format("01-02 15:04"), "19", "今开 —", "-5.00%",
		"浦发银行", "600000", "10", "+11.11%", "今开 12.5",
		"1 只自选证券行情更新失败",
	} {
		assertText(label)
	}
	for _, unintended := range []string{"持有股数", "今开 18", "+5.56%", "-20.00%"} {
		if view.HasText(unintended) {
			t.Fatalf("unexpected favorite value %q in %q", unintended, view.Texts())
		}
	}
	for _, label := range []string{"菜单栏持仓明细", "菜单栏自选明细"} {
		list, ok := view.AccessByRole(ui.RoleList, label)
		if !ok || list.Offscreen || list.Bounds.X+list.Bounds.W > menuBarWidth {
			t.Fatalf("missing or overflowing list %q: %+v", label, list)
		}
	}

	// Verify two-line row alignment and readable native height inside 270pt width.
	nameBounds, _ := view.Find("农业银行")
	currentBounds, _ := view.Find("12")
	returnBounds, _ := view.Find("+20.00%")
	costBounds, _ := view.Find("成本 10")
	openBounds, _ := view.Find("今开 11.5")
	if currentBounds.H < 13 || nameBounds.X+nameBounds.W > currentBounds.X ||
		currentBounds.X+currentBounds.W > returnBounds.X || returnBounds.X+returnBounds.W > menuBarWidth ||
		costBounds.Y < currentBounds.Y+currentBounds.H || costBounds.X+costBounds.W > openBounds.X ||
		openBounds.X+openBounds.W > menuBarWidth {
		t.Fatalf("holding row layout invalid: name=%+v current=%+v return=%+v cost=%+v open=%+v",
			nameBounds, currentBounds, returnBounds, costBounds, openBounds)
	}

	favRate, _ := view.Find("+11.11%")
	if favRate.W <= 0 || favRate.X+favRate.W > menuBarWidth {
		t.Fatalf("daily change is outside the flyout: %+v", favRate)
	}

	for _, label := range []string{"CNY", "HKD"} {
		if err := view.Click(label); err != nil {
			t.Fatal(err)
		}
	}
	for _, label := range []string{
		"总市值（港元）", "1 只 · 港元", "2000.00", "+995.00", "+50.00",
		"20", "+99.00%", "成本 10.05", "今开 18.75", "今开 12.5", "+11.11%",
	} {
		assertText(label)
	}
	if view.HasText("农业银行") || a.portfolio.currency != "HKD" {
		t.Fatalf("holdings did not follow the currency switch: %q", view.Texts())
	}
	quote := a.portfolio.quotes[hkd.Instrument()]
	quote.Last.At = oldTime
	a.portfolio.quotes[hkd.Instrument()] = quote
	view.Frame()
	if view.HasText("今开 18.75") {
		t.Fatalf("previous opening price displayed as today's: %q", view.Texts())
	}
	assertText("20")

	for i := range 8 {
		stock := market.Stock{Code: fmt.Sprintf("600%03d", i+1), Name: fmt.Sprintf("测试股票 %d", i+1), Exchange: "SH"}
		if err := a.market.watch.Update(market.WatchEntry{Stock: stock, Favorite: true}); err != nil {
			t.Fatal(err)
		}
	}
	view.Frame()
	list, ok := view.AccessByRole(ui.RoleList, "菜单栏自选明细")
	if !ok || list.Offscreen {
		t.Fatalf("favorites list is missing: %+v", list)
	}
	view.Scroll(list.Bounds.X+60, list.Bounds.Y+60, 0, 700)
	last, found := view.Find("测试股票 8")
	if !found || last.H <= 0 {
		t.Fatalf("scroll did not reveal the end of favorites: %q", view.Texts())
	}
	edgeX, edgeY := list.Bounds.X+list.Bounds.W-4, last.Y+last.H/2
	view.Move(edgeX, edgeY)
	if view.Cursor() != ui.CursorPointer {
		t.Fatalf("right edge of menu bar list intercepted by scrollbar: cursor=%v", view.Cursor())
	}
	view.ClickAt(edgeX, edgeY)
	if a.favorites.detail == nil || a.favorites.detail.stock.Code != "600008" {
		t.Fatalf("right-edge click did not open 测试股票 8: detail=%+v", a.favorites.detail)
	}
	assertText("总市值（港元）")
}

func TestMenuBarLargeNumbersAndStates(t *testing.T) {
	a := newMenuBarFixture(t)
	now := time.Now().In(market.Beijing)
	moutai := market.Stock{Code: "600519", Name: "贵州茅台", Exchange: "SH"}
	if err := a.portfolio.ledger.Upsert(portfolio.Trade{
		Instrument: moutai.Instrument(), Name: moutai.Name, Side: portfolio.Buy,
		At: now.AddDate(0, 0, -5), Quantity: 6800, Price: 10_000_000,
	}); err != nil {
		t.Fatal(err)
	}
	a.portfolio.quotes = map[market.Instrument]market.Quote{
		moutai.Instrument(): {
			PreviousClose: 18_000_000, Open: 18_208_800,
			Last: market.MinuteQuote{Price: 18_505_500, At: now},
		},
	}
	view := ui.NewTester(a.menuBarView, menuBarWidth, menuBarMaxHeight)
	for _, metric := range []string{
		"12583740.00", "+5783740.00", "+343740.00", "+2.81%",
		"1850.55", "+85.06%", "成本 1000", "今开 1820.88",
	} {
		bounds, found := view.Find(metric)
		if !found || bounds.W <= 0 || bounds.X+bounds.W > menuBarWidth {
			t.Fatalf("large metric %q missing or overflowing 270pt width: %+v in %q", metric, bounds, view.Texts())
		}
	}

	a.portfolio.refreshing = true
	view.Frame()
	refresh, ok := view.AccessByRole(ui.RoleButton, "刷新")
	if !ok || !refresh.Disabled || !view.HasText("正在更新持仓行情…") {
		t.Fatalf("missing portfolio refreshing feedback: button=%+v texts=%q", refresh, view.Texts())
	}
	a.portfolio.refreshing = false

	a.portfolio.ledgerError = "成交簿文件损坏"
	a.market.watchError = errors.New("自选读取失败")
	view.Frame()
	for _, msg := range []string{"成交簿文件损坏", "自选读取失败"} {
		if !view.HasText(msg) {
			t.Fatalf("missing error %q in %q", msg, view.Texts())
		}
	}
	if openMain, ok := view.AccessByRole(ui.RoleButton, "打开主窗口"); !ok || openMain.Offscreen {
		t.Fatalf("open main window unreachable in error state: %+v", openMain)
	}
}

func TestFavoriteQuoteChangeMatchesDetailSummary(t *testing.T) {
	stock := market.Stock{Code: "603026", Name: "胜华新材", Exchange: "SH"}
	now := time.Now().In(market.Beijing)
	theme := portfolioTheme.controls
	cases := []struct {
		name     string
		quote    market.Quote
		wantOpen string
		wantPct  string
	}{
		{
			name:     "with open and previous close",
			quote:    market.Quote{PreviousClose: 401_500, Open: 396_900, Last: market.MinuteQuote{Price: 384_600, At: now}},
			wantOpen: "39.69 元",
			wantPct:  "-4.21%",
		},
		{
			name:     "missing open still computes daily change",
			quote:    market.Quote{PreviousClose: 401_500, Last: market.MinuteQuote{Price: 384_600, At: now}},
			wantOpen: "—",
			wantPct:  "-4.21%",
		},
		{
			name:     "missing previous close hides change",
			quote:    market.Quote{Open: 396_900, Last: market.MinuteQuote{Price: 384_600, At: now}},
			wantOpen: "39.69 元",
			wantPct:  "—",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cells := favoriteQuoteCells(stock, quoteResult{quote: tc.quote}, now, theme)
			_, detailPercent := quoteSummary(tc.quote, nil).change()
			detailText := scalar(detailPercent, "%", true)
			if cells.openText != tc.wantOpen || cells.changeText != tc.wantPct || cells.changeText != detailText {
				t.Fatalf("cells=(open=%q change=%q), detail=%q, want=(%q %q)",
					cells.openText, cells.changeText, detailText, tc.wantOpen, tc.wantPct)
			}
		})
	}
}

func TestMenuBarHidesClearedPositions(t *testing.T) {
	a := newMenuBarFixture(t)
	now := time.Now().In(market.Beijing)
	dayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, market.Beijing)
	clearedCNY := market.Stock{Code: "601288", Name: "农业银行", Exchange: "SH"}
	for _, trade := range []portfolio.Trade{
		{Instrument: clearedCNY.Instrument(), Name: clearedCNY.Name, Side: portfolio.Buy, At: dayStart, Quantity: 100, Price: 100_000},
		{Instrument: clearedCNY.Instrument(), Name: clearedCNY.Name, Side: portfolio.Sell, At: dayStart, Quantity: 100, Price: 105_000},
	} {
		if err := a.portfolio.ledger.Upsert(trade); err != nil {
			t.Fatal(err)
		}
	}
	a.refreshPortfolio()
	if len(a.portfolio.snapshot.Rows) != 1 || a.portfolio.snapshot.Rows[0].Quantity != 0 {
		t.Fatalf("expected one cleared-today snapshot row, got %+v", a.portfolio.snapshot.Rows)
	}
	view := ui.NewTester(a.menuBarView, menuBarWidth, menuBarMaxHeight)
	if _, ok := view.AccessByRole(ui.RoleDisclosure, "持仓"); ok || view.HasText(clearedCNY.Name) || view.HasText("当日清仓") {
		t.Fatalf("cleared-only holdings section should stay hidden: %q", view.Texts())
	}
	if !view.HasText("+50.00") {
		t.Fatalf("overview should retain today's realized P&L: %q", view.Texts())
	}

	heldCNY := market.Stock{Code: "601398", Name: "工商银行", Exchange: "SH"}
	clearedHKD := market.Stock{Code: "00700.HK", Name: "腾讯控股", Exchange: "HK", Currency: "HKD"}
	for _, trade := range []portfolio.Trade{
		{Instrument: heldCNY.Instrument(), Name: heldCNY.Name, Side: portfolio.Buy, At: dayStart, Quantity: 100, Price: 100_000},
		{Instrument: clearedHKD.Instrument(), Name: clearedHKD.Name, Side: portfolio.Buy, At: dayStart, Quantity: 100, Price: 200_000},
		{Instrument: clearedHKD.Instrument(), Name: clearedHKD.Name, Side: portfolio.Sell, At: dayStart, Quantity: 100, Price: 210_000},
	} {
		if err := a.portfolio.ledger.Upsert(trade); err != nil {
			t.Fatal(err)
		}
	}
	a.refreshPortfolio()
	view.Frame()
	if !view.HasText("1 只 · 元") || !view.HasText(heldCNY.Name) || view.HasText(clearedCNY.Name) || view.HasText("当日清仓") {
		t.Fatalf("holdings list should exclude cleared-today positions: %q", view.Texts())
	}

	for _, label := range []string{"CNY", "HKD"} {
		if err := view.Click(label); err != nil {
			t.Fatal(err)
		}
	}
	if _, ok := view.AccessByRole(ui.RoleDisclosure, "持仓"); ok || view.HasText(clearedHKD.Name) {
		t.Fatalf("currency with only cleared positions should hide holdings section: %q", view.Texts())
	}
	if !view.HasText("总市值（港元）") || !view.HasText("+100.00") {
		t.Fatalf("HKD overview should still display realized P&L: %q", view.Texts())
	}
}

func TestMenuBarNavigationAndContextMenu(t *testing.T) {
	a := newMenuBarFixture(t)
	now := time.Now().In(market.Beijing).Truncate(time.Minute)
	cny := market.Stock{Code: "601288", Name: "农业银行", Exchange: "SH"}
	etf := market.Instrument{Kind: market.ETFKind, Code: "512880"}
	hkd := market.Stock{Code: "00700.HK", Name: "腾讯控股", Exchange: "HK", Currency: "HKD"}
	fav := market.Stock{Code: "600000", Name: "浦发银行", Exchange: "SH"}

	for _, trade := range []portfolio.Trade{
		{Instrument: cny.Instrument(), Name: cny.Name, Side: portfolio.Buy, At: now.AddDate(0, 0, -2), Quantity: 100, Price: 100_000},
		{Instrument: etf, Name: "证券ETF国泰", Side: portfolio.Buy, At: now.AddDate(0, 0, -2), Quantity: 200, Price: 10_000},
		{Instrument: hkd.Instrument(), Name: hkd.Name, Side: portfolio.Buy, At: now.AddDate(0, 0, -2), Quantity: 100, Price: 4_000_000},
	} {
		if err := a.portfolio.ledger.Upsert(trade); err != nil {
			t.Fatal(err)
		}
	}
	a.portfolio.quotes = map[market.Instrument]market.Quote{
		cny.Instrument(): {PreviousClose: 110_000, Open: 112_000, Last: market.MinuteQuote{Price: 120_000, At: now}},
		etf:              {PreviousClose: 11_000, Open: 11_200, Last: market.MinuteQuote{Price: 12_000, At: now}},
		hkd.Instrument(): {PreviousClose: 4_050_000, Open: 4_080_000, Last: market.MinuteQuote{Price: 4_100_000, At: now}},
	}
	if err := a.market.watch.Update(market.WatchEntry{
		Stock: fav, Favorite: true, Rules: [2]market.PriceAlert{{Target: 115_000}},
	}); err != nil {
		t.Fatal(err)
	}
	mergeMenuQuoteFixtures(&a.menuBar, []market.Instrument{fav.Instrument()}, []quoteResult{
		{quote: market.Quote{PreviousClose: 100_000, Open: 102_000, Last: market.MinuteQuote{Price: 105_000, At: now}}},
	})

	menu := ui.NewTester(a.menuBarView, menuBarWidth, menuBarMaxHeight)
	main := ui.NewTester(a.view, windowWidth, windowHeight)

	// Switching currency inside the overview card must not navigate the main window.
	a.tab = marketTab
	for _, label := range []string{"CNY", "HKD"} {
		if err := menu.Click(label); err != nil {
			t.Fatal(err)
		}
	}
	if a.tab != marketTab || a.portfolio.currency != "HKD" {
		t.Fatalf("currency switch navigated unexpectedly: tab=%d currency=%q", a.tab, a.portfolio.currency)
	}
	for _, label := range []string{"HKD", "CNY"} {
		if err := menu.Click(label); err != nil {
			t.Fatal(err)
		}
	}

	// Clicking market value or P&L metrics opens the portfolio main overview and clears stale subviews/modals.
	for _, target := range []string{"总市值（元）", "1440.00", "浮动盈亏", "+240.00", "当日盈亏", "+120.00"} {
		a.tab = marketTab
		a.settings.open = true
		a.portfolio.showHistory = true
		a.portfolio.editing = true
		a.openStock(&a.portfolio.positions, cny)
		if err := menu.Click(target); err != nil {
			t.Fatalf("click %q: %v", target, err)
		}
		if a.tab != portfolioTab || a.portfolio.showHistory || a.portfolio.positions.detail != nil || a.settings.open || a.portfolio.editing {
			t.Fatalf("click %q did not land on clean portfolio overview: tab=%d history=%v detail=%v settings=%v editing=%v",
				target, a.tab, a.portfolio.showHistory, a.portfolio.positions.detail, a.settings.open, a.portfolio.editing)
		}
		for _, size := range [][2]int{{windowWidth, windowHeight}, {minWindowWidth, minWindowHeight}} {
			main.SetSize(size[0], size[1])
			main.Frame()
			_, settingsDialog := main.AccessByRole(ui.RoleDialog, "设置")
			if !main.HasText("持仓概览") || settingsDialog || main.HasText("返回持仓") {
				t.Fatalf("unexpected portfolio overview at %v: %q", size, main.Texts())
			}
		}
	}
	a.tab = marketTab
	if err := menu.Click("打开持仓概览"); err != nil {
		t.Fatal(err)
	}
	a.tab = marketTab
	menu.Key(0, ui.KeyEnter)
	if a.tab != portfolioTab {
		t.Fatalf("Enter on overview card did not open portfolio: tab=%d", a.tab)
	}

	// Left-clicking a holding opens its detail in portfolioTab and returns to that selected row.
	a.portfolio.sort = ui.SortOrder{Column: valueColumn, Descending: false}
	menu.Frame()
	if err := menu.Click(cny.Name); err != nil {
		t.Fatal(err)
	}
	if a.tab != portfolioTab || a.portfolio.positions.detail == nil || a.portfolio.positions.detail.stock.Code != cny.Code {
		t.Fatalf("holding click did not open detail: tab=%d detail=%+v", a.tab, a.portfolio.positions.detail)
	}
	main.SetSize(windowWidth, windowHeight)
	main.Frame()
	if err := main.Click("返回"); err != nil {
		t.Fatal(err)
	}
	if row, ok := main.AccessByRole(ui.RoleRow, cny.Name+" · "+cny.Code); !ok || !row.Selected {
		t.Fatalf("returning from holding detail did not select %s: %+v", cny.Name, row)
	}

	// Left-clicking a favorite opens its detail in favoritesTab and returns to that selected row.
	if err := menu.Click(fav.Name); err != nil {
		t.Fatal(err)
	}
	if a.tab != favoritesTab || a.favorites.detail == nil || a.favorites.detail.stock.Code != fav.Code {
		t.Fatalf("favorite click did not open detail: tab=%d detail=%+v", a.tab, a.favorites.detail)
	}
	main.Frame()
	if err := main.Click("返回"); err != nil {
		t.Fatal(err)
	}
	if row, ok := main.AccessByRole(ui.RoleRow, fav.Name+" "+fav.Code); !ok || !row.Selected {
		t.Fatalf("returning from favorite detail did not select %s: %+v", fav.Name, row)
	}

	// Right-clicking for 提醒 opens stock detail + price alert modal on both holdings and favorites.
	for _, tc := range []struct {
		target   string
		code     string
		wantTab  int
		wantRule string
		newRule  string
		wantSave int64
	}{
		{cny.Name, cny.Code, portfolioTab, "", "13.50", 135_000},
		{fav.Name, fav.Code, favoritesTab, "11.50", "12.25", 122_500},
	} {
		if err := menu.RightClick(tc.target); err != nil {
			t.Fatalf("right click %s: %v", tc.target, err)
		}
		if err := menu.ChooseMenuItem("提醒"); err != nil {
			t.Fatal(err)
		}
		detail := a.portfolio.positions.detail
		if tc.wantTab == favoritesTab {
			detail = a.favorites.detail
		}
		if a.tab != tc.wantTab || detail == nil || detail.stock.Code != tc.code || !detail.editingAlerts ||
			detail.alertInput[market.AlertAbove] != tc.wantRule {
			t.Fatalf("alert editor for %s: tab=%d detail=%+v", tc.target, a.tab, detail)
		}
		for _, size := range [][2]int{{windowWidth, windowHeight}, {minWindowWidth, minWindowHeight}} {
			main.SetSize(size[0], size[1])
			main.Frame()
			if !main.HasText("价格提醒") || !main.HasText("涨到（元）") {
				t.Fatalf("alert modal missing at %v: %q", size, main.Texts())
			}
		}
		detail.alertInput[market.AlertAbove] = tc.newRule
		main.Frame()
		if err := main.Click("保存"); err != nil {
			t.Fatal(err)
		}
		if detail.editingAlerts || a.market.watch.Entry(tc.code).Rules[market.AlertAbove].Target != tc.wantSave {
			t.Fatalf("alert rule for %s not saved: %+v", tc.target, a.market.watch.Entry(tc.code))
		}
	}

	// Right-clicking holdings (ETF & HKD) offers 新增成交 and 提醒; favorites also offer 删除.
	// Choosing 新增成交 stays inside the status bar flyout without opening or altering the main window.
	for _, tc := range []struct {
		currency   string
		target     string
		instrument market.Instrument
		priceField string
		isETF      bool
		wantMenu   []string
	}{
		{"CNY", "证券ETF国泰", etf, "成交价（元）", true, []string{"新增成交", "提醒"}},
		{"HKD", hkd.Name, hkd.Instrument(), "成交价（港元）", false, []string{"新增成交", "提醒"}},
		{"CNY", fav.Name, fav.Instrument(), "成交价（元）", false, []string{"新增成交", "提醒", "删除"}},
	} {
		a.tab = marketTab
		a.portfolio.editing = false
		a.portfolio.positions.closeStock()
		if a.portfolio.currency != tc.currency {
			for _, label := range []string{a.portfolio.currency, tc.currency} {
				if err := menu.Click(label); err != nil {
					t.Fatal(err)
				}
			}
		}
		if err := menu.RightClick(tc.target); err != nil {
			t.Fatalf("right click %s: %v", tc.target, err)
		}
		if got := menu.Menu(); !slices.Equal(got, tc.wantMenu) {
			t.Fatalf("menu for %s = %v, want %v", tc.target, got, tc.wantMenu)
		}
		if err := menu.ChooseMenuItem("新增成交"); err != nil {
			t.Fatal(err)
		}
		if a.tab != marketTab || a.portfolio.editing ||
			!a.menuBar.trading || a.menuBar.tradeForm.side != portfolio.Buy || a.menuBar.tradeForm.code != tc.instrument.Code {
			t.Fatalf("status bar trade form state for %s: tab=%d mainEditing=%v menuTrading=%v form=%+v",
				tc.target, a.tab, a.portfolio.editing, a.menuBar.trading, a.menuBar.tradeForm)
		}
		menu.Frame()
		if dialog, ok := menu.AccessByRole(ui.RoleDialog, "新增成交"); !ok || dialog.Offscreen ||
			dialog.Bounds.X+dialog.Bounds.W > menuBarWidth || dialog.Bounds.Y+dialog.Bounds.H > menuBarMaxHeight {
			t.Fatalf("status bar trade overlay dialog missing or out of bounds for %s: %+v", tc.target, dialog)
		}
		if !menu.HasText("总市值") || !menu.HasText("浮动盈亏") {
			t.Fatalf("underlying status bar overview should stay rendered beneath trade modal for %s: %q", tc.target, menu.Texts())
		}
		if _, ok := menu.AccessByRole(ui.RoleHeading, "新增成交"); !ok || !menu.HasText(tc.target) || !menu.HasText(tc.instrument.Code) {
			t.Fatalf("status bar trade form header missing for %s: %q", tc.target, menu.Texts())
		}
		for _, radio := range []string{buyLabel, sellLabel} {
			if r, ok := menu.AccessByRole(ui.RoleRadio, radio); !ok || r.Offscreen {
				t.Fatalf("missing radio %s for %s: %+v", radio, tc.target, r)
			}
		}
		for _, fieldLabel := range []string{"数量（股 / 份）", tc.priceField} {
			field, ok := menu.AccessByRole(ui.RoleTextField, fieldLabel)
			if !ok || field.Offscreen || field.Bounds.H < fieldHeight || field.Bounds.X+field.Bounds.W > menuBarWidth {
				t.Fatalf("invalid field %s for %s: %+v", fieldLabel, tc.target, field)
			}
		}
		if _, hasNameInput := menu.AccessByRole(ui.RoleTextField, "证券简称"); hasNameInput {
			t.Fatalf("compact status bar form should not show 证券简称 input for %s", tc.target)
		}
		if _, hasSearch := menu.AccessByRole(ui.RoleComboBox, tradeSecurityLabel); hasSearch {
			t.Fatalf("compact status bar form should not show security search box for %s", tc.target)
		}
		for _, btn := range []string{"取消", "保存成交"} {
			b, ok := menu.AccessByRole(ui.RoleButton, btn)
			if !ok || b.Offscreen || b.Bounds.X+b.Bounds.W > menuBarWidth || b.Bounds.Y+b.Bounds.H > menuBarMaxHeight {
				t.Fatalf("button %s out of bounds for %s: %+v", btn, tc.target, b)
			}
		}
		before := len(a.portfolio.ledger.Trades())
		a.menuBar.tradeForm.quantity, a.menuBar.tradeForm.price = "100", "12"
		menu.Frame()
		if err := menu.Click("保存成交"); err != nil {
			t.Fatal(err)
		}
		if _, open := menu.AccessByRole(ui.RoleDialog, "新增成交"); open {
			t.Fatalf("trade overlay dialog remained open after save for %s", tc.target)
		}
		if a.menuBar.trading || a.tab != marketTab || a.portfolio.editing || !menu.HasText("总市值") {
			t.Fatalf("saving status bar trade did not return to list without touching main window: trading=%v tab=%d mainEditing=%v texts=%q",
				a.menuBar.trading, a.tab, a.portfolio.editing, menu.Texts())
		}
		trades := a.portfolio.ledger.Trades()
		if len(trades) != before+1 || trades[len(trades)-1].Instrument != tc.instrument {
			t.Fatalf("saved trade for %s = %+v, want %+v", tc.target, trades[len(trades)-1], tc.instrument)
		}
		if tc.isETF && trades[len(trades)-1].Name != "证券ETF国泰" {
			t.Fatalf("ETF name lost on status bar quick save: %+v", trades[len(trades)-1])
		}
		a.tab = portfolioTab
		for _, size := range [][2]int{{windowWidth, windowHeight}, {minWindowWidth, minWindowHeight}} {
			main.SetSize(size[0], size[1])
			main.Frame()
			if !main.HasText("持仓概览") || !main.HasText(tc.target) {
				t.Fatalf("main portfolio did not sync %s at %v: %q", tc.target, size, main.Texts())
			}
		}
	}
}

func TestMenuBarQuickTradeValidationCancelAndIsolation(t *testing.T) {
	a := newMenuBarFixture(t)
	now := time.Now().In(market.Beijing).Truncate(time.Minute)
	cny := market.Stock{Code: "601288", Name: "农业银行", Exchange: "SH"}
	fav := market.Stock{Code: "600000", Name: "浦发银行", Exchange: "SH"}
	hkUnconfirmed := market.Stock{Code: "09988.HK", Name: "阿里巴巴-W", Exchange: "HK"}

	if err := a.portfolio.ledger.Upsert(portfolio.Trade{
		Instrument: cny.Instrument(), Name: cny.Name, Side: portfolio.Buy,
		At: now.AddDate(0, 0, -2), Quantity: 200, Price: 100_000,
	}); err != nil {
		t.Fatal(err)
	}
	a.portfolio.quotes = map[market.Instrument]market.Quote{
		cny.Instrument(): {PreviousClose: 100_000, Open: 101_000, Last: market.MinuteQuote{Price: 105_000, At: now}},
	}
	a.portfolio.revalue(now)
	if err := a.market.watch.Update(market.WatchEntry{Stock: fav, Favorite: true}); err != nil {
		t.Fatal(err)
	}
	mergeMenuQuoteFixtures(&a.menuBar, []market.Instrument{fav.Instrument()}, []quoteResult{
		{quote: market.Quote{PreviousClose: 100_000, Open: 102_000, Last: market.MinuteQuote{Price: 103_000, At: now}}},
	})

	a.tab = marketTab
	menu := ui.NewTester(a.menuBarView, menuBarWidth, menuBarMaxHeight)

	// 1. Validation failure preserves entered text, switching to 卖出 + Enter submits cleanly.
	if err := menu.RightClick(cny.Name); err != nil {
		t.Fatal(err)
	}
	if err := menu.ChooseMenuItem("新增成交"); err != nil {
		t.Fatal(err)
	}
	if !menu.HasText("601288 · 现价 10.5 元") {
		t.Fatalf("missing current quote reference in trade card: %q", menu.Texts())
	}
	a.menuBar.tradeForm.quantity, a.menuBar.tradeForm.price = "0", "12"
	menu.Frame()
	if err := menu.Click("保存成交"); err != nil {
		t.Fatal(err)
	}
	if !a.menuBar.trading || !menu.HasText("成交数量必须是正整数") || a.menuBar.tradeForm.price != "12" {
		t.Fatalf("validation failure state wrong: trading=%v form=%+v texts=%q", a.menuBar.trading, a.menuBar.tradeForm, menu.Texts())
	}
	if err := menu.Click(sellLabel); err != nil {
		t.Fatal(err)
	}
	a.menuBar.tradeForm.quantity, a.menuBar.tradeForm.price = "50", "11.5"
	if err := menu.Click("数量（股 / 份）"); err != nil {
		t.Fatal(err)
	}
	menu.Key(0, ui.KeyEnter)
	if a.menuBar.trading || a.tab != marketTab || !menu.HasText("总市值") {
		t.Fatalf("Enter submit did not return to status bar list: trading=%v tab=%d texts=%q", a.menuBar.trading, a.tab, menu.Texts())
	}
	trades := a.portfolio.ledger.Trades()
	if last := trades[len(trades)-1]; last.Side != portfolio.Sell || last.Quantity != 50 || last.Price != 115_000 {
		t.Fatalf("unexpected submitted trade: %+v", last)
	}

	// 2. Cancel button, Escape key, and backdrop click dismiss the trade overlay without writing to the ledger.
	beforeCancel := len(a.portfolio.ledger.Trades())
	if err := menu.RightClick(fav.Name); err != nil {
		t.Fatal(err)
	}
	if err := menu.ChooseMenuItem("新增成交"); err != nil {
		t.Fatal(err)
	}
	if err := menu.Click("取消"); err != nil {
		t.Fatal(err)
	}
	if a.menuBar.trading || len(a.portfolio.ledger.Trades()) != beforeCancel || !menu.HasText("总市值") {
		t.Fatalf("取消 button failed: trading=%v count=%d texts=%q", a.menuBar.trading, len(a.portfolio.ledger.Trades()), menu.Texts())
	}

	if err := menu.RightClick(fav.Name); err != nil {
		t.Fatal(err)
	}
	if err := menu.ChooseMenuItem("新增成交"); err != nil {
		t.Fatal(err)
	}
	menu.Frame()
	menu.Key(0, ui.KeyEscape)
	if a.menuBar.trading || len(a.portfolio.ledger.Trades()) != beforeCancel || !menu.HasText("总市值") {
		t.Fatalf("Escape key did not exit quick trade form: trading=%v count=%d texts=%q", a.menuBar.trading, len(a.portfolio.ledger.Trades()), menu.Texts())
	}

	if err := menu.RightClick(fav.Name); err != nil {
		t.Fatal(err)
	}
	if err := menu.ChooseMenuItem("新增成交"); err != nil {
		t.Fatal(err)
	}
	menu.SetSize(menuBarWidth, menuBarTradeMinHeight)
	menu.Frame()
	for _, label := range []string{"数量（股 / 份）", "成交价（元）"} {
		if field, ok := menu.AccessByRole(ui.RoleTextField, label); !ok || field.Offscreen || field.Bounds.H < fieldHeight {
			t.Fatalf("trade overlay field %s clipped at min height %d: %+v", label, menuBarTradeMinHeight, field)
		}
	}
	for _, btn := range []string{"取消", "保存成交"} {
		if b, ok := menu.AccessByRole(ui.RoleButton, btn); !ok || b.Offscreen || b.Bounds.Y+b.Bounds.H > menuBarTradeMinHeight {
			t.Fatalf("trade overlay button %s clipped at min height %d: %+v", btn, menuBarTradeMinHeight, b)
		}
	}
	menu.ClickAt(2, 2)
	if a.menuBar.trading || a.menuBar.tradeForm.code != "" || a.menuBar.tradeForm.quantity != "" ||
		a.menuBar.tradeForm.price != "" || len(a.portfolio.ledger.Trades()) != beforeCancel || !menu.HasText("总市值") {
		t.Fatalf("backdrop click did not dismiss trade overlay cleanly: trading=%v form=%+v texts=%q",
			a.menuBar.trading, a.menuBar.tradeForm, menu.Texts())
	}
	menu.SetSize(menuBarWidth, menuBarMaxHeight)

	// 3. Unconfirmed HK stock displays 成交价（交易币种）.
	a.openTradeFromMenuBar(hkUnconfirmed.Instrument(), hkUnconfirmed.Name)
	menu.Frame()
	if field, ok := menu.AccessByRole(ui.RoleTextField, "成交价（交易币种）"); !ok || field.Offscreen {
		t.Fatalf("missing 成交价（交易币种） for unconfirmed HK stock: %+v", field)
	}
	menu.Key(0, ui.KeyEscape)

	// 4. Status bar quick trade keeps open main-window trade dialog and detail view completely isolated.
	a.openStock(&a.portfolio.positions, cny)
	a.portfolio.editTrade(portfolio.Trade{Instrument: fav.Instrument(), Name: fav.Name, Side: portfolio.Buy})
	a.portfolio.form.quantity, a.portfolio.form.price = "500", "9.99"
	if err := menu.RightClick(cny.Name); err != nil {
		t.Fatal(err)
	}
	if err := menu.ChooseMenuItem("新增成交"); err != nil {
		t.Fatal(err)
	}
	a.menuBar.tradeForm.quantity, a.menuBar.tradeForm.price = "100", "10.5"
	menu.Frame()
	if err := menu.Click("保存成交"); err != nil {
		t.Fatal(err)
	}
	if !a.portfolio.editing || a.portfolio.positions.detail == nil || a.portfolio.positions.detail.stock.Code != cny.Code ||
		a.portfolio.form.code != fav.Code || a.portfolio.form.quantity != "500" || a.portfolio.form.price != "9.99" {
		t.Fatalf("status bar trade mutated main window state: editing=%v detail=%+v form=%+v",
			a.portfolio.editing, a.portfolio.positions.detail, a.portfolio.form)
	}

	// 5. Save failure stays in status bar trade form and recovers cleanly.
	if err := menu.RightClick(cny.Name); err != nil {
		t.Fatal(err)
	}
	if err := menu.ChooseMenuItem("新增成交"); err != nil {
		t.Fatal(err)
	}
	a.menuBar.tradeForm.quantity, a.menuBar.tradeForm.price = "100", "10.8"
	if err := a.portfolio.ledger.Close(); err != nil {
		t.Fatal(err)
	}
	menu.Frame()
	if err := menu.Click("保存成交"); err != nil {
		t.Fatal(err)
	}
	if !a.menuBar.trading || !menu.HasText("成交簿已关闭") {
		t.Fatalf("save failure should stay inline in trade form: trading=%v texts=%q", a.menuBar.trading, menu.Texts())
	}
	reopened, err := portfolio.Open(filepath.Join(filepath.Dir(a.settings.path), "trades.json"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = reopened.Close() })
	a.portfolio.ledger = reopened
	menu.Frame()
	if err := menu.Click("保存成交"); err != nil {
		t.Fatal(err)
	}
	if a.menuBar.trading || menu.HasText("成交簿已关闭") {
		t.Fatalf("recovered save did not complete cleanly: trading=%v texts=%q", a.menuBar.trading, menu.Texts())
	}

	// 6. Ledger open failure shows inline error in status bar without touching the main window.
	badCfg := t.TempDir()
	t.Setenv("HOME", badCfg)
	t.Setenv("XDG_CONFIG_HOME", badCfg)
	t.Setenv("AppData", badCfg)
	cfgDir, err := os.UserConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	badAppDir := filepath.Join(cfgDir, "SwimUpstream")
	if err := os.MkdirAll(badAppDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(badAppDir, "trades.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	_ = a.portfolio.ledger.Close()
	a.portfolio.ledger = nil
	a.portfolio.editing = false
	a.tab = marketTab
	menu.Frame()
	if err := menu.RightClick(fav.Name); err != nil {
		t.Fatal(err)
	}
	if err := menu.ChooseMenuItem("新增成交"); err != nil {
		t.Fatal(err)
	}
	if a.menuBar.trading || a.tab != marketTab || a.portfolio.editing ||
		a.menuBar.tradeError == "" || !menu.HasText("无法读取成交簿") {
		t.Fatalf("ledger open failure state wrong: trading=%v tab=%d editing=%v err=%q texts=%q",
			a.menuBar.trading, a.tab, a.portfolio.editing, a.menuBar.tradeError, menu.Texts())
	}
}

func TestMenuBarFavoriteDelete(t *testing.T) {
	a := newMenuBarFixture(t)
	now := time.Now().In(market.Beijing).Truncate(time.Minute)
	cny := market.Stock{Code: "601288", Name: "农业银行", Exchange: "SH"}
	favAlert := market.Stock{Code: "600000", Name: "浦发银行", Exchange: "SH"}
	favPinned := market.Stock{Code: "00700.HK", Name: "腾讯控股", Exchange: "HK", Currency: "HKD"}

	if err := a.portfolio.ledger.Upsert(portfolio.Trade{
		Instrument: cny.Instrument(), Name: cny.Name, Side: portfolio.Buy,
		At: now.AddDate(0, 0, -2), Quantity: 100, Price: 100_000,
	}); err != nil {
		t.Fatal(err)
	}
	a.portfolio.quotes = map[market.Instrument]market.Quote{
		cny.Instrument(): {PreviousClose: 100_000, Open: 101_000, Last: market.MinuteQuote{Price: 102_000, At: now}},
	}
	a.portfolio.revalue(now)
	for _, entry := range []market.WatchEntry{
		{Stock: favAlert, Favorite: true, Rules: [2]market.PriceAlert{{Target: 115_000}}},
		{Stock: favPinned, Favorite: true},
	} {
		if err := a.market.watch.Update(entry); err != nil {
			t.Fatal(err)
		}
	}
	a.menuBar.status = statusBarSettings{Mode: statusBarModePrice, Stocks: [2]market.Stock{favPinned}}
	mergeMenuQuoteFixtures(&a.menuBar, []market.Instrument{favAlert.Instrument(), favPinned.Instrument()}, []quoteResult{
		{quote: market.Quote{PreviousClose: 100_000, Open: 102_000, Last: market.MinuteQuote{Price: 105_000, At: now}}},
		{quote: market.Quote{PreviousClose: 4_000_000, Open: 4_050_000, Last: market.MinuteQuote{Price: 4_100_000, At: now}}},
	})

	a.tab = marketTab
	menu := ui.NewTester(a.menuBarView, menuBarWidth, menuBarMaxHeight)
	main := ui.NewTester(a.view, windowWidth, windowHeight)

	// Holdings in status bar do not show 删除; favorites do.
	if err := menu.RightClick(cny.Name); err != nil {
		t.Fatal(err)
	}
	if got := menu.Menu(); !slices.Equal(got, []string{"新增成交", "提醒"}) {
		t.Fatalf("holding menu = %v, want [新增成交 提醒]", got)
	}
	if err := menu.RightClick(favAlert.Name); err != nil {
		t.Fatal(err)
	}
	if got := menu.Menu(); !slices.Equal(got, []string{"新增成交", "提醒", "删除"}) {
		t.Fatalf("favorite menu = %v, want [新增成交 提醒 删除]", got)
	}
	if err := menu.ChooseMenuItem("删除"); err != nil {
		t.Fatal(err)
	}
	entry := a.market.watch.Entry(favAlert.Code)
	if a.tab != marketTab || menu.HasText(favAlert.Name) || !menu.HasText("1 只") ||
		entry.Favorite || entry.Rules[market.AlertAbove].Target != 115_000 {
		t.Fatalf("menu bar favorite delete failed: tab=%d entry=%+v texts=%q", a.tab, entry, menu.Texts())
	}
	if _, ok := a.menuBar.quotes[favAlert.Instrument()]; ok {
		t.Fatalf("unpinned deleted favorite quote should be pruned: %+v", a.menuBar.quotes)
	}
	a.tab = favoritesTab
	main.Frame()
	if main.HasText(favAlert.Name) || !main.HasText(favPinned.Name) {
		t.Fatalf("main favorites list did not reflect menu bar delete: %q", main.Texts())
	}

	// Simulate persistence failure in status bar, verify inline error, then recover and delete the last favorite.
	if err := a.market.watch.Close(); err != nil {
		t.Fatal(err)
	}
	if err := menu.RightClick(favPinned.Name); err != nil {
		t.Fatal(err)
	}
	if err := menu.ChooseMenuItem("删除"); err != nil {
		t.Fatal(err)
	}
	if !menu.HasText("自选文件已关闭") || !menu.HasText(favPinned.Name) {
		t.Fatalf("failed menu bar delete should show error and keep item: %q", menu.Texts())
	}
	reopened, err := market.OpenWatch(filepath.Join(filepath.Dir(a.settings.path), "watch.json"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = reopened.Close() })
	a.market.watch = reopened
	menu.Frame()
	if err := menu.RightClick(favPinned.Name); err != nil {
		t.Fatal(err)
	}
	if err := menu.ChooseMenuItem("删除"); err != nil {
		t.Fatal(err)
	}
	if _, ok := menu.AccessByRole(ui.RoleDisclosure, "自选"); ok || menu.HasText("自选文件已关闭") || !menu.HasText(cny.Name) {
		t.Fatalf("deleting last favorite should hide 自选 section cleanly: %q", menu.Texts())
	}
	if _, ok := a.menuBar.quotes[favPinned.Instrument()]; !ok {
		t.Fatalf("status-bar pinned quote should remain after menu bar delete: %+v", a.menuBar.quotes)
	}
	for _, size := range [][2]int{{windowWidth, windowHeight}, {minWindowWidth, minWindowHeight}} {
		main.SetSize(size[0], size[1])
		main.Frame()
		if !main.HasText("暂无自选股票") {
			t.Fatalf("main favorites view should show empty state at %v: %q", size, main.Texts())
		}
	}
}

func TestMenuBarFlyoutUsesNonPopoverPanel(t *testing.T) {
	a := &app{}
	tray := &mygo.Tray{}
	opts := a.menuBarFlyoutOptions(tray)
	if opts.Tray != tray || opts.Popover || !opts.Focusable || !opts.FitContent ||
		!opts.Shadow || opts.CornerRadius != cardRadius || opts.Gap != spaceXS ||
		opts.Placement != mygo.PlacementBottom || opts.Width != menuBarWidth ||
		opts.MinWidth != menuBarWidth || opts.MaxWidth != menuBarWidth ||
		opts.Height != menuBarMaxHeight || opts.MaxHeight != menuBarMaxHeight ||
		opts.Content == nil {
		t.Fatalf("unexpected menu bar flyout options: %+v", opts)
	}
}

func TestMenuBarWindowFlyoutOptionsAndFooter(t *testing.T) {
	win := &mygo.Window{}
	a := newMenuBarFixture(t)
	a.window = win
	anchor := mygo.Rectangle{X: 24, Y: 4, Width: 120, Height: 24}
	opts := a.menuBarWindowFlyoutOptions(anchor)
	if opts.Parent != win || opts.Tray != nil || opts.Anchor != anchor ||
		opts.Placement != mygo.PlacementBottomStart || opts.Popover || !opts.Focusable ||
		!opts.FitContent || !opts.Shadow || opts.CornerRadius != cardRadius || opts.Gap != spaceXS ||
		opts.Width != menuBarWidth || opts.MinWidth != menuBarWidth || opts.MaxWidth != menuBarWidth ||
		opts.Height != menuBarMaxHeight || opts.MaxHeight != menuBarMaxHeight || opts.Content == nil {
		t.Fatalf("unexpected window flyout options: %+v", opts)
	}

	view := ui.NewTester(a.menuBarView, menuBarWidth, menuBarMaxHeight)
	if _, ok := view.AccessByRole(ui.RoleButton, "打开主窗口"); !ok {
		t.Fatal("tray-opened flyout should show 打开主窗口")
	}
	a.menuBar.panelFromWindow = true
	view.Frame()
	if _, ok := view.AccessByRole(ui.RoleButton, "打开主窗口"); ok {
		t.Fatal("window-anchored flyout should hide redundant 打开主窗口 button")
	}
	if refresh, ok := view.AccessByRole(ui.RoleButton, "刷新"); !ok || refresh.Offscreen {
		t.Fatalf("window-anchored flyout missing 刷新 action: %+v", refresh)
	}
}

func TestRealtimeQuotesStaySyncedAcrossMenuBarAndDetail(t *testing.T) {
	a := newMenuBarFixture(t)
	now := time.Now().In(market.Beijing).Truncate(time.Minute)
	stock := market.Stock{Code: "601288", Name: "农业银行", Exchange: "SH"}
	hk := market.Stock{Code: "00700.HK", Name: "腾讯控股", Exchange: "HK", Currency: "HKD"}

	for _, trade := range []portfolio.Trade{
		{Instrument: stock.Instrument(), Name: stock.Name, Side: portfolio.Buy, At: now.AddDate(0, 0, -1), Quantity: 500, Price: 79_100, Fee: 7_800},
		{Instrument: hk.Instrument(), Name: hk.Name, Side: portfolio.Buy, At: now.AddDate(0, 0, -1), Quantity: 100, Price: 4_000_000},
	} {
		if err := a.portfolio.ledger.Upsert(trade); err != nil {
			t.Fatal(err)
		}
	}
	for _, s := range []market.Stock{stock, hk} {
		if err := a.market.watch.Update(market.WatchEntry{Stock: s, Favorite: true}); err != nil {
			t.Fatal(err)
		}
	}
	a.portfolio.revalue(now)

	// Start with an older holding quote lacking Open (with minutes) and an error on favorites.
	early := now.Add(-10 * time.Minute)
	minutes := []market.MinuteQuote{{At: early, Price: 80_200, Average: 80_200}}
	a.portfolio.quotes = map[market.Instrument]market.Quote{
		stock.Instrument(): {PreviousClose: 80_200, Minutes: minutes, Last: market.MinuteQuote{At: early, Price: 80_200}},
	}
	a.portfolio.quoteErrors = map[market.Instrument]error{stock.Instrument(): errors.New("临时超时")}
	a.menuBar.quotes = map[market.Instrument]quoteResult{
		stock.Instrument(): {quote: a.portfolio.quotes[stock.Instrument()], err: errors.New("临时超时")},
	}
	a.portfolio.revalue(now)

	// 1. Opening detail immediately inherits the shared live quote without stale MinuteError.
	a.portfolio.quotes[stock.Instrument()] = market.Quote{
		PreviousClose: 80_200, Minutes: minutes, MinuteError: errors.New("旧分时失败"),
		Last: market.MinuteQuote{At: early, Price: 80_200},
	}
	a.openStock(&a.portfolio.positions, stock)
	detail := a.portfolio.positions.detail
	if detail.quote.value.Latest().Price != 80_200 || detail.quote.value.MinuteError != nil {
		t.Fatalf("detail did not seed clean shared quote: %+v", detail.quote.value)
	}

	// 2. Detail fetching a newer quote syncs immediately into menu bar holdings, favorites, and revalues P&L.
	vol := 8.5849809e7
	fresh := market.Quote{
		PreviousClose: 80_200, Open: 80_000, High: 80_600, Low: 79_600, Volume: &vol,
		Last: market.MinuteQuote{At: now, Price: 79_700}, Source: market.FinShareSource,
	}
	detail.quote = marketRead[market.Quote]{value: fresh, at: now}
	a.syncQuote(stock.Instrument(), fresh, now, detail)

	if got := a.portfolio.quotes[stock.Instrument()]; got.Latest().Price != 79_700 || got.Open != 80_000 ||
		len(got.Minutes) != 1 || a.portfolio.quoteErrors[stock.Instrument()] != nil {
		t.Fatalf("portfolio quote did not sync from detail: %+v err=%v", got, a.portfolio.quoteErrors[stock.Instrument()])
	}
	if got := a.menuBar.quotes[stock.Instrument()]; got.quote.Latest().Price != 79_700 || got.quote.Open != 80_000 || got.err != nil {
		t.Fatalf("menu bar favorite quote did not sync from detail: %+v", got)
	}
	menu := ui.NewTester(a.menuBarView, menuBarWidth, menuBarMaxHeight)
	for _, want := range []string{"3985.00", "+29.22", "-25.00", "-0.62%", "7.97", "+0.74%", "今开 8"} {
		if !menu.HasText(want) {
			t.Fatalf("menu bar missing synced %q: %q", want, menu.Texts())
		}
	}
	if menu.HasText("8.02") || menu.HasText("+1.37%") {
		t.Fatalf("menu bar still shows stale quote after detail sync: %q", menu.Texts())
	}
	main := ui.NewTester(a.view, windowWidth, windowHeight)
	a.tab = portfolioTab
	for _, size := range [][2]int{{windowWidth, windowHeight}, {minWindowWidth, minWindowHeight}} {
		main.SetSize(size[0], size[1])
		main.Frame()
		if !main.HasText("7.97") || !main.HasText("-0.05  -0.62%") || !main.HasText("8.00") {
			t.Fatalf("detail view missing synced quote at %dx%d: %q", size[0], size[1], main.Texts())
		}
	}

	// 3. Portfolio/menu bar receiving a newer fallback quote (without High/Low/Open) syncs into detail while keeping same-day range & open.
	newer := now.Add(time.Minute)
	fallback := market.Quote{
		PreviousClose: 80_200,
		Minutes:       []market.MinuteQuote{{At: early, Price: 80_200}, {At: newer, Price: 79_900}},
		Source:        "AData",
	}
	a.syncQuote(stock.Instrument(), fallback, newer, nil)
	if got := detail.quote.value; got.Latest().Price != 79_900 || got.Open != 80_000 || got.High != 80_600 || got.Low != 79_600 || len(got.Minutes) != 2 {
		t.Fatalf("detail did not sync fallback quote with preserved intraday range: %+v", got)
	}
	if got := a.menuBar.quotes[stock.Instrument()].quote; got.Latest().Price != 79_900 || got.Open != 80_000 {
		t.Fatalf("favorites did not sync from portfolio: %+v", got)
	}

	// 4. HK detail opened before currency confirmation still syncs with HKD holdings/favorites, and alert quotes sync too.
	a.openStock(&a.market.stockBrowser, market.Stock{Code: "00700.HK", Exchange: "HK"})
	hkQuote := market.Quote{
		PreviousClose: 4_100_000, Open: 4_120_000,
		Last: market.MinuteQuote{At: now, Price: 4_150_000}, Source: market.FinShareSource,
	}
	a.applyAlertQuotes([]market.Stock{hk}, []quoteResult{{quote: hkQuote}}, now)
	if got := a.market.detail.quote.value; got.Latest().Price != 4_150_000 || got.Open != 4_120_000 {
		t.Fatalf("HK detail without currency did not sync from alert quote: %+v", got)
	}
	if got := a.portfolio.quotes[hk.Instrument()]; got.Latest().Price != 4_150_000 {
		t.Fatalf("HK portfolio holding did not sync from alert quote: %+v", got)
	}

	// 5. Same-day future timestamps (> 2 min ahead) are flagged by staleQuoteTime during trading hours.
	tradingNow := time.Date(2026, 11, 27, 10, 12, 0, 0, market.Beijing)
	futureQuote := market.MinuteQuote{At: time.Date(2026, 11, 27, 15, 0, 0, 0, market.Beijing), Price: 80_200}
	if got := staleQuoteTime(futureQuote, "601288", nil, tradingNow); got != "11-27 15:00" {
		t.Fatalf("staleQuoteTime(future) = %q, want 11-27 15:00", got)
	}
}
