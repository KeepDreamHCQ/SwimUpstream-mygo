package main

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/png"
	"log"
	"math"
	"math/big"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"
	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/gobold"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"
	"swimupstream/internal/market"
	"swimupstream/internal/portfolio"
)

const menuBarToolTip = "SwimUpstream 行情概览"

type statusBarMode string

const (
	statusBarModeIcon    statusBarMode = ""
	statusBarModePrice   statusBarMode = "price"
	statusBarModePercent statusBarMode = "percent"
)

type statusBarSettings struct {
	Mode   statusBarMode   `json:"mode,omitempty"`
	Stocks [2]market.Stock `json:"stocks,omitzero"`
}

func (s *statusBarSettings) UnmarshalJSON(data []byte) error {
	var raw struct {
		ShowPrices bool            `json:"show_prices"`
		Mode       statusBarMode   `json:"mode"`
		Stocks     [2]market.Stock `json:"stocks"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	if raw.Mode == "" && raw.ShowPrices {
		raw.Mode = statusBarModePrice
	}
	*s = statusBarSettings{Mode: raw.Mode, Stocks: raw.Stocks}
	return nil
}

func (s statusBarSettings) showsQuotes() bool {
	return s.Mode == statusBarModePrice || s.Mode == statusBarModePercent
}

type statusBarBadge struct {
	text  string
	dir   int8
	arrow bool
}

type statusBarRender struct {
	badgesMode bool
	dark       bool
	badges     [2]statusBarBadge
}

func (s statusBarSettings) validate() error {
	switch s.Mode {
	case statusBarModeIcon, statusBarModePrice, statusBarModePercent:
	default:
		return errors.New("状态栏显示方式无效，请重新选择")
	}
	first, second := s.Stocks[0].Code, s.Stocks[1].Code
	if s.showsQuotes() && first == "" && second == "" {
		return errors.New("请选择至少一只股票")
	}
	if first != "" && first == second {
		return errors.New("请选择两只不同的股票")
	}
	for _, stock := range s.Stocks {
		if stock.Code == "" {
			continue
		}
		parsed := market.SecurityByCode(stock.Code)
		if parsed.Code != stock.Code || parsed.Exchange != stock.Exchange ||
			market.IsHongKong(stock.Code) && !market.ValidCurrency(stock.Currency) ||
			!market.IsHongKong(stock.Code) && stock.Currency != "" {
			return errors.New("状态栏股票数据无效，请重新选择")
		}
	}
	return nil
}

func (s *statusBarSettings) activeStocks() []market.Stock {
	if !s.showsQuotes() {
		return nil
	}
	start, end := 0, len(s.Stocks)
	if s.Stocks[0].Code == "" {
		start++
	}
	if s.Stocks[1].Code == "" {
		end--
	}
	return s.Stocks[start:end]
}

func (a *app) setStatusBarSettings(settings statusBarSettings) {
	m := &a.menuBar
	if m.status == settings {
		return
	}
	m.status = settings
	for _, stock := range m.status.activeStocks() {
		instrument := stock.Instrument()
		m.mergeQuote(instrument, quoteResult{quote: a.knownQuote(instrument, nil)}, false)
	}
	a.refreshListQuotes(statusBarQuotes)
}

func (m *menuBar) statusContent() ([2]statusBarBadge, string) {
	var badges [2]statusBarBadge
	var tip strings.Builder
	tip.WriteString(menuBarToolTip)
	percentMode := m.status.Mode == statusBarModePercent
	for i, stock := range m.status.activeStocks() {
		instrument := stock.Instrument()
		result := m.quotes[instrument]
		latest := result.quote.Latest()
		badges[i] = statusBarBadge{text: "—"}
		tip.WriteString("\n" + (tradeSecurity{instrument, stock.Name}).label())
		if latest.Price > 0 {
			price := priceText(portfolio.Yuan(latest.Price))
			if !percentMode {
				badges[i].text = price
			}
			tip.WriteString(" · " + price)
			if prev := result.quote.PreviousClose; prev > 0 {
				dir := int8(cmp.Compare(latest.Price, prev))
				change := percentText(big.NewRat(latest.Price-prev, prev), true)
				badges[i].dir = dir
				if percentMode {
					badges[i].text = change
					badges[i].arrow = dir != 0 && change == "0.00%"
				} else {
					badges[i].arrow = dir != 0
				}
				tip.WriteString("（" + change + "）")
			}
			tip.WriteString(" · " + latest.At.In(market.Beijing).Format(time.DateTime))
		} else {
			tip.WriteString(" · 暂无报价")
		}
		if result.err != nil {
			tip.WriteString("\n" + result.err.Error())
		}
	}
	return badges, tip.String()
}

func (m *menuBar) updateStatusItem() {
	if m.tray == nil {
		return
	}
	badges, tip := m.statusContent()
	next := statusBarRender{badgesMode: badges[0].text != "", badges: badges}
	if next.badgesMode && (badges[0].dir == 0 || badges[1].text != "" && badges[1].dir == 0) {
		next.dark = m.tray.Dark()
	}
	if runtime.GOOS == "darwin" {
		if next != m.statusRender {
			icon, template := menuBarIcon, true
			if next.badgesMode {
				var err error
				icon, err = statusBarBadgeIcon(badges, next.dark)
				if err != nil {
					log.Printf("无法生成状态栏行情图标 · %v", err)
					return
				}
				template = false
			}
			if err := m.tray.SetIcon(icon, template); err != nil {
				log.Printf("无法更新状态栏行情 · %v", err)
				return
			}
			m.statusRender = next
		}
	} else if runtime.GOOS == "windows" && m.taskbar != nil {
		// Windows notification area only supports square icons, so show the live pill strip next to it on the taskbar.
		if next != m.statusRender || tip != m.statusTip {
			m.taskbar.update(next, tip)
			m.statusRender = next
		}
	}
	if tip != m.statusTip {
		m.tray.SetToolTip(tip)
		m.statusTip = tip
	}
}

var toolbarMenuBarBitmap = sync.OnceValue(func() *ui.Bitmap {
	src, err := png.Decode(bytes.NewReader(menuBarIcon))
	if err != nil {
		return nil
	}
	r := src.Bounds()
	dst := image.NewNRGBA(image.Rect(0, 0, r.Dx(), r.Dy()))
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			_, _, _, a := src.At(x, y).RGBA()
			dst.SetNRGBA(x-r.Min.X, y-r.Min.Y, color.NRGBA{R: 0xFF, G: 0xFF, B: 0xFF, A: uint8(a >> 8)})
		}
	}
	return ui.NewBitmap(dst)
})

func (a *app) toolbarStatusEntry(c *ui.Context) {
	t := c.Theme()
	badges, tip := a.menuBar.statusContent()
	badgesMode := badges[0].text != ""
	btn := ui.Row(c.Key("toolbar-status")).Role(ui.RoleButton).Label(toolbarStatusLabel).Tooltip(tip).
		Focusable().FocusRing(true).Cursor(ui.CursorPointer).AlignItems(ui.Center).Shrink(0)
	pressed, hovered := btn.Pressed(), btn.Hovered()
	if !badgesMode {
		bg := t.Surface
		if pressed {
			bg = t.SurfacePressed
		} else if hovered {
			bg = t.SurfaceHover
		}
		btn.Height(24).Padding(0, spaceSM).Gap(spaceXS).Radius(12).Background(bg).Border(1, t.Border).Children(func() {
			if icon := toolbarMenuBarBitmap(); icon != nil {
				ui.Box(c).Size(14, 14).Shrink(0).Draw(func(p *ui.Painter, r ui.Rect) {
					p.ImageRegion(icon, ui.Rect{}, r, ui.ImageOptions{Tint: t.Text})
				})
			}
			ui.Text(c, "概览").FontSize(metaSize).FontWeight(600).SingleLine().TextColor(t.Text)
		})
	} else {
		if pressed {
			btn.Background(t.SurfacePressed)
		} else if hovered {
			btn.Background(t.SurfaceHover)
		}
		white := ui.RGB(0xFF, 0xFF, 0xFF)
		btn.Height(24).Padding(2, 3).Gap(6).Radius(8).Children(func() {
			for _, badge := range badges {
				if badge.text == "" {
					continue
				}
				fill := statusBarFill(badge.dir, true)
				ui.Row(c).Height(20).Padding(0, 7).Gap(4).Radius(6).AlignItems(ui.Center).
					Background(ui.RGB(fill.R, fill.G, fill.B)).Children(func() {
					if badge.arrow && badge.dir != 0 {
						dir := badge.dir
						ui.Box(c).Size(7, 5).Shrink(0).Draw(func(p *ui.Painter, r ui.Rect) {
							var path ui.Path
							if dir > 0 {
								path.MoveTo(r.X+r.W/2, r.Y).LineTo(r.X+r.W, r.Y+r.H).LineTo(r.X, r.Y+r.H).Close()
							} else {
								path.MoveTo(r.X, r.Y).LineTo(r.X+r.W, r.Y).LineTo(r.X+r.W/2, r.Y+r.H).Close()
							}
							p.FillPath(&path, white)
						})
					}
					ui.Text(c, badge.text).FontSize(metaSize).Bold().SingleLine().
						FontFeatures("tnum").TextColor(white)
				})
			}
		})
	}
	if btn.Clicked() {
		a.toggleWindowMenuBar(btn.Bounds())
	}
}

var statusBarFont = sync.OnceValues(func() (*opentype.Font, error) {
	return opentype.Parse(gobold.TTF)
})

func statusBarFill(dir int8, dark bool) color.RGBA {
	switch {
	case dir > 0:
		return statusGainFill
	case dir < 0:
		return statusLossFill
	case dark:
		return statusDarkNeutralFill
	default:
		return statusLightNeutralFill
	}
}

type taskbarLayoutInput struct {
	taskbar    image.Rectangle
	tray       image.Rectangle
	monitor    image.Rectangle
	badgeSize  image.Point
	gap        int
	suppressed bool
}

func computeTaskbarStatusBounds(in taskbarLayoutInput) (image.Rectangle, bool) {
	if in.suppressed || in.badgeSize.X <= 0 || in.badgeSize.Y <= 0 {
		return image.Rectangle{}, false
	}
	bar := in.taskbar.Intersect(in.monitor)
	if bar.Empty() || bar.Dx() <= bar.Dy() || bar.Dy() < in.badgeSize.Y+4 {
		return image.Rectangle{}, false
	}
	tray := in.tray.Intersect(bar)
	if tray.Empty() {
		return image.Rectangle{}, false
	}
	gap := max(0, in.gap)
	var x int
	if tray.Min.X-bar.Min.X >= bar.Max.X-tray.Max.X {
		x = tray.Min.X - gap - in.badgeSize.X
		if x < bar.Min.X+gap {
			return image.Rectangle{}, false
		}
	} else {
		x = tray.Max.X + gap
		if x+in.badgeSize.X > bar.Max.X-gap {
			return image.Rectangle{}, false
		}
	}
	y := bar.Min.Y + (bar.Dy()-in.badgeSize.Y)/2
	return image.Rect(x, y, x+in.badgeSize.X, y+in.badgeSize.Y), true
}

func taskbarBadgeHeight(dpi int) int {
	if dpi <= 0 {
		dpi = 96
	}
	return max(20, int(math.Round(24.0*float64(dpi)/96.0)))
}

func taskbarBadgeBGRA(img *image.RGBA) []byte {
	if img == nil {
		return nil
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return nil
	}
	buf := make([]byte, w*h*4)
	colOpaque := make([]bool, w)
	minY, maxY := h, 0
	for ly := range h {
		y := b.Min.Y + ly
		for lx := range w {
			off := img.PixOffset(b.Min.X+lx, y)
			r, g, bl, a := img.Pix[off], img.Pix[off+1], img.Pix[off+2], img.Pix[off+3]
			if a != 0 {
				colOpaque[lx] = true
				if ly < minY {
					minY = ly
				}
				if ly+1 > maxY {
					maxY = ly + 1
				}
			}
			r = min(r, a)
			g = min(g, a)
			bl = min(bl, a)
			dstOff := (ly*w + lx) * 4
			buf[dstOff], buf[dstOff+1], buf[dstOff+2], buf[dstOff+3] = bl, g, r, a
		}
	}
	var spans [][2]int
	start := -1
	for lx, opaque := range colOpaque {
		if opaque && start < 0 {
			start = lx
		} else if !opaque && start >= 0 {
			spans = append(spans, [2]int{start, lx})
			start = -1
		}
	}
	if start >= 0 {
		spans = append(spans, [2]int{start, w})
	}
	if len(spans) == 2 && minY < maxY {
		// Bridge the tiny gap between two pills with alpha=1 so hover/click stays continuous across the pair.
		for ly := minY; ly < maxY; ly++ {
			for lx := spans[0][1]; lx < spans[1][0]; lx++ {
				dstOff := (ly*w + lx) * 4
				if buf[dstOff+3] == 0 {
					buf[dstOff], buf[dstOff+1], buf[dstOff+2], buf[dstOff+3] = 0, 0, 0, 1
				}
			}
		}
	}
	return buf
}

func statusBarBadgeIcon(badges [2]statusBarBadge, dark bool) ([]byte, error) {
	// MyGo renders tray icons at 18 pt, so draw horizontal pills at 2x for Retina.
	canvas, err := renderStatusBarBadges(badges, dark, 36)
	if err != nil {
		return nil, err
	}
	var data bytes.Buffer
	if err := png.Encode(&data, canvas); err != nil {
		return nil, err
	}
	return data.Bytes(), nil
}

func renderStatusBarBadges(badges [2]statusBarBadge, dark bool, height int) (*image.RGBA, error) {
	if height <= 0 {
		height = 36
	}
	scale := float64(height) / 36.0
	margin := max(1, int(math.Round(2*scale)))
	pillTop := margin
	pillBottom := max(pillTop+1, height-margin)
	pillRadius := max(3.0, 8.0*scale)
	pillPadX := max(4, int(math.Round(10*scale)))
	pillMinWidth := height
	pillGap := max(2, int(math.Round(6*scale)))
	triWidth := max(6, int(math.Round(12*scale)))
	triHeight := max(5, int(math.Round(9*scale)))
	triGap := max(2, int(math.Round(5*scale)))
	fontSize := 25.0 * scale

	count := 1
	if badges[1].text != "" {
		count = 2
	}
	typeface, err := statusBarFont()
	if err != nil {
		return nil, err
	}
	face, err := opentype.NewFace(typeface, &opentype.FaceOptions{Size: fontSize, DPI: 72, Hinting: font.HintingFull})
	if err != nil {
		return nil, err
	}
	defer face.Close()

	var (
		bounds       [2]fixed.Rectangle26_6
		contentWidth [2]int
		pillWidth    [2]int
	)
	width := 0
	for i, badge := range badges[:count] {
		b, _ := font.BoundString(face, badge.text)
		bounds[i] = b
		cw := (b.Max.X - b.Min.X).Ceil()
		if badge.arrow && badge.dir != 0 {
			cw += triWidth + triGap
		}
		contentWidth[i] = cw
		pw := max(pillMinWidth, cw+2*pillPadX)
		pillWidth[i] = pw
		if i > 0 {
			width += pillGap
		}
		width += pw
	}

	canvas := image.NewRGBA(image.Rect(0, 0, width, height))
	drawer := font.Drawer{Dst: canvas, Src: image.White, Face: face}
	x0 := 0
	for i, badge := range badges[:count] {
		pw := pillWidth[i]
		drawRoundedPill(canvas, x0, pillTop, x0+pw, pillBottom, pillRadius, statusBarFill(badge.dir, dark))
		contentX := x0 + (pw-contentWidth[i])/2
		textLeft := contentX
		if badge.arrow && badge.dir != 0 {
			drawDirectionTriangle(canvas, contentX, (height-triHeight)/2, triWidth, triHeight, badge.dir)
			textLeft += triWidth + triGap
		}
		b := bounds[i]
		drawer.Dot = fixed.Point26_6{
			X: fixed.I(textLeft) - b.Min.X,
			Y: (fixed.I(height) - b.Min.Y - b.Max.Y) / 2,
		}
		drawer.DrawString(badge.text)
		x0 += pw + pillGap
	}
	return canvas, nil
}

func drawRoundedPill(dst *image.RGBA, left, top, right, bottom int, radius float64, fill color.RGBA) {
	rCeil := int(math.Ceil(radius))
	r2 := radius * radius
	for py := top; py < bottom; py++ {
		inY := py >= top+rCeil && py < bottom-rCeil
		for px := left; px < right; px++ {
			if inY || px >= left+rCeil && px < right-rCeil {
				dst.SetRGBA(px, py, fill)
				continue
			}
			cx := float64(left) + radius
			if px >= right-rCeil {
				cx = float64(right) - radius
			}
			cy := float64(top) + radius
			if py >= bottom-rCeil {
				cy = float64(bottom) - radius
			}
			hits := 0
			for sy := range 4 {
				dy := float64(py) + (float64(sy)+0.5)/4 - cy
				for sx := range 4 {
					dx := float64(px) + (float64(sx)+0.5)/4 - cx
					if dx*dx+dy*dy <= r2 {
						hits++
					}
				}
			}
			if hits > 0 {
				dst.SetRGBA(px, py, color.RGBA{
					R: uint8((int(fill.R)*hits + 8) / 16),
					G: uint8((int(fill.G)*hits + 8) / 16),
					B: uint8((int(fill.B)*hits + 8) / 16),
					A: uint8((int(fill.A)*hits + 8) / 16),
				})
			}
		}
	}
}

func drawDirectionTriangle(dst *image.RGBA, left, top, width, height int, dir int8) {
	for py := top; py < top+height; py++ {
		for px := left; px < left+width; px++ {
			hits := 0
			for sy := range 4 {
				v := (float64(py-top) + (float64(sy)+0.5)/4) / float64(height)
				span := 0.5 * v
				if dir < 0 {
					span = 0.5 * (1 - v)
				}
				for sx := range 4 {
					u := (float64(px-left) + (float64(sx)+0.5)/4) / float64(width)
					if math.Abs(u-0.5) <= span {
						hits++
					}
				}
			}
			if hits > 0 {
				bg := dst.RGBAAt(px, py)
				inv := 16 - hits
				dst.SetRGBA(px, py, color.RGBA{
					R: uint8((255*hits + int(bg.R)*inv + 8) / 16),
					G: uint8((255*hits + int(bg.G)*inv + 8) / 16),
					B: uint8((255*hits + int(bg.B)*inv + 8) / 16),
					A: bg.A,
				})
			}
		}
	}
}
