package main

import (
	"context"
	"errors"
	"math/big"
	"path/filepath"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/egoist/mygo/ui"
	"swimupstream/internal/market"
	"swimupstream/internal/portfolio"
)

func TestPortfolioWindowWorkflow(t *testing.T) {
	dir := t.TempDir()
	ledger, err := portfolio.Open(filepath.Join(dir, "trades.json"))
	if err != nil {
		t.Fatal(err)
	}
	defer ledger.Close()
	stock := market.Instrument{Kind: market.StockKind, Code: "000001"}
	etf := market.Instrument{Kind: market.ETFKind, Code: "512880"}
	stocks := []market.Stock{
		{Code: stock.Code, Name: "平安银行"}, {Code: "601288", Name: "农业银行"}, {Code: "600030", Name: "中信证券"},
	}
	now := time.Now().In(market.Beijing).Truncate(time.Minute)
	a := &app{ctx: t.Context(), settings: appSettings{path: filepath.Join(dir, "settings.json")}, portfolio: portfolioPage{
		ledger: ledger, selected: -1,
		quotes: map[market.Instrument]market.Quote{
			stock: {PreviousClose: 990_000, Minutes: []market.MinuteQuote{
				{At: now.Add(-time.Minute), Price: 995_000}, {At: now, Price: 1_002_500},
			}},
			etf: {PreviousClose: 6_900, Minutes: []market.MinuteQuote{{At: now, Price: 7_500}}},
		},
	}}
	a.market.catalog.value = stocks
	a.portfolio.setStockNames(stocks)
	view := ui.NewTester(a.view, windowWidth, windowHeight)
	click := func(label string) {
		t.Helper()
		if err := view.Click(label); err != nil {
			t.Fatalf("click %q: %v\n%q", label, err, view.Texts())
		}
	}
	requireText := func(label string) {
		t.Helper()
		if !view.HasText(label) {
			t.Fatalf("missing %q in %q", label, view.Texts())
		}
	}
	requireSide := func(selected string) {
		t.Helper()
		buy, buyOK := view.AccessByRole(ui.RoleRadio, buyLabel)
		sell, sellOK := view.AccessByRole(ui.RoleRadio, sellLabel)
		if !buyOK || !sellOK || buy.Checked != (selected == buyLabel) || sell.Checked != (selected == sellLabel) {
			t.Fatalf("expected %q selected, got buy=%v (%v), sell=%v (%v)", selected, buy.Checked, buyOK, sell.Checked, sellOK)
		}
	}
	fill := func(label, text string) {
		t.Helper()
		role := ui.RoleTextField
		if label == tradeSecurityLabel {
			role = ui.RoleComboBox
		}
		field, ok := view.AccessByRole(role, label)
		if !ok || field.Bounds.W == 0 || field.Bounds.H == 0 {
			t.Fatalf("field %q is not visible", label)
		}
		view.ClickAt(field.Bounds.X+field.Bounds.W/2, field.Bounds.Y+field.Bounds.H/2)
		view.Key(ui.Cmd, ui.KeyA)
		view.Type(text)
	}

	requireText("搜索")
	click("持仓")
	requireText("暂无持仓")
	click("设置")
	fill(feeRateLabel, "0.025")
	click("保存")
	click("新增成交")
	requireSide(buyLabel)
	if _, ok := view.Access("品种"); ok {
		t.Fatal("stock and ETF selection should use the same security field")
	}
	click(tradeQuickPickLabel)
	requireText("暂无持仓或自选证券")
	view.Key(0, ui.KeyEscape)
	if _, ok := view.AccessByRole(ui.RoleTextField, "成交时间（北京时间）"); ok {
		t.Fatal("new trades should get their time at save")
	}
	if _, ok := view.AccessByRole(ui.RoleTextField, "手续费（元）"); ok {
		t.Fatal("new trades should not expose a manual fee field")
	}
	click("保存成交")
	requireText("请输入六位 A 股代码或港股代码（如 00700.HK）")
	fill(tradeSecurityLabel, "没有这只证券")
	requireText("没有匹配的证券")
	view.Key(0, ui.KeyEscape)
	fill(tradeSecurityLabel, "银行")
	requireText("农业银行 · 601288")
	click("平安银行 · 000001")
	requireText("平安银行")
	fill("数量（股 / 份）", "100")
	fill("成交价（元）", "100")
	click("保存成交")
	requireText("平安银行")
	requireText("+22.50")
	trades := ledger.Trades()
	if len(trades) != 1 || trades[0].Fee != 25_000 {
		t.Fatalf("expected a 2.50 yuan fee on a 10,000 yuan trade: %+v", trades)
	}
	firstTradeTime := trades[0].At
	if _, ok := view.AccessByRole(ui.RoleImage, "000001 分时图"); !ok {
		t.Fatal("missing intraday chart")
	}
	click("设置")
	fill(feeRateLabel, "0.1")
	click("保存")
	view.SetSize(minWindowWidth, minWindowHeight)
	click("新增成交")
	click(buyLabel)
	view.Key(0, ui.KeyRight)
	requireSide(sellLabel)
	view.Key(0, ui.KeyLeft)
	requireSide(buyLabel)
	fill(tradeSecurityLabel, "证券etf")
	pending, cancel := context.WithCancel(t.Context())
	defer cancel()
	a.portfolio.form.search.pending = pending
	view.Frame()
	requireText("正在搜索证券…")
	a.portfolio.form.search = marketRead[[]market.Stock]{err: errors.New("offline")}
	view.Frame()
	requireText("搜索失败，点击重试")
	funds := []market.Stock{{Code: "159841", Name: "证券ETF天弘"}, {Code: etf.Code, Name: "证券ETF国泰"}}
	fill(tradeSecurityLabel, "证券")
	a.portfolio.form.search = marketRead[[]market.Stock]{at: now, value: append([]market.Stock{stocks[2]}, funds...)}
	view.Frame()
	stockOption, stockOK := view.AccessByRole(ui.RoleListItem, "中信证券 · 600030")
	etfOption, etfOK := view.AccessByRole(ui.RoleListItem, "证券ETF天弘 · 159841")
	if !stockOK || !etfOK || stockOption.PosInSet >= etfOption.PosInSet {
		t.Fatalf("expected stock before ETF in mixed search: %q", view.Texts())
	}
	fill(tradeSecurityLabel, "证券etf")
	a.portfolio.form.search = marketRead[[]market.Stock]{at: now, value: funds}
	view.Frame()
	requireText("证券ETF国泰 · 512880")
	view.Key(0, ui.KeyDown)
	view.Key(0, ui.KeyDown)
	view.Key(0, ui.KeyEnter)
	if a.portfolio.form.code != etf.Code {
		t.Fatalf("selected ETF code = %q", a.portfolio.form.code)
	}
	fill("数量（股 / 份）", "100")
	fill("成交价（元）", "0.703")
	click("保存成交")
	requireText("证券ETF国泰")
	view.SetSize(windowWidth, windowHeight)
	first, _ := view.Find("平安银行")
	second, _ := view.Find("证券ETF国泰")
	if first.Y >= second.Y {
		t.Fatalf("larger position did not sort first: %v, %v", first, second)
	}
	click("证券 / 市值")
	first, _ = view.Find("平安银行")
	second, _ = view.Find("证券ETF国泰")
	if first.Y <= second.Y {
		t.Fatalf("header click did not reverse market value order: %v, %v", first, second)
	}
	for _, tc := range []struct {
		name          string
		instrument    market.Instrument
		width, height int
	}{
		{"平安银行", stock, windowWidth, windowHeight},
		{"证券ETF国泰", etf, minWindowWidth, minWindowHeight},
	} {
		view.SetSize(tc.width, tc.height)
		if err := view.RightClick(tc.name); err != nil {
			t.Fatal(err)
		}
		if err := view.ChooseMenuItem("新增成交"); err != nil {
			t.Fatal(err)
		}
		if code, ok := view.AccessByRole(ui.RoleComboBox, tradeSecurityLabel); !ok || code.Value != tc.instrument.Code {
			t.Fatalf("new trade did not prefill %s: %+v", tc.name, code)
		}
		security := a.resolveTradeSecurity(a.localTradeSecurities())
		if security.Instrument != tc.instrument || security.name != tc.name {
			t.Fatalf("wrong security for new trade: %+v, want %s (%+v)", security, tc.name, tc.instrument)
		}
		requireSide(buyLabel)
		click("取消")
	}
	watchPath := filepath.Join(dir, "watch.json")
	watch, err := market.OpenWatch(watchPath)
	if err != nil {
		t.Fatal(err)
	}
	defer watch.Close()
	for _, favorite := range []market.Stock{
		{Code: stock.Code, Exchange: "SZ", Name: "平安银行自选"},
		{Code: etf.Code + ".SH", Exchange: "SH", Name: "证券ETF自选"},
		{Code: "159915", Exchange: "SZ", Name: "创业板ETF"},
		{Code: "00700.HK", Exchange: "HK", Name: "腾讯控股", Currency: "HKD"},
	} {
		if err := watch.Update(market.WatchEntry{Stock: favorite, Favorite: true}); err != nil {
			t.Fatal(err)
		}
	}
	if err := watch.Close(); err != nil {
		t.Fatal(err)
	}
	a.market.watch, err = market.OpenWatch(watchPath)
	if err != nil {
		t.Fatal(err)
	}
	defer a.market.watch.Close()
	view.SetSize(minWindowWidth, minWindowHeight)
	click("新增成交")
	click(tradeQuickPickLabel)
	var picks int
	for _, node := range view.AccessAll() {
		if node.Role == ui.RoleMenuItem {
			picks++
		}
	}
	if picks != 4 {
		t.Fatalf("expected four distinct securities, got %d: %q", picks, view.Texts())
	}
	requireText("平安银行 · 000001")
	requireText("证券ETF国泰 · 512880")
	requireText("腾讯控股 · 00700.HK")
	click("腾讯控股 · 00700.HK")
	if _, ok := view.AccessByRole(ui.RoleTextField, "成交价（港元）"); !ok {
		t.Fatal("the favorite should carry its currency into the trade")
	}
	click(tradeQuickPickLabel)
	click("创业板ETF · 159915")
	if field, ok := view.AccessByRole(ui.RoleComboBox, tradeSecurityLabel); !ok || field.Value != "159915" {
		t.Fatalf("selecting a favorite ETF should fill the security code: %+v", field)
	}
	if _, ok := view.AccessByRole(ui.RoleTextField, "证券简称"); !ok {
		t.Fatal("the favorite must be recognized as an ETF")
	}
	click(sellLabel)
	requireSide(sellLabel)
	fill(tradeSecurityLabel, etf.Code)
	fill("证券简称", "证券ETF")
	fill("数量（股 / 份）", "25")
	fill("成交价（元）", "0.75")
	click("保存成交")
	requireText("75")

	view.SetSize(windowWidth, windowHeight)
	click("成交记录")
	if view.HasText("修改") || view.HasText("删除") {
		t.Fatalf("toolbar should not expose top-level edit/delete actions: %q", view.Texts())
	}
	firstAction := a.portfolio.tradeActionLabel(ledger.Trades()[0])
	click(firstAction)
	click("修改")
	view.SetSize(minWindowWidth, minWindowHeight)
	if at, ok := view.AccessByRole(ui.RoleTextField, "成交时间（北京时间）"); !ok || at.Value != firstTradeTime.In(market.Beijing).Format(time.DateTime) {
		t.Fatalf("editing must start with the recorded time: %+v", at)
	}
	if fee, ok := view.AccessByRole(ui.RoleTextField, "手续费（元）"); !ok || fee.Value != "2.50" {
		t.Fatalf("editing must start with the recorded fee: %+v", fee)
	}
	fill("数量（股 / 份）", "80")
	click("保存成交")
	trades = ledger.Trades()
	if len(trades) != 3 || trades[0].Instrument != stock || trades[0].Quantity != 80 || !trades[0].At.Equal(firstTradeTime) ||
		trades[1].Instrument != etf || trades[1].Name != "证券ETF国泰" || trades[2].Name != "证券ETF" {
		t.Fatalf("modified trades = %+v", trades)
	}
	if trades[0].Fee != 25_000 || trades[1].Fee != 700 || trades[2].Fee != 200 {
		t.Fatalf("wrong fees after changing the rate and editing the original trade: %+v", trades)
	}
	historyTable, ok := view.AccessByRole(ui.RoleTable, "成交记录")
	if !ok {
		t.Fatal("missing trade history table")
	}
	view.Scroll(historyTable.Bounds.X+historyTable.Bounds.W/2, historyTable.Bounds.Y+historyTable.Bounds.H/2, 240, 0)
	if actionBtn, ok := view.AccessByRole(ui.RoleMenuButton, a.portfolio.tradeActionLabel(trades[2])); !ok || actionBtn.Offscreen ||
		actionBtn.Bounds.X+actionBtn.Bounds.W > minWindowWidth || actionBtn.Bounds.Y+actionBtn.Bounds.H > minWindowHeight {
		t.Fatalf("row action button is unreachable at minimum window size: %+v", actionBtn)
	}
	click(a.portfolio.tradeActionLabel(trades[2]))
	requireText("修改")
	requireText("删除")
	view.Key(0, ui.KeyEscape)
	view.SetSize(windowWidth, windowHeight)
	click(a.portfolio.tradeActionLabel(trades[0]))
	click("删除")
	click("取消")
	if len(ledger.Trades()) != 3 {
		t.Fatal("cancel deleted a trade")
	}
	click(a.portfolio.tradeActionLabel(trades[0]))
	click("删除")
	view.Key(0, ui.KeyEscape)
	if len(ledger.Trades()) != 3 {
		t.Fatal("escape deleted a trade")
	}
	click(a.portfolio.tradeActionLabel(trades[0]))
	click("删除")
	click("确认删除")
	trades = ledger.Trades()
	if len(trades) != 2 || trades[0].Instrument != etf || trades[1].Side != portfolio.Sell {
		t.Fatalf("remaining trades = %+v", trades)
	}
	click("返回持仓")
	requireText("证券ETF")
	click("行情")
	requireText("沪深港行情")
}

func TestPortfolioTotalProfitColumn(t *testing.T) {
	dir := t.TempDir()
	ledger, err := portfolio.Open(filepath.Join(dir, "trades.json"))
	if err != nil {
		t.Fatal(err)
	}
	defer ledger.Close()
	stock := market.Instrument{Kind: market.StockKind, Code: "000001"}
	etf := market.Instrument{Kind: market.ETFKind, Code: "512880"}
	unquoted := market.Instrument{Kind: market.StockKind, Code: "601288"}
	now := time.Now().In(market.Beijing)
	prior := now.AddDate(0, 0, -2)
	for _, trade := range []portfolio.Trade{
		{Instrument: stock, Name: "平安银行", At: prior.AddDate(0, 0, -1), Side: portfolio.Buy, Quantity: 1, Price: 100_000},
		{Instrument: stock, At: prior.AddDate(0, 0, -1).Add(time.Minute), Side: portfolio.Sell, Quantity: 1, Price: 200_000},
		{Instrument: stock, Name: "平安银行", At: prior, Side: portfolio.Buy, Quantity: 10, Price: 100_000, Fee: 10_000},
		{Instrument: stock, At: prior.Add(time.Minute), Side: portfolio.Sell, Quantity: 5, Price: 120_000, Fee: 10_000},
		{Instrument: etf, Name: "证券ETF", At: prior, Side: portfolio.Buy, Quantity: 20, Price: 100_000},
		{Instrument: unquoted, Name: "农业银行", At: prior, Side: portfolio.Buy, Quantity: 10, Price: 100_000},
	} {
		if err := ledger.Upsert(trade); err != nil {
			t.Fatal(err)
		}
	}
	a := &app{
		ctx:      t.Context(),
		tab:      portfolioTab,
		settings: appSettings{path: filepath.Join(dir, "settings.json")},
		portfolio: portfolioPage{
			ledger: ledger,
			quotes: map[market.Instrument]market.Quote{
				stock: {Last: market.MinuteQuote{At: now, Price: 220_000}},
				etf:   {Last: market.MinuteQuote{At: now, Price: 95_000}},
			},
		},
	}
	view := ui.NewTester(a.view, windowWidth, windowHeight)
	for _, order := range [][2]string{{"证券ETF", "平安银行"}, {"平安银行", "证券ETF"}} {
		if err := view.Click("总收益"); err != nil {
			t.Fatal(err)
		}
		first, firstOK := view.Find(order[0])
		second, secondOK := view.Find(order[1])
		missing, missingOK := view.Find("农业银行")
		if !firstOK || !secondOK || !missingOK || first.Y >= second.Y || second.Y >= missing.Y {
			t.Fatalf("expected %v followed by the unquoted position: %q", order, view.Texts())
		}
	}
	for _, size := range [][2]int{{windowWidth, windowHeight}, {minWindowWidth, minWindowHeight}} {
		view.SetSize(size[0], size[1])
		table, tableOK := view.AccessByRole(ui.RoleTable, "持仓明细")
		header, ok := view.AccessByRole(ui.RoleColumnHeader, "总收益")
		amount, shown := view.Find("+78.00")
		if !tableOK || !ok || !shown || header.Bounds.X+header.Bounds.W > table.Bounds.X+table.Bounds.W ||
			amount.X < header.Bounds.X || amount.X+amount.W > header.Bounds.X+header.Bounds.W || amount.Y+amount.H > table.Bounds.Y+table.Bounds.H {
			t.Fatalf("total profit is outside its column or window at %v: header=%+v, amount=%+v", size, header.Bounds, amount)
		}
	}
	table, ok := view.AccessByRole(ui.RoleTable, "持仓明细")
	if !ok {
		t.Fatal("missing holdings table")
	}
	view.Scroll(table.Bounds.X+table.Bounds.W/2, table.Bounds.Y+table.Bounds.H/2, 400, 0)
	lastHeader, ok := view.AccessByRole(ui.RoleColumnHeader, "仓位比")
	if !ok || lastHeader.Bounds.X+lastHeader.Bounds.W > minWindowWidth {
		t.Fatalf("the final column is unreachable at minimum width: %+v", lastHeader.Bounds)
	}

	view.SetSize(windowWidth, windowHeight)
	click := func(label string) {
		t.Helper()
		if err := view.Click(label); err != nil {
			t.Fatalf("click %q: %v\n%q", label, err, view.Texts())
		}
	}
	fill := func(label, text string) {
		t.Helper()
		field, ok := view.AccessByRole(ui.RoleTextField, label)
		if !ok {
			t.Fatalf("missing field %q", label)
		}
		view.ClickAt(field.Bounds.X+field.Bounds.W/2, field.Bounds.Y+field.Bounds.H/2)
		view.Key(ui.Cmd, ui.KeyA)
		view.Type(text)
	}
	click("成交记录")
	click("新增成交")
	click(tradeQuickPickLabel)
	click("平安银行 · 000001")
	click(sellLabel)
	fill("数量（股 / 份）", "2")
	fill("成交价（元）", "25")
	click("保存成交")
	click("返回持仓")
	if !view.HasText("+84.00") || view.HasText("+78.00") {
		t.Fatalf("total profit did not recalculate after adding trade: %q", view.Texts())
	}

	var priorSell portfolio.Trade
	for _, trade := range ledger.Trades() {
		if trade.Instrument == stock && trade.Side == portfolio.Sell && trade.Quantity == 5 {
			priorSell = trade
			break
		}
	}
	click("成交记录")
	click(a.portfolio.tradeActionLabel(priorSell))
	click("删除")
	click("确认删除")
	click("返回持仓")
	if !view.HasText("+135.00") || view.HasText("+84.00") {
		t.Fatalf("total profit did not recalculate after deleting trade: %q", view.Texts())
	}
}

func TestPortfolioOpensHoldingDetail(t *testing.T) {
	ledger, err := portfolio.Open(filepath.Join(t.TempDir(), "trades.json"))
	if err != nil {
		t.Fatal(err)
	}
	defer ledger.Close()
	positions := []struct {
		stock         market.Stock
		width, height int
	}{
		{market.Stock{Code: "000001", Name: "平安银行", Exchange: "SZ"}, windowWidth, windowHeight},
		{market.Stock{Code: "00700.HK", Name: "腾讯控股", Exchange: "HK", Currency: "HKD"}, minWindowWidth, minWindowHeight},
	}
	for _, tc := range positions {
		if err := ledger.Upsert(portfolio.Trade{
			Instrument: tc.stock.Instrument(), Name: tc.stock.Name, At: time.Now().Add(-time.Hour),
			Side: portfolio.Buy, Quantity: 100, Price: 100_000,
		}); err != nil {
			t.Fatal(err)
		}
	}
	a := &app{ctx: t.Context(), tab: portfolioTab, settings: appSettings{path: filepath.Join(t.TempDir(), "settings.json")}, portfolio: portfolioPage{ledger: ledger}}
	view := ui.NewTester(a.view, windowWidth, windowHeight)
	for _, tc := range positions {
		t.Run(tc.stock.Code, func(t *testing.T) {
			click := func(label string) {
				t.Helper()
				if err := view.Click(label); err != nil {
					t.Fatal(err)
				}
			}
			requireDetail := func() {
				t.Helper()
				_, codeShown := view.AccessByRole(ui.RoleButton, "复制股票代码 "+tc.stock.Code)
				if a.tab != portfolioTab || !codeShown || !view.HasText(tc.stock.Name) || !view.HasText("行情走势") {
					t.Fatalf("holding did not open its detail: %q", view.Texts())
				}
				if tc.stock.Currency == "HKD" && !view.HasText("最新价（港元）") {
					t.Fatalf("the detail lost the trading currency: %q", view.Texts())
				}
			}
			currency := tc.stock.Instrument().CurrencyCode()
			a.portfolio.currency = currency
			view.SetSize(tc.width, tc.height)
			view.Frame()
			click("证券 / 市值")
			order := a.portfolio.sort
			click(tc.stock.Name)
			requireDetail()
			click("返回")
			row, ok := view.AccessByRole(ui.RoleRow, tc.stock.Name+" · "+tc.stock.Code)
			if !ok || !row.Focused || !view.HasText("持仓概览") || a.portfolio.currency != currency || a.portfolio.sort != order {
				t.Fatalf("holding row present=%v focused=%v, currency=%q, order=%+v (want %+v)",
					ok, row.Focused, a.portfolio.currency, a.portfolio.sort, order)
			}
			checkRowBg := func(state string) {
				t.Helper()
				img := view.Image()
				got := img.RGBAAt(int(row.Bounds.X)+2, int(row.Bounds.Y)+2)
				want := portfolioTheme.table
				if got.R != want.R || got.G != want.G || got.B != want.B {
					t.Fatalf("selected holding row background (%s) = #%02X%02X%02X, want table surface #%02X%02X%02X",
						state, got.R, got.G, got.B, want.R, want.G, want.B)
				}
			}
			checkRowBg("active")
			view.SetWindowActive(false)
			checkRowBg("inactive")
			view.SetWindowActive(true)
			view.ClickAt(row.Bounds.X+2, row.Bounds.Y+2)
			checkRowBg("clicked padding")
			view.Key(0, ui.KeyEnter)
			requireDetail()
			click("返回")
		})
	}
}

func TestTradeUsesSecurityKindWithoutCatalog(t *testing.T) {
	dir := t.TempDir()
	ledger, err := portfolio.Open(filepath.Join(dir, "trades.json"))
	if err != nil {
		t.Fatal(err)
	}
	defer ledger.Close()
	a := &app{settings: appSettings{path: filepath.Join(dir, "settings.json")}, portfolio: portfolioPage{ledger: ledger}}
	hkETF := market.Instrument{Kind: market.ETFKind, Code: "02800.HK", Currency: "HKD"}
	for _, side := range []portfolio.Side{portfolio.Buy, portfolio.Sell} {
		if err := ledger.Upsert(portfolio.Trade{Instrument: hkETF, Name: "盈富基金", Side: side,
			At: time.Now().Add(-48 * time.Hour), Quantity: 100, Price: 100_000}); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		input string
		want  market.Instrument
	}{
		{" 512880.sh ", market.Instrument{Kind: market.ETFKind, Code: "512880"}},
		{"159915", market.Instrument{Kind: market.ETFKind, Code: "159915"}},
		{"600030.SH", market.Instrument{Kind: market.StockKind, Code: "600030"}},
		{"2800.HK", hkETF},
	} {
		a.portfolio.editTrade(portfolio.Trade{})
		a.portfolio.form.code = tc.input
		a.portfolio.form.quantity, a.portfolio.form.price = "100", "10"
		if !a.saveTrade() {
			t.Fatalf("save %q: %s", tc.input, a.portfolio.form.err)
		}
		trades := ledger.Trades()
		if trade := trades[len(trades)-1]; trade.Instrument != tc.want {
			t.Fatalf("%q saved as %+v, want %+v", tc.input, trade.Instrument, tc.want)
		}
	}
	a.portfolio.editTrade(portfolio.Trade{})
	a.portfolio.form.code = "900901"
	a.portfolio.form.quantity, a.portfolio.form.price = "100", "10"
	if a.saveTrade() || a.portfolio.form.err != "请输入有效的 A 股、港股或场内 ETF 代码" {
		t.Fatalf("out-of-scope B share was accepted: %s", a.portfolio.form.err)
	}
}

func TestNewTradeUsesTimeOfSave(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		dir := t.TempDir()
		ledger, err := portfolio.Open(filepath.Join(dir, "trades.json"))
		if err != nil {
			t.Fatal(err)
		}
		defer ledger.Close()
		a := &app{settings: appSettings{path: filepath.Join(dir, "settings.json")}, portfolio: portfolioPage{ledger: ledger}}
		a.portfolio.editTrade(portfolio.Trade{Instrument: market.Instrument{Kind: market.StockKind, Code: "000001"}})
		a.portfolio.form.quantity, a.portfolio.form.price = "100", "10"
		time.Sleep(time.Minute)
		savedAt := time.Now()
		if !a.saveTrade() {
			t.Fatal(a.portfolio.form.err)
		}
		if trades := ledger.Trades(); len(trades) != 1 || !trades[0].At.Equal(savedAt) {
			t.Fatalf("expected the time of save %v, got %+v", savedAt, trades)
		}
	})
}

func TestRefreshPreservesLatestQuoteOnFailure(t *testing.T) {
	var page portfolioPage
	stock := market.Instrument{Kind: market.StockKind, Code: "000001"}
	etf := market.Instrument{Kind: market.ETFKind, Code: "512880"}
	now := time.Date(2026, 11, 25, 10, 0, 0, 0, market.Beijing)
	quote := market.Quote{Open: 95_000, Minutes: []market.MinuteQuote{{At: now, Price: 100_000}}}
	page.mergeQuote(stock, quoteResult{quote: quote}, true)
	failed := errors.New("offline")
	page.mergeQuote(stock, quoteResult{err: failed}, true)
	page.mergeQuote(etf, quoteResult{err: failed}, true)
	if latest := page.quotes[stock].Latest(); latest.Price != 100_000 || !latest.At.Equal(now) {
		t.Errorf("failed refresh lost quote: %+v", latest)
	}
	if page.quoteErrors[stock] != failed || page.quoteErrors[etf] != failed || page.quotes[etf].Latest().Price != 0 {
		t.Fatalf("failures = %+v, quotes = %+v", page.quoteErrors, page.quotes)
	}
	page.mergeQuote(stock, quoteResult{quote: market.Quote{
		Minutes: []market.MinuteQuote{{At: now.Add(-time.Minute), Price: 90_000}},
	}}, true)
	if page.quoteErrors[stock] != nil || page.quotes[stock].Latest().Price != 100_000 {
		t.Errorf("older success replaced latest quote: %+v", page.quotes[stock])
	}
	page.mergeQuote(stock, quoteResult{quote: market.Quote{
		Last: market.MinuteQuote{At: now.Add(time.Minute), Price: 101_000},
	}}, true)
	if got := page.quotes[stock]; got.Open != quote.Open || got.Latest().Price != 101_000 {
		t.Errorf("same-day update did not retain the opening price: %+v", got)
	}
	page.mergeQuote(stock, quoteResult{quote: market.Quote{
		Last: market.MinuteQuote{At: now.AddDate(0, 0, 1), Price: 102_000},
	}}, true)
	if got := page.quotes[stock]; got.Open != 0 || got.Latest().Price != 102_000 {
		t.Errorf("next-day update kept the old opening price: %+v", got)
	}
}

func TestPortfolioIntradaySplitColor(t *testing.T) {
	ledger, err := portfolio.Open(filepath.Join(t.TempDir(), "trades.json"))
	if err != nil {
		t.Fatal(err)
	}
	defer ledger.Close()
	day := time.Date(2026, 11, 25, 0, 0, 0, 0, market.Beijing)
	at := func(h, m int) time.Time {
		return time.Date(day.Year(), day.Month(), day.Day(), h, m, 0, 0, market.Beijing)
	}

	cross := market.Instrument{Kind: market.StockKind, Code: "000001"}
	singleUp := market.Instrument{Kind: market.StockKind, Code: "600030"}
	singleDown := market.Instrument{Kind: market.StockKind, Code: "601288"}
	flat := market.Instrument{Kind: market.StockKind, Code: "600519"}
	for _, tc := range []struct {
		inst market.Instrument
		name string
		qty  int64
	}{
		{cross, "平安银行", 400},
		{singleUp, "中信证券", 300},
		{singleDown, "农业银行", 200},
		{flat, "贵州茅台", 100},
	} {
		if err := ledger.Upsert(portfolio.Trade{
			Instrument: tc.inst, Name: tc.name, At: day.AddDate(0, 0, -1),
			Side: portfolio.Buy, Quantity: tc.qty, Price: 100_000,
		}); err != nil {
			t.Fatal(err)
		}
	}
	a := &app{ctx: t.Context(), tab: portfolioTab, portfolio: portfolioPage{
		ledger: ledger, selected: -1,
		quotes: map[market.Instrument]market.Quote{
			cross: {PreviousClose: 100_000, Minutes: []market.MinuteQuote{
				{At: at(9, 30), Price: 90_000},
				{At: at(11, 0), Price: 110_000},
				{At: at(14, 0), Price: 90_000},
				{At: at(15, 0), Price: 110_000},
			}},
			singleUp:   {PreviousClose: 100_000, Minutes: []market.MinuteQuote{{At: at(10, 0), Price: 105_000}}},
			singleDown: {PreviousClose: 100_000, Minutes: []market.MinuteQuote{{At: at(10, 0), Price: 95_000}}},
			flat: {PreviousClose: 100_000, Minutes: []market.MinuteQuote{
				{At: at(9, 30), Price: 100_000}, {At: at(15, 0), Price: 100_000},
			}},
		},
	}}
	view := ui.NewTester(a.view, windowWidth, windowHeight)
	countColors := func(bounds ui.Rect, yMin, yMax int) (red, green int) {
		img := view.Image()
		x0, x1 := int(bounds.X), int(bounds.X+bounds.W)
		for y := yMin; y < yMax; y++ {
			for x := x0; x < x1; x++ {
				px := img.RGBAAt(x, y)
				if int(px.R)-int(px.G) > 50 {
					red++
				}
				if int(px.G)-int(px.R) > 40 {
					green++
				}
			}
		}
		return red, green
	}

	for _, size := range [][2]int{{windowWidth, windowHeight}, {minWindowWidth, minWindowHeight}} {
		view.SetSize(size[0], size[1])
		view.Frame()

		box, ok := view.AccessByRole(ui.RoleImage, "000001 分时图")
		if !ok {
			t.Fatalf("missing crossing chart at %v", size)
		}
		mid := int(box.Bounds.Y + box.Bounds.H/2)
		topRed, topGreen := countColors(box.Bounds, int(box.Bounds.Y), mid-2)
		botRed, botGreen := countColors(box.Bounds, mid+2, int(box.Bounds.Y+box.Bounds.H))
		if topRed == 0 || topGreen != 0 || botGreen == 0 || botRed != 0 {
			t.Fatalf("crossing chart colors at %v: above(red=%d, green=%d), below(red=%d, green=%d)",
				size, topRed, topGreen, botRed, botGreen)
		}

		if size[0] == windowWidth {
			upBox, ok := view.AccessByRole(ui.RoleImage, "600030 分时图")
			if !ok {
				t.Fatal("missing single-point gain chart")
			}
			if r, g := countColors(upBox.Bounds, int(upBox.Bounds.Y), int(upBox.Bounds.Y+upBox.Bounds.H)); r == 0 || g != 0 {
				t.Fatalf("single-point above prev close: red=%d, green=%d", r, g)
			}
			downBox, ok := view.AccessByRole(ui.RoleImage, "601288 分时图")
			if !ok {
				t.Fatal("missing single-point loss chart")
			}
			if r, g := countColors(downBox.Bounds, int(downBox.Bounds.Y), int(downBox.Bounds.Y+downBox.Bounds.H)); r != 0 || g == 0 {
				t.Fatalf("single-point below prev close: red=%d, green=%d", r, g)
			}
			flatBox, ok := view.AccessByRole(ui.RoleImage, "600519 分时图")
			if !ok {
				t.Fatal("missing flat chart")
			}
			if r, g := countColors(flatBox.Bounds, int(flatBox.Bounds.Y), int(flatBox.Bounds.Y+flatBox.Bounds.H)); r != 0 || g != 0 {
				t.Fatalf("flat chart on prev close should be neutral: red=%d, green=%d", r, g)
			}
		}
	}
}

func TestTradeHistoryFilter(t *testing.T) {
	dir := t.TempDir()
	ledger, err := portfolio.Open(filepath.Join(dir, "trades.json"))
	if err != nil {
		t.Fatal(err)
	}
	defer ledger.Close()

	base := time.Date(2026, 11, 20, 10, 0, 0, 0, market.Beijing)
	agBank := market.Instrument{Kind: market.StockKind, Code: "601288"}
	cmBank := market.Instrument{Kind: market.StockKind, Code: "600036"}
	tencent := market.Instrument{Kind: market.StockKind, Code: "00700.HK", Currency: "HKD"}
	etf := market.Instrument{Kind: market.ETFKind, Code: "512880"}
	for i, item := range []portfolio.Trade{
		{Instrument: agBank, Side: portfolio.Buy, Quantity: 100, Price: 45_000},
		{Instrument: cmBank, Side: portfolio.Buy, Quantity: 200, Price: 360_000},
		{Instrument: tencent, Name: "腾讯控股", Side: portfolio.Buy, Quantity: 100, Price: 4_100_000},
		{Instrument: etf, Name: "证券ETF国泰", Side: portfolio.Buy, Quantity: 500, Price: 11_200},
	} {
		item.At = base.Add(time.Duration(i) * time.Minute)
		if err := ledger.Upsert(item); err != nil {
			t.Fatal(err)
		}
	}

	a := &app{ctx: t.Context(), tab: portfolioTab, portfolio: portfolioPage{ledger: ledger, selected: -1}}
	a.portfolio.setStockNames([]market.Stock{
		{Code: "601288", Name: "农业银行"},
		{Code: "600036", Name: "招商银行"},
	})
	a.portfolio.revalue(base.Add(time.Hour))
	view := ui.NewTester(a.view, windowWidth, windowHeight)

	click := func(label string) {
		t.Helper()
		if err := view.Click(label); err != nil {
			t.Fatalf("click %q: %v\n%q", label, err, view.Texts())
		}
	}
	setFilter := func(text string) {
		t.Helper()
		field, ok := view.AccessByRole(ui.RoleTextField, tradeHistoryFilterLabel)
		if !ok || field.Bounds.W == 0 || field.Bounds.H == 0 {
			t.Fatalf("missing filter field: %+v", field)
		}
		view.ClickAt(field.Bounds.X+field.Bounds.W/2, field.Bounds.Y+field.Bounds.H/2)
		view.Key(ui.Cmd, ui.KeyA)
		if text == "" {
			view.Key(0, ui.KeyBackspace)
		} else {
			view.Type(text)
		}
	}

	click("成交记录")
	for _, size := range [][2]int{{windowWidth, windowHeight}, {minWindowWidth, minWindowHeight}} {
		view.SetSize(size[0], size[1])
		field, ok := view.AccessByRole(ui.RoleTextField, tradeHistoryFilterLabel)
		if !ok || field.Offscreen || field.Bounds.X+field.Bounds.W > float32(size[0]) || field.Bounds.Y+field.Bounds.H > float32(size[1]) {
			t.Fatalf("filter field unreachable at %v: %+v", size, field)
		}
		for _, btnLabel := range []string{"返回持仓", "新增成交"} {
			btn, ok := view.AccessByRole(ui.RoleButton, btnLabel)
			if !ok || btn.Offscreen || btn.Bounds.X+btn.Bounds.W > float32(size[0]) || btn.Bounds.Y+btn.Bounds.H > float32(size[1]) {
				t.Fatalf("button %q unreachable at %v: %+v", btnLabel, size, btn)
			}
		}
	}
	view.SetSize(windowWidth, windowHeight)

	cases := []struct {
		query   string
		status  string
		present []string
		absent  []string
	}{
		{
			query:   "601",
			status:  "共 1 条匹配成交",
			present: []string{"农业银行 · 601288"},
			absent:  []string{"招商银行 · 600036", "腾讯控股 · 00700.HK", "证券ETF国泰 · 512880"},
		},
		{
			query:   "700",
			status:  "共 1 条匹配成交",
			present: []string{"腾讯控股 · 00700.HK"},
			absent:  []string{"农业银行 · 601288", "招商银行 · 600036"},
		},
		{
			query:   " etf ",
			status:  "共 1 条匹配成交",
			present: []string{"证券ETF国泰 · 512880"},
			absent:  []string{"农业银行 · 601288", "腾讯控股 · 00700.HK"},
		},
		{
			query:   "银行",
			status:  "共 2 条匹配成交",
			present: []string{"农业银行 · 601288", "招商银行 · 600036"},
			absent:  []string{"腾讯控股 · 00700.HK", "证券ETF国泰 · 512880"},
		},
		{
			query:   "农行",
			status:  "共 1 条匹配成交",
			present: []string{"农业银行 · 601288"},
			absent:  []string{"招商银行 · 600036"},
		},
		{
			query:   "证券国泰",
			status:  "共 1 条匹配成交",
			present: []string{"证券ETF国泰 · 512880"},
			absent:  []string{"农业银行 · 601288"},
		},
	}
	for _, tc := range cases {
		setFilter(tc.query)
		if !view.HasText(tc.status) {
			t.Fatalf("query %q: expected status %q in %q", tc.query, tc.status, view.Texts())
		}
		for _, want := range tc.present {
			if !view.HasText(want) {
				t.Fatalf("query %q: missing %q in %q", tc.query, want, view.Texts())
			}
		}
		for _, unwanted := range tc.absent {
			if view.HasText(unwanted) {
				t.Fatalf("query %q: unexpected %q in %q", tc.query, unwanted, view.Texts())
			}
		}
	}

	// Pure-digit non-contiguous query must not match across code digits.
	setFilter("68")
	if !view.HasText("没有匹配的成交记录") || view.HasText("农业银行 · 601288") {
		t.Fatalf("expected empty match state for '68', got %q", view.Texts())
	}

	// Escape clears the active search query and restores all rows.
	view.Key(0, ui.KeyEscape)
	if a.portfolio.historyQuery != "" || !view.HasText("农业银行 · 601288") || !view.HasText("招商银行 · 600036") {
		t.Fatalf("Escape did not clear filter: query=%q, texts=%q", a.portfolio.historyQuery, view.Texts())
	}

	// Filtering to a middle trade and editing/deleting operates on the matched trade ID.
	setFilter("招行")
	var cmTrade portfolio.Trade
	for _, tr := range ledger.Trades() {
		if tr.Instrument == cmBank {
			cmTrade = tr
			break
		}
	}
	view.SetSize(minWindowWidth, minWindowHeight)
	historyTable, ok := view.AccessByRole(ui.RoleTable, "成交记录")
	if !ok {
		t.Fatal("missing filtered trade history table")
	}
	view.Scroll(historyTable.Bounds.X+historyTable.Bounds.W/2, historyTable.Bounds.Y+historyTable.Bounds.H/2, 240, 0)
	click(a.portfolio.tradeActionLabel(cmTrade))
	click("修改")
	qtyField, ok := view.AccessByRole(ui.RoleTextField, "数量（股 / 份）")
	if !ok {
		t.Fatal("missing quantity field in editor")
	}
	view.ClickAt(qtyField.Bounds.X+qtyField.Bounds.W/2, qtyField.Bounds.Y+qtyField.Bounds.H/2)
	view.Key(ui.Cmd, ui.KeyA)
	view.Type("300")
	click("保存成交")
	if a.portfolio.historyQuery != "招行" || !view.HasText("300") {
		t.Fatalf("edit under filter lost query or updated wrong trade: query=%q, texts=%q", a.portfolio.historyQuery, view.Texts())
	}

	view.SetSize(windowWidth, windowHeight)
	for _, tr := range ledger.Trades() {
		if tr.Instrument == cmBank {
			cmTrade = tr
			break
		}
	}
	click(a.portfolio.tradeActionLabel(cmTrade))
	click("删除")
	click("确认删除")
	if len(ledger.Trades()) != 3 || !view.HasText("没有匹配的成交记录") {
		t.Fatalf("delete under filter failed: trades=%+v, texts=%q", ledger.Trades(), view.Texts())
	}

	click("返回持仓")
	click("成交记录")
	if a.portfolio.historyQuery != "" || !view.HasText("农业银行 · 601288") || !view.HasText("腾讯控股 · 00700.HK") {
		t.Fatalf("re-entering trade history should reset filter: query=%q, texts=%q", a.portfolio.historyQuery, view.Texts())
	}
}

func TestHoldingsAndFavoritesContextMenus(t *testing.T) {
	dir := t.TempDir()
	ledger, err := portfolio.Open(filepath.Join(dir, "trades.json"))
	if err != nil {
		t.Fatal(err)
	}
	defer ledger.Close()
	watch, err := market.OpenWatch(filepath.Join(dir, "watch.json"))
	if err != nil {
		t.Fatal(err)
	}
	defer watch.Close()
	settings := appSettings{path: filepath.Join(dir, "settings.json")}
	rate, err := portfolio.ParseFeeRate("0.025")
	if err != nil {
		t.Fatal(err)
	}
	if err := settings.saveFile(settingsFile{FeeRate: rate.String()}); err != nil {
		t.Fatal(err)
	}

	now := time.Now().In(market.Beijing).Truncate(time.Minute)
	pingan := market.Stock{Code: "000001", Name: "平安银行", Exchange: "SZ"}
	etf := market.Stock{Code: "512880", Name: "证券ETF国泰", Exchange: "SH"}
	hkd := market.Stock{Code: "00700.HK", Name: "腾讯控股", Exchange: "HK", Listed: "2004-06-16", Currency: "HKD"}
	fav := market.Stock{Code: "600000", Name: "浦发银行", Exchange: "SH"}

	for _, tr := range []portfolio.Trade{
		{Instrument: pingan.Instrument(), Name: pingan.Name, Side: portfolio.Buy, At: now.AddDate(0, 0, -2), Quantity: 100, Price: 100_000},
		{Instrument: etf.Instrument(), Name: etf.Name, Side: portfolio.Buy, At: now.AddDate(0, 0, -2), Quantity: 200, Price: 8_000},
		{Instrument: hkd.Instrument(), Name: hkd.Name, Side: portfolio.Buy, At: now.AddDate(0, 0, -2), Quantity: 100, Price: 4_000_000},
	} {
		if err := ledger.Upsert(tr); err != nil {
			t.Fatal(err)
		}
	}
	for _, entry := range []market.WatchEntry{
		{Stock: fav, Favorite: true, Rules: [2]market.PriceAlert{{Target: 115_000}}},
		{Stock: etf, Favorite: true},
		{Stock: hkd, Favorite: true, Rules: [2]market.PriceAlert{{Target: 4_205_000}}},
	} {
		if err := watch.Update(entry); err != nil {
			t.Fatal(err)
		}
	}

	a := &app{
		ctx:      t.Context(),
		tab:      portfolioTab,
		settings: settings,
		market:   marketPage{watch: watch},
		portfolio: portfolioPage{
			ledger: ledger, selected: -1,
			quotes: map[market.Instrument]market.Quote{
				pingan.Instrument(): {PreviousClose: 100_000, Open: 101_000, Last: market.MinuteQuote{Price: 105_000, At: now}},
				etf.Instrument():    {PreviousClose: 8_000, Open: 8_100, Last: market.MinuteQuote{Price: 8_200, At: now}},
				hkd.Instrument():    {PreviousClose: 4_000_000, Open: 4_050_000, Last: market.MinuteQuote{Price: 4_100_000, At: now}},
			},
		},
	}
	a.portfolio.revalue(now)

	view := ui.NewTester(a.view, windowWidth, windowHeight)
	click := func(label string) {
		t.Helper()
		if err := view.Click(label); err != nil {
			t.Fatalf("click %q: %v\n%q", label, err, view.Texts())
		}
	}
	fill := func(label, text string) {
		t.Helper()
		field, ok := view.AccessByRole(ui.RoleTextField, label)
		if !ok || field.Bounds.W == 0 || field.Bounds.H == 0 {
			t.Fatalf("field %q not visible in %q", label, view.Texts())
		}
		view.ClickAt(field.Bounds.X+field.Bounds.W/2, field.Bounds.Y+field.Bounds.H/2)
		view.Key(ui.Cmd, ui.KeyA)
		view.Type(text)
	}
	requireButtonsVisible := func(size [2]int, labels ...string) {
		t.Helper()
		for _, label := range labels {
			btn, ok := view.AccessByRole(ui.RoleButton, label)
			if !ok || btn.Offscreen || btn.Bounds.Y+btn.Bounds.H > float32(size[1]) {
				t.Fatalf("button %q out of bounds at %v: %+v", label, size, btn)
			}
		}
	}

	// Holdings list: right-click menu offers 新增成交 and 提醒; alert modal stays on holdings list.
	for _, size := range [][2]int{{windowWidth, windowHeight}, {minWindowWidth, minWindowHeight}} {
		view.SetSize(size[0], size[1])
		if err := view.RightClick(pingan.Name); err != nil {
			t.Fatalf("right click %s at %v: %v", pingan.Name, size, err)
		}
		if got := view.Menu(); !slices.Equal(got, []string{"新增成交", "提醒"}) {
			t.Fatalf("holdings menu at %v = %v, want [新增成交 提醒]", size, got)
		}
		if err := view.ChooseMenuItem("提醒"); err != nil {
			t.Fatal(err)
		}
		if a.tab != portfolioTab || a.portfolio.positions.detail != nil || !a.portfolio.positions.alerts.editingAlerts {
			t.Fatalf("holdings alert did not open modal in place: tab=%d detail=%v alerts=%+v",
				a.tab, a.portfolio.positions.detail, a.portfolio.positions.alerts)
		}
		if !view.HasText("价格提醒") || !view.HasText("平安银行 · 000001") || !view.HasText("涨到（元）") {
			t.Fatalf("holdings alert modal missing expected labels at %v: %q", size, view.Texts())
		}
		requireButtonsVisible(size, "取消", "保存")
		view.Key(0, ui.KeyEscape)
		if a.portfolio.positions.alerts.editingAlerts || a.portfolio.positions.detail != nil {
			t.Fatal("Escape did not close holdings alert modal in place")
		}
	}

	view.SetSize(windowWidth, windowHeight)
	if err := view.RightClick(pingan.Name); err != nil {
		t.Fatal(err)
	}
	if err := view.ChooseMenuItem("提醒"); err != nil {
		t.Fatal(err)
	}
	a.portfolio.positions.alerts.alertInput[market.AlertAbove] = "0"
	view.Frame()
	click("保存")
	if !a.portfolio.positions.alerts.editingAlerts || a.portfolio.positions.alerts.alertFormError == "" {
		t.Fatal("invalid holding alert price should stay open with error")
	}
	a.portfolio.positions.alerts.alertInput[market.AlertAbove] = "12.50"
	a.portfolio.positions.alerts.openAlertInput[market.AlertAbove] = "4.5"
	view.Frame()
	click("保存")
	entry := watch.Entry(pingan.Code)
	if a.portfolio.positions.alerts.editingAlerts || !view.HasText("已保存提醒") ||
		entry.Favorite || entry.Rules[market.AlertAbove].Target != 125_000 || entry.OpenRules[market.AlertAbove].Target != 45_000 {
		t.Fatalf("holding alert save failed: editing=%v entry=%+v texts=%q",
			a.portfolio.positions.alerts.editingAlerts, entry, view.Texts())
	}

	// Holdings HKD row: prefill 4-decimal price, preserve Favorite & Listed, and support trade modal.
	click("CNY")
	click("HKD")
	if err := view.RightClick(hkd.Name); err != nil {
		t.Fatal(err)
	}
	if err := view.ChooseMenuItem("提醒"); err != nil {
		t.Fatal(err)
	}
	if a.portfolio.positions.alerts.alertInput[market.AlertAbove] != "420.5000" || !view.HasText("涨到（港元）") {
		t.Fatalf("HK holding alert did not prefill: input=%q texts=%q", a.portfolio.positions.alerts.alertInput, view.Texts())
	}
	a.portfolio.positions.alerts.alertInput[market.AlertAbove] = "430.125"
	view.Frame()
	click("保存")
	hkEntry := watch.Entry(hkd.Code)
	if !hkEntry.Favorite || hkEntry.Stock.Listed != hkd.Listed || hkEntry.Rules[market.AlertAbove].Target != 4_301_250 {
		t.Fatalf("HK holding alert did not preserve favorite metadata or save price: %+v", hkEntry)
	}
	if err := view.RightClick(hkd.Name); err != nil {
		t.Fatal(err)
	}
	if err := view.ChooseMenuItem("新增成交"); err != nil {
		t.Fatal(err)
	}
	if _, ok := view.AccessByRole(ui.RoleTextField, "成交价（港元）"); !ok || a.portfolio.form.code != hkd.Code {
		t.Fatalf("HK holding trade modal wrong defaults: form=%+v texts=%q", a.portfolio.form, view.Texts())
	}
	click("取消")

	// resetMainOverlays closes list alert modals, and watchError surfaces cleanly.
	click("HKD")
	click("CNY")
	if err := view.RightClick(etf.Name); err != nil {
		t.Fatal(err)
	}
	if err := view.ChooseMenuItem("提醒"); err != nil {
		t.Fatal(err)
	}
	if !a.portfolio.positions.alerts.editingAlerts || !view.HasText("证券ETF国泰 · 512880") {
		t.Fatalf("ETF holding alert did not open: %q", view.Texts())
	}
	a.resetMainOverlays()
	view.Frame()
	if a.portfolio.positions.alerts.editingAlerts {
		t.Fatal("resetMainOverlays did not close holdings alert modal")
	}
	a.market.watchError = errors.New("无法读取自选和提醒")
	if err := view.RightClick(pingan.Name); err != nil {
		t.Fatal(err)
	}
	if err := view.ChooseMenuItem("提醒"); err != nil {
		t.Fatal(err)
	}
	if a.portfolio.positions.alerts.editingAlerts || !view.HasText("无法读取自选和提醒") {
		t.Fatalf("watch error not shown on holdings list: editing=%v texts=%q", a.portfolio.positions.alerts.editingAlerts, view.Texts())
	}
	a.market.watchError = nil

	// Favorites list: right-click menu offers 新增成交, 提醒, and 删除; trade and alert modals open in place at both window sizes.
	click("自选")
	for _, size := range [][2]int{{windowWidth, windowHeight}, {minWindowWidth, minWindowHeight}} {
		view.SetSize(size[0], size[1])
		if err := view.RightClick(fav.Name); err != nil {
			t.Fatalf("right click favorite %s at %v: %v", fav.Name, size, err)
		}
		if got := view.Menu(); !slices.Equal(got, []string{"新增成交", "提醒", "删除"}) {
			t.Fatalf("favorites menu at %v = %v, want [新增成交 提醒 删除]", size, got)
		}
		if err := view.ChooseMenuItem("提醒"); err != nil {
			t.Fatal(err)
		}
		if a.tab != favoritesTab || a.favorites.detail != nil || !a.favorites.alerts.editingAlerts ||
			a.favorites.alerts.alertInput[market.AlertAbove] != "11.50" {
			t.Fatalf("favorite alert did not open modal in place at %v: tab=%d detail=%v alerts=%+v",
				size, a.tab, a.favorites.detail, a.favorites.alerts)
		}
		if !view.HasText("价格提醒") || !view.HasText("浦发银行 · 600000") {
			t.Fatalf("favorite alert modal missing labels at %v: %q", size, view.Texts())
		}
		requireButtonsVisible(size, "取消", "保存")
		click("取消")

		if err := view.RightClick(fav.Name); err != nil {
			t.Fatal(err)
		}
		if err := view.ChooseMenuItem("新增成交"); err != nil {
			t.Fatal(err)
		}
		if a.tab != favoritesTab || a.favorites.detail != nil || !a.portfolio.editing ||
			a.portfolio.form.code != fav.Code || a.portfolio.form.side != portfolio.Buy {
			t.Fatalf("favorite trade modal did not open in place at %v: tab=%d detail=%v editing=%v form=%+v",
				size, a.tab, a.favorites.detail, a.portfolio.editing, a.portfolio.form)
		}
		requireButtonsVisible(size, "取消", "保存成交")
		view.Key(0, ui.KeyEscape)
		if a.portfolio.editing || a.tab != favoritesTab {
			t.Fatal("Escape did not close favorite trade modal in place")
		}
	}

	// Favorites alert validation + save preserves Favorite flag.
	view.SetSize(windowWidth, windowHeight)
	if err := view.RightClick(fav.Name); err != nil {
		t.Fatal(err)
	}
	if err := view.ChooseMenuItem("提醒"); err != nil {
		t.Fatal(err)
	}
	a.favorites.alerts.openAlertInput[market.AlertBelow] = "100"
	view.Frame()
	click("保存")
	if !a.favorites.alerts.editingAlerts || a.favorites.alerts.alertFormError == "" {
		t.Fatal("invalid favorite open alert should stay open with error")
	}
	a.favorites.alerts.alertInput[market.AlertAbove] = "12.30"
	a.favorites.alerts.openAlertInput[market.AlertBelow] = "3.5"
	view.Frame()
	click("保存")
	favEntry := watch.Entry(fav.Code)
	if a.favorites.alerts.editingAlerts || !view.HasText("已保存提醒") || !favEntry.Favorite ||
		favEntry.Rules[market.AlertAbove].Target != 123_000 || favEntry.OpenRules[market.AlertBelow].Target != 35_000 {
		t.Fatalf("favorite alert save failed: editing=%v entry=%+v texts=%q", a.favorites.alerts.editingAlerts, favEntry, view.Texts())
	}

	// Favorites trade save works for ETF and HKD without leaving favorites tab, and updates holdings.
	for _, tc := range []struct {
		target     string
		instrument market.Instrument
		priceField string
		price      string
		isETF      bool
	}{
		{etf.Name, etf.Instrument(), "成交价（元）", "0.85", true},
		{hkd.Name, hkd.Instrument(), "成交价（港元）", "410", false},
	} {
		before := len(ledger.Trades())
		if err := view.RightClick(tc.target); err != nil {
			t.Fatalf("right click favorite %s: %v", tc.target, err)
		}
		if err := view.ChooseMenuItem("新增成交"); err != nil {
			t.Fatal(err)
		}
		if _, hasName := view.AccessByRole(ui.RoleTextField, "证券简称"); hasName != tc.isETF {
			t.Fatalf("favorite %s ETF name field=%v, want %v", tc.target, hasName, tc.isETF)
		}
		fill("数量（股 / 份）", "100")
		fill(tc.priceField, tc.price)
		click("保存成交")
		trades := ledger.Trades()
		if a.tab != favoritesTab || a.portfolio.editing || !view.HasText("已保存成交") ||
			len(trades) != before+1 || trades[len(trades)-1].Instrument != tc.instrument {
			t.Fatalf("favorite trade save for %s failed: tab=%d editing=%v trades=%+v texts=%q",
				tc.target, a.tab, a.portfolio.editing, trades, view.Texts())
		}
	}

	// Favorites right-click 删除 removes the stock immediately, preserves alerts, prunes unpinned quotes, and surfaces errors.
	a.menuBar.status = statusBarSettings{Mode: statusBarModePrice, Stocks: [2]market.Stock{etf}}
	a.menuBar.quotes = map[market.Instrument]quoteResult{
		fav.Instrument(): {quote: market.Quote{PreviousClose: 100_000, Last: market.MinuteQuote{Price: 105_000, At: now}}},
		etf.Instrument(): {quote: market.Quote{PreviousClose: 8_000, Last: market.MinuteQuote{Price: 8_200, At: now}}},
	}
	view.SetSize(minWindowWidth, minWindowHeight)
	if err := view.RightClick(fav.Name); err != nil {
		t.Fatal(err)
	}
	if err := view.ChooseMenuItem("删除"); err != nil {
		t.Fatal(err)
	}
	favEntry = watch.Entry(fav.Code)
	if view.HasText(fav.Name) || !view.HasText("已移出自选") || !view.HasText("2 只股票") ||
		favEntry.Favorite || favEntry.Rules[market.AlertAbove].Target != 123_000 || favEntry.OpenRules[market.AlertBelow].Target != 35_000 {
		t.Fatalf("favorite delete failed or lost alerts: entry=%+v texts=%q", favEntry, view.Texts())
	}
	if _, ok := a.menuBar.quotes[fav.Instrument()]; ok {
		t.Fatalf("deleted unpinned favorite quote should be pruned: %+v", a.menuBar.quotes)
	}

	view.SetSize(windowWidth, windowHeight)
	if err := view.RightClick(etf.Name); err != nil {
		t.Fatal(err)
	}
	if err := view.ChooseMenuItem("删除"); err != nil {
		t.Fatal(err)
	}
	if view.HasText(etf.Name) || watch.Entry(etf.Code).Stock.Code != "" {
		t.Fatalf("alertless favorite should be removed completely: entry=%+v texts=%q", watch.Entry(etf.Code), view.Texts())
	}
	if _, ok := a.menuBar.quotes[etf.Instrument()]; !ok {
		t.Fatalf("status-bar pinned quote should remain after favorite delete: %+v", a.menuBar.quotes)
	}

	// Simulate persistence failure and recovery, then delete the last favorite to reach empty state.
	if err := watch.Close(); err != nil {
		t.Fatal(err)
	}
	if err := view.RightClick(hkd.Name); err != nil {
		t.Fatal(err)
	}
	if err := view.ChooseMenuItem("删除"); err != nil {
		t.Fatal(err)
	}
	if !view.HasText("自选文件已关闭") || !view.HasText(hkd.Name) {
		t.Fatalf("failed favorite delete should show error and keep row: %q", view.Texts())
	}
	reopened, err := market.OpenWatch(filepath.Join(dir, "watch.json"))
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if !slices.Equal(reopened.Favorites(), []market.Stock{hkd}) {
		t.Fatalf("reopened favorites = %+v, want [%+v]", reopened.Favorites(), hkd)
	}
	a.market.watch = reopened
	a.favorites.selected = 0
	view.Frame()
	if err := view.RightClick(hkd.Name); err != nil {
		t.Fatal(err)
	}
	if err := view.ChooseMenuItem("删除"); err != nil {
		t.Fatal(err)
	}
	for _, size := range [][2]int{{windowWidth, windowHeight}, {minWindowWidth, minWindowHeight}} {
		view.SetSize(size[0], size[1])
		view.Frame()
		if !view.HasText("暂无自选股票") || view.HasText("自选文件已关闭") || a.favorites.selected != -1 {
			t.Fatalf("empty favorites state at %v failed: selected=%d texts=%q", size, a.favorites.selected, view.Texts())
		}
	}
}

func TestPriceTextNegativeAndZero(t *testing.T) {
	cases := []struct {
		in   *big.Rat
		want string
	}{
		{big.NewRat(-10, 1), "-10"},
		{big.NewRat(-1, 100_000), "0"},
		{big.NewRat(405_084, 10_000), "40.5084"},
	}
	for _, tc := range cases {
		if got := priceText(tc.in); got != tc.want {
			t.Errorf("priceText(%v) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
