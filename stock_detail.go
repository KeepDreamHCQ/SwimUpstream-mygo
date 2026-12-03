package main

import (
	"context"
	"fmt"
	"math"
	"math/big"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"swimupstream/internal/market"
	"swimupstream/internal/portfolio"
)

const (
	trendSection = iota
	sectorSection
	flowSection
	billboardSection
	hotRankSection
	limitUpSection
	overviewSection
)

var stockSections = [...]string{"行情走势", "板块分析", "资金分析", "龙虎榜", "热度排名", "涨停分析", "概览"}

type stockDetail struct {
	stock        market.Stock
	scope        context.Context
	cancel       context.CancelFunc
	tab          int
	security     marketRead[market.Stock]
	quote        marketRead[market.Quote]
	quoteMeta    marketRead[market.QuoteMeta]
	raw          marketRead[[]market.Bar]
	dayQuote     *cachedDayQuote
	intraday     marketRead[cachedIntraday]
	wantMinutes  bool
	sectors      marketRead[[]market.Sector]
	plate        marketRead[market.PlateAnalysis]
	plateAll     bool
	flows        marketRead[[]market.Flow]
	fund         marketRead[market.FundAnalysis]
	dailyFlow    marketRead[[]market.FundDailyPoint]
	fundChartCur [3]int
	report       marketRead[*market.Report]
	overview     marketRead[market.OverviewData]
	notices      marketRead[[]market.StockNotice]
	billboard    map[string]*marketRead[market.Billboard]
	billDates    marketRead[[]market.BillboardHistoryDate]
	stockBill    map[string]*marketRead[market.StockBillboard]
	billDate     string
	billRangeIdx int
	billSeatSide int
	hotRank      marketRead[market.StockHotRank]
	hotRange     int // 0=30d, 1=90d, 2=all
	hotCursor    int
	limitUps     marketRead[[]market.LimitUpRecord]
	limitLookback int
	limitCursor  int

	overviewTab         int // 0..4
	overviewBizExpanded bool
	overviewRevPeriod   int
	overviewRevType     string
	overviewFinMetric   int
	overviewHolderTab   int
	overviewChartCur    [4]int

	tables      [len(stockSections)]ui.ListState
	seats       ui.ListState
	notice      string
	actionError error

	period             int
	adjust             market.Adjustment
	indicators         chartIndicators
	charts             map[chartChoice]*marketRead[chartData]
	minutes            marketRead[[len(chartPeriods)]chartData]
	oneMinute          marketRead[chartData]
	candleZoom         candleZoom
	cursor             int
	showSHIndex        bool
	showMainFlow       bool
	indicatorMenuOpen  bool
	orderBookCollapsed bool
	orderBookMode      int // 0=volume, 1=amount

	// Penetration overlays
	replayOpen   bool
	replayDate   string
	replay       marketRead[market.HistoryIntraday]
	replayCursor int

	boardOpen    bool
	boardCode    string
	boardName    string
	boardMembers marketRead[[]market.BoardMember]
	boardTable   ui.ListState

	seatOpen   bool
	seatOrgID  string
	seatName   string
	seatPage   int
	seatDetail marketRead[market.SeatDetail]
	seatTable  ui.ListState

	tradesOpen  bool
	tradesTable ui.ListState

	priceAlertEditor
}

func newStockDetail(stock market.Stock) *stockDetail {
	return &stockDetail{
		stock:            stock,
		charts:           make(map[chartChoice]*marketRead[chartData]),
		billboard:        make(map[string]*marketRead[market.Billboard]),
		stockBill:        make(map[string]*marketRead[market.StockBillboard]),
		limitLookback:    20,
		hotCursor:        -1,
		limitCursor:      -1,
		replayCursor:     -1,
		fundChartCur:     [3]int{-1, -1, -1},
		overviewChartCur: [4]int{-1, -1, -1, -1},
	}
}

func visibleSections(stock market.Stock) []int {
	if stock.Exchange == "HK" {
		return []int{trendSection, flowSection, overviewSection}
	}
	if stock.Instrument().Kind == market.ETFKind {
		return []int{trendSection}
	}
	return []int{trendSection, sectorSection, flowSection, billboardSection, hotRankSection, limitUpSection, overviewSection}
}

func (d *stockDetail) needsCurrency() bool {
	return d.stock.Exchange == "HK" && !market.ValidCurrency(d.stock.Currency)
}

func (d *stockDetail) activeOrderBook() *market.OrderBook {
	if d.quote.value.OrderBook.Valid() {
		return d.quote.value.OrderBook
	}
	if d.quoteMeta.value.OrderBook.Valid() {
		return d.quoteMeta.value.OrderBook
	}
	return nil
}

func (a *app) rawDailyBars(ctx context.Context, code string, now time.Time) ([]market.Bar, error) {
	return a.data.Series(ctx, code, market.Day, market.Unadjusted, now.In(market.Beijing).AddDate(0, 0, -45), now)
}

func (a *app) loadStockHeader(d *stockDetail, raw bool) {
	now := time.Now()
	code := d.stock.Code
	if d.stock.Exchange == "HK" && (d.needsCurrency() || !a.detailCache.stockFresh(code, now)) {
		readMarket(a, d.scope, &d.security, func(ctx context.Context) (market.Stock, error) {
			return a.data.HongKongStock(ctx, code)
		}, func() {
			if d.security.err == nil {
				if d.stock.Listed != "" && d.security.value.Listed == "" {
					d.security.value.Listed = d.stock.Listed
				}
				d.stock = d.security.value
				a.detailCache.saveStockInfo(code, d.stock, d.security.at)
			}
		})
	}
	a.refreshStockRealtime(d, raw)
	a.loadQuoteMeta(d, raw)
	if d.stock.Exchange != "HK" && d.stock.Instrument().Kind != market.ETFKind {
		a.loadPlate(d, false)
	}
}

func (a *app) refreshStockRealtime(d *stockDetail, raw bool) {
	withMinutes := d.tab == trendSection && d.period == intradayChart
	a.loadStockQuote(d, true, withMinutes, raw)
	if withMinutes && d.showSHIndex {
		a.loadShanghaiIndex(intradayChart, true)
	}
	if withMinutes && d.showMainFlow {
		a.loadMainFlow(d, true)
	}
}

func (a *app) loadQuoteMeta(d *stockDetail, force bool) {
	stock := d.stock
	stale := force || !sessionFresh(stock.Code, d.quoteMeta.at, time.Now(), quoteMetaMaxAge, sessionCacheMaxAge)
	readSection(a, d.scope, &d.quoteMeta, stale, func(ctx context.Context) (market.QuoteMeta, error) {
		return a.data.QuoteMeta(ctx, stock)
	}, func(meta market.QuoteMeta, at time.Time) {
		a.detailCache.saveQuoteMeta(stock.Code, meta, at)
	})
}

func (a *app) loadStockRaw(d *stockDetail) {
	code := d.stock.Code
	readMarket(a, d.scope, &d.raw, func(ctx context.Context) ([]market.Bar, error) {
		return a.rawDailyBars(ctx, code, time.Now())
	}, func() {
		if d.raw.err == nil {
			a.recordRealtimeQuote(d)
		}
	})
}

func (a *app) loadStockQuote(d *stockDetail, force, withMinutes, raw bool) {
	if withMinutes {
		d.wantMinutes = true
	}
	needMinutes := withMinutes && len(d.quote.value.Minutes) == 0
	if !force && !d.quote.at.IsZero() && !needMinutes {
		return
	}
	instrument, previousQuote := d.stock.Instrument(), d.quote.value
	readMarket(a, d.scope, &d.quote, func(ctx context.Context) (market.Quote, error) {
		var quote market.Quote
		var err error
		if withMinutes {
			quote, err = a.data.Intraday(ctx, instrument)
		} else {
			quote, err = a.data.LatestQuote(ctx, instrument)
		}
		if err != nil {
			return quote, err
		}
		merged, _ := mergeQuote(previousQuote, quote)
		return merged, nil
	}, func() {
		if d.quote.err == nil {
			if known := a.knownQuote(d.stock.Instrument(), d); known.Latest().Price > 0 {
				d.quote.value, _ = mergeQuote(known, d.quote.value)
			}
			a.recordRealtimeQuote(d)
			a.syncQuote(d.stock.Instrument(), d.quote.value, d.quote.at, d)
		}
		if (d.quote.err != nil || d.quote.value.High <= 0 || d.quote.value.Low <= 0) && (raw || len(d.raw.value) == 0) {
			a.loadStockRaw(d)
		}
		if d.wantMinutes && len(d.quote.value.Minutes) == 0 && d.quote.err == nil && d.quote.value.MinuteError == nil {
			a.loadStockQuote(d, true, true, raw)
		}
	})
}

func (a *app) recordRealtimeQuote(d *stockDetail) {
	now := time.Now()
	code := d.stock.Code
	if len(d.quote.value.Minutes) > 0 && !d.quote.at.IsZero() {
		value := cachedIntraday{
			PreviousClose: d.quote.value.PreviousClose,
			Minutes:       slices.Clone(d.quote.value.Minutes),
		}
		d.intraday = marketRead[cachedIntraday]{value: value, at: d.quote.at}
		a.detailCache.saveIntraday(code, value, d.quote.at)
	}
	summary := quoteSummary(d.quote.value, d.raw.value)
	if summary.at.IsZero() {
		return
	}
	date := summary.at.In(market.Beijing).Format(time.DateOnly)
	day := cachedDayQuote{
		Date:          date,
		At:            now,
		Open:          summary.open,
		PreviousClose: summary.previous,
		Volume:        summary.volume,
		Amount:        summary.amount,
		Turnover:      summary.turnover,
	}
	if prev := d.dayQuote; prev != nil && prev.Date == date {
		if day.Open == nil {
			day.Open = prev.Open
		}
		if day.PreviousClose == nil {
			day.PreviousClose = prev.PreviousClose
		}
		if day.Volume == nil {
			day.Volume = prev.Volume
		}
		if day.Amount == nil {
			day.Amount = prev.Amount
		}
		if day.Turnover == nil {
			day.Turnover = prev.Turnover
		}
	}
	if day.Open == nil && day.PreviousClose == nil && day.Volume == nil && day.Amount == nil && day.Turnover == nil {
		return
	}
	d.dayQuote = &day
	a.detailCache.saveDayQuote(code, day)
}

func (d *stockDetail) usableCachedIntraday(now time.Time) bool {
	minutes := d.intraday.value.Minutes
	if len(minutes) == 0 {
		return false
	}
	if d.quote.err != nil || d.quote.value.MinuteError != nil {
		return true
	}
	last := minutes[len(minutes)-1].At.In(market.Beijing).Format(time.DateOnly)
	return dayQuoteSameSession(d.stock.Code, &cachedDayQuote{Date: last, At: d.intraday.at}, now)
}

func readSection[T any](a *app, scope context.Context, slot *marketRead[T], stale bool, load func(context.Context) (T, error), saved func(T, time.Time)) {
	if stale || slot.at.IsZero() {
		readMarket(a, scope, slot, load, func() {
			if slot.err == nil && saved != nil {
				saved(slot.value, slot.at)
			}
		})
	}
}

func (a *app) loadPlate(d *stockDetail, force bool) {
	code := d.stock.Code
	stale := force || !sessionFresh(code, d.plate.at, time.Now(), plateMaxAge, sectorsMaxAge)
	readSection(a, d.scope, &d.plate, stale, func(ctx context.Context) (market.PlateAnalysis, error) {
		return a.data.PlateAnalysis(ctx, code)
	}, func(plate market.PlateAnalysis, at time.Time) {
		a.detailCache.savePlate(code, plate, at)
	})
}

func (a *app) loadFund(d *stockDetail, force bool) {
	a.loadFundWithTTL(d, force, shortSeriesCacheTTL)
}

func (a *app) loadFundWithTTL(d *stockDetail, force bool, ttl time.Duration) {
	stock := d.stock
	stale := force || !sessionFresh(stock.Code, d.fund.at, time.Now(), ttl, sessionCacheMaxAge)
	readSection(a, d.scope, &d.fund, stale, func(ctx context.Context) (market.FundAnalysis, error) {
		return a.data.FundAnalysis(ctx, stock)
	}, func(fund market.FundAnalysis, at time.Time) {
		a.detailCache.saveFund(stock.Code, fund, at)
	})
}

func (a *app) loadDailyFlow(d *stockDetail, force bool) {
	stock := d.stock
	intradayTTL, maxAge := chartCachePolicy(dayChart)
	stale := force || !sessionFresh(stock.Code, d.dailyFlow.at, time.Now(), intradayTTL, maxAge)
	readSection(a, d.scope, &d.dailyFlow, stale, func(ctx context.Context) ([]market.FundDailyPoint, error) {
		return a.data.DailyMainFlow(ctx, stock)
	}, func(rows []market.FundDailyPoint, at time.Time) {
		a.detailCache.saveDailyFlow(stock.Code, rows, at)
	})
}

func (a *app) loadMainFlow(d *stockDetail, force bool) {
	if !supportsMainFlowPeriod(d.period) {
		return
	}
	if d.period == intradayChart {
		if d.stock.Exchange == "HK" {
			return
		}
		a.loadFundWithTTL(d, force, intradayCacheTTL)
		return
	}
	a.loadDailyFlow(d, force)
	if d.stock.Exchange != "HK" {
		a.loadFund(d, force)
	}
}

func (a *app) loadBillboardSection(d *stockDetail, force bool) {
	now := time.Now()
	code := d.stock.Code
	stale := force || !fixedFresh(d.billDates.at, now, billboardDatesMaxAge)
	readSection(a, d.scope, &d.billDates, stale, func(ctx context.Context) ([]market.BillboardHistoryDate, error) {
		return a.data.BillboardDates(ctx, code)
	}, func(dates []market.BillboardHistoryDate, at time.Time) {
		a.detailCache.saveBillDates(code, dates, at)
		if len(dates) > 0 {
			if !slices.ContainsFunc(dates, func(item market.BillboardHistoryDate) bool { return item.Date == d.billDate }) {
				d.billDate = dates[0].Date
				d.billRangeIdx, d.billSeatSide = 0, 0
			}
			a.loadStockBillboard(d, d.billDate, force)
		}
	})
	if len(d.billDates.value) > 0 {
		if !slices.ContainsFunc(d.billDates.value, func(item market.BillboardHistoryDate) bool { return item.Date == d.billDate }) {
			d.billDate = d.billDates.value[0].Date
			d.billRangeIdx, d.billSeatSide = 0, 0
		}
		a.loadStockBillboard(d, d.billDate, force)
	}
}

func (a *app) loadStockBillboard(d *stockDetail, date string, force bool) {
	if date == "" {
		return
	}
	code := d.stock.Code
	slot := d.stockBill[date]
	if slot == nil {
		slot = new(marketRead[market.StockBillboard])
		d.stockBill[date] = slot
	}
	now := time.Now().In(market.Beijing)
	today := now.Format(time.DateOnly)
	maxAge := billboardFinalMaxAge
	if date >= today {
		maxAge = billboardPendingTTL
	}
	stale := force || !fixedFresh(slot.at, now, maxAge)
	readSection(a, d.scope, slot, stale, func(ctx context.Context) (market.StockBillboard, error) {
		return a.data.StockBillboard(ctx, code, date)
	}, func(value market.StockBillboard, at time.Time) {
		a.detailCache.saveStockBillboard(code, date, value, at)
	})
}

func (a *app) loadHotRank(d *stockDetail, force bool) {
	code := d.stock.Code
	stale := force || !fixedFresh(d.hotRank.at, time.Now(), hotRankMaxAge)
	readSection(a, d.scope, &d.hotRank, stale, func(ctx context.Context) (market.StockHotRank, error) {
		return a.data.StockHotRank(ctx, code)
	}, func(rank market.StockHotRank, at time.Time) {
		a.detailCache.saveHotRank(code, rank, at)
	})
}

func (a *app) loadLimitUps(d *stockDetail, force bool) {
	code := d.stock.Code
	if d.limitLookback <= 0 {
		d.limitLookback = 20
	}
	lookback := d.limitLookback
	now := time.Now()
	stale := force || !fixedFresh(d.limitUps.at, now, limitUpMaxAge)
	if !stale && !d.limitUps.at.IsZero() {
		return
	}
	cachedDays, _ := a.detailCache.thsTradeDays(now)
	type limitUpResult struct {
		records []market.LimitUpRecord
		days    []string
		pools   map[string][]market.LimitUpPoolEntry
	}
	var pendingPools map[string][]market.LimitUpPoolEntry
	var pendingDays []string
	// Snapshot cached pools before background goroutine so cache access stays on main thread.
	poolSnapshot := make(map[string][]market.LimitUpPoolEntry)
	if len(cachedDays) > 0 {
		start := max(0, len(cachedDays)-lookback)
		for _, day := range cachedDays[start:] {
			if rows, ok := a.detailCache.limitPool(day, now); ok {
				poolSnapshot[day] = rows
			}
		}
	}
	readMarket(a, d.scope, &d.limitUps, func(ctx context.Context) ([]market.LimitUpRecord, error) {
		newPools := make(map[string][]market.LimitUpPoolEntry)
		records, days, err := a.data.StockLimitUpHistory(
			ctx, code, lookback, cachedDays,
			func(date string) ([]market.LimitUpPoolEntry, bool) {
				rows, ok := poolSnapshot[date]
				return rows, ok
			},
			func(date string, rows []market.LimitUpPoolEntry) {
				newPools[date] = rows
			},
		)
		if err != nil {
			return nil, err
		}
		pendingDays = days
		pendingPools = newPools
		return records, nil
	}, func() {
		if d.limitUps.err == nil {
			at := d.limitUps.at
			if len(pendingDays) > 0 {
				a.detailCache.saveTHSTradeDays(pendingDays, at)
			}
			for date, rows := range pendingPools {
				a.detailCache.saveLimitPool(date, rows, at)
			}
			a.detailCache.saveLimitUps(code, d.limitUps.value, at)
		}
	})
}

func (a *app) loadOverview(d *stockDetail, force bool) {
	stock := d.stock
	stale := force || !fixedFresh(d.overview.at, time.Now(), overviewMaxAge)
	readSection(a, d.scope, &d.overview, stale, func(ctx context.Context) (market.OverviewData, error) {
		return a.data.StockOverview(ctx, stock)
	}, func(ov market.OverviewData, at time.Time) {
		a.detailCache.saveOverview(stock.Code, ov, at)
	})
	if stock.Exchange != "HK" && d.overviewTab == 4 {
		a.loadNotices(d, force)
	}
}

func (a *app) loadNotices(d *stockDetail, force bool) {
	code := d.stock.Code
	stale := force || !fixedFresh(d.notices.at, time.Now(), noticesMaxAge)
	readSection(a, d.scope, &d.notices, stale, func(ctx context.Context) ([]market.StockNotice, error) {
		return a.data.StockNotices(ctx, code, 12)
	}, func(rows []market.StockNotice, at time.Time) {
		a.detailCache.saveNotices(code, rows, at)
	})
}

func (a *app) openHistoryReplay(d *stockDetail, date string) {
	if date == "" {
		return
	}
	d.replayOpen = true
	if d.replayDate != date || d.replay.at.IsZero() {
		d.replayDate = date
		d.replayCursor = -1
		d.replay = marketRead[market.HistoryIntraday]{}
		stock := d.stock
		readMarket(a, d.scope, &d.replay, func(ctx context.Context) (market.HistoryIntraday, error) {
			return a.data.HistoryIntraday(ctx, stock, date)
		}, nil)
	}
}

func (a *app) openBoardMembers(d *stockDetail, code, name string) {
	if strings.TrimSpace(code) == "" && strings.TrimSpace(name) == "" {
		return
	}
	d.boardOpen = true
	if d.boardCode != code || d.boardName != name || d.boardMembers.at.IsZero() {
		d.boardCode, d.boardName = code, name
		d.boardTable = ui.ListState{}
		d.boardMembers = marketRead[[]market.BoardMember]{}
		readMarket(a, d.scope, &d.boardMembers, func(ctx context.Context) ([]market.BoardMember, error) {
			return a.data.BoardMembers(ctx, code, name)
		}, nil)
	}
}

func (a *app) openSeatDetail(d *stockDetail, orgID, name string, page int) {
	if strings.TrimSpace(orgID) == "" {
		return
	}
	if page < 1 {
		page = 1
	}
	d.seatOpen = true
	if d.seatOrgID != orgID || d.seatPage != page || d.seatDetail.at.IsZero() {
		d.seatOrgID, d.seatName, d.seatPage = orgID, name, page
		d.seatTable = ui.ListState{}
		d.seatDetail = marketRead[market.SeatDetail]{}
		readMarket(a, d.scope, &d.seatDetail, func(ctx context.Context) (market.SeatDetail, error) {
			return a.data.SeatDetail(ctx, orgID, page)
		}, nil)
	}
}

func (a *app) loadStockSection(d *stockDetail, force bool) {
	now := time.Now()
	code := d.stock.Code
	switch d.tab {
	case trendSection:
		if d.showSHIndex {
			a.loadShanghaiIndex(d.period, force)
		}
		if d.showMainFlow {
			a.loadMainFlow(d, force)
		}
		if d.period == intradayChart {
			stale := force || len(d.quote.value.Minutes) == 0 && !sessionFresh(code, d.intraday.at, now, intradayCacheTTL, sessionCacheMaxAge)
			a.loadStockQuote(d, stale, true, false)
			return
		}
		if d.period == oneMinuteChart {
			stale := force || !sessionFresh(code, d.oneMinute.at, now, intradayCacheTTL, sessionCacheMaxAge)
			readSection(a, d.scope, &d.oneMinute, stale, func(ctx context.Context) (chartData, error) {
				nowBJ := time.Now().In(market.Beijing)
				bars, err := a.data.Series(ctx, code, market.OneMinute, market.Unadjusted, nowBJ.AddDate(0, 0, -5), nowBJ)
				if err != nil {
					return chartData{}, err
				}
				return candleData(bars), nil
			}, func(data chartData, at time.Time) {
				a.detailCache.saveSeries(code, market.OneMinute, market.Unadjusted, data.raw, at)
			})
			return
		}
		if usesMinuteBars(d.period) {
			stale := force || !sessionFresh(code, d.minutes.at, now, shortSeriesCacheTTL, sessionCacheMaxAge)
			readSection(a, d.scope, &d.minutes, stale, func(ctx context.Context) ([len(chartPeriods)]chartData, error) {
				return a.loadMinuteCharts(ctx, code, time.Now())
			}, func(charts [len(chartPeriods)]chartData, at time.Time) {
				a.detailCache.saveSeries(code, market.FiveMinutes, market.Unadjusted, charts[fiveMinuteChart].raw, at)
			})
			return
		}
		choice := d.chartChoice()
		slot := d.chartSlot()
		intradayTTL, maxAge := chartCachePolicy(choice.period)
		stale := force || !sessionFresh(code, slot.at, now, intradayTTL, maxAge)
		readSection(a, d.scope, slot, stale, func(ctx context.Context) (chartData, error) {
			return a.loadChart(ctx, code, choice, time.Now())
		}, func(data chartData, at time.Time) {
			if period, ok := chartSeriesPeriod(choice.period); ok {
				a.detailCache.saveSeries(code, period, choice.adjust, data.raw, at)
			}
			if len(data.raw) > 0 && (choice.period == monthChart || choice.period == quarterChart || choice.period == yearChart) {
				if choice.period != monthChart {
					sibling := d.chartSlotFor(chartChoice{period: monthChart, adjust: choice.adjust})
					if !sibling.busy() {
						sibling.value, sibling.at, sibling.err = candleData(data.raw), at, nil
					}
				}
				if choice.period != quarterChart {
					if quarters := aggregateQuarterBars(data.raw); len(quarters) > 0 {
						sibling := d.chartSlotFor(chartChoice{period: quarterChart, adjust: choice.adjust})
						if !sibling.busy() {
							qData := candleData(quarters)
							qData.raw = data.raw
							sibling.value, sibling.at, sibling.err = qData, at, nil
						}
					}
				}
				if choice.period != yearChart {
					if years := aggregateYearBars(data.raw); len(years) > 0 {
						sibling := d.chartSlotFor(chartChoice{period: yearChart, adjust: choice.adjust})
						if !sibling.busy() {
							yearData := candleData(years)
							yearData.raw = data.raw
							sibling.value, sibling.at, sibling.err = yearData, at, nil
						}
					}
				}
			}
		})
	case sectorSection:
		a.loadPlate(d, force)
	case flowSection:
		a.loadFund(d, force)
	case billboardSection:
		a.loadBillboardSection(d, force)
	case hotRankSection:
		a.loadHotRank(d, force)
	case limitUpSection:
		a.loadLimitUps(d, force)
	case overviewSection:
		a.loadOverview(d, force)
	}
}

func (a *app) loadCalendar(year int) {
	p := &a.market
	if p.calendar == nil {
		p.calendar = make(map[int]*marketRead[[]string])
	}
	if p.calendar[year] == nil {
		p.calendar[year] = new(marketRead[[]string])
	}
	slot := p.calendar[year]
	if slot.at.IsZero() {
		if entry, ok := a.detailCache.calendar(year); ok {
			slot.value, slot.at = entry.Value, entry.At
		}
	}
	if !fixedFresh(slot.at, time.Now(), calendarMaxAge) {
		readMarket(a, a.ctx, slot, func(ctx context.Context) ([]string, error) {
			return market.TradingDays(ctx, year)
		}, func() {
			now := time.Now().In(market.Beijing)
			if slot.err == nil {
				a.detailCache.saveCalendar(year, slot.value, slot.at)
			}
			if slot.err == nil && year == now.Year() {
				a.pollPriceAlerts(now)
			}
		})
	}
}

type stockQuoteSummary struct {
	price, previous, open, high, low, volume, amount, turnover *float64
	at                                                         time.Time
	closingBar                                                 bool
	bar                                                        *market.Bar
}

func scaledQuotePrice(units int64) *float64 {
	if units <= 0 {
		return nil
	}
	v := float64(units) / market.PriceScale
	return &v
}

func quoteSummary(quote market.Quote, raw []market.Bar) stockQuoteSummary {
	var summary stockQuoteSummary
	latest := quote.Latest()
	if latest.Price > 0 && !latest.At.IsZero() {
		summary.price = scaledQuotePrice(latest.Price)
		summary.at = latest.At.In(market.Beijing)
		summary.previous = scaledQuotePrice(quote.PreviousClose)
		summary.open = scaledQuotePrice(quote.Open)
		summary.high = scaledQuotePrice(quote.High)
		summary.low = scaledQuotePrice(quote.Low)
		summary.volume, summary.amount = quote.Volume, quote.Amount
	}
	if len(raw) > 0 {
		bar := &raw[len(raw)-1]
		barDay, quoteDay := bar.At.In(market.Beijing).Format(time.DateOnly), summary.at.Format(time.DateOnly)
		if summary.price == nil || barDay > quoteDay {
			return stockQuoteSummary{
				price: &bar.Close, previous: bar.PreviousClose,
				open: &bar.Open, high: &bar.High, low: &bar.Low,
				volume: bar.Volume, amount: bar.Amount, turnover: bar.Turnover,
				at: bar.At.In(market.Beijing), closingBar: true, bar: bar,
			}
		}
		if barDay == quoteDay {
			summary.bar = bar
			if summary.open == nil {
				summary.open = &bar.Open
			}
			if summary.previous == nil {
				summary.previous = bar.PreviousClose
			}
			if summary.high == nil || bar.High > *summary.high {
				h := bar.High
				summary.high = &h
			}
			if summary.low == nil || bar.Low < *summary.low {
				l := bar.Low
				summary.low = &l
			}
			if bar.Volume != nil && (summary.volume == nil || *bar.Volume > *summary.volume) {
				summary.volume = bar.Volume
			}
			if bar.Amount != nil && (summary.amount == nil || *bar.Amount > *summary.amount) {
				summary.amount = bar.Amount
			}
			summary.turnover = bar.Turnover
		}
	}
	if summary.price != nil {
		if summary.high != nil && *summary.price > *summary.high {
			h := *summary.price
			summary.high = &h
		}
		if summary.low != nil && *summary.price < *summary.low {
			l := *summary.price
			summary.low = &l
		}
	}
	return summary
}

func (s stockQuoteSummary) withCachedDay(code string, cached *cachedDayQuote, now time.Time) stockQuoteSummary {
	if !dayQuoteSameSession(code, cached, now) {
		return s
	}
	if s.price != nil && s.at.Format(time.DateOnly) != cached.Date {
		return s
	}
	if s.open == nil {
		s.open = cached.Open
	}
	if s.previous == nil {
		s.previous = cached.PreviousClose
	}
	if sessionFresh(code, cached.At, now, shortSeriesCacheTTL, sessionCacheMaxAge) {
		if s.volume == nil {
			s.volume = cached.Volume
		}
		if s.amount == nil {
			s.amount = cached.Amount
		}
		if s.turnover == nil {
			s.turnover = cached.Turnover
		}
	}
	return s
}

func (s stockQuoteSummary) change() (amount, percent *float64) {
	if s.price != nil && s.previous != nil && *s.previous > 0 {
		diff := *s.price - *s.previous
		ratio := diff / *s.previous * 100
		return &diff, &ratio
	}
	return nil, nil
}

func (a *app) stockDetailView(c *ui.Context, p *stockBrowser) {
	d := p.detail
	sections := visibleSections(d.stock)
	if !slices.Contains(sections, d.tab) {
		d.tab = sections[0]
	}
	ui.Column(c).Key(d).FillWidth().Grow(1).MinHeight(0).Gap(spaceSM).Children(func() {
		a.stockToolbar(c, d, p.closeStock)
		ui.Scroll(c).Label("股票详情").FillWidth().Grow(1).MinHeight(0).Gap(spaceSM).Children(func() {
			a.stockQuoteView(c, d)
			if len(sections) > 1 {
				labels := make([]string, len(sections))
				for i, sec := range sections {
					labels[i] = stockSections[sec]
				}
				selected := max(0, slices.Index(sections, d.tab))
				stockTabs(c, "详情", &selected, labels, spaceMD, func() {
					d.tab = sections[selected]
					a.loadStockSection(d, false)
				})
			}
			switch d.tab {
			case trendSection:
				a.chartView(c, d)
			case sectorSection:
				a.sectorView(c, d)
			case flowSection:
				a.flowView(c, d)
			case billboardSection:
				a.billboardView(c, d)
			case hotRankSection:
				a.hotRankView(c, d)
			case limitUpSection:
				a.limitUpView(c, d)
			case overviewSection:
				a.stockOverview(c, d)
			}
		})
		switch {
		case d.editingAlerts:
			a.editPriceAlerts(c, d.stock, &d.priceAlertEditor)
		case d.replayOpen:
			a.historyReplayDialog(c, d)
		case d.boardOpen:
			a.boardMembersDialog(c, p, d)
		case d.seatOpen:
			a.seatDetailDialog(c, p, d)
		case d.tradesOpen:
			a.stockTradesDialog(c, d)
		default:
			if a.tradeEditor(c) {
				d.notice = "已保存成交"
			}
		}
	})
}

type externalLink struct{ label, url string }

func stockExternalLinks(stock market.Stock) []externalLink {
	code := strings.TrimSuffix(stock.Code, ".HK")
	ex := strings.ToLower(stock.Exchange)
	isETF := stock.Instrument().Kind == market.ETFKind
	kw := url.QueryEscape(strings.TrimSpace(code + " " + stock.Name))

	var links []externalLink
	if stock.Exchange == "HK" {
		links = append(links,
			externalLink{"长桥个股资料", "https://longbridge.com/zh-CN/quote/" + strings.TrimLeft(stock.Code, "0")},
			externalLink{"东方财富行情", "https://quote.eastmoney.com/hk/" + code + ".html"},
			externalLink{"东方财富 F10", "https://emweb.securities.eastmoney.com/PC_HKF10/pages/home/index.html?code=" + code + "&type=web&color=w#/corereading"},
			externalLink{"雪球", "https://xueqiu.com/S/" + code},
			externalLink{"股吧", "https://guba.eastmoney.com/list,hk" + code + ".html"},
		)
		return links
	}
	quoteURL := "https://quote.eastmoney.com/unify/r/0." + code
	if ex == "sh" || ex == "sz" {
		quoteURL = "https://quote.eastmoney.com/" + ex + code + ".html"
	}
	f10Label, f10URL := "东方财富 F10", "https://emweb.securities.eastmoney.com/pc_hsf10/pages/index.html?type=web&code="+strings.ToUpper(ex)+code+"&color=b#/cpbd"
	if isETF {
		f10Label, f10URL = "ETF 持仓", "https://fundf10.eastmoney.com/ccmx_"+code+".html"
	}
	gubaURL := "https://guba.eastmoney.com/list," + code + ".html"
	if ex == "sh" || ex == "sz" {
		gubaURL = "https://guba.eastmoney.com/list," + ex + code + ".html"
	}
	links = append(links,
		externalLink{"东方财富行情", quoteURL},
		externalLink{f10Label, f10URL},
		externalLink{"雪球", "https://xueqiu.com/S/" + strings.ToUpper(ex) + code},
		externalLink{"股吧", gubaURL},
		externalLink{"问财", "https://www.iwencai.com/unifiedwap/result?w=" + kw},
	)
	return links
}

func (a *app) stockToolbar(c *ui.Context, d *stockDetail, back func()) {
	ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(spaceXS).Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(spaceSM).MinWidth(0).Children(func() {
			if secondaryAction(c, "返回").Clicked() {
				back()
			}
			pageTitle(c, d.stock.Title()).MaxWidth(230).SingleLine().Ellipsis("…").Tooltip(d.stock.Title())
			if secondaryAction(c, d.stock.Code).Label("复制股票代码 " + d.stock.Code).Tooltip("复制股票代码").Clicked() {
				mygo.Clipboard.WriteText(d.stock.Code)
				d.notice = "已复制股票代码"
			}
			statusLabel(c, d.stock.Exchange)
		})
		ui.Row(c).AlignItems(ui.Center).Gap(spaceXS).Children(func() {
			watch := a.market.watch
			awaitingCurrency := d.needsCurrency()
			label := "加自选"
			if watch != nil && watch.Entry(d.stock.Code).Favorite {
				label = "✓ 已自选"
			}
			if secondaryAction(c, label).Padding(0, spaceSM).Disabled(awaitingCurrency).Clicked() {
				a.toggleFavorite(d)
			}
			if secondaryAction(c, "提醒").Padding(0, spaceSM).Disabled(awaitingCurrency).Clicked() {
				a.openPriceEditor(d)
			}
			ui.PopoverMenuButton(c, "站外", func(m *ui.Menu) {
				for _, item := range stockExternalLinks(d.stock) {
					if m.Item(item.label).Chosen() {
						d.actionError = mygo.Shell.OpenExternal(item.url)
					}
				}
			}).MinHeight(controlHeight).Radius(pillRadius).Padding(0, spaceSM)
			if secondaryAction(c, "刷新").Padding(0, spaceSM).Disabled(d.quote.busy() || d.raw.busy()).Clicked() {
				d.notice = ""
				a.loadStockHeader(d, true)
				a.loadStockSection(d, true)
			}
			if secondaryAction(c, "成交记录").Padding(0, spaceSM).Clicked() {
				a.openStockTrades(d)
			}
			if primaryAction(c, "加持仓").Padding(0, spaceSM).Disabled(awaitingCurrency).Clicked() {
				a.openStockTrade(d)
			}
		})
	})
	if d.actionError != nil {
		errorLabel(c, d.actionError.Error())
	} else if d.notice != "" {
		statusLabel(c, d.notice)
	}
}

func stockTabs(c *ui.Context, name string, selected *int, labels []string, padding float32, changed func()) {
	tabs := ui.TabsBase(c, selected, len(labels))
	t := c.Theme()
	// Use per-tab right margin instead of GapX so MyGo's intrinsic width and wrap check sum identically in float32.
	tabs.List.Label(name).MaxWidthPercent(100).Wrap().GapY(spaceXS).Children(func() {
		for i, label := range labels {
			tab := tabs.Tab(i).Label(label).MinHeight(fieldHeight).Padding(0, padding).
				AlignItems(ui.Center).Justify(ui.Center).Radius(pillRadius)
			if i < len(labels)-1 {
				tab.Margin(0, spaceXS, 0, 0)
			}
			color := t.TextMuted
			if i == *selected {
				tab.Background(t.Accent)
				color = t.AccentText
			} else if tab.Hovered() {
				tab.Background(t.SurfaceHover)
				color = t.Text
			}
			tab.Children(func() { ui.Text(c, label).SingleLine().FontWeight(600).TextColor(color) })
		}
	})
	if tabs.List.Changed() {
		changed()
	}
}

func (a *app) stockQuoteView(c *ui.Context, d *stockDetail) {
	summary := quoteSummary(d.quote.value, d.raw.value).withCachedDay(d.stock.Code, d.dayQuote, time.Now())
	meta := d.quoteMeta.value
	if summary.turnover == nil && meta.Turnover != nil {
		summary.turnover = meta.Turnover
	}
	change, percent := summary.change()
	currency := market.CurrencyUnit(d.stock.Instrument().CurrencyCode())
	precision := priceDigits(d.stock)
	isETF := d.stock.Instrument().Kind == market.ETFKind
	price := func(value *float64, signed bool) string { return scalarPrecision(value, "", signed, precision) }
	ui.Column(c).FillWidth().Gap(spaceXS).Padding(spaceSM, spaceMD).
		Background(c.Theme().Surface).Radius(cardRadius).Border(1, c.Theme().Border).Children(func() {
		ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(spaceSM).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(spaceSM).Children(func() {
				label := "最新价"
				if summary.closingBar {
					label = "日线报价"
				} else if d.quote.value.Source != "" {
					label += " · " + d.quote.value.Source
				}
				if d.needsCurrency() {
					label += "（币种待确认）"
				} else if d.stock.Exchange == "HK" {
					label += "（" + currency + "）"
				}
				quoteLabel := statusLabel(c, label)
				if d.needsCurrency() && d.security.err != nil {
					quoteLabel.Tooltip(d.security.err.Error())
				}
				ui.Text(c, price(summary.price, false)).FontSize(metricSize).Bold().FontFeatures("tnum").
					TextColor(numberColor(c, change))
				ui.Text(c, price(change, true)+"  "+scalar(percent, "%", true)).FontFeatures("tnum").
					TextColor(numberColor(c, change))
			})
			ui.Row(c).AlignItems(ui.Center).Gap(spaceMD).Children(func() {
				if d.stock.Exchange != "HK" && !isETF {
					industry := "—"
					var indCode string
					var indChange *float64
					if primary := d.plate.value.Primary; primary != nil && primary.Name != "" {
						industry, indCode, indChange = primary.Name, primary.Code, primary.Change
					} else {
						for _, sector := range d.sectors.value {
							if sector.Kind == "行业" {
								industry, indCode = sector.Name, sector.Code
								break
							}
						}
					}
					if indCode != "" {
						btn := ui.Row(c).AlignItems(ui.Center).Gap(spaceXS).Cursor(ui.CursorPointer).
							Role(ui.RoleButton).Label("查看行业 " + industry + " 成分股").Tooltip("查看「" + industry + "」成分股").Children(func() {
							statusLabel(c, "行业 "+industry).MaxWidth(150).SingleLine().Ellipsis("…")
							if indChange != nil {
								ui.Text(c, scalar(indChange, "%", true)).FontSize(metaSize).FontWeight(600).
									FontFeatures("tnum").TextColor(numberColor(c, indChange)).SingleLine()
							}
						})
						if btn.Clicked() {
							a.openBoardMembers(d, indCode, industry)
						}
					} else {
						statusLabel(c, "行业 "+industry).MaxWidth(150).SingleLine().Ellipsis("…").Tooltip(industry)
					}
				}
				if summary.price != nil {
					format := "2006-01-02 15:04"
					if summary.closingBar {
						format = time.DateOnly
					}
					statusLabel(c, summary.at.Format(format)+" 北京时间").SingleLine()
				}
			})
		})
		var amplitude *float64
		if summary.high != nil && summary.low != nil && summary.previous != nil && *summary.previous > 0 {
			pct := (*summary.high - *summary.low) / *summary.previous * 100
			amplitude = &pct
		}
		metrics := []stockMetric{
			{"今开", price(summary.open, false)}, {"昨收", price(summary.previous, false)},
			{"最高", priceWithPercent(summary.high, summary.previous, precision)}, {"最低", priceWithPercent(summary.low, summary.previous, precision)},
			{"成交量", compactQuote(summary.volume, "股")}, {"成交额", compactQuote(summary.amount, currency)},
			{"换手率", scalar(summary.turnover, "%", false)}, {"振幅", scalar(amplitude, "%", false)},
		}
		if meta.VolumeRatio != nil || meta.PE != nil || meta.PB != nil || meta.TotalMarketCap != nil || meta.PremiumRate != nil {
			thirdLabel, thirdValue := "市盈率(TTM)", scalar(meta.PE, "", false)
			if isETF {
				thirdLabel, thirdValue = "溢价率", scalar(meta.PremiumRate, "%", true)
			}
			metrics = append(metrics,
				stockMetric{"量比", scalar(meta.VolumeRatio, "", false)},
				stockMetric{thirdLabel, thirdValue},
				stockMetric{"市净率", scalar(meta.PB, "", false)},
				stockMetric{"总市值", compactQuote(meta.TotalMarketCap, currency)},
			)
		}
		quoteMetrics(c, metrics)
		switch {
		case d.quote.busy() || d.raw.busy():
			statusLabel(c, "正在更新报价…")
		case d.quote.err != nil || d.raw.err != nil || d.quote.value.MinuteError != nil:
			note := "部分报价更新失败"
			if summary.price == nil {
				note = "报价加载失败"
			}
			if d.quote.err != nil {
				note += " · " + d.quote.err.Error()
			} else if d.raw.err != nil {
				note += " · " + d.raw.err.Error()
			} else {
				note += " · " + d.quote.value.MinuteError.Error()
			}
			statusLabel(c, note).Wrap().TextColor(c.Theme().Warning)
		}
	})
}

type stockMetric struct{ label, value string }

func quoteMetrics(c *ui.Context, metrics []stockMetric) {
	for row := 0; row < len(metrics); row += 4 {
		ui.Row(c).FillWidth().Gap(spaceMD).Children(func() {
			for _, metric := range metrics[row:min(row+4, len(metrics))] {
				ui.Row(c).Grow(1).Basis(0).MinWidth(0).AlignItems(ui.Center).Justify(ui.SpaceBetween).
					Gap(spaceXS).Children(func() {
					statusLabel(c, metric.label).SingleLine().Shrink(0)
					ui.Text(c, metric.value).MinWidth(0).FontWeight(600).FontFeatures("tnum").SingleLine().Ellipsis("…").Tooltip(metric.value)
				})
			}
		})
	}
}

func scalar(value *float64, unit string, signed bool) string {
	return scalarPrecision(value, unit, signed, 2)
}

func scalarPrecision(value *float64, unit string, signed bool, digits int) string {
	if value == nil {
		return "—"
	}
	scale := math.Pow10(digits)
	valueRounded := math.Round(*value*scale)/scale + 0
	if signed && valueRounded != 0 {
		return fmt.Sprintf("%+.*f%s", digits, valueRounded, unit)
	}
	return fmt.Sprintf("%.*f%s", digits, valueRounded, unit)
}

func priceWithPercent(value, previous *float64, digits int) string {
	text := scalarPrecision(value, "", false, digits)
	if value == nil || previous == nil || *previous <= 0 {
		return text
	}
	pct := (*value - *previous) / *previous * 100
	return text + "(" + scalar(&pct, "%", true) + ")"
}

func compactQuote(value *float64, unit string) string {
	if value == nil {
		return "—"
	}
	switch {
	case math.Abs(*value) >= 1e12:
		return fmt.Sprintf("%.2f万亿%s", *value/1e12, unit)
	case math.Abs(*value) >= 1e8:
		return fmt.Sprintf("%.2f亿%s", *value/1e8, unit)
	case math.Abs(*value) >= 1e4:
		return fmt.Sprintf("%.2f万%s", *value/1e4, unit)
	case unit == "股":
		return fmt.Sprintf("%.0f%s", *value, unit)
	default:
		return scalar(value, unit, false)
	}
}

func (a *app) stockTradesDialog(c *ui.Context, d *stockDetail) {
	ui.Modal(c, &d.tradesOpen, func() {
		winW, winH := c.Size()
		w := min(float32(720), winW-spaceXL*3)
		ui.Column(c).Width(w).MaxHeight(winH-spaceXL*3).Gap(spaceSM).Children(func() {
			title := d.stock.Title() + " · 成交记录"
			ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(spaceSM).Children(func() {
				pageTitle(c, title).Grow(1).MinWidth(0).SingleLine().Ellipsis("…").Tooltip(title)
				if secondaryAction(c, "关闭").MinHeight(fieldHeight).Shrink(0).Clicked() {
					d.tradesOpen = false
				}
			})
			trades := a.portfolio.stockTrades(d.stock.Instrument())
			if len(trades) == 0 {
				analysisEmpty(c, "暂无该证券的成交记录")
				return
			}
			var buys, sells int
			for _, trade := range trades {
				if trade.Side == portfolio.Sell {
					sells++
				} else {
					buys++
				}
			}
			statusLabel(c, fmt.Sprintf("%s · 共 %d 笔成交（买入 %d，卖出 %d）", d.stock.Code, len(trades), buys, sells))
			columns := []ui.TableColumn{
				{Title: "成交时间", Width: 164},
				{Title: "方向", Width: 58},
				{Title: "成交数量", Width: 88, Align: ui.End},
				{Title: "成交价", MinWidth: 93, Align: ui.End},
				{Title: "成交金额", MinWidth: 110, Align: ui.End},
				{Title: "手续费", Width: 90, Align: ui.End},
			}
			d.tradesTable.Key = func(i int) any { return trades[i].ID }
			d.tradesTable.Label = func(i int) string {
				trade := trades[i]
				return d.stock.Title() + " " + sideLabel(trade.Side) + " " + trade.At.In(market.Beijing).Format(time.DateTime)
			}
			tableH := min(float32(36+len(trades)*34), max(float32(140), winH-196))
			dataTable(c, a.screenTheme(), "个股成交记录", &d.tradesTable, columns, len(trades), func(row, col int) {
				trade := trades[row]
				amount := new(big.Rat).Mul(portfolio.Yuan(trade.Price), big.NewRat(trade.Quantity, 1))
				values := [6]string{
					trade.At.In(market.Beijing).Format(time.DateTime),
					sideLabel(trade.Side),
					strconv.FormatInt(trade.Quantity, 10),
					priceText(portfolio.Yuan(trade.Price)),
					moneyText(amount, false),
					moneyText(portfolio.Yuan(trade.Fee), false),
				}
				if unit := market.CurrencyUnit(trade.Instrument.CurrencyCode()); unit != "元" {
					values[3] += " " + unit
					values[4] += " " + unit
					values[5] += " " + unit
				}
				ui.Text(c, values[col]).SingleLine().Ellipsis("…").FontFeatures("tnum").Tooltip(values[col])
			}).Height(tableH).Grow(0)
		})
	}).Label("个股成交记录").Padding(spaceLG).Radius(dialogRadius).Background(c.Theme().Surface).Border(1, c.Theme().Border)
}

func numberColor(c *ui.Context, amount *float64) ui.Color {
	if amount == nil {
		return c.Theme().TextMuted
	}
	switch {
	case *amount > 1e-8:
		return gainColor
	case *amount < -1e-8:
		return lossColor
	default:
		return c.Theme().Text
	}
}
