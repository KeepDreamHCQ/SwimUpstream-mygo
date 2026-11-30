package main

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"swimupstream/internal/market"
	"swimupstream/internal/portfolio"
)

func TestMarketStatesAtBothWindowSizes(t *testing.T) {
	a := &app{ctx: t.Context(), market: marketPage{query: "601288"}}
	view := ui.NewTester(a.view, windowWidth, windowHeight)
	for _, size := range [][2]int{{windowWidth, windowHeight}, {minWindowWidth, minWindowHeight}} {
		view.SetSize(size[0], size[1])
		if view.HasText("股票列表") {
			t.Fatalf("stock list entry is visible at %dx%d", size[0], size[1])
		}
	}
	query := "搜索"
	button, ok := view.AccessByRole(ui.RoleButton, query)
	if !ok || button.Disabled || button.Bounds.H < controlHeight || button.Bounds.Y+button.Bounds.H > minWindowHeight {
		t.Fatalf("query button is not usable in the minimum window: %+v", button)
	}

	pending, cancel := context.WithCancel(t.Context())
	defer cancel()
	a.market.search.pending = pending
	view.Frame()
	button, ok = view.AccessByRole(ui.RoleButton, query)
	if !ok || !button.Disabled || !view.HasText("正在搜索证券…") {
		t.Fatalf("missing loading feedback or disabled action: %q", view.Texts())
	}

	a.market.search.pending = nil
	a.market.err = errors.New("行情查询超时，请重试")
	view.Frame()
	button, ok = view.AccessByRole(ui.RoleButton, query)
	if !ok || button.Disabled || !view.HasText(a.market.err.Error()) {
		t.Fatalf("query cannot be retried from the error state: %q", view.Texts())
	}

	a.market.err = nil
	a.market.catalog.value = []market.Stock{{Code: "601288", Name: "农业银行", Exchange: "SH"}}
	view.Frame()
	if err := view.Click("搜索"); err != nil {
		t.Fatal(err)
	}
	if a.market.detail == nil || !view.HasText("农业银行") || view.HasText("沪深港行情") {
		t.Fatalf("detail does not replace the landing view: %q", view.Texts())
	}
}

func TestHongKongDetailAtBothWindowSizes(t *testing.T) {
	watch, err := market.OpenWatch(filepath.Join(t.TempDir(), "watch.json"))
	if err != nil {
		t.Fatal(err)
	}
	defer watch.Close()
	a := &app{ctx: t.Context(), market: marketPage{watch: watch}}
	stock := market.Stock{Code: "00700.HK", Exchange: "HK", Currency: "HKD", Name: "腾讯控股"}
	a.openStock(&a.market.stockBrowser, stock)
	detail := a.market.detail
	detail.period = intradayChart
	at := time.Date(2026, 11, 24, 15, 42, 0, 0, market.Beijing)
	detail.quote.value = market.Quote{Source: market.LongbridgeSource, PreviousClose: 4_290_000,
		Minutes: []market.MinuteQuote{{At: at, Price: 4_301_250}}}
	view := ui.NewTester(a.view, windowWidth, windowHeight)
	for _, size := range [][2]int{{windowWidth, windowHeight}, {minWindowWidth, minWindowHeight}} {
		view.SetSize(size[0], size[1])
		for _, label := range []string{"返回", "提醒", "加持仓"} {
			button, ok := view.AccessByRole(ui.RoleButton, label)
			if !ok || button.Disabled || button.Bounds.Y+button.Bounds.H > float32(size[1]) {
				t.Fatalf("%s at %dx%d: %+v", label, size[0], size[1], button)
			}
		}
		if !view.HasText("最新价 · 长桥（港元）") || !view.HasText("430.1250") {
			t.Fatalf("missing Hong Kong quote at %dx%d: %q", size[0], size[1], view.Texts())
		}
		if err := view.Click("概览"); err != nil || detail.tab != overviewSection {
			t.Fatalf("Hong Kong overview tab: %v, %d", err, detail.tab)
		}
		if err := view.Click("行情走势"); err != nil {
			t.Fatal(err)
		}
		if err := view.Click("提醒"); err != nil || !view.HasText("涨到（港元）") {
			t.Fatalf("Hong Kong alert price field: %v, %q", err, view.Texts())
		}
		if err := view.Click("取消"); err != nil {
			t.Fatal(err)
		}
	}
}

func TestPrimaryNavigationWithArrowKeys(t *testing.T) {
	ledger, err := portfolio.Open(filepath.Join(t.TempDir(), "trades.json"))
	if err != nil {
		t.Fatal(err)
	}
	defer ledger.Close()
	watch, err := market.OpenWatch(filepath.Join(t.TempDir(), "watch.json"))
	if err != nil {
		t.Fatal(err)
	}
	defer watch.Close()
	a := &app{ctx: t.Context(), market: marketPage{watch: watch}, portfolio: portfolioPage{ledger: ledger}}
	view := ui.NewTester(a.view, windowWidth, windowHeight)
	if err := view.Click("行情"); err != nil {
		t.Fatal(err)
	}
	view.Key(0, ui.KeyRight)
	tab, ok := view.AccessByRole(ui.RoleTab, "自选")
	if !ok || !tab.Selected || !tab.Focused || a.tab != favoritesTab || !view.HasText("暂无自选股票") {
		t.Fatalf("Right did not select and focus favorites: %+v", tab)
	}
	view.Key(0, ui.KeyRight)
	tab, ok = view.AccessByRole(ui.RoleTab, "持仓")
	if !ok || !tab.Selected || !tab.Focused || a.tab != portfolioTab || !view.HasText("持仓概览") {
		t.Fatalf("Right did not select and focus portfolio: %+v", tab)
	}
	view.Key(0, ui.KeyLeft)
	view.Key(0, ui.KeyLeft)
	if a.tab != marketTab || !view.HasText("沪深港行情") {
		t.Fatalf("Left did not restore the market page: %q", view.Texts())
	}
}

func TestNavigationAdaptsToTitleBarControls(t *testing.T) {
	a := &app{ctx: t.Context()}
	view := ui.NewTester(a.view, windowWidth, windowHeight)

	// Windows hidden title bar puts 3x46pt caption buttons at top-right (32pt tall).
	winBar := ui.TitleBar{Height: 32, Right: 138, Bottom: 32}
	view.SetTitleBar(winBar)
	for _, size := range [][2]int{{windowWidth, windowHeight}, {minWindowWidth, minWindowHeight}} {
		view.SetSize(size[0], size[1])
		settings, ok := view.AccessByRole(ui.RoleButton, "设置")
		if !ok || settings.Offscreen {
			t.Fatalf("settings missing at %dx%d: %+v", size[0], size[1], settings)
		}
		if settings.Bounds.Y < winBar.Bottom+spaceXS {
			t.Fatalf("settings overlaps Windows caption bar at %dx%d: bounds=%+v bar=%+v", size[0], size[1], settings.Bounds, winBar)
		}
		if settings.Bounds.X+settings.Bounds.W > float32(size[0])-spaceXL+1 {
			t.Fatalf("settings overflows right margin at %dx%d: %+v", size[0], size[1], settings.Bounds)
		}
		portfolio, ok := view.AccessByRole(ui.RoleTab, "持仓")
		if !ok || portfolio.Offscreen {
			t.Fatalf("portfolio tab missing at %dx%d: %+v", size[0], size[1], portfolio)
		}
		if portfolio.Bounds.Y < winBar.Bottom {
			t.Fatalf("primary tabs overlap Windows caption bar at %dx%d: %+v", size[0], size[1], portfolio.Bounds)
		}
		if portfolio.Bounds.X+portfolio.Bounds.W >= settings.Bounds.X {
			t.Fatalf("tabs collide with settings at %dx%d: tab=%+v settings=%+v", size[0], size[1], portfolio.Bounds, settings.Bounds)
		}
		search, ok := view.AccessByRole(ui.RoleButton, "搜索")
		if !ok || search.Offscreen || search.Bounds.Y+search.Bounds.H > float32(size[1]) {
			t.Fatalf("search action unusable with Windows title bar at %dx%d: %+v", size[0], size[1], search)
		}
	}
	if err := view.Click("设置"); err != nil {
		t.Fatalf("settings button not clickable under Windows title bar: %v", err)
	}
	if _, ok := view.AccessByRole(ui.RoleDialog, "设置"); !ok {
		t.Fatal("clicking settings did not open settings dialog")
	}
	a.settings.open = false
	view.Frame()

	// macOS traffic lights sit on the left, so navigation keeps its compact top inset.
	macBar := ui.TitleBar{Height: 52, Left: 78, Bottom: 30}
	view.SetTitleBar(macBar)
	for _, size := range [][2]int{{windowWidth, windowHeight}, {minWindowWidth, minWindowHeight}} {
		view.SetSize(size[0], size[1])
		marketTabNode, ok := view.AccessByRole(ui.RoleTab, "行情")
		if !ok || marketTabNode.Offscreen || marketTabNode.Bounds.X <= macBar.Left {
			t.Fatalf("tabs overlap macOS traffic lights at %dx%d: %+v", size[0], size[1], marketTabNode)
		}
		settings, ok := view.AccessByRole(ui.RoleButton, "设置")
		if !ok || settings.Bounds.Y != float32(spaceLG+spaceXS) {
			t.Fatalf("macOS settings Y = %v, want %d at %dx%d", settings.Bounds.Y, spaceLG+spaceXS, size[0], size[1])
		}
	}

	// Full screen hides window controls, restoring the compact top inset.
	view.SetTitleBar(ui.TitleBar{})
	view.SetSize(windowWidth, windowHeight)
	if settings, ok := view.AccessByRole(ui.RoleButton, "设置"); !ok || settings.Bounds.Y != float32(spaceLG+spaceXS) {
		t.Fatalf("fullscreen settings Y = %v, want %d", settings.Bounds.Y, spaceLG+spaceXS)
	}
}

func TestInitialMainWindowTabSelection(t *testing.T) {
	stock := market.Stock{Code: "601288", Name: "农业银行", Exchange: "SH"}
	now := time.Now().In(market.Beijing)
	dayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, market.Beijing)
	buy := portfolio.Trade{
		Instrument: stock.Instrument(), Name: stock.Name, Side: portfolio.Buy,
		At: dayStart, Quantity: 100, Price: 100_000,
	}
	sellAll := portfolio.Trade{
		Instrument: stock.Instrument(), Name: stock.Name, Side: portfolio.Sell,
		At: dayStart, Quantity: 100, Price: 105_000,
	}
	cases := []struct {
		name        string
		trades      []portfolio.Trade
		ledgerError string
		watchEntry  *market.WatchEntry
		wantTab     int
		wantTabName string
		wantText    string
	}{
		{
			name:        "holdings beat favorites",
			trades:      []portfolio.Trade{buy},
			watchEntry:  &market.WatchEntry{Stock: stock, Favorite: true},
			wantTab:     portfolioTab,
			wantTabName: "持仓",
			wantText:    "持仓概览",
		},
		{
			name:        "holdings only",
			trades:      []portfolio.Trade{buy},
			wantTab:     portfolioTab,
			wantTabName: "持仓",
			wantText:    "持仓概览",
		},
		{
			name:        "cleared today with favorites opens favorites",
			trades:      []portfolio.Trade{buy, sellAll},
			watchEntry:  &market.WatchEntry{Stock: stock, Favorite: true},
			wantTab:     favoritesTab,
			wantTabName: "自选",
			wantText:    stock.Name,
		},
		{
			name:        "favorites without holdings",
			watchEntry:  &market.WatchEntry{Stock: stock, Favorite: true},
			wantTab:     favoritesTab,
			wantTabName: "自选",
			wantText:    stock.Name,
		},
		{
			name:        "alert without favorite falls back to market",
			watchEntry:  &market.WatchEntry{Stock: stock, Rules: [2]market.PriceAlert{{Target: 110_000}}},
			wantTab:     marketTab,
			wantTabName: "行情",
			wantText:    "沪深港行情",
		},
		{
			name:        "ledger error falls back to favorites",
			ledgerError: "无法读取成交簿",
			watchEntry:  &market.WatchEntry{Stock: stock, Favorite: true},
			wantTab:     favoritesTab,
			wantTabName: "自选",
			wantText:    stock.Name,
		},
		{
			name:        "neither holdings nor favorites opens market",
			wantTab:     marketTab,
			wantTabName: "行情",
			wantText:    "沪深港行情",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			watch, err := market.OpenWatch(filepath.Join(dir, "watch.json"))
			if err != nil {
				t.Fatal(err)
			}
			defer watch.Close()
			if tc.watchEntry != nil {
				if err := watch.Update(*tc.watchEntry); err != nil {
					t.Fatal(err)
				}
			}
			var ledger *portfolio.Ledger
			if tc.ledgerError == "" {
				ledger, err = portfolio.Open(filepath.Join(dir, "trades.json"))
				if err != nil {
					t.Fatal(err)
				}
				defer ledger.Close()
				for _, trade := range tc.trades {
					if err := ledger.Upsert(trade); err != nil {
						t.Fatal(err)
					}
				}
			}
			a := &app{
				ctx:       t.Context(),
				market:    marketPage{watch: watch},
				portfolio: portfolioPage{ledger: ledger, ledgerError: tc.ledgerError},
			}
			a.selectInitialTab()
			if a.tab != tc.wantTab {
				t.Fatalf("tab = %d, want %d", a.tab, tc.wantTab)
			}
			if tc.name == "cleared today with favorites opens favorites" && len(a.portfolio.snapshot.Rows) != 1 {
				t.Fatalf("expected one cleared-today row, got %+v", a.portfolio.snapshot.Rows)
			}
			view := ui.NewTester(a.view, windowWidth, windowHeight)
			for _, size := range [][2]int{{windowWidth, windowHeight}, {minWindowWidth, minWindowHeight}} {
				view.SetSize(size[0], size[1])
				tab, ok := view.AccessByRole(ui.RoleTab, tc.wantTabName)
				if !ok || !tab.Selected || tab.Offscreen || !view.HasText(tc.wantText) {
					t.Fatalf("at %dx%d: tab=%+v ok=%v texts=%q", size[0], size[1], tab, ok, view.Texts())
				}
			}
		})
	}
}
