package main

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"swimupstream/internal/market"
)

const listQuoteInterval = 5 * time.Second

type quoteLists uint8

const (
	holdingQuotes quoteLists = 1 << iota
	favoriteQuotes
	statusBarQuotes
)

const (
	mainlandQuotes = iota
	hongKongQuotes
)

type listQuoteRefresh struct {
	running       bool
	pendingManual quoteLists
	calendarRetry [2]time.Time
	hkCalendar    marketRead[market.HongKongCalendar]
}

func (r *listQuoteRefresh) begin(manual quoteLists) bool {
	if r.running {
		r.pendingManual |= manual
		return false
	}
	r.running = true
	return true
}

func (r *listQuoteRefresh) finish() quoteLists {
	pending := r.pendingManual
	r.running, r.pendingManual = false, 0
	return pending
}

func (r *listQuoteRefresh) retryCalendar(index int, now time.Time) bool {
	if now.Before(r.calendarRetry[index]) {
		return false
	}
	r.calendarRetry[index] = now.Add(time.Minute)
	return true
}

type listQuoteRequest struct {
	instrument market.Instrument
	lists      quoteLists
}

func (a *app) listQuoteRequests(lists quoteLists, openPositionsOnly bool) []listQuoteRequest {
	var requests []listQuoteRequest
	byCode := make(map[string]int)
	add := func(instrument market.Instrument, list quoteLists) {
		if stock := market.SecurityByCode(instrument.Code); stock.Code != "" {
			// Query by exchange code. The returned currency is checked for each local record.
			instrument = stock.Instrument()
		}
		if index, ok := byCode[instrument.Code]; ok {
			requests[index].lists |= list
			return
		}
		byCode[instrument.Code] = len(requests)
		requests = append(requests, listQuoteRequest{instrument, list})
	}
	if lists&holdingQuotes != 0 && a.portfolio.ledgerError == "" {
		for _, row := range a.portfolio.snapshot.Rows {
			if !openPositionsOnly || row.Quantity > 0 {
				add(row.Instrument, holdingQuotes)
			}
		}
	}
	if lists&favoriteQuotes != 0 && a.market.watch != nil {
		for _, stock := range a.market.watch.Favorites() {
			add(stock.Instrument(), favoriteQuotes)
		}
	}
	if lists&statusBarQuotes != 0 {
		for _, stock := range a.menuBar.status.activeStocks() {
			add(stock.Instrument(), statusBarQuotes)
		}
	}
	slices.SortFunc(requests, func(a, b listQuoteRequest) int {
		return strings.Compare(a.instrument.Code, b.instrument.Code)
	})
	return requests
}

func (a *app) startListQuoteRefresh() {
	go func() {
		ticker := time.NewTicker(listQuoteInterval)
		defer ticker.Stop()
		for {
			select {
			case <-a.ctx.Done():
				return
			case <-ticker.C:
				mygo.RunOnMain(func() { a.pollListQuotes(time.Now()) })
			}
		}
	}()
}

func (a *app) pollListQuotes(now time.Time) {
	if a.window == nil || a.ctx.Err() != nil || a.listRefresh.running {
		return
	}
	if a.portfolio.ledger != nil && a.portfolio.ledgerError == "" &&
		a.portfolio.date != now.In(market.Beijing).Format(time.DateOnly) {
		a.portfolio.revalue(now)
		a.invalidateQuoteViews()
	}
	requests := a.listQuoteRequests(holdingQuotes|favoriteQuotes|statusBarQuotes, true)
	requests, ends := activeQuoteRequests(requests, now, a.quoteCalendarOpen)
	a.runListQuoteRound(0, requests, func(ctx context.Context) map[string]quoteResult {
		return fetchAutomaticListQuotes(ctx, requests, ends, a.data.LatestQuotes)
	})
}

func activeQuoteRequests(requests []listQuoteRequest, now time.Time, isOpen func(int, int, time.Time) bool) ([]listQuoteRequest, [2]time.Time) {
	var checked [2]bool
	var ends [2]time.Time
	requests = slices.DeleteFunc(requests, func(request listQuoteRequest) bool {
		code := request.instrument.Code
		index := quoteMarketIndex(code)
		if !checked[index] {
			checked[index] = true
			if session, end := quoteSessionEnd(code, now); !end.IsZero() && isOpen(index, session, now) {
				ends[index] = end
			}
		}
		return ends[index].IsZero()
	})
	return requests, ends
}

func quoteMarketIndex(code string) int {
	if market.IsHongKong(code) {
		return hongKongQuotes
	}
	return mainlandQuotes
}

func quoteSessionEnd(code string, now time.Time) (int, time.Time) {
	now = now.In(market.Beijing)
	if now.Weekday() != time.Saturday && now.Weekday() != time.Sunday {
		midnight := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, market.Beijing)
		for session, bounds := range market.SessionBounds(code) {
			open := midnight.Add(time.Duration(bounds[0]) * time.Minute)
			end := midnight.Add(time.Duration(bounds[1]) * time.Minute)
			if !now.Before(open) && now.Before(end) {
				return session, end
			}
		}
	}
	return -1, time.Time{}
}

func (a *app) quoteCalendarOpen(index, session int, now time.Time) bool {
	r := &a.listRefresh
	now = now.In(market.Beijing)
	if index == hongKongQuotes {
		slot := &r.hkCalendar
		sessions, known := slot.value.Sessions(now)
		if (!known || !sameBeijingDay(slot.at, now)) && a.window != nil && !slot.busy() && r.retryCalendar(index, now) {
			readMarket(a, a.ctx, slot, a.data.HongKongCalendar, nil)
		}
		return known && sessions[session]
	}
	calendar := a.market.calendar[now.Year()]
	if (calendar == nil || !fixedFresh(calendar.at, now, calendarMaxAge)) && a.window != nil &&
		(calendar == nil || !calendar.busy()) && r.retryCalendar(index, now) {
		a.loadCalendar(now.Year())
		calendar = a.market.calendar[now.Year()]
	}
	if calendar == nil || calendar.at.IsZero() {
		return false
	}
	_, trading := slices.BinarySearch(calendar.value, now.Format(time.DateOnly))
	return trading
}

func (a *app) refreshListQuotes(lists quoteLists) {
	if lists&holdingQuotes != 0 {
		if err := a.portfolio.openLedger(); err != nil {
			a.portfolio.ledgerError = err.Error()
		} else {
			a.portfolio.revalue(time.Now())
		}
	}
	if lists&(favoriteQuotes|statusBarQuotes) != 0 {
		a.pruneMenuBarQuotes()
	}
	defer a.invalidateQuoteViews()
	if a.window == nil || a.ctx.Err() != nil {
		return
	}
	requests := a.listQuoteRequests(lists, false)
	a.runListQuoteRound(lists, requests, func(ctx context.Context) map[string]quoteResult {
		return fetchManualListQuotes(ctx, requests, a.data.LatestQuoteWithOpen, a.data.IntradayWithOpen)
	})
}

func (a *app) runListQuoteRound(manual quoteLists, requests []listQuoteRequest, fetch func(context.Context) map[string]quoteResult) {
	if len(requests) == 0 || !a.listRefresh.begin(manual) {
		return
	}
	var requested quoteLists
	for _, request := range requests {
		requested |= request.lists
	}
	a.portfolio.refreshing = manual&requested&holdingQuotes != 0
	a.menuBar.refreshing = manual&requested&favoriteQuotes != 0
	go func() {
		results := fetch(a.ctx)
		if a.ctx.Err() != nil {
			return
		}
		mygo.RunOnMain(func() {
			if a.ctx.Err() != nil {
				return
			}
			updates := make(map[string]listQuoteUpdate, len(results))
			for _, request := range requests {
				if result, ok := results[request.instrument.Code]; ok {
					updates[request.instrument.Code] = listQuoteUpdate{result, request.lists}
				}
			}
			a.portfolio.refreshing, a.menuBar.refreshing = false, false
			pending := a.listRefresh.finish()
			if a.applyQuoteUpdates(updates, time.Now(), nil, manual != 0) || manual != 0 {
				a.invalidateQuoteViews()
			}
			if pending != 0 {
				a.refreshListQuotes(pending)
			}
		})
	}()
}

func fetchAutomaticListQuotes(ctx context.Context, requests []listQuoteRequest, ends [2]time.Time, query func(context.Context, []string) map[string]market.QuoteResult) map[string]quoteResult {
	var codes [2][]string
	for _, request := range requests {
		code := request.instrument.Code
		index := quoteMarketIndex(code)
		codes[index] = append(codes[index], code)
	}
	var responses [2]map[string]market.QuoteResult
	var workers sync.WaitGroup
	for index, symbols := range codes {
		if len(symbols) == 0 {
			continue
		}
		workers.Go(func() {
			session, cancel := context.WithDeadline(ctx, ends[index])
			defer cancel()
			if session.Err() != nil {
				return
			}
			rows := query(session, symbols)
			if session.Err() != nil {
				for code, result := range rows {
					if errors.Is(result.Err, context.DeadlineExceeded) || errors.Is(result.Err, context.Canceled) {
						delete(rows, code)
					}
				}
			}
			responses[index] = rows
		})
	}
	workers.Wait()
	results := make(map[string]quoteResult, len(requests))
	for _, response := range responses {
		for code, result := range response {
			results[code] = quoteResult{quote: result.Quote, err: result.Err}
		}
	}
	return results
}

func fetchManualListQuotes(ctx context.Context, requests []listQuoteRequest, latest, intraday func(context.Context, market.Instrument) (market.Quote, error)) map[string]quoteResult {
	responses := make([]quoteResult, len(requests))
	var queries sync.WaitGroup
	workers := min(3, len(requests))
	for start := range workers {
		queries.Go(func() {
			for i := start; i < len(requests) && ctx.Err() == nil; i += workers {
				request := requests[i]
				query := latest
				if request.lists&holdingQuotes != 0 {
					query = intraday
				}
				responses[i].quote, responses[i].err = query(ctx, request.instrument)
			}
		})
	}
	queries.Wait()
	results := make(map[string]quoteResult, len(requests))
	for i, request := range requests {
		results[request.instrument.Code] = responses[i]
	}
	return results
}

func (a *app) invalidateQuoteViews() {
	a.menuBar.updateStatusItem()
	a.menuBar.invalidate()
	if a.window != nil {
		a.window.Invalidate()
	}
}
