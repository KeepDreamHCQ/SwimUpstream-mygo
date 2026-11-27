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
)

const chartLeft, chartRight, chartFooter = 55, 14, 22
const candleZoomStep = 1.25

func (a *app) chartView(c *ui.Context, d *stockDetail) {
	var data chartData
	var loading bool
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
			readFeedback(c, "分时", slot, func() { a.loadStockSection(d, true) })
		}
	} else if d.period == oneMinuteChart {
		data = d.oneMinute.value
		loading = d.oneMinute.busy()
		if !loading || len(data.points) != 0 {
			readFeedback(c, "1 分钟走势", d.oneMinute, func() { a.loadStockSection(d, true) })
		}
	} else if usesMinuteBars(d.period) {
		data = d.minutes.value[d.period]
		loading = d.minutes.busy()
		if !loading || len(data.points) != 0 {
			readFeedback(c, "走势", d.minutes, func() { a.loadStockSection(d, true) })
		}
	} else {
		slot := d.chartSlot()
		data = slot.value
		loading = slot.busy()
		if !loading || len(data.points) != 0 {
			readFeedback(c, "走势", *slot, func() { a.loadStockSection(d, true) })
		}
	}
	total := len(data.points)
	if d.period >= dayChart {
		start, end := d.candleZoom.bounds(total)
		data.points = data.points[start:end]
	}
	t := c.Theme()
	surface := a.screenTheme().table
	book := d.activeOrderBook()
	showOrderBook := d.period == intradayChart && book.Valid()
	winWidth, _ := c.Size()
	wideOrderBook := showOrderBook && !d.orderBookCollapsed && winWidth >= 780

	ui.Column(c).FillWidth().Gap(spaceXS).Padding(spaceSM, spaceMD).
		Background(surface).Border(1, t.Border).Radius(cardRadius).Children(func() {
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
			ui.Row(c).AlignItems(ui.Center).Gap(spaceXS).Children(func() {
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
					indicatorMenu(c, &d.indicators)
				}
			})
		})
		if len(data.points) == 0 {
			message := "暂无走势数据"
			if loading {
				message = "正在加载走势…"
			}
			ui.Column(c).FillWidth().Height(205).Children(func() { emptyPanel(c, message) })
		} else if wideOrderBook {
			ui.Row(c).FillWidth().Gap(spaceMD).AlignItems(ui.Start).Children(func() {
				ui.Column(c).Grow(1).MinWidth(0).Gap(spaceXS).Children(func() {
					a.stockPlot(c, d, data, surface, total)
					chartLegend(c, d.indicators, data)
				})
				a.orderBookView(c, d, book, 218)
			})
		} else {
			a.stockPlot(c, d, data, surface, total)
			chartLegend(c, d.indicators, data)
		}
	})
	if showOrderBook && !d.orderBookCollapsed && !wideOrderBook {
		a.orderBookView(c, d, book, 0)
	}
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
}

func indicatorMenu(c *ui.Context, indicators *chartIndicators) {
	ui.PopoverMenuButton(c, "指标", func(m *ui.Menu) {
		for i, period := range averages {
			checkedMenuItem(m, fmt.Sprintf("MA%d", period), &indicators.ma[i])
		}
		checkedMenuItem(m, "BOLL", &indicators.boll)
		m.Separator()
		checkedMenuItem(m, "成交量", &indicators.volume)
		checkedMenuItem(m, "MAVOL5", &indicators.volumeMA)
		checkedMenuItem(m, "MACD", &indicators.macd)
	}).MinHeight(fieldHeight).Radius(pillRadius)
}

func checkedMenuItem(m *ui.Menu, label string, flag *bool) {
	if m.Item(label).Checked(*flag).Chosen() {
		*flag = !*flag
	}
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

func chartLegend(c *ui.Context, indicators chartIndicators, data chartData) {
	ui.Row(c).FillWidth().Wrap().Gap(spaceMD).Children(func() {
		if data.line {
			legend := statusLabel(c, "价格").TextColor(chartPriceLine)
			legend.SingleLine()
			if data.points[len(data.points)-1].average > 0 {
				statusLabel(c, "均价").TextColor(chartMAColors[0])
			}
			if data.previousClose > 0 {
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

func (a *app) stockPlot(c *ui.Context, d *stockDetail, data chartData, surface ui.Color, total int) {
	_, height := c.Size()
	t := c.Theme()
	plot := ui.Box(c).Key("stock-plot").FillWidth().Height(max(222, height-464)).Clip().Focusable().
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
	if !data.line && d.candleZoom.canPan(total) {
		if dx, _, dragging := plot.Dragged(); dragging {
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
	cursor := d.cursor
	if px, _, over := plot.PointerPosition(); over {
		width := plot.Bounds().W - chartLeft - chartRight
		if width > 0 {
			cursor = nearestPoint(data, (px-chartLeft)/width)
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
			var prev float64
			if point.PreviousClose != nil && *point.PreviousClose > 0 {
				prev = *point.PreviousClose
			} else if i > 0 && data.points[i-1].bar.Close > 0 {
				prev = data.points[i-1].bar.Close
			}
			if prev > 0 {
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
	plot.Description(detail).Draw(func(p *ui.Painter, r ui.Rect) {
		drawStockPlot(p, r, t, surface, data, d.period, d.indicators, cursor, d.stock.Code, places)
	})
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

func drawStockPlot(p *ui.Painter, r ui.Rect, theme *ui.Theme, surface ui.Color, data chartData, period int, options chartIndicators, cursor int, code string, places int) {
	plot := ui.Rect{X: r.X + chartLeft, Y: r.Y + 8, W: r.W - chartLeft - chartRight, H: r.H - chartFooter - 8}
	if plot.W <= 0 || plot.H <= 0 {
		return
	}
	price, volume, macd := plot, ui.Rect{}, ui.Rect{}
	if options.volume && chartHasVolume(data) {
		volume = ui.Rect{X: plot.X, W: plot.W, H: plot.H * 0.19}
		price.H -= volume.H + 8
	}
	if options.macd && hasMACD(data) {
		macd = ui.Rect{X: plot.X, W: plot.W, H: plot.H * 0.19}
		price.H -= macd.H + 8
	}
	volume.Y = price.Y + price.H + 8
	macd.Y = plot.Y + plot.H - macd.H
	xAt := func(i int) float32 { return plot.X + data.xAt(i)*plot.W }
	width := min(16, plot.W/float32(len(data.points))*0.63)
	if data.line {
		width = min(8, max(1.3, width))
	}
	grid := theme.Border.Alpha(0.75)
	drawChartPrices(p, r.X, theme, grid, surface, price, data, options, width, xAt, places)
	if volume.H > 0 {
		drawChartVolume(p, r.X, theme, grid, volume, data, options, width, xAt)
	}
	if macd.H > 0 {
		drawChartMACD(p, r.X, theme, grid, macd, data, width, xAt)
	}
	p.Line(plot.X, plot.Y+plot.H, plot.X+plot.W, plot.Y+plot.H, 1, grid)
	chartTimeAxis(p, theme, r, plot, data, period, code)
	if cursor >= 0 && cursor < len(data.points) {
		x := xAt(cursor)
		p.Line(x, plot.Y, x, plot.Y+plot.H, 1, theme.Focus.Alpha(0.8))
	}
}

func chartScale(box ui.Rect, low, high float64) func(float64) float32 {
	if low == high {
		padding := max(0.01, math.Abs(low)*0.005)
		low, high = low-padding, high+padding
	}
	return func(value float64) float32 { return box.Y + float32((high-value)/(high-low))*box.H }
}

func drawChartPrices(p *ui.Painter, left float32, theme *ui.Theme, grid, surface ui.Color, box ui.Rect, data chartData, options chartIndicators, width float32, xAt func(int) float32, places int) {
	low, high := math.Inf(1), math.Inf(-1)
	add := func(value float64) {
		if !math.IsNaN(value) {
			low, high = min(low, value), max(high, value)
		}
	}
	for _, point := range data.points {
		if data.line {
			add(point.bar.Close)
			if point.average > 0 {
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
	if data.previousClose > 0 {
		add(data.previousClose)
	}
	padding := max((high-low)*0.04, 0.01)
	low, high = low-padding, high+padding
	yAt := chartScale(box, low, high)
	for i := range 5 {
		value := high - (high-low)*float64(i)/4
		yy := yAt(value)
		p.Line(box.X, yy, box.X+box.W, yy, 1, grid)
		p.Text(left+3, yy-6, fmt.Sprintf("%.*f", places, value), 10, theme.TextMuted)
	}
	if data.line {
		if data.previousClose > 0 {
			yy := yAt(data.previousClose)
			for x := box.X; x < box.X+box.W; x += 7 {
				p.Line(x, yy, min(x+4, box.X+box.W), yy, 1, theme.TextMuted.Alpha(0.6))
			}
		}
		chartLine(p, data.points, xAt, yAt, chartPriceLine, data.sessions > 1, func(v chartPoint) float64 { return v.bar.Close })
		chartLine(p, data.points, xAt, yAt, chartMAColors[0], false, func(v chartPoint) float64 {
			if v.average <= 0 {
				return math.NaN()
			}
			return v.average
		})
		return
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
	// Annotate visible window high/low extremes matching reference candlestick markers.
	if len(data.points) > 1 {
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
				y = max(box.Y, yAt(val)-13)
			} else {
				y = min(box.Y+box.H-12, yAt(val)+2)
			}
			p.Text(x, y, txt, 10, theme.Text)
		}
		drawExtreme(hiIdx, data.points[hiIdx].bar.High, true)
		drawExtreme(loIdx, data.points[loIdx].bar.Low, false)
	}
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

func drawChartVolume(p *ui.Painter, left float32, theme *ui.Theme, grid ui.Color, box ui.Rect, data chartData, options chartIndicators, width float32, xAt func(int) float32) {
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
}

func drawChartMACD(p *ui.Painter, left float32, theme *ui.Theme, grid ui.Color, box ui.Rect, data chartData, width float32, xAt func(int) float32) {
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
				row := ui.Row(c).FillWidth().Height(22).AlignItems(ui.Center).Justify(ui.SpaceBetween).
					Gap(spaceXS).Padding(0, spaceXS).Radius(4).Cursor(ui.CursorPointer).
					Tooltip(rowLabel + " " + priceText + " · 点击复制价格").
					Draw(func(p *ui.Painter, r ui.Rect) {
						if pct > 0 {
							bw := r.W * pct
							p.Fill(ui.Rect{X: r.X + r.W - bw, Y: r.Y + 2, W: bw, H: r.H - 4}, barColor.Alpha(0.18), 3)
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
			cursor := d.replayCursor
			if px, _, over := plot.PointerPosition(); over {
				width := plot.Bounds().W - chartLeft - chartRight
				if width > 0 {
					cursor = nearestPoint(replayData, (px-chartLeft)/width)
				}
			}
			idx := last
			if cursor >= 0 && cursor <= last {
				idx = cursor
			}
			curPt := replayData.points[idx].bar
			detail := fmt.Sprintf("%s  价格 %.*f  成交额 %s", curPt.At.In(market.Beijing).Format("15:04"), places, curPt.Close, compactQuote(&totalAmt, currency))
			plot.Description(detail).Draw(func(p *ui.Painter, r ui.Rect) {
				drawStockPlot(p, r, t, surface, replayData, intradayChart, chartIndicators{volume: true}, cursor, d.stock.Code, places)
			})
			statusLabel(c, detail).FontFeatures("tnum").SingleLine()
		})
	}).Label("历史分时回放").Padding(spaceLG).Radius(dialogRadius).Background(c.Theme().Surface).Border(1, c.Theme().Border)
}
