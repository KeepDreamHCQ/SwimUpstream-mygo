package main

import (
	"context"
	"errors"
	"fmt"
	"math/big"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"swimupstream/internal/localfile"
	"swimupstream/internal/market"
	"swimupstream/internal/portfolio"
)

const defaultAlertRepeat = 2 * time.Minute

const (
	alertBaseLabel          = "涨跌幅基准"
	alertBaseOpenLabel      = "开盘价"
	alertBasePrevCloseLabel = "昨收盘价"
)

var (
	alertLabels                 = [2]string{"涨到", "跌到"}
	errNotificationsUnsupported = errors.New("not supported outside app bundle")
)

func percentAlertLabels(base market.PercentBase) [2]string {
	if base == market.AlertBasePreviousClose {
		return [2]string{"较昨收涨", "较昨收跌"}
	}
	return [2]string{"较今开涨", "较今开跌"}
}

func percentBaseShortLabel(base market.PercentBase) string {
	if base == market.AlertBasePreviousClose {
		return "昨收"
	}
	return "今开"
}

type alertNotifier interface {
	Show(ctx context.Context, id, title, body string) error
	Close(id string)
}

type priceAlertEditor struct {
	editingAlerts  bool
	alertInput     [2]string
	openAlertInput [2]string
	percentBase    market.PercentBase
	alertFormError string
}

type listPriceAlertEditor struct {
	stock market.Stock
	priceAlertEditor
}

func alertNotificationID(code string, id market.AlertID) string {
	return fmt.Sprintf("swimupstream-alert:%s:%d:%d", code, id.Kind, id.Direction)
}

func formatAlertPercent(target int64) string {
	return strings.TrimRight(strings.TrimRight(portfolio.Yuan(target).FloatString(2), "0"), ".")
}

func (a *app) installAlertNotifications() {
	a.market.notifier = newSystemAlertNotifier(
		func(id string) { a.acknowledgeAlert(id) },
		func() {
			if a.window != nil {
				a.window.Update(a.showMainWindow)
			}
		},
	)
}

func (a *app) openWatch() {
	p := &a.market
	if p.watch != nil {
		return
	}
	dir, err := localfile.ConfigDir()
	if err == nil {
		p.watch, err = market.OpenWatch(filepath.Join(dir, "watch.json"))
	}
	if err != nil {
		err = fmt.Errorf("无法读取自选和提醒 · %w", err)
	}
	p.watchError = err
}

func (a *app) toggleFavorite(d *stockDetail) {
	a.openWatch()
	d.actionError = a.market.watchError
	if watch := a.market.watch; watch != nil {
		entry := watch.Entry(d.stock.Code)
		entry.Stock, entry.Favorite = d.stock, !entry.Favorite
		d.actionError = watch.Update(entry)
		if d.actionError == nil {
			a.refreshFavoriteQuotes()
		}
	}
}

func (a *app) removeFavorite(stock market.Stock) error {
	a.openWatch()
	if a.market.watchError != nil {
		return a.market.watchError
	}
	watch := a.market.watch
	if watch == nil {
		return nil
	}
	entry := watch.Entry(stock.Code)
	if entry.Stock.Code == "" {
		entry.Stock = stock
	}
	entry.Favorite = false
	if err := watch.Update(entry); err != nil {
		return err
	}
	a.pruneFavoriteCustomOrder(stock.Code)
	a.pruneMenuBarQuotes()
	a.invalidateQuoteViews()
	return nil
}

func (a *app) openAlertEditor(stock market.Stock, editor *priceAlertEditor) error {
	a.openWatch()
	if a.market.watchError != nil {
		return a.market.watchError
	}
	if watch := a.market.watch; watch != nil {
		entry := watch.Entry(stock.Code)
		editor.alertInput = [2]string{}
		for i, rule := range entry.Rules {
			if rule.Target > 0 {
				editor.alertInput[i] = portfolio.Yuan(rule.Target).FloatString(priceDigits(stock))
			}
		}
		editor.openAlertInput = [2]string{}
		for i, rule := range entry.OpenRules {
			if rule.Target > 0 {
				editor.openAlertInput[i] = formatAlertPercent(rule.Target)
			}
		}
		editor.percentBase = entry.PercentBase
		editor.alertFormError = ""
		editor.editingAlerts = true
	}
	return nil
}

func (a *app) openPriceEditor(d *stockDetail) {
	d.actionError = a.openAlertEditor(d.stock, &d.priceAlertEditor)
}

func (a *app) openListPriceEditor(b *stockBrowser, stock market.Stock) {
	b.notice = ""
	b.alerts.stock = stock
	b.actionError = a.openAlertEditor(stock, &b.alerts.priceAlertEditor)
}

func priceDigits(stock market.Stock) int {
	if stock.Exchange == "HK" {
		return market.PriceDecimals
	}
	return 2
}

func editedRules(current [2]market.PriceAlert, inputs [2]string, digits int) ([2]market.PriceAlert, error) {
	next := current
	for i, input := range inputs {
		if strings.TrimSpace(input) == "" {
			next[i] = market.PriceAlert{}
			continue
		}
		price, err := portfolio.ParseAmount(input, digits)
		if err != nil {
			return current, fmt.Errorf("%s · %w", alertLabels[i], err)
		}
		if price == 0 {
			return current, fmt.Errorf("%s的价格须大于 0", alertLabels[i])
		}
		if price != current[i].Target {
			next[i] = market.PriceAlert{Target: price}
		}
	}
	return next, nil
}

func editedOpenRules(current [2]market.PriceAlert, inputs [2]string, base market.PercentBase, baseChanged bool) ([2]market.PriceAlert, error) {
	labels := percentAlertLabels(base)
	next := current
	for i, input := range inputs {
		if strings.TrimSpace(input) == "" {
			next[i] = market.PriceAlert{}
			continue
		}
		pct, err := portfolio.ParseAmount(input, 2)
		if err != nil {
			return current, fmt.Errorf("%s · 请输入非负百分比，最多 2 位小数", labels[i])
		}
		if pct == 0 {
			return current, fmt.Errorf("%s的幅度须大于 0", labels[i])
		}
		if i == market.AlertBelow && pct >= 100*market.PriceScale {
			return current, fmt.Errorf("%s的幅度须小于 100%%", labels[i])
		}
		if pct != current[i].Target || baseChanged {
			next[i] = market.PriceAlert{Target: pct}
		}
	}
	return next, nil
}

func (a *app) savePriceRules(stock market.Stock, editor *priceAlertEditor) bool {
	watch := a.market.watch
	entry := watch.Entry(stock.Code)
	prevRules, prevOpen, prevBase := entry.Rules, entry.OpenRules, entry.PercentBase
	rules, err := editedRules(entry.Rules, editor.alertInput, priceDigits(stock))
	var openRules [2]market.PriceAlert
	percentBase := editor.percentBase
	if err == nil {
		openRules, err = editedOpenRules(entry.OpenRules, editor.openAlertInput, percentBase, percentBase != prevBase)
	}
	if err == nil {
		if openRules[market.AlertAbove].Target == 0 && openRules[market.AlertBelow].Target == 0 {
			percentBase = market.AlertBaseOpen
		}
		if stock.Name == "" {
			stock.Name = entry.Stock.Name
		}
		if stock.Listed == "" {
			stock.Listed = entry.Stock.Listed
		}
		if stock.Currency == "" {
			stock.Currency = entry.Stock.Currency
		}
		entry.Stock, entry.Rules, entry.OpenRules, entry.PercentBase = stock, rules, openRules, percentBase
		err = watch.Update(entry)
	}
	if err != nil {
		editor.alertFormError = err.Error()
		return false
	}
	for i := range rules {
		if rules[i] != prevRules[i] {
			a.acknowledgeAlert(alertNotificationID(stock.Code, market.AlertID{Kind: market.PriceRule, Direction: i}))
		}
		if openRules[i] != prevOpen[i] || percentBase != prevBase {
			a.acknowledgeAlert(alertNotificationID(stock.Code, market.AlertID{Kind: market.OpenPercentRule, Direction: i}))
		}
	}
	editor.editingAlerts = false
	a.pollPriceAlerts(time.Now())
	return true
}

func (a *app) editPriceAlerts(c *ui.Context, stock market.Stock, editor *priceAlertEditor) bool {
	p := &a.market
	if p.watch == nil {
		editor.editingAlerts = false
		return false
	}
	entry := p.watch.Entry(stock.Code)
	unit := market.CurrencyUnit(stock.Instrument().CurrencyCode())
	digits := priceDigits(stock)
	target := stock.Code
	if stock.Name != "" {
		target = stock.Name + " · " + stock.Code
	}
	_, height := c.Size()
	saved := false
	ui.Modal(c, &editor.editingAlerts, func() {
		ui.Column(c).Width(460).Gap(spaceMD).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(spaceSM).Children(func() {
				pageTitle(c, "价格提醒").Shrink(0)
				statusLabel(c, target).Grow(1).MinWidth(0).SingleLine().Ellipsis("…").Tooltip(target)
			})
			ui.Scroll(c).FillWidth().MaxHeight(height - 160).Gap(spaceSM).Children(func() {
				statusLabel(c, "SwimUpstream 运行时，交易时段内每分钟检查；未点「我知道了」的通知每两分钟重发。").Wrap()
				for i, label := range alertLabels {
					tradeField(c, label+"（"+unit+"）", &editor.alertInput[i], "留空停用").FillWidth()
					var summary string
					if hit := entry.Rules[i].Hit; hit != nil {
						summary = fmt.Sprintf("已触发 · %s · %s %s", hit.At.In(market.Beijing).Format("01-02 15:04"),
							portfolio.Yuan(hit.Price).FloatString(digits), unit)
					}
					a.alertRuleStatus(c, stock, editor, market.AlertID{Kind: market.PriceRule, Direction: i}, entry.Rules[i], label, summary)
				}
				ui.Field(c, alertBaseLabel, func() {
					ui.RadioGroup(c, func() {
						openOption := ui.Radio(c, &editor.percentBase, market.AlertBaseOpen, alertBaseOpenLabel).MinHeight(fieldHeight)
						prevOption := ui.Radio(c, &editor.percentBase, market.AlertBasePreviousClose, alertBasePrevCloseLabel).MinHeight(fieldHeight)
						if openOption.Changed() || prevOption.Changed() {
							editor.alertFormError = ""
						}
					}).Row().Gap(spaceMD).Label(alertBaseLabel)
				})
				labels := percentAlertLabels(editor.percentBase)
				savedLabels := percentAlertLabels(entry.PercentBase)
				for i, label := range labels {
					tradeField(c, label+"（%）", &editor.openAlertInput[i], "留空停用").FillWidth()
					var summary string
					if hit := entry.OpenRules[i].Hit; hit != nil {
						base := entry.HitBasePrice(*hit)
						change := percentText(big.NewRat(hit.Price-base, base), true)
						summary = fmt.Sprintf("已触发 · %s · %s（%s %s）", hit.At.In(market.Beijing).Format("01-02 15:04"),
							change, portfolio.Yuan(hit.Price).FloatString(digits), unit)
					}
					a.alertRuleStatus(c, stock, editor, market.AlertID{Kind: market.OpenPercentRule, Direction: i}, entry.OpenRules[i], savedLabels[i], summary)
				}
				if editor.alertFormError != "" {
					errorLabel(c, editor.alertFormError)
				}
				if p.alertError != nil {
					statusLabel(c, p.alertError.Error()).Wrap().TextColor(c.Theme().Warning)
				}
				if p.notificationError != nil {
					statusLabel(c, p.notificationError.Error()).Wrap().TextColor(c.Theme().Warning)
				}
			})
			ui.Row(c).Justify(ui.End).Gap(spaceSM).Children(func() {
				if secondaryAction(c, "取消").Clicked() {
					editor.editingAlerts = false
				}
				if primaryAction(c, "保存").Clicked() {
					saved = a.savePriceRules(stock, editor)
				}
			})
		})
	}).Label("价格提醒").Padding(spaceLG).Radius(dialogRadius).Background(c.Theme().Surface).Border(1, c.Theme().Border)
	return saved
}

func (a *app) alertRuleStatus(c *ui.Context, stock market.Stock, editor *priceAlertEditor, id market.AlertID, rule market.PriceAlert, label, hitSummary string) {
	p := &a.market
	if rule.Hit != nil {
		notifID := alertNotificationID(stock.Code, id)
		ui.Row(c).Wrap().AlignItems(ui.Center).Gap(spaceSM).Children(func() {
			statusLabel(c, hitSummary)
			if a.hasPendingAlert(notifID) {
				if secondaryAction(c, "我知道了").MinHeight(fieldHeight).Label("确认" + label + "提醒").Clicked() {
					a.acknowledgeAlert(notifID)
				}
			}
			if secondaryAction(c, "重新启用").MinHeight(fieldHeight).Label("重新启用" + label + "提醒").Clicked() {
				next := p.watch.Entry(stock.Code)
				if id.Kind == market.OpenPercentRule {
					next.OpenRules[id.Direction].Hit = nil
				} else {
					next.Rules[id.Direction].Hit = nil
				}
				if err := p.watch.Update(next); err != nil {
					editor.alertFormError = err.Error()
				} else {
					editor.alertFormError = ""
					a.acknowledgeAlert(notifID)
					a.pollPriceAlerts(time.Now())
				}
			}
		})
	} else if rule.Target > 0 {
		statusLabel(c, "监控中")
	}
}

func (a *app) startPriceAlerts() {
	a.pollPriceAlerts(time.Now())
	go func() {
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-a.ctx.Done():
				return
			case <-ticker.C:
				a.window.Update(func() { a.pollPriceAlerts(time.Now()) })
			}
		}
	}()
}

func (a *app) pollPriceAlerts(now time.Time) {
	p := &a.market
	if a.window == nil || a.ctx.Err() != nil || p.watch == nil || p.polling {
		return
	}
	stocks := slices.DeleteFunc(p.watch.ActiveStocks(), func(stock market.Stock) bool {
		return !a.isAlertSession(stock, now)
	})
	if len(stocks) == 0 {
		return
	}
	today := now.In(market.Beijing).Format(time.DateOnly)
	if p.openDate != today {
		p.openDate, p.openPrices = today, make(map[market.Instrument]int64)
	}
	needOpen := make([]bool, len(stocks))
	cachedOpen := make([]int64, len(stocks))
	for i, stock := range stocks {
		needOpen[i] = p.watch.Entry(stock.Code).HasActiveOpenRule()
		if p.openPrices != nil {
			cachedOpen[i] = p.openPrices[stock.Instrument()]
		}
	}
	p.polling = true
	go func() {
		results := make([]quoteResult, len(stocks))
		var requests sync.WaitGroup
		workers := min(3, len(stocks))
		for start := range workers {
			requests.Go(func() {
				for i := start; i < len(stocks) && a.ctx.Err() == nil; i += workers {
					instrument := stocks[i].Instrument()
					quote, err := a.data.AlertQuote(a.ctx, instrument)
					if err == nil && needOpen[i] && quote.OpeningPriceOn(now) <= 0 &&
						quote.Latest().At.In(market.Beijing).Format(time.DateOnly) == today {
						if cachedOpen[i] > 0 {
							quote.Open = cachedOpen[i]
						} else {
							if open, openErr := a.data.OpeningPrice(a.ctx, instrument, now); openErr == nil {
								quote.Open = open
							}
						}
					}
					results[i] = quoteResult{quote: quote, err: err}
				}
			})
		}
		requests.Wait()
		if a.ctx.Err() == nil {
			a.window.Update(func() {
				p.polling = false
				if a.ctx.Err() == nil {
					a.applyAlertQuotes(stocks, results, time.Now())
				}
			})
		}
	}()
}

func (a *app) isAlertSession(stock market.Stock, now time.Time) bool {
	p := &a.market
	session := market.TradingSessionFor(stock.Code, now)
	if session < 0 {
		return false
	}
	now = now.In(market.Beijing)
	date := now.Format(time.DateOnly)
	if stock.Exchange == "HK" {
		if p.hkDate != date {
			p.hkDate, p.hkSessions = date, marketRead[[2]bool]{}
		}
		if p.hkSessions.at.IsZero() {
			if p.hkSessions.err != nil {
				p.alertError = fmt.Errorf("港股提醒暂缓 · %w", p.hkSessions.err)
			}
			readMarket(a, a.ctx, &p.hkSessions, func(ctx context.Context) ([2]bool, error) {
				morning, afternoon, err := a.data.HongKongTradingDay(ctx, now)
				return [2]bool{morning, afternoon}, err
			}, func() {
				if p.hkSessions.err == nil {
					a.pollPriceAlerts(time.Now())
				}
			})
			return false
		}
		return p.hkSessions.value[session]
	}
	calendar := p.calendar[now.Year()]
	if calendar == nil || calendar.at.IsZero() {
		if calendar != nil && calendar.err != nil {
			p.alertError = fmt.Errorf("提醒暂缓 · %w", calendar.err)
		}
		a.loadCalendar(now.Year())
		return false
	}
	_, trading := slices.BinarySearch(calendar.value, date)
	return trading
}

func (a *app) applyAlertQuotes(stocks []market.Stock, results []quoteResult, now time.Time) {
	p := &a.market
	p.alertError = nil
	today := now.In(market.Beijing).Format(time.DateOnly)
	if p.openDate != today {
		p.openDate, p.openPrices = today, make(map[market.Instrument]int64)
	}
	failed, staleHK, missingOpen, missingPrevClose := 0, 0, 0, 0
	for i, result := range results {
		if result.err != nil {
			failed++
			continue
		}
		a.syncQuote(stocks[i].Instrument(), result.quote, now, nil)
		latest := result.quote.Latest()
		if stocks[i].Exchange == "HK" && now.Sub(latest.At) > 2*time.Minute {
			staleHK++
		}
		open := result.quote.OpeningPriceOn(now)
		if open > 0 {
			if p.openPrices == nil {
				p.openPrices = make(map[market.Instrument]int64)
			}
			p.openPrices[stocks[i].Instrument()] = open
		}
		entry := p.watch.Entry(stocks[i].Code)
		if latest.Price > 0 && now.Sub(latest.At) >= 0 && now.Sub(latest.At) <= 2*time.Minute &&
			latest.At.In(market.Beijing).Format(time.DateOnly) == today {
			if open <= 0 && entry.HasActiveOpenRule() {
				missingOpen++
			}
			if result.quote.PreviousClose <= 0 && entry.HasActivePreviousCloseRule() {
				missingPrevClose++
			}
		}
		hits := entry.ApplyQuote(now, result.quote)
		if len(hits) == 0 {
			continue
		}
		// A restart sees the hit even when macOS declines to display the notification.
		if err := p.watch.Update(entry); err != nil {
			p.alertError = err
			continue
		}
		for _, hit := range hits {
			a.notifyAlertHit(entry, hit)
		}
	}
	if p.alertError == nil && failed != 0 {
		p.alertError = fmt.Errorf("%d 只股票的提醒报价更新失败", failed)
	}
	if p.alertError == nil && staleHK != 0 {
		p.alertError = fmt.Errorf("%d 只港股的成交时间已超过两分钟，提醒暂缓", staleHK)
	}
	if p.alertError == nil && (missingOpen != 0 || missingPrevClose != 0) {
		switch {
		case missingOpen != 0 && missingPrevClose != 0:
			p.alertError = fmt.Errorf("%d 只股票暂无今日开盘价、%d 只股票暂无昨收盘价，涨跌幅提醒暂缓", missingOpen, missingPrevClose)
		case missingOpen != 0:
			p.alertError = fmt.Errorf("%d 只股票暂无今日开盘价，涨跌幅提醒暂缓", missingOpen)
		default:
			p.alertError = fmt.Errorf("%d 只股票暂无昨收盘价，涨跌幅提醒暂缓", missingPrevClose)
		}
	}
}

func (a *app) alertRepeatInterval() time.Duration {
	if a.market.repeatEvery > 0 {
		return a.market.repeatEvery
	}
	return defaultAlertRepeat
}

func (a *app) hasPendingAlert(id string) bool {
	p := &a.market
	p.pendingMu.Lock()
	_, ok := p.pendingAlerts[id]
	p.pendingMu.Unlock()
	return ok
}

func (a *app) acknowledgeAlert(id string) {
	p := &a.market
	p.pendingMu.Lock()
	cancel, ok := p.pendingAlerts[id]
	delete(p.pendingAlerts, id)
	notifier := p.notifier
	p.pendingMu.Unlock()
	if ok {
		cancel()
	}
	if notifier != nil {
		notifier.Close(id)
	}
	if ok && a.window != nil {
		a.window.Invalidate()
	}
}

func formatAlertNotification(entry market.WatchEntry, id market.AlertID) (string, string) {
	stock := entry.Stock
	unit := market.CurrencyUnit(stock.Instrument().CurrencyCode())
	digits := priceDigits(stock)
	title := stock.Title() + " · 价格提醒"
	if id.Kind == market.OpenPercentRule {
		rule := entry.OpenRules[id.Direction]
		hit := rule.Hit
		base := entry.HitBasePrice(*hit)
		actual := percentText(big.NewRat(hit.Price-base, base), true)
		body := fmt.Sprintf("%s %s%%（%s）· 报价 %s %s · %s %s %s · %s 北京时间",
			percentAlertLabels(entry.PercentBase)[id.Direction],
			formatAlertPercent(rule.Target),
			actual,
			portfolio.Yuan(hit.Price).FloatString(digits), unit,
			percentBaseShortLabel(entry.PercentBase),
			portfolio.Yuan(base).FloatString(digits), unit,
			hit.At.In(market.Beijing).Format("15:04"),
		)
		return title, body
	}
	rule := entry.Rules[id.Direction]
	hit := rule.Hit
	body := fmt.Sprintf("%s %s %s · 报价 %s %s · %s 北京时间",
		alertLabels[id.Direction],
		portfolio.Yuan(rule.Target).FloatString(digits), unit,
		portfolio.Yuan(hit.Price).FloatString(digits), unit,
		hit.At.In(market.Beijing).Format("15:04"),
	)
	return title, body
}

func (a *app) notifyAlertHit(entry market.WatchEntry, id market.AlertID) {
	p := &a.market
	notifID := alertNotificationID(entry.Stock.Code, id)
	title, body := formatAlertNotification(entry, id)
	alertCtx, cancel := context.WithCancel(a.ctx)

	p.pendingMu.Lock()
	if p.pendingAlerts == nil {
		p.pendingAlerts = make(map[string]context.CancelFunc)
	}
	if prev := p.pendingAlerts[notifID]; prev != nil {
		prev()
	}
	p.pendingAlerts[notifID] = cancel
	notifier := p.notifier
	p.pendingMu.Unlock()
	if notifier == nil {
		p.pendingMu.Lock()
		if p.pendingAlerts != nil {
			delete(p.pendingAlerts, notifID)
		}
		p.pendingMu.Unlock()
		cancel()
		return
	}

	interval := a.alertRepeatInterval()
	go func() {
		send := func() bool {
			err := notifier.Show(alertCtx, notifID, title, body)
			if alertCtx.Err() != nil {
				return false
			}
			if errors.Is(err, errNotificationsUnsupported) {
				p.pendingMu.Lock()
				delete(p.pendingAlerts, notifID)
				p.pendingMu.Unlock()
				cancel()
				a.reportNotificationError(err)
				return false
			}
			a.reportNotificationError(err)
			return true
		}
		if !send() {
			return
		}
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-alertCtx.Done():
				return
			case <-ticker.C:
				if !send() {
					return
				}
			}
		}
	}()
}

func (a *app) reportNotificationError(err error) {
	if errors.Is(err, mygo.ErrNotificationsDenied) {
		err = errors.New("系统通知已禁用 · 触发记录已保存")
	} else if errors.Is(err, errNotificationsUnsupported) {
		err = errors.New("系统通知仅在打包应用中可用 · 触发记录已保存")
	} else if err != nil {
		err = fmt.Errorf("系统通知发送失败 · %w", err)
	}
	if a.window != nil {
		a.window.Update(func() { a.market.notificationError = err })
	}
}
