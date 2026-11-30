package main

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/png"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"swimupstream/internal/market"
	"swimupstream/internal/portfolio"
)

func TestStatusBarQuotesUseSharedRefresh(t *testing.T) {
	a := newMenuBarFixture(t)
	bank := market.Stock{Code: "601288", Name: "农业银行", Exchange: "SH"}
	hk := market.Stock{Code: "00700.HK", Name: "腾讯控股", Exchange: "HK", Currency: "HKD"}
	for _, stock := range []market.Stock{bank, hk} {
		if err := a.market.watch.Update(market.WatchEntry{Stock: stock, Favorite: true}); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Date(2026, 11, 25, 10, 0, 0, 0, market.Beijing)
	if err := a.portfolio.ledger.Upsert(portfolio.Trade{
		Instrument: bank.Instrument(), Name: bank.Name, Side: portfolio.Buy,
		At: now.AddDate(0, 0, -1), Quantity: 100, Price: 79_900,
	}); err != nil {
		t.Fatal(err)
	}
	a.portfolio.revalue(now)
	a.setStatusBarSettings(statusBarSettings{ShowPrices: true, Stocks: [2]market.Stock{bank, hk}})
	if got, _ := a.menuBar.statusContent(); got != [2]statusBarBadge{{price: "—"}, {price: "—"}} {
		t.Fatalf("badges before the initial quote = %+v", got)
	}
	quote := func(stock market.Stock, price, prev int64) quoteResult {
		return quoteResult{quote: market.Quote{
			Currency: stock.Currency, PreviousClose: prev, Last: market.MinuteQuote{Price: price, At: now},
		}}
	}
	a.applyQuoteUpdates(map[string]listQuoteUpdate{
		bank.Code: {quote(bank, 79_900, 79_000), holdingQuotes | favoriteQuotes | statusBarQuotes},
		hk.Code:   {quote(hk, 4_200_000, 4_250_000), favoriteQuotes | statusBarQuotes},
	}, now, nil, false)
	if err := a.market.watch.Update(market.WatchEntry{Stock: hk}); err != nil {
		t.Fatal(err)
	}
	a.pruneMenuBarQuotes()
	lists := holdingQuotes | favoriteQuotes | statusBarQuotes
	requests := a.listQuoteRequests(lists, true)
	if len(requests) != 2 || requests[0].instrument.Code != hk.Code || requests[0].lists != statusBarQuotes ||
		requests[1].instrument.Code != bank.Code || requests[1].lists != lists {
		t.Fatalf("status-only and shared requests = %+v", requests)
	}
	wantInitial := [2]statusBarBadge{{price: "7.99", dir: 1}, {price: "420", dir: -1}}
	if got, tip := a.menuBar.statusContent(); got != wantInitial || !strings.Contains(tip, "7.99（+1.14%）") || !strings.Contains(tip, "420（-1.18%）") {
		t.Fatalf("removing a favorite should keep the selected badges: %+v, tooltip %q", got, tip)
	}
	if afterHours, _ := activeQuoteRequests(a.listQuoteRequests(lists, true), now.Add(8*time.Hour), nil); len(afterHours) != 0 {
		t.Fatalf("unexpected after-hours polling requests: %+v", afterHours)
	}
	if eligible, _ := activeQuoteRequests(requests, now, func(int, int, time.Time) bool { return true }); len(eligible) != 2 {
		t.Fatalf("both securities should poll during the session: %+v", eligible)
	}
	a.applyQuoteUpdates(map[string]listQuoteUpdate{
		hk.Code: {quoteResult{err: errors.New("临时超时")}, statusBarQuotes},
	}, now, nil, false)
	if got, tip := a.menuBar.statusContent(); got != wantInitial || !strings.Contains(tip, "临时超时") {
		t.Fatalf("failed refresh = %+v, tooltip %q", got, tip)
	}
	now = now.Add(listQuoteInterval)
	a.applyQuoteUpdates(map[string]listQuoteUpdate{
		hk.Code: {quote(hk, 4_250_000, 4_250_000), statusBarQuotes},
	}, now, nil, false)
	wantRecovered := [2]statusBarBadge{{price: "7.99", dir: 1}, {price: "425", dir: 0}}
	if got, tip := a.menuBar.statusContent(); got != wantRecovered || !strings.Contains(tip, "425（0.00%）") || strings.Contains(tip, "临时超时") {
		t.Fatalf("the next valid refresh should recover: %+v, tooltip %q", got, tip)
	}
	a.setStatusBarSettings(statusBarSettings{Stocks: [2]market.Stock{bank, hk}})
	if requests := a.listQuoteRequests(statusBarQuotes, true); len(requests) != 0 {
		t.Fatalf("icon mode requested prices: %+v", requests)
	}
	if got, tip := a.menuBar.statusContent(); got != [2]statusBarBadge{} || tip != menuBarToolTip {
		t.Fatalf("icon mode should restore the original content: %+v, tooltip %q", got, tip)
	}
}

func TestStatusBarPriceIconRendersHorizontalBadges(t *testing.T) {
	singleWhiteH := badgeWhiteHeight(t, [2]statusBarBadge{{price: "7.99", dir: 1}}, true)
	doubleWhiteH := badgeWhiteHeight(t, [2]statusBarBadge{{price: "7.99", dir: 1}, {price: "420.125", dir: -1}}, true)
	if singleWhiteH != doubleWhiteH || singleWhiteH < 16 {
		t.Fatalf("white glyph height single=%d double=%d, want equal large glyphs", singleWhiteH, doubleWhiteH)
	}

	for _, tc := range []struct {
		badges [2]statusBarBadge
		dark   bool
		count  int
	}{
		{[2]statusBarBadge{{price: "12345.6789", dir: 1}}, true, 1},
		{[2]statusBarBadge{{price: "—", dir: 0}}, true, 1},
		{[2]statusBarBadge{{price: "—", dir: 0}}, false, 1},
		{[2]statusBarBadge{{price: "7.99", dir: 1}, {price: "420.125", dir: -1}}, true, 2},
		{[2]statusBarBadge{{price: "12345.6789", dir: -1}, {price: "—", dir: 0}}, false, 2},
	} {
		data, err := statusBarPriceIcon(tc.badges, tc.dark)
		if err != nil {
			t.Fatal(err)
		}
		img, err := png.Decode(bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		frame := img.Bounds()
		if frame.Dy() != 36 {
			t.Fatalf("%+v height = %d, want 36 Retina pixels", tc.badges, frame.Dy())
		}
		spans := horizontalOpaqueSpans(img)
		if len(spans) != tc.count {
			t.Fatalf("%+v horizontal spans = %v, want %d pills", tc.badges, spans, tc.count)
		}
		if tc.count == 2 && spans[1][0]-spans[0][1] < 6 {
			t.Fatalf("%+v gap between pills = %d, want >= 6 px", tc.badges, spans[1][0]-spans[0][1])
		}
		for i, span := range spans {
			wantFill := color.NRGBAModel.Convert(statusBarFill(tc.badges[i].dir, tc.dark)).(color.NRGBA)
			var (
				hasFill  bool
				hasWhite bool
				bounds   image.Rectangle
			)
			for y := range frame.Dy() {
				for x := span[0]; x < span[1]; x++ {
					px := color.NRGBAModel.Convert(img.At(x, y)).(color.NRGBA)
					if px.A == 0 {
						continue
					}
					bounds = bounds.Union(image.Rect(x, y, x+1, y+1))
					if px == wantFill {
						hasFill = true
					}
					if px == (color.NRGBA{R: 0xFF, G: 0xFF, B: 0xFF, A: 0xFF}) {
						hasWhite = true
					}
				}
			}
			if !hasFill || !hasWhite || bounds.Min.Y != 2 || bounds.Max.Y != 34 {
				t.Fatalf("%+v pill %d: fill=%v white=%v bounds=%v", tc.badges, i, hasFill, hasWhite, bounds)
			}
		}
	}
}

func badgeWhiteHeight(t *testing.T, badges [2]statusBarBadge, dark bool) int {
	t.Helper()
	data, err := statusBarPriceIcon(badges, dark)
	if err != nil {
		t.Fatal(err)
	}
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	spans := horizontalOpaqueSpans(img)
	var white image.Rectangle
	for y := range img.Bounds().Dy() {
		for x := spans[0][0]; x < spans[0][1]; x++ {
			if color.NRGBAModel.Convert(img.At(x, y)) == (color.NRGBA{R: 0xFF, G: 0xFF, B: 0xFF, A: 0xFF}) {
				white = white.Union(image.Rect(x, y, x+1, y+1))
			}
		}
	}
	return white.Dy()
}

func horizontalOpaqueSpans(img image.Image) [][2]int {
	var spans [][2]int
	start := -1
	width, height := img.Bounds().Dx(), img.Bounds().Dy()
	for x := range width {
		opaque := false
		for y := range height {
			if _, _, _, a := img.At(x, y).RGBA(); a != 0 {
				opaque = true
				break
			}
		}
		if opaque && start < 0 {
			start = x
		} else if !opaque && start >= 0 {
			spans = append(spans, [2]int{start, x})
			start = -1
		}
	}
	if start >= 0 {
		spans = append(spans, [2]int{start, width})
	}
	return spans
}

func TestWindowsToolbarStatusEntryAtBothWindowSizes(t *testing.T) {
	a := newMenuBarFixture(t)
	bank := market.Stock{Code: "601288", Name: "农业银行", Exchange: "SH"}
	hk := market.Stock{Code: "00700.HK", Name: "腾讯控股", Exchange: "HK", Currency: "HKD"}
	now := time.Date(2026, 11, 25, 10, 0, 0, 0, market.Beijing)
	if err := a.settings.saveFile(settingsFile{
		FeeRate:   "0",
		StatusBar: statusBarSettings{ShowPrices: true, Stocks: [2]market.Stock{bank, hk}},
	}); err != nil {
		t.Fatal(err)
	}
	a.loadMenuBarState()
	if !a.menuBar.status.ShowPrices || a.menuBar.status.Stocks != [2]market.Stock{bank, hk} {
		t.Fatalf("loadMenuBarState did not restore saved status bar settings: %+v", a.menuBar.status)
	}

	winBar := ui.TitleBar{Height: 32, Right: 138, Bottom: 32}
	view := ui.NewTester(a.view, windowWidth, windowHeight)
	view.SetTitleBar(winBar)

	// Icon mode: shows compact overview pill inside the Windows custom title bar.
	a.menuBar.status.ShowPrices = false
	for _, size := range [][2]int{{windowWidth, windowHeight}, {minWindowWidth, minWindowHeight}} {
		view.SetSize(size[0], size[1])
		entry, ok := view.AccessByRole(ui.RoleButton, toolbarStatusLabel)
		if !ok || entry.Offscreen {
			t.Fatalf("icon-mode toolbar entry missing at %dx%d: %+v", size[0], size[1], entry)
		}
		if entry.Bounds.Y < 0 || entry.Bounds.Y+entry.Bounds.H > winBar.Bottom {
			t.Fatalf("icon-mode entry outside Windows title bar at %dx%d: bounds=%+v bar=%+v", size[0], size[1], entry.Bounds, winBar)
		}
		if entry.Bounds.X+entry.Bounds.W > float32(size[0])-winBar.Right-spaceSM+1 {
			t.Fatalf("icon-mode entry overlaps Windows caption buttons at %dx%d: %+v", size[0], size[1], entry.Bounds)
		}
		if !slices.Contains(view.Texts(), "概览") {
			t.Fatalf("icon-mode entry missing label at %dx%d: %q", size[0], size[1], view.Texts())
		}
	}
	if err := view.Click(toolbarStatusLabel); err != nil {
		t.Fatalf("clicking toolbar status entry failed: %v", err)
	}
	if entry, ok := view.AccessByRole(ui.RoleButton, toolbarStatusLabel); !ok || !entry.Focused {
		t.Fatalf("clicking toolbar status entry did not hit button inside DragWindow: %+v", entry)
	}

	// Price mode: shows 1-2 live colored price capsules cleanly inside the Windows title bar.
	a.menuBar.status.ShowPrices = true
	a.applyQuoteUpdates(map[string]listQuoteUpdate{
		bank.Code: {quoteResult{quote: market.Quote{PreviousClose: 79_000, Last: market.MinuteQuote{Price: 79_900, At: now}}}, statusBarQuotes},
		hk.Code:   {quoteResult{quote: market.Quote{Currency: "HKD", PreviousClose: 4_250_000, Last: market.MinuteQuote{Price: 4_201_250, At: now}}}, statusBarQuotes},
	}, now, nil, false)
	for _, size := range [][2]int{{windowWidth, windowHeight}, {minWindowWidth, minWindowHeight}} {
		view.SetSize(size[0], size[1])
		entry, ok := view.AccessByRole(ui.RoleButton, toolbarStatusLabel)
		if !ok || entry.Offscreen {
			t.Fatalf("price-mode toolbar entry missing at %dx%d: %+v", size[0], size[1], entry)
		}
		if entry.Bounds.Y < 0 || entry.Bounds.Y+entry.Bounds.H > winBar.Bottom {
			t.Fatalf("price-mode entry outside Windows title bar at %dx%d: bounds=%+v bar=%+v", size[0], size[1], entry.Bounds, winBar)
		}
		if entry.Bounds.X+entry.Bounds.W > float32(size[0])-winBar.Right-spaceSM+1 {
			t.Fatalf("price-mode entry overlaps Windows caption buttons at %dx%d: %+v", size[0], size[1], entry.Bounds)
		}
		if !view.HasText("7.99") || !view.HasText("420.125") || slices.Contains(view.Texts(), "概览") {
			t.Fatalf("price-mode entry texts unexpected at %dx%d: %q", size[0], size[1], view.Texts())
		}
	}

	// macOS keeps its native menu bar item without duplicating an in-window toolbar entry.
	view.SetTitleBar(ui.TitleBar{Height: 52, Left: 78, Bottom: 30})
	view.SetSize(windowWidth, windowHeight)
	if _, ok := view.AccessByRole(ui.RoleButton, toolbarStatusLabel); ok {
		t.Fatal("macOS title bar should not render duplicate Windows toolbar status entry")
	}
}
