package main

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"swimupstream/internal/localfile"
	"swimupstream/internal/market"
	"swimupstream/internal/portfolio"
)

//go:embed resources/menu-bar-icon.png
var menuBarIcon []byte

type menuBarPreferences struct {
	HoldingsExpanded  bool `json:"holdings_expanded"`
	FavoritesExpanded bool `json:"favorites_expanded"`
}

type menuBar struct {
	tray            *mygo.Tray
	panel           *mygo.Window
	panelFromWindow bool
	preferences     menuBarPreferences
	preferenceError error
	favoriteError   error
	status          statusBarSettings
	statusRender    statusBarRender
	statusTip       string

	quotes     map[market.Instrument]quoteResult
	refreshing bool
}

func (a *app) menuBarPreferencesPath() (string, error) {
	path, err := a.settings.filePath()
	if err != nil {
		return "", err
	}
	return filepath.Join(filepath.Dir(path), "menu_bar.json"), nil
}

func (a *app) loadMenuBarPreferences() error {
	defaults := menuBarPreferences{HoldingsExpanded: true, FavoritesExpanded: true}
	a.menuBar.preferences = defaults
	path, err := a.menuBarPreferencesPath()
	if err != nil {
		return err
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, &defaults); err != nil {
		return err
	}
	a.menuBar.preferences = defaults
	return nil
}

func (a *app) saveMenuBarPreferences() error {
	path, err := a.menuBarPreferencesPath()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	data, err := json.Marshal(a.menuBar.preferences)
	if err != nil {
		return err
	}
	return localfile.Write(path, append(data, '\n'))
}

func (a *app) loadMenuBarState() {
	if err := a.loadMenuBarPreferences(); err != nil {
		a.menuBar.preferenceError = fmt.Errorf("无法读取列表展开状态 · %w", err)
	}
	file, err := a.settings.readFile()
	if err == nil {
		err = file.StatusBar.validate()
	}
	if err != nil {
		log.Printf("无法读取状态栏设置 · %v", err)
		return
	}
	a.menuBar.status = file.StatusBar
}

func (a *app) trayContextMenu() *mygo.Menu {
	return mygo.NewMenu([]*mygo.MenuItem{
		{Label: "打开主窗口", Click: func(*mygo.MenuItem, *mygo.Window) { a.showMainWindow() }},
		mygo.Separator(),
		{Label: "退出", Role: mygo.RoleQuit},
	})
}

func (a *app) installMenuBar() {
	if runtime.GOOS != "darwin" && runtime.GOOS != "windows" {
		return
	}
	a.loadMenuBarState()
	tray, err := mygo.NewTray(mygo.TrayOptions{
		ID: "swimupstream-overview", Icon: menuBarIcon, IconIsTemplate: true, ToolTip: menuBarToolTip,
	})
	if err != nil {
		log.Printf("无法创建菜单栏图标 · %v", err)
		return
	}
	m := &a.menuBar
	m.tray, m.statusTip = tray, menuBarToolTip
	m.updateStatusItem()
	tray.OnClick(func() { a.toggleMenuBar(tray) })
	if runtime.GOOS == "windows" {
		trayMenu := a.trayContextMenu()
		tray.OnRightClick(func() {
			if panel := m.panel; panel != nil {
				panel.Close()
			}
			tray.SetMenu(trayMenu)
			defer tray.SetMenu(nil)
			tray.PopUpMenu()
		})
	}
	tray.OnAppearanceChange(func() { m.updateStatusItem() })
	mygo.App.OnWillQuit(func(*mygo.QuitEvent) {
		tray.Destroy()
		m.tray = nil
	})

	quitting := false
	mygo.App.OnBeforeQuit(func(*mygo.QuitEvent) { quitting = true })
	mygo.App.OnQuitCanceled(func() { quitting = false })
	a.window.OnClose(func(event *mygo.CloseEvent) {
		if !quitting {
			event.PreventDefault()
			if panel := m.panel; panel != nil {
				panel.Close()
			}
			a.window.Hide()
		}
	})
	mygo.App.OnActivate(func(bool) {
		if !a.window.IsVisible() || a.window.IsMinimized() {
			a.showMainWindow()
		}
	})
}

func (a *app) showMainWindow() {
	if panel := a.menuBar.panel; panel != nil {
		panel.Close()
	}
	if a.window == nil {
		return
	}
	a.window.Invalidate()
	if a.window.IsMinimized() {
		a.window.Restore()
	}
	a.window.Show()
}

func (a *app) resetMainOverlays() {
	a.settings.open = false
	a.settings.stopRecognition()
	a.portfolio.editing = false
	a.portfolio.form.resetSearch("")
	a.portfolio.confirmDelete = false
	for _, b := range []*stockBrowser{&a.market.stockBrowser, &a.favorites, &a.portfolio.positions} {
		b.alerts.editingAlerts = false
		if b.detail != nil {
			b.detail.editingAlerts = false
		}
	}
}

func (a *app) openPortfolioFromMenuBar() {
	a.resetMainOverlays()
	a.tab = portfolioTab
	a.portfolio.showHistory = false
	a.portfolio.positions.closeStock()
	a.portfolio.positions.returned = false
	a.openPortfolio()
	a.showMainWindow()
}

func (a *app) openHoldingFromMenuBar(row portfolio.Row) *stockDetail {
	p := &a.portfolio
	a.resetMainOverlays()
	a.tab = portfolioTab
	p.showHistory = false
	order := p.sort
	if order.Column == "" {
		order = ui.SortOrder{Column: valueColumn, Descending: true}
	}
	p.positions.selected = slices.IndexFunc(p.positionRows(order), func(r portfolio.Row) bool {
		return r.Instrument == row.Instrument
	})
	p.positions.table.Selected = &p.positions.selected
	a.openStock(&p.positions, p.rowStock(row))
	a.showMainWindow()
	return p.positions.detail
}

func (a *app) openFavoriteFromMenuBar(stock market.Stock, index int) *stockDetail {
	a.resetMainOverlays()
	a.tab = favoritesTab
	a.favorites.selected = index
	a.favorites.table.Selected = &a.favorites.selected
	a.openStock(&a.favorites, stock)
	a.showMainWindow()
	return a.favorites.detail
}

func (a *app) openTradeFromMenuBar(instrument market.Instrument, name string) {
	p := &a.portfolio
	a.resetMainOverlays()
	a.tab = portfolioTab
	p.showHistory = false
	p.positions.closeStock()
	p.positions.returned = false
	if err := p.openLedger(); err != nil {
		p.ledgerError = err.Error()
		a.showMainWindow()
		return
	}
	p.revalue(time.Now())
	if p.ledgerError == "" {
		p.editTrade(portfolio.Trade{Instrument: instrument, Name: name, Side: portfolio.Buy})
		a.loadLocalStocks()
	}
	a.showMainWindow()
}

func (a *app) openHoldingAlertFromMenuBar(row portfolio.Row) {
	a.openPriceEditor(a.openHoldingFromMenuBar(row))
	if a.window != nil {
		a.window.Invalidate()
	}
}

func (a *app) openFavoriteAlertFromMenuBar(stock market.Stock, index int) {
	a.openPriceEditor(a.openFavoriteFromMenuBar(stock, index))
	if a.window != nil {
		a.window.Invalidate()
	}
}

func (a *app) removeFavoriteFromMenuBar(stock market.Stock) {
	a.menuBar.favoriteError = a.removeFavorite(stock)
	if a.menuBar.favoriteError == nil {
		a.favorites.actionError = nil
	}
}

func (a *app) menuBarFlyoutOptions(tray *mygo.Tray) mygo.FlyoutOptions {
	// Non-popover flyout uses Tray.Bounds() (clicked display copy) instead of NSPopover anchoring to NSStatusItem's single window.
	return mygo.FlyoutOptions{
		Tray: tray, Placement: mygo.PlacementBottom, Gap: spaceXS, Focusable: true,
		Shadow: true, CornerRadius: cardRadius,
		Width: menuBarWidth, Height: menuBarMaxHeight, FitContent: true,
		MinWidth: menuBarWidth, MaxWidth: menuBarWidth, MaxHeight: menuBarMaxHeight,
		Content: ui.View(a.menuBarView),
	}
}

func (a *app) menuBarWindowFlyoutOptions(anchor mygo.Rectangle) mygo.FlyoutOptions {
	opts := a.menuBarFlyoutOptions(nil)
	opts.Parent, opts.Anchor, opts.Placement = a.window, anchor, mygo.PlacementBottomStart
	return opts
}

func (a *app) toggleMenuBar(tray *mygo.Tray) {
	a.toggleMenuBarPanel(a.menuBarFlyoutOptions(tray), false)
}

func (a *app) toggleWindowMenuBar(anchor ui.Rect) {
	if a.window == nil {
		return
	}
	rect := mygo.Rectangle{X: int(anchor.X), Y: int(anchor.Y), Width: int(anchor.W), Height: int(anchor.H)}
	a.toggleMenuBarPanel(a.menuBarWindowFlyoutOptions(rect), true)
}

func (a *app) toggleMenuBarPanel(opts mygo.FlyoutOptions, fromWindow bool) {
	m := &a.menuBar
	if panel := m.panel; panel != nil {
		panel.Close()
		return
	}
	a.refreshFavoritesAndPortfolio()
	m.panelFromWindow = fromWindow
	panel := mygo.NewFlyout(opts)
	m.panel = panel
	panel.OnClosed(func() {
		if m.panel == panel {
			m.panel = nil
			m.panelFromWindow = false
		}
	})
}

func (m *menuBar) invalidate() {
	if m.panel != nil {
		m.panel.Invalidate()
	}
}

func (a *app) refreshFavoritesAndPortfolio() {
	a.menuBar.favoriteError = nil
	a.openWatch()
	a.refreshListQuotes(holdingQuotes | favoriteQuotes | statusBarQuotes)
}

func (a *app) refreshFavoriteQuotes() {
	a.refreshListQuotes(favoriteQuotes)
}
