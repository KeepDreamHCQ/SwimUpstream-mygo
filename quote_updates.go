package main

import (
	"time"

	"swimupstream/internal/market"
)

type quoteResult struct {
	quote market.Quote
	err   error
}

type listQuoteUpdate struct {
	quoteResult
	lists quoteLists
}

func mergeQuoteResult(instrument market.Instrument, previous, result quoteResult, requested bool) (quoteResult, bool) {
	if result.err == nil && !result.quote.MatchesCurrency(instrument) {
		result.err = market.ErrQuoteCurrency
	}
	if result.err != nil {
		if !requested || previous.err != nil && previous.err.Error() == result.err.Error() {
			return previous, false
		}
		previous.err = result.err
		return previous, true
	}
	latest := result.quote.Latest()
	if latest.Price <= 0 || latest.At.IsZero() {
		return previous, false
	}
	quote, changed := mergeQuote(previous.quote, result.quote)
	if previous.err != nil && (requested || !latest.At.Before(previous.quote.Latest().At)) {
		previous.err = nil
		changed = true
	}
	previous.quote = quote
	return previous, changed
}

func (p *portfolioPage) mergeQuote(instrument market.Instrument, result quoteResult, requested bool) bool {
	previous := quoteResult{quote: p.quotes[instrument], err: p.quoteErrors[instrument]}
	next, changed := mergeQuoteResult(instrument, previous, result, requested)
	if !changed {
		return false
	}
	if next.quote.Latest().Price > 0 {
		if p.quotes == nil {
			p.quotes = make(map[market.Instrument]market.Quote)
		}
		p.quotes[instrument] = next.quote
	}
	if next.err == nil {
		delete(p.quoteErrors, instrument)
	} else {
		if p.quoteErrors == nil {
			p.quoteErrors = make(map[market.Instrument]error)
		}
		p.quoteErrors[instrument] = next.err
	}
	return true
}

func (m *menuBar) mergeQuote(instrument market.Instrument, result quoteResult, requested bool) bool {
	next, changed := mergeQuoteResult(instrument, m.quotes[instrument], result, requested)
	if changed {
		if m.quotes == nil {
			m.quotes = make(map[market.Instrument]quoteResult)
		}
		m.quotes[instrument] = next
	}
	return changed
}

func (a *app) pruneMenuBarQuotes() {
	if len(a.menuBar.quotes) == 0 {
		return
	}
	current := make(map[market.Instrument]bool)
	if watch := a.market.watch; watch != nil {
		for _, stock := range watch.Favorites() {
			current[stock.Instrument()] = true
		}
	}
	for _, stock := range a.menuBar.status.Stocks {
		if stock.Code != "" {
			current[stock.Instrument()] = true
		}
	}
	for key := range a.menuBar.quotes {
		if !current[key] {
			delete(a.menuBar.quotes, key)
		}
	}
}

func (a *app) syncQuote(instrument market.Instrument, quote market.Quote, fetchedAt time.Time, skip *stockDetail) {
	if quote.Currency == "" {
		quote.Currency = instrument.Currency
	}
	updates := map[string]listQuoteUpdate{instrument.Code: {quoteResult: quoteResult{quote: quote}}}
	if a.applyQuoteUpdates(updates, fetchedAt, skip, true) {
		a.invalidateQuoteViews()
	}
}

func (a *app) applyQuoteUpdates(updates map[string]listQuoteUpdate, fetchedAt time.Time, skip *stockDetail, saveDetail bool) bool {
	if len(updates) == 0 {
		return false
	}
	p := &a.portfolio
	portfolioChanged := false
	for _, row := range p.snapshot.Rows {
		if update, ok := updates[row.Instrument.Code]; ok {
			if p.mergeQuote(row.Instrument, update.quoteResult, update.lists&holdingQuotes != 0) {
				portfolioChanged = true
			}
		}
	}
	if portfolioChanged && p.ledger != nil && p.ledgerError == "" {
		p.revalue(time.Now())
	}

	changed := portfolioChanged
	mergeMenuQuote := func(stock market.Stock, list quoteLists) {
		instrument := stock.Instrument()
		if update, ok := updates[instrument.Code]; ok {
			if a.menuBar.mergeQuote(instrument, update.quoteResult, update.lists&list != 0) {
				changed = true
			}
		}
	}
	if a.market.watch != nil {
		for _, stock := range a.market.watch.Favorites() {
			mergeMenuQuote(stock, favoriteQuotes)
		}
	}
	for _, stock := range a.menuBar.status.activeStocks() {
		mergeMenuQuote(stock, statusBarQuotes)
	}

	for _, d := range []*stockDetail{a.market.detail, a.favorites.detail, p.positions.detail} {
		if d == nil || d == skip {
			continue
		}
		instrument := d.stock.Instrument()
		if update, ok := updates[instrument.Code]; ok {
			previous := quoteResult{quote: d.quote.value, err: d.quote.err}
			next, updated := mergeQuoteResult(instrument, previous, update.quoteResult, false)
			if updated {
				d.quote.value, d.quote.err = next.quote, next.err
				if fetchedAt.After(d.quote.at) {
					d.quote.at = fetchedAt
				}
				if saveDetail {
					a.recordRealtimeQuote(d)
				}
				changed = true
			}
		}
	}
	return changed
}
