package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
	"sync"
	"time"

	"adata/internal/market"
	"github.com/egoist/mygo/ui"
)

type marketRead[T any] struct {
	value   T
	at      time.Time
	err     error
	pending context.Context
}

func (r marketRead[T]) busy() bool {
	return r.pending != nil && r.pending.Err() == nil
}

func (r *marketRead[T]) finish(scope context.Context, value T, err error, at time.Time) bool {
	if scope.Err() != nil || r.pending != scope {
		return false
	}
	r.pending, r.err = nil, err
	if err == nil {
		r.value, r.at = value, at
	}
	return true
}

// Fetches update only their own stock, period, or analysis slot on the UI thread.
func readMarket[T any](a *app, scope context.Context, r *marketRead[T], query func(context.Context) (T, error), done func()) {
	if a.window == nil || scope.Err() != nil || r.pending == scope {
		return
	}
	r.pending, r.err = scope, nil
	go func() {
		ctx, cancel := context.WithTimeout(scope, market.ReadTimeout)
		defer cancel()
		value, err := query(ctx)
		at := time.Now()
		if scope.Err() == nil {
			a.window.Update(func() {
				if r.finish(scope, value, err, at) && done != nil {
					done()
				}
			})
		}
	}()
}

type browseMode int

const (
	marketLanding browseMode = iota
	marketMatches
)

type stockBrowser struct {
	table    ui.ListState
	selected int
	returned bool
	detail   *stockDetail
	recent   []*stockDetail
}

type marketPage struct {
	stockBrowser
	mode               browseMode
	query              string
	history            searchHistory
	err                error
	catalog            marketRead[[]market.Stock]
	hkCatalog          marketRead[[]market.Stock]
	confirm            marketRead[[]market.Bar]
	matches            []market.Stock
	nextCatalogRefresh time.Time

	watch             *market.WatchList
	watchError        error
	calendar          map[int]*marketRead[[]string]
	hkDate            string
	hkSessions        marketRead[[2]bool]
	openDate          string
	openPrices        map[market.Instrument]int64
	polling           bool
	alertError        error
	notificationError error

	notifier      alertNotifier
	repeatEvery   time.Duration
	pendingMu     sync.Mutex
	pendingAlerts map[string]context.CancelFunc
}

func matchStocks(catalog []market.Stock, query string) []market.Stock {
	fold := func(s string) string {
		return strings.ToUpper(strings.Join(strings.Fields(s), ""))
	}
	query = fold(query)
	if query == "" {
		return nil
	}
	var exact, matches []market.Stock
	code := market.SecurityByCode(query).Code
	for _, stock := range catalog {
		name := fold(stock.Name)
		if stock.Code == query || stock.Code == code || name == query {
			exact = append(exact, stock)
		} else if strings.HasPrefix(stock.Code, query) || strings.Contains(name, query) {
			matches = append(matches, stock)
		}
	}
	if len(exact) != 0 {
		return exact
	}
	return matches
}

func (p *marketPage) showLanding() {
	p.mode, p.matches = marketLanding, nil
	p.selected, p.err, p.returned = -1, nil, true
	p.table = ui.ListState{}
}

func (p *marketPage) showMatches(matches []market.Stock) {
	p.mode, p.matches = marketMatches, matches
	p.selected, p.err = -1, nil
	p.table = ui.ListState{}
}

func (a *app) withCatalog(ready func()) {
	p := &a.market
	if p.catalog.value != nil {
		a.refreshStockCatalog()
		if ready != nil {
			ready()
		}
		return
	}
	readMarket(a, a.ctx, &p.catalog, market.LocalStocks, func() {
		if p.catalog.err == nil {
			a.portfolio.setStockNames(p.catalog.value)
		}
		a.refreshStockCatalog()
		if ready != nil {
			ready()
		}
	})
}

func (a *app) refreshStockCatalog() {
	p := &a.market
	now := time.Now()
	if a.window == nil || a.ctx.Err() != nil || now.Before(p.nextCatalogRefresh) {
		return
	}
	p.nextCatalogRefresh = now.Add(market.StockCatalogMaxAge)
	current := p.catalog.value
	go func() {
		ctx, cancel := context.WithTimeout(a.ctx, 90*time.Second)
		defer cancel()
		stocks, nextRefresh, err := market.RefreshStockCatalog(ctx, current)
		if err != nil {
			if a.ctx.Err() == nil {
				log.Printf("刷新 A 股在线名单: %v", err)
			}
			return
		}
		if a.ctx.Err() == nil {
			a.window.Update(func() {
				if a.ctx.Err() == nil {
					p.catalog.value, p.catalog.at, p.catalog.err = stocks, time.Now(), nil
					p.nextCatalogRefresh = nextRefresh
					a.portfolio.setStockNames(stocks)
				}
			})
		}
	}()
}

func (a *app) searchStocks() {
	p := &a.market
	query := strings.TrimSpace(p.query)
	p.err = nil
	if query == "" {
		p.err = errors.New("请输入股票代码或简称")
		return
	}
	p.history.remember(query)
	stock := market.StockByCode(query)
	if stock.Exchange == "HK" {
		a.openStock(&p.stockBrowser, stock, nil)
		return
	}
	a.withCatalog(func() {
		search := func() { a.showStockSearch(query, stock) }
		if a.data.HasLongbridge() && stock.Code == "" && p.hkCatalog.value == nil {
			readMarket(a, a.ctx, &p.hkCatalog, a.data.HongKongStocks, search)
			return
		}
		search()
	})
}

func (a *app) showStockSearch(query string, stock market.Stock) {
	p := &a.market
	matches := matchStocks(slices.Concat(p.catalog.value, p.hkCatalog.value), query)
	switch len(matches) {
	case 1:
		a.openStock(&p.stockBrowser, matches[0], nil)
	case 0:
		if stock.Code != "" {
			p.confirm = marketRead[[]market.Bar]{}
			readMarket(a, a.ctx, &p.confirm, func(ctx context.Context) ([]market.Bar, error) {
				return a.rawDailyBars(ctx, stock.Code, time.Now())
			}, func() {
				if p.confirm.err != nil {
					p.err = fmt.Errorf("未能确认 %s · %w", stock.Code, p.confirm.err)
				} else {
					a.openStock(&p.stockBrowser, stock, p.confirm.value)
				}
			})
		} else if p.catalog.err != nil {
			p.err = fmt.Errorf("无法读取股票名单 · %w", p.catalog.err)
		} else if p.hkCatalog.err != nil {
			p.err = errors.New("港股名单暂不可用，请试用港股代码查询")
		} else {
			p.err = errors.New("没有匹配的股票")
		}
	default:
		p.showMatches(matches)
	}
}

func (a *app) openStock(p *stockBrowser, stock market.Stock, raw []market.Bar) {
	p.closeStock()
	i := slices.IndexFunc(p.recent, func(d *stockDetail) bool { return d.stock.Code == stock.Code })
	var detail *stockDetail
	if i >= 0 {
		detail = p.recent[i]
		p.recent = slices.Delete(p.recent, i, i+1)
		if stock.Exchange == "HK" {
			if market.ValidCurrency(stock.Currency) {
				detail.stock.Currency = stock.Currency
			}
			if stock.Name != "" {
				detail.stock.Name = stock.Name
			}
		} else if stock.Name != "" {
			detail.stock = stock
		}
	} else {
		detail = newStockDetail(stock)
	}
	p.recent = append([]*stockDetail{detail}, p.recent...)
	p.recent = slices.Delete(p.recent, min(len(p.recent), 8), len(p.recent))
	p.detail = detail
	detail.scope, detail.cancel = context.WithCancel(a.ctx)
	detail.quote = marketRead[market.Quote]{}
	detail.raw = marketRead[[]market.Bar]{}
	detail.wantMinutes = false
	detail.resetChart()
	detail.tab = trendSection
	detail.notice, detail.actionError = "", nil
	a.hydrateStockDetail(detail)
	if len(raw) > 0 {
		detail.raw.value, detail.raw.at, detail.raw.err = raw, time.Now(), nil
		a.recordRealtimeQuote(detail)
	}
	a.loadStockHeader(detail, len(raw) == 0)
	a.loadStockSection(detail, false)
}

func (p *stockBrowser) closeStock() {
	if p.detail != nil {
		p.detail.cancel()
		p.detail.editingAlerts = false
		p.returned = true
		p.detail = nil
	}
}

func (a *app) marketView(c *ui.Context) {
	p := &a.market
	if p.detail != nil {
		a.stockDetailView(c, &p.stockBrowser)
		return
	}
	if p.mode == marketLanding {
		ui.Column(c).Key("market-landing").FillWidth().Grow(1).MinHeight(0).Gap(spaceLG).
			AlignItems(ui.Center).Justify(ui.Center).Children(func() {
			pageTitle(c, "沪深港行情").Font("Songti SC").FontWeight(500)
			a.marketControls(c)
			a.marketBrowseStatus(c)
		})
		return
	}
	const title = "搜索结果"
	returnHome := false
	ui.Column(c).Key("market-results").FillWidth().Grow(1).MinHeight(0).Gap(spaceSM).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Wrap().Gap(spaceSM).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(spaceSM).Children(func() {
				returnHome = secondaryAction(c, "返回首页").Clicked()
				pageTitle(c, title)
			})
			a.marketControls(c)
		})
		a.marketBrowseStatus(c)
		a.stockTable(c, &p.stockBrowser, title, p.matches)
	})
	if returnHome {
		p.showLanding()
	}
}

func (a *app) openFavorites() {
	a.openWatch()
	a.refreshFavoriteQuotes()
}

func (a *app) favoritesView(c *ui.Context) {
	p := &a.favorites
	if p.detail != nil {
		a.stockDetailView(c, p)
		return
	}
	ui.Column(c).Key("favorites").FillWidth().Grow(1).MinHeight(0).Gap(spaceSM).Children(func() {
		if err := a.market.watchError; err != nil {
			pageTitle(c, "自选")
			errorLabel(c, err.Error())
			if secondaryAction(c, "重试").AlignSelf(ui.Start).Clicked() {
				a.openFavorites()
			}
			return
		}
		var rows []market.Stock
		if watch := a.market.watch; watch != nil {
			rows = watch.Favorites()
		}
		if len(rows) == 0 {
			pageTitle(c, "自选")
			p.returned = false
			emptyPanel(c, "暂无自选股票")
			return
		}
		a.favoritesTable(c, p, rows)
	})
}

func (a *app) favoritesTable(c *ui.Context, p *stockBrowser, rows []market.Stock) {
	if p.table.Selected == nil {
		p.selected = -1
		p.table.Selected = &p.selected
	}
	p.table.Key = func(i int) any { return rows[i].Code }
	p.table.Label = func(i int) string { return rows[i].Title() + " " + rows[i].Code }
	m := &a.menuBar
	ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(spaceSM).Children(func() {
		pageTitle(c, "自选")
		if secondaryAction(c, "刷新").Disabled(m.refreshing).Clicked() {
			a.refreshFavoriteQuotes()
		}
	})
	status := fmt.Sprintf("%d 只股票", len(rows))
	var failed int
	if m.refreshing {
		status += " · 正在更新行情…"
	} else {
		for _, stock := range rows {
			if m.quotes[stock.Instrument()].err != nil {
				failed++
			}
		}
		if failed > 0 {
			status += fmt.Sprintf(" · %d 只证券行情更新失败", failed)
		}
	}
	label := statusLabel(c, status).Wrap()
	if failed > 0 {
		label.TextColor(c.Theme().Warning)
	}
	now := time.Now().In(market.Beijing)
	midnight := time.Date(now.Year(), now.Month(), now.Day()+1, 0, 0, 0, 0, market.Beijing)
	c.After(midnight.Sub(now))
	columns := []ui.TableColumn{
		{Title: "代码", Width: 100},
		{Title: "简称", MinWidth: 100},
		{Title: "交易所", Width: 72},
		{Title: "开盘价", Width: 128, Align: ui.End},
		{Title: "涨跌幅", Width: 128, Align: ui.End},
	}
	openRow := -1
	table := dataTable(c, marketTheme, "自选明细", &p.table, columns, len(rows), func(row, col int) {
		cell := ui.Row(c).Grow(1).MinWidth(0).AlignSelf(ui.Stretch).AlignItems(ui.Center).
			Justify(columns[col].Align).Cursor(ui.CursorPointer).Children(func() {
			stock := rows[row]
			theme := c.Theme()
			switch col {
			case 0:
				ui.Text(c, stock.Code).SingleLine().Ellipsis("…").FontFeatures("tnum").Tooltip(stock.Title() + " · " + stock.Code)
			case 1:
				ui.Text(c, stock.Title()).FontWeight(600).Underline().SingleLine().Ellipsis("…").Tooltip(stock.Title())
			case 2:
				ui.Text(c, stock.Exchange).SingleLine().Ellipsis("…")
			case 3:
				quote := favoriteQuoteCells(stock, m.quotes[stock.Instrument()], now, theme)
				ui.Text(c, quote.openText).SingleLine().Ellipsis("…").FontFeatures("tnum").
					TextColor(quote.openColor).Tooltip(quote.openText + "\n" + quote.openHint)
			case 4:
				quote := favoriteQuoteCells(stock, m.quotes[stock.Instrument()], now, theme)
				if quote.stamp == "" {
					ui.Text(c, quote.changeText).SingleLine().Ellipsis("…").FontFeatures("tnum").
						TextColor(quote.changeColor).Tooltip(quote.changeText + "\n" + quote.changeHint)
					return
				}
				ui.Column(c).MinWidth(0).AlignItems(ui.End).Children(func() {
					ui.Text(c, quote.changeText).SingleLine().Ellipsis("…").FontFeatures("tnum").
						TextColor(quote.changeColor).Tooltip(quote.changeText + "\n" + quote.changeHint)
					ui.Text(c, quote.stamp).FontSize(10).SingleLine().FontFeatures("tnum").
						TextColor(theme.TextMuted).Tooltip(quote.changeHint)
				})
			}
		})
		if cell.RowClicked() {
			openRow = row
		}
	})
	if p.returned {
		p.table.Focus(c)
		p.returned = false
	}
	if openRow < 0 && table.Submitted() {
		openRow = p.selected
	}
	if openRow >= 0 && openRow < len(rows) {
		a.openStock(p, rows[openRow], nil)
	}
}

func (a *app) marketControls(c *ui.Context) {
	p := &a.market
	busy := p.catalog.busy() || p.confirm.busy() || p.hkCatalog.busy()
	ui.Row(c).Gap(spaceSM).Wrap().AlignItems(ui.Center).Children(func() {
		input := ui.TextInput(c, &p.query).Label("股票代码或简称").Placeholder("股票代码或简称").
			Width(188).MinHeight(controlHeight).Disabled(busy).OnSubmit(a.searchStocks)
		if p.returned && p.mode == marketLanding {
			input.Focus()
			p.returned = false
		}
		if primaryAction(c, "搜索").Disabled(busy).Clicked() {
			a.searchStocks()
		}
		secondaryAction(c, "搜索记录").Disabled(busy).PopoverMenuButton(func(m *ui.Menu) {
			m.MaxWidth(320)
			if p.history.err != nil {
				message := p.history.err.Error()
				m.Item(message).Disabled(true).Tooltip(message)
			} else if len(p.history.queries) == 0 {
				m.Item("暂无搜索记录").Disabled(true)
			}
			for _, query := range p.history.queries {
				if m.Item(query).ID(query).Tooltip(query).Chosen() {
					p.query = query
					a.searchStocks()
					return
				}
			}
		}, ui.PopoverMenuButtonOptions{
			At: ui.AnchorBottomEnd, Self: ui.AnchorTopEnd,
			Panel: func(panel ui.Element) {
				_, height := c.Size()
				panel.MaxHeight(min(240, height/3-spaceXL))
			},
		})
	})
}

func (a *app) marketBrowseStatus(c *ui.Context) {
	p := &a.market
	switch {
	case p.catalog.busy():
		statusLabel(c, "正在读取股票名单…")
	case p.hkCatalog.busy():
		statusLabel(c, "正在读取港股名单…")
	case p.confirm.busy():
		statusLabel(c, "正在确认股票代码…")
	case p.err != nil:
		errorLabel(c, p.err.Error()).MaxWidth(480)
	}
}

func (a *app) stockTable(c *ui.Context, p *stockBrowser, title string, rows []market.Stock) {
	if p.table.Selected == nil {
		p.selected = -1
		p.table.Selected = &p.selected
	}
	p.table.Key = func(i int) any { return rows[i].Code }
	p.table.Label = func(i int) string { return rows[i].Title() + " " + rows[i].Code }
	selected := p.selected >= 0 && p.selected < len(rows)
	open := false
	ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
		statusLabel(c, fmt.Sprintf("%d 只股票", len(rows)))
		open = secondaryAction(c, "打开详情").Disabled(!selected).Clicked()
	})
	table := dataTable(c, marketTheme, title+"明细", &p.table, []ui.TableColumn{
		{Title: "代码", Width: 100}, {Title: "简称"}, {Title: "交易所", Width: 100},
	}, len(rows), func(row, col int) {
		r := rows[row]
		ui.Text(c, [3]string{r.Code, r.Title(), r.Exchange}[col]).SingleLine().Ellipsis("…")
	})
	if p.returned {
		p.table.Focus(c)
		p.returned = false
	}
	if (open || table.Submitted()) && p.selected >= 0 && p.selected < len(rows) {
		a.openStock(p, rows[p.selected], nil)
	}
}
