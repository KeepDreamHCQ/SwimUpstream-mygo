package market

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestWatchPersistsFavoriteAndOneShotRules(t *testing.T) {
	path := filepath.Join(t.TempDir(), "watch.json")
	watch, err := OpenWatch(path)
	if err != nil {
		t.Fatal(err)
	}
	defer watch.Close()
	stock := Stock{Code: "601288", Exchange: "SH", Name: "农业银行"}
	entry := WatchEntry{Stock: stock, Favorite: true}
	entry.Rules[AlertAbove] = PriceAlert{Target: 78_800}
	entry.Rules[AlertBelow] = PriceAlert{Target: 78_000}
	if err := watch.Update(entry); err != nil {
		t.Fatal(err)
	}
	if duplicate, err := OpenWatch(path); err == nil {
		duplicate.Close()
		t.Fatal("second writer opened the same watch file")
	}
	now := time.Date(2026, 11, 24, 14, 1, 30, 0, Beijing)
	valid := Quote{Last: MinuteQuote{At: now.Add(-time.Minute), Price: 78_800}}
	for _, invalid := range []Quote{
		{Last: MinuteQuote{At: now.Add(-3 * time.Minute), Price: 78_800}},
		{Last: MinuteQuote{At: now.AddDate(0, 0, -1), Price: 78_800}},
		{Last: MinuteQuote{At: now.Add(time.Minute), Price: 78_800}},
		{Last: MinuteQuote{At: valid.Last.At, Price: 0}},
	} {
		if hits := entry.ApplyQuote(now, invalid); len(hits) != 0 {
			t.Fatalf("invalid quote caused a hit: %+v", invalid)
		}
	}
	if hits := entry.ApplyQuote(now, valid); !slices.Equal(hits, []AlertID{{Kind: PriceRule, Direction: AlertAbove}}) {
		t.Fatalf("hits=%v, want upward", hits)
	}
	if err := watch.Update(entry); err != nil {
		t.Fatal(err)
	}
	if err := watch.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := OpenWatch(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	persisted := reopened.Entry(stock.Code)
	if !slices.Equal(reopened.Favorites(), []Stock{stock}) || persisted.Rules[AlertAbove].Hit == nil {
		t.Fatalf("did not restore favorite and hit: %+v", persisted)
	}
	if hits := persisted.ApplyQuote(now, valid); len(hits) != 0 {
		t.Fatal("rule fired again after restart")
	}
	persisted.Rules[AlertAbove].Hit = nil
	if hits := persisted.ApplyQuote(now, valid); !slices.Equal(hits, []AlertID{{Kind: PriceRule, Direction: AlertAbove}}) {
		t.Fatalf("rearmed rule did not fire: %+v", hits)
	}
	valid.Last.Price = 78_000
	if hits := persisted.ApplyQuote(now, valid); !slices.Equal(hits, []AlertID{{Kind: PriceRule, Direction: AlertBelow}}) {
		t.Fatalf("hits=%v, want downward", hits)
	}
}

func TestWatchOpeningPricePercentRulesAndCompatibility(t *testing.T) {
	path := filepath.Join(t.TempDir(), "watch.json")
	// Legacy watch.json without open_alerts must load cleanly.
	legacy := `[{"stock":{"stock_code":"601288","short_name":"农业银行","exchange":"SH"},"favorite":true,"price_alerts":[{"target":0},{"target":0}]}]`
	if err := os.WriteFile(path, []byte(legacy), 0o600); err != nil {
		t.Fatal(err)
	}
	watch, err := OpenWatch(path)
	if err != nil {
		t.Fatal(err)
	}
	defer watch.Close()
	entry := watch.Entry("601288")
	entry.Favorite = false
	entry.OpenRules[AlertAbove] = PriceAlert{Target: 50_000}  // +5.00%
	entry.OpenRules[AlertBelow] = PriceAlert{Target: 32_500}  // -3.25%
	if err := watch.Update(entry); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(watch.ActiveStocks(), []Stock{entry.Stock}) {
		t.Fatalf("active stocks=%v", watch.ActiveStocks())
	}

	// Reject invalid percentage precision or >=100% drop.
	for _, bad := range [2]PriceAlert{
		{Target: 50_050}, // 5.005%, >2 decimals
		{Target: 0},
	} {
		invalid := entry
		invalid.OpenRules[AlertAbove] = bad
		if bad.Target == 0 {
			invalid.OpenRules[AlertBelow] = PriceAlert{Target: 100 * PriceScale}
		}
		if err := watch.Update(invalid); err == nil {
			t.Fatalf("expected invalid open rule to fail: %+v", invalid.OpenRules)
		}
	}

	now := time.Date(2026, 11, 25, 10, 15, 0, 0, Beijing)
	at := now.Add(-30 * time.Second)
	// Missing open price does not trigger open-% rules.
	if hits := entry.ApplyQuote(now, Quote{Last: MinuteQuote{At: at, Price: 120_000}}); len(hits) != 0 {
		t.Fatalf("missing open triggered: %v", hits)
	}
	// +4.999% (10.4999 vs 10.0000) does not trigger +5.00%.
	if hits := entry.ApplyQuote(now, Quote{Open: 100_000, Last: MinuteQuote{At: at, Price: 104_999}}); len(hits) != 0 {
		t.Fatalf("below threshold triggered: %v", hits)
	}
	// Exact +5.00% triggers upward open rule and records Open on Hit.
	hits := entry.ApplyQuote(now, Quote{Open: 100_000, Last: MinuteQuote{At: at, Price: 105_000}})
	if !slices.Equal(hits, []AlertID{{Kind: OpenPercentRule, Direction: AlertAbove}}) ||
		entry.OpenRules[AlertAbove].Hit == nil || entry.OpenRules[AlertAbove].Hit.Open != 100_000 {
		t.Fatalf("upward open hit failed: hits=%v rule=%+v", hits, entry.OpenRules[AlertAbove])
	}
	// Exact -3.25% (9.6750 vs 10.0000) triggers downward open rule.
	hits = entry.ApplyQuote(now, Quote{Open: 100_000, Last: MinuteQuote{At: at, Price: 96_750}})
	if !slices.Equal(hits, []AlertID{{Kind: OpenPercentRule, Direction: AlertBelow}}) {
		t.Fatalf("downward open hit failed: hits=%v", hits)
	}
	if err := watch.Update(entry); err != nil {
		t.Fatal(err)
	}
	if len(watch.ActiveStocks()) != 0 {
		t.Fatalf("triggered rules remained active: %v", watch.ActiveStocks())
	}
	// Clearing all rules when not favorite deletes the entry.
	entry.OpenRules = [2]PriceAlert{}
	if err := watch.Update(entry); err != nil {
		t.Fatal(err)
	}
	if got := watch.Entry("601288"); got.Stock.Code != "" {
		t.Fatalf("empty entry not removed: %+v", got)
	}
}

func TestWatchPreviousClosePercentRulesAndValidation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "watch.json")
	// Existing watch.json with open_alerts but no percent_base must default to AlertBaseOpen.
	existing := `[{"stock":{"stock_code":"601288","short_name":"农业银行","exchange":"SH"},"price_alerts":[{"target":0},{"target":0}],"open_alerts":[{"target":50000,"hit":{"at":"2026-11-25T10:15:00+08:00","price":105000,"average":0,"open":100000}},{"target":0}]}]`
	if err := os.WriteFile(path, []byte(existing), 0o600); err != nil {
		t.Fatal(err)
	}
	watch, err := OpenWatch(path)
	if err != nil {
		t.Fatal(err)
	}
	defer watch.Close()
	loaded := watch.Entry("601288")
	if loaded.PercentBase != AlertBaseOpen || loaded.OpenRules[AlertAbove].Hit == nil ||
		loaded.HitBasePrice(*loaded.OpenRules[AlertAbove].Hit) != 100_000 {
		t.Fatalf("existing open alert failed to load with default base: %+v", loaded)
	}

	// Reject unknown percent base values.
	badBase := loaded
	badBase.PercentBase = PercentBase("high")
	if err := watch.Update(badBase); err == nil {
		t.Fatal("expected invalid percent_base to fail")
	}

	entry := WatchEntry{
		Stock:       loaded.Stock,
		PercentBase: AlertBasePreviousClose,
		OpenRules: [2]PriceAlert{
			AlertAbove: {Target: 50_000}, // +5.00%
			AlertBelow: {Target: 32_500}, // -3.25%
		},
	}
	if !entry.HasActivePercentRule() || !entry.HasActivePreviousCloseRule() || entry.HasActiveOpenRule() {
		t.Fatalf("unexpected active rule flags: percent=%v prev=%v open=%v",
			entry.HasActivePercentRule(), entry.HasActivePreviousCloseRule(), entry.HasActiveOpenRule())
	}
	if err := watch.Update(entry); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(watch.ActiveStocks(), []Stock{entry.Stock}) {
		t.Fatalf("active stocks=%v", watch.ActiveStocks())
	}

	now := time.Date(2026, 11, 25, 10, 15, 0, 0, Beijing)
	at := now.Add(-30 * time.Second)
	// Missing PreviousClose (even with Open present) does not trigger.
	if hits := entry.ApplyQuote(now, Quote{Open: 100_000, Last: MinuteQuote{At: at, Price: 120_000}}); len(hits) != 0 {
		t.Fatalf("missing previous close triggered: %v", hits)
	}
	// +4.999% vs PreviousClose does not trigger even though +16.6% vs Open.
	if hits := entry.ApplyQuote(now, Quote{Open: 90_000, PreviousClose: 100_000, Last: MinuteQuote{At: at, Price: 104_999}}); len(hits) != 0 {
		t.Fatalf("below previous-close threshold triggered: %v", hits)
	}
	// Exact +5.00% vs PreviousClose triggers even when Open is absent, and records PreviousClose on Hit.
	hits := entry.ApplyQuote(now, Quote{PreviousClose: 100_000, Last: MinuteQuote{At: at, Price: 105_000}})
	if !slices.Equal(hits, []AlertID{{Kind: OpenPercentRule, Direction: AlertAbove}}) ||
		entry.OpenRules[AlertAbove].Hit == nil ||
		entry.OpenRules[AlertAbove].Hit.PreviousClose != 100_000 ||
		entry.OpenRules[AlertAbove].Hit.Open != 0 {
		t.Fatalf("upward previous-close hit failed: hits=%v rule=%+v", hits, entry.OpenRules[AlertAbove])
	}
	// Exact -3.25% vs PreviousClose triggers downward rule.
	hits = entry.ApplyQuote(now, Quote{PreviousClose: 100_000, Last: MinuteQuote{At: at, Price: 96_750}})
	if !slices.Equal(hits, []AlertID{{Kind: OpenPercentRule, Direction: AlertBelow}}) {
		t.Fatalf("downward previous-close hit failed: hits=%v", hits)
	}
	if err := watch.Update(entry); err != nil {
		t.Fatal(err)
	}
	if err := watch.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := OpenWatch(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	persisted := reopened.Entry("601288")
	if persisted.PercentBase != AlertBasePreviousClose ||
		persisted.OpenRules[AlertAbove].Hit == nil ||
		persisted.HitBasePrice(*persisted.OpenRules[AlertAbove].Hit) != 100_000 {
		t.Fatalf("did not persist previous-close percent base and hit: %+v", persisted)
	}
}

func TestCalendarReadsBundled2026File(t *testing.T) {
	days, err := TradingDays(t.Context(), 2026)
	if err != nil {
		t.Fatal(err)
	}
	if len(days) < 220 || !slices.IsSorted(days) || !slices.Contains(days, "2026-11-24") ||
		slices.Contains(days, "2026-01-01") || slices.Contains(days, "2026-11-22") {
		t.Fatalf("unexpected 2026 calendar: %v", days)
	}
}
