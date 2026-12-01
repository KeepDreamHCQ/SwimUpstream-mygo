package main

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"swimupstream/internal/market"
	"swimupstream/internal/portfolio"
)

func dragBetween(tt *ui.Tester, fromX, fromY, toX, toY float32) {
	tt.Press(fromX, fromY)
	for step := 1; step <= 4; step++ {
		f := float32(step) / 4
		tt.Move(fromX+(toX-fromX)*f, fromY+(toY-fromY)*f)
	}
	tt.Release(toX, toY)
}

func requireVerticalOrder(t *testing.T, view *ui.Tester, labels ...string) {
	t.Helper()
	var prevY float32 = -1
	var prevLabel string
	for _, label := range labels {
		bounds, ok := view.Find(label)
		if !ok || bounds.H <= 0 {
			t.Fatalf("missing %q in %q", label, view.Texts())
		}
		if prevY >= 0 && prevY >= bounds.Y {
			t.Fatalf("expected %q (y=%.1f) above %q (y=%.1f); texts=%q", prevLabel, prevY, label, bounds.Y, view.Texts())
		}
		prevY, prevLabel = bounds.Y, label
	}
}

func TestSortFavoriteRowsAndSanitizePreferences(t *testing.T) {
	now := time.Now().In(market.Beijing).Truncate(time.Minute)
	yesterday := now.AddDate(0, 0, -1)
	stocks := []market.Stock{
		{Code: "601288", Name: "农业银行", Exchange: "SH"},
		{Code: "000001", Name: "平安银行", Exchange: "SZ"},
		{Code: "00700.HK", Name: "腾讯控股", Exchange: "HK", Currency: "HKD"},
		{Code: "600000", Name: "浦发银行", Exchange: "SH"},
	}
	quotes := map[market.Instrument]quoteResult{
		stocks[0].Instrument(): {quote: market.Quote{PreviousClose: 100_000, Open: 105_000, Last: market.MinuteQuote{Price: 102_000, At: now}}},       // +2%, open 10.5
		stocks[1].Instrument(): {quote: market.Quote{PreviousClose: 100_000, Open: 95_000, Last: market.MinuteQuote{Price: 110_000, At: now}}},        // +10%, open 9.5
		stocks[2].Instrument(): {quote: market.Quote{PreviousClose: 4_000_000, Open: 4_100_000, Last: market.MinuteQuote{Price: 3_800_000, At: yesterday}}}, // -5%, stale open (missing)
		// stocks[3] has no quote -> missing for open & change
	}

	codesOf := func(list []market.Stock) []string {
		out := make([]string, len(list))
		for i, s := range list {
			out[i] = s.Code
		}
		return out
	}

	// Change descending: +10% (000001), +2% (601288), -5% (00700.HK), missing (600000).
	byChangeDesc := slices.Clone(stocks)
	sortFavoriteRows(byChangeDesc, quotes, now, ui.SortOrder{Column: favChangeColumn, Descending: true}, nil)
	if got, want := codesOf(byChangeDesc), []string{"000001", "601288", "00700.HK", "600000"}; !slices.Equal(got, want) {
		t.Fatalf("change desc = %v, want %v", got, want)
	}

	// Change ascending keeps missing last.
	byChangeAsc := slices.Clone(stocks)
	sortFavoriteRows(byChangeAsc, quotes, now, ui.SortOrder{Column: favChangeColumn, Descending: false}, nil)
	if got, want := codesOf(byChangeAsc), []string{"00700.HK", "601288", "000001", "600000"}; !slices.Equal(got, want) {
		t.Fatalf("change asc = %v, want %v", got, want)
	}

	// Opening price descending ignores yesterday's open (00700.HK) and missing quote (600000), placing them last by code.
	byOpenDesc := slices.Clone(stocks)
	sortFavoriteRows(byOpenDesc, quotes, now, ui.SortOrder{Column: favOpenColumn, Descending: true}, nil)
	if got, want := codesOf(byOpenDesc), []string{"601288", "000001", "00700.HK", "600000"}; !slices.Equal(got, want) {
		t.Fatalf("open desc = %v, want %v", got, want)
	}

	// Custom order places known items first and unknown items after in code order.
	byCustom := slices.Clone(stocks)
	sortFavoriteRows(byCustom, quotes, now, ui.SortOrder{Column: customSortColumn}, []string{"600000", "00700.HK"})
	if got, want := codesOf(byCustom), []string{"600000", "00700.HK", "000001", "601288"}; !slices.Equal(got, want) {
		t.Fatalf("custom = %v, want %v", got, want)
	}

	// Invalid persisted column falls back to default, and custom duplicates/empties are cleaned.
	sanitized := sanitizeSortPreference(
		listSortPreference{Column: "invalid", Descending: true, Custom: []string{"", "600000", "600000", "000001"}},
		favoriteSortOptions, defaultFavoritesSort,
	)
	if sanitized.Column != favCodeColumn || sanitized.Descending || !slices.Equal(sanitized.Custom, []string{"600000", "000001"}) {
		t.Fatalf("sanitized favorite pref = %+v", sanitized)
	}
}

func TestMergeCustomOrderPreservesHiddenSlots(t *testing.T) {
	// CNY visible [A, B, C] among hidden HKD [H1, H2] and cleared-today [D].
	existing := []string{"H1", "A", "D", "B", "H2", "C"}
	visibleBefore := []string{"A", "B", "C"}
	visibleAfter := []string{"C", "A", "B"}
	active := map[string]bool{"H1": true, "A": true, "D": true, "B": true, "H2": true, "C": true}
	got := mergeCustomOrder(existing, visibleBefore, visibleAfter, active)
	want := []string{"H1", "C", "D", "A", "H2", "B"}
	if !slices.Equal(got, want) {
		t.Fatalf("mergeCustomOrder = %v, want %v", got, want)
	}
}

func TestFavoritesSortAndDragSyncWithMenuBarAndPersist(t *testing.T) {
	a := newMenuBarFixture(t)
	now := time.Now().In(market.Beijing).Truncate(time.Minute)
	stocks := []market.Stock{
		{Code: "000001", Name: "平安银行", Exchange: "SZ"},
		{Code: "600000", Name: "浦发银行", Exchange: "SH"},
		{Code: "601288", Name: "农业银行", Exchange: "SH"},
	}
	for _, stock := range stocks {
		if err := a.market.watch.Update(market.WatchEntry{Stock: stock, Favorite: true}); err != nil {
			t.Fatal(err)
		}
	}
	mergeMenuQuoteFixtures(&a.menuBar, []market.Instrument{
		stocks[0].Instrument(), stocks[1].Instrument(), stocks[2].Instrument(),
	}, []quoteResult{
		{quote: market.Quote{PreviousClose: 100_000, Open: 98_000, Last: market.MinuteQuote{Price: 95_000, At: now}}},   // -5.00%
		{quote: market.Quote{PreviousClose: 100_000, Open: 105_000, Last: market.MinuteQuote{Price: 108_000, At: now}}}, // +8.00%
		{quote: market.Quote{PreviousClose: 100_000, Open: 101_000, Last: market.MinuteQuote{Price: 102_000, At: now}}}, // +2.00%
	})

	a.tab = favoritesTab
	mainView := ui.NewTester(a.view, windowWidth, windowHeight)
	menuView := ui.NewTester(a.menuBarView, menuBarWidth, menuBarMaxHeight)

	// Default order: code ascending in both main window and menu bar.
	requireVerticalOrder(t, mainView, "平安银行", "浦发银行", "农业银行")
	requireVerticalOrder(t, menuView, "平安银行", "浦发银行", "农业银行")

	// Check sort controls fit cleanly at default and minimum main window sizes and 270pt flyout.
	for _, size := range [][2]int{{windowWidth, windowHeight}, {minWindowWidth, minWindowHeight}} {
		mainView.SetSize(size[0], size[1])
		sortBtn, ok := mainView.AccessByRole(ui.RoleMenuButton, "自选排序")
		if !ok || sortBtn.Offscreen || sortBtn.Bounds.X+sortBtn.Bounds.W > float32(size[0]) {
			t.Fatalf("favorites sort button out of bounds at %dx%d: %+v", size[0], size[1], sortBtn)
		}
	}
	mainView.SetSize(windowWidth, windowHeight)
	if btn, ok := menuView.AccessByRole(ui.RoleMenuButton, "自选排序"); !ok || btn.Offscreen || btn.Bounds.X+btn.Bounds.W > menuBarWidth {
		t.Fatalf("menu bar favorites sort button invalid: %+v", btn)
	}

	// 1. Click table header "涨跌幅" twice (asc -> desc) in main window, verify status bar syncs immediately.
	if err := mainView.Click("涨跌幅"); err != nil {
		t.Fatal(err)
	}
	requireVerticalOrder(t, mainView, "平安银行", "农业银行", "浦发银行")
	menuView.Frame()
	requireVerticalOrder(t, menuView, "平安银行", "农业银行", "浦发银行")

	if err := mainView.Click("涨跌幅"); err != nil {
		t.Fatal(err)
	}
	requireVerticalOrder(t, mainView, "浦发银行", "农业银行", "平安银行")
	menuView.Frame()
	requireVerticalOrder(t, menuView, "浦发银行", "农业银行", "平安银行")

	// 2. Drag row in main window ("平安银行" above "浦发银行") -> enters custom order & syncs to menu bar.
	fromRect, _ := mainView.Find("平安银行")
	toRect, _ := mainView.Find("浦发银行")
	dragBetween(mainView, fromRect.X+10, fromRect.Y+fromRect.H/2, toRect.X+10, toRect.Y+2)
	if a.favoritesSort.Column != customSortColumn {
		t.Fatalf("drag in main favorites table did not switch to custom sort: %+v", a.favoritesSort)
	}
	requireVerticalOrder(t, mainView, "平安银行", "浦发银行", "农业银行")
	menuView.Frame()
	requireVerticalOrder(t, menuView, "平安银行", "浦发银行", "农业银行")

	// 3. Drag row in status bar flyout ("农业银行" onto "平安银行") -> reorders & syncs back to main window.
	menuFrom, _ := menuView.Find("农业银行")
	menuTo, _ := menuView.Find("平安银行")
	dragBetween(menuView, menuFrom.X+10, menuFrom.Y+menuFrom.H/2, menuTo.X+10, menuTo.Y+menuTo.H/2)
	if a.favorites.detail != nil {
		t.Fatal("dragging a menu bar favorite row should not trigger row click navigation")
	}
	requireVerticalOrder(t, menuView, "农业银行", "平安银行", "浦发银行")
	mainView.Frame()
	requireVerticalOrder(t, mainView, "农业银行", "平安银行", "浦发银行")

	// Clicking a favorite in menu bar after custom reorder still selects the right row on return.
	if err := menuView.Click("农业银行"); err != nil {
		t.Fatal(err)
	}
	mainView.Frame()
	if err := mainView.Click("返回"); err != nil {
		t.Fatal(err)
	}
	if row, ok := mainView.AccessByRole(ui.RoleRow, "农业银行 601288"); !ok || !row.Selected {
		t.Fatalf("returning from custom-sorted favorite did not select 农业银行: %+v", row)
	}

	// 4. Switch sort from status bar sort menu -> does not collapse section, updates main window, and restoring "自定义顺序" brings back saved custom order.
	if err := menuView.Click("自选排序"); err != nil {
		t.Fatal(err)
	}
	if err := menuView.Click("涨跌幅"); err != nil {
		t.Fatal(err)
	}
	if !a.menuBar.preferences.FavoritesExpanded {
		t.Fatal("clicking menu bar favorites sort button collapsed the section")
	}
	requireVerticalOrder(t, menuView, "浦发银行", "农业银行", "平安银行")
	mainView.Frame()
	requireVerticalOrder(t, mainView, "浦发银行", "农业银行", "平安银行")

	if err := mainView.Click("自选排序"); err != nil {
		t.Fatal(err)
	}
	if err := mainView.Click("自定义顺序"); err != nil {
		t.Fatal(err)
	}
	requireVerticalOrder(t, mainView, "农业银行", "平安银行", "浦发银行")
	menuView.Frame()
	requireVerticalOrder(t, menuView, "农业银行", "平安银行", "浦发银行")

	// 5. Persistence across restart restores custom order and mode cleanly.
	restarted := &app{
		ctx: t.Context(), settings: appSettings{path: a.settings.path},
		portfolio: portfolioPage{ledger: a.portfolio.ledger}, market: marketPage{watch: a.market.watch},
		tab: favoritesTab,
	}
	if err := restarted.loadMenuBarPreferences(); err != nil {
		t.Fatal(err)
	}
	restarted.menuBar.quotes = a.menuBar.quotes
	restartedMain := ui.NewTester(restarted.view, windowWidth, windowHeight)
	restartedMenu := ui.NewTester(restarted.menuBarView, menuBarWidth, menuBarMaxHeight)
	requireVerticalOrder(t, restartedMain, "农业银行", "平安银行", "浦发银行")
	requireVerticalOrder(t, restartedMenu, "农业银行", "平安银行", "浦发银行")

	// 6. Removing a favorite prunes it from custom order cleanly.
	if err := a.removeFavorite(stocks[0]); err != nil {
		t.Fatal(err)
	}
	if slices.Contains(a.menuBar.preferences.FavoritesSort.Custom, stocks[0].Code) {
		t.Fatalf("removed favorite still in custom order: %v", a.menuBar.preferences.FavoritesSort.Custom)
	}
}

func TestHoldingsSortAndDragSyncWithMenuBarMultiCurrencyAndErrors(t *testing.T) {
	a := newMenuBarFixture(t)
	now := time.Now().In(market.Beijing).Truncate(time.Minute)
	dayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, market.Beijing)

	cny1 := market.Stock{Code: "601288", Name: "农业银行", Exchange: "SH"}
	cny2 := market.Stock{Code: "600000", Name: "浦发银行", Exchange: "SH"}
	cnyCleared := market.Stock{Code: "601398", Name: "工商银行", Exchange: "SH"}
	hk1 := market.Stock{Code: "00700.HK", Name: "腾讯控股", Exchange: "HK", Currency: "HKD"}
	hk2 := market.Stock{Code: "09988.HK", Name: "阿里巴巴", Exchange: "HK", Currency: "HKD"}

	for _, trade := range []portfolio.Trade{
		// cny1: qty 100, price 20 -> value 2000 (largest value, smaller qty, higher price)
		{Instrument: cny1.Instrument(), Name: cny1.Name, Side: portfolio.Buy, At: now.AddDate(0, 0, -2), Quantity: 100, Price: 180_000},
		// cny2: qty 300, price 5 -> value 1500 (smaller value, larger qty, lower price)
		{Instrument: cny2.Instrument(), Name: cny2.Name, Side: portfolio.Buy, At: now.AddDate(0, 0, -2), Quantity: 300, Price: 50_000},
		// cnyCleared: cleared today -> visible in main window, hidden in status bar
		{Instrument: cnyCleared.Instrument(), Name: cnyCleared.Name, Side: portfolio.Buy, At: dayStart, Quantity: 100, Price: 60_000},
		{Instrument: cnyCleared.Instrument(), Name: cnyCleared.Name, Side: portfolio.Sell, At: dayStart.Add(time.Minute), Quantity: 100, Price: 65_000},
		// HK holdings
		{Instrument: hk1.Instrument(), Name: hk1.Name, Side: portfolio.Buy, At: now.AddDate(0, 0, -2), Quantity: 100, Price: 3_000_000},
		{Instrument: hk2.Instrument(), Name: hk2.Name, Side: portfolio.Buy, At: now.AddDate(0, 0, -2), Quantity: 100, Price: 1_000_000},
	} {
		if err := a.portfolio.ledger.Upsert(trade); err != nil {
			t.Fatal(err)
		}
	}
	a.portfolio.quotes = map[market.Instrument]market.Quote{
		cny1.Instrument():       {PreviousClose: 190_000, Open: 195_000, Last: market.MinuteQuote{Price: 200_000, At: now}},
		cny2.Instrument():       {PreviousClose: 50_000, Open: 50_000, Last: market.MinuteQuote{Price: 50_000, At: now}},
		cnyCleared.Instrument(): {PreviousClose: 60_000, Open: 60_000, Last: market.MinuteQuote{Price: 65_000, At: now}},
		hk1.Instrument():        {PreviousClose: 3_500_000, Open: 3_550_000, Last: market.MinuteQuote{Price: 3_600_000, At: now}},
		hk2.Instrument():        {PreviousClose: 1_100_000, Open: 1_150_000, Last: market.MinuteQuote{Price: 1_200_000, At: now}},
	}
	a.portfolio.revalue(now)
	a.tab = portfolioTab

	mainView := ui.NewTester(a.view, windowWidth, windowHeight)
	menuView := ui.NewTester(a.menuBarView, menuBarWidth, menuBarMaxHeight)

	// Default order: value descending (农业银行 2000 > 浦发银行 1500; status bar hides cleared 工商银行).
	requireVerticalOrder(t, mainView, "农业银行", "浦发银行", "工商银行")
	requireVerticalOrder(t, menuView, "农业银行", "浦发银行")
	if menuView.HasText("工商银行") {
		t.Fatal("status bar should still hide cleared-today holding")
	}

	// Layout sanity check at default and minimum window size, plus 270pt flyout.
	for _, size := range [][2]int{{windowWidth, windowHeight}, {minWindowWidth, minWindowHeight}} {
		mainView.SetSize(size[0], size[1])
		sortBtn, ok := mainView.AccessByRole(ui.RoleMenuButton, "持仓排序")
		if !ok || sortBtn.Offscreen || sortBtn.Bounds.X+sortBtn.Bounds.W > float32(size[0]) {
			t.Fatalf("holdings sort button out of bounds at %dx%d: %+v", size[0], size[1], sortBtn)
		}
	}
	mainView.SetSize(windowWidth, windowHeight)
	if btn, ok := menuView.AccessByRole(ui.RoleMenuButton, "持仓排序"); !ok || btn.Offscreen || btn.Bounds.X+btn.Bounds.W > menuBarWidth {
		t.Fatalf("menu bar holdings sort button invalid: %+v", btn)
	}

	// 1. Switch to "持有数量" via status bar sort menu -> 浦发银行 (300) before 农业银行 (100), synced to main window.
	if err := menuView.Click("持仓排序"); err != nil {
		t.Fatal(err)
	}
	if err := menuView.Click("持有数量"); err != nil {
		t.Fatal(err)
	}
	if !a.menuBar.preferences.HoldingsExpanded {
		t.Fatal("clicking menu bar holdings sort button collapsed the section")
	}
	requireVerticalOrder(t, menuView, "浦发银行", "农业银行")
	mainView.Frame()
	requireVerticalOrder(t, mainView, "浦发银行", "农业银行", "工商银行")

	// 2. Switch to "现价" via main window sort menu (and flip to ascending via menu "升序").
	if err := mainView.Click("持仓排序"); err != nil {
		t.Fatal(err)
	}
	if err := mainView.Click("现价"); err != nil {
		t.Fatal(err)
	}
	requireVerticalOrder(t, mainView, "农业银行", "工商银行", "浦发银行")
	menuView.Frame()
	requireVerticalOrder(t, menuView, "农业银行", "浦发银行")

	if err := mainView.Click("持仓排序"); err != nil {
		t.Fatal(err)
	}
	if err := mainView.Click("升序"); err != nil {
		t.Fatal(err)
	}
	requireVerticalOrder(t, mainView, "浦发银行", "工商银行", "农业银行")
	menuView.Frame()
	requireVerticalOrder(t, menuView, "浦发银行", "农业银行")

	// 3. Multi-currency custom order: drag HKD downward, then drag CNY upward -> both currencies preserve their own order.
	a.portfolio.currency = "HKD"
	mainView.Frame()
	menuView.Frame()
	requireVerticalOrder(t, menuView, "阿里巴巴", "腾讯控股")
	hkFrom, _ := menuView.Find("阿里巴巴")
	hkTo, _ := menuView.Find("腾讯控股")
	dragBetween(menuView, hkFrom.X+10, hkFrom.Y+hkFrom.H/2, hkTo.X+10, hkTo.Y+hkTo.H/2)
	requireVerticalOrder(t, menuView, "腾讯控股", "阿里巴巴")
	mainView.Frame()
	requireVerticalOrder(t, mainView, "腾讯控股", "阿里巴巴")

	a.portfolio.currency = "CNY"
	mainView.Frame()
	menuView.Frame()
	// Unordered CNY rows fall back to value descending (农业银行 before 浦发银行); drag 浦发银行 upward onto 农业银行.
	requireVerticalOrder(t, menuView, "农业银行", "浦发银行")
	cnyFrom, _ := menuView.Find("浦发银行")
	cnyTo, _ := menuView.Find("农业银行")
	dragBetween(menuView, cnyFrom.X+10, cnyFrom.Y+cnyFrom.H/2, cnyTo.X+10, cnyTo.Y+cnyTo.H/2)
	requireVerticalOrder(t, menuView, "浦发银行", "农业银行")
	mainView.Frame()
	requireVerticalOrder(t, mainView, "浦发银行", "农业银行")

	// Switch back to HKD: custom order (腾讯控股 before 阿里巴巴) must still be preserved!
	a.portfolio.currency = "HKD"
	mainView.Frame()
	menuView.Frame()
	requireVerticalOrder(t, mainView, "腾讯控股", "阿里巴巴")
	requireVerticalOrder(t, menuView, "腾讯控股", "阿里巴巴")

	// 3b. Drag row inside main window positionTable (阿里巴巴 above 腾讯控股) -> syncs back to status bar.
	mainFrom, _ := mainView.Find("阿里巴巴")
	mainTo, _ := mainView.Find("腾讯控股")
	dragBetween(mainView, mainFrom.X+10, mainFrom.Y+mainFrom.H/2, mainTo.X+10, mainTo.Y+2)
	requireVerticalOrder(t, mainView, "阿里巴巴", "腾讯控股")
	menuView.Frame()
	requireVerticalOrder(t, menuView, "阿里巴巴", "腾讯控股")

	// 4. Restart restores holdings custom sort and both currencies' order.
	restarted := &app{
		ctx: t.Context(), settings: appSettings{path: a.settings.path},
		portfolio: portfolioPage{ledger: a.portfolio.ledger, quotes: a.portfolio.quotes, currency: "HKD"},
		market:    marketPage{watch: a.market.watch},
		tab:       portfolioTab,
	}
	restarted.portfolio.revalue(now)
	if err := restarted.loadMenuBarPreferences(); err != nil {
		t.Fatal(err)
	}
	restartedMain := ui.NewTester(restarted.view, windowWidth, windowHeight)
	restartedMenu := ui.NewTester(restarted.menuBarView, menuBarWidth, menuBarMaxHeight)
	requireVerticalOrder(t, restartedMain, "阿里巴巴", "腾讯控股")
	requireVerticalOrder(t, restartedMenu, "阿里巴巴", "腾讯控股")
	restarted.portfolio.currency = "CNY"
	restartedMain.Frame()
	restartedMenu.Frame()
	requireVerticalOrder(t, restartedMain, "浦发银行", "农业银行")
	requireVerticalOrder(t, restartedMenu, "浦发银行", "农业银行")

	// 5. Persistence write failure surfaces inline error without crashing.
	blocker := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	a.settings.path = filepath.Join(blocker, "settings.json")
	if err := menuView.Click("持仓排序"); err != nil {
		t.Fatal(err)
	}
	if err := menuView.Click("市值"); err != nil {
		t.Fatal(err)
	}
	if !menuView.HasText("无法保存排序设置") {
		t.Fatalf("expected inline sort persistence error in menu bar, got %q", menuView.Texts())
	}
}
