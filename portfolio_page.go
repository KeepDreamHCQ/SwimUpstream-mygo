package main

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"
	"swimupstream/internal/market"
	"swimupstream/internal/portfolio"
)

type portfolioPage struct {
	ledger      *portfolio.Ledger
	ledgerError string
	stockNames  map[string]string

	snapshot    portfolio.Snapshot
	currency    string
	date        string
	quotes      map[market.Instrument]market.Quote
	quoteErrors map[market.Instrument]error
	refreshing  bool
	positions   stockBrowser
	sort        ui.SortOrder

	showHistory   bool
	historyQuery  string
	history       ui.ListState
	selected      int
	historyError  string
	form          tradeForm
	editing       bool
	confirmDelete bool
	deleteTrade   portfolio.Trade
}

func (a *app) openPortfolio() {
	a.portfolio.positions.notice, a.portfolio.positions.actionError = "", nil
	a.refreshPortfolio()
	if a.portfolio.ledger != nil {
		a.loadLocalStocks()
	}
}

func (p *portfolioPage) openLedger() error {
	if p.ledger != nil {
		return nil
	}
	path, err := portfolio.DefaultPath()
	if err != nil {
		return fmt.Errorf("无法读取成交簿 · %w", err)
	}
	p.ledger, err = portfolio.Open(path)
	if err != nil {
		return fmt.Errorf("无法读取成交簿 · %w\n%s", err, path)
	}
	p.selected = -1
	return nil
}

func (a *app) startTrade(instrument market.Instrument, name string) error {
	p := &a.portfolio
	if err := p.openLedger(); err != nil {
		return err
	}
	p.revalue(time.Now())
	if p.ledgerError != "" {
		return errors.New(p.ledgerError)
	}
	p.editTrade(portfolio.Trade{
		Instrument: instrument,
		Name:       name,
		Side:       portfolio.Buy,
	})
	a.loadLocalStocks()
	return nil
}

func (a *app) openStockTrade(d *stockDetail) {
	d.notice = ""
	d.actionError = a.startTrade(d.stock.Instrument(), d.stock.Name)
}

func (p *portfolioPage) stockTrades(instrument market.Instrument) []portfolio.Trade {
	if p.ledger == nil {
		return nil
	}
	var matched []portfolio.Trade
	for _, trade := range slices.Backward(p.ledger.Trades()) {
		if sameSecurity(trade.Instrument, instrument) {
			matched = append(matched, trade)
		}
	}
	return matched
}

func (a *app) openStockTrades(d *stockDetail) {
	p := &a.portfolio
	d.notice = ""
	if err := p.openLedger(); err != nil {
		d.actionError = err
		return
	}
	p.revalue(time.Now())
	if p.ledgerError != "" {
		d.actionError = errors.New(p.ledgerError)
		return
	}
	d.actionError = nil
	d.tradesTable = ui.ListState{}
	d.tradesOpen = true
}

func (a *app) openListTrade(b *stockBrowser, instrument market.Instrument, name string) {
	b.notice = ""
	b.actionError = a.startTrade(instrument, name)
}

func (p *portfolioPage) setStockNames(stocks []market.Stock) {
	p.stockNames = make(map[string]string, len(stocks))
	for _, stock := range stocks {
		p.stockNames[stock.Code] = stock.Name
	}
}

func (p *portfolioPage) instrumentName(instrument market.Instrument, enteredName string) string {
	if instrument.Kind == market.StockKind && p.stockNames[instrument.Code] != "" {
		return p.stockNames[instrument.Code]
	}
	if enteredName != "" {
		return enteredName
	}
	return instrument.Code
}

func foldSearchQuery(s string) string {
	return strings.ToUpper(strings.Join(strings.Fields(s), ""))
}

func isDigitsOnly(s string) bool {
	for i := range len(s) {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return s != ""
}

func hasRuneSubsequence(text, query string) bool {
	target, width := utf8.DecodeRuneInString(query)
	for _, r := range text {
		if r == target {
			query = query[width:]
			if query == "" {
				return true
			}
			target, width = utf8.DecodeRuneInString(query)
		}
	}
	return query == ""
}

func (p *portfolioPage) filterTrades(trades []portfolio.Trade) []portfolio.Trade {
	query := foldSearchQuery(p.historyQuery)
	if query == "" {
		return trades
	}
	canonicalCode := market.SecurityByCode(strings.TrimSpace(p.historyQuery)).Code
	digitsOnly := isDigitsOnly(query)
	filtered := make([]portfolio.Trade, 0, len(trades))
	for _, trade := range trades {
		if p.matchTrade(trade, query, canonicalCode, digitsOnly) {
			filtered = append(filtered, trade)
		}
	}
	return filtered
}

func (p *portfolioPage) matchTrade(trade portfolio.Trade, query, canonicalCode string, digitsOnly bool) bool {
	code := strings.ToUpper(trade.Instrument.Code)
	if canonicalCode != "" && code == canonicalCode || strings.Contains(code, query) {
		return true
	}
	displayName := foldSearchQuery(p.instrumentName(trade.Instrument, trade.Name))
	rawName := foldSearchQuery(trade.Name)
	if strings.Contains(displayName, query) || strings.Contains(rawName, query) ||
		strings.Contains(displayName+"·"+code, query) {
		return true
	}
	if digitsOnly {
		return false
	}
	return strings.Contains(displayName+code, query) ||
		displayName != code && hasRuneSubsequence(displayName, query) ||
		rawName != "" && hasRuneSubsequence(rawName, query)
}

func (p *portfolioPage) rowStock(row portfolio.Row) market.Stock {
	instrument := row.Instrument
	name := row.Name
	if instrument.Kind == market.StockKind && p.stockNames[instrument.Code] != "" {
		name = p.stockNames[instrument.Code]
	}
	return market.Stock{
		Code: instrument.Code, Name: name,
		Exchange: market.SecurityByCode(instrument.Code).Exchange, Currency: instrument.Currency,
	}
}

func (p *portfolioPage) hasHoldings() bool {
	return slices.ContainsFunc(p.snapshot.Rows, func(row portfolio.Row) bool {
		return row.Quantity > 0
	})
}

func (p *portfolioPage) revalue(now time.Time) {
	snapshot, err := p.ledger.Snapshot(now, p.quotes)
	if err != nil {
		p.ledgerError = err.Error()
		return
	}
	p.ledgerError = ""
	p.snapshot = snapshot
	p.date = now.In(market.Beijing).Format(time.DateOnly)
}

func (a *app) refreshPortfolio() {
	a.refreshListQuotes(holdingQuotes)
}

func sameSecurity(a, b market.Instrument) bool {
	return a.Kind == b.Kind && a.Code == b.Code
}

func sameBeijingDay(a, b time.Time) bool {
	return !a.IsZero() && !b.IsZero() &&
		a.In(market.Beijing).Format(time.DateOnly) == b.In(market.Beijing).Format(time.DateOnly)
}

func equalFloatPtr(a, b *float64) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

// mergeQuote combines a newer quote with previous state while preserving same-day fields
// (such as opening price, intraday range, or minute series) when one source omits them.
func mergeQuote(previous, incoming market.Quote) (market.Quote, bool) {
	latest := incoming.Latest()
	if latest.Price <= 0 || latest.At.IsZero() {
		return previous, false
	}
	if previous.Currency != "" && incoming.Currency != "" && previous.Currency != incoming.Currency {
		return incoming, true
	}
	prevLatest := previous.Latest()
	at, prevAt := latest.At, prevLatest.At
	if at.Before(prevAt) {
		if !sameBeijingDay(at, prevAt) {
			return previous, false
		}
		merged := previous
		changed := false
		if merged.Currency == "" && incoming.Currency != "" {
			merged.Currency = incoming.Currency
			changed = true
		}
		if merged.Open <= 0 && incoming.Open > 0 {
			merged.Open = incoming.Open
			changed = true
		}
		if merged.PreviousClose <= 0 && incoming.PreviousClose > 0 {
			merged.PreviousClose = incoming.PreviousClose
			changed = true
		}
		if merged.High <= 0 && incoming.High > 0 {
			merged.High = incoming.High
			changed = true
		}
		if merged.Low <= 0 && incoming.Low > 0 {
			merged.Low = incoming.Low
			changed = true
		}
		if merged.Volume == nil && incoming.Volume != nil {
			merged.Volume = incoming.Volume
			changed = true
		}
		if merged.Amount == nil && incoming.Amount != nil {
			merged.Amount = incoming.Amount
			changed = true
		}
		if merged.Last.Price > 0 && len(incoming.Minutes) > 0 &&
			sameBeijingDay(prevAt, incoming.Minutes[len(incoming.Minutes)-1].At) &&
			(len(merged.Minutes) == 0 || incoming.Minutes[len(incoming.Minutes)-1].At.After(merged.Minutes[len(merged.Minutes)-1].At)) {
			merged.Minutes = incoming.Minutes
			merged.MinuteError = nil
			changed = true
		}
		return merged, changed
	}

	merged := incoming
	if sameBeijingDay(at, prevAt) {
		if merged.Currency == "" {
			merged.Currency = previous.Currency
		}
		if merged.Open <= 0 {
			merged.Open = previous.Open
		}
		if merged.PreviousClose <= 0 {
			merged.PreviousClose = previous.PreviousClose
		}
		if merged.High <= 0 {
			merged.High = previous.High
		}
		if merged.Low <= 0 {
			merged.Low = previous.Low
		}
		if merged.Volume == nil {
			merged.Volume = previous.Volume
		}
		if merged.Amount == nil {
			merged.Amount = previous.Amount
		}
		if !merged.OrderBook.Valid() && previous.OrderBook.Valid() {
			merged.OrderBook = previous.OrderBook
		}
		if len(merged.Minutes) == 0 && len(previous.Minutes) > 0 &&
			sameBeijingDay(at, previous.Minutes[len(previous.Minutes)-1].At) {
			merged.Minutes = previous.Minutes
		}
	}
	changed := !at.Equal(prevAt) ||
		merged.Latest().Price != prevLatest.Price ||
		merged.Open != previous.Open ||
		merged.PreviousClose != previous.PreviousClose ||
		merged.High != previous.High ||
		merged.Low != previous.Low ||
		!equalFloatPtr(merged.Volume, previous.Volume) ||
		!equalFloatPtr(merged.Amount, previous.Amount) ||
		!equalOrderBook(merged.OrderBook, previous.OrderBook) ||
		!slices.Equal(merged.Minutes, previous.Minutes) ||
		merged.Source != previous.Source ||
		merged.Currency != previous.Currency ||
		(merged.MinuteError != nil) != (previous.MinuteError != nil)
	return merged, changed
}

func equalOrderBook(a, b *market.OrderBook) bool {
	if !a.Valid() && !b.Valid() {
		return true
	}
	if !a.Valid() || !b.Valid() {
		return false
	}
	return a.Buy == b.Buy && a.Sell == b.Sell && a.At.Equal(b.At)
}

func (a *app) knownQuote(instrument market.Instrument, skip *stockDetail) market.Quote {
	var best market.Quote
	combine := func(key market.Instrument, quote market.Quote) {
		if quote.Currency == "" {
			quote.Currency = key.Currency
		}
		if !sameSecurity(key, instrument) || !quote.MatchesCurrency(instrument) {
			return
		}
		if best.Currency != "" && quote.Currency != "" && best.Currency != quote.Currency &&
			!quote.Latest().At.After(best.Latest().At) {
			return
		}
		best, _ = mergeQuote(best, quote)
	}
	for key, quote := range a.portfolio.quotes {
		combine(key, quote)
	}
	for key, result := range a.menuBar.quotes {
		combine(key, result.quote)
	}
	for _, d := range []*stockDetail{a.market.detail, a.favorites.detail, a.portfolio.positions.detail} {
		if d != nil && d != skip {
			combine(d.stock.Instrument(), d.quote.value)
		}
	}
	return best
}

const (
	buyLabel  = "买入"
	sellLabel = "卖出"
)

func sideLabel(side portfolio.Side) string {
	if side == portfolio.Sell {
		return sellLabel
	}
	return buyLabel
}

type tradeSecurity struct {
	market.Instrument
	name string
}

func (s tradeSecurity) label() string {
	if s.name == "" || s.name == s.Code {
		return s.Code
	}
	return s.name + " · " + s.Code
}

type tradeForm struct {
	id                       uint64
	code, name               string
	side                     portfolio.Side
	at, quantity, price, fee string
	err                      string
	selected                 tradeSecurity
	lookup                   marketRead[market.Stock]
	cancelLookup             context.CancelFunc
	searchQuery              string
	search                   marketRead[[]market.Stock]
	cancelSearch             context.CancelFunc
}

func (f *tradeForm) resetSearch(query string) {
	if f.cancelSearch != nil {
		f.cancelSearch()
		f.cancelSearch = nil
	}
	f.searchQuery = query
	f.search = marketRead[[]market.Stock]{}
}

func (f *tradeForm) resetLookup() {
	if f.cancelLookup != nil {
		f.cancelLookup()
		f.cancelLookup = nil
	}
	f.lookup = marketRead[market.Stock]{}
}

func newTradeForm(trade portfolio.Trade) tradeForm {
	if trade.Side == "" {
		trade.Side = portfolio.Buy
	}
	f := tradeForm{
		id: trade.ID, side: trade.Side,
		code:     trade.Instrument.Code,
		selected: tradeSecurity{trade.Instrument, trade.Name},
	}
	if trade.Instrument.Kind == market.ETFKind {
		f.name, f.selected.name = trade.Name, ""
	}
	if trade.ID != 0 {
		f.at = trade.At.In(market.Beijing).Format(time.DateTime)
		f.quantity = strconv.FormatInt(trade.Quantity, 10)
		f.price = priceText(portfolio.Yuan(trade.Price))
		f.fee = portfolio.Yuan(trade.Fee).FloatString(2)
	}
	return f
}

func (p *portfolioPage) editTrade(trade portfolio.Trade) {
	p.form.resetSearch("")
	p.form.resetLookup()
	p.form = newTradeForm(trade)
	p.editing = true
}

func (a *app) localTradeSecurities() map[string]tradeSecurity {
	rows := a.portfolio.snapshot.Rows
	securities := make(map[string]tradeSecurity, len(rows))
	for _, row := range rows {
		if row.Quantity <= 0 {
			continue
		}
		instrument := row.Instrument
		if existing := securities[instrument.Code]; existing.Code != "" &&
			instrument.Kind != market.SecurityByCode(instrument.Code).Instrument().Kind {
			continue
		}
		securities[instrument.Code] = tradeSecurity{instrument, row.Name}
	}
	if watch := a.market.watch; watch != nil {
		for _, stock := range watch.Favorites() {
			instrument := stock.Instrument()
			security := securities[instrument.Code]
			if security.Code == "" {
				security.Instrument = instrument
			}
			if security.name == "" {
				security.name = stock.Name
			}
			securities[instrument.Code] = security
		}
	}
	return securities
}

func (f *tradeForm) chooseSecurity(security tradeSecurity) {
	f.code, f.selected, f.name = security.Code, security, ""
}

func (a *app) resolveTradeSecurity(locals map[string]tradeSecurity) tradeSecurity {
	return a.resolveTradeSecurityFor(&a.portfolio.form, locals)
}

func (a *app) resolveTradeSecurityFor(f *tradeForm, locals map[string]tradeSecurity) tradeSecurity {
	p := &a.portfolio
	parsed := market.SecurityByCode(f.code)
	code := parsed.Code
	if code == "" {
		code = strings.TrimSpace(f.code)
	}
	security := f.selected
	if security.Code != code || code == "" {
		security = locals[code]
		if security.Code == "" {
			security.Instrument = parsed.Instrument()
			security.Code = code
		}
	}
	if i := slices.IndexFunc(f.search.value, func(stock market.Stock) bool { return stock.Code == code }); i >= 0 {
		match := f.search.value[i]
		if security.name == "" {
			security.name = match.Name
		}
		if security.Currency == "" {
			security.Currency = match.Currency
		}
	}
	if security.Kind == market.ETFKind {
		if name := strings.TrimSpace(f.name); name != "" {
			security.name = name
		}
	} else if security.name == "" {
		security.name = p.stockNames[code]
	}
	return security
}

func (f tradeForm) trade(security tradeSecurity) (portfolio.Trade, error) {
	trade := portfolio.Trade{ID: f.id, Side: f.side, Instrument: security.Instrument, Name: security.name}
	if err := trade.Instrument.Validate(); err != nil {
		return portfolio.Trade{}, err
	}
	if trade.ID == 0 && market.SecurityByCode(trade.Instrument.Code).Code == "" {
		return portfolio.Trade{}, errors.New("请输入有效的 A 股、港股或场内 ETF 代码")
	}
	var err error
	if trade.ID != 0 {
		at := strings.TrimSpace(f.at)
		trade.At, err = time.ParseInLocation(time.DateTime, at, market.Beijing)
		if err != nil {
			trade.At, err = time.ParseInLocation("2006-01-02 15:04", at, market.Beijing)
			if err != nil {
				return portfolio.Trade{}, errors.New("成交时间使用 YYYY-MM-DD HH:MM:SS 格式")
			}
		}
	}
	quantity := strings.TrimSpace(f.quantity)
	trade.Quantity, err = strconv.ParseInt(quantity, 10, 64)
	if err != nil || trade.Quantity <= 0 {
		return portfolio.Trade{}, errors.New("成交数量必须是正整数")
	}
	trade.Price, err = portfolio.ParseAmount(f.price, market.PriceDecimals)
	if err != nil {
		return portfolio.Trade{}, fmt.Errorf("成交价 · %w", err)
	}
	if trade.ID != 0 && strings.TrimSpace(f.fee) != "" {
		trade.Fee, err = portfolio.ParseAmount(f.fee, 2)
		if err != nil {
			return portfolio.Trade{}, fmt.Errorf("手续费 · %w", err)
		}
	}
	return trade, nil
}

func (a *app) saveTrade() bool {
	return a.saveTradeForm(&a.portfolio.form, &a.portfolio.editing, nil)
}

func (a *app) saveTradeForm(f *tradeForm, active *bool, onDone func()) bool {
	p := &a.portfolio
	security := a.resolveTradeSecurityFor(f, a.localTradeSecurities())
	isHK := market.StockByCode(security.Code).Exchange == "HK"
	if isHK && f.id == 0 {
		for _, previous := range slices.Backward(p.ledger.Trades()) {
			if previous.Instrument.Code == security.Code {
				if market.ValidCurrency(security.Currency) && security.Currency != previous.Instrument.Currency {
					f.err = "证券交易币种与历史成交不一致"
					return false
				}
				security.Instrument = previous.Instrument
				if security.name == "" {
					security.name = previous.Name
				}
				break
			}
		}
	}
	if isHK && !market.ValidCurrency(security.Currency) {
		if a.window == nil || f.lookup.busy() {
			return false
		}
		f.err = ""
		scope, cancel := context.WithCancel(a.ctx)
		f.cancelLookup = cancel
		readMarket(a, scope, &f.lookup, func(ctx context.Context) (market.Stock, error) {
			return a.data.HongKongStock(ctx, security.Code)
		}, func() {
			f.cancelLookup = nil
			defer cancel()
			if !*active || market.SecurityByCode(f.code).Code != security.Code {
				return
			}
			if err := f.lookup.err; err != nil {
				f.err = err.Error()
			} else {
				stock := f.lookup.value
				security.Currency = stock.Currency
				if security.name == "" {
					security.name = stock.Name
				}
				f.selected = security
				a.saveTradeForm(f, active, onDone)
			}
			if onDone != nil {
				onDone()
			}
		})
		return false
	}
	trade, err := f.trade(security)
	if err == nil && trade.ID == 0 {
		var rate portfolio.FeeRate
		rate, err = a.settings.readRate()
		if err == nil {
			trade.Fee, err = rate.TradeFee(trade.Quantity, trade.Price)
		} else {
			err = fmt.Errorf("无法读取服务费率，请在设置中重新保存 · %w", err)
		}
	}
	if err == nil {
		if trade.ID == 0 {
			trade.At = time.Now()
		}
		err = p.ledger.Upsert(trade)
	}
	if err != nil {
		f.err = err.Error()
		return false
	}
	*active = false
	f.resetSearch("")
	f.resetLookup()
	p.historyError = ""
	a.refreshPortfolio()
	return true
}

func (a *app) removeTrade() {
	p := &a.portfolio
	if err := p.ledger.Delete(p.deleteTrade.ID); err != nil {
		p.historyError = err.Error()
		return
	}
	p.historyError = ""
	a.refreshPortfolio()
}
