package portfolio

import (
	"bytes"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"swimupstream/internal/market"
)

var (
	stock = market.Instrument{Kind: market.StockKind, Code: "000001"}
	etf   = market.Instrument{Kind: market.ETFKind, Code: "512880"}
	day   = time.Date(2025, time.May, 12, 10, 0, 0, 0, market.Beijing)
)

func testLedger(t *testing.T) *Ledger {
	t.Helper()
	ledger, err := Open(filepath.Join(t.TempDir(), "trades.json"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ledger.Close() })
	return ledger
}

func record(t *testing.T, ledger *Ledger, trades ...Trade) {
	t.Helper()
	for _, trade := range trades {
		if err := ledger.Upsert(trade); err != nil {
			t.Fatal(err)
		}
	}
}

func checkAmount(t *testing.T, label string, got *big.Rat, want string) {
	t.Helper()
	expected, ok := new(big.Rat).SetString(want)
	if !ok || got == nil || got.Cmp(expected) != 0 {
		t.Errorf("%s = %v, want %s", label, got, want)
	}
}

func TestSnapshotDilutedCostAndDailyCashFlows(t *testing.T) {
	ledger := testLedger(t)
	record(t, ledger,
		Trade{Instrument: stock, At: day.AddDate(0, 0, -1), Side: Buy, Quantity: 100, Price: 80_000},
		Trade{Instrument: stock, At: day, Side: Buy, Quantity: 50, Price: 110_000, Fee: 10_000},
		Trade{Instrument: stock, At: day.Add(time.Minute), Side: Sell, Quantity: 40, Price: 120_000, Fee: 10_000},
		Trade{Instrument: etf, At: day, Side: Buy, Quantity: 100, Price: 7_030, Fee: 100},
	)
	now := day.Add(time.Hour)
	snapshot, err := ledger.Snapshot(now.UTC(), map[market.Instrument]market.Quote{
		stock: {PreviousClose: 100_000, Minutes: []market.MinuteQuote{{At: now, Price: 120_000}}},
		etf:   {Minutes: []market.MinuteQuote{{At: now, Price: 7_500}}},
	})
	if err != nil || len(snapshot.Rows) != 2 {
		t.Fatalf("snapshot = %+v, %v", snapshot, err)
	}
	checkAmount(t, "total value", snapshot.Value, "1395")
	checkAmount(t, "day profit", snapshot.DayProfit, "252.69")
	checkAmount(t, "day return", snapshot.DayReturn, "25269/162131")
	for _, row := range snapshot.Rows {
		if row.Instrument == stock {
			if row.Quantity != 110 {
				t.Errorf("shares = %d, want 110", row.Quantity)
			}
			checkAmount(t, "unit cost", row.UnitCost, "436/55")
			checkAmount(t, "floating profit", row.Floating, "448")
			checkAmount(t, "return", row.Return, "56/109")
			checkAmount(t, "stock total profit", row.TotalProfit, "448")
			checkAmount(t, "stock day profit", row.DayProfit, "248")
			checkAmount(t, "weight", row.Weight, "1320/1395")
		} else {
			checkAmount(t, "ETF unit cost", row.UnitCost, "0.7031")
			checkAmount(t, "ETF total profit", row.TotalProfit, "4.69")
			checkAmount(t, "ETF day profit", row.DayProfit, "4.69")
			checkAmount(t, "ETF day return", row.DayReturn, "469/7031")
		}
	}
}

func TestSnapshotTotalProfitReplaysEarlierPositions(t *testing.T) {
	ledger := testLedger(t)
	record(t, ledger,
		Trade{Instrument: stock, At: day.AddDate(0, 0, -3), Side: Buy, Quantity: 10, Price: 100_000, Fee: 10_000},
		Trade{Instrument: stock, At: day.AddDate(0, 0, -2), Side: Sell, Quantity: 10, Price: 120_000, Fee: 10_000},
		Trade{Instrument: stock, At: day.AddDate(0, 0, -1), Side: Buy, Quantity: 10, Price: 200_000, Fee: 10_000},
	)
	quotes := map[market.Instrument]market.Quote{stock: {Last: market.MinuteQuote{At: day, Price: 220_000}}}
	checkRow := func(wantTotal, wantUnitCost, wantFloating string) {
		t.Helper()
		snapshot, err := ledger.Snapshot(day, quotes)
		if err != nil || len(snapshot.Rows) != 1 {
			t.Fatalf("snapshot = %+v, %v", snapshot, err)
		}
		checkAmount(t, "total profit", snapshot.Rows[0].TotalProfit, wantTotal)
		checkAmount(t, "unit cost", snapshot.Rows[0].UnitCost, wantUnitCost)
		checkAmount(t, "floating profit", snapshot.Rows[0].Floating, wantFloating)
	}
	checkRow("37", "20.1", "19")

	sale := ledger.Trades()[1]
	sale.Price = 130_000
	record(t, ledger, sale)
	checkRow("47", "20.1", "19")
	if err := ledger.Delete(sale.ID); err != nil {
		t.Fatal(err)
	}
	checkRow("138", "15.1", "138")
}

func TestSnapshotDilutedCostEdgeCases(t *testing.T) {
	t.Run("eastmoney holding cycle", func(t *testing.T) {
		ledger := testLedger(t)
		record(t, ledger,
			Trade{Instrument: stock, At: day.AddDate(0, 0, -3), Side: Buy, Quantity: 500, Price: 398_600, Fee: 52_000},
			Trade{Instrument: stock, At: day.AddDate(0, 0, -2), Side: Buy, Quantity: 500, Price: 419_000, Fee: 54_500},
			Trade{Instrument: stock, At: day.AddDate(0, 0, -1), Side: Sell, Quantity: 500, Price: 420_000, Fee: 159_500},
			Trade{Instrument: stock, At: day, Side: Buy, Quantity: 300, Price: 416_500, Fee: 51_200},
		)
		snapshot, err := ledger.Snapshot(day, map[market.Instrument]market.Quote{
			stock: {Last: market.MinuteQuote{At: day, Price: 417_700}},
		})
		if err != nil || len(snapshot.Rows) != 1 {
			t.Fatalf("snapshot = %+v, %v", snapshot, err)
		}
		row := snapshot.Rows[0]
		if row.Quantity != 800 {
			t.Fatalf("quantity = %d, want 800", row.Quantity)
		}
		checkAmount(t, "unit cost", row.UnitCost, "40.5084")
		checkAmount(t, "floating profit", row.Floating, "1009.28")
		checkAmount(t, "total profit", row.TotalProfit, "1009.28")
		checkAmount(t, "return", row.Return, "100928/3240672")
	})

	t.Run("zero diluted cost", func(t *testing.T) {
		ledger := testLedger(t)
		record(t, ledger,
			Trade{Instrument: stock, At: day.AddDate(0, 0, -1), Side: Buy, Quantity: 100, Price: 100_000},
			Trade{Instrument: stock, At: day, Side: Sell, Quantity: 50, Price: 200_000},
		)
		snapshot, err := ledger.Snapshot(day, map[market.Instrument]market.Quote{
			stock: {Last: market.MinuteQuote{At: day, Price: 250_000}},
		})
		if err != nil || len(snapshot.Rows) != 1 {
			t.Fatalf("snapshot = %+v, %v", snapshot, err)
		}
		row := snapshot.Rows[0]
		checkAmount(t, "unit cost", row.UnitCost, "0")
		checkAmount(t, "floating profit", row.Floating, "1250")
		checkAmount(t, "total profit", row.TotalProfit, "1250")
		if row.Return != nil {
			t.Errorf("return = %v, want nil when cost is zero", row.Return)
		}
	})

	t.Run("negative diluted cost", func(t *testing.T) {
		ledger := testLedger(t)
		record(t, ledger,
			Trade{Instrument: stock, At: day.AddDate(0, 0, -1), Side: Buy, Quantity: 100, Price: 100_000},
			Trade{Instrument: stock, At: day, Side: Sell, Quantity: 50, Price: 300_000},
		)
		snapshot, err := ledger.Snapshot(day, map[market.Instrument]market.Quote{
			stock: {Last: market.MinuteQuote{At: day, Price: 300_000}},
		})
		if err != nil || len(snapshot.Rows) != 1 {
			t.Fatalf("snapshot = %+v, %v", snapshot, err)
		}
		row := snapshot.Rows[0]
		checkAmount(t, "unit cost", row.UnitCost, "-10")
		checkAmount(t, "floating profit", row.Floating, "2000")
		checkAmount(t, "total profit", row.TotalProfit, "2000")
		if row.Return != nil {
			t.Errorf("return = %v, want nil when cost is negative", row.Return)
		}
	})
}

func TestSnapshotDoesNotCombineQuoteCurrencies(t *testing.T) {
	ledger := testLedger(t)
	hk := market.Instrument{Kind: market.StockKind, Code: "00700.HK", Currency: "HKD"}
	record(t, ledger,
		Trade{Instrument: stock, At: day, Side: Buy, Quantity: 10, Price: 100_000},
		Trade{Instrument: hk, At: day, Side: Buy, Quantity: 5, Price: 4_000_000},
	)
	now := day.Add(time.Minute)
	snapshot, err := ledger.Snapshot(now, map[market.Instrument]market.Quote{
		stock: {Last: market.MinuteQuote{At: now, Price: 110_000}},
		hk:    {Last: market.MinuteQuote{At: now, Price: 4_200_000}},
	})
	if err != nil || len(snapshot.Rows) != 2 || snapshot.Value != nil {
		t.Fatalf("mixed-currency snapshot: %+v, %v", snapshot, err)
	}
	checkAmount(t, "CNY value", snapshot.ByCurrency["CNY"].Value, "110")
	checkAmount(t, "HKD value", snapshot.ByCurrency["HKD"].Value, "2100")
	for _, row := range snapshot.Rows {
		checkAmount(t, row.Instrument.Code+" weight", row.Weight, "1")
		if row.Instrument == hk {
			checkAmount(t, "HKD total profit", row.TotalProfit, "100")
		} else {
			checkAmount(t, "CNY total profit", row.TotalProfit, "10")
		}
	}
}

func TestSnapshotClearedAndUnavailableQuotes(t *testing.T) {
	ledger := testLedger(t)
	record(t, ledger,
		Trade{Instrument: stock, At: day.AddDate(0, 0, -1), Side: Buy, Quantity: 100, Price: 90_000},
		Trade{Instrument: stock, At: day, Side: Sell, Quantity: 100, Price: 120_000, Fee: 10_000},
	)
	now := day.Add(time.Minute)
	quotes := map[market.Instrument]market.Quote{
		stock: {PreviousClose: 100_000, Minutes: []market.MinuteQuote{{At: now, Price: 120_000}}},
	}
	closed, err := ledger.Snapshot(now, quotes)
	if err != nil || len(closed.Rows) != 1 || closed.Rows[0].Quantity != 0 || closed.Rows[0].UnitCost != nil {
		t.Fatalf("closed snapshot = %+v, %v", closed, err)
	}
	checkAmount(t, "closed value", closed.Value, "0")
	checkAmount(t, "closed total profit", closed.Rows[0].TotalProfit, "299")
	checkAmount(t, "closed day profit", closed.DayProfit, "199")
	checkAmount(t, "closed day return", closed.DayReturn, "0.199")

	record(t, ledger, Trade{Instrument: etf, At: day, Side: Buy, Quantity: 50, Price: 7_030})
	partial, err := ledger.Snapshot(now, quotes)
	if err != nil || len(partial.Rows) != 2 || partial.Value != nil || partial.Floating != nil || partial.DayProfit != nil {
		t.Fatalf("partial snapshot = %+v, %v", partial, err)
	}
	for _, row := range partial.Rows {
		if row.Instrument == stock {
			checkAmount(t, "available row day profit", row.DayProfit, "199")
		} else if row.Value != nil || row.Weight != nil || row.TotalProfit != nil {
			t.Errorf("unquoted ETF row = %+v", row)
		}
	}
	quotes[etf] = market.Quote{PreviousClose: 6_900, Minutes: []market.MinuteQuote{{At: now, Price: 7_100}}}
	next, err := ledger.Snapshot(now.AddDate(0, 0, 1), quotes)
	if err != nil || len(next.Rows) != 1 || next.Rows[0].Instrument != etf || next.DayProfit != nil {
		t.Fatalf("next day snapshot = %+v, %v", next, err)
	}
	checkAmount(t, "last known market value", next.Value, "35.50")
	checkAmount(t, "total profit at last known price", next.Rows[0].TotalProfit, "0.35")
}

func TestSameDayRoundTripWithNoQuote(t *testing.T) {
	ledger := testLedger(t)
	record(t, ledger,
		Trade{Instrument: stock, At: day, Side: Buy, Quantity: 100, Price: 100_000},
		Trade{Instrument: stock, At: day, Side: Sell, Quantity: 100, Price: 99_000, Fee: 10_000},
	)
	snapshot, err := ledger.Snapshot(day, nil)
	if err != nil || len(snapshot.Rows) != 1 {
		t.Fatalf("snapshot = %+v, %v", snapshot, err)
	}
	checkAmount(t, "cash-only total profit", snapshot.Rows[0].TotalProfit, "-11")
	checkAmount(t, "cash-only day profit", snapshot.DayProfit, "-11")
	checkAmount(t, "cash-only day return", snapshot.DayReturn, "-0.011")
}

func TestLedgerLockReplayAndReopen(t *testing.T) {
	ledger := testLedger(t)
	buy := Trade{Instrument: stock, At: day, Side: Buy, Quantity: 100, Price: 101_000}
	sell := Trade{Instrument: stock, At: day, Side: Sell, Quantity: 75, Price: 105_000}
	if err := ledger.Upsert(sell); err == nil || !strings.Contains(err.Error(), "超过当时持仓") {
		t.Fatalf("sell with no buy = %v", err)
	}
	record(t, ledger, buy, sell)
	if second, err := Open(ledger.path); err == nil {
		second.Close()
		t.Fatal("second writer opened the ledger")
	}
	first := ledger.Trades()[0]
	if err := ledger.Delete(first.ID); err == nil {
		t.Fatal("removed buy that a later sell needs")
	}
	first.At = day.Add(time.Second)
	if err := ledger.Upsert(first); err == nil {
		t.Fatal("moved buy after its sell")
	}
	if got := ledger.Trades()[0].At; !got.Equal(day) {
		t.Fatalf("failed edit changed trade time to %v", got)
	}
	first.At, first.Quantity = day.AddDate(0, 0, -1), 90
	record(t, ledger, first)
	if err := ledger.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(ledger.path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	trades := reopened.Trades()
	if len(trades) != 2 || trades[0].Quantity != 90 || trades[0].ID != first.ID {
		t.Fatalf("reopened trades = %+v", trades)
	}
	if err := reopened.Delete(trades[1].ID); err != nil {
		t.Fatal(err)
	}
	if err := reopened.Delete(trades[0].ID); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(reopened.path)
	if err != nil || string(bytes.TrimSpace(data)) != "[]" {
		t.Fatalf("empty ledger = %s, %v", data, err)
	}
}

func TestLedgerPreservesInvalidFileAndFailedSave(t *testing.T) {
	path := filepath.Join(t.TempDir(), "trades.json")
	broken := []byte("{\"trades\": [")
	if err := os.WriteFile(path, broken, 0o600); err != nil {
		t.Fatal(err)
	}
	if ledger, err := Open(path); err == nil {
		ledger.Close()
		t.Fatal("opened corrupted ledger")
	}
	data, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(data, broken) {
		t.Fatalf("corrupted ledger changed to %q, %v", data, err)
	}

	ledger := testLedger(t)
	if err := os.Mkdir(ledger.path, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := ledger.Upsert(Trade{Instrument: stock, At: day, Side: Buy, Quantity: 1, Price: 10_000}); err == nil {
		t.Fatal("saved over directory")
	}
	if len(ledger.Trades()) != 0 {
		t.Fatal("failed save changed the in-memory ledger")
	}
}

func TestParseAmount(t *testing.T) {
	for _, example := range []struct {
		input  string
		digits int
		want   int64
	}{
		{"0.703", 4, 7030}, {" .25 ", 4, 2500}, {"1.25", 2, 12500}, {"0", 2, 0},
	} {
		got, err := ParseAmount(example.input, example.digits)
		if err != nil || got != example.want {
			t.Errorf("ParseAmount(%q) = %d, %v, want %d", example.input, got, err, example.want)
		}
	}
	for _, invalid := range []string{"", ".", "-0.25", "1e2", "NaN", "1.001", "9999999999999999"} {
		if _, err := ParseAmount(invalid, 2); err == nil {
			t.Errorf("accepted invalid fee %q", invalid)
		}
	}
}
