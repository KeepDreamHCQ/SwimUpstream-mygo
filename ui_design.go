package main

import (
	"image/color"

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

func (a *app) navigation(c *ui.Context) {
	t := c.Theme()
	ui.Row(c).FillWidth().Height(44).Justify(ui.Center).AlignItems(ui.Center).DragWindow().Children(func() {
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
