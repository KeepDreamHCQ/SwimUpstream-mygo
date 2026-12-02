package portfolio

import (
	"fmt"
	"math"
	"math/big"
	"sort"
	"time"

	"swimupstream/internal/market"
)

// Nil amounts and ratios mean that the required prices or denominator are missing.
type Row struct {
	Instrument  market.Instrument
	Name        string
	Quantity    int64
	UnitCost    *big.Rat
	Value       *big.Rat
	Floating    *big.Rat
	Return      *big.Rat
	TotalProfit *big.Rat
	DayProfit   *big.Rat
	DayReturn   *big.Rat
	Weight      *big.Rat
}

type Totals struct {
	Value     *big.Rat
	Floating  *big.Rat
	DayProfit *big.Rat
	DayReturn *big.Rat
}

type Snapshot struct {
	Rows []Row
	Totals
	ByCurrency map[string]Totals
}

func zeroTotals() Totals {
	return Totals{Value: new(big.Rat), Floating: new(big.Rat), DayProfit: new(big.Rat)}
}

type holding struct {
	name        string
	quantity    int64
	opening     int64
	cost        big.Rat
	netCashFlow big.Rat
	buys        big.Rat
	sells       big.Rat
	tradedToday bool
}

func replay(trades []Trade, dayStart time.Time) (map[market.Instrument]*holding, error) {
	holdings := make(map[market.Instrument]*holding)
	for _, trade := range trades {
		h := holdings[trade.Instrument]
		if h == nil {
			h = &holding{}
			holdings[trade.Instrument] = h
		}
		if trade.Name != "" {
			h.name = trade.Name
		}
		today := !dayStart.IsZero() && !trade.At.Before(dayStart)
		amount := total(trade.Quantity, trade.Price)
		fee := Yuan(trade.Fee)
		if trade.Side == Buy {
			if trade.Quantity > math.MaxInt64-h.quantity {
				return nil, fmt.Errorf("%s 的持仓数量超出范围", trade.Instrument.Code)
			}
			h.quantity += trade.Quantity
			amount.Add(amount, fee)
			h.cost.Add(&h.cost, amount)
			h.netCashFlow.Sub(&h.netCashFlow, amount)
			if today {
				h.buys.Add(&h.buys, amount)
			}
		} else {
			if trade.Quantity > h.quantity {
				return nil, fmt.Errorf("%s %s 的卖出数量 %d 超过当时持仓 %d",
					trade.Instrument.Code, trade.At.In(market.Beijing).Format(time.DateTime), trade.Quantity, h.quantity)
			}
			remaining := h.quantity - trade.Quantity
			h.quantity = remaining
			amount.Sub(amount, fee)
			if remaining == 0 {
				// Clearing the position closes the current diluted-cost cycle, matching broker statements.
				h.cost.SetInt64(0)
			} else {
				h.cost.Sub(&h.cost, amount)
			}
			h.netCashFlow.Add(&h.netCashFlow, amount)
			if today {
				h.sells.Add(&h.sells, amount)
			}
		}
		if today {
			h.tradedToday = true
		} else {
			h.opening = h.quantity
		}
	}
	return holdings, nil
}

func (l *Ledger) Snapshot(now time.Time, quotes map[market.Instrument]market.Quote) (Snapshot, error) {
	now = now.In(market.Beijing)
	dayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, market.Beijing)
	end := sort.Search(len(l.trades), func(i int) bool { return l.trades[i].At.After(now) })
	holdings, err := replay(l.trades[:end], dayStart)
	if err != nil {
		return Snapshot{}, err
	}
	snapshot := Snapshot{ByCurrency: make(map[string]Totals)}
	dayBasis := make(map[string]*big.Rat)
	for instrument, h := range holdings {
		if h.quantity == 0 && !h.tradedToday {
			continue
		}
		quote := quotes[instrument]
		latest := quote.Latest()
		row := Row{Instrument: instrument, Name: h.name, Quantity: h.quantity}
		row.Value = total(h.quantity, latest.Price)
		row.Floating = subtract(row.Value, &h.cost)
		row.Return = ratio(row.Floating, &h.cost)
		row.TotalProfit = sum(row.Value, &h.netCashFlow)
		if h.quantity > 0 {
			row.UnitCost = new(big.Rat).Quo(&h.cost, big.NewRat(h.quantity, 1))
		}
		var previousClose, todayPrice int64
		if !latest.At.Before(dayStart) && latest.At.Before(dayStart.AddDate(0, 0, 1)) {
			previousClose, todayPrice = quote.PreviousClose, latest.Price
		}
		openingValue := total(h.opening, previousClose)
		closingValue := total(h.quantity, todayPrice)
		basis := sum(openingValue, &h.buys)
		row.DayProfit = subtract(sum(closingValue, &h.sells), basis)
		row.DayReturn = ratio(row.DayProfit, basis)
		currency := instrument.CurrencyCode()
		totals, exists := snapshot.ByCurrency[currency]
		if !exists {
			totals, dayBasis[currency] = zeroTotals(), new(big.Rat)
		}
		totals.Value = sum(totals.Value, row.Value)
		totals.Floating = sum(totals.Floating, row.Floating)
		totals.DayProfit = sum(totals.DayProfit, row.DayProfit)
		dayBasis[currency] = sum(dayBasis[currency], basis)
		snapshot.ByCurrency[currency] = totals
		snapshot.Rows = append(snapshot.Rows, row)
	}
	if len(snapshot.ByCurrency) == 0 {
		snapshot.Totals = zeroTotals()
	}
	for currency, totals := range snapshot.ByCurrency {
		totals.DayReturn = ratio(totals.DayProfit, dayBasis[currency])
		snapshot.ByCurrency[currency] = totals
		if len(snapshot.ByCurrency) == 1 {
			snapshot.Totals = totals
		}
	}
	for i := range snapshot.Rows {
		row := &snapshot.Rows[i]
		row.Weight = ratio(row.Value, snapshot.ByCurrency[row.Instrument.CurrencyCode()].Value)
		if row.Quantity == 0 {
			row.Weight = new(big.Rat)
		}
	}
	return snapshot, nil
}

// A zero share count is worth zero even when the price is unavailable.
func total(quantity, price int64) *big.Rat {
	if quantity > 0 && price <= 0 {
		return nil
	}
	return new(big.Rat).Mul(Yuan(price), big.NewRat(quantity, 1))
}

func sum(a, b *big.Rat) *big.Rat {
	if a == nil || b == nil {
		return nil
	}
	return new(big.Rat).Add(a, b)
}

func subtract(a, b *big.Rat) *big.Rat {
	if a == nil || b == nil {
		return nil
	}
	return new(big.Rat).Sub(a, b)
}

func ratio(amount, basis *big.Rat) *big.Rat {
	if amount == nil || basis == nil || basis.Sign() <= 0 {
		return nil
	}
	return new(big.Rat).Quo(amount, basis)
}
