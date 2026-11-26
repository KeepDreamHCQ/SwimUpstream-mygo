package main

import (
	"errors"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	"adata/internal/market"
	"adata/internal/portfolio"
	"github.com/egoist/mygo/ui"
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
	a.portfolio.etfs.value = []market.Stock{}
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
	a.portfolio.etfs.value = nil
	fill(tradeSecurityLabel, "证券etf")
	requireText("正在读取证券名单…")
	a.portfolio.etfs.err = errors.New("offline")
	view.Frame()
	requireText("名单加载失败，点击重试")
	a.portfolio.etfs = marketRead[[]market.Stock]{value: []market.Stock{
		{Code: "159841", Name: "证券ETF天弘"}, {Code: etf.Code, Name: "证券ETF国泰"},
	}}
	view.Frame()
	fill(tradeSecurityLabel, "证券")
	stockOption, stockOK := view.AccessByRole(ui.RoleListItem, "中信证券 · 600030")
	etfOption, etfOK := view.AccessByRole(ui.RoleListItem, "证券ETF天弘 · 159841")
	if !stockOK || !etfOK || stockOption.PosInSet >= etfOption.PosInSet {
		t.Fatalf("expected stock before ETF in mixed search: %q", view.Texts())
	}
	fill(tradeSecurityLabel, "证券etf")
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
		amount, shown := view.Find("+68.00")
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
	if !view.HasText("+74.00") || view.HasText("+68.00") {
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
	if !view.HasText("+125.00") || view.HasText("+74.00") {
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
	a := &app{ctx: t.Context(), tab: portfolioTab, portfolio: portfolioPage{ledger: ledger}}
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
	page.mergeQuotes([]market.Instrument{stock}, []quoteResult{{quote: quote}})
	failed := errors.New("offline")
	page.mergeQuotes([]market.Instrument{stock, etf}, []quoteResult{{err: failed}, {err: failed}})
	if latest := page.quotes[stock].Latest(); latest.Price != 100_000 || !latest.At.Equal(now) {
		t.Errorf("failed refresh lost quote: %+v", latest)
	}
	if page.quoteErrors[stock] != failed || page.quoteErrors[etf] != failed || page.quotes[etf].Latest().Price != 0 {
		t.Fatalf("failures = %+v, quotes = %+v", page.quoteErrors, page.quotes)
	}
	page.mergeQuotes([]market.Instrument{stock}, []quoteResult{{quote: market.Quote{
		Minutes: []market.MinuteQuote{{At: now.Add(-time.Minute), Price: 90_000}},
	}}})
	if page.quoteErrors[stock] != nil || page.quotes[stock].Latest().Price != 100_000 {
		t.Errorf("older success replaced latest quote: %+v", page.quotes[stock])
	}
	page.mergeQuotes([]market.Instrument{stock}, []quoteResult{{quote: market.Quote{
		Last: market.MinuteQuote{At: now.Add(time.Minute), Price: 101_000},
	}}})
	if got := page.quotes[stock]; got.Open != quote.Open || got.Latest().Price != 101_000 {
		t.Errorf("same-day update did not retain the opening price: %+v", got)
	}
	page.mergeQuotes([]market.Instrument{stock}, []quoteResult{{quote: market.Quote{
		Last: market.MinuteQuote{At: now.AddDate(0, 0, 1), Price: 102_000},
	}}})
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
	at := func(h, m int) time.Time { return time.Date(day.Year(), day.Month(), day.Day(), h, m, 0, 0, market.Beijing) }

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
