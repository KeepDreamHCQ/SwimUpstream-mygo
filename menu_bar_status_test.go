package main

import (
	"bytes"
	"encoding/json"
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
	a.setStatusBarSettings(statusBarSettings{Mode: statusBarModePrice, Stocks: [2]market.Stock{bank, hk}})
	if got, _ := a.menuBar.statusContent(); got != [2]statusBarBadge{{text: "—"}, {text: "—"}} {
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
	wantInitial := [2]statusBarBadge{{text: "7.99", dir: 1, arrow: true}, {text: "420", dir: -1, arrow: true}}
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
	wantRecovered := [2]statusBarBadge{{text: "7.99", dir: 1, arrow: true}, {text: "425", dir: 0}}
	if got, tip := a.menuBar.statusContent(); got != wantRecovered || !strings.Contains(tip, "425（0.00%）") || strings.Contains(tip, "临时超时") {
		t.Fatalf("the next valid refresh should recover: %+v, tooltip %q", got, tip)
	}

	// Percent mode: shows signed change percentage vs previous close, and falls back to — when previous close is missing.
	a.setStatusBarSettings(statusBarSettings{Mode: statusBarModePercent, Stocks: [2]market.Stock{bank, hk}})
	wantPercent := [2]statusBarBadge{{text: "+1.14%", dir: 1}, {text: "0.00%", dir: 0}}
	if got, tip := a.menuBar.statusContent(); got != wantPercent || !strings.Contains(tip, "7.99（+1.14%）") || !strings.Contains(tip, "425（0.00%）") {
		t.Fatalf("percent mode badges = %+v, tooltip %q", got, tip)
	}
	now = now.AddDate(0, 0, 1)
	a.applyQuoteUpdates(map[string]listQuoteUpdate{
		bank.Code: {quote(bank, 15_000_100, 15_000_000), statusBarQuotes},
		hk.Code:   {quote(hk, 4_200_000, 0), statusBarQuotes},
	}, now, nil, false)
	wantEdgePercent := [2]statusBarBadge{{text: "0.00%", dir: 1, arrow: true}, {text: "—", dir: 0}}
	if got, tip := a.menuBar.statusContent(); got != wantEdgePercent || !strings.Contains(tip, "420 · ") {
		t.Fatalf("percent mode edge cases = %+v, tooltip %q", got, tip)
	}

	a.setStatusBarSettings(statusBarSettings{Stocks: [2]market.Stock{bank, hk}})
	if requests := a.listQuoteRequests(statusBarQuotes, true); len(requests) != 0 {
		t.Fatalf("icon mode requested prices: %+v", requests)
	}
	if got, tip := a.menuBar.statusContent(); got != [2]statusBarBadge{} || tip != menuBarToolTip {
		t.Fatalf("icon mode should restore the original content: %+v, tooltip %q", got, tip)
	}
}

func TestStatusBarSettingsCompatibilityAndValidation(t *testing.T) {
	bank := market.Stock{Code: "601288", Name: "农业银行", Exchange: "SH"}
	rawLegacy := `{"service_fee_rate_percent":"0.025","status_bar":{"show_prices":true,"stocks":[{"stock_code":"601288","short_name":"农业银行","exchange":"SH"},{}]}}`
	var file settingsFile
	if err := json.Unmarshal([]byte(rawLegacy), &file); err != nil {
		t.Fatal(err)
	}
	wantLegacy := statusBarSettings{Mode: statusBarModePrice, Stocks: [2]market.Stock{bank}}
	if file.StatusBar != wantLegacy || file.StatusBar.validate() != nil {
		t.Fatalf("legacy show_prices migration = %+v, err=%v", file.StatusBar, file.StatusBar.validate())
	}

	rawPercent := `{"service_fee_rate_percent":"0.025","status_bar":{"mode":"percent","stocks":[{"stock_code":"601288","short_name":"农业银行","exchange":"SH"},{}]}}`
	if err := json.Unmarshal([]byte(rawPercent), &file); err != nil {
		t.Fatal(err)
	}
	wantPercent := statusBarSettings{Mode: statusBarModePercent, Stocks: [2]market.Stock{bank}}
	if file.StatusBar != wantPercent || file.StatusBar.validate() != nil {
		t.Fatalf("percent mode unmarshal = %+v, err=%v", file.StatusBar, file.StatusBar.validate())
	}

	if err := (statusBarSettings{Mode: statusBarModePercent}).validate(); err == nil {
		t.Fatal("percent mode without stocks should fail validation")
	}
	if err := (statusBarSettings{Mode: "invalid", Stocks: [2]market.Stock{bank}}).validate(); err == nil {
		t.Fatal("unknown status bar mode should fail validation")
	}
}

func TestStatusBarBadgeIconRendersHorizontalBadges(t *testing.T) {
	singleWhiteH := badgeWhiteHeight(t, [2]statusBarBadge{{text: "7.99", dir: 1, arrow: true}}, true)
	doubleWhiteH := badgeWhiteHeight(t, [2]statusBarBadge{{text: "7.99", dir: 1, arrow: true}, {text: "420.125", dir: -1, arrow: true}}, true)
	if singleWhiteH != doubleWhiteH || singleWhiteH < 16 {
		t.Fatalf("white glyph height single=%d double=%d, want equal large glyphs", singleWhiteH, doubleWhiteH)
	}

	withArrow, err := statusBarBadgeIcon([2]statusBarBadge{{text: "+1.14%", dir: 1, arrow: true}}, true)
	if err != nil {
		t.Fatal(err)
	}
	withoutArrow, err := statusBarBadgeIcon([2]statusBarBadge{{text: "+1.14%", dir: 1, arrow: false}}, true)
	if err != nil {
		t.Fatal(err)
	}
	imgWith, err := png.Decode(bytes.NewReader(withArrow))
	if err != nil {
		t.Fatal(err)
	}
	imgWithout, err := png.Decode(bytes.NewReader(withoutArrow))
	if err != nil {
		t.Fatal(err)
	}
	if imgWithout.Bounds().Dx() >= imgWith.Bounds().Dx() {
		t.Fatalf("percent badge without arrow (%d px) should be narrower than with arrow (%d px)", imgWithout.Bounds().Dx(), imgWith.Bounds().Dx())
	}

	for _, tc := range []struct {
		badges [2]statusBarBadge
		dark   bool
		count  int
	}{
		{[2]statusBarBadge{{text: "12345.6789", dir: 1, arrow: true}}, true, 1},
		{[2]statusBarBadge{{text: "+1.14%", dir: 1}}, true, 1},
		{[2]statusBarBadge{{text: "-10.00%", dir: -1}}, false, 1},
		{[2]statusBarBadge{{text: "0.00%", dir: 1, arrow: true}}, true, 1},
		{[2]statusBarBadge{{text: "—", dir: 0}}, true, 1},
		{[2]statusBarBadge{{text: "—", dir: 0}}, false, 1},
		{[2]statusBarBadge{{text: "7.99", dir: 1, arrow: true}, {text: "420.125", dir: -1, arrow: true}}, true, 2},
		{[2]statusBarBadge{{text: "+1.14%", dir: 1}, {text: "-1.18%", dir: -1}}, true, 2},
		{[2]statusBarBadge{{text: "12345.6789", dir: -1, arrow: true}, {text: "—", dir: 0}}, false, 2},
	} {
		data, err := statusBarBadgeIcon(tc.badges, tc.dark)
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
	data, err := statusBarBadgeIcon(badges, dark)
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
		StatusBar: statusBarSettings{Mode: statusBarModePrice, Stocks: [2]market.Stock{bank, hk}},
	}); err != nil {
		t.Fatal(err)
	}
	a.loadMenuBarState()
	if a.menuBar.status.Mode != statusBarModePrice || a.menuBar.status.Stocks != [2]market.Stock{bank, hk} {
		t.Fatalf("loadMenuBarState did not restore saved status bar settings: %+v", a.menuBar.status)
	}

	winBar := ui.TitleBar{Height: 32, Right: 138, Bottom: 32}
	view := ui.NewTester(a.view, windowWidth, windowHeight)
	view.SetTitleBar(winBar)

	// Icon mode: shows compact overview pill inside the Windows custom title bar.
	a.menuBar.status.Mode = statusBarModeIcon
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
	a.menuBar.status.Mode = statusBarModePrice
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

	// Percent mode: shows 1-2 live colored change-percent capsules cleanly inside the Windows title bar.
	a.menuBar.status.Mode = statusBarModePercent
	for _, size := range [][2]int{{windowWidth, windowHeight}, {minWindowWidth, minWindowHeight}} {
		view.SetSize(size[0], size[1])
		entry, ok := view.AccessByRole(ui.RoleButton, toolbarStatusLabel)
		if !ok || entry.Offscreen {
			t.Fatalf("percent-mode toolbar entry missing at %dx%d: %+v", size[0], size[1], entry)
		}
		if entry.Bounds.Y < 0 || entry.Bounds.Y+entry.Bounds.H > winBar.Bottom {
			t.Fatalf("percent-mode entry outside Windows title bar at %dx%d: bounds=%+v bar=%+v", size[0], size[1], entry.Bounds, winBar)
		}
		if entry.Bounds.X+entry.Bounds.W > float32(size[0])-winBar.Right-spaceSM+1 {
			t.Fatalf("percent-mode entry overlaps Windows caption buttons at %dx%d: %+v", size[0], size[1], entry.Bounds)
		}
		if !view.HasText("+1.14%") || !view.HasText("-1.15%") || slices.Contains(view.Texts(), "概览") {
			t.Fatalf("percent-mode entry texts unexpected at %dx%d: %q", size[0], size[1], view.Texts())
		}
	}

	// macOS keeps its native menu bar item without duplicating an in-window toolbar entry.
	view.SetTitleBar(ui.TitleBar{Height: 52, Left: 78, Bottom: 30})
	view.SetSize(windowWidth, windowHeight)
	if _, ok := view.AccessByRole(ui.RoleButton, toolbarStatusLabel); ok {
		t.Fatal("macOS title bar should not render duplicate Windows toolbar status entry")
	}
}

func TestTaskbarStatusBadgeScalingAndBGRA(t *testing.T) {
	for _, tc := range []struct {
		dpi  int
		want int
	}{
		{0, 24},
		{96, 24},
		{120, 30},
		{144, 36},
		{192, 48},
	} {
		if got := taskbarBadgeHeight(tc.dpi); got != tc.want {
			t.Fatalf("taskbarBadgeHeight(%d) = %d, want %d", tc.dpi, got, tc.want)
		}
	}

	for _, height := range []int{24, 30, 36, 48} {
		for _, tc := range []struct {
			badges [2]statusBarBadge
			dark   bool
			count  int
		}{
			{[2]statusBarBadge{{text: "7.99", dir: 1, arrow: true}}, true, 1},
			{[2]statusBarBadge{{text: "—", dir: 0}}, false, 1},
			{[2]statusBarBadge{{text: "+1.14%", dir: 1}, {text: "-1.18%", dir: -1}}, true, 2},
		} {
			img, err := renderStatusBarBadges(tc.badges, tc.dark, height)
			if err != nil {
				t.Fatalf("height=%d badges=%+v: %v", height, tc.badges, err)
			}
			frame := img.Bounds()
			if frame.Dy() != height {
				t.Fatalf("height=%d got Dy=%d", height, frame.Dy())
			}
			spans := horizontalOpaqueSpans(img)
			if len(spans) != tc.count {
				t.Fatalf("height=%d badges=%+v spans=%v, want %d", height, tc.badges, spans, tc.count)
			}
			for i, span := range spans {
				wantFill := color.NRGBAModel.Convert(statusBarFill(tc.badges[i].dir, tc.dark)).(color.NRGBA)
				var hasFill, hasWhite, hasGlyph bool
				for y := range frame.Dy() {
					for x := span[0]; x < span[1]; x++ {
						px := color.NRGBAModel.Convert(img.At(x, y)).(color.NRGBA)
						if px == wantFill {
							hasFill = true
						}
						if px == (color.NRGBA{R: 0xFF, G: 0xFF, B: 0xFF, A: 0xFF}) {
							hasWhite = true
						}
						if px.A == 0xFF && px.R >= 200 && px.G >= 200 && px.B >= 200 && px != wantFill {
							hasGlyph = true
						}
					}
				}
				if !hasFill || !hasGlyph || ((height >= 36 || tc.badges[i].text != "—") && !hasWhite) {
					t.Fatalf("height=%d badges=%+v pill %d: hasFill=%v hasWhite=%v hasGlyph=%v", height, tc.badges, i, hasFill, hasWhite, hasGlyph)
				}
			}
		}
	}

	pairImg, err := renderStatusBarBadges([2]statusBarBadge{
		{text: "7.99", dir: 1, arrow: true},
		{text: "420.125", dir: -1, arrow: true},
	}, true, 30)
	if err != nil {
		t.Fatal(err)
	}
	w, h := pairImg.Bounds().Dx(), pairImg.Bounds().Dy()
	bgra := taskbarBadgeBGRA(pairImg)
	if len(bgra) != w*h*4 {
		t.Fatalf("len(bgra) = %d, want %d", len(bgra), w*h*4)
	}
	for i := 0; i < len(bgra); i += 4 {
		b, g, r, a := bgra[i], bgra[i+1], bgra[i+2], bgra[i+3]
		if b > a || g > a || r > a {
			t.Fatalf("non-premultiplied BGRA pixel at %d: B=%d G=%d R=%d A=%d", i/4, b, g, r, a)
		}
	}

	spans := horizontalOpaqueSpans(pairImg)
	if len(spans) != 2 || spans[1][0] <= spans[0][1] {
		t.Fatalf("unexpected pair spans: %v", spans)
	}
	minY, maxY := h, 0
	var matchedFill bool
	for y := range h {
		for x := range w {
			off := (y*w + x) * 4
			px := pairImg.RGBAAt(x, y)
			if px.A != 0 {
				minY = min(minY, y)
				maxY = max(maxY, y+1)
				if px == statusGainFill && x >= spans[0][0] && x < spans[0][1] {
					if bgra[off] != statusGainFill.B || bgra[off+1] != statusGainFill.G ||
						bgra[off+2] != statusGainFill.R || bgra[off+3] != statusGainFill.A {
						t.Fatalf("BGRA ordering mismatch at (%d,%d): got=%v want=%v", x, y, bgra[off:off+4], statusGainFill)
					}
					matchedFill = true
				}
			}
		}
	}
	if !matchedFill {
		t.Fatal("did not verify any gain fill pixel in BGRA buffer")
	}
	for y := minY; y < maxY; y++ {
		for x := spans[0][1]; x < spans[1][0]; x++ {
			off := (y*w + x) * 4
			if bgra[off] != 0 || bgra[off+1] != 0 || bgra[off+2] != 0 || bgra[off+3] != 1 {
				t.Fatalf("gap pixel (%d,%d) = %v, want [0 0 0 1]", x, y, bgra[off:off+4])
			}
		}
	}
	for _, corner := range [][2]int{{0, 0}, {w - 1, 0}, {0, h - 1}, {w - 1, h - 1}} {
		off := (corner[1]*w + corner[0]) * 4
		if bgra[off+3] != 0 {
			t.Fatalf("outer corner %v alpha = %d, want 0", corner, bgra[off+3])
		}
	}

	singleImg, err := renderStatusBarBadges([2]statusBarBadge{{text: "—", dir: 0}}, true, 24)
	if err != nil {
		t.Fatal(err)
	}
	singleBGRA := taskbarBadgeBGRA(singleImg)
	sw, sh := singleImg.Bounds().Dx(), singleImg.Bounds().Dy()
	for _, corner := range [][2]int{{0, 0}, {sw - 1, 0}, {0, sh - 1}, {sw - 1, sh - 1}} {
		off := (corner[1]*sw + corner[0]) * 4
		if singleBGRA[off+3] != 0 {
			t.Fatalf("single-pill corner %v alpha = %d, want 0", corner, singleBGRA[off+3])
		}
	}
	for i := 3; i < len(singleBGRA); i += 4 {
		if singleBGRA[i] == 1 {
			t.Fatal("single pill should not produce alpha=1 bridge pixels")
		}
	}
}

func TestComputeTaskbarStatusBounds(t *testing.T) {
	cases := []struct {
		name   string
		in     taskbarLayoutInput
		want   image.Rectangle
		wantOK bool
	}{
		{
			name: "bottom LTR 100% DPI",
			in: taskbarLayoutInput{
				taskbar:   image.Rect(0, 1032, 1920, 1080),
				tray:      image.Rect(1720, 1032, 1920, 1080),
				monitor:   image.Rect(0, 0, 1920, 1080),
				badgeSize: image.Pt(140, 24),
				gap:       8,
			},
			want:   image.Rect(1572, 1044, 1712, 1068),
			wantOK: true,
		},
		{
			name: "bottom LTR 150% DPI",
			in: taskbarLayoutInput{
				taskbar:   image.Rect(0, 1548, 2880, 1620),
				tray:      image.Rect(2580, 1548, 2880, 1620),
				monitor:   image.Rect(0, 0, 2880, 1620),
				badgeSize: image.Pt(210, 36),
				gap:       12,
			},
			want:   image.Rect(2358, 1566, 2568, 1602),
			wantOK: true,
		},
		{
			name: "negative multi-monitor coordinates",
			in: taskbarLayoutInput{
				taskbar:   image.Rect(-1920, 1032, 0, 1080),
				tray:      image.Rect(-200, 1032, 0, 1080),
				monitor:   image.Rect(-1920, 0, 0, 1080),
				badgeSize: image.Pt(120, 24),
				gap:       8,
			},
			want:   image.Rect(-328, 1044, -208, 1068),
			wantOK: true,
		},
		{
			name: "top taskbar",
			in: taskbarLayoutInput{
				taskbar:   image.Rect(0, 0, 1920, 48),
				tray:      image.Rect(1720, 0, 1920, 48),
				monitor:   image.Rect(0, 0, 1920, 1080),
				badgeSize: image.Pt(120, 24),
				gap:       8,
			},
			want:   image.Rect(1592, 12, 1712, 36),
			wantOK: true,
		},
		{
			name: "RTL taskbar tray on left",
			in: taskbarLayoutInput{
				taskbar:   image.Rect(0, 1032, 1920, 1080),
				tray:      image.Rect(0, 1032, 200, 1080),
				monitor:   image.Rect(0, 0, 1920, 1080),
				badgeSize: image.Pt(120, 24),
				gap:       8,
			},
			want:   image.Rect(208, 1044, 328, 1068),
			wantOK: true,
		},
		{
			name: "auto-hide tucked 2px strip",
			in: taskbarLayoutInput{
				taskbar:   image.Rect(0, 1078, 1920, 1080),
				tray:      image.Rect(1720, 1078, 1920, 1080),
				monitor:   image.Rect(0, 0, 1920, 1080),
				badgeSize: image.Pt(120, 24),
				gap:       8,
			},
		},
		{
			name: "vertical taskbar",
			in: taskbarLayoutInput{
				taskbar:   image.Rect(0, 0, 64, 1080),
				tray:      image.Rect(0, 880, 64, 1080),
				monitor:   image.Rect(0, 0, 1920, 1080),
				badgeSize: image.Pt(120, 24),
				gap:       8,
			},
		},
		{
			name: "suppressed by fullscreen",
			in: taskbarLayoutInput{
				taskbar:    image.Rect(0, 1032, 1920, 1080),
				tray:       image.Rect(1720, 1032, 1920, 1080),
				monitor:    image.Rect(0, 0, 1920, 1080),
				badgeSize:  image.Pt(120, 24),
				gap:        8,
				suppressed: true,
			},
		},
		{
			name: "empty tray rect",
			in: taskbarLayoutInput{
				taskbar:   image.Rect(0, 1032, 1920, 1080),
				monitor:   image.Rect(0, 0, 1920, 1080),
				badgeSize: image.Pt(120, 24),
				gap:       8,
			},
		},
		{
			name: "narrow taskbar lacks room",
			in: taskbarLayoutInput{
				taskbar:   image.Rect(0, 1032, 260, 1080),
				tray:      image.Rect(160, 1032, 260, 1080),
				monitor:   image.Rect(0, 0, 260, 1080),
				badgeSize: image.Pt(160, 24),
				gap:       8,
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := computeTaskbarStatusBounds(tc.in)
			if ok != tc.wantOK || got != tc.want {
				t.Fatalf("computeTaskbarStatusBounds = (%v, %v), want (%v, %v)", got, ok, tc.want, tc.wantOK)
			}
		})
	}
}
