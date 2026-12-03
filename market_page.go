package main

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"
	"swimupstream/internal/market"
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
	marketPopular
)

type stockBrowser struct {
	table       ui.ListState
	selected    int
	returned    bool
	detail      *stockDetail
	recent      []*stockDetail
	notice      string
	actionError error
	alerts      listPriceAlertEditor
}

func (a *app) stockActionMenu(m *ui.Menu, browser *stockBrowser, instrument market.Instrument, name string, stock market.Stock) {
	if m.Item("新增成交").Chosen() {
		a.openListTrade(browser, instrument, name)
	}
	if m.Item("提醒").Chosen() {
		a.openListPriceEditor(browser, stock)
	}
}

type marketPage struct {
	stockBrowser
	mode         browseMode
	query        string
	history      searchHistory
	err          error
	catalog      marketRead[[]market.Stock]
	search       marketRead[[]market.Stock]
	cancelSearch context.CancelFunc
	matches      []market.Stock
	popular      marketRead[[]market.PopularStock]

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
	p.stopSearch()
	p.mode, p.matches = marketLanding, nil
	p.selected, p.err, p.returned = -1, nil, true
	p.table = ui.ListState{}
}

func (p *marketPage) stopSearch() {
	if p.cancelSearch != nil {
		p.cancelSearch()
		p.cancelSearch = nil
	}
	p.search = marketRead[[]market.Stock]{}
}

func (p *marketPage) showMatches(matches []market.Stock) {
	p.mode, p.matches = marketMatches, matches
	p.selected, p.err = -1, nil
	p.table = ui.ListState{}
}

func (a *app) openPopular() {
	p := &a.market
	p.stopSearch()
	p.mode, p.matches, p.err = marketPopular, nil, nil
	p.selected, p.returned = -1, false
	p.table = ui.ListState{}
	a.loadPopular(false)
}

func (a *app) loadPopular(force bool) {
	p := &a.market
	if entry, ok := a.detailCache.popular(); ok && entry.At.After(p.popular.at) {
		p.popular.value, p.popular.at, p.popular.err = entry.Value, entry.At, nil
	}
	stale := force || p.popular.err != nil || !fixedFresh(p.popular.at, time.Now(), popularMaxAge)
	readSection(a, a.ctx, &p.popular, stale, market.Popularity, func(rows []market.PopularStock, at time.Time) {
		a.detailCache.savePopular(rows, at)
	})
}

func (a *app) popularStock(row market.PopularStock) market.Stock {
	if i := slices.IndexFunc(a.market.catalog.value, func(s market.Stock) bool { return s.Code == row.Code }); i >= 0 {
		stock := a.market.catalog.value[i]
		if stock.Name == "" {
			stock.Name = row.Name
		}
		return stock
	}
	stock := market.SecurityByCode(row.Code)
	if stock.Code == "" {
		stock.Code = row.Code
	}
	stock.Name = row.Name
	return stock
}

func (a *app) loadLocalStocks() {
	p := &a.market
	if p.catalog.value != nil {
		return
	}
	readMarket(a, a.ctx, &p.catalog, market.LocalStocks, func() {
		if p.catalog.err == nil {
			a.portfolio.setStockNames(p.catalog.value)
		}
	})
}

func (a *app) localStockMatches(query string) []market.Stock {
	securities := a.localTradeSecurities()
	stocks := make([]market.Stock, 0, len(securities))
	for _, code := range slices.Sorted(maps.Keys(securities)) {
		security := securities[code]
		stock := market.SecurityByCode(code)
		if stock.Code != "" {
			stock.Name, stock.Currency = security.name, security.Currency
			stocks = append(stocks, stock)
		}
	}
	matches := matchStocks(slices.Concat(a.market.catalog.value, stocks), query)
	seen := make(map[string]bool, len(matches))
	return slices.DeleteFunc(matches, func(stock market.Stock) bool {
		duplicate := seen[stock.Code]
		seen[stock.Code] = true
		return duplicate
	})
}

func (a *app) securitySearch(query string, delay time.Duration) func(context.Context) ([]market.Stock, error) {
	offline := a.localStockMatches(query)
	catalogLoaded := a.market.catalog.value != nil
	return func(ctx context.Context) ([]market.Stock, error) {
		if delay > 0 {
			timer := time.NewTimer(delay)
			defer timer.Stop()
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-timer.C:
			}
		}
		matches, err := a.data.SearchSecurities(ctx, query)
		if len(matches) > 0 || ctx.Err() != nil {
			return matches, err
		}
		if len(offline) > 0 {
			return offline, nil
		}
		if !catalogLoaded {
			if stocks, loadErr := market.LocalStocks(ctx); loadErr == nil {
				if matches := matchStocks(stocks, query); len(matches) > 0 {
					return matches, nil
				}
			}
		}
		return nil, err
	}
}

func (a *app) searchStocks() {
	p := &a.market
	if p.search.busy() {
		return
	}
	query := strings.TrimSpace(p.query)
	p.err = nil
	if query == "" {
		p.err = errors.New("请输入股票代码或简称")
		return
	}
	p.history.remember(query)
	stock := market.StockByCode(query)
	show := func(matches []market.Stock, err error) {
		if len(matches) == 0 && stock.Exchange == "HK" && (err != nil || a.window == nil) {
			a.openStock(&p.stockBrowser, stock)
			return
		}
		a.showStockSearch(matches, err)
	}
	if a.window == nil {
		show(a.localStockMatches(query), nil)
		return
	}
	p.stopSearch()
	scope, cancel := context.WithCancel(a.ctx)
	p.cancelSearch = cancel
	readMarket(a, scope, &p.search, a.securitySearch(query, 0), func() {
		cancel()
		p.cancelSearch = nil
		show(p.search.value, p.search.err)
	})
}

func (a *app) showStockSearch(matches []market.Stock, err error) {
	p := &a.market
	switch {
	case err != nil:
		p.err = fmt.Errorf("证券搜索失败 · %w", err)
	case len(matches) == 0:
		p.err = errors.New("没有匹配的股票")
	case len(matches) == 1:
		a.openStock(&p.stockBrowser, matches[0])
	default:
		p.showMatches(matches)
	}
}

func (a *app) openStock(p *stockBrowser, stock market.Stock) {
	if p == &a.market.stockBrowser {
		a.market.stopSearch()
	}
	p.alerts.editingAlerts = false
	p.notice, p.actionError = "", nil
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
	if known := a.knownQuote(detail.stock.Instrument(), detail); known.Latest().Price > 0 {
		known.MinuteError = nil
		detail.quote.value = known
	}
	a.hydrateStockDetail(detail)
	a.loadStockHeader(detail, true)
	a.loadStockSection(detail, false)
}

func (p *stockBrowser) closeStock() {
	if p.detail != nil {
		p.detail.cancel()
		p.detail.editingAlerts = false
		p.detail.replayOpen = false
		p.detail.boardOpen = false
		p.detail.seatOpen = false
		p.detail.tradesOpen = false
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
	switch p.mode {
	case marketLanding:
		ui.Column(c).Key("market-landing").FillWidth().Grow(1).MinHeight(0).Gap(spaceLG).
			AlignItems(ui.Center).Justify(ui.Center).Children(func() {
			pageTitle(c, "沪深港行情").Font("Songti SC").FontWeight(500)
			a.marketControls(c)
			a.marketBrowseStatus(c)
		})
		return
	case marketPopular:
		a.popularPageView(c)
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

func (a *app) popularPageView(c *ui.Context) {
	p := &a.market
	returnHome := false
	openRow := -1
	rows := p.popular.value
	ui.Column(c).Key("market-popular").FillWidth().Grow(1).MinHeight(0).Gap(spaceSM).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Wrap().Gap(spaceSM).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(spaceSM).Children(func() {
				returnHome = secondaryAction(c, "返回首页").Clicked()
				pageTitle(c, "热度排名")
			})
			if secondaryAction(c, "刷新").Disabled(p.popular.busy()).Clicked() {
				a.loadPopular(true)
			}
		})
		if len(rows) == 0 {
			p.returned = false
			if p.popular.busy() {
				emptyPanel(c, "正在加载热度排名…")
				return
			}
			readFeedback(c, "热度排名", p.popular, func() { a.loadPopular(true) })
			emptyPanel(c, "暂无热度排名数据")
			return
		}
		readFeedback(c, "热度排名", p.popular, func() { a.loadPopular(true) })
		status := fmt.Sprintf("同花顺热股 · 共 %d 只", len(rows))
		if p.popular.err == nil && !p.popular.at.IsZero() {
			status += fmt.Sprintf(" · %s 获取（北京时间）", p.popular.at.In(market.Beijing).Format("01-02 15:04"))
		}
		statusLabel(c, status)
		if p.selected >= len(rows) {
			p.selected = -1
		}
		if p.table.Selected == nil {
			p.selected = -1
			p.table.Selected = &p.selected
		}
		p.table.Key = func(i int) any { return rows[i].Code }
		p.table.Label = func(i int) string {
			item := rows[i]
			name := item.Name
			if name == "" {
				name = item.Code
			}
			return fmt.Sprintf("第 %d 名 %s %s", item.Rank, name, item.Code)
		}
		columns := []ui.TableColumn{
			{Title: "排名", Width: 60, Align: ui.End},
			{Title: "代码", Width: 100},
			{Title: "简称", MinWidth: 100},
			{Title: "涨跌幅", Width: 100, Align: ui.End},
			{Title: "热度", Width: 100, Align: ui.End},
		}
		table := dataTable(c, marketTheme, "同花顺热股百强", &p.table, columns, len(rows), func(row, col int) {
			cell := ui.Row(c).Grow(1).MinWidth(0).AlignSelf(ui.Stretch).AlignItems(ui.Center).
				Justify(columns[col].Align).Cursor(ui.CursorPointer).Children(func() {
				item := rows[row]
				name := item.Name
				if name == "" {
					name = item.Code
				}
				switch col {
				case 0:
					analysisCell(c, strconv.Itoa(item.Rank))
				case 1:
					analysisCell(c, item.Code).Tooltip(name + " · " + item.Code)
				case 2:
					ui.Text(c, name).FontWeight(600).Underline().SingleLine().Ellipsis("…").Tooltip(name)
				case 3:
					analysisCell(c, scalar(item.Change, "%", true)).TextColor(numberColor(c, item.Change))
				case 4:
					analysisCell(c, item.Heat)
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
	})
	if returnHome {
		p.showLanding()
	} else if openRow >= 0 && openRow < len(rows) {
		a.openStock(&p.stockBrowser, a.popularStock(rows[openRow]))
	}
}

func (a *app) openFavorites() {
	a.favorites.notice, a.favorites.actionError = "", nil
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
		now := time.Now().In(market.Beijing)
		rows := a.sortedFavorites(now)
		if len(rows) == 0 {
			pageTitle(c, "自选")
			p.selected = -1
			p.returned = false
			p.notice = ""
			emptyPanel(c, "暂无自选股票")
			return
		}
		a.favoritesTable(c, p, rows, now)
		if p.alerts.editingAlerts {
			if a.editPriceAlerts(c, p.alerts.stock, &p.alerts.priceAlertEditor) {
				p.notice = "已保存提醒"
			}
		} else if a.tradeEditor(c) {
			p.notice = "已保存成交"
		}
	})
}

func (a *app) removeFavoriteFromList(p *stockBrowser, stock market.Stock) {
	p.notice = ""
	p.actionError = a.removeFavorite(stock)
	if p.actionError == nil {
		a.menuBar.favoriteError = nil
		p.notice = "已移出自选"
	}
}

func (a *app) favoritesTable(c *ui.Context, p *stockBrowser, rows []market.Stock, now time.Time) {
	if p.table.Selected == nil {
		p.selected = -1
		p.table.Selected = &p.selected
	}
	if p.selected >= len(rows) {
		p.selected = len(rows) - 1
	}
	a.favoritesSort = a.favoritesSortOrder()
	beforeSort := a.favoritesSort
	p.table.Sort = &a.favoritesSort
	p.table.KeepOffset = true
	p.table.Key = func(i int) any { return rows[i].Code }
	p.table.Label = func(i int) string { return rows[i].Title() + " " + rows[i].Code }
	p.table.Reorder = func(moved []int, to int) {
		p.notice = ""
		a.reorderFavorites(rows, moved, to, func(err error) { p.actionError = err })
	}
	p.table.CellMenu = func(m *ui.Menu, i, _ int) {
		stock := rows[i]
		a.stockActionMenu(m, p, stock.Instrument(), stock.Name, stock)
		if m.Item("删除").Chosen() {
			a.removeFavoriteFromList(p, stock)
		}
	}
	m := &a.menuBar
	ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(spaceSM).Children(func() {
		pageTitle(c, "自选")
		ui.Row(c).Wrap().AlignItems(ui.Center).Gap(spaceSM).Children(func() {
			toolbarSortButton(c, "自选排序", favoriteSortOptions, a.favoritesSort, func(order ui.SortOrder) {
				p.notice = ""
				a.setFavoritesSort(order, rows, func(err error) { p.actionError = err })
			})
			if secondaryAction(c, "刷新").Disabled(m.refreshing).Clicked() {
				p.notice, p.actionError = "", nil
				a.refreshFavoriteQuotes()
			}
		})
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
	if p.actionError != nil {
		errorLabel(c, p.actionError.Error())
	} else if p.notice != "" {
		statusLabel(c, p.notice)
	}
	midnight := time.Date(now.Year(), now.Month(), now.Day()+1, 0, 0, 0, 0, market.Beijing)
	c.After(midnight.Sub(now))
	columns := []ui.TableColumn{
		{Title: "代码", Width: 100, ID: favCodeColumn, Sortable: true},
		{Title: "简称", MinWidth: 100, ID: favNameColumn, Sortable: true},
		{Title: "交易所", Width: 84, ID: favExchangeColumn, Sortable: true},
		{Title: "开盘价", Width: 128, Align: ui.End, ID: favOpenColumn, Sortable: true},
		{Title: "涨跌幅", Width: 128, Align: ui.End, ID: favChangeColumn, Sortable: true},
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
	if table.Changed() && a.favoritesSort != beforeSort {
		p.notice = ""
		a.setFavoritesSort(a.favoritesSort, rows, func(err error) { p.actionError = err })
	}
	if p.returned {
		p.table.Focus(c)
		p.returned = false
	}
	if openRow < 0 && table.Submitted() {
		openRow = p.selected
	}
	if openRow >= 0 && openRow < len(rows) {
		a.openStock(p, rows[openRow])
	}
}

func (a *app) marketControls(c *ui.Context) {
	p := &a.market
	busy := p.search.busy()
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
		if p.mode == marketLanding && secondaryAction(c, "热度排名").Clicked() {
			a.openPopular()
		}
	})
}

func (a *app) marketBrowseStatus(c *ui.Context) {
	p := &a.market
	switch {
	case p.search.busy():
		statusLabel(c, "正在搜索证券…")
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
		a.openStock(p, rows[p.selected])
	}
}
