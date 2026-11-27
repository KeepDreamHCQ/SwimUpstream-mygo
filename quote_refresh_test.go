package main

import (
	"context"
	"errors"
	"maps"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/egoist/mygo/ui"
	"swimupstream/internal/market"
	"swimupstream/internal/portfolio"
)

func TestAutomaticQuoteScheduleFiltersEachMarket(t *testing.T) {
	a := newMenuBarFixture(t)
	mainland := market.SecurityByCode("601288")
	hongKong := market.SecurityByCode("0700.HK")
	hongKong.Currency = "HKD"
	for _, stock := range []market.Stock{mainland, hongKong} {
		if err := a.market.watch.Update(market.WatchEntry{Stock: stock, Favorite: true}); err != nil {
			t.Fatal(err)
		}
	}
	a.portfolio.snapshot.Rows = []portfolio.Row{
		{Instrument: mainland.Instrument(), Quantity: 100},
		{Instrument: hongKong.Instrument(), Quantity: 20},
		{Instrument: market.SecurityByCode("000001").Instrument(), Quantity: 0},
	}
	a.market.calendar = map[int]*marketRead[[]string]{2026: {
		at: time.Date(2026, 11, 25, 9, 30, 0, 0, market.Beijing), value: []string{"2026-11-25", "2026-12-24", "2026-12-25"},
	}}
	open := func(index, session int, now time.Time) bool {
		if index == mainlandQuotes {
			return a.quoteCalendarOpen(index, session, now)
		}
		switch now.In(market.Beijing).Format(time.DateOnly) {
		case "2026-12-24":
			return session == 0
		case "2026-12-25", "2027-01-04":
			return false
		}
		return true
	}
	for _, tc := range []struct {
		at       string
		expected []string
	}{
		{"2026-11-25 09:29:59", nil},
		{"2026-11-25 09:30:00", []string{"00700.HK", "601288"}},
		{"2026-11-25 11:30:00", []string{"00700.HK"}},
		{"2026-11-25 12:00:00", nil},
		{"2026-11-25 13:00:00", []string{"00700.HK", "601288"}},
		{"2026-11-25 15:00:00", []string{"00700.HK"}},
		{"2026-11-25 16:00:00", nil},
		{"2026-11-28 09:30:00", nil},
		{"2026-10-02 10:00:00", []string{"00700.HK"}},
		{"2026-12-24 11:59:59", []string{"00700.HK"}},
		{"2026-12-24 13:00:00", []string{"601288"}},
		{"2026-12-25 10:00:00", []string{"601288"}},
		{"2027-01-04 10:00:00", nil},
	} {
		t.Run(tc.at, func(t *testing.T) {
			now, err := time.ParseInLocation(time.DateTime, tc.at, market.Beijing)
			if err != nil {
				t.Fatal(err)
			}
			requests := a.listQuoteRequests(holdingQuotes|favoriteQuotes, true)
			requests, ends := activeQuoteRequests(requests, now.UTC(), open)
			var codes []string
			for _, request := range requests {
				code := request.instrument.Code
				codes = append(codes, code)
				if request.lists != holdingQuotes|favoriteQuotes || request.instrument.Currency != "" || !ends[quoteMarketIndex(code)].After(now) {
					t.Fatalf("invalid request for %s: %+v, ends %v", code, request, ends)
				}
			}
			if !slices.Equal(codes, tc.expected) {
				t.Fatalf("eligible securities = %v, want %v", codes, tc.expected)
			}
		})
	}
}

func TestListQuoteRefreshSkipsBusyTicksAndCoalescesManualRequests(t *testing.T) {
	var refresh listQuoteRefresh
	if !refresh.begin(0) || refresh.begin(0) || refresh.begin(holdingQuotes) || refresh.begin(favoriteQuotes) {
		t.Fatal("multiple automatic or manual quote rounds started together")
	}
	if pending := refresh.finish(); pending != holdingQuotes|favoriteQuotes {
		t.Fatalf("pending manual refresh = %v", pending)
	}
	if !refresh.begin(holdingQuotes|favoriteQuotes) || refresh.begin(0) || refresh.finish() != 0 || !refresh.begin(0) {
		t.Fatal("automatic ticks queued work or the next tick failed to start")
	}

	now := time.Date(2026, 11, 25, 9, 30, 0, 0, market.Beijing)
	if !refresh.retryCalendar(mainlandQuotes, now) || refresh.retryCalendar(mainlandQuotes, now.Add(55*time.Second)) ||
		!refresh.retryCalendar(hongKongQuotes, now.Add(55*time.Second)) || !refresh.retryCalendar(mainlandQuotes, now.Add(time.Minute)) {
		t.Fatal("calendar retries were not limited independently to once per minute")
	}
}

func TestAutomaticQuoteBatchStopsAtItsMarketClose(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		now := time.Now()
		requests := []listQuoteRequest{
			{instrument: market.SecurityByCode("601288").Instrument()},
			{instrument: market.SecurityByCode("00700.HK").Instrument()},
			{instrument: market.SecurityByCode("80700.HK").Instrument()},
		}
		ends := [2]time.Time{now.Add(-time.Second), now.Add(time.Second)}
		got := fetchAutomaticListQuotes(t.Context(), requests, ends, func(ctx context.Context, codes []string) map[string]market.QuoteResult {
			if !slices.Equal(codes, []string{"00700.HK", "80700.HK"}) {
				t.Errorf("requested closed market: %v", codes)
			}
			<-ctx.Done()
			return map[string]market.QuoteResult{
				"00700.HK": {Quote: market.Quote{Last: market.MinuteQuote{At: now, Price: 10_000}}},
				"80700.HK": {Err: ctx.Err()},
			}
		})
		if len(got) != 1 || got["00700.HK"].quote.Latest().Price != 10_000 {
			t.Fatalf("results at session close = %+v", got)
		}
	})
}

func TestCombinedManualQuoteRefreshDeduplicatesAndStillLoadsMinutesAfterHours(t *testing.T) {
	a := newMenuBarFixture(t)
	held := market.SecurityByCode("601288")
	favorite := market.SecurityByCode("000001")
	for _, stock := range []market.Stock{held, favorite} {
		if err := a.market.watch.Update(market.WatchEntry{Stock: stock, Favorite: true}); err != nil {
			t.Fatal(err)
		}
	}
	a.portfolio.snapshot.Rows = []portfolio.Row{{Instrument: held.Instrument(), Quantity: 100}}
	now := time.Date(2026, 11, 25, 19, 0, 0, 0, market.Beijing)
	requests := a.listQuoteRequests(holdingQuotes|favoriteQuotes, false)
	if active, _ := activeQuoteRequests(slices.Clone(requests), now, a.quoteCalendarOpen); len(active) != 0 {
		t.Fatalf("automatic requests after hours: %+v", active)
	}
	calls := make(map[string]int)
	var mu sync.Mutex
	reader := func(minutes bool) func(context.Context, market.Instrument) (market.Quote, error) {
		return func(_ context.Context, instrument market.Instrument) (market.Quote, error) {
			mu.Lock()
			calls[instrument.Code]++
			mu.Unlock()
			quote := market.Quote{Last: market.MinuteQuote{At: now, Price: 90_000}}
			if minutes {
				quote.Minutes = []market.MinuteQuote{quote.Last}
			}
			return quote, nil
		}
	}
	results := fetchManualListQuotes(t.Context(), requests, reader(false), reader(true))
	if !maps.Equal(calls, map[string]int{held.Code: 1, favorite.Code: 1}) || len(results[held.Code].quote.Minutes) != 1 ||
		len(results[favorite.Code].quote.Minutes) != 0 {
		t.Fatalf("manual refresh emitted %v, results %+v", calls, results)
	}
}

func TestListQuoteUpdatesKeepLastGoodPriceAndRespectHongKongCurrency(t *testing.T) {
	a := newMenuBarFixture(t)
	stock := market.SecurityByCode("601288")
	hk := market.SecurityByCode("00700.HK")
	hk.Currency = "HKD"
	for _, s := range []market.Stock{stock, hk} {
		if err := a.market.watch.Update(market.WatchEntry{Stock: s, Favorite: true}); err != nil {
			t.Fatal(err)
		}
	}
	wrongCurrency := hk.Instrument()
	wrongCurrency.Currency = "USD"
	a.portfolio.snapshot.Rows = []portfolio.Row{{Instrument: stock.Instrument(), Quantity: 100}, {Instrument: wrongCurrency, Quantity: 100}}
	now := time.Now().In(market.Beijing)
	previous := market.Quote{Open: 99_000, Last: market.MinuteQuote{At: now, Price: 100_000}}
	previous.Minutes = []market.MinuteQuote{previous.Last}
	a.portfolio.mergeQuote(stock.Instrument(), quoteResult{quote: previous}, true)
	a.menuBar.mergeQuote(stock.Instrument(), quoteResult{quote: previous}, true)
	a.portfolio.mergeQuote(wrongCurrency, quoteResult{quote: market.Quote{
		Currency: "USD", Last: market.MinuteQuote{At: now, Price: 2_000_000},
	}}, true)
	failed := errors.New("offline")
	if !a.applyQuoteUpdates(map[string]listQuoteUpdate{
		stock.Code: {quoteResult{err: failed}, holdingQuotes | favoriteQuotes},
		hk.Code: {quoteResult{quote: market.Quote{
			Currency: "HKD", Last: market.MinuteQuote{At: now, Price: 4_200_000},
		}}, holdingQuotes | favoriteQuotes},
	}, now, nil, false) {
		t.Fatal("quote updates did not change the displayed state")
	}
	if err := a.portfolio.quoteErrors[wrongCurrency]; !errors.Is(err, market.ErrQuoteCurrency) ||
		a.menuBar.quotes[hk.Instrument()].quote.Latest().Price != 4_200_000 || a.portfolio.quotes[wrongCurrency].Latest().Price != 2_000_000 {
		t.Fatalf("HK quote entered the wrong currency: %v, %+v", err, a.portfolio.quotes)
	}
	if a.portfolio.quoteErrors[stock.Instrument()] != failed || a.menuBar.quotes[stock.Instrument()].err != failed ||
		a.portfolio.quotes[stock.Instrument()].Latest().Price != 100_000 || a.menuBar.quotes[stock.Instrument()].quote.Latest().Price != 100_000 {
		t.Fatal("partial failure discarded a last good quote or its error")
	}
}

func TestListQuoteRefreshUpdatesMainWindowAndMenuBar(t *testing.T) {
	a := newMenuBarFixture(t)
	now := time.Now().In(market.Beijing)
	stock := market.Stock{Code: "601288", Name: "农业银行", Exchange: "SH"}
	instrument := stock.Instrument()
	if err := a.portfolio.ledger.Upsert(portfolio.Trade{
		Instrument: instrument, Name: stock.Name, At: now.AddDate(0, 0, -1), Side: portfolio.Buy, Quantity: 100, Price: 100_000,
	}); err != nil {
		t.Fatal(err)
	}
	if err := a.market.watch.Update(market.WatchEntry{Stock: stock, Favorite: true}); err != nil {
		t.Fatal(err)
	}
	a.portfolio.revalue(now)
	previous := market.Quote{Open: 100_000, PreviousClose: 100_000, Last: market.MinuteQuote{At: now, Price: 100_000}}
	previous.Minutes = []market.MinuteQuote{previous.Last}
	a.syncQuote(instrument, previous, now, nil)
	main := ui.NewTester(a.view, windowWidth, windowHeight)
	menu := ui.NewTester(a.menuBarView, menuBarWidth, menuBarMaxHeight)
	fresh := market.Quote{PreviousClose: 100_000, Last: market.MinuteQuote{At: now, Price: 121_200}}
	a.applyQuoteUpdates(map[string]listQuoteUpdate{stock.Code: {quoteResult{quote: fresh}, holdingQuotes | favoriteQuotes}}, now, nil, false)
	for _, size := range [][2]int{{windowWidth, windowHeight}, {minWindowWidth, minWindowHeight}} {
		main.SetSize(size[0], size[1])
		a.tab = portfolioTab
		main.Frame()
		if !main.HasText("1212.00") || !main.HasText("+212.00") {
			t.Fatalf("portfolio at %dx%d shows %q", size[0], size[1], main.Texts())
		}
		a.tab = favoritesTab
		main.Frame()
		if !main.HasText("+21.20%") {
			t.Fatalf("favorites at %dx%d shows %q", size[0], size[1], main.Texts())
		}
	}
	menu.Frame()
	if !menu.HasText("12.12") || !menu.HasText("+21.20%") || !menu.HasText("1212.00") {
		t.Fatalf("menu shows %q", menu.Texts())
	}
	if quote := a.portfolio.quotes[instrument]; len(quote.Minutes) != 1 || quote.Open != previous.Open {
		t.Fatalf("automatic quote discarded manual chart or open: %+v", quote)
	}
}
