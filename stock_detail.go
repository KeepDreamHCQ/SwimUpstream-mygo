package main

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"adata/internal/market"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

const (
	trendSection = iota
	sectorSection
	flowSection
	billboardSection
	popularSection
	overviewSection
)

var stockSections = [...]string{"行情走势", "板块分析", "资金分析", "龙虎榜", "热度排名", "概览"}

type stockDetail struct {
	stock       market.Stock
	scope       context.Context
	cancel      context.CancelFunc
	tab         int
	security    marketRead[market.Stock]
	quote       marketRead[market.Quote]
	raw         marketRead[[]market.Bar]
	dayQuote    *cachedDayQuote
	intraday    marketRead[cachedIntraday]
	wantMinutes bool
	sectors     marketRead[[]market.Sector]
	flows       marketRead[[]market.Flow]
	popular     marketRead[[]market.PopularStock]
	report      marketRead[*market.Report]
	billboard   map[string]*marketRead[market.Billboard]
	billDate    string
	tables      [len(stockSections)]ui.ListState
	seats       ui.ListState
	notice      string
	actionError error

	period     int
	adjust     market.Adjustment
	indicators chartIndicators
	charts     map[chartChoice]*marketRead[chartData]
	minutes    marketRead[[len(chartPeriods)]chartData]
	candleZoom candleZoom
	cursor     int

	editingAlerts  bool
	alertInput     [2]string
	openAlertInput [2]string
	alertFormError string
}

func newStockDetail(stock market.Stock) *stockDetail {
	return &stockDetail{
		stock:     stock,
		charts:    make(map[chartChoice]*marketRead[chartData]),
		billboard: make(map[string]*marketRead[market.Billboard]),
	}
}

func (d *stockDetail) needsCurrency() bool {
	return d.stock.Exchange == "HK" && !market.ValidCurrency(d.stock.Currency)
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
	if d.stock.Exchange != "HK" {
		a.loadSectors(d, false)
	}
}

func (a *app) refreshStockRealtime(d *stockDetail, raw bool) {
	withMinutes := d.tab == trendSection && d.period == intradayChart
	a.loadStockQuote(d, true, withMinutes, raw)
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
	instrument, previous := d.stock.Instrument(), d.quote.value.Latest().At
	previousMinutes := d.quote.value.Minutes
	readMarket(a, d.scope, &d.quote, func(ctx context.Context) (market.Quote, error) {
		var quote market.Quote
		var err error
		if withMinutes {
			quote, err = a.data.Intraday(ctx, instrument)
		} else {
			quote, err = a.data.LatestQuote(ctx, instrument)
		}
		if err == nil && quote.Latest().At.Before(previous) {
			err = errors.New("返回的分时早于已保存报价")
		}
		if len(quote.Minutes) == 0 && len(previousMinutes) > 0 &&
			(quote.MinuteError != nil || !withMinutes) &&
			(quote.Latest().At.IsZero() || previousMinutes[len(previousMinutes)-1].At.In(market.Beijing).Format(time.DateOnly) == quote.Latest().At.In(market.Beijing).Format(time.DateOnly)) {
			quote.Minutes = previousMinutes
		}
		return quote, err
	}, func() {
		if d.quote.err == nil {
			a.recordRealtimeQuote(d)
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

func (a *app) loadSectors(d *stockDetail, force bool) {
	code := d.stock.Code
	stale := force || !fixedFresh(d.sectors.at, time.Now(), sectorsMaxAge)
	readSection(a, d.scope, &d.sectors, stale, func(ctx context.Context) ([]market.Sector, error) {
		return market.Sectors(ctx, code)
	}, func(rows []market.Sector, at time.Time) {
		a.detailCache.saveSectors(code, rows, at)
	})
}

func (a *app) loadStockSection(d *stockDetail, force bool) {
	now := time.Now()
	code := d.stock.Code
	switch d.tab {
	case trendSection:
		if d.period == intradayChart {
			stale := force || len(d.quote.value.Minutes) == 0 && !sessionFresh(code, d.intraday.at, now, intradayCacheTTL, sessionCacheMaxAge)
			a.loadStockQuote(d, stale, true, false)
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
			if choice.period == monthChart {
				if years := aggregateYearBars(data.raw); len(years) > 0 {
					sibling := d.chartSlotFor(chartChoice{period: yearChart, adjust: choice.adjust})
					if !sibling.busy() {
						yearData := candleData(years)
						yearData.raw = data.raw
						sibling.value, sibling.at, sibling.err = yearData, at, nil
					}
				}
			} else if choice.period == yearChart && len(data.raw) > 0 {
				sibling := d.chartSlotFor(chartChoice{period: monthChart, adjust: choice.adjust})
				if !sibling.busy() {
					sibling.value, sibling.at, sibling.err = candleData(data.raw), at, nil
				}
			}
		})
	case sectorSection:
		a.loadSectors(d, force)
	case flowSection:
		stale := force || !sessionFresh(code, d.flows.at, now, shortSeriesCacheTTL, sessionCacheMaxAge)
		readSection(a, d.scope, &d.flows, stale, func(ctx context.Context) ([]market.Flow, error) {
			return market.MoneyFlows(ctx, code, time.Now())
		}, func(rows []market.Flow, at time.Time) {
			a.detailCache.saveFlows(code, rows, at)
		})
	case billboardSection:
		nowBJ := now.In(market.Beijing)
		a.loadCalendar(nowBJ.Year())
		if nowBJ.Month() <= time.March {
			a.loadCalendar(nowBJ.Year() - 1)
		}
		a.loadBillboard(d, nowBJ, force)
	case popularSection:
		if entry, ok := a.detailCache.popular(); ok && entry.At.After(d.popular.at) {
			d.popular.value, d.popular.at, d.popular.err = entry.Value, entry.At, nil
		}
		stale := force || !fixedFresh(d.popular.at, now, popularMaxAge)
		readSection(a, d.scope, &d.popular, stale, market.Popularity, func(rows []market.PopularStock, at time.Time) {
			a.detailCache.savePopular(rows, at)
		})
	case overviewSection:
		stale := force || !fixedFresh(d.report.at, now, reportMaxAge)
		readSection(a, d.scope, &d.report, stale, func(ctx context.Context) (*market.Report, error) {
			return a.data.LatestReport(ctx, code)
		}, func(report *market.Report, at time.Time) {
			a.detailCache.saveReport(code, report, at)
		})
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
			for _, d := range []*stockDetail{p.detail, a.favorites.detail, a.portfolio.positions.detail} {
				if d != nil && d.tab == billboardSection {
					a.loadBillboard(d, now, false)
				}
			}
			if slot.err == nil && year == now.Year() {
				a.pollPriceAlerts(now)
			}
		})
	}
}

func (p *marketPage) billboardDays(now time.Time) []string {
	var days []string
	now = now.In(market.Beijing)
	latest := now
	if latest.Hour() < 15 {
		latest = latest.AddDate(0, 0, -1)
	}
	end := latest.Format(time.DateOnly)
	for _, year := range []int{now.Year(), now.Year() - 1} {
		if slot := p.calendar[year]; slot != nil {
			for i := len(slot.value) - 1; i >= 0; i-- {
				if slot.value[i] <= end {
					days = append(days, slot.value[i])
					if len(days) == 60 {
						return days
					}
				}
			}
		}
	}
	return days
}

func (a *app) loadBillboard(d *stockDetail, now time.Time, force bool) {
	days := a.market.billboardDays(now)
	if len(days) == 0 {
		return
	}
	if !slices.Contains(days, d.billDate) {
		d.billDate = days[0]
	}
	code, date := d.stock.Code, d.billDate
	slot := d.billboard[date]
	if slot == nil {
		slot = new(marketRead[market.Billboard])
		d.billboard[date] = slot
	}
	last := slot.value
	stale := force || !billboardFresh(date, cachedEntry[market.Billboard]{At: slot.at, Value: slot.value}, now)
	readSection(a, d.scope, slot, stale, func(ctx context.Context) (market.Billboard, error) {
		result, err := market.DailyBillboard(ctx, code, date)
		if err == nil && result.SeatError != "" && len(last.Seats) > 0 {
			result.Seats = last.Seats
		}
		return result, err
	}, func(value market.Billboard, at time.Time) {
		a.detailCache.saveBillboard(code, date, value, at)
	})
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
	ui.Column(c).Key(d).FillWidth().Grow(1).MinHeight(0).Gap(spaceSM).Children(func() {
		a.stockToolbar(c, d, p.closeStock)
		ui.Scroll(c).Label("股票详情").FillWidth().Grow(1).MinHeight(0).Gap(spaceSM).Children(func() {
			a.stockQuoteView(c, d)
			if d.stock.Exchange == "HK" {
				sections := [...]int{trendSection, overviewSection}
				selected := max(0, slices.Index(sections[:], d.tab))
				stockTabs(c, "详情", &selected, []string{stockSections[trendSection], stockSections[overviewSection]}, spaceMD, func() {
					d.tab = sections[selected]
					a.loadStockSection(d, false)
				})
			} else {
				stockTabs(c, "详情", &d.tab, stockSections[:], spaceMD, func() {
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
			case popularSection:
				a.popularView(c, d)
			case overviewSection:
				a.stockOverview(c, d)
			}
		})
		if d.editingAlerts {
			a.editPriceAlerts(c, d)
		} else if a.tradeEditor(c) {
			d.notice = "已保存成交"
		}
	})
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
				if d.stock.Exchange == "HK" {
					if m.Item("长桥个股资料").Chosen() {
						symbol := strings.TrimLeft(d.stock.Code, "0")
						d.actionError = mygo.Shell.OpenExternal("https://longbridge.com/zh-CN/quote/" + symbol)
					}
				} else if m.Item("东方财富个股资料").Chosen() {
					d.actionError = mygo.Shell.OpenExternal("https://data.eastmoney.com/stockdata/" + d.stock.Code + ".html")
				}
			}).MinHeight(controlHeight).Radius(pillRadius).Padding(0, spaceSM)
			if secondaryAction(c, "刷新").Padding(0, spaceSM).Disabled(d.quote.busy() || d.raw.busy()).Clicked() {
				d.notice = ""
				a.loadStockHeader(d, true)
				a.loadStockSection(d, true)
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
	tabs.List.Label(name).MaxWidthPercent(100).Wrap().Gap(spaceXS).Children(func() {
		for i, label := range labels {
			tab := tabs.Tab(i).Label(label).MinHeight(fieldHeight).Padding(0, padding).
				AlignItems(ui.Center).Justify(ui.Center).Radius(pillRadius)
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
	change, percent := summary.change()
	currency := market.CurrencyUnit(d.stock.Instrument().CurrencyCode())
	precision := priceDigits(d.stock)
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
				industry := "—"
				for _, sector := range d.sectors.value {
					if sector.Kind == "行业" {
						industry = sector.Name
						break
					}
				}
				if d.stock.Exchange != "HK" {
					statusLabel(c, "行业 "+industry).MaxWidth(150).SingleLine().Ellipsis("…").Tooltip(industry)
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
		metrics := [...]stockMetric{
			{"今开", price(summary.open, false)}, {"昨收", price(summary.previous, false)},
			{"最高", price(summary.high, false)}, {"最低", price(summary.low, false)},
			{"成交量", compactQuote(summary.volume, "股")}, {"成交额", compactQuote(summary.amount, currency)},
			{"换手率", scalar(summary.turnover, "%", false)}, {"振幅", scalar(amplitude, "%", false)},
		}
		quoteMetrics(c, metrics[:])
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
					statusLabel(c, metric.label).SingleLine()
					ui.Text(c, metric.value).FontWeight(600).FontFeatures("tnum").SingleLine().Ellipsis("…").Tooltip(metric.value)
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

func compactQuote(value *float64, unit string) string {
	if value == nil {
		return "—"
	}
	switch {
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
