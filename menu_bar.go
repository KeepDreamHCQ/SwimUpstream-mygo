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

	"adata/internal/localfile"
	"adata/internal/market"
	"adata/internal/portfolio"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

//go:embed resources/menu-bar-icon.png
var menuBarIcon []byte

type menuBarPreferences struct {
	HoldingsExpanded  bool `json:"holdings_expanded"`
	FavoritesExpanded bool `json:"favorites_expanded"`
}

type menuBar struct {
	panel           *mygo.Window
	preferences     menuBarPreferences
	preferenceError error

	quotes       map[market.Instrument]quoteResult
	refreshing   bool
	refreshAgain bool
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

func (a *app) installMenuBar() {
	if runtime.GOOS != "darwin" {
		return
	}
	tray, err := mygo.NewTray(mygo.TrayOptions{
		ID: "adata-overview", Icon: menuBarIcon, IconIsTemplate: true, ToolTip: "aData 行情概览",
	})
	if err != nil {
		log.Printf("无法创建菜单栏图标 · %v", err)
		return
	}
	if err := a.loadMenuBarPreferences(); err != nil {
		a.menuBar.preferenceError = fmt.Errorf("无法读取列表展开状态 · %w", err)
	}
	tray.OnClick(func() { a.toggleMenuBar(tray) })
	mygo.App.OnWillQuit(func(*mygo.QuitEvent) { tray.Destroy() })

	quitting := false
	mygo.App.OnBeforeQuit(func(*mygo.QuitEvent) { quitting = true })
	mygo.App.OnQuitCanceled(func() { quitting = false })
	a.window.OnClose(func(event *mygo.CloseEvent) {
		if !quitting {
			event.PreventDefault()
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
	a.portfolio.confirmDelete = false
	for _, d := range []*stockDetail{a.market.detail, a.favorites.detail, a.portfolio.positions.detail} {
		if d != nil {
			d.editingAlerts = false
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
	a.openStock(&p.positions, p.rowStock(row), nil)
	a.showMainWindow()
	return p.positions.detail
}

func (a *app) openFavoriteFromMenuBar(stock market.Stock, index int) *stockDetail {
	a.resetMainOverlays()
	a.tab = favoritesTab
	a.favorites.selected = index
	a.favorites.table.Selected = &a.favorites.selected
	a.openStock(&a.favorites, stock, nil)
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
		a.withCatalog(nil)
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

func (a *app) toggleMenuBar(tray *mygo.Tray) {
	m := &a.menuBar
	if panel := m.panel; panel != nil {
		panel.Close()
		return
	}
	a.refreshFavoritesAndPortfolio()
	panel := mygo.NewFlyout(a.menuBarFlyoutOptions(tray))
	m.panel = panel
	panel.OnClosed(func() {
		if m.panel == panel {
			m.panel = nil
		}
	})
}

func (m *menuBar) invalidate() {
	if m.panel != nil {
		m.panel.Invalidate()
	}
}

func (a *app) refreshFavoritesAndPortfolio() {
	a.openWatch()
	a.refreshPortfolio()
	a.refreshFavoriteQuotes()
	a.window.Invalidate()
}

func (a *app) refreshFavoriteQuotes() {
	m := &a.menuBar
	defer m.invalidate()
	if a.market.watch == nil {
		return
	}
	if m.refreshing {
		m.refreshAgain = true
		return
	}
	favorites := a.market.watch.Favorites()
	if len(favorites) == 0 {
		m.quotes = nil
		return
	}
	if a.window == nil {
		return
	}
	instruments := make([]market.Instrument, 0, len(favorites))
	seen := make(map[market.Instrument]bool, len(favorites))
	for _, stock := range favorites {
		instrument := stock.Instrument()
		if !seen[instrument] {
			seen[instrument] = true
			instruments = append(instruments, instrument)
		}
	}
	m.refreshing = true
	go func() {
		results := fetchQuotes(a.ctx, instruments, a.data.LatestQuoteWithOpen)
		if a.ctx.Err() != nil {
			return
		}
		a.window.Update(func() {
			if a.ctx.Err() != nil {
				return
			}
			m.refreshing = false
			m.mergeQuotes(instruments, results)
			if m.refreshAgain {
				m.refreshAgain = false
				a.refreshFavoriteQuotes()
			}
			m.invalidate()
		})
	}()
}

func (m *menuBar) mergeQuotes(instruments []market.Instrument, results []quoteResult) {
	quotes := make(map[market.Instrument]quoteResult, len(instruments))
	for i, instrument := range instruments {
		result := results[i]
		previous := m.quotes[instrument].quote
		at, previousAt := result.quote.Latest().At, previous.Latest().At
		if result.err != nil || at.Before(previousAt) {
			result.quote = previous
		} else if result.quote.Open <= 0 {
			result.quote.Open = previous.OpeningPriceOn(at)
		}
		quotes[instrument] = result
	}
	m.quotes = quotes
}
