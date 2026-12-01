package main

import (
	"context"
	"log"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"swimupstream/internal/market"
)

const (
	marketTab = iota
	favoritesTab
	portfolioTab
)

type app struct {
	window      *mygo.Window
	ctx         context.Context
	data        market.Data
	dataError   error
	tab         int
	market        marketPage
	favorites     stockBrowser
	favoritesSort ui.SortOrder
	portfolio     portfolioPage
	settings    appSettings
	menuBar     menuBar
	listRefresh listQuoteRefresh
	detailCache stockDetailCache
	shIndex     shanghaiIndexState
	chartPlot   ui.Handle

	windowHasShown  bool
	windowWasHidden bool
}

func (a *app) view(c *ui.Context) {
	if a.window != nil {
		hidden := c.WindowHidden()
		if a.windowWasHidden && !hidden {
			a.window.Update(a.refreshMainWindow)
		}
		a.windowWasHidden = a.windowHasShown && hidden
		a.windowHasShown = a.windowHasShown || (!hidden && a.window.IsVisible())
	}

	theme := a.screenTheme()
	prefs := c.Preferences()
	prefs.Accent = ui.Transparent
	c.SetTheme(theme.controls.WithPreferences(prefs))
	ui.Column(c).Fill().
		LinearGradient(ui.LinearGradient{From: theme.top, To: c.Theme().Background, Angle: 180, End: 0.66}).
		Children(func() {
			a.navigation(c)
			ui.Column(c).FillWidth().Grow(1).MinHeight(0).Gap(spaceLG).Padding(spaceLG, spaceXL, spaceXL).Children(func() {
				switch a.tab {
				case favoritesTab:
					a.favoritesView(c)
				case portfolioTab:
					a.portfolioView(c)
				default:
					a.marketView(c)
				}
			})
			a.settingsView(c)
		})
}

func (a *app) refreshMainWindow() {
	a.refreshFavoritesAndPortfolio()
	detail := a.market.detail
	switch a.tab {
	case favoritesTab:
		detail = a.favorites.detail
	case portfolioTab:
		detail = a.portfolio.positions.detail
	}
	if detail != nil {
		a.refreshStockRealtime(detail, true)
	} else if a.tab == marketTab && a.market.mode == marketPopular {
		a.loadPopular(false)
	}
}

func (a *app) selectInitialTab() {
	if a.portfolio.ledgerError == "" {
		if err := a.portfolio.openLedger(); err != nil {
			a.portfolio.ledgerError = err.Error()
		} else {
			a.portfolio.revalue(time.Now())
		}
	}
	switch {
	case a.portfolio.hasHoldings():
		a.tab = portfolioTab
	case a.market.watch != nil && len(a.market.watch.Favorites()) > 0:
		a.tab = favoritesTab
	default:
		a.tab = marketTab
	}
}

func main() {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	data, dataError := market.OpenData()
	a := &app{ctx: ctx, data: data, dataError: dataError}
	mygo.App.WhenReady(func() {
		a.openSearchHistory()
		a.openDetailCache()
		a.openWatch()
		a.openMenuBarPreferences()
		a.selectInitialTab()
		bg := marketBase
		if a.tab == portfolioTab {
			bg = portfolioBase
		}
		a.window = mygo.NewWindow(mygo.WindowOptions{
			Title: "SwimUpstream · 沪深港行情", Width: windowWidth, Height: windowHeight,
			MinWidth: minWindowWidth, MinHeight: minWindowHeight,
			TitleBarStyle: mygo.TitleBarHiddenInset, BackgroundColor: bg,
			Content: ui.View(a.view),
		})
		a.window.SetWindowButtonsTheme(mygo.ThemeDark)
		a.window.OnClosed(func() {
			cancel()
			a.market.history.close()
			if a.market.watch != nil {
				_ = a.market.watch.Close()
			}
			if a.portfolio.ledger != nil {
				_ = a.portfolio.ledger.Close()
			}
		})
		a.loadLocalStocks()
		a.installMenuBar()
		initialQuotes := statusBarQuotes
		if a.tab == portfolioTab {
			initialQuotes |= holdingQuotes
		} else if a.tab == favoritesTab {
			initialQuotes |= favoriteQuotes
		}
		a.refreshListQuotes(initialQuotes)
		a.installAlertNotifications()
		a.startPriceAlerts()
		a.startListQuoteRefresh()
	})
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}
