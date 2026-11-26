package main

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"adata/internal/market"
	"adata/internal/portfolio"
	"github.com/egoist/mygo/ui"
)

type portfolioPage struct {
	ledger      *portfolio.Ledger
	ledgerError string
	stockNames  map[string]string
	etfs        marketRead[[]market.Stock]

	snapshot     portfolio.Snapshot
	currency     string
	date         string
	quotes       map[market.Instrument]market.Quote
	quoteErrors  map[market.Instrument]error
	refreshing   bool
	refreshAgain bool
	positions    stockBrowser
	sort         ui.SortOrder

	showHistory   bool
	history       ui.ListState
	selected      int
	historyError  string
	form          tradeForm
	editing       bool
	confirmDelete bool
	deleteTrade   portfolio.Trade
}

func (a *app) openPortfolio() {
	a.refreshPortfolio()
	if a.portfolio.ledger != nil {
		a.withCatalog(nil)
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

func (a *app) openStockTrade(d *stockDetail) {
	p := &a.portfolio
	d.notice = ""
	d.actionError = p.openLedger()
	if d.actionError != nil {
		return
	}
	p.revalue(time.Now())
	p.editTrade(portfolio.Trade{
		Instrument: d.stock.Instrument(),
		Name:       d.stock.Name,
		Side:       portfolio.Buy,
	})
	a.withCatalog(nil)
}

func (p *portfolioPage) setStockNames(stocks []market.Stock) {
	p.stockNames = make(map[string]string, len(stocks))
	for _, stock := range stocks {
		p.stockNames[stock.Code] = stock.Name
	}
}

func (p *portfolioPage) etfName(code string) string {
	for _, fund := range p.etfs.value {
		if fund.Code == code {
			return fund.Name
		}
	}
	return ""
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

func (p *portfolioPage) rowStock(row portfolio.Row) market.Stock {
	instrument := row.Instrument
	name := row.Name
	if instrument.Kind == market.StockKind && p.stockNames[instrument.Code] != "" {
		name = p.stockNames[instrument.Code]
	} else if name == "" && instrument.Kind == market.ETFKind {
		name = p.etfName(instrument.Code)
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

type quoteResult struct {
	quote market.Quote
	err   error
}

func fetchQuotes(ctx context.Context, instruments []market.Instrument, query func(context.Context, market.Instrument) (market.Quote, error)) []quoteResult {
	results := make([]quoteResult, len(instruments))
	var queries sync.WaitGroup
	workers := min(3, len(instruments))
	for start := range workers {
		queries.Go(func() {
			for i := start; i < len(instruments) && ctx.Err() == nil; i += workers {
				results[i].quote, results[i].err = query(ctx, instruments[i])
			}
		})
	}
	queries.Wait()
	return results
}

func (a *app) refreshPortfolio() {
	p := &a.portfolio
	defer a.menuBar.invalidate()
	if err := p.openLedger(); err != nil {
		p.ledgerError = err.Error()
		return
	}
	p.revalue(time.Now())
	if p.ledgerError != "" {
		return
	}
	if p.refreshing {
		p.refreshAgain = true
		return
	}
	if len(p.snapshot.Rows) == 0 || a.window == nil {
		return
	}
	instruments := make([]market.Instrument, 0, len(p.snapshot.Rows))
	for _, row := range p.snapshot.Rows {
		instruments = append(instruments, row.Instrument)
	}
	p.refreshing = true
	go func() {
		results := fetchQuotes(a.ctx, instruments, a.data.IntradayWithOpen)
		if a.ctx.Err() != nil {
			return
		}
		a.window.Update(func() {
			if a.ctx.Err() != nil {
				return
			}
			p.refreshing = false
			p.mergeQuotes(instruments, results)
			p.revalue(time.Now())
			if p.refreshAgain {
				p.refreshAgain = false
				a.refreshPortfolio()
			}
			a.menuBar.invalidate()
		})
	}()
}

func (p *portfolioPage) mergeQuotes(instruments []market.Instrument, results []quoteResult) {
	if p.quotes == nil {
		p.quotes = make(map[market.Instrument]market.Quote)
	}
	if p.quoteErrors == nil {
		p.quoteErrors = make(map[market.Instrument]error)
	}
	for i, instrument := range instruments {
		result := results[i]
		if result.err != nil {
			p.quoteErrors[instrument] = result.err
			continue
		}
		previous := p.quotes[instrument]
		at := result.quote.Latest().At
		if !at.Before(previous.Latest().At) {
			if result.quote.MinuteError != nil {
				result.quote.Minutes = previous.Minutes
			}
			if result.quote.Open <= 0 {
				result.quote.Open = previous.OpeningPriceOn(at)
			}
			p.quotes[instrument] = result.quote
		}
		delete(p.quoteErrors, instrument)
	}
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
}

func (p *portfolioPage) editTrade(trade portfolio.Trade) {
	if trade.Side == "" {
		trade.Side = portfolio.Buy
	}
	p.form = tradeForm{
		id: trade.ID, side: trade.Side,
		code:     trade.Instrument.Code,
		selected: tradeSecurity{trade.Instrument, trade.Name},
	}
	if trade.Instrument.Kind == market.ETFKind {
		p.form.name, p.form.selected.name = trade.Name, ""
	}
	if trade.ID != 0 {
		p.form.at = trade.At.In(market.Beijing).Format(time.DateTime)
		p.form.quantity = strconv.FormatInt(trade.Quantity, 10)
		p.form.price = priceText(portfolio.Yuan(trade.Price))
		p.form.fee = portfolio.Yuan(trade.Fee).FloatString(2)
	}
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
	p := &a.portfolio
	f := &p.form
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
			if parsed.Code == "" && p.etfName(code) != "" {
				security.Kind = market.ETFKind
			}
		}
	}
	if security.Kind == market.ETFKind {
		if name := strings.TrimSpace(f.name); name != "" {
			security.name = name
		} else if security.name == "" {
			security.name = p.etfName(code)
		}
	} else if name := p.stockNames[code]; name != "" {
		security.name = name
	} else if security.name == "" && parsed.Exchange == "HK" {
		if i := slices.IndexFunc(a.market.hkCatalog.value, func(stock market.Stock) bool { return stock.Code == code }); i >= 0 {
			security.name = a.market.hkCatalog.value[i].Name
		}
	}
	return security
}

func (f tradeForm) trade(security tradeSecurity) (portfolio.Trade, error) {
	trade := portfolio.Trade{ID: f.id, Side: f.side, Instrument: security.Instrument, Name: security.name}
	if err := trade.Instrument.Validate(); err != nil {
		return portfolio.Trade{}, err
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
	p := &a.portfolio
	security := a.resolveTradeSecurity(a.localTradeSecurities())
	isHK := market.StockByCode(security.Code).Exchange == "HK"
	if isHK && p.form.id == 0 {
		for _, previous := range slices.Backward(p.ledger.Trades()) {
			if previous.Instrument.Code == security.Code {
				security.Instrument = previous.Instrument
				if security.name == "" {
					security.name = previous.Name
				}
				break
			}
		}
	}
	if isHK && !market.ValidCurrency(security.Currency) {
		if a.window == nil || p.form.lookup.busy() {
			return false
		}
		p.form.err = ""
		scope, cancel := context.WithCancel(a.ctx)
		readMarket(a, scope, &p.form.lookup, func(ctx context.Context) (market.Stock, error) {
			return a.data.HongKongStock(ctx, security.Code)
		}, func() {
			defer cancel()
			if !p.editing || market.SecurityByCode(p.form.code).Code != security.Code {
				return
			}
			if err := p.form.lookup.err; err != nil {
				p.form.err = err.Error()
			} else {
				stock := p.form.lookup.value
				security.Currency = stock.Currency
				if security.name == "" {
					security.name = stock.Name
				}
				p.form.selected = security
				a.saveTrade()
			}
		})
		return false
	}
	trade, err := p.form.trade(security)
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
		p.form.err = err.Error()
		return false
	}
	p.editing = false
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
