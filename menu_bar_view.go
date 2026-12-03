package main

import (
	"fmt"
	"math/big"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"swimupstream/internal/market"
	"swimupstream/internal/portfolio"
)

const (
	menuBarWidth          = 270
	menuBarMaxHeight      = 480
	menuBarTradeMinHeight = 370
	menuBarButtonHeight   = 30
	menuBarChangeWidth    = 68
)

func (a *app) menuBarView(c *ui.Context) {
	m, p := &a.menuBar, &a.portfolio
	prefs := c.Preferences()
	prefs.Accent = ui.Transparent
	c.SetTheme(portfolioTheme.controls.WithPreferences(prefs))
	c.Root().Background(c.Theme().Background)
	if p.ledger != nil && p.ledgerError == "" {
		p.followTradeDate(c)
	}
	now := time.Now().In(market.Beijing)
	currencies := p.currencies()
	var positions []portfolio.Row
	if p.ledgerError == "" {
		positions = a.sortedPositionRows(false)
	}
	var favorites []market.Stock
	if a.market.watchError == nil {
		favorites = a.sortedFavorites(now)
	}
	showHoldings := len(positions) > 0 || p.ledgerError != ""
	showFavorites := len(favorites) > 0 || a.market.watchError != nil
	root := ui.Column(c).Fill().Padding(spaceMD).Gap(spaceSM)
	if m.trading {
		root.MinHeight(menuBarTradeMinHeight)
	}
	root.Children(func() {
		a.menuBarOverview(c, currencies)
		if showHoldings || showFavorites {
			ui.Scroll(c).FillWidth().Grow(1).MinHeight(0).Gap(spaceSM).Scrollbars(false).Children(func() {
				var holdings, watchlist ui.Element
				if showHoldings {
					var meta string
					var trailing func()
					if p.ledgerError == "" {
						unit := "元"
						if p.currency != "" {
							unit = market.CurrencyUnit(p.currency)
						}
						meta = fmt.Sprintf("%d 只 · %s", len(positions), unit)
						if m.preferences.HoldingsExpanded {
							trailing = func() {
								menuBarSortButton(c, "持仓排序", holdingSortOptions, a.holdingsSortOrder(), func(order ui.SortOrder) {
									a.setHoldingsSort(order, positions, func(err error) { m.preferenceError = err })
								})
							}
						}
					}
					holdings = menuBarSection(c.Key("menu-holdings"), "持仓", meta, &m.preferences.HoldingsExpanded, trailing, func() {
						a.menuBarPositions(c, positions)
					})
				}
				if showFavorites {
					var meta string
					var trailing func()
					if a.market.watchError == nil {
						meta = fmt.Sprintf("%d 只", len(favorites))
						if m.preferences.FavoritesExpanded {
							trailing = func() {
								menuBarSortButton(c, "自选排序", favoriteSortOptions, a.favoritesSortOrder(), func(order ui.SortOrder) {
									a.setFavoritesSort(order, favorites, func(err error) { m.preferenceError = err })
								})
							}
						}
					}
					watchlist = menuBarSection(c.Key("menu-favorites"), "自选", meta, &m.preferences.FavoritesExpanded, trailing, func() {
						a.menuBarFavorites(c, favorites, now)
					})
				}
				if holdings.Changed() || watchlist.Changed() {
					m.preferenceError = nil
					if err := a.persistMenuBarPreferences(); err != nil {
						m.preferenceError = fmt.Errorf("无法保存列表展开状态 · %w", err)
					}
				}
			})
		}
		if m.tradeError != "" {
			menuBarError(c, m.tradeError)
		}
		if m.preferenceError != nil {
			menuBarError(c, m.preferenceError.Error())
		}
		ui.Row(c).FillWidth().Gap(spaceSM).Justify(ui.End).Children(func() {
			secondaryAction(c, "刷新").MinHeight(menuBarButtonHeight).Height(menuBarButtonHeight).Radius(menuBarButtonHeight / 2).
				Disabled(p.refreshing || m.refreshing).OnClick(a.refreshFavoritesAndPortfolio)
			if !m.panelFromWindow {
				primaryAction(c, "打开主窗口").MinHeight(menuBarButtonHeight).Height(menuBarButtonHeight).Radius(menuBarButtonHeight / 2).
					OnClick(a.showMainWindow)
			}
		})
	})
	a.menuBarTradeModal(c)
}

func (a *app) menuBarOverview(c *ui.Context, currencies []string) {
	p := &a.portfolio
	theme := c.Theme()
	totals, unit := p.snapshot.Totals, "元"
	if selected, ok := p.snapshot.ByCurrency[p.currency]; ok {
		totals = selected
		unit = market.CurrencyUnit(p.currency)
	}
	title := "总市值（" + unit + "）"
	if p.ledgerError != "" {
		totals, title = portfolio.Totals{}, "总市值"
	}
	var pickerHovered bool
	card := ui.Column(c).FillWidth().Role(ui.RoleGroup).Label("打开持仓概览").
		Focusable().FocusRing(true).Cursor(ui.CursorPointer).
		Gap(spaceSM).Padding(10, spaceMD).Radius(cardRadius).Border(1, theme.Border)
	card.Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(spaceSM).Children(func() {
			ui.Text(c, title).FontSize(metaSize).TextColor(theme.TextMuted)
			if len(currencies) > 1 && p.ledgerError == "" {
				picker := ui.Select(c, &p.currency, currencies).Label("持仓币种").MinHeight(26)
				pickerHovered = picker.Hovered()
				if picker.Changed() && a.window != nil {
					a.window.Invalidate()
				}
			}
		})
		value := moneyText(totals.Value, false)
		ui.Text(c, value).FontSize(titleSize).Bold().SingleLine().Ellipsis("…").
			FontFeatures("tnum").TextColor(theme.Text).Tooltip(value)
		ui.Divider(c)
		ui.Row(c).FillWidth().Gap(spaceSM).AlignItems(ui.Stretch).Children(func() {
			floating := moneyText(totals.Floating, true)
			ui.Column(c).Basis(0).Grow(1).MinWidth(0).Gap(2).Children(func() {
				ui.Text(c, "浮动盈亏").FontSize(11).TextColor(theme.TextMuted)
				ui.Text(c, floating).FontSize(15).Bold().SingleLine().Ellipsis("…").
					FontFeatures("tnum").TextColor(amountColor(theme, totals.Floating)).Tooltip(floating)
			})
			dayProfit := moneyText(totals.DayProfit, true)
			dayRate := percentText(totals.DayReturn, true)
			ui.Column(c).Basis(0).Grow(1).MinWidth(0).Gap(2).Children(func() {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(spaceXS).Children(func() {
					ui.Text(c, "当日盈亏").FontSize(11).TextColor(theme.TextMuted)
					ui.Text(c, dayRate).FontSize(11).SingleLine().FontFeatures("tnum").
						TextColor(amountColor(theme, totals.DayReturn)).Tooltip(dayReturnHint)
				})
				ui.Text(c, dayProfit).FontSize(15).Bold().SingleLine().Ellipsis("…").
					FontFeatures("tnum").TextColor(amountColor(theme, totals.DayProfit)).
					Tooltip(dayProfit + "\n" + dayReturnHint)
			})
		})
	})
	pressed, hovered := card.Pressed(), card.Hovered()
	bg := theme.Surface
	if !pickerHovered {
		if pressed {
			bg = theme.SurfacePressed
		} else if hovered {
			bg = theme.SurfaceHover
		}
	}
	card.Background(bg)
	if card.Clicked() {
		a.openPortfolioFromMenuBar()
	}
	if p.ledgerError != "" {
		return
	}
	if p.refreshing {
		statusLabel(c, "正在更新持仓行情…")
		return
	}
	var failed int
	for _, row := range p.snapshot.Rows {
		if p.quoteErrors[row.Instrument] != nil {
			failed++
		}
	}
	if failed > 0 {
		statusLabel(c, fmt.Sprintf("%d 只持仓证券行情更新失败", failed)).TextColor(theme.Warning)
	}
}

func (a *app) menuBarPositions(c *ui.Context, rows []portfolio.Row) {
	p := &a.portfolio
	if p.ledgerError != "" {
		menuBarError(c, p.ledgerError)
		return
	}
	now := time.Now()
	theme := c.Theme()
	menuBarList(c, "菜单栏持仓明细", len(rows), func(i int) {
		row := rows[i]
		quote, err := p.quotes[row.Instrument], p.quoteErrors[row.Instrument]
		latest := quote.Latest()
		currency := row.Instrument.CurrencyCode()
		hint := quoteHint(quote, err)

		code := row.Instrument.Code
		if stamp := staleQuoteTime(latest, row.Instrument.Code, err, now); stamp != "" {
			code += " · " + stamp
		}

		current := menuBarMetric{text: "—", color: theme.TextMuted, hint: "暂无现价\n" + hint}
		if latest.Price > 0 {
			currentPrice := portfolio.Yuan(latest.Price)
			current = menuBarMetric{
				text:  priceText(currentPrice),
				color: theme.Text,
				hint:  "现价 " + menuBarPrice(currentPrice, currency) + "\n" + hint,
			}
		}

		changeText := percentText(row.Return, true)
		change := menuBarMetric{
			text:  changeText,
			color: amountColor(theme, row.Return),
			hint:  "较成本涨跌幅 " + changeText + "\n" + hint,
		}

		cost := menuBarMetric{
			text:  "成本 " + priceText(row.UnitCost),
			color: theme.TextMuted,
			hint:  "每股摊薄成本 " + menuBarPrice(row.UnitCost, currency) + "（含买卖手续费）",
		}

		open := menuBarMetric{text: "今开 —", color: theme.TextMuted, hint: "暂无今日开盘价\n" + hint}
		if openPrice := quote.OpeningPriceOn(now); openPrice > 0 {
			openRat := portfolio.Yuan(openPrice)
			open = menuBarMetric{
				text:  "今开 " + priceText(openRat),
				color: theme.TextMuted,
				hint:  "今日开盘价 " + menuBarPrice(openRat, currency) + "\n" + hint,
			}
		}

		rowEl := menuBarStockRow(c, row.Instrument, p.instrumentName(row.Instrument, row.Name), code, current, change, cost, open,
			func() { a.openHoldingFromMenuBar(row) },
			func() { a.openTradeFromMenuBar(row.Instrument, row.Name) },
			func() { a.openHoldingAlertFromMenuBar(row) },
			nil,
		)
		if len(rows) > 1 {
			attachMenuBarRowDrag(rowEl, theme, i,
				func(idx int) menuBarHoldingDrag { return menuBarHoldingDrag{index: idx} },
				func(d menuBarHoldingDrag) int { return d.index },
				func(from, to int) {
					a.reorderHoldings(rows, []int{from}, to, func(err error) { a.menuBar.preferenceError = err })
				},
			)
		}
	})
}

func (a *app) menuBarFavorites(c *ui.Context, rows []market.Stock, now time.Time) {
	m, p := &a.menuBar, &a.market
	if p.watchError != nil {
		menuBarError(c, p.watchError.Error())
		return
	}
	if m.favoriteError != nil {
		menuBarError(c, m.favoriteError.Error())
	}
	if m.refreshing {
		statusLabel(c, "正在更新自选行情…")
	} else {
		var failed int
		for _, stock := range rows {
			if m.quotes[stock.Instrument()].err != nil {
				failed++
			}
		}
		if failed > 0 {
			statusLabel(c, fmt.Sprintf("%d 只自选证券行情更新失败", failed)).TextColor(c.Theme().Warning)
		}
	}
	theme := c.Theme()
	menuBarList(c, "菜单栏自选明细", len(rows), func(i int) {
		stock := rows[i]
		instrument := stock.Instrument()
		result := m.quotes[instrument]
		latest := result.quote.Latest()
		currency := instrument.CurrencyCode()
		hint := quoteHint(result.quote, result.err)
		cells := favoriteQuoteCells(stock, result, now, theme)

		code := stock.Code
		if currency != "" && currency != "CNY" {
			code += " · " + market.CurrencyUnit(currency)
		}
		if cells.stamp != "" {
			code += " · " + cells.stamp
		}

		current := menuBarMetric{text: "—", color: theme.TextMuted, hint: "暂无现价\n" + hint}
		if latest.Price > 0 {
			currentPrice := portfolio.Yuan(latest.Price)
			current = menuBarMetric{
				text:  priceText(currentPrice),
				color: theme.Text,
				hint:  "现价 " + menuBarPrice(currentPrice, currency) + "\n" + hint,
			}
		}

		change := menuBarMetric{text: cells.changeText, color: cells.changeColor, hint: cells.changeHint}

		open := menuBarMetric{text: "今开 —", color: theme.TextMuted, hint: cells.openHint}
		if openPrice := result.quote.OpeningPriceOn(now); openPrice > 0 {
			open = menuBarMetric{
				text:  "今开 " + priceText(portfolio.Yuan(openPrice)),
				color: theme.TextMuted,
				hint:  "今日开盘价 " + cells.openText + "\n" + hint,
			}
		}

		rowEl := menuBarStockRow(c, stock.Code, stock.Title(), code, current, change, menuBarMetric{}, open,
			func() { a.openFavoriteFromMenuBar(stock, i) },
			func() { a.openTradeFromMenuBar(stock.Instrument(), stock.Name) },
			func() { a.openFavoriteAlertFromMenuBar(stock, i) },
			func() { a.removeFavoriteFromMenuBar(stock) },
		)
		if len(rows) > 1 {
			attachMenuBarRowDrag(rowEl, theme, i,
				func(idx int) menuBarFavoriteDrag { return menuBarFavoriteDrag{index: idx} },
				func(d menuBarFavoriteDrag) int { return d.index },
				func(from, to int) {
					a.reorderFavorites(rows, []int{from}, to, func(err error) { a.menuBar.preferenceError = err })
				},
			)
		}
	})
}

type favoriteQuoteDisplay struct {
	openText, openHint     string
	openColor              ui.Color
	changeText, changeHint string
	changeColor            ui.Color
	stamp                  string
}

func favoriteQuoteCells(stock market.Stock, result quoteResult, now time.Time, theme *ui.Theme) favoriteQuoteDisplay {
	latest := result.quote.Latest()
	hint := quoteHint(result.quote, result.err)
	currency := stock.Instrument().CurrencyCode()
	display := favoriteQuoteDisplay{
		openText: "—", openColor: theme.TextMuted, openHint: "暂无今日开盘价\n" + hint,
		changeText: "—", changeColor: theme.TextMuted,
		stamp: staleQuoteTime(latest, stock.Code, result.err, now),
	}
	if open := result.quote.OpeningPriceOn(now); open > 0 {
		display.openText = menuBarPrice(portfolio.Yuan(open), currency)
		display.openColor = theme.Text
		display.openHint = hint
	}
	switch {
	case latest.Price <= 0:
		display.changeHint = "暂无现价\n" + hint
	case result.quote.PreviousClose <= 0:
		display.changeHint = "暂无昨收价\n" + hint
	default:
		previous := result.quote.PreviousClose
		change := big.NewRat(latest.Price-previous, previous)
		display.changeText = percentText(change, true)
		display.changeColor = amountColor(theme, change)
		display.changeHint = "昨收 " + menuBarPrice(portfolio.Yuan(previous), currency) +
			" · 现价 " + menuBarPrice(portfolio.Yuan(latest.Price), currency) + "\n" + hint
	}
	return display
}

func menuBarPrice(price *big.Rat, currency string) string {
	if price == nil {
		return "—"
	}
	if unit := market.CurrencyUnit(currency); unit != "" {
		return priceText(price) + " " + unit
	}
	return priceText(price)
}

func menuBarSection(c *ui.Context, title, meta string, open *bool, trailing func(), fn func()) ui.Element {
	t := c.Theme()
	var parts ui.CollapsibleParts
	var trigger ui.Element
	ui.Column(c).FillWidth().Gap(spaceXS).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(spaceXS).Children(func() {
			parts = ui.CollapsibleBase(c, open)
			trigger = parts.Trigger.Grow(1).MinWidth(0).Label(title).AlignItems(ui.Center).
				Justify(ui.SpaceBetween).Padding(spaceXS, 6).Radius(t.Radius)
			if trigger.Hovered() {
				trigger.Background(t.SurfaceHover)
			}
			trigger.Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(spaceXS).MinWidth(0).Children(func() {
					ui.Box(c).Size(14, 14).Shrink(0).Rotate(90 * parts.Progress()).Draw(func(p *ui.Painter, r ui.Rect) {
						var path ui.Path
						cx, cy := r.X+r.W/2, r.Y+r.H/2
						path.MoveTo(cx-2, cy-4).LineTo(cx+2.5, cy).LineTo(cx-2, cy+4)
						p.StrokePath(&path, 1.5, t.TextMuted)
					})
					ui.Text(c, title).FontWeight(600).SingleLine()
					if meta != "" {
						ui.Text(c, meta).FontSize(11).TextColor(t.TextMuted).SingleLine().Ellipsis("…").FontFeatures("tnum")
					}
				})
			})
			if trailing != nil {
				trailing()
			}
		})
		if panel := parts.Panel(fn); panel.Valid() {
			panel.FillWidth().Gap(spaceXS)
		}
	})
	return trigger
}

func menuBarList(c *ui.Context, label string, count int, buildRow func(int)) {
	t := c.Theme()
	ui.Column(c).FillWidth().Role(ui.RoleList).Label(label).
		Background(portfolioTheme.table).Radius(cardRadius).Border(1, t.Border).Clip().Children(func() {
		for i := range count {
			if i > 0 {
				ui.Divider(c)
			}
			buildRow(i)
		}
	})
}

type menuBarMetric struct {
	text  string
	color ui.Color
	hint  string
}

func menuBarStockRow(c *ui.Context, key any, name, code string, price, change, subPrice, open menuBarMetric, onOpen, onTrade, onAlert, onDelete func()) ui.Element {
	t := c.Theme()
	row := ui.Column(c).Key(key).FillWidth().Role(ui.RoleListItem).
		Focusable().FocusRing(true).Cursor(ui.CursorPointer).Padding(spaceSM, 10).Gap(3)
	pressed, hovered := row.Pressed(), row.Hovered()
	if pressed {
		row.Background(t.SurfacePressed)
	} else if hovered {
		row.Background(t.SurfaceHover)
	}
	row.Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(spaceSM).Children(func() {
			ui.Text(c, name).Grow(1).Basis(0).MinWidth(0).FontWeight(600).SingleLine().Ellipsis("…").Tooltip(name)
			ui.Text(c, price.text).Shrink(0).FontSize(14).Bold().SingleLine().
				FontFeatures("tnum").TextColor(price.color).Tooltip(price.hint)
			ui.Row(c).MinWidth(menuBarChangeWidth).Shrink(0).Justify(ui.End).Children(func() {
				ui.Text(c, change.text).Bold().SingleLine().
					FontFeatures("tnum").TextColor(change.color).Tooltip(change.hint)
			})
		})
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(spaceSM).Children(func() {
			ui.Text(c, code).Grow(1).Basis(0).MinWidth(0).FontSize(11).TextColor(t.TextMuted).
				SingleLine().Ellipsis("…").Tooltip(code)
			if subPrice.text != "" {
				ui.Text(c, subPrice.text).Shrink(0).FontSize(11).SingleLine().
					FontFeatures("tnum").TextColor(subPrice.color).Tooltip(subPrice.hint)
			}
			ui.Row(c).MinWidth(menuBarChangeWidth).Shrink(0).Justify(ui.End).Children(func() {
				ui.Text(c, open.text).FontSize(11).SingleLine().
					FontFeatures("tnum").TextColor(open.color).Tooltip(open.hint)
			})
		})
	})
	row.ContextMenu(func(m *ui.Menu) {
		if m.Item("新增成交").Chosen() {
			onTrade()
		}
		if m.Item("提醒").Chosen() {
			onAlert()
		}
		if onDelete != nil && m.Item("删除").Chosen() {
			onDelete()
		}
	})
	if row.Clicked() {
		onOpen()
	}
	return row
}

func attachMenuBarRowDrag[T any](row ui.Element, t *ui.Theme, index int, makePayload func(int) T, indexOf func(T) int, onReorder func(from, to int)) {
	row.Drag(makePayload(index))
	if row.Dragging() {
		row.Opacity(0.4)
	}
	if dragged, ok := ui.DragOver[T](row); ok {
		if from := indexOf(dragged); from != index {
			after := from < index
			accent := t.Focus
			row.DrawOver(func(p *ui.Painter, r ui.Rect) {
				y := r.Y + 1
				if after {
					y = r.Y + r.H - 1
				}
				p.Fill(ui.Rect{X: r.X + 4, Y: y - 1, W: r.W - 8, H: 2}, accent, 1)
			})
		}
	}
	if dropped, ok := ui.Drop[T](row); ok {
		if from := indexOf(dropped); from != index {
			to := index
			if from < index {
				to = index + 1
			}
			onReorder(from, to)
		}
	}
}

func menuBarError(c *ui.Context, text string) {
	errorLabel(c, strings.ReplaceAll(text, "\n", " ")).SingleLine().Ellipsis("…").Tooltip(text)
}

func (a *app) menuBarTradeModal(c *ui.Context) {
	m := &a.menuBar
	if !m.trading {
		return
	}
	f := &m.tradeForm
	theme := c.Theme()
	busy := f.lookup.busy()
	security := a.resolveTradeSecurityFor(f, a.localTradeSecurities())
	name := a.portfolio.instrumentName(security.Instrument, security.name)
	code := security.Code
	quote := a.knownQuote(security.Instrument, nil)
	if latest := quote.Latest(); latest.Price > 0 {
		currency := security.Instrument.CurrencyCode()
		if currency == "" {
			currency = quote.Currency
		}
		code += " · 现价 " + menuBarPrice(portfolio.Yuan(latest.Price), currency)
	}
	unit := tradePriceUnit(security)
	priceLabel := "成交价（" + unit + "）"
	_, height := c.Size()
	cardW := float32(menuBarWidth - 2*spaceSM)
	innerW := cardW - 2*spaceMD
	cancel, submit := false, false
	ui.Modal(c, &m.trading, func() {
		ui.Column(c).Key("menu-trade").Width(innerW).Gap(spaceSM).Children(func() {
			ui.Text(c, "新增成交").FontSize(16).Bold().Role(ui.RoleHeading)
			ui.Column(c).FillWidth().Gap(2).Padding(6, spaceSM).Radius(spaceSM).
				Background(portfolioTheme.table).Border(1, theme.Border).Children(func() {
				ui.Text(c, name).FontWeight(600).SingleLine().Ellipsis("…").Tooltip(name)
				ui.Text(c, code).FontSize(11).TextColor(theme.TextMuted).SingleLine().Ellipsis("…").
					FontFeatures("tnum").Tooltip(code)
			})
			ui.Scroll(c).FillWidth().MaxHeight(max(float32(100), height-156)).Gap(spaceSM).Scrollbars(false).Disabled(busy).Children(func() {
				ui.Field(c, "方向", func() {
					ui.RadioGroup(c, func() {
						ui.Radio(c, &f.side, portfolio.Buy, buyLabel).MinHeight(fieldHeight)
						ui.Radio(c, &f.side, portfolio.Sell, sellLabel).MinHeight(fieldHeight)
					}).Row().Gap(spaceMD).Label("方向")
				}).FillWidth()
				ui.Field(c, "数量（股 / 份）", func() {
					if ui.TextInput(c, &f.quantity).Label("数量（股 / 份）").Placeholder("正整数").
						MinHeight(fieldHeight).FillWidth().AutoFocus().Submitted() {
						submit = true
					}
				}).FillWidth()
				ui.Field(c, priceLabel, func() {
					if ui.TextInput(c, &f.price).Label(priceLabel).
						MinHeight(fieldHeight).FillWidth().Submitted() {
						submit = true
					}
				}).FillWidth()
				if f.err != "" {
					errorLabel(c, f.err)
				} else if busy {
					statusLabel(c, "正在核对港股交易币种…")
				}
			})
			ui.Row(c).FillWidth().Gap(spaceSM).Justify(ui.End).Children(func() {
				if secondaryAction(c, "取消").MinHeight(menuBarButtonHeight).Height(menuBarButtonHeight).
					Radius(menuBarButtonHeight / 2).Clicked() {
					cancel = true
				}
				if primaryAction(c, "保存成交").MinHeight(menuBarButtonHeight).Height(menuBarButtonHeight).
					Radius(menuBarButtonHeight / 2).Disabled(busy).Clicked() {
					submit = true
				}
			})
		})
	}).Label("新增成交").Padding(spaceMD).Radius(cardRadius).
		MaxWidth(cardW).MaxHeight(max(float32(160), height-2*spaceSM)).
		Background(theme.Surface).Border(1, theme.Border)
	if cancel || !m.trading {
		a.closeMenuBarTrade()
		return
	}
	if submit && !busy {
		a.saveMenuBarTrade()
	}
}
