package main

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"math/big"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"swimupstream/internal/market"
	"swimupstream/internal/portfolio"
)

func (a *app) portfolioToolbar(c *ui.Context, title string, actions func()) {
	ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(spaceSM).Children(func() {
		pageTitle(c, title)
		ui.Row(c).Wrap().AlignItems(ui.Center).Gap(spaceSM).Children(func() {
			actions()
			if primaryAction(c, "新增成交").Clicked() {
				a.portfolio.positions.notice, a.portfolio.positions.actionError = "", nil
				a.portfolio.editTrade(portfolio.Trade{})
			}
		})
	})
}

func (a *app) portfolioView(c *ui.Context) {
	p := &a.portfolio
	if p.positions.detail != nil {
		a.stockDetailView(c, &p.positions)
		return
	}
	ui.Column(c).Key("portfolio").FillWidth().Grow(1).MinHeight(0).Gap(spaceMD).Children(func() {
		if p.ledgerError != "" {
			ui.Column(c).FillWidth().Grow(1).AlignItems(ui.Center).Justify(ui.Center).Gap(spaceMD).Children(func() {
				pageTitle(c, "成交簿读取失败")
				errorLabel(c, p.ledgerError).MaxWidth(480)
				if primaryAction(c, "重试读取").Clicked() {
					a.openPortfolio()
				}
			})
			return
		}
		if p.ledger == nil {
			return
		}
		p.followTradeDate(c)
		if p.showHistory {
			a.tradeHistory(c)
		} else {
			currencies := p.currencies()
			a.portfolioToolbar(c, "持仓概览", func() {
				if len(currencies) > 1 {
					ui.Select(c, &p.currency, currencies).Label("持仓币种").MinHeight(fieldHeight)
				}
				if secondaryAction(c, "成交记录").Clicked() {
					p.positions.alerts.editingAlerts = false
					p.positions.notice, p.positions.actionError = "", nil
					p.showHistory, p.historyQuery, p.selected = true, "", -1
				}
				if secondaryAction(c, "刷新").Disabled(p.refreshing || len(p.snapshot.Rows) == 0).Clicked() {
					p.positions.notice, p.positions.actionError = "", nil
					a.refreshPortfolio()
				}
			})
			p.overview(c)
			if p.positions.actionError != nil {
				errorLabel(c, p.positions.actionError.Error())
			} else if p.positions.notice != "" {
				statusLabel(c, p.positions.notice)
			}
			if len(p.snapshot.Rows) == 0 {
				p.positions.returned = false
				emptyPanel(c, "暂无持仓")
			} else {
				a.positionTable(c)
			}
		}
		if !p.showHistory && p.positions.alerts.editingAlerts {
			if a.editPriceAlerts(c, p.positions.alerts.stock, &p.positions.alerts.priceAlertEditor) {
				p.positions.notice = "已保存提醒"
			}
		} else {
			a.tradeEditor(c)
		}
	})
}

func (p *portfolioPage) followTradeDate(c *ui.Context) {
	now := time.Now().In(market.Beijing)
	if now.Format(time.DateOnly) != p.date {
		p.revalue(now)
	}
	midnight := time.Date(now.Year(), now.Month(), now.Day()+1, 0, 0, 0, 0, market.Beijing)
	c.After(midnight.Sub(now))
}

func (p *portfolioPage) currencies() []string {
	currencies := slices.Sorted(maps.Keys(p.snapshot.ByCurrency))
	if len(currencies) > 0 && !slices.Contains(currencies, p.currency) {
		p.currency = currencies[0]
	}
	return currencies
}

func (p *portfolioPage) overview(c *ui.Context) {
	theme := c.Theme()
	totals, currency := p.snapshot.Totals, ""
	if selected, ok := p.snapshot.ByCurrency[p.currency]; ok {
		totals = selected
		if p.currency != "CNY" || len(p.snapshot.ByCurrency) > 1 {
			currency = "（" + market.CurrencyUnit(p.currency) + "）"
		}
	}
	if p.ledgerError != "" {
		totals, currency = portfolio.Totals{}, ""
	}
	ui.Row(c).FillWidth().Gap(spaceMD).AlignItems(ui.Stretch).Children(func() {
		metrics := []struct {
			label string
			value *big.Rat
		}{
			{"总市值", totals.Value},
			{"浮动盈亏", totals.Floating},
			{"当日盈亏", totals.DayProfit},
		}
		for i, metric := range metrics {
			ui.Column(c).Basis(0).Grow(1).MinWidth(0).Gap(spaceXS).Padding(spaceMD, spaceLG).
				Background(theme.Surface).Radius(cardRadius).Border(1, theme.Border).Children(func() {
				ui.Text(c, metric.label+currency).FontSize(metaSize).TextColor(theme.TextMuted)
				color := theme.Text
				if i != 0 {
					color = amountColor(theme, metric.value)
				}
				value := moneyText(metric.value, i != 0)
				ui.Text(c, value).FontSize(metricSize).Bold().SingleLine().Ellipsis("…").
					FontFeatures("tnum").TextColor(color).Tooltip(value)
				if i == 2 {
					ui.Text(c, percentText(totals.DayReturn, true)).SingleLine().FontSize(metaSize).FontFeatures("tnum").
						TextColor(amountColor(theme, totals.DayReturn)).Tooltip(dayReturnHint)
				}
			})
		}
	})
	if p.date == "" || p.ledgerError != "" {
		return
	}
	status := p.date + " · 北京时间"
	var failed int
	if p.refreshing {
		status += " · 正在更新行情…"
	} else {
		for _, row := range p.snapshot.Rows {
			if p.quoteErrors[row.Instrument] != nil {
				failed++
			}
		}
		if failed > 0 {
			status += fmt.Sprintf(" · %d 只证券行情更新失败", failed)
		}
	}
	label := statusLabel(c, status).Wrap()
	if failed > 0 {
		label.TextColor(theme.Warning)
	}
}

const dayReturnHint = "当日盈亏率 = 当日盈亏 ÷（日初市值 + 当日买入支出）"

const (
	valueColumn       = "value"
	floatingColumn    = "floating"
	totalProfitColumn = "totalProfit"
	dayColumn         = "day"
	weightColumn      = "weight"
)

func (a *app) positionTable(c *ui.Context) {
	p := &a.portfolio
	browser := &p.positions
	if p.sort.Column == "" {
		p.sort = ui.SortOrder{Column: valueColumn, Descending: true}
	}
	rows := p.positionRows(p.sort)
	if browser.table.Selected == nil {
		browser.selected = -1
		browser.table.Selected = &browser.selected
	}
	browser.table.Sort = &p.sort
	browser.table.Key = func(i int) any { return rows[i].Instrument }
	browser.table.Label = func(i int) string {
		row := rows[i]
		return tradeSecurity{row.Instrument, p.instrumentName(row.Instrument, row.Name)}.label()
	}
	browser.table.CellMenu = func(m *ui.Menu, i, _ int) {
		row := rows[i]
		a.stockActionMenu(m, browser, row.Instrument, row.Name, p.rowStock(row))
	}
	columns := []ui.TableColumn{
		{Title: "证券 / 市值", MinWidth: 145, ID: valueColumn, Sortable: true},
		{Title: "分时图", Width: 114, Align: ui.Center},
		{Title: "浮动盈亏", Width: 94, Align: ui.End, ID: floatingColumn, Sortable: true},
		{Title: "总收益", Width: 104, Align: ui.End, ID: totalProfitColumn, Sortable: true},
		{Title: "当日盈亏", Width: 94, Align: ui.End, ID: dayColumn, Sortable: true},
		{Title: "成本 / 现价", Width: 103, Align: ui.End},
		{Title: "持有数量", Width: 87, Align: ui.End},
		{Title: "仓位比", Width: 82, Align: ui.End, ID: weightColumn, Sortable: true},
	}
	openRow := -1
	tableTheme := *c.Theme()
	tableTheme.Accent = ui.Transparent
	tableTheme.InactiveAccent = ui.Transparent
	tableTheme.AccentText = tableTheme.Text
	var table ui.Element
	ui.Themed(c, &tableTheme).FillWidth().Grow(1).MinHeight(0).Background(ui.Transparent).Children(func() {
		table = dataTable(c, portfolioTheme, "持仓明细", &browser.table, columns, len(rows), func(row, col int) {
			cell := ui.Row(c).Grow(1).AlignSelf(ui.Stretch).AlignItems(ui.Center).
				Justify(columns[col].Align).Cursor(ui.CursorPointer).Children(func() {
				p.positionCell(c, rows[row], col)
			})
			if cell.RowClicked() {
				openRow = row
			}
		})
	})
	if browser.returned {
		browser.table.Focus(c)
		browser.returned = false
	}
	if openRow < 0 && table.Submitted() {
		openRow = browser.selected
	}
	if openRow >= 0 && openRow < len(rows) {
		a.openStock(browser, p.rowStock(rows[openRow]))
	}
}

func (p *portfolioPage) positionRows(order ui.SortOrder) []portfolio.Row {
	rows := slices.Clone(p.snapshot.Rows)
	if _, ok := p.snapshot.ByCurrency[p.currency]; ok {
		rows = slices.DeleteFunc(rows, func(row portfolio.Row) bool {
			return row.Instrument.CurrencyCode() != p.currency
		})
	}
	sortPositionRows(rows, order)
	return rows
}

func sortPositionRows(rows []portfolio.Row, order ui.SortOrder) {
	slices.SortFunc(rows, func(a, b portfolio.Row) int {
		left, right := a.Value, b.Value
		switch order.Column {
		case floatingColumn:
			left, right = a.Floating, b.Floating
		case totalProfitColumn:
			left, right = a.TotalProfit, b.TotalProfit
		case dayColumn:
			left, right = a.DayProfit, b.DayProfit
		case weightColumn:
			left, right = a.Weight, b.Weight
		}
		switch {
		case left == nil && right != nil:
			return 1
		case left != nil && right == nil:
			return -1
		case left != nil && right != nil:
			result := left.Cmp(right)
			if order.Descending {
				result = -result
			}
			if result != 0 {
				return result
			}
		}
		if result := cmp.Compare(a.Instrument.Code, b.Instrument.Code); result != 0 {
			return result
		}
		return cmp.Compare(a.Instrument.Kind, b.Instrument.Kind)
	})
}

func (p *portfolioPage) positionCell(c *ui.Context, row portfolio.Row, col int) {
	theme := c.Theme()
	quote := p.quotes[row.Instrument]
	latest := quote.Latest()
	switch col {
	case 0:
		name := p.instrumentName(row.Instrument, row.Name)
		label := row.Instrument.Code
		if row.Quantity == 0 {
			label += " · 当日清仓"
		}
		ui.Column(c).Grow(1).Children(func() {
			ui.Text(c, name).FontWeight(600).Underline().SingleLine().Ellipsis("…").Tooltip(name + " · " + row.Instrument.Code)
			ui.Text(c, moneyText(row.Value, false)+"   "+label).FontSize(11).SingleLine().TextColor(theme.TextMuted)
		})
	case 1:
		drawIntraday(c, quote, quoteHint(quote, p.quoteErrors[row.Instrument]), row.Instrument.Code)
	case 2:
		pnlCell(c, row.Floating, row.Return, "")
	case 3:
		amount := moneyText(row.TotalProfit, true)
		ui.Text(c, amount).SingleLine().Ellipsis("…").FontFeatures("tnum").TextColor(amountColor(theme, row.TotalProfit)).
			Tooltip(amount + "\n总收益 = 历次已实现盈亏 + 当前浮动盈亏（含买卖手续费）")
	case 4:
		pnlCell(c, row.DayProfit, row.DayReturn, dayReturnHint)
	case 5:
		ui.Column(c).AlignItems(ui.End).Children(func() {
			ui.Text(c, priceText(row.UnitCost)).SingleLine().FontFeatures("tnum").TextColor(theme.TextMuted)
			if latest.Price <= 0 {
				ui.Text(c, "—").TextColor(theme.TextMuted)
				return
			}
			text := priceText(portfolio.Yuan(latest.Price))
			err := p.quoteErrors[row.Instrument]
			ui.Text(c, text).SingleLine().FontFeatures("tnum").TextColor(quoteColor(theme, quote)).Tooltip(quoteHint(quote, err))
			if stamp := staleQuoteTime(latest, row.Instrument.Code, err, time.Now()); stamp != "" {
				ui.Text(c, stamp).FontSize(10).SingleLine().TextColor(theme.TextMuted)
			}
		})
	case 6:
		ui.Textf(c, "%d", row.Quantity).SingleLine().FontFeatures("tnum")
	case 7:
		ui.Text(c, percentText(row.Weight, false)).SingleLine().FontFeatures("tnum")
	}
}

func pnlCell(c *ui.Context, amount, rate *big.Rat, hint string) {
	ui.Column(c).AlignItems(ui.End).Children(func() {
		ui.Text(c, moneyText(amount, true)).SingleLine().FontFeatures("tnum").TextColor(amountColor(c.Theme(), amount))
		e := ui.Text(c, percentText(rate, true)).FontSize(11).SingleLine().FontFeatures("tnum").TextColor(amountColor(c.Theme(), rate))
		if hint != "" {
			e.Tooltip(hint)
		}
	})
}

func moneyText(value *big.Rat, signed bool) string {
	if value == nil {
		return "—"
	}
	text := value.FloatString(2)
	if text == "-0.00" {
		return "0.00"
	}
	if signed && value.Sign() > 0 && text != "0.00" {
		return "+" + text
	}
	return text
}

func priceText(price *big.Rat) string {
	if price == nil {
		return "—"
	}
	return strings.TrimRight(strings.TrimRight(price.FloatString(market.PriceDecimals), "0"), ".")
}

func percentText(value *big.Rat, signed bool) string {
	if value == nil {
		return "—"
	}
	return moneyText(new(big.Rat).Mul(value, big.NewRat(100, 1)), signed) + "%"
}

func amountColor(theme *ui.Theme, value *big.Rat) ui.Color {
	if value == nil {
		return theme.TextMuted
	}
	return changeColor(theme, value.Sign())
}

func changeColor(theme *ui.Theme, sign int) ui.Color {
	if sign > 0 {
		return gainColor
	}
	if sign < 0 {
		return lossColor
	}
	return theme.Text
}

func quoteColor(theme *ui.Theme, quote market.Quote) ui.Color {
	if quote.PreviousClose <= 0 {
		return theme.Text
	}
	return changeColor(theme, cmp.Compare(quote.Latest().Price, quote.PreviousClose))
}

func quoteHint(quote market.Quote, err error) string {
	hint := "暂无分时行情"
	if latest := quote.Latest(); !latest.At.IsZero() {
		hint = "行情时间 " + latest.At.In(market.Beijing).Format(time.DateTime) + "（北京时间）"
		if quote.Source != "" {
			hint += " · " + quote.Source
		}
		if quote.PreviousClose > 0 {
			hint += " · 昨收 " + priceText(portfolio.Yuan(quote.PreviousClose))
		}
	}
	if err != nil {
		hint += "\n" + err.Error()
	} else if quote.MinuteError != nil {
		hint += "\n" + quote.MinuteError.Error()
	}
	return hint
}

func staleQuoteTime(quote market.MinuteQuote, code string, err error, now time.Time) string {
	if quote.At.IsZero() {
		return ""
	}
	at, now := quote.At.In(market.Beijing), now.In(market.Beijing)
	if err != nil || at.Format(time.DateOnly) != now.Format(time.DateOnly) ||
		market.TradingSessionFor(code, now) >= 0 && (now.Sub(at) > 2*time.Minute || at.Sub(now) > 2*time.Minute) {
		return at.Format("01-02 15:04")
	}
	return ""
}

func drawIntraday(c *ui.Context, quote market.Quote, hint, code string) {
	if len(quote.Minutes) == 0 {
		ui.Text(c, "—").TextColor(c.Theme().TextMuted).Tooltip(hint)
		return
	}
	theme := c.Theme()
	baseline := theme.TextMuted.Alpha(0.5)
	ref := quote.PreviousClose
	low, high := quote.Minutes[0].Price, quote.Minutes[0].Price
	for _, point := range quote.Minutes {
		low, high = min(low, point.Price), max(high, point.Price)
	}
	if ref > 0 {
		low, high = min(low, ref), max(high, ref)
	}
	ui.Box(c).Size(90, 36).Role(ui.RoleImage).Label(code + " 分时图").Description(hint).Tooltip(hint).Draw(func(p *ui.Painter, r ui.Rect) {
		xAt := func(at time.Time) float32 {
			offset, duration := sessionOffset(at, code)
			return r.X + 1 + (r.W-2)*offset/duration
		}
		y := func(price int64) float32 {
			if low == high {
				return r.Y + r.H/2
			}
			return r.Y + 2 + (r.H-4)*float32(high-price)/float32(high-low)
		}
		var refY float32
		if ref > 0 {
			refY = y(ref)
			for offset := float32(0); offset < r.W; offset += 6 {
				p.Line(r.X+offset, refY, r.X+min(r.W, offset+3), refY, 1, baseline)
			}
		}
		if len(quote.Minutes) == 1 {
			point := quote.Minutes[0]
			x, py := xAt(point.At), y(point.Price)
			dotColor := theme.Text
			if ref > 0 {
				dotColor = changeColor(theme, cmp.Compare(point.Price, ref))
			}
			p.Fill(ui.Rect{X: x - 1.5, Y: py - 1.5, W: 3, H: 3}, dotColor, 1.5)
			return
		}
		var paths [3]ui.Path // 0: below ref, 1: equal/no ref, 2: above ref
		var used [3]bool
		active := -1
		add := func(sign int, x0, y0, x1, y1 float32) {
			idx := sign + 1
			if active != idx {
				paths[idx].MoveTo(x0, y0)
			}
			paths[idx].LineTo(x1, y1)
			used[idx] = true
			active = idx
		}
		prev := quote.Minutes[0]
		px, py := xAt(prev.At), y(prev.Price)
		for _, point := range quote.Minutes[1:] {
			x, ny := xAt(point.At), y(point.Price)
			if ref <= 0 {
				add(0, px, py, x, ny)
			} else {
				s0, s1 := cmp.Compare(prev.Price, ref), cmp.Compare(point.Price, ref)
				if s0*s1 < 0 {
					cx := px + (x-px)*float32((float64(prev.Price)-float64(ref))/(float64(prev.Price)-float64(point.Price)))
					add(s0, px, py, cx, refY)
					add(s1, cx, refY, x, ny)
				} else {
					sign := s0
					if sign == 0 {
						sign = s1
					}
					add(sign, px, py, x, ny)
				}
			}
			prev, px, py = point, x, ny
		}
		colors := [3]ui.Color{lossColor, theme.Text, gainColor}
		for _, idx := range [...]int{1, 0, 2} {
			if used[idx] {
				p.StrokePath(&paths[idx], 1.3, colors[idx])
			}
		}
	})
}

var moreActionsIcon = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="currentColor"><circle cx="3" cy="8" r="1.4"/><circle cx="8" cy="8" r="1.4"/><circle cx="13" cy="8" r="1.4"/></svg>`))

func (p *portfolioPage) tradeActionLabel(trade portfolio.Trade) string {
	return fmt.Sprintf("更多操作 · %s %s %s",
		p.instrumentName(trade.Instrument, trade.Name),
		sideLabel(trade.Side),
		trade.At.In(market.Beijing).Format(time.DateTime))
}

const tradeHistoryFilterLabel = "筛选成交记录"

func (a *app) tradeHistory(c *ui.Context) {
	p := &a.portfolio
	allTrades := p.ledger.Trades()
	slices.Reverse(allTrades)
	if len(allTrades) == 0 {
		p.historyQuery = ""
	}
	a.portfolioToolbar(c, "成交记录", func() {
		if len(allTrades) > 0 {
			if ui.SearchField(c, &p.historyQuery).Label(tradeHistoryFilterLabel).
				Placeholder("股票代码或简称").Width(188).MinHeight(controlHeight).Changed() {
				p.selected = -1
			}
		}
		if secondaryAction(c, "返回持仓").Clicked() {
			p.showHistory, p.historyQuery, p.selected = false, "", -1
		}
	})
	if p.historyError != "" {
		errorLabel(c, p.historyError)
	}
	if len(allTrades) == 0 {
		emptyPanel(c, "暂无成交")
		return
	}
	trades := p.filterTrades(allTrades)
	if p.selected >= len(trades) {
		p.selected = -1
	}
	if foldSearchQuery(p.historyQuery) != "" {
		if len(trades) == 0 {
			emptyPanel(c, "没有匹配的成交记录")
			return
		}
		statusLabel(c, fmt.Sprintf("共 %d 条匹配成交", len(trades))).Key("history-filter-status")
	}
	p.history.Selected = &p.selected
	p.history.Key = func(i int) any { return trades[i].ID }
	p.history.Label = func(i int) string {
		trade := trades[i]
		return p.instrumentName(trade.Instrument, trade.Name) + " " + sideLabel(trade.Side)
	}
	p.history.HeaderCell = func(cell ui.Element, col int) {
		if col == 6 {
			cell.Label("操作")
		}
	}
	if dataTable(c, portfolioTheme, "成交记录", &p.history, []ui.TableColumn{
		{Title: "成交时间", Width: 164}, {Title: "证券", MinWidth: 140},
		{Title: "方向", Width: 58}, {Title: "成交数量", Width: 90, Align: ui.End},
		{Title: "成交价", Width: 93, Align: ui.End}, {Title: "手续费", Width: 86, Align: ui.End},
		{ID: "actions", Width: 48, Align: ui.End, Fixed: true},
	}, len(trades), func(row, col int) {
		trade := trades[row]
		if col == 6 {
			more := ui.Button(c, "").Size(28, 28).Padding(0).Radius(14).
				Label(p.tradeActionLabel(trade)).Tooltip("更多操作")
			more.Children(func() { ui.Icon(c, moreActionsIcon).Size(16, 16) })
			more.PopoverMenuButton(func(m *ui.Menu) {
				if m.Item("修改").Chosen() {
					p.editTrade(trade)
				}
				if m.Item("删除").Chosen() {
					p.deleteTrade = trade
					p.confirmDelete = true
				}
			}, ui.PopoverMenuButtonOptions{At: ui.AnchorBottomEnd, Self: ui.AnchorTopEnd})
			return
		}
		values := [6]string{
			trade.At.In(market.Beijing).Format(time.DateTime),
			p.instrumentName(trade.Instrument, trade.Name) + " · " + trade.Instrument.Code,
			sideLabel(trade.Side), strconv.FormatInt(trade.Quantity, 10),
			priceText(portfolio.Yuan(trade.Price)), moneyText(portfolio.Yuan(trade.Fee), false),
		}
		if unit := market.CurrencyUnit(trade.Instrument.CurrencyCode()); unit != "元" {
			values[4] += " " + unit
			values[5] += " " + unit
		}
		ui.Text(c, values[col]).SingleLine().Ellipsis("…").FontFeatures("tnum")
	}).Submitted() && p.selected >= 0 && p.selected < len(trades) {
		p.editTrade(trades[p.selected])
	}
	if p.confirmDelete {
		trade := p.deleteTrade
		message := fmt.Sprintf("%s · %s %d · %s\n删除后将重新计算持仓和盈亏。", p.instrumentName(trade.Instrument, trade.Name),
			sideLabel(trade.Side), trade.Quantity, trade.At.In(market.Beijing).Format(time.DateTime))
		if ui.AlertDialog(c, &p.confirmDelete, "删除这笔成交？", message, "确认删除", "取消") == 0 {
			a.removeTrade()
		}
	}
}

func (a *app) tradeEditor(c *ui.Context) bool {
	p := &a.portfolio
	if !p.editing {
		return false
	}
	f := &p.form
	busy := f.lookup.busy()
	locals := a.localTradeSecurities()
	title := "新增成交"
	if f.id != 0 {
		title = "修改成交"
	}
	_, height := c.Size()
	saved := false
	ui.Modal(c, &p.editing, func() {
		ui.Column(c).Width(488).Gap(spaceMD).Children(func() {
			pageTitle(c, title)
			ui.Scroll(c).FillWidth().MaxHeight(height - 160).Gap(spaceSM).Disabled(busy).Children(func() {
				var security tradeSecurity
				ui.Row(c).FillWidth().Gap(spaceSM).Children(func() {
					a.tradeSecurityField(c, f, locals).Grow(2).Basis(0).MinWidth(0)
					security = a.resolveTradeSecurity(locals)
					if security.Kind == market.ETFKind {
						placeholder := security.name
						if placeholder == "" {
							placeholder = "选填"
						}
						tradeField(c, "证券简称", &f.name, placeholder).Grow(1).Basis(0).MinWidth(0)
					} else {
						name := security.name
						if name == "" {
							name = "—"
						}
						ui.Field(c, "证券简称", func() {
							ui.Text(c, name).SingleLine().Ellipsis("…").MinHeight(fieldHeight).Padding(6, spaceSM).
								TextColor(c.Theme().TextMuted).Tooltip(name)
						}).Grow(1).Basis(0).MinWidth(0)
					}
				})
				unit := "元"
				if market.IsHongKong(security.Code) {
					unit = "交易币种"
					if security.Currency != "" {
						unit = market.CurrencyUnit(security.Currency)
					}
				}
				ui.Row(c).FillWidth().Gap(spaceSM).Children(func() {
					ui.Field(c, "方向", func() {
						ui.RadioGroup(c, func() {
							ui.Radio(c, &f.side, portfolio.Buy, buyLabel).MinHeight(fieldHeight)
							ui.Radio(c, &f.side, portfolio.Sell, sellLabel).MinHeight(fieldHeight)
						}).Row().Gap(spaceMD).Label("方向")
					}).Shrink(0)
					if f.id != 0 {
						tradeField(c, "成交时间（北京时间）", &f.at, "YYYY-MM-DD HH:MM:SS").Grow(1).Basis(0)
					}
				})
				ui.Row(c).FillWidth().Gap(spaceSM).Children(func() {
					tradeField(c, "数量（股 / 份）", &f.quantity, "正整数").Grow(1).Basis(0)
					tradeField(c, "成交价（"+unit+"）", &f.price, "").Grow(1).Basis(0)
					if f.id != 0 {
						tradeField(c, "手续费（"+unit+"）", &f.fee, "0.00").Grow(1).Basis(0)
					}
				})
				if f.err != "" {
					errorLabel(c, f.err)
				} else if busy {
					statusLabel(c, "正在核对港股交易币种…")
				}
			})
			ui.Row(c).Justify(ui.End).Gap(spaceSM).Children(func() {
				if secondaryAction(c, "取消").Clicked() {
					p.editing = false
				}
				if primaryAction(c, "保存成交").Disabled(busy).Clicked() {
					saved = a.saveTrade()
				}
			})
		})
	}).Label(title).Padding(spaceLG).Radius(dialogRadius).Background(c.Theme().Surface).Border(1, c.Theme().Border)
	if !p.editing {
		f.resetSearch("")
	}
	return saved
}

const (
	tradeSecurityLabel  = "证券代码或简称"
	tradeQuickPickLabel = "持仓 / 自选"
)

func (a *app) tradeSecurityField(c *ui.Context, f *tradeForm, locals map[string]tradeSecurity) ui.Element {
	return ui.Field(c, tradeSecurityLabel, func() {
		ui.Row(c).FillWidth().Gap(spaceXS).AlignItems(ui.Center).Children(func() {
			a.tradeSearch(c, f)
			ui.PopoverMenuButton(c, tradeQuickPickLabel, func(m *ui.Menu) {
				m.MaxWidth(280)
				for _, code := range slices.Sorted(maps.Keys(locals)) {
					security := locals[code]
					if security.Kind == market.StockKind && a.portfolio.stockNames[code] != "" {
						security.name = a.portfolio.stockNames[code]
					}
					label := security.label()
					if m.Item(label).ID(code).Tooltip(label).Chosen() {
						f.chooseSecurity(security)
					}
				}
				if err := a.market.watchError; err != nil {
					if m.Item("重试读取自选").Tooltip(err.Error()).Chosen() {
						a.openWatch()
					}
				} else if len(locals) == 0 {
					m.Item("暂无持仓或自选证券").Disabled(true)
				}
			}, ui.PopoverMenuButtonOptions{
				At: ui.AnchorBottomEnd, Self: ui.AnchorTopEnd,
				Panel: func(panel ui.Element) { panel.MaxHeight(5 * fieldHeight) },
			}).Label(tradeQuickPickLabel).MinHeight(fieldHeight).Shrink(0)
		})
	})
}

func (a *app) tradeSearch(c *ui.Context, f *tradeForm) {
	t := c.Theme()
	combo := ui.ComboboxBase(c, &f.code)
	combo.Input.Label(tradeSecurityLabel).Placeholder(tradeSecurityLabel).AutoComplete(ui.AutoCompleteList).
		Grow(1).Basis(0).MinWidth(0).MinHeight(fieldHeight).Padding(spaceXS, spaceSM).Radius(t.Radius).
		Background(t.Surface).Border(1, t.Border).FocusRing(true)
	changed := combo.Input.Changed()
	query := strings.TrimSpace(f.code)
	parsed := market.SecurityByCode(query)
	if changed && query != f.selected.Code && (parsed.Code == "" || parsed.Code != f.selected.Code) {
		f.name = ""
	}
	if query != f.searchQuery {
		f.resetSearch(query)
	}
	search := func(retry bool) {
		if a.window == nil || f.search.busy() || !f.search.at.IsZero() || (f.search.err != nil && !retry) {
			return
		}
		scope, cancel := context.WithCancel(a.ctx)
		f.cancelSearch = cancel
		readMarket(a, scope, &f.search, a.securitySearch(query, 250*time.Millisecond), func() {
			f.cancelSearch = nil
			cancel()
		})
	}
	if query == "" || parsed.Code != "" || len(query) == 6 && strings.Trim(query, "0123456789") == "" {
		combo.SetOpen(false)
		if parsed.Code != "" && (f.selected.Code != parsed.Code ||
			market.IsHongKong(parsed.Code) && !market.ValidCurrency(f.selected.Currency)) {
			search(false)
		}
	}
	matches := f.search.value
	if a.window == nil && f.search.at.IsZero() && !f.search.busy() && f.search.err == nil {
		matches = a.localStockMatches(query)
	}
	combo.Popup(func(panel ui.Element) {
		panel.Width(280).Padding(spaceXS).Radius(cardRadius).Background(t.Surface).Border(1, t.Border)
		search(false)
		option := func(code, label string) {
			item := combo.Item(code).Label(label).FillWidth().MinHeight(fieldHeight).
				Padding(0, spaceSM).AlignItems(ui.Center).Radius(t.Radius)
			if item.Highlighted() {
				item.Background(t.Accent).TextColor(t.AccentText)
			}
			item.Children(func() { ui.Text(c, label).SingleLine().Ellipsis("…").Tooltip(label) })
		}
		const maxMatches = 12
		if len(matches) > 0 {
			ui.Scroll(c).FillWidth().MaxHeight(3 * fieldHeight).KeepScrollbars(true).Children(func() {
				for _, match := range matches[:min(len(matches), maxMatches)] {
					option(match.Code, tradeSecurity{match.Instrument(), match.Name}.label())
				}
			})
		}
		switch {
		case f.search.err != nil:
			option("", "搜索失败，点击重试")
		case f.search.busy():
			statusLabel(c, "正在搜索证券…").Padding(spaceXS, spaceSM)
		case len(matches) > maxMatches:
			statusLabel(c, "继续输入以缩小范围").Padding(spaceXS, spaceSM)
		case len(matches) == 0:
			statusLabel(c, "没有匹配的证券").Padding(spaceSM)
		}
	})
	if code, chosen := combo.Chosen(); chosen {
		if code == "" {
			search(true)
			combo.SetOpen(true)
		} else if i := slices.IndexFunc(matches, func(stock market.Stock) bool { return stock.Code == code }); i >= 0 {
			match := matches[i]
			f.chooseSecurity(tradeSecurity{match.Instrument(), match.Name})
			f.resetSearch("")
		}
	}
}

func tradeField(c *ui.Context, label string, value *string, placeholder string) ui.Element {
	return ui.Field(c, label, func() {
		ui.TextInput(c, value).Label(label).Placeholder(placeholder).MinHeight(fieldHeight).FillWidth()
	})
}
