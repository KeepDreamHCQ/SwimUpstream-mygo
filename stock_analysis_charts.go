package main

import (
	"fmt"
	"math"

	"github.com/egoist/mygo/ui"
)

type seriesStyle int

const (
	seriesLine seriesStyle = iota
	seriesBarSolid
	seriesBarSigned
)

type seriesPoint struct {
	Label      string
	Primary    *float64
	Secondary  *float64
	Detail     string
	PopupTitle string
	PopupRows  []chartPopupRow
}

type seriesPlotSpec struct {
	Key            string
	Label          string
	Height         float32
	Points         []seriesPoint
	PrimaryStyle   seriesStyle
	PrimaryColor   ui.Color
	PrimaryName    string
	PrimaryFmt     func(float64) string
	SecondaryStyle seriesStyle
	SecondaryColor ui.Color
	SecondaryName  string
	SecondaryFmt   func(float64) string
	HasSecondary   bool
	InverseY       bool
	GuideY         *float64
	GuideLabel     string
	GuideColor     ui.Color
}

func (a *app) seriesPlot(c *ui.Context, cursor *int, spec seriesPlotSpec) {
	if len(spec.Points) == 0 {
		return
	}
	t := c.Theme()
	surface := a.screenTheme().table
	height := spec.Height
	if height <= 0 {
		height = 176
	}
	const leftPad, rightPad, topPad, bottomPad = float32(54), float32(52), float32(12), float32(22)
	right := float32(14)
	if spec.HasSecondary {
		right = rightPad
	}

	plot := ui.Box(c).Key(spec.Key).FillWidth().Height(height).Clip().Focusable().
		Background(surface).Radius(cardRadius).Border(1, t.Border).
		Role(ui.RoleImage).Label(spec.Label)

	last := len(spec.Points) - 1
	selected := *cursor
	if selected < 0 || selected > last {
		selected = last
	}
	if plot.Shortcut(0, ui.KeyLeft) {
		*cursor = max(0, selected-1)
	}
	if plot.Shortcut(0, ui.KeyRight) {
		*cursor = min(last, selected+1)
	}
	if plot.Shortcut(0, ui.KeyEscape) {
		*cursor = -1
	}
	pb := plot.Bounds()
	active := *cursor
	hovering := false
	var pointerY float32
	if !a.hasAnyBlockingModal() {
		if px, py, over := plot.PointerPosition(); over {
			w := pb.W - leftPad - right
			if w > 0 {
				ratio := min(1, max(0, (px-leftPad)/w))
				active = min(last, max(0, int(math.Round(float64(ratio)*float64(last)))))
				hovering = true
				pointerY = pb.Y + py
			}
		}
	}
	idx := last
	if active >= 0 && active <= last {
		idx = active
	}
	cur := spec.Points[idx]
	detail := cur.Detail
	if detail == "" {
		detail = cur.Label
		if cur.Primary != nil && spec.PrimaryFmt != nil {
			detail += "  " + spec.PrimaryName + " " + spec.PrimaryFmt(*cur.Primary)
		}
		if spec.HasSecondary && cur.Secondary != nil && spec.SecondaryFmt != nil {
			detail += "  " + spec.SecondaryName + " " + spec.SecondaryFmt(*cur.Secondary)
		}
	}
	plot.Description(detail).Draw(func(p *ui.Painter, r ui.Rect) {
		box := ui.Rect{X: r.X + leftPad, Y: r.Y + topPad, W: r.W - leftPad - right, H: r.H - topPad - bottomPad}
		if box.W <= 8 || box.H <= 8 {
			return
		}
		n := len(spec.Points)
		xAt := func(i int) float32 {
			return box.X + seriesXRatio(i, n, spec)*box.W
		}
		pLow, pHigh := math.Inf(1), math.Inf(-1)
		for _, pt := range spec.Points {
			if pt.Primary != nil && !math.IsNaN(*pt.Primary) {
				pLow, pHigh = min(pLow, *pt.Primary), max(pHigh, *pt.Primary)
			}
		}
		if math.IsInf(pLow, 1) {
			pLow, pHigh = 0, 1
		}
		if spec.PrimaryStyle == seriesBarSigned || spec.PrimaryStyle == seriesBarSolid {
			pLow, pHigh = min(pLow, 0), max(pHigh, 0)
		}
		if spec.GuideY != nil && spec.InverseY {
			if pLow <= *spec.GuideY {
				pHigh = max(pHigh, *spec.GuideY)
			}
		}
		pad := max((pHigh-pLow)*0.08, 0.01)
		if spec.InverseY {
			pLow = max(1, math.Floor(pLow-pad))
			pHigh = math.Ceil(pHigh + pad)
		} else {
			if spec.PrimaryStyle == seriesBarSolid && pLow >= 0 {
				pLow = 0
				pHigh += pad
			} else {
				pLow -= pad
				pHigh += pad
			}
		}
		yPrimary := func(v float64) float32 {
			if pHigh == pLow {
				return box.Y + box.H/2
			}
			if spec.InverseY {
				return box.Y + float32((v-pLow)/(pHigh-pLow))*box.H
			}
			return box.Y + float32((pHigh-v)/(pHigh-pLow))*box.H
		}

		grid := t.Border.Alpha(0.65)
		for i := range 4 {
			frac := float64(i) / 3
			val := pHigh - (pHigh-pLow)*frac
			if spec.InverseY {
				val = pLow + (pHigh-pLow)*frac
			}
			yy := yPrimary(val)
			p.Line(box.X, yy, box.X+box.W, yy, 1, grid)
			if spec.PrimaryFmt != nil {
				p.Text(r.X+4, yy-6, spec.PrimaryFmt(val), 10, t.TextMuted)
			}
		}

		if spec.GuideY != nil && *spec.GuideY >= pLow && *spec.GuideY <= pHigh {
			gy := yPrimary(*spec.GuideY)
			gc := spec.GuideColor
			for x := box.X; x < box.X+box.W; x += 7 {
				p.Line(x, gy, min(x+4, box.X+box.W), gy, 1, gc.Alpha(0.8))
			}
			if spec.GuideLabel != "" {
				tw, _ := p.MeasureText(0, ui.Span{Text: spec.GuideLabel, Size: 10})
				p.Text(box.X+box.W-tw-4, max(box.Y, gy-12), spec.GuideLabel, 10, gc)
			}
		}

		barW := min(float32(18), max(float32(2), box.W/float32(max(1, n))*0.56))
		if spec.PrimaryStyle == seriesBarSigned || spec.PrimaryStyle == seriesBarSolid {
			zeroY := yPrimary(0)
			if pLow < 0 && pHigh > 0 {
				p.Line(box.X, zeroY, box.X+box.W, zeroY, 1, t.Border)
			}
			for i, pt := range spec.Points {
				if pt.Primary == nil {
					continue
				}
				v := *pt.Primary
				yy := yPrimary(v)
				col := spec.PrimaryColor
				if spec.PrimaryStyle == seriesBarSigned {
					if v >= 0 {
						col = gainColor
					} else {
						col = lossColor
					}
				}
				p.Fill(ui.Rect{X: xAt(i) - barW/2, Y: min(yy, zeroY), W: barW, H: max(1, absY(yy-zeroY))}, col.Alpha(0.85), 2)
			}
		} else {
			var path ui.Path
			started := false
			for i, pt := range spec.Points {
				if pt.Primary == nil {
					started = false
					continue
				}
				x, y := xAt(i), yPrimary(*pt.Primary)
				if started {
					path.LineTo(x, y)
				} else {
					path.MoveTo(x, y)
				}
				started = true
			}
			p.StrokePath(&path, 1.6, spec.PrimaryColor)
			if n <= 16 {
				for i, pt := range spec.Points {
					if pt.Primary != nil {
						x, y := xAt(i), yPrimary(*pt.Primary)
						p.Fill(ui.Rect{X: x - 2, Y: y - 2, W: 4, H: 4}, spec.PrimaryColor, 2)
					}
				}
			}
		}

		var ySec func(float64) float32
		if spec.HasSecondary {
			sLow, sHigh := math.Inf(1), math.Inf(-1)
			for _, pt := range spec.Points {
				if pt.Secondary != nil && !math.IsNaN(*pt.Secondary) {
					sLow, sHigh = min(sLow, *pt.Secondary), max(sHigh, *pt.Secondary)
				}
			}
			if !math.IsInf(sLow, 1) {
				if spec.SecondaryStyle == seriesBarSolid {
					sLow = min(sLow, 0)
				}
				sPad := max((sHigh-sLow)*0.08, 0.01)
				if spec.SecondaryStyle == seriesBarSolid && sLow >= 0 {
					sHigh += sPad
				} else {
					sLow -= sPad
					sHigh += sPad
				}
				ySec = chartScale(box, sLow, sHigh)
				if spec.SecondaryFmt != nil {
					for _, frac := range []float64{0, 0.5, 1} {
						val := sHigh - (sHigh-sLow)*frac
						yy := ySec(val)
						p.Text(box.X+box.W+4, yy-6, spec.SecondaryFmt(val), 10, t.TextMuted)
					}
				}
				if spec.SecondaryStyle == seriesBarSolid {
					zeroY := ySec(0)
					for i, pt := range spec.Points {
						if pt.Secondary == nil {
							continue
						}
						yy := ySec(*pt.Secondary)
						p.Fill(ui.Rect{X: xAt(i) - barW/2, Y: min(yy, zeroY), W: barW, H: max(1, absY(yy-zeroY))}, spec.SecondaryColor.Alpha(0.45), 2)
					}
				} else {
					var path ui.Path
					started := false
					for i, pt := range spec.Points {
						if pt.Secondary == nil {
							started = false
							continue
						}
						x, y := xAt(i), ySec(*pt.Secondary)
						if started {
							path.LineTo(x, y)
						} else {
							path.MoveTo(x, y)
						}
						started = true
					}
					p.StrokePath(&path, 1.4, spec.SecondaryColor)
				}
			}
		}

		// X-axis labels
		p.Line(box.X, box.Y+box.H, box.X+box.W, box.Y+box.H, 1, grid)
		count := min(6, n)
		count = min(count, max(1, int(box.W/76)))
		yLbl := box.Y + box.H + 4
		for i := range count {
			pi := i * (n - 1) / max(1, count-1)
			lbl := spec.Points[pi].Label
			tw, _ := p.MeasureText(0, ui.Span{Text: lbl, Size: 10})
			x := max(r.X+2, min(r.X+r.W-tw-2, xAt(pi)-tw/2))
			p.Text(x, yLbl, lbl, 10, t.TextMuted)
		}

		if active >= 0 && active < n {
			x := xAt(active)
			pt := spec.Points[active]
			ringFill := ui.Hex("#F5F5F5")
			drawChartDashedVLine(p, x, box.Y, box.Y+box.H, t.Focus.Alpha(0.75))
			if spec.PrimaryStyle == seriesLine && pt.Primary != nil && !math.IsNaN(*pt.Primary) {
				drawChartRingMarker(p, x, yPrimary(*pt.Primary), 3.3, spec.PrimaryColor, ringFill)
			}
			if spec.HasSecondary && spec.SecondaryStyle == seriesLine && ySec != nil && pt.Secondary != nil && !math.IsNaN(*pt.Secondary) {
				drawChartRingMarker(p, x, ySec(*pt.Secondary), 3.1, spec.SecondaryColor, ringFill)
			}
			drawChartAxisPill(p, pt.Label, x, box.Y+box.H+2, r.X+2, r.X+r.W-2, chartPopupBackground(t), t.Border.Alpha(0.85), t.Text)
		}
	})
	if !a.hasAnyBlockingModal() && (hovering || *cursor >= 0) && active >= 0 && active <= last && pb.W > leftPad+right && pb.H > 0 {
		anchorX := pb.X + leftPad + seriesXRatio(active, len(spec.Points), spec)*(pb.W-leftPad-right)
		anchorY := pb.Y + pb.H/2
		if hovering {
			anchorY = pointerY
		}
		chartHoverPopup(c, buildSeriesPopupSpec(spec, active, t.Text, anchorX, anchorY, pb))
	}
	ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Wrap().Gap(spaceSM).Children(func() {
		statusLabel(c, detail).FontFeatures("tnum").Wrap()
		ui.Row(c).AlignItems(ui.Center).Gap(spaceMD).Children(func() {
			if spec.PrimaryName != "" {
				col := spec.PrimaryColor
				if spec.PrimaryStyle == seriesBarSigned {
					col = gainColor
				}
				statusLabel(c, spec.PrimaryName).TextColor(col).SingleLine()
			}
			if spec.HasSecondary && spec.SecondaryName != "" {
				statusLabel(c, spec.SecondaryName).TextColor(spec.SecondaryColor).SingleLine()
			}
		})
	})
}

func seriesXRatio(i, n int, spec seriesPlotSpec) float32 {
	if n <= 1 {
		return 0.5
	}
	if spec.PrimaryStyle != seriesLine || (spec.HasSecondary && spec.SecondaryStyle != seriesLine) {
		return (float32(i) + 0.5) / float32(n)
	}
	return float32(i) / float32(n-1)
}

func buildSeriesPopupSpec(spec seriesPlotSpec, active int, neutral ui.Color, anchorX, anchorY float32, plotRect ui.Rect) chartPopupSpec {
	pt := spec.Points[active]
	title := pt.PopupTitle
	if title == "" {
		title = pt.Label
	}
	rows := pt.PopupRows
	if len(rows) == 0 {
		if pt.Primary != nil && spec.PrimaryFmt != nil {
			row := chartPopupRow{
				label:     spec.PrimaryName,
				value:     spec.PrimaryFmt(*pt.Primary),
				boldValue: true,
			}
			if spec.PrimaryStyle == seriesBarSigned {
				row.valueColor = signedChangeColor(*pt.Primary, neutral)
			} else {
				row.dotColor = spec.PrimaryColor
			}
			rows = append(rows, row)
		}
		if spec.HasSecondary && pt.Secondary != nil && spec.SecondaryFmt != nil {
			rows = append(rows, chartPopupRow{
				label:    spec.SecondaryName,
				value:    spec.SecondaryFmt(*pt.Secondary),
				dotColor: spec.SecondaryColor,
			})
		}
	}
	return chartPopupSpec{
		key:      spec.Key + "-popup",
		title:    title,
		groups:   [][]chartPopupRow{rows},
		anchorX:  anchorX,
		anchorY:  anchorY,
		plotRect: plotRect,
	}
}

func compactAxisMoney(v float64) string {
	abs := math.Abs(v)
	switch {
	case abs >= 1e8:
		return fmt.Sprintf("%.1f亿", v/1e8)
	case abs >= 1e4:
		return fmt.Sprintf("%.0f万", v/1e4)
	case v == 0:
		return "0"
	default:
		return fmt.Sprintf("%.0f", v)
	}
}
