package main

import (
	"fmt"
	"math"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"swimupstream/internal/market"
	"swimupstream/internal/portfolio"
)

const chartLeft, chartRight, chartFooter = 55, 14, 22
const candleZoomStep = 1.25

func (a *app) chartView(c *ui.Context, d *stockDetail) {
	t := c.Theme()
	surface := a.screenTheme().table
	var book *market.OrderBook
	var showOrderBook, wideOrderBook bool

	ui.Column(c).FillWidth().Gap(spaceXS).Padding(spaceSM, spaceMD).
		Background(surface).Border(1, t.Border).Radius(cardRadius).Children(func() {
		ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(spaceSM).Children(func() {
			stockTabs(c, "行情周期", &d.period, chartPeriods[:], spaceSM, func() {
				d.resetChartZoom()
				a.loadStockSection(d, false)
			})
			if d.period >= dayChart && d.period <= yearChart {
				adjustmentMenu(c, d, func() { a.loadStockSection(d, false) })
			}
			if secondaryAction(c, "恢复默认").MinHeight(fieldHeight).Clicked() {
				d.resetChart()
				a.loadStockSection(d, false)
			}
		})

		var data chartData
		var loading bool
		var feedback func()
		if d.period == intradayChart {
			quote := d.quote.value
			if len(quote.Minutes) == 0 && d.usableCachedIntraday(time.Now()) {
				quote = market.Quote{PreviousClose: d.intraday.value.PreviousClose, Minutes: d.intraday.value.Minutes}
			}
			data = intradayData(quote, d.stock.Code)
			loading = d.quote.busy()
			if !loading || len(data.points) != 0 {
				slot := d.quote
				if slot.at.IsZero() {
					slot.at = d.intraday.at
				}
				if slot.err == nil {
					slot.err = slot.value.MinuteError
				}
				feedback = func() { readFeedback(c, "分时", slot, func() { a.loadStockSection(d, true) }) }
			}
		} else if d.period == oneMinuteChart {
			data = d.oneMinute.value
			loading = d.oneMinute.busy()
			if !loading || len(data.points) != 0 {
				slot := d.oneMinute
				feedback = func() { readFeedback(c, "1 分钟走势", slot, func() { a.loadStockSection(d, true) }) }
			}
		} else if usesMinuteBars(d.period) {
			data = d.minutes.value[d.period]
			loading = d.minutes.busy()
			if !loading || len(data.points) != 0 {
				slot := d.minutes
				feedback = func() { readFeedback(c, "走势", slot, func() { a.loadStockSection(d, true) }) }
			}
		} else {
			slot := d.chartSlot()
			data = slot.value
			loading = slot.busy()
			if !loading || len(data.points) != 0 {
				snap := *slot
				feedback = func() { readFeedback(c, "走势", snap, func() { a.loadStockSection(d, true) }) }
			}
		}
		total := len(data.points)
		chartCtx := chartWindowContext{total: total}
		if total > 0 {
			chartCtx.latestClose = data.points[total-1].bar.Close
		}
		if d.period >= dayChart {
			start, end := d.candleZoom.bounds(total)
			if start > 0 {
				chartCtx.prevBeforeStart = data.points[start-1].bar.Close
			}
			data.points = data.points[start:end]
		}
		var idxStatus indexOverlayStatus
		if d.showSHIndex {
			idxStatus = a.shanghaiIndexOverlay(d.period, data)
		}
		var flowStatus mainFlowStatus
		if d.showMainFlow {
			flowStatus = a.mainFlowOverlay(d, data)
		}
		tradeMarkers := a.tradeMarkerOverlay(d, data, d.period)
		book = d.activeOrderBook()
		showOrderBook = d.period == intradayChart && book.Valid()
		winWidth, _ := c.Size()
		wideOrderBook = showOrderBook && !d.orderBookCollapsed && winWidth >= 780

		ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Wrap().Gap(spaceSM).Children(func() {
			if len(data.points) > 0 {
				label := fmt.Sprintf("%d 根 · %s", len(data.points), chartDate(data.points[len(data.points)-1].bar.At, d.period))
				if d.period == fiveDayChart {
					label = fmt.Sprintf("%d 个交易日 · 5 分钟采样", data.sessions)
				} else if d.period == intradayChart {
					label = data.points[len(data.points)-1].bar.At.In(market.Beijing).Format("2006-01-02 15:04")
				}
				statusLabel(c, label).SingleLine()
			}
			ui.Row(c).AlignItems(ui.Center).Wrap().Gap(spaceXS).Children(func() {
				if showOrderBook {
					toggleLabel := "收起五档"
					if d.orderBookCollapsed {
						toggleLabel = "展开五档"
					}
					if secondaryAction(c, toggleLabel).MinHeight(fieldHeight).Padding(0, spaceSM).Clicked() {
						d.orderBookCollapsed = !d.orderBookCollapsed
					}
				}
				if d.period == dayChart && len(data.points) > 0 {
					if target := replayTargetDate(data.points, d.cursor); target != "" {
						if secondaryAction(c, "分时回放").MinHeight(fieldHeight).Padding(0, spaceSM).
							Tooltip("回放 " + target + " 历史分时").Clicked() {
							a.openHistoryReplay(d, target)
						}
					}
				}
				if d.period >= dayChart {
					count := float64(len(data.points))
					secondaryAction(c, "−").MinHeight(fieldHeight).MinWidth(controlHeight).Padding(0, spaceSM).
						Label("缩小 K 线").Tooltip("缩小 K 线").Disabled(len(data.points) == total).
						OnClick(func() { d.zoomCandles(total, max(count+1, count*candleZoomStep), 1) })
					secondaryAction(c, "+").MinHeight(fieldHeight).MinWidth(controlHeight).Padding(0, spaceSM).
						Label("放大 K 线").Tooltip("放大 K 线").Disabled(count <= 1).
						OnClick(func() { d.zoomCandles(total, min(count-1, count/candleZoomStep), 1) })
				}
				a.indicatorPopover(c, d)
			})
		})
		if feedback != nil {
			feedback()
		}
		if d.showSHIndex && idxStatus.err != nil && !idxStatus.loading {
			ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(spaceSM).Children(func() {
				prefix := "上证指数获取失败 · "
				if idxStatus.hasData {
					prefix = "上证指数更新失败（保留缓存）· "
				}
				errorLabel(c, prefix+idxStatus.err.Error())
				if secondaryAction(c, "重试").MinHeight(fieldHeight).Padding(0, spaceSM).Label("重试上证指数").Clicked() {
					a.loadShanghaiIndex(d.period, true)
				}
			})
		}
		if d.showMainFlow && flowStatus.supported && flowStatus.err != nil && !flowStatus.loading {
			ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(spaceSM).Children(func() {
				prefix := "主力资金获取失败 · "
				if flowStatus.hasData {
					prefix = "主力资金更新失败（保留缓存）· "
				}
				errorLabel(c, prefix+flowStatus.err.Error())
				if secondaryAction(c, "重试").MinHeight(fieldHeight).Padding(0, spaceSM).Label("重试主力资金").Clicked() {
					a.loadMainFlow(d, true)
				}
			})
		}
		if len(data.points) == 0 {
			message := "暂无走势数据"
			if loading {
				message = "正在加载走势…"
			}
			ui.Column(c).FillWidth().Height(205).Children(func() { emptyPanel(c, message) })
		} else if wideOrderBook {
			ui.Row(c).FillWidth().Gap(spaceMD).AlignItems(ui.Start).Children(func() {
				ui.Column(c).Grow(1).MinWidth(0).Gap(spaceXS).Children(func() {
					a.stockPlot(c, d, data, idxStatus.overlay, flowStatus.overlay, tradeMarkers, surface, chartCtx)
					chartLegend(c, d.indicators, data, d.period, d.showSHIndex, idxStatus, d.showMainFlow, flowStatus, tradeMarkers)
				})
				a.orderBookView(c, d, book, 218)
			})
		} else {
			a.stockPlot(c, d, data, idxStatus.overlay, flowStatus.overlay, tradeMarkers, surface, chartCtx)
			chartLegend(c, d.indicators, data, d.period, d.showSHIndex, idxStatus, d.showMainFlow, flowStatus, tradeMarkers)
		}
	})
	if showOrderBook && !d.orderBookCollapsed && !wideOrderBook {
		a.orderBookView(c, d, book, 0)
	}
}

type indicatorSwatchKind uint8

const (
	swatchLine indicatorSwatchKind = iota
	swatchDashed
	swatchDualBar
	swatchMarker
	swatchTradeMarker
)

type indicatorSwatch struct {
	kind  indicatorSwatchKind
	color ui.Color
}

func (a *app) indicatorPopover(c *ui.Context, d *stockDetail) {
	t := c.Theme()
	trigger := secondaryAction(c, "").
		Label("指标").
		Tooltip("选择图表显示的指标与叠加数据").
		MinHeight(fieldHeight).
		Padding(0, spaceSM)
	if d.indicatorMenuOpen {
		trigger.Border(1, t.Focus)
	}
	trigger.Children(func() {
		ui.Text(c, "指标").SingleLine()
		drawDropdownChevron(c, d.indicatorMenuOpen, t.TextMuted)
	})
	if trigger.Clicked() {
		d.indicatorMenuOpen = !d.indicatorMenuOpen
	}

	ui.PopoverBase(c, trigger, &d.indicatorMenuOpen, func(panel ui.Element) {
		_, winH := c.Size()
		ab := trigger.Bounds()
		maxH := min(float32(400), max(float32(140), winH-spaceXL*2))
		if ab.H > 0 {
			availBelow := winH - (ab.Y + ab.H) - spaceMD
			availAbove := ab.Y - spaceMD
			maxH = min(float32(400), max(float32(140), max(availBelow, availAbove)))
		}
		panel.AttachTo(trigger, ui.AnchorBottomEnd, ui.AnchorTopEnd).
			Margin(spaceXS, 0, 0, 0).
			Width(240).
			Padding(spaceSM).
			Radius(cardRadius).
			Background(t.Surface).
			Border(1, t.Border).
			Shadow(0, 6, 20, 0, ui.RGBA(0, 0, 0, 0.28))

		ui.Scroll(c).FillWidth().MaxHeight(maxH - spaceSM*2).Gap(spaceXS).KeepScrollbars(true).Children(func() {
			statusLabel(c, "主图指标").SingleLine()
			if d.period == intradayChart {
				indicatorCheckRow(c, &d.indicators.average, "均价", false, "", indicatorSwatch{kind: swatchLine, color: chartMAColors[0]}, nil)
				indicatorCheckRow(c, &d.indicators.prevClose, "昨收", false, "", indicatorSwatch{kind: swatchDashed, color: t.TextMuted}, nil)
			} else if d.period >= dayChart {
				for i, period := range averages {
					indicatorCheckRow(c, &d.indicators.ma[i], fmt.Sprintf("MA%d", period), false, "", indicatorSwatch{kind: swatchLine, color: chartMAColors[i]}, nil)
				}
				indicatorCheckRow(c, &d.indicators.boll, "BOLL", false, "", indicatorSwatch{kind: swatchLine, color: chartBandColor}, nil)
				indicatorCheckRow(c, &d.indicators.extremes, "高低价标注", false, "", indicatorSwatch{kind: swatchMarker, color: t.TextMuted}, nil)
			}
			if supportsTradeMarkerPeriod(d.period) {
				indicatorCheckRow(c, &d.indicators.tradeMarkers, "买卖标识", false, "", indicatorSwatch{kind: swatchTradeMarker}, nil)
			}
			indicatorCheckRow(c, &d.showSHIndex, "上证指数", false, "", indicatorSwatch{kind: swatchDashed, color: chartIndexLine}, func() {
				if d.showSHIndex {
					a.loadShanghaiIndex(d.period, false)
				}
			})

			ui.Box(c).FillWidth().Height(1).Margin(spaceXS, 0).Background(t.Border)
			statusLabel(c, "副图指标").SingleLine()

			if d.period != intradayChart {
				indicatorCheckRow(c, &d.indicators.volume, "成交量", false, "", indicatorSwatch{kind: swatchDualBar}, nil)
			}
			if d.period >= dayChart {
				volMADisabled := !d.indicators.volume
				volMANote := ""
				if volMADisabled {
					volMANote = "需开启成交量"
				}
				indicatorCheckRow(c, &d.indicators.volumeMA, "MAVOL5", volMADisabled, volMANote, indicatorSwatch{kind: swatchLine, color: chartMAColors[0]}, nil)
				indicatorCheckRow(c, &d.indicators.macd, "MACD", false, "", indicatorSwatch{kind: swatchDualBar}, nil)
			}

			flowNote := mainFlowUnsupportedNote(d)
			// Keep an already-enabled main-flow toggle clickable on unsupported periods so users can turn it off without switching back.
			flowDisabled := flowNote != "" && !d.showMainFlow
			indicatorCheckRow(c, &d.showMainFlow, "主力资金", flowDisabled, flowNote, indicatorSwatch{kind: swatchDualBar}, func() {
				if d.showMainFlow {
					a.loadMainFlow(d, false)
				}
			})
		})
	})
}

func mainFlowUnsupportedNote(d *stockDetail) string {
	switch {
	case d.period == intradayChart && d.stock.Exchange == "HK":
		return "港股暂不支持"
	case d.period == fiveDayChart:
		return "五日暂不支持"
	case !supportsMainFlowPeriod(d.period):
		return "仅日/周/月K"
	default:
		return ""
	}
}

func indicatorCheckRow(c *ui.Context, flag *bool, label string, disabled bool, note string, swatch indicatorSwatch, onChange func()) {
	ui.Row(c).FillWidth().MinHeight(26).AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(spaceSM).Padding(2, spaceXS).Children(func() {
		cb := ui.Checkbox(c, flag, label).Grow(1).AlignItems(ui.Center).Disabled(disabled)
		if cb.Changed() && onChange != nil {
			onChange()
		}
		if note != "" {
			statusLabel(c, note).SingleLine()
		} else {
			drawIndicatorSwatch(c, swatch)
		}
	})
}

func drawDropdownChevron(c *ui.Context, open bool, color ui.Color) {
	ui.Box(c).Size(10, 10).Shrink(0).Draw(func(p *ui.Painter, r ui.Rect) {
		var path ui.Path
		if open {
			path.MoveTo(r.X+r.W*0.1, r.Y+r.H*0.7).LineTo(r.X+r.W*0.5, r.Y+r.H*0.3).LineTo(r.X+r.W*0.9, r.Y+r.H*0.7)
		} else {
			path.MoveTo(r.X+r.W*0.1, r.Y+r.H*0.3).LineTo(r.X+r.W*0.5, r.Y+r.H*0.7).LineTo(r.X+r.W*0.9, r.Y+r.H*0.3)
		}
		p.StrokePath(&path, 1.5, color)
	})
}

func drawIndicatorSwatch(c *ui.Context, s indicatorSwatch) {
	ui.Box(c).Size(16, 12).Shrink(0).Draw(func(p *ui.Painter, r ui.Rect) {
		midY := r.Y + r.H/2
		switch s.kind {
		case swatchLine:
			p.Line(r.X+1, midY, r.X+r.W-1, midY, 1.6, s.color)
		case swatchDashed:
			for x := r.X + 1; x < r.X+r.W-1; x += 5 {
				p.Line(x, midY, min(x+3, r.X+r.W-1), midY, 1.6, s.color)
			}
		case swatchDualBar:
			p.Fill(ui.Rect{X: r.X + 2, Y: r.Y + 2, W: 5, H: r.H - 4}, gainColor.Alpha(0.9), 1)
			p.Fill(ui.Rect{X: r.X + 9, Y: r.Y + 4, W: 5, H: r.H - 6}, lossColor.Alpha(0.9), 1)
		case swatchMarker:
			p.Line(r.X+4, r.Y+2, r.X+12, r.Y+2, 1.4, s.color)
			p.Line(r.X+8, r.Y+2, r.X+8, r.Y+r.H-2, 1.2, s.color.Alpha(0.7))
			p.Line(r.X+4, r.Y+r.H-2, r.X+12, r.Y+r.H-2, 1.4, s.color)
		case swatchTradeMarker:
			var buyTri, sellTri ui.Path
			buyTri.MoveTo(r.X+4.5, r.Y+2).LineTo(r.X+8, r.Y+10).LineTo(r.X+1, r.Y+10).Close()
			p.FillPath(&buyTri, chartTradeBuyFill)
			sellTri.MoveTo(r.X+8, r.Y+2).LineTo(r.X+15, r.Y+2).LineTo(r.X+11.5, r.Y+10).Close()
			p.FillPath(&sellTri, chartTradeSellFill)
		}
	})
}

func adjustmentMenu(c *ui.Context, d *stockDetail, changed func()) {
	labels := []string{"不复权", "前复权", "后复权"}
	if d.stock.Exchange == "HK" {
		labels = labels[:2]
	}
	ui.PopoverMenuButton(c, labels[d.adjust], func(m *ui.Menu) {
		for i, label := range labels {
			if m.Item(label).Checked(market.Adjustment(i) == d.adjust).Chosen() {
				d.adjust = market.Adjustment(i)
				d.resetChartZoom()
				changed()
			}
		}
	}).Label("复权口径 · " + labels[d.adjust]).MinHeight(fieldHeight).Radius(pillRadius)
}

func chartLegend(c *ui.Context, indicators chartIndicators, data chartData, period int, showIndex bool, idxStatus indexOverlayStatus, showFlow bool, flowStatus mainFlowStatus, markers tradeMarkerOverlay) {
	ui.Row(c).FillWidth().Wrap().Gap(spaceMD).Children(func() {
		if data.line {
			legend := statusLabel(c, "价格").TextColor(chartPriceLine)
			legend.SingleLine()
			if indicators.average && data.points[len(data.points)-1].average > 0 {
				statusLabel(c, "均价").TextColor(chartMAColors[0])
			}
			if indicators.prevClose && data.previousClose > 0 {
				statusLabel(c, "昨收")
			}
		} else {
			for i, period := range averages {
				if indicators.ma[i] {
					statusLabel(c, fmt.Sprintf("MA%d", period)).TextColor(chartMAColors[i])
				}
			}
			if indicators.boll {
				statusLabel(c, "BOLL").TextColor(chartBandColor)
			}
			if indicators.macd && hasMACD(data) {
				statusLabel(c, "MACD")
				statusLabel(c, "DIF").TextColor(chartMAColors[2])
				statusLabel(c, "DEA").TextColor(chartMAColors[0])
			}
		}
		if showIndex {
			if idxStatus.overlay.hasAny {
				statusLabel(c, "上证指数 ---").TextColor(chartIndexLine)
			} else if idxStatus.loading {
				statusLabel(c, "上证指数加载中…")
			} else if idxStatus.err == nil && len(data.points) > 0 {
				statusLabel(c, "上证暂无同期数据")
			}
		}
		if indicators.tradeMarkers && markers.hasAny {
			if markers.hasBuy {
				statusLabel(c, "B 买入").TextColor(gainColor)
			}
			if markers.hasSell {
				statusLabel(c, "S 卖出").TextColor(lossColor)
			}
		}
		if showFlow {
			switch {
			case !flowStatus.supported:
				statusLabel(c, "当前周期暂不支持主力资金")
			case flowStatus.overlay.hasAny:
				inLabel := "主力净流入"
				if period == weekChart || period == monthChart {
					inLabel = "主力净流入(日汇总)"
				}
				statusLabel(c, inLabel).TextColor(gainColor)
				statusLabel(c, "主力净流出").TextColor(lossColor)
			case flowStatus.loading:
				statusLabel(c, "主力资金加载中…")
			case flowStatus.err == nil && len(data.points) > 0:
				statusLabel(c, "暂无同期主力数据")
			}
		}
		if indicators.volume && chartHasVolume(data) {
			statusLabel(c, "成交量（股）")
			if indicators.volumeMA && !data.line {
				statusLabel(c, "MAVOL5").TextColor(chartMAColors[0])
			}
		}
	})
}

func chartDate(at time.Time, period int) string {
	at = at.In(market.Beijing)
	switch {
	case period == intradayChart || period == fiveDayChart || period >= twoHourChart:
		return at.Format("2006-01-02 15:04")
	case period == quarterChart:
		return fmt.Sprintf("%d Q%d", at.Year(), (int(at.Month())-1)/3+1)
	case period == yearChart:
		return at.Format("2006")
	default:
		return at.Format(time.DateOnly)
	}
}

func nearestPoint(data chartData, x float32) int {
	i := sort.Search(len(data.points), func(i int) bool { return data.xAt(i) >= x })
	if i == 0 {
		return 0
	}
	if i == len(data.points) || x-data.xAt(i-1) < data.xAt(i)-x {
		return i - 1
	}
	return i
}

func signedFlowMoney(value *float64, currency string) string {
	text := compactQuote(value, currency)
	if value != nil && *value > 0 {
		return "+" + text
	}
	return text
}

type chartWindowContext struct {
	total           int
	prevBeforeStart float64
	latestClose     float64
}

var chineseWeekdays = [...]string{"周日", "周一", "周二", "周三", "周四", "周五", "周六"}

func (a *app) hasBlockingDetailOverlay(d *stockDetail) bool {
	if a.settings.open || a.portfolio.editing || a.portfolio.confirmDelete {
		return true
	}
	if d == nil {
		return false
	}
	return d.indicatorMenuOpen || d.editingAlerts || d.replayOpen || d.boardOpen || d.seatOpen
}

func (a *app) hasAnyBlockingModal() bool {
	if a.settings.open || a.portfolio.editing || a.portfolio.confirmDelete {
		return true
	}
	for _, d := range [...]*stockDetail{a.market.detail, a.favorites.detail, a.portfolio.positions.detail} {
		if d != nil && (d.editingAlerts || d.replayOpen || d.boardOpen || d.seatOpen) {
			return true
		}
	}
	return false
}

func chartPopupHeader(at time.Time, period int) (title, subtitle string) {
	at = at.In(market.Beijing)
	weekday := chineseWeekdays[at.Weekday()]
	switch {
	case period == intradayChart || period == fiveDayChart || period >= twoHourChart:
		return at.Format("2006-01-02 15:04"), weekday
	case period == monthChart:
		return at.Format("2006-01"), ""
	case period == quarterChart:
		return fmt.Sprintf("%d Q%d", at.Year(), (int(at.Month())-1)/3+1), ""
	case period == yearChart:
		return at.Format("2006"), ""
	default:
		return at.Format(time.DateOnly), weekday
	}
}

func chartAxisPillDate(at time.Time, period int) string {
	at = at.In(market.Beijing)
	switch {
	case period == intradayChart:
		return at.Format("15:04")
	case period == fiveDayChart || period >= twoHourChart:
		return at.Format("01-02 15:04")
	case period == quarterChart:
		return fmt.Sprintf("%d Q%d", at.Year(), (int(at.Month())-1)/3+1)
	case period == yearChart:
		return at.Format("2006")
	default:
		return at.Format(time.DateOnly)
	}
}

func formatChartVolume(shares float64, exchange string) string {
	if exchange == "HK" {
		return compactQuote(&shares, "股")
	}
	hands := shares / 100
	switch {
	case math.Abs(hands) >= 1e8:
		return fmt.Sprintf("%.2f亿手", hands/1e8)
	case math.Abs(hands) >= 1e4:
		return fmt.Sprintf("%.2f万手", hands/1e4)
	default:
		return fmt.Sprintf("%.0f手", hands)
	}
}

func formatChartAmount(amount float64, currency string) string {
	unit := ""
	if currency != "" && currency != "元" {
		unit = currency
	}
	return compactQuote(&amount, unit)
}

func signedChangeColor(v float64, neutral ui.Color) ui.Color {
	switch {
	case v > 1e-8:
		return gainColor
	case v < -1e-8:
		return lossColor
	default:
		return neutral
	}
}

func prevCloseForPoint(data chartData, i int, prevBeforeStart float64) float64 {
	if data.line {
		return data.previousClose
	}
	bar := data.points[i].bar
	if bar.PreviousClose != nil && *bar.PreviousClose > 0 {
		return *bar.PreviousClose
	}
	if i > 0 && data.points[i-1].bar.Close > 0 {
		return data.points[i-1].bar.Close
	}
	if i == 0 && prevBeforeStart > 0 {
		return prevBeforeStart
	}
	return 0
}

func tradeMarkerPopupRows(mp tradeMarkerPoint, barAt time.Time, period int, places int) []chartPopupRow {
	if len(mp.trades) == 0 {
		return nil
	}
	barMin := barAt.In(market.Beijing).Format("15:04")
	if len(mp.trades) <= 3 {
		rows := make([]chartPopupRow, 0, len(mp.trades))
		for _, tr := range mp.trades {
			trAt := tr.At.In(market.Beijing)
			trMin := trAt.Format("15:04")
			label := sideLabel(tr.Side)
			if period == dayChart || (period == intradayChart && trMin != barMin) {
				label += " " + trMin
			}
			color := gainColor
			if tr.Side == portfolio.Sell {
				color = lossColor
			}
			rows = append(rows, chartPopupRow{
				label:      label,
				value:      fmt.Sprintf("%s × %d股", priceText(portfolio.Yuan(tr.Price)), tr.Quantity),
				valueColor: color,
				dotColor:   color,
				boldValue:  true,
			})
		}
		return rows
	}

	var buyCount, sellCount int
	var buyQty, sellQty int64
	var buySum, sellSum float64
	for _, tr := range mp.trades {
		price := float64(tr.Price) / market.PriceScale
		if tr.Side == portfolio.Sell {
			sellCount++
			sellQty += tr.Quantity
			sellSum += price * float64(tr.Quantity)
		} else {
			buyCount++
			buyQty += tr.Quantity
			buySum += price * float64(tr.Quantity)
		}
	}
	var rows []chartPopupRow
	if buyCount > 0 {
		rows = append(rows, chartPopupRow{
			label:      fmt.Sprintf("买入 %d笔", buyCount),
			value:      fmt.Sprintf("均%.*f × %d股", places, buySum/float64(buyQty), buyQty),
			valueColor: gainColor,
			dotColor:   gainColor,
			boldValue:  true,
		})
	}
	if sellCount > 0 {
		rows = append(rows, chartPopupRow{
			label:      fmt.Sprintf("卖出 %d笔", sellCount),
			value:      fmt.Sprintf("均%.*f × %d股", places, sellSum/float64(sellQty), sellQty),
			valueColor: lossColor,
			dotColor:   lossColor,
			boldValue:  true,
		})
	}
	return rows
}

func tradeMarkerSummaryText(mp tradeMarkerPoint) string {
	if len(mp.trades) == 0 {
		return ""
	}
	var buyCount, sellCount int
	var buyQty, sellQty int64
	var lastBuy, lastSell portfolio.Trade
	for _, tr := range mp.trades {
		if tr.Side == portfolio.Sell {
			sellCount++
			sellQty += tr.Quantity
			lastSell = tr
		} else {
			buyCount++
			buyQty += tr.Quantity
			lastBuy = tr
		}
	}
	var parts []string
	if buyCount == 1 {
		parts = append(parts, fmt.Sprintf("买入 %d股@%s", lastBuy.Quantity, priceText(portfolio.Yuan(lastBuy.Price))))
	} else if buyCount > 1 {
		parts = append(parts, fmt.Sprintf("买入 %d笔 共%d股", buyCount, buyQty))
	}
	if sellCount == 1 {
		parts = append(parts, fmt.Sprintf("卖出 %d股@%s", lastSell.Quantity, priceText(portfolio.Yuan(lastSell.Price))))
	} else if sellCount > 1 {
		parts = append(parts, fmt.Sprintf("卖出 %d笔 共%d股", sellCount, sellQty))
	}
	if len(parts) == 0 {
		return ""
	}
	return "  " + strings.Join(parts, "  ")
}

func buildStockPopupSpec(key string, stock market.Stock, period int, data chartData, overlay indexOverlay, flow mainFlowOverlay, markers tradeMarkerOverlay, indicators chartIndicators, idx int, chartCtx chartWindowContext, places int, neutral ui.Color, anchorX, anchorY float32, plotRect ui.Rect) chartPopupSpec {
	pt := data.points[idx]
	bar := pt.bar
	title, subtitle := chartPopupHeader(bar.At, period)
	currency := market.CurrencyUnit(stock.Instrument().CurrencyCode())
	prev := prevCloseForPoint(data, idx, chartCtx.prevBeforeStart)

	var groups [][]chartPopupRow
	if data.line {
		priceGroup := make([]chartPopupRow, 0, 4)
		priceColor := neutral
		if prev > 0 {
			priceColor = signedChangeColor(bar.Close-prev, neutral)
		}
		priceGroup = append(priceGroup, chartPopupRow{
			label:      "价格",
			value:      fmt.Sprintf("%.*f", places, bar.Close),
			valueColor: priceColor,
			boldValue:  true,
		})
		if prev > 0 {
			pct := (bar.Close - prev) / prev * 100
			priceGroup = append(priceGroup, chartPopupRow{
				label:      "涨跌幅",
				value:      scalar(&pct, "%", true),
				valueColor: signedChangeColor(pct, neutral),
				boldValue:  true,
			})
		}
		if indicators.average && pt.average > 0 {
			priceGroup = append(priceGroup, chartPopupRow{
				label:    "均价",
				value:    fmt.Sprintf("%.*f", places, pt.average),
				dotColor: chartMAColors[0],
			})
		}
		if bar.Volume != nil {
			priceGroup = append(priceGroup, chartPopupRow{
				label: "成交量",
				value: formatChartVolume(*bar.Volume, stock.Exchange),
			})
		}
		groups = append(groups, priceGroup)

		var extraGroup []chartPopupRow
		if overlay.hasAny && idx < len(overlay.points) && overlay.points[idx].valid {
			ov := overlay.points[idx]
			pct := ov.pct * 100
			extraGroup = append(extraGroup, chartPopupRow{
				label:    "上证指数",
				value:    fmt.Sprintf("%.2f (%s)", ov.value, scalar(&pct, "%", true)),
				dotColor: chartIndexLine,
			})
		}
		if flow.hasAny && idx < len(flow.points) && flow.points[idx].valid {
			fp := flow.points[idx]
			net := fp.net
			extraGroup = append(extraGroup, chartPopupRow{
				label:      "主力净额",
				value:      signedFlowMoney(&net, currency),
				valueColor: signedChangeColor(net, neutral),
				boldValue:  true,
			})
			if flow.intraday && fp.inflow != nil && fp.outflow != nil {
				extraGroup = append(extraGroup,
					chartPopupRow{label: "主力流入", value: compactQuote(fp.inflow, currency), valueColor: gainColor},
					chartPopupRow{label: "主力流出", value: compactQuote(fp.outflow, currency), valueColor: lossColor},
				)
			}
		}
		if len(extraGroup) > 0 {
			groups = append(groups, extraGroup)
		}
	} else {
		var changeGroup []chartPopupRow
		if prev > 0 {
			pct := (bar.Close - prev) / prev * 100
			changeGroup = append(changeGroup, chartPopupRow{
				label:      "涨跌幅",
				value:      scalar(&pct, "%", true),
				valueColor: signedChangeColor(pct, neutral),
				boldValue:  true,
			})
		}
		if chartCtx.latestClose > 0 && bar.Close > 0 {
			sincePct := (chartCtx.latestClose - bar.Close) / bar.Close * 100
			changeGroup = append(changeGroup, chartPopupRow{
				label:      "至今涨幅",
				value:      scalar(&sincePct, "%", true),
				valueColor: signedChangeColor(sincePct, neutral),
				boldValue:  true,
			})
		}
		if len(changeGroup) > 0 {
			groups = append(groups, changeGroup)
		}

		closeDiff := bar.Close - bar.Open
		if prev > 0 {
			closeDiff = bar.Close - prev
		}
		groups = append(groups, []chartPopupRow{
			{label: "开盘", value: fmt.Sprintf("%.*f", places, bar.Open)},
			{label: "收盘", value: fmt.Sprintf("%.*f", places, bar.Close), valueColor: signedChangeColor(closeDiff, neutral), boldValue: true},
			{label: "最高", value: fmt.Sprintf("%.*f", places, bar.High)},
			{label: "最低", value: fmt.Sprintf("%.*f", places, bar.Low)},
		})

		var mainIndGroup []chartPopupRow
		for j, maPeriod := range averages {
			if indicators.ma[j] && !math.IsNaN(pt.values.ma[j]) {
				mainIndGroup = append(mainIndGroup, chartPopupRow{
					label:    fmt.Sprintf("MA%d", maPeriod),
					value:    fmt.Sprintf("%.*f", places, pt.values.ma[j]),
					dotColor: chartMAColors[j],
				})
			}
		}
		if indicators.boll && !math.IsNaN(pt.values.boll) {
			mainIndGroup = append(mainIndGroup,
				chartPopupRow{label: "BOLL上", value: fmt.Sprintf("%.*f", places, pt.values.upper), dotColor: chartBandColor},
				chartPopupRow{label: "BOLL中", value: fmt.Sprintf("%.*f", places, pt.values.boll), dotColor: chartBandColor},
				chartPopupRow{label: "BOLL下", value: fmt.Sprintf("%.*f", places, pt.values.lower), dotColor: chartBandColor},
			)
		}
		if overlay.hasAny && idx < len(overlay.points) && overlay.points[idx].valid {
			ov := overlay.points[idx]
			pct := ov.pct * 100
			mainIndGroup = append(mainIndGroup, chartPopupRow{
				label:    "上证指数",
				value:    fmt.Sprintf("%.2f (%s)", ov.value, scalar(&pct, "%", true)),
				dotColor: chartIndexLine,
			})
		}
		if len(mainIndGroup) > 0 {
			groups = append(groups, mainIndGroup)
		}

		if indicators.macd && !math.IsNaN(pt.values.histogram) {
			groups = append(groups, []chartPopupRow{
				{label: "MACD", value: fmt.Sprintf("%.3f", pt.values.histogram)},
				{label: "DIF", value: fmt.Sprintf("%.3f", pt.values.dif), dotColor: chartMAColors[2]},
				{label: "DEA", value: fmt.Sprintf("%.3f", pt.values.dea), dotColor: chartMAColors[0]},
			})
		}

		if bar.Volume != nil {
			volGroup := []chartPopupRow{
				{label: "成交量", value: formatChartVolume(*bar.Volume, stock.Exchange)},
			}
			if indicators.volume && indicators.volumeMA && !math.IsNaN(pt.values.volumeMA) {
				volGroup = append(volGroup, chartPopupRow{
					label:    "MAVOL5",
					value:    formatChartVolume(pt.values.volumeMA, stock.Exchange),
					dotColor: chartMAColors[0],
				})
			}
			groups = append(groups, volGroup)
		}

		var amtGroup []chartPopupRow
		if bar.Amount != nil {
			amtGroup = append(amtGroup, chartPopupRow{
				label: "成交额",
				value: formatChartAmount(*bar.Amount, currency),
			})
		}
		if bar.Turnover != nil {
			amtGroup = append(amtGroup, chartPopupRow{
				label: "换手率",
				value: fmt.Sprintf("%.2f%%", *bar.Turnover),
			})
		}
		if len(amtGroup) > 0 {
			groups = append(groups, amtGroup)
		}

		if flow.hasAny && idx < len(flow.points) && flow.points[idx].valid {
			net := flow.points[idx].net
			groups = append(groups, []chartPopupRow{
				{label: "主力净额", value: signedFlowMoney(&net, currency), valueColor: signedChangeColor(net, neutral), boldValue: true},
			})
		}
	}
	if markers.hasAny && idx < len(markers.points) {
		if tradeGroup := tradeMarkerPopupRows(markers.points[idx], bar.At, period, places); len(tradeGroup) > 0 {
			groups = append(groups, tradeGroup)
		}
	}

	return chartPopupSpec{
		key:      key,
		title:    title,
		subtitle: subtitle,
		groups:   groups,
		anchorX:  anchorX,
		anchorY:  anchorY,
		plotRect: plotRect,
	}
}

func (a *app) stockPlot(c *ui.Context, d *stockDetail, data chartData, overlay indexOverlay, flow mainFlowOverlay, markers tradeMarkerOverlay, surface ui.Color, chartCtx chartWindowContext) {
	_, height := c.Size()
	t := c.Theme()
	total := chartCtx.total
	minPlotH := float32(222)
	if flow.hasAny {
		minPlotH = 266
	}
	plot := ui.Box(c).Key("stock-plot").FillWidth().Height(max(minPlotH, height-464)).Clip().Focusable().
		Role(ui.RoleImage).Label(chartPeriods[d.period] + "图")
	if !data.line && total > 1 {
		plot.Bind(&a.chartPlot).HandleInput(func(ev ui.InputEvent) bool {
			switch ev.Kind {
			case ui.InputZoom:
				if !(ev.Scale > 0) {
					return false
				}
				width := a.chartPlot.Bounds(c).W - chartLeft - chartRight
				if width <= 0 {
					return false
				}
				anchor := float64(ev.X-chartLeft) / float64(width)
				count := d.candleZoom.fit(total).count / float64(ev.Scale)
				d.zoomCandles(total, count, anchor)
				return true
			case ui.InputScroll:
				if ev.Mods&^ui.Shift != 0 || !d.candleZoom.canPan(total) {
					return false
				}
				dx, dy := ev.DX, ev.DY
				if ev.Mods&ui.Shift != 0 && dx == 0 {
					dx, dy = dy, 0
				}
				if dx == 0 || absY(dx) <= absY(dy) {
					return false
				}
				width := a.chartPlot.Bounds(c).W - chartLeft - chartRight
				if width <= 0 {
					return false
				}
				z := d.candleZoom.fit(total)
				d.panCandles(total, -float64(dx)*z.count/float64(width))
				return true
			default:
				return false
			}
		})
	}
	isDragging := false
	if !data.line && d.candleZoom.canPan(total) {
		if dx, _, dragging := plot.Dragged(); dragging {
			isDragging = true
			plot.Cursor(ui.CursorGrabbing)
			if dx != 0 {
				if width := plot.Bounds().W - chartLeft - chartRight; width > 0 {
					z := d.candleZoom.fit(total)
					d.panCandles(total, float64(dx)*z.count/float64(width))
				}
			}
		} else {
			plot.Cursor(ui.CursorGrab)
		}
	}
	last := len(data.points) - 1
	selected := d.cursor
	if selected < 0 || selected > last {
		selected = last
	}
	if plot.Shortcut(0, ui.KeyLeft) {
		if !data.line && d.cursor == 0 && d.panCandles(total, 1) {
			d.cursor = 0
		} else {
			d.cursor = max(0, selected-1)
		}
	}
	if plot.Shortcut(0, ui.KeyRight) {
		if !data.line && d.cursor == last && d.panCandles(total, -1) {
			d.cursor = last
		} else {
			d.cursor = min(last, selected+1)
		}
	}
	if plot.Shortcut(0, ui.KeyEscape) {
		d.cursor = -1
	}
	pb := plot.Bounds()
	cursor := d.cursor
	hovering := false
	var pointerY float32
	if !a.hasBlockingDetailOverlay(d) {
		if px, py, over := plot.PointerPosition(); over {
			width := pb.W - chartLeft - chartRight
			if width > 0 {
				cursor = nearestPoint(data, (px-chartLeft)/width)
				hovering = true
				pointerY = pb.Y + py
			}
		}
	}
	if d.period == dayChart && plot.Shortcut(0, ui.KeyEnter) {
		if target := replayTargetDate(data.points, cursor); target != "" {
			a.openHistoryReplay(d, target)
		}
	}
	i := last
	if cursor >= 0 && cursor <= last {
		i = cursor
	}
	point := data.points[i].bar
	detail := chartDate(point.At, d.period)
	places := priceDigits(d.stock)
	if data.line {
		detail += fmt.Sprintf("  价格 %.*f", places, point.Close)
		if cursor >= 0 && data.previousClose > 0 {
			pct := (point.Close - data.previousClose) / data.previousClose * 100
			detail += fmt.Sprintf("  %+.2f%%", pct)
		}
	} else {
		detail += fmt.Sprintf("  开 %.*f  高 %.*f  低 %.*f  收 %.*f", places, point.Open, places, point.High, places, point.Low, places, point.Close)
		if cursor >= 0 {
			if prev := prevCloseForPoint(data, i, chartCtx.prevBeforeStart); prev > 0 {
				detail += fmt.Sprintf("  %+.2f%%", (point.Close-prev)/prev*100)
			}
			if point.Turnover != nil {
				detail += fmt.Sprintf("  换手 %.2f%%", *point.Turnover)
			}
		}
	}
	if point.Volume != nil {
		detail += "  量 " + compactQuote(point.Volume, "股")
	}
	if overlay.hasAny && i < len(overlay.points) && overlay.points[i].valid {
		ov := overlay.points[i]
		if d.period == intradayChart {
			detail += fmt.Sprintf("  上证 %.2f (%+.2f%%)", ov.value, ov.pct*100)
		} else {
			detail += fmt.Sprintf("  上证 %.2f (同期 %+.2f%%)", ov.value, ov.pct*100)
		}
	}
	if flow.hasAny && i < len(flow.points) && flow.points[i].valid {
		fp := flow.points[i]
		net := fp.net
		currency := market.CurrencyUnit(d.stock.Instrument().CurrencyCode())
		detail += "  主力净 " + signedFlowMoney(&net, currency)
		if flow.intraday && fp.inflow != nil && fp.outflow != nil {
			detail += fmt.Sprintf(" (入 %s / 出 %s)", compactQuote(fp.inflow, ""), compactQuote(fp.outflow, ""))
		}
	}
	if markers.hasAny && i < len(markers.points) {
		detail += tradeMarkerSummaryText(markers.points[i])
	}
	plot.Description(detail).Draw(func(p *ui.Painter, r ui.Rect) {
		drawStockPlot(p, r, t, surface, data, overlay, flow, markers, d.period, d.indicators, cursor, d.stock.Code, places)
	})
	if !isDragging && !a.hasBlockingDetailOverlay(d) && (hovering || d.cursor >= 0) && cursor >= 0 && cursor <= last && pb.W > chartLeft+chartRight && pb.H > 0 {
		anchorX := pb.X + chartLeft + data.xAt(cursor)*(pb.W-chartLeft-chartRight)
		anchorY := pb.Y + pb.H/2
		if hovering {
			anchorY = pointerY
		}
		spec := buildStockPopupSpec("stock-plot-popup", d.stock, d.period, data, overlay, flow, markers, d.indicators, cursor, chartCtx, places, t.Text, anchorX, anchorY, pb)
		chartHoverPopup(c, spec)
	}
	statusLabel(c, detail).FontFeatures("tnum").Wrap()
}

func chartHasVolume(data chartData) bool {
	for _, sample := range data.points {
		if sample.bar.Volume != nil {
			return true
		}
	}
	return false
}

func hasMACD(data chartData) bool {
	return !data.line && !math.IsNaN(data.points[len(data.points)-1].values.histogram)
}

func drawStockPlot(p *ui.Painter, r ui.Rect, theme *ui.Theme, surface ui.Color, data chartData, overlay indexOverlay, flow mainFlowOverlay, markers tradeMarkerOverlay, period int, options chartIndicators, cursor int, code string, places int) {
	plot := ui.Rect{X: r.X + chartLeft, Y: r.Y + 8, W: r.W - chartLeft - chartRight, H: r.H - chartFooter - 8}
	if plot.W <= 0 || plot.H <= 0 {
		return
	}
	hasVol := options.volume && chartHasVolume(data)
	hasMACD := options.macd && hasMACD(data)
	hasFlow := flow.hasAny
	subCount := 0
	if hasVol {
		subCount++
	}
	if hasMACD {
		subCount++
	}
	if hasFlow {
		subCount++
	}
	subShare := float32(0.19)
	if subCount == 3 {
		subShare = 0.16
	} else if subCount == 1 && hasFlow && data.line {
		subShare = 0.24
	}
	price, volume, macd, mainFlow := plot, ui.Rect{}, ui.Rect{}, ui.Rect{}
	if hasVol {
		volume = ui.Rect{X: plot.X, W: plot.W, H: plot.H * subShare}
		price.H -= volume.H + 8
	}
	if hasMACD {
		macd = ui.Rect{X: plot.X, W: plot.W, H: plot.H * subShare}
		price.H -= macd.H + 8
	}
	if hasFlow {
		mainFlow = ui.Rect{X: plot.X, W: plot.W, H: plot.H * subShare}
		price.H -= mainFlow.H + 8
	}
	curY := price.Y + price.H + 8
	if hasVol {
		volume.Y = curY
		curY += volume.H + 8
	}
	if hasMACD {
		macd.Y = curY
		curY += macd.H + 8
	}
	if hasFlow {
		mainFlow.Y = curY
	}
	xAt := func(i int) float32 { return plot.X + data.xAt(i)*plot.W }
	width := min(16, plot.W/float32(len(data.points))*0.63)
	if data.line {
		width = min(8, max(1.3, width))
	}
	grid := theme.Border.Alpha(0.75)
	yPrice := drawChartPrices(p, r.X, theme, grid, surface, price, data, overlay, markers, options, width, xAt, places)
	var yVol, yMACD func(float64) float32
	if volume.H > 0 {
		yVol = drawChartVolume(p, r.X, theme, grid, volume, data, options, width, xAt)
	}
	if macd.H > 0 {
		yMACD = drawChartMACD(p, r.X, theme, grid, macd, data, width, xAt)
	}
	if mainFlow.H > 0 {
		drawChartMainFlow(p, r.X, theme, grid, mainFlow, flow, width, xAt)
	}
	p.Line(plot.X, plot.Y+plot.H, plot.X+plot.W, plot.Y+plot.H, 1, grid)
	chartTimeAxis(p, theme, r, plot, data, period, code)
	if cursor >= 0 && cursor < len(data.points) {
		pt := data.points[cursor]
		x := xAt(cursor)
		pillBg := chartPopupBackground(theme)
		pillBorder := theme.Border.Alpha(0.85)
		ringFill := ui.Hex("#F5F5F5")

		drawChartDashedVLine(p, x, plot.Y, plot.Y+plot.H, theme.Focus.Alpha(0.75))

		if yPrice != nil {
			yClose := yPrice(pt.bar.Close)
			if yClose >= price.Y && yClose <= price.Y+price.H {
				drawChartDashedHLine(p, price.X, price.X+price.W, yClose, theme.TextMuted.Alpha(0.45))
				priceTxt := fmt.Sprintf("%.*f", places, pt.bar.Close)
				pillY := max(price.Y, min(price.Y+price.H-16, yClose-8))
				drawChartAxisPill(p, priceTxt, r.X+chartLeft/2, pillY, r.X+1, plot.X-2, pillBg, pillBorder, theme.Text)
			}
			if data.line {
				drawChartRingMarker(p, x, yClose, 3.5, chartPriceLine, ringFill)
				if options.average && pt.average > 0 {
					drawChartRingMarker(p, x, yPrice(pt.average), 3.2, chartMAColors[0], ringFill)
				}
			} else {
				for j, enabled := range options.ma {
					if enabled && !math.IsNaN(pt.values.ma[j]) {
						drawChartRingMarker(p, x, yPrice(pt.values.ma[j]), 3.3, chartMAColors[j], ringFill)
					}
				}
				if options.boll && !math.IsNaN(pt.values.boll) {
					drawChartRingMarker(p, x, yPrice(pt.values.boll), 3.2, chartBandColor, ringFill)
				}
			}
			if overlay.hasAny && cursor < len(overlay.points) && overlay.points[cursor].valid {
				drawChartRingMarker(p, x, yPrice(overlay.points[cursor].mapped), 3.2, chartIndexLine, ringFill)
			}
		}
		if volume.H > 0 && yVol != nil && options.volumeMA && !data.line && !math.IsNaN(pt.values.volumeMA) {
			drawChartRingMarker(p, x, yVol(pt.values.volumeMA), 3.2, chartMAColors[0], ringFill)
		}
		if macd.H > 0 && yMACD != nil && !math.IsNaN(pt.values.dif) {
			drawChartRingMarker(p, x, yMACD(pt.values.dif), 3.0, chartMAColors[2], ringFill)
			drawChartRingMarker(p, x, yMACD(pt.values.dea), 3.0, chartMAColors[0], ringFill)
		}
		drawChartAxisPill(p, chartAxisPillDate(pt.bar.At, period), x, plot.Y+plot.H+2, r.X+2, r.X+r.W-2, pillBg, pillBorder, theme.Text)
	}
}

func chartScale(box ui.Rect, low, high float64) func(float64) float32 {
	if low == high {
		padding := max(0.01, math.Abs(low)*0.005)
		low, high = low-padding, high+padding
	}
	return func(value float64) float32 { return box.Y + float32((high-value)/(high-low))*box.H }
}

func drawChartPrices(p *ui.Painter, left float32, theme *ui.Theme, grid, surface ui.Color, box ui.Rect, data chartData, overlay indexOverlay, markers tradeMarkerOverlay, options chartIndicators, width float32, xAt func(int) float32, places int) func(float64) float32 {
	low, high := math.Inf(1), math.Inf(-1)
	add := func(value float64) {
		if !math.IsNaN(value) {
			low, high = min(low, value), max(high, value)
		}
	}
	for _, point := range data.points {
		if data.line {
			add(point.bar.Close)
			if options.average && point.average > 0 {
				add(point.average)
			}
			continue
		}
		add(point.bar.Low)
		add(point.bar.High)
		for i, enabled := range options.ma {
			if enabled {
				add(point.values.ma[i])
			}
		}
		if options.boll {
			add(point.values.upper)
			add(point.values.lower)
		}
	}
	if options.prevClose && data.previousClose > 0 {
		add(data.previousClose)
	}
	if overlay.hasAny {
		for _, pt := range overlay.points {
			if pt.valid {
				add(pt.mapped)
			}
		}
	}
	span := high - low
	basePad := max(span*0.04, 0.01)
	lowPad, highPad := basePad, basePad
	if markers.hasAny && box.H > 20 {
		if span > 0 {
			sides := 0
			if markers.hasBuy {
				sides++
			}
			if markers.hasSell {
				sides++
			}
			reserve := min(float32(20), box.H*0.22)
			inner := max(box.H-float32(sides)*reserve, box.H*0.4)
			markerPad := span * float64(reserve/inner)
			if markers.hasBuy {
				lowPad = max(lowPad, markerPad)
			}
			if markers.hasSell {
				highPad = max(highPad, markerPad)
			}
		} else {
			if markers.hasBuy {
				lowPad = max(lowPad, 0.02)
			}
			if markers.hasSell {
				highPad = max(highPad, 0.02)
			}
		}
	}
	low, high = low-lowPad, high+highPad
	yAt := chartScale(box, low, high)
	drawOverlay := func() {
		if !overlay.hasAny {
			return
		}
		chartDashedLine(p, data.points, xAt, yAt, chartIndexLine, data.sessions > 1, func(i int) float64 {
			if i < len(overlay.points) && overlay.points[i].valid {
				return overlay.points[i].mapped
			}
			return math.NaN()
		})
	}
	for i := range 5 {
		value := high - (high-low)*float64(i)/4
		yy := yAt(value)
		p.Line(box.X, yy, box.X+box.W, yy, 1, grid)
		p.Text(left+3, yy-6, fmt.Sprintf("%.*f", places, value), 10, theme.TextMuted)
	}
	if data.line {
		if options.prevClose && data.previousClose > 0 {
			yy := yAt(data.previousClose)
			for x := box.X; x < box.X+box.W; x += 7 {
				p.Line(x, yy, min(x+4, box.X+box.W), yy, 1, theme.TextMuted.Alpha(0.6))
			}
		}
		chartLine(p, data.points, xAt, yAt, chartPriceLine, data.sessions > 1, func(v chartPoint) float64 { return v.bar.Close })
		if options.average {
			chartLine(p, data.points, xAt, yAt, chartMAColors[0], false, func(v chartPoint) float64 {
				if v.average <= 0 {
					return math.NaN()
				}
				return v.average
			})
		}
		drawOverlay()
		drawChartTradeMarkers(p, box, surface, data, markers, xAt, yAt)
		return yAt
	}
	for i, point := range data.points {
		bar, x := point.bar, xAt(i)
		yOpen, yClose := yAt(bar.Open), yAt(bar.Close)
		color := candleColor(theme, bar)
		p.Line(x, yAt(bar.High), x, yAt(bar.Low), 1, color)
		body := ui.Rect{X: x - width/2, Y: min(yOpen, yClose), W: width, H: max(1, absY(yOpen-yClose))}
		if bar.Close > bar.Open && body.H > 2 && body.W > 2 {
			p.Fill(body, surface, 0)
			p.Stroke(body, color, 0, 1)
		} else {
			p.Fill(body, color, 0)
		}
	}
	for i, enabled := range options.ma {
		if enabled {
			chartLine(p, data.points, xAt, yAt, chartMAColors[i], false, func(v chartPoint) float64 { return v.values.ma[i] })
		}
	}
	if options.boll {
		chartLine(p, data.points, xAt, yAt, chartBandColor, false, func(v chartPoint) float64 { return v.values.boll })
		chartLine(p, data.points, xAt, yAt, chartBandColor.Alpha(0.65), false, func(v chartPoint) float64 { return v.values.upper })
		chartLine(p, data.points, xAt, yAt, chartBandColor.Alpha(0.65), false, func(v chartPoint) float64 { return v.values.lower })
	}
	drawOverlay()
	drawChartTradeMarkers(p, box, surface, data, markers, xAt, yAt)
	// Annotate visible window high/low extremes matching reference candlestick markers.
	if options.extremes && len(data.points) > 1 {
		hiIdx, loIdx := 0, 0
		for i := 1; i < len(data.points); i++ {
			if data.points[i].bar.High > data.points[hiIdx].bar.High {
				hiIdx = i
			}
			if data.points[i].bar.Low < data.points[loIdx].bar.Low {
				loIdx = i
			}
		}
		drawExtreme := func(idx int, val float64, above bool) {
			txt := fmt.Sprintf("%.*f", places, val)
			tw, _ := p.MeasureText(0, ui.Span{Text: txt, Size: 10})
			x := max(box.X, min(box.X+box.W-tw, xAt(idx)-tw/2))
			y := yAt(val) + 2
			if above {
				offset := float32(13)
				if markers.hasAny && idx < len(markers.points) && markers.points[idx].hasSell {
					offset = 32
				}
				y = max(box.Y, yAt(val)-offset)
			} else {
				offset := float32(2)
				if markers.hasAny && idx < len(markers.points) && markers.points[idx].hasBuy {
					offset = 21
				}
				y = min(box.Y+box.H-12, yAt(val)+offset)
			}
			p.Text(x, y, txt, 10, theme.Text)
		}
		drawExtreme(hiIdx, data.points[hiIdx].bar.High, true)
		drawExtreme(loIdx, data.points[loIdx].bar.Low, false)
	}
	return yAt
}

func drawChartTradeMarkers(p *ui.Painter, box ui.Rect, surface ui.Color, data chartData, markers tradeMarkerOverlay, xAt func(int) float32, yAt func(float64) float32) {
	if !markers.hasAny || box.W <= 0 || box.H <= 0 {
		return
	}
	for i, mp := range markers.points {
		if i >= len(data.points) || (!mp.hasBuy && !mp.hasSell) {
			continue
		}
		x := xAt(i)
		bar := data.points[i].bar
		buyAnchor, sellAnchor := yAt(bar.Low), yAt(bar.High)
		if data.line {
			anchor := yAt(bar.Close)
			buyAnchor, sellAnchor = anchor, anchor
		}
		if mp.hasBuy {
			drawTradeBadge(p, x, buyAnchor, true, box, surface)
		}
		if mp.hasSell {
			drawTradeBadge(p, x, sellAnchor, false, box, surface)
		}
	}
}

func drawTradeBadge(p *ui.Painter, x, anchorY float32, buy bool, box ui.Rect, surface ui.Color) {
	letter, fill := "S", chartTradeSellFill
	if buy {
		letter, fill = "B", chartTradeBuyFill
	}
	span := ui.Span{Text: letter, Size: 9.5, Weight: 700, Color: ui.Hex("#FFFFFF")}
	tw, th := p.MeasureText(0, span)
	if tw <= 0 {
		tw = 6
	}
	if th <= 0 {
		th = 11
	}
	badgeW := max(float32(14), tw+5)
	badgeH := max(float32(14), th+2)
	const radius, gap, tipH, tipHalfW float32 = 3.5, 2, 3.5, 3

	badgeX := max(box.X+1, min(box.X+box.W-badgeW-1, x-badgeW/2))
	tipX := max(badgeX+tipHalfW+1, min(badgeX+badgeW-tipHalfW-1, x))

	var badgeY float32
	var tri ui.Path
	var drawTip bool
	if buy {
		tipY := anchorY + gap
		badgeY = max(box.Y+1, min(box.Y+box.H-badgeH-1, tipY+tipH))
		drawTip = badgeY >= tipY+tipH-0.5
		if drawTip {
			tri.MoveTo(tipX, badgeY-tipH).LineTo(tipX+tipHalfW, badgeY+0.8).LineTo(tipX-tipHalfW, badgeY+0.8).Close()
		}
	} else {
		tipY := anchorY - gap
		badgeY = max(box.Y+1, min(box.Y+box.H-badgeH-1, tipY-tipH-badgeH))
		drawTip = badgeY+badgeH <= tipY-tipH+0.5
		if drawTip {
			tri.MoveTo(tipX, badgeY+badgeH+tipH).LineTo(tipX-tipHalfW, badgeY+badgeH-0.8).LineTo(tipX+tipHalfW, badgeY+badgeH-0.8).Close()
		}
	}

	rect := ui.Rect{X: badgeX, Y: badgeY, W: badgeW, H: badgeH}
	p.Fill(rect, fill, radius)
	p.Stroke(rect, surface.Alpha(0.9), radius, 1)
	if drawTip {
		p.FillPath(&tri, fill)
	}
	p.RichText(badgeX+(badgeW-tw)/2, badgeY+(badgeH-th)/2, 0, span)
}

func absY(v float32) float32 {
	return max(v, -v)
}

func candleColor(theme *ui.Theme, bar market.Bar) ui.Color {
	switch {
	case bar.Close > bar.Open:
		return gainColor
	case bar.Close < bar.Open:
		return lossColor
	default:
		return theme.TextMuted
	}
}

func drawChartVolume(p *ui.Painter, left float32, theme *ui.Theme, grid ui.Color, box ui.Rect, data chartData, options chartIndicators, width float32, xAt func(int) float32) func(float64) float32 {
	peak := 0.0
	for _, point := range data.points {
		if point.bar.Volume != nil {
			peak = max(peak, *point.bar.Volume)
		}
	}
	yAt := chartScale(box, 0, max(peak, 1))
	p.Line(box.X, box.Y, box.X+box.W, box.Y, 1, grid)
	p.Text(left+3, box.Y, compactQuote(&peak, ""), 10, theme.TextMuted)
	zero := yAt(0)
	for i, point := range data.points {
		if value := point.bar.Volume; value != nil && *value > 0 {
			yy := yAt(*value)
			p.Fill(ui.Rect{X: xAt(i) - width/2, Y: yy, W: width, H: max(1, zero-yy)}, candleColor(theme, point.bar).Alpha(0.85), 0)
		}
	}
	if options.volumeMA && !data.line {
		chartLine(p, data.points, xAt, yAt, chartMAColors[0], false, func(v chartPoint) float64 { return v.values.volumeMA })
	}
	return yAt
}

func drawChartMACD(p *ui.Painter, left float32, theme *ui.Theme, grid ui.Color, box ui.Rect, data chartData, width float32, xAt func(int) float32) func(float64) float32 {
	low, high := 0.0, 0.0
	for _, point := range data.points {
		if v := point.values; !math.IsNaN(v.histogram) {
			low, high = min(low, v.dif, v.dea, v.histogram), max(high, v.dif, v.dea, v.histogram)
		}
	}
	yAt := chartScale(box, low, high)
	zero := yAt(0)
	p.Line(box.X, box.Y, box.X+box.W, box.Y, 1, grid)
	p.Line(box.X, zero, box.X+box.W, zero, 1, theme.Border)
	p.Text(left+3, zero-5, "0", 10, theme.TextMuted)
	for i, point := range data.points {
		value := point.values.histogram
		if math.IsNaN(value) || value == 0 {
			continue
		}
		color := gainColor
		if value < 0 {
			color = lossColor
		}
		yy := yAt(value)
		p.Fill(ui.Rect{X: xAt(i) - width/2, Y: min(yy, zero), W: width, H: max(1, absY(yy-zero))}, color.Alpha(0.85), 0)
	}
	chartLine(p, data.points, xAt, yAt, chartMAColors[2], false, func(v chartPoint) float64 { return v.values.dif })
	chartLine(p, data.points, xAt, yAt, chartMAColors[0], false, func(v chartPoint) float64 { return v.values.dea })
	return yAt
}

func compactSignedAxisMoney(v float64) string {
	if math.Abs(v) < 1e-6 {
		return "0"
	}
	text := compactAxisMoney(v)
	if v > 0 && !strings.HasPrefix(text, "+") {
		return "+" + text
	}
	return text
}

func drawChartMainFlow(p *ui.Painter, left float32, theme *ui.Theme, grid ui.Color, box ui.Rect, flow mainFlowOverlay, width float32, xAt func(int) float32) {
	low, high := 0.0, 0.0
	for _, pt := range flow.points {
		if pt.valid {
			low, high = min(low, pt.net), max(high, pt.net)
		}
	}
	if low == 0 && high == 0 {
		low, high = -1, 1
	} else {
		pad := (high - low) * 0.08
		if high > 0 {
			high += pad
		}
		if low < 0 {
			low -= pad
		}
	}
	yAt := chartScale(box, low, high)
	zero := yAt(0)
	p.Line(box.X, box.Y, box.X+box.W, box.Y, 1, grid)
	p.Line(box.X, zero, box.X+box.W, zero, 1, theme.Border)

	topY := box.Y
	botY := box.Y + box.H - 10
	p.Text(left+3, topY, compactSignedAxisMoney(high), 10, theme.TextMuted)
	if box.H >= 28 && low != high {
		p.Text(left+3, botY, compactSignedAxisMoney(low), 10, theme.TextMuted)
	}
	if zero-5 >= topY+11 && zero-5 <= botY-11 {
		p.Text(left+3, zero-5, "0", 10, theme.TextMuted)
	}

	if !flow.intraday {
		for i, pt := range flow.points {
			if !pt.valid {
				continue
			}
			if pt.net == 0 {
				p.Fill(ui.Rect{X: xAt(i) - width/2, Y: zero, W: width, H: 1}, theme.TextMuted, 0)
				continue
			}
			col := gainColor
			if pt.net < 0 {
				col = lossColor
			}
			yy := yAt(pt.net)
			p.Fill(ui.Rect{X: xAt(i) - width/2, Y: min(yy, zero), W: width, H: max(1, absY(yy-zero))}, col.Alpha(0.85), 0)
		}
		return
	}

	var posPath, negPath ui.Path
	hasPos, hasNeg := false, false
	started := false
	segCount := 0
	var prevX, prevY float32
	var prevV float64
	flushSolo := func() {
		if started && segCount == 0 {
			col := gainColor
			if prevV < 0 {
				col = lossColor
			}
			p.Fill(ui.Rect{X: prevX - 1.2, Y: prevY - 1.2, W: 2.4, H: 2.4}, col, 1.2)
		}
	}
	addSeg := func(path *ui.Path, flag *bool, x0, y0, x1, y1 float32) {
		path.MoveTo(x0, y0)
		path.LineTo(x1, y1)
		*flag = true
	}
	for i, pt := range flow.points {
		if !pt.valid {
			flushSolo()
			started = false
			continue
		}
		x, y, v := xAt(i), yAt(pt.net), pt.net
		if !started {
			prevX, prevY, prevV = x, y, v
			started, segCount = true, 0
			continue
		}
		segCount++
		switch {
		case prevV >= 0 && v >= 0:
			addSeg(&posPath, &hasPos, prevX, prevY, x, y)
		case prevV <= 0 && v <= 0:
			addSeg(&negPath, &hasNeg, prevX, prevY, x, y)
		default:
			frac := float32(prevV / (prevV - v))
			xm := prevX + (x-prevX)*frac
			if prevV > 0 {
				addSeg(&posPath, &hasPos, prevX, prevY, xm, zero)
				addSeg(&negPath, &hasNeg, xm, zero, x, y)
			} else {
				addSeg(&negPath, &hasNeg, prevX, prevY, xm, zero)
				addSeg(&posPath, &hasPos, xm, zero, x, y)
			}
		}
		prevX, prevY, prevV = x, y, v
	}
	flushSolo()
	if hasPos {
		p.StrokePath(&posPath, 1.5, gainColor)
	}
	if hasNeg {
		p.StrokePath(&negPath, 1.5, lossColor)
	}
}

func chartLine(p *ui.Painter, points []chartPoint, xAt func(int) float32, yAt func(float64) float32, color ui.Color, breakOnDate bool, get func(chartPoint) float64) {
	var path ui.Path
	started := false
	for i, point := range points {
		value := get(point)
		if math.IsNaN(value) {
			started = false
			continue
		}
		x, y := xAt(i), yAt(value)
		newDay := breakOnDate && i > 0 && point.bar.At.Day() != points[i-1].bar.At.Day()
		if started && !newDay {
			path.LineTo(x, y)
		} else {
			path.MoveTo(x, y)
			p.Fill(ui.Rect{X: x - 1, Y: y - 1, W: 2, H: 2}, color, 1)
		}
		started = true
	}
	p.StrokePath(&path, 1.2, color)
}

func chartDashedLine(p *ui.Painter, points []chartPoint, xAt func(int) float32, yAt func(float64) float32, color ui.Color, breakOnDate bool, get func(int) float64) {
	const dashLen, gapLen float32 = 5, 3
	var path ui.Path
	started := false
	segCount := 0
	var prevX, prevY float32
	drawing := true
	rem := dashLen
	flushSolo := func() {
		if started && segCount == 0 {
			p.Fill(ui.Rect{X: prevX - 1.2, Y: prevY - 1.2, W: 2.4, H: 2.4}, color, 1.2)
		}
	}
	for i, point := range points {
		value := get(i)
		if math.IsNaN(value) {
			flushSolo()
			started = false
			continue
		}
		x, y := xAt(i), yAt(value)
		newDay := breakOnDate && i > 0 && point.bar.At.In(market.Beijing).Day() != points[i-1].bar.At.In(market.Beijing).Day()
		if !started || newDay {
			flushSolo()
			prevX, prevY = x, y
			started, segCount, drawing, rem = true, 0, true, dashLen
			continue
		}
		dx, dy := x-prevX, y-prevY
		seg := float32(math.Hypot(float64(dx), float64(dy)))
		if seg <= 0 {
			continue
		}
		segCount++
		ux, uy := dx/seg, dy/seg
		cx, cy := prevX, prevY
		left := seg
		for left > 0 {
			step := min(left, rem)
			nx, ny := cx+ux*step, cy+uy*step
			if drawing {
				path.MoveTo(cx, cy)
				path.LineTo(nx, ny)
			}
			cx, cy = nx, ny
			left -= step
			rem -= step
			if rem <= 0.001 {
				drawing = !drawing
				if drawing {
					rem = dashLen
				} else {
					rem = gapLen
				}
			}
		}
		prevX, prevY = x, y
	}
	flushSolo()
	p.StrokePath(&path, 1.4, color)
}

func chartTimeAxis(p *ui.Painter, theme *ui.Theme, r, box ui.Rect, data chartData, period int, code string) {
	y := box.Y + box.H + 4
	labelAt := func(x float32, label string) {
		width, _ := p.MeasureText(0, ui.Span{Text: label, Size: 10})
		p.Text(max(r.X, min(r.X+r.W-width, x-width/2)), y, label, 10, theme.TextMuted)
	}
	if period == intradayChart {
		sessions := market.SessionBounds(code)
		morning, afternoon := sessions[0], sessions[1]
		for _, minute := range [...]int{morning[0], (morning[0] + morning[1]) / 2, morning[1], (afternoon[0] + afternoon[1]) / 2, afternoon[1]} {
			at := time.Date(2000, 1, 1, minute/60, minute%60, 0, 0, market.Beijing)
			offset, duration := sessionOffset(at, code)
			labelAt(box.X+box.W*offset/duration, at.Format("15:04"))
		}
		return
	}
	if period == fiveDayChart {
		day, index := "", 0
		for _, point := range data.points {
			next := point.bar.At.In(market.Beijing).Format("01-02")
			if day != next {
				labelAt(box.X+box.W*(float32(index)+0.5)/float32(data.sessions), next)
				index++
				day = next
			}
		}
		return
	}
	last := len(data.points) - 1
	count := min(6, len(data.points))
	// Use fewer labels for a compact canvas and for large, sparse candles.
	count = min(count, max(1, int(box.W/78)))
	for i := range count {
		index := i * last / max(1, count-1)
		at := data.points[index].bar.At.In(market.Beijing)
		label := at.Format("06-01-02")
		if period == yearChart {
			label = at.Format("2006")
		} else if period == quarterChart {
			label = fmt.Sprintf("%dQ%d", at.Year()%100, (int(at.Month())-1)/3+1)
		} else if period >= twoHourChart {
			label = at.Format("01-02 15:04")
		}
		labelAt(box.X+data.xAt(index)*box.W, label)
	}
}

func replayTargetDate(points []chartPoint, cursor int) string {
	if len(points) == 0 {
		return ""
	}
	idx := cursor
	if idx < 0 || idx >= len(points) {
		idx = len(points) - 1
	}
	now := time.Now().In(market.Beijing)
	today := now.Format(time.DateOnly)
	day := points[idx].bar.At.In(market.Beijing).Format(time.DateOnly)
	// Before market close, skip today's unclosed candle when choosing default replay date.
	if day == today && now.Hour()*60+now.Minute() < 15*60+5 {
		if idx > 0 {
			return points[idx-1].bar.At.In(market.Beijing).Format(time.DateOnly)
		}
		return ""
	}
	return day
}

func (a *app) orderBookView(c *ui.Context, d *stockDetail, book *market.OrderBook, fixedWidth float32) {
	t := c.Theme()
	places := priceDigits(d.stock)
	preClose := float64(d.quote.value.PreviousClose) / market.PriceScale
	isHK := d.stock.Exchange == "HK"
	shareUnit := 100.0
	if isHK {
		shareUnit = 1.0
	}

	metricOf := func(lv market.OrderLevel) float64 {
		if lv.Price <= 0 || lv.Volume <= 0 {
			return 0
		}
		if d.orderBookMode == 1 {
			return (float64(lv.Price) / market.PriceScale) * lv.Volume
		}
		return lv.Volume / shareUnit
	}
	var maxVal, buyVol, sellVol, buyAmt, sellAmt float64
	for i := range 5 {
		maxVal = max(maxVal, metricOf(book.Buy[i]), metricOf(book.Sell[i]))
		buyVol += book.Buy[i].Volume
		sellVol += book.Sell[i].Volume
		buyAmt += (float64(book.Buy[i].Price) / market.PriceScale) * book.Buy[i].Volume
		sellAmt += (float64(book.Sell[i].Price) / market.PriceScale) * book.Sell[i].Volume
	}
	totalVol := buyVol + sellVol
	var buyRatio float32 = 0.5
	var weibi *float64
	if totalVol > 0 {
		buyRatio = float32(buyVol / totalVol)
		wb := (buyVol - sellVol) / totalVol * 100
		weibi = &wb
	}
	weicha := (buyVol - sellVol) / shareUnit

	formatLevelVal := func(lv market.OrderLevel) string {
		if lv.Volume <= 0 {
			return "—"
		}
		if d.orderBookMode == 1 {
			amt := (float64(lv.Price) / market.PriceScale) * lv.Volume
			return compactQuote(&amt, "")
		}
		qty := lv.Volume / shareUnit
		if qty >= 1e4 {
			return fmt.Sprintf("%.1f万", qty/1e4)
		}
		return fmt.Sprintf("%.0f", qty)
	}

	col := ui.Column(c).Gap(spaceXS).Padding(spaceSM).Radius(cardRadius).
		Background(t.Surface).Border(1, t.Border).Label("五档盘口")
	if fixedWidth > 0 {
		col.Width(fixedWidth)
	} else {
		col.FillWidth()
	}
	col.Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(spaceXS).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(spaceXS).Children(func() {
				ui.Text(c, "五档").FontWeight(600).SingleLine()
				if weibi != nil {
					ui.Text(c, "委 "+scalar(weibi, "%", true)).FontSize(metaSize).FontWeight(600).
						FontFeatures("tnum").TextColor(numberColor(c, weibi)).SingleLine()
				}
			})
			stockTabs(c, "盘口口径", &d.orderBookMode, []string{"量", "额"}, spaceSM, func() {})
		})
		drawSide := func(labelPrefix string, levels [5]market.OrderLevel, reverse bool, barColor ui.Color) {
			ui.Column(c).FillWidth().Gap(1).Children(func() {
				for step := range 5 {
					idx := step
					if reverse {
						idx = 4 - step
					}
					lv := levels[idx]
					priceText := "—"
					priceColor := t.TextMuted
					if lv.Price > 0 {
						pf := float64(lv.Price) / market.PriceScale
						priceText = fmt.Sprintf("%.*f", places, pf)
						if preClose > 0 {
							diff := pf - preClose
							priceColor = numberColor(c, &diff)
						} else {
							priceColor = t.Text
						}
					}
					var pct float32
					if maxVal > 0 {
						pct = float32(metricOf(lv) / maxVal)
					}
					rowLabel := fmt.Sprintf("%s%d", labelPrefix, idx+1)
					row := ui.Row(c).FillWidth().Height(20).AlignItems(ui.Center).Justify(ui.SpaceBetween).
						Gap(spaceXS).Padding(0, spaceXS).Radius(4).Cursor(ui.CursorPointer).
						Tooltip(rowLabel + " " + priceText + " · 点击复制价格").
						Draw(func(p *ui.Painter, r ui.Rect) {
							if pct > 0 {
								bw := r.W * pct
								p.Fill(ui.Rect{X: r.X + r.W - bw, Y: r.Y + 1, W: bw, H: r.H - 2}, barColor.Alpha(0.18), 3)
							}
						}).Children(func() {
						statusLabel(c, rowLabel).SingleLine()
						ui.Text(c, priceText).FontSize(metaSize).FontWeight(600).FontFeatures("tnum").
							TextColor(priceColor).SingleLine()
						ui.Text(c, formatLevelVal(lv)).FontSize(metaSize).FontFeatures("tnum").
							TextColor(t.TextMuted).SingleLine()
					})
					if lv.Price > 0 && row.Clicked() {
						mygo.Clipboard.WriteText(priceText)
						d.notice = "已复制价格 " + priceText
					}
				}
			})
		}
		drawSide("卖", book.Sell, true, lossColor)
		ui.Box(c).FillWidth().Height(1).Background(t.Border)
		drawSide("买", book.Buy, false, gainColor)
		splitBar(c, buyRatio, gainColor, lossColor)
		ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(spaceXS).Children(func() {
			buyText, sellText := "—", "—"
			if totalVol > 0 {
				if d.orderBookMode == 1 {
					buyText = compactQuote(&buyAmt, "")
					sellText = compactQuote(&sellAmt, "")
				} else {
					b, s := buyVol/shareUnit, sellVol/shareUnit
					buyText = compactQuote(&b, "")
					sellText = compactQuote(&s, "")
				}
			}
			ui.Text(c, "买 "+buyText).FontSize(metaSize).FontFeatures("tnum").TextColor(gainColor).SingleLine()
			wcLabel := "委差 " + signedMoney(&weicha)
			if isHK {
				wcLabel = strings.TrimSuffix(wcLabel, "元") + "股"
			} else {
				wcLabel = strings.TrimSuffix(wcLabel, "元") + "手"
			}
			statusLabel(c, wcLabel).FontFeatures("tnum").SingleLine().Ellipsis("…").Tooltip(wcLabel)
			ui.Text(c, "卖 "+sellText).FontSize(metaSize).FontFeatures("tnum").TextColor(lossColor).SingleLine()
		})
	})
}

func (a *app) historyReplayDialog(c *ui.Context, d *stockDetail) {
	// Build sorted trading dates from loaded day K bars for prev/next navigation.
	var dates []string
	if slot := d.charts[chartChoice{period: dayChart, adjust: d.adjust}]; slot != nil {
		for _, pt := range slot.value.points {
			dates = append(dates, pt.bar.At.In(market.Beijing).Format(time.DateOnly))
		}
	}
	curIdx := slices.Index(dates, d.replayDate)
	canPrev := curIdx > 0
	canNext := curIdx >= 0 && curIdx < len(dates)-1
	if canNext {
		now := time.Now().In(market.Beijing)
		if dates[curIdx+1] == now.Format(time.DateOnly) && now.Hour()*60+now.Minute() < 15*60+5 {
			canNext = false
		}
	}

	ui.Modal(c, &d.replayOpen, func() {
		t := c.Theme()
		winW, winH := c.Size()
		w := min(float32(660), max(float32(520), winW-spaceXL*2))
		ui.Column(c).Width(w).MaxHeight(winH-spaceXL*2).Gap(spaceSM).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Wrap().Gap(spaceSM).Children(func() {
				pageTitle(c, d.stock.Title()+" · 历史分时回放").SingleLine().Ellipsis("…")
				ui.Row(c).AlignItems(ui.Center).Gap(spaceXS).Children(func() {
					if secondaryAction(c, "上一交易日").MinHeight(fieldHeight).Disabled(!canPrev || d.replay.busy()).Clicked() {
						a.openHistoryReplay(d, dates[curIdx-1])
					}
					statusLabel(c, d.replayDate).FontFeatures("tnum").SingleLine()
					if secondaryAction(c, "下一交易日").MinHeight(fieldHeight).Disabled(!canNext || d.replay.busy()).Clicked() {
						a.openHistoryReplay(d, dates[curIdx+1])
					}
					if secondaryAction(c, "关闭").MinHeight(fieldHeight).Clicked() {
						d.replayOpen = false
					}
				})
			})
			readFeedback(c, "历史分时", d.replay, func() {
				d.replay = marketRead[market.HistoryIntraday]{}
				a.openHistoryReplay(d, d.replayDate)
			})
			pts := d.replay.value.Points
			if len(pts) == 0 {
				if !d.replay.busy() {
					analysisEmpty(c, "该交易日暂无历史分时数据")
				}
				return
			}
			places := priceDigits(d.stock)
			currency := market.CurrencyUnit(d.stock.Instrument().CurrencyCode())
			openP := float64(pts[0].Price) / market.PriceScale
			closeP := float64(pts[len(pts)-1].Price) / market.PriceScale
			highP, lowP, totalAmt := openP, openP, 0.0
			minutes := make([]market.MinuteQuote, len(pts))
			for i, pt := range pts {
				pf := float64(pt.Price) / market.PriceScale
				highP, lowP = max(highP, pf), min(lowP, pf)
				totalAmt += pt.Amount
				minutes[i] = market.MinuteQuote{At: pt.At, Price: pt.Price, Average: pt.Average}
			}
			var pct *float64
			pre := float64(d.replay.value.PreviousClose) / market.PriceScale
			if pre > 0 {
				p := (closeP - pre) / pre * 100
				pct = &p
			}
			quoteMetrics(c, []stockMetric{
				{"开盘", fmt.Sprintf("%.*f", places, openP)},
				{"最高", fmt.Sprintf("%.*f", places, highP)},
				{"最低", fmt.Sprintf("%.*f", places, lowP)},
				{"收盘", fmt.Sprintf("%.*f (%s)", places, closeP, scalar(pct, "%", true))},
			})
			replayData := intradayData(market.Quote{PreviousClose: d.replay.value.PreviousClose, Minutes: minutes}, d.stock.Code)
			for i := range pts {
				v := pts[i].Volume
				replayData.points[i].bar.Volume = &v
			}
			surface := a.screenTheme().table
			plotH := min(float32(250), max(float32(150), winH-250))
			plot := ui.Box(c).FillWidth().Height(plotH).Clip().Focusable().
				Background(surface).Radius(cardRadius).Border(1, t.Border).
				Role(ui.RoleImage).Label("历史分时图 " + d.replayDate)
			last := len(replayData.points) - 1
			if plot.Shortcut(0, ui.KeyLeft) {
				if d.replayCursor < 0 {
					d.replayCursor = last
				} else {
					d.replayCursor = max(0, d.replayCursor-1)
				}
			}
			if plot.Shortcut(0, ui.KeyRight) {
				if d.replayCursor < 0 {
					d.replayCursor = last
				} else {
					d.replayCursor = min(last, d.replayCursor+1)
				}
			}
			pb := plot.Bounds()
			cursor := d.replayCursor
			hovering := false
			var pointerY float32
			if px, py, over := plot.PointerPosition(); over {
				width := pb.W - chartLeft - chartRight
				if width > 0 {
					cursor = nearestPoint(replayData, (px-chartLeft)/width)
					hovering = true
					pointerY = pb.Y + py
				}
			}
			idx := last
			if cursor >= 0 && cursor <= last {
				idx = cursor
			}
			curPt := replayData.points[idx].bar
			replayMarkers := a.tradeMarkerOverlay(d, replayData, intradayChart)
			detail := fmt.Sprintf("%s  价格 %.*f  成交额 %s", curPt.At.In(market.Beijing).Format("15:04"), places, curPt.Close, compactQuote(&totalAmt, currency))
			if replayMarkers.hasAny && idx < len(replayMarkers.points) {
				detail += tradeMarkerSummaryText(replayMarkers.points[idx])
			}
			replayIndicators := chartIndicators{average: true, prevClose: true, volume: true, tradeMarkers: d.indicators.tradeMarkers}
			plot.Description(detail).Draw(func(p *ui.Painter, r ui.Rect) {
				drawStockPlot(p, r, t, surface, replayData, indexOverlay{}, mainFlowOverlay{}, replayMarkers, intradayChart, replayIndicators, cursor, d.stock.Code, places)
			})
			if !a.settings.open && (hovering || d.replayCursor >= 0) && cursor >= 0 && cursor <= last && pb.W > chartLeft+chartRight && pb.H > 0 {
				anchorX := pb.X + chartLeft + replayData.xAt(cursor)*(pb.W-chartLeft-chartRight)
				anchorY := pb.Y + pb.H/2
				if hovering {
					anchorY = pointerY
				}
				replayCtx := chartWindowContext{total: len(replayData.points), latestClose: closeP}
				spec := buildStockPopupSpec("replay-plot-popup", d.stock, intradayChart, replayData, indexOverlay{}, mainFlowOverlay{}, replayMarkers, replayIndicators, cursor, replayCtx, places, t.Text, anchorX, anchorY, pb)
				chartHoverPopup(c, spec)
			}
			statusLabel(c, detail).FontFeatures("tnum").SingleLine()
		})
	}).Label("历史分时回放").Padding(spaceLG).Radius(dialogRadius).Background(c.Theme().Surface).Border(1, c.Theme().Border)
}
