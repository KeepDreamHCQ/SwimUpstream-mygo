package main

import (
	"image/color"
	"runtime"

	"github.com/egoist/mygo/ui"
)

const (
	windowWidth, windowHeight       = 1040, 700
	minWindowWidth, minWindowHeight = 600, 360

	spaceXS = 4
	spaceSM = 8
	spaceMD = 12
	spaceLG = 16
	spaceXL = 24

	controlHeight = 36
	fieldHeight   = 32
	cardRadius    = 12
	pillRadius    = controlHeight / 2
	dialogRadius  = 24
	metaSize      = 12
	titleSize     = 22
	metricSize    = 26

	marketBase    = "#1D2031"
	portfolioBase = "#31281C"
)

type screenTheme struct {
	controls *ui.Theme
	top      ui.Color
	table    ui.Color
}

var (
	marketTheme            = makeScreenTheme("#222B48", marketBase, "#282E46", "#242838", "#A9C7F2")
	portfolioTheme         = makeScreenTheme("#433414", portfolioBase, "#42361E", "#342C20", "#E3BD88")
	gainColor              = ui.Hex("#FF706A")
	lossColor              = ui.Hex("#52C581")
	statusGainFill         = color.RGBA{R: 0xD9, G: 0x38, B: 0x3A, A: 0xFF}
	statusLossFill         = color.RGBA{R: 0x18, G: 0x82, B: 0x50, A: 0xFF}
	statusDarkNeutralFill  = color.RGBA{R: 0x3E, G: 0x43, B: 0x52, A: 0xFF}
	statusLightNeutralFill = color.RGBA{R: 0x52, G: 0x58, B: 0x66, A: 0xFF}
	chartMAColors          = [...]ui.Color{ui.Hex("#FFB45C"), ui.Hex("#C8A4FF"), ui.Hex("#72A9FF"), ui.Hex("#D5DFF5")}
	chartPriceLine         = ui.Hex("#A9C7F2")
	chartBandColor         = ui.Hex("#88D8D1")
	chartIndexLine         = ui.Hex("#F29BC0")
	chartTradeBuyFill      = ui.RGB(statusGainFill.R, statusGainFill.G, statusGainFill.B)
	chartTradeSellFill     = ui.RGB(statusLossFill.R, statusLossFill.G, statusLossFill.B)
)

func (a *app) screenTheme() screenTheme {
	if a.tab == portfolioTab {
		return portfolioTheme
	}
	return marketTheme
}

func makeScreenTheme(top, base, surface, table, focus string) screenTheme {
	t := ui.DarkTheme()
	t.Background, t.Surface = ui.Hex(base), ui.Hex(surface)
	t.Text, t.TextMuted = ui.Hex("#F5F5F5"), ui.Hex("#C2C0C5")
	t.SurfaceHover = t.Surface.Mix(t.Text, 0.08)
	t.SurfacePressed = t.Surface.Mix(t.Text, 0.14)
	t.Border = t.Surface.Mix(t.Text, 0.15)
	t.Accent, t.AccentText = ui.Hex("#FFFFFF"), ui.Hex("#17191F")
	t.AccentHover, t.AccentPressed = ui.Hex("#F0F1F4"), ui.Hex("#DFE2E9")
	t.InactiveAccent = t.Accent
	t.Focus = ui.Hex(focus)
	t.Selection = t.Focus.Alpha(0.32)
	t.Danger, t.Warning = ui.Hex("#FFACA6"), ui.Hex("#F1C48A")
	t.Radius, t.FontSize = spaceSM, 13
	return screenTheme{controls: t, top: ui.Hex(top), table: ui.Hex(table)}
}

const toolbarStatusLabel = "行情概览"

func windowTitleBarHeight(bar ui.TitleBar) float32 {
	if bar.Right > 0 {
		return max(float32(28), max(bar.Bottom, bar.Height))
	}
	return 0
}

func (a *app) navigation(c *ui.Context) {
	t := c.Theme()
	bar := c.TitleBar()
	titleBarH := windowTitleBarHeight(bar)
	ui.Column(c).FillWidth().Shrink(0).DragWindow().Children(func() {
		if titleBarH > 0 {
			ui.Row(c).FillWidth().Height(titleBarH).Padding(0, bar.Right+spaceSM, 0, spaceXL).
				AlignItems(ui.Center).Clip().DragWindow().Children(func() {
				a.toolbarStatusEntry(c)
			})
		}
		topPad := float32(spaceLG)
		if titleBarH > 0 {
			topPad = spaceXS
		}
		ui.Column(c).FillWidth().Shrink(0).Padding(topPad, spaceXL, 0, spaceXL).DragWindow().Children(func() {
			ui.Row(c).FillWidth().Height(44).Justify(ui.Center).AlignItems(ui.Center).Children(func() {
				if titleBarH == 0 && bar.Left == 0 && runtime.GOOS == "windows" {
					w, _ := c.Size()
					maxW := max(float32(72), (w-2*spaceXL-248)/2)
					ui.Row(c).Absolute().Top(spaceXS).Left(0).Height(controlHeight).MaxWidth(maxW).
						AlignItems(ui.Center).Clip().Children(func() {
						a.toolbarStatusEntry(c)
					})
				}
				labels := [...]string{"行情", "自选", "持仓"}
				tabs := ui.TabsBase(c, &a.tab, len(labels))
				tabs.List.Label("主导航").Padding(spaceXS).AlignItems(ui.Center).
					Background(t.Surface).Radius(22).Border(1, t.Border).Children(func() {
					for i, label := range labels {
						tab := tabs.Tab(i).Size(74, controlHeight).Radius(pillRadius).
							AlignItems(ui.Center).Justify(ui.Center).Label(label)
						color := t.TextMuted
						if i == a.tab {
							tab.Background(t.Accent)
							color = t.AccentText
						} else if tab.Hovered() {
							tab.Background(t.SurfaceHover)
							color = t.Text
						}
						tab.Children(func() { ui.Text(c, label).FontWeight(600).TextColor(color) })
					}
				})
				if tabs.List.Changed() {
					switch a.tab {
					case favoritesTab:
						a.openFavorites()
					case portfolioTab:
						a.openPortfolio()
					}
				}
				if secondaryAction(c, "设置").Absolute().Top(spaceXS).Right(0).Clicked() {
					a.openSettings()
				}
			})
		})
	})
}

func primaryAction(c *ui.Context, label string) ui.Element {
	return ui.PrimaryButton(c, label).MinHeight(controlHeight).Radius(pillRadius).FontWeight(600)
}

func secondaryAction(c *ui.Context, label string) ui.Element {
	return ui.Button(c, label).MinHeight(controlHeight).Radius(pillRadius)
}

func pageTitle(c *ui.Context, title string) ui.Element {
	return ui.Text(c, title).FontSize(titleSize).Bold().Role(ui.RoleHeading)
}

func statusLabel(c *ui.Context, text string) ui.Element {
	return ui.Text(c, text).FontSize(metaSize).TextColor(c.Theme().TextMuted).Role(ui.RoleStatus)
}

func errorLabel(c *ui.Context, text string) ui.Element {
	return ui.Text(c, text).TextColor(c.Theme().Danger).Role(ui.RoleAlert).Wrap()
}

func emptyPanel(c *ui.Context, label string) {
	t := c.Theme()
	ui.Column(c).FillWidth().Grow(1).MinHeight(0).AlignItems(ui.Center).Justify(ui.Center).
		Radius(cardRadius).Background(t.Surface).Border(1, t.Border).Children(func() {
		ui.Text(c, label).FontWeight(600).TextColor(t.TextMuted).Role(ui.RoleStatus)
	})
}

func dataTable(c *ui.Context, theme screenTheme, label string, state *ui.ListState, columns []ui.TableColumn, count int, cell func(int, int)) ui.Element {
	return ui.Table(c, state, columns, count, cell).
		FillWidth().Grow(1).MinHeight(0).Label(label).Background(theme.table).
		Radius(cardRadius).Border(1, c.Theme().Border)
}

func sectionCard(c *ui.Context, body func()) {
	t := c.Theme()
	ui.Column(c).FillWidth().Gap(spaceSM).Padding(spaceMD).Radius(cardRadius).
		Background(t.Surface).Border(1, t.Border).Children(body)
}

func cardHeader(c *ui.Context, title, extra string) {
	ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Wrap().Gap(spaceSM).Children(func() {
		ui.Text(c, title).FontWeight(600)
		if extra != "" {
			statusLabel(c, extra).SingleLine()
		}
	})
}

func badgePill(c *ui.Context, text string, fg, bg ui.Color) ui.Element {
	return ui.Row(c).AlignItems(ui.Center).Padding(2, spaceSM).Radius(pillRadius).Background(bg).Children(func() {
		ui.Text(c, text).FontSize(metaSize).FontWeight(600).TextColor(fg).SingleLine()
	})
}

func meterBar(c *ui.Context, ratio float32, fill ui.Color) {
	ratio = min(1, max(0, ratio))
	track := c.Theme().Border.Alpha(0.55)
	ui.Box(c).FillWidth().Height(6).Draw(func(p *ui.Painter, r ui.Rect) {
		p.Fill(r, track, 3)
		if ratio > 0 {
			w := max(float32(2), r.W*ratio)
			p.Fill(ui.Rect{X: r.X, Y: r.Y, W: min(r.W, w), H: r.H}, fill, 3)
		}
	})
}

func splitBar(c *ui.Context, leftRatio float32, leftColor, rightColor ui.Color) {
	leftRatio = min(1, max(0, leftRatio))
	ui.Box(c).FillWidth().Height(6).Draw(func(p *ui.Painter, r ui.Rect) {
		lw := r.W * leftRatio
		if lw > 0 {
			p.Fill(ui.Rect{X: r.X, Y: r.Y, W: lw, H: r.H}, leftColor, 3)
		}
		if rw := r.W - lw; rw > 0 {
			p.Fill(ui.Rect{X: r.X + lw, Y: r.Y, W: rw, H: r.H}, rightColor, 3)
		}
	})
}

func rangePositionBar(c *ui.Context, companyRatio, avgRatio float32) {
	t := c.Theme()
	companyRatio = min(1, max(0, companyRatio))
	avgRatio = min(1, max(0, avgRatio))
	ui.Box(c).FillWidth().Height(10).Draw(func(p *ui.Painter, r ui.Rect) {
		track := ui.Rect{X: r.X, Y: r.Y + 3, W: r.W, H: 4}
		p.Fill(track, t.Border.Alpha(0.55), 2)
		if companyRatio > 0 {
			p.Fill(ui.Rect{X: r.X, Y: r.Y + 3, W: max(float32(3), r.W*companyRatio), H: 4}, chartPriceLine, 2)
		}
		avgX := r.X + r.W*avgRatio
		p.Fill(ui.Rect{X: max(r.X, min(r.X+r.W-2, avgX-1)), Y: r.Y, W: 2, H: r.H}, t.TextMuted, 1)
	})
}

const (
	chartPopupSingleW  float32 = 208
	chartPopupTwoColW  float32 = 368
	chartPopupGapX     float32 = 18
	chartPopupMargin   float32 = 8
	chartPopupPadV     float32 = 7
	chartPopupPadH     float32 = 10
	chartPopupHeaderH  float32 = 18
	chartPopupRowH     float32 = 16
	chartPopupRowGap   float32 = 1
	chartPopupDividerH float32 = 5
)

type chartPopupRow struct {
	label      string
	value      string
	valueColor ui.Color
	dotColor   ui.Color
	boldValue  bool
}

type chartPopupSpec struct {
	key      string
	title    string
	subtitle string
	groups   [][]chartPopupRow
	anchorX  float32
	anchorY  float32
	plotRect ui.Rect
}

type chartPopupLayout struct {
	x, y       float32
	w, h       float32
	twoColumns bool
	splitIndex int
}

func chartPopupBackground(t *ui.Theme) ui.Color {
	return t.Background.Mix(ui.Hex("#0B0D14"), 0.42).Alpha(0.93)
}

func compactPopupGroups(groups [][]chartPopupRow) [][]chartPopupRow {
	out := make([][]chartPopupRow, 0, len(groups))
	for _, g := range groups {
		if len(g) > 0 {
			out = append(out, g)
		}
	}
	return out
}

func popupGroupsHeight(groups [][]chartPopupRow) float32 {
	if len(groups) == 0 {
		return 0
	}
	items := 0
	var h float32
	for i, g := range groups {
		if i > 0 {
			h += chartPopupDividerH
			items++
		}
		h += float32(len(g)) * chartPopupRowH
		items += len(g)
	}
	if items > 1 {
		h += float32(items-1) * chartPopupRowGap
	}
	return h
}

func splitPopupGroups(groups [][]chartPopupRow) (split int, colH float32) {
	bestSplit := 1
	bestH := float32(1e9)
	for i := 1; i < len(groups); i++ {
		h := max(popupGroupsHeight(groups[:i]), popupGroupsHeight(groups[i:]))
		if h < bestH {
			bestH = h
			bestSplit = i
		}
	}
	return bestSplit, bestH
}

func placeChartPopup(spec chartPopupSpec, winW, winH float32) chartPopupLayout {
	groups := compactPopupGroups(spec.groups)
	headerH := float32(0)
	if spec.title != "" || spec.subtitle != "" {
		headerH = chartPopupHeaderH + spaceXS
	}
	singleH := chartPopupPadV*2 + headerH + popupGroupsHeight(groups) + 6
	layout := chartPopupLayout{w: chartPopupSingleW, h: singleH}

	maxAvailH := max(float32(120), winH-chartPopupMargin*2)
	if len(groups) >= 2 && singleH > maxAvailH && winW >= chartPopupTwoColW+chartPopupMargin*2 {
		split, colH := splitPopupGroups(groups)
		twoH := chartPopupPadV*2 + headerH + colH + 6
		if twoH < singleH {
			layout.twoColumns = true
			layout.splitIndex = split
			layout.w = chartPopupTwoColW
			layout.h = twoH
		}
	}

	// Prefer placing to the right of the crosshair; flip left when approaching right edge.
	rightLimit := min(winW-chartPopupMargin, spec.plotRect.X+spec.plotRect.W-4)
	leftLimit := max(chartPopupMargin, spec.plotRect.X+4)
	rightX := spec.anchorX + chartPopupGapX
	leftX := spec.anchorX - layout.w - chartPopupGapX
	switch {
	case rightX+layout.w <= rightLimit:
		layout.x = rightX
	case leftX >= leftLimit:
		layout.x = leftX
	case winW-spec.anchorX >= spec.anchorX:
		layout.x = rightX
	default:
		layout.x = leftX
	}
	layout.x = max(chartPopupMargin, min(max(chartPopupMargin, winW-layout.w-chartPopupMargin), layout.x))

	// Follow pointer Y for compact popups; for taller popups align bottom above X-axis so axis pills and controls stay unobstructed.
	if layout.h <= spec.plotRect.H-8 {
		minY := spec.plotRect.Y + 4
		maxY := max(minY, spec.plotRect.Y+spec.plotRect.H-layout.h-4)
		layout.y = max(minY, min(maxY, spec.anchorY-layout.h/2))
	} else {
		aboveAxis := spec.plotRect.Y + spec.plotRect.H - chartFooter - layout.h - 2
		layout.y = aboveAxis
	}
	layout.y = max(chartPopupMargin, min(max(chartPopupMargin, winH-layout.h-chartPopupMargin), layout.y))
	return layout
}

func chartHoverPopup(c *ui.Context, spec chartPopupSpec) {
	groups := compactPopupGroups(spec.groups)
	if len(groups) == 0 || spec.plotRect.W <= 0 || spec.plotRect.H <= 0 {
		return
	}
	winW, winH := c.Size()
	if winW <= 0 || winH <= 0 {
		return
	}
	spec.groups = groups
	layout := placeChartPopup(spec, winW, winH)
	t := c.Theme()
	bg := chartPopupBackground(t)
	dividerColor := t.Text.Alpha(0.14)

	renderGroups := func(gs [][]chartPopupRow) {
		for gi, group := range gs {
			if gi > 0 {
				ui.Box(c).FillWidth().Height(1).Margin(2, 0).Background(dividerColor)
			}
			for _, row := range group {
				valColor := row.valueColor
				if valColor.A == 0 {
					valColor = t.Text
				}
				dot := row.dotColor
				ui.Row(c).FillWidth().MinHeight(chartPopupRowH).AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(spaceSM).Children(func() {
					ui.Row(c).AlignItems(ui.Center).Gap(5).Shrink(0).Children(func() {
						if dot.A > 0 {
							ui.Box(c).Size(6, 6).Shrink(0).Draw(func(p *ui.Painter, r ui.Rect) {
								p.Fill(r, dot, 3)
							})
						}
						ui.Text(c, row.label).FontSize(metaSize).TextColor(t.TextMuted).SingleLine()
					})
					val := ui.Text(c, row.value).FontSize(metaSize).FontFeatures("tnum").TextColor(valColor).SingleLine().Ellipsis("…")
					if row.boldValue {
						val.FontWeight(600)
					}
				})
			}
		}
	}

	ui.Overlay(c, func() {
		key := spec.key
		if layout.twoColumns {
			key += "-2c"
		}
		card := ui.Column(c).Key(key).Absolute().Width(layout.w).
			Padding(chartPopupPadV, chartPopupPadH).Gap(spaceXS).
			Radius(cardRadius).Background(bg).Border(1, t.Border.Alpha(0.85)).
			Shadow(0, 6, 18, 0, ui.RGBA(0, 0, 0, 0.36)).IgnoreInput(true)

		// Refine vertical clamp using measured height when user font scaling expands rows.
		y := layout.y
		if b := card.Bounds(); b.H > layout.h && b.H <= layout.h*1.6 {
			y = max(chartPopupMargin, min(max(chartPopupMargin, winH-b.H-chartPopupMargin), y))
		}
		card.Left(layout.x).Top(y).Children(func() {
			if spec.title != "" || spec.subtitle != "" {
				ui.Row(c).FillWidth().MinHeight(chartPopupHeaderH).AlignItems(ui.Center).Gap(spaceXS + 2).Children(func() {
					if spec.title != "" {
						ui.Text(c, spec.title).FontSize(metaSize).Bold().FontFeatures("tnum").TextColor(t.Text).SingleLine().Ellipsis("…")
					}
					if spec.subtitle != "" {
						ui.Text(c, spec.subtitle).FontSize(metaSize).TextColor(t.TextMuted).SingleLine()
					}
				})
			}
			if layout.twoColumns {
				ui.Row(c).FillWidth().AlignItems(ui.Stretch).Gap(spaceMD).Children(func() {
					ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(chartPopupRowGap).Children(func() {
						renderGroups(groups[:layout.splitIndex])
					})
					ui.Box(c).Width(1).FillHeight().Background(dividerColor)
					ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(chartPopupRowGap).Children(func() {
						renderGroups(groups[layout.splitIndex:])
					})
				})
			} else {
				ui.Column(c).FillWidth().Gap(chartPopupRowGap).Children(func() {
					renderGroups(groups)
				})
			}
		})
	})
}

func drawChartDashedVLine(p *ui.Painter, x, y0, y1 float32, color ui.Color) {
	for y := y0; y < y1; y += 7 {
		p.Line(x, y, x, min(y+4, y1), 1, color)
	}
}

func drawChartDashedHLine(p *ui.Painter, x0, x1, y float32, color ui.Color) {
	for x := x0; x < x1; x += 7 {
		p.Line(x, y, min(x+4, x1), y, 1, color)
	}
}

func drawChartRingMarker(p *ui.Painter, x, y, radius float32, strokeColor, fillColor ui.Color) {
	rect := ui.Rect{X: x - radius, Y: y - radius, W: radius * 2, H: radius * 2}
	p.Fill(rect, fillColor, radius)
	p.Stroke(rect, strokeColor, radius, 1.8)
}

func drawChartAxisPill(p *ui.Painter, text string, centerX, y, minX, maxX float32, bg, border, fg ui.Color) {
	if text == "" {
		return
	}
	tw, th := p.MeasureText(0, ui.Span{Text: text, Size: 10})
	if th <= 0 {
		th = 12
	}
	padX, padY := float32(6), float32(2)
	w, h := tw+padX*2, th+padY*2
	x := max(minX, min(max(minX, maxX-w), centerX-w/2))
	pill := ui.Rect{X: x, Y: y, W: w, H: h}
	p.Fill(pill, bg, 4)
	p.Stroke(pill, border, 4, 1)
	p.Text(x+padX, y+padY, text, 10, fg)
}
