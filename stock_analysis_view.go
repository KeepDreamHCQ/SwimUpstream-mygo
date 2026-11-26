package main

import (
	"fmt"
	"strconv"
	"time"

	"adata/internal/market"
	"github.com/egoist/mygo/ui"
)

func readFeedback[T any](c *ui.Context, label string, slot marketRead[T], retry func()) {
	switch {
	case slot.busy():
		statusLabel(c, "正在加载"+label+"…")
	case slot.err != nil:
		ui.Row(c).FillWidth().AlignItems(ui.Center).Wrap().Gap(spaceSM).Children(func() {
			errorLabel(c, label+"加载失败 · "+slot.err.Error()).MaxWidth(750)
			if secondaryAction(c, "重试").MinHeight(fieldHeight).Label("重试" + label).Clicked() {
				retry()
			}
		})
		if !slot.at.IsZero() {
			statusLabel(c, "上次成功读取 "+slot.at.In(market.Beijing).Format("2006-01-02 15:04")+" 北京时间")
		}
	}
}

func analysisEmpty(c *ui.Context, text string) {
	ui.Column(c).FillWidth().Height(144).Children(func() { emptyPanel(c, text) })
}

func (a *app) analysisTable(c *ui.Context, name string, state *ui.ListState, columns []ui.TableColumn, count int, cell func(int, int)) {
	_, height := c.Size()
	tableHeight := min(max(185, height-375), float32(34+count*33))
	dataTable(c, a.screenTheme(), name, state, columns, count, cell).Height(tableHeight).Grow(0)
}

func analysisCell(c *ui.Context, value string) ui.Element {
	if value == "" {
		value = "—"
	}
	return ui.Text(c, value).FontFeatures("tnum").SingleLine().Ellipsis("…").Tooltip(value)
}

func (a *app) sectorView(c *ui.Context, d *stockDetail) {
	readFeedback(c, "板块", d.sectors, func() { a.loadSectors(d, true) })
	rows := d.sectors.value
	if len(rows) == 0 {
		analysisEmpty(c, "暂无板块数据")
		return
	}
	a.analysisTable(c, "所属板块", &d.tables[sectorSection], []ui.TableColumn{
		{Title: "分类", Width: 100}, {Title: "板块"}, {Title: "代码", Width: 100},
	}, len(rows), func(row, col int) {
		sector := rows[row]
		analysisCell(c, [3]string{sector.Kind, sector.Name, sector.Code}[col])
	})
}

func (a *app) flowView(c *ui.Context, d *stockDetail) {
	readFeedback(c, "资金流向", d.flows, func() { a.loadStockSection(d, true) })
	rows := d.flows.value
	if len(rows) == 0 {
		analysisEmpty(c, "暂无资金流向数据")
		return
	}
	statusLabel(c, fmt.Sprintf("近 %d 个交易日净流入", len(rows)))
	columns := []ui.TableColumn{{Title: "交易日", Width: 106}}
	for _, label := range []string{"主力", "超大单", "大单", "中单", "小单"} {
		columns = append(columns, ui.TableColumn{Title: label, MinWidth: 84, Align: ui.End})
	}
	a.analysisTable(c, "分单净流入", &d.tables[flowSection], columns, len(rows), func(row, col int) {
		item := rows[row]
		if col == 0 {
			analysisCell(c, item.Date)
			return
		}
		value := [5]*float64{item.Main, item.ExtraLarge, item.Large, item.Medium, item.Small}[col-1]
		analysisCell(c, signedMoney(value)).TextColor(numberColor(c, value))
	})
}

func signedMoney(value *float64) string {
	text := compactQuote(value, "元")
	if value != nil && *value > 0 {
		return "+" + text
	}
	return text
}

func (a *app) billboardView(c *ui.Context, d *stockDetail) {
	now := time.Now().In(market.Beijing)
	days := a.market.billboardDays(now)
	if len(days) == 0 {
		if slot := a.market.calendar[now.Year()]; slot != nil {
			readFeedback(c, "交易日历", *slot, func() { a.loadStockSection(d, true) })
		}
		analysisEmpty(c, "暂无可选交易日")
		return
	}
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(spaceSM).Children(func() {
		statusLabel(c, "交易日")
		if ui.Select(c, &d.billDate, days).Label("龙虎榜交易日").MinHeight(fieldHeight).Changed() {
			d.tables[billboardSection], d.seats = ui.ListState{}, ui.ListState{}
			a.loadBillboard(d, now, false)
		}
	})
	slot := d.billboard[d.billDate]
	if slot == nil {
		return
	}
	readFeedback(c, "龙虎榜", *slot, func() { a.loadStockSection(d, true) })
	data := slot.value
	if len(data.Records) == 0 {
		empty := "该交易日暂无榜单数据"
		if data.Published {
			empty = "该交易日未上榜"
		}
		analysisEmpty(c, empty)
		return
	}
	amounts := []ui.TableColumn{
		{Title: "买入额", MinWidth: 100, Align: ui.End},
		{Title: "卖出额", MinWidth: 100, Align: ui.End},
		{Title: "净额", MinWidth: 100, Align: ui.End},
	}
	a.analysisTable(c, "上榜原因", &d.tables[billboardSection],
		append([]ui.TableColumn{{Title: "上榜原因", MinWidth: 165}}, amounts...), len(data.Records), func(row, col int) {
			item := data.Records[row]
			if col == 0 {
				analysisCell(c, item.Reason)
			} else {
				listingAmount(c, item, col-1)
			}
		})
	if data.SeatError != "" {
		statusLabel(c, data.SeatError).TextColor(c.Theme().Warning).Wrap()
	}
	if len(data.Seats) == 0 {
		statusLabel(c, "暂无买卖席位数据")
		return
	}
	a.analysisTable(c, "买卖席位", &d.seats, append([]ui.TableColumn{
		{Title: "买卖席位", MinWidth: 170}, {Title: "上榜原因", MinWidth: 144},
	}, amounts...), len(data.Seats), func(row, col int) {
		item := data.Seats[row]
		switch col {
		case 0:
			analysisCell(c, item.Name)
		case 1:
			analysisCell(c, item.Reason)
		default:
			listingAmount(c, item.Listing, col-2)
		}
	})
}

func listingAmount(c *ui.Context, item market.Listing, col int) {
	value := [3]*float64{item.Buy, item.Sell, item.Net}[col]
	if col == 2 {
		analysisCell(c, signedMoney(value)).TextColor(numberColor(c, value))
	} else {
		analysisCell(c, compactQuote(value, "元"))
	}
}

func (a *app) popularView(c *ui.Context, d *stockDetail) {
	readFeedback(c, "热度排行", d.popular, func() { a.loadStockSection(d, true) })
	rows := d.popular.value
	if len(rows) == 0 {
		analysisEmpty(c, "暂无热度排行数据")
		return
	}
	message := "当前榜单无该股"
	for _, row := range rows {
		if row.Code == d.stock.Code {
			message = fmt.Sprintf("%s第 %d 名", d.stock.Title(), row.Rank)
			break
		}
	}
	statusLabel(c, fmt.Sprintf("同花顺热股 · %s · %s 获取（北京时间）", message, d.popular.at.In(market.Beijing).Format("01-02 15:04")))
	a.analysisTable(c, "同花顺热股百强", &d.tables[popularSection], []ui.TableColumn{
		{Title: "排名", Width: 60, Align: ui.End}, {Title: "股票", MinWidth: 160},
		{Title: "涨跌幅", Width: 100, Align: ui.End}, {Title: "热度", Width: 100, Align: ui.End},
	}, len(rows), func(row, col int) {
		item := rows[row]
		if col == 2 {
			analysisCell(c, scalar(item.Change, "%", true)).TextColor(numberColor(c, item.Change))
			return
		}
		element := analysisCell(c, [4]string{strconv.Itoa(item.Rank), item.Name + "  " + item.Code, "", item.Heat}[col])
		if item.Code == d.stock.Code {
			element.Bold()
		}
	})
}

func (a *app) stockOverview(c *ui.Context, d *stockDetail) {
	readFeedback(c, "财务摘要", d.report, func() { a.loadStockSection(d, true) })
	ui.Column(c).FillWidth().Gap(spaceSM).Padding(spaceMD).Radius(cardRadius).
		Background(c.Theme().Surface).Border(1, c.Theme().Border).Children(func() {
		listed := d.stock.Listed
		if listed == "" {
			listed = "—"
		}
		facts := []stockMetric{{"股票代码", d.stock.Code}, {"交易所", d.stock.Exchange}, {"上市日期", listed}}
		if d.stock.Exchange == "HK" {
			facts = append(facts, stockMetric{"交易币种", d.stock.Currency})
		}
		quoteMetrics(c, facts)
		if r := d.report.value; r != nil {
			if d.stock.Exchange == "HK" {
				for _, statement := range r.Statements {
					statusLabel(c, statement.Title)
					metrics := make([]stockMetric, 0, len(statement.Metrics))
					for _, metric := range statement.Metrics {
						metrics = append(metrics, stockMetric{metric.Name, compactQuote(&metric.Value, metric.Unit)})
					}
					quoteMetrics(c, metrics)
				}
				return
			}
			status := "报告期 " + r.Date
			if r.Notice != "" {
				status += " · 公告 " + r.Notice
			}
			statusLabel(c, status)
			quoteMetrics(c, []stockMetric{
				{"每股收益", scalar(r.EPS, "元", false)}, {"每股净资产", scalar(r.NetAssetsPerShare, "元", false)},
				{"营业收入", compactQuote(r.Revenue, "元")}, {"归母净利润", compactQuote(r.NetIncome, "元")},
				{"净资产收益率", scalar(r.ROE, "%", false)},
			})
		} else if !d.report.busy() {
			statusLabel(c, "暂无财务摘要")
		}
	})
}
