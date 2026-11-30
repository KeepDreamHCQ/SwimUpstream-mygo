package main

import (
	"fmt"
	"math"
	"slices"

	"github.com/egoist/mygo/ui"
	"swimupstream/internal/market"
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

func (a *app) analysisTable(c *ui.Context, name string, state *ui.ListState, columns []ui.TableColumn, count int, cell func(int, int)) ui.Element {
	_, height := c.Size()
	tableHeight := min(max(160, height-375), float32(34+count*33))
	return dataTable(c, a.screenTheme(), name, state, columns, count, cell).Height(tableHeight).Grow(0)
}

func analysisCell(c *ui.Context, value string) ui.Element {
	if value == "" {
		value = "—"
	}
	return ui.Text(c, value).FontFeatures("tnum").SingleLine().Ellipsis("…").Tooltip(value)
}

func signedMoney(value *float64) string {
	text := compactQuote(value, "元")
	if value != nil && *value > 0 {
		return "+" + text
	}
	return text
}

// --- 1. 板块分析 ---

func (a *app) sectorView(c *ui.Context, d *stockDetail) {
	readFeedback(c, "板块分析", d.plate, func() { a.loadPlate(d, true) })
	p := d.plate.value
	if p.Primary == nil && len(p.Industries) == 0 && len(p.Concepts) == 0 && len(p.Areas) == 0 {
		if !d.plate.busy() {
			analysisEmpty(c, "暂无板块分析数据")
		}
		return
	}

	// Primary industry hero card
	if p.Primary != nil {
		primary := *p.Primary
		sectionCard(c, func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Wrap().Gap(spaceSM).Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(spaceSM).Children(func() {
					statusLabel(c, "所属行业").SingleLine()
					btn := secondaryAction(c, primary.Name).MinHeight(fieldHeight).Padding(0, spaceMD).
						Disabled(primary.Code == "").Tooltip("点击查看成分股")
					if btn.Clicked() {
						a.openBoardMembers(d, primary.Code, primary.Name)
					}
					if primary.Change != nil {
						ui.Text(c, scalar(primary.Change, "%", true)).FontSize(titleSize).Bold().
							FontFeatures("tnum").TextColor(numberColor(c, primary.Change)).SingleLine()
					}
				})
				if primary.UpCount != nil || primary.DownCount != nil {
					up, dn := 0, 0
					if primary.UpCount != nil {
						up = *primary.UpCount
					}
					if primary.DownCount != nil {
						dn = *primary.DownCount
					}
					ui.Row(c).AlignItems(ui.Center).Gap(spaceSM).Children(func() {
						ui.Text(c, fmt.Sprintf("涨 %d", up)).FontSize(metaSize).FontFeatures("tnum").TextColor(gainColor).SingleLine()
						ui.Text(c, fmt.Sprintf("跌 %d", dn)).FontSize(metaSize).FontFeatures("tnum").TextColor(lossColor).SingleLine()
					})
				}
			})
			if len(p.Industries) > 1 {
				ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(spaceXS).Children(func() {
					statusLabel(c, "上级行业").SingleLine()
					for i, item := range p.Industries[:len(p.Industries)-1] {
						if i > 0 {
							statusLabel(c, "›").SingleLine()
						}
						lbl := item.Name
						if item.Change != nil {
							lbl += " " + scalar(item.Change, "%", true)
						}
						if secondaryAction(c, lbl).MinHeight(28).Padding(0, spaceSM).Disabled(item.Code == "").Clicked() {
							a.openBoardMembers(d, item.Code, item.Name)
						}
					}
				})
			}
			if primary.UpCount != nil && primary.DownCount != nil {
				total := *primary.UpCount + *primary.DownCount
				if total > 0 {
					splitBar(c, float32(*primary.UpCount)/float32(total), gainColor, lossColor)
				}
			}
		})
	}

	// Top 10 related concepts by absolute change
	var ranked []market.PlateItem
	for _, item := range p.Concepts {
		if item.Change != nil {
			ranked = append(ranked, item)
		}
	}
	slices.SortFunc(ranked, func(x, y market.PlateItem) int {
		ax, ay := math.Abs(*x.Change), math.Abs(*y.Change)
		if ax > ay {
			return -1
		}
		if ax < ay {
			return 1
		}
		return 0
	})
	if len(ranked) > 10 {
		ranked = ranked[:10]
	}
	slices.SortFunc(ranked, func(x, y market.PlateItem) int {
		if *x.Change > *y.Change {
			return -1
		}
		if *x.Change < *y.Change {
			return 1
		}
		return 0
	})
	if len(ranked) > 0 {
		maxAbs := 0.01
		for _, item := range ranked {
			maxAbs = max(maxAbs, math.Abs(*item.Change))
		}
		sectionCard(c, func() {
			cardHeader(c, "关联概念表现", fmt.Sprintf("前 %d 个 · 点击查看成分股", len(ranked)))
			for _, item := range ranked {
				item := item
				ratio := float32(math.Abs(*item.Change) / maxAbs)
				barCol := gainColor
				if *item.Change < 0 {
					barCol = lossColor
				}
				row := ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(spaceSM).Padding(spaceXS, spaceSM).
					Radius(spaceSM).Cursor(ui.CursorPointer).Role(ui.RoleButton).Label(item.Name + " " + scalar(item.Change, "%", true)).
					Children(func() {
						ui.Text(c, item.Name).Width(116).SingleLine().Ellipsis("…").Tooltip(item.Name)
						ui.Column(c).Grow(1).MinWidth(0).Children(func() {
							meterBar(c, ratio, barCol)
						})
						ui.Text(c, scalar(item.Change, "%", true)).Width(64).FontWeight(600).
							FontFeatures("tnum").TextColor(numberColor(c, item.Change)).SingleLine()
					})
				if row.Hovered() {
					row.Background(c.Theme().SurfaceHover)
				}
				if item.Code != "" && row.Clicked() {
					a.openBoardMembers(d, item.Code, item.Name)
				}
			}
		})
	}

	// All concepts list
	if len(p.Concepts) > 0 {
		const collapsedLimit = 12
		visible := p.Concepts
		if !d.plateAll && len(visible) > collapsedLimit {
			visible = visible[:collapsedLimit]
		}
		sectionCard(c, func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Wrap().Gap(spaceSM).Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(spaceSM).Children(func() {
					ui.Text(c, "关联概念").FontWeight(600)
					statusLabel(c, fmt.Sprintf("%d 个", len(p.Concepts))).SingleLine()
				})
				if len(p.Concepts) > collapsedLimit {
					lbl := "展开全部"
					if d.plateAll {
						lbl = "收起"
					}
					if secondaryAction(c, lbl).MinHeight(fieldHeight).Padding(0, spaceSM).Clicked() {
						d.plateAll = !d.plateAll
					}
				}
			})
			ui.Row(c).FillWidth().Wrap().Gap(spaceSM).Children(func() {
				for _, item := range visible {
					item := item
					card := ui.Column(c).MinWidth(155).Grow(1).Basis(175).Gap(spaceXS).Padding(spaceSM).
						Radius(spaceSM).Background(a.screenTheme().table).Border(1, c.Theme().Border).
						Cursor(ui.CursorPointer).Role(ui.RoleButton).Label("查看板块 " + item.Name).Children(func() {
						ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(spaceXS).Children(func() {
							ui.Text(c, item.Name).FontWeight(600).SingleLine().Ellipsis("…").Tooltip(item.Name)
							if item.Change != nil {
								ui.Text(c, scalar(item.Change, "%", true)).FontSize(metaSize).FontWeight(600).
									FontFeatures("tnum").TextColor(numberColor(c, item.Change)).SingleLine()
							}
						})
						if item.Tag != "" || item.UpCount != nil || item.DownCount != nil {
							ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(spaceXS).Children(func() {
								if item.Tag != "" {
									statusLabel(c, item.Tag).SingleLine()
								}
								if item.UpCount != nil || item.DownCount != nil {
									up, dn := 0, 0
									if item.UpCount != nil {
										up = *item.UpCount
									}
									if item.DownCount != nil {
										dn = *item.DownCount
									}
									statusLabel(c, fmt.Sprintf("涨%d 跌%d", up, dn)).FontFeatures("tnum").SingleLine()
								}
							})
						}
					})
					if item.Code != "" && card.Clicked() {
						a.openBoardMembers(d, item.Code, item.Name)
					}
				}
			})
		})
	}

	// Area boards
	if len(p.Areas) > 0 {
		sectionCard(c, func() {
			cardHeader(c, "地域板块", fmt.Sprintf("%d 个", len(p.Areas)))
			ui.Row(c).FillWidth().Wrap().Gap(spaceSM).Children(func() {
				for _, item := range p.Areas {
					item := item
					lbl := item.Name
					if item.Change != nil {
						lbl += " " + scalar(item.Change, "%", true)
					}
					if secondaryAction(c, lbl).MinHeight(fieldHeight).Padding(0, spaceMD).Disabled(item.Code == "").Clicked() {
						a.openBoardMembers(d, item.Code, item.Name)
					}
				}
			})
		})
	}
}

func (a *app) boardMembersDialog(c *ui.Context, p *stockBrowser, d *stockDetail) {
	ui.Modal(c, &d.boardOpen, func() {
		winW, winH := c.Size()
		w := min(float32(720), max(float32(520), winW-spaceXL*2))
		ui.Column(c).Width(w).MaxHeight(winH-spaceXL*2).Gap(spaceSM).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Wrap().Gap(spaceSM).Children(func() {
				pageTitle(c, d.boardName+" · 成分股").SingleLine().Ellipsis("…")
				if secondaryAction(c, "关闭").MinHeight(fieldHeight).Clicked() {
					d.boardOpen = false
				}
			})
			readFeedback(c, "板块成分股", d.boardMembers, func() {
				d.boardMembers = marketRead[[]market.BoardMember]{}
				a.openBoardMembers(d, d.boardCode, d.boardName)
			})
			rows := d.boardMembers.value
			if len(rows) == 0 {
				if !d.boardMembers.busy() {
					analysisEmpty(c, "暂无板块成分股数据")
				}
				return
			}
			statusLabel(c, fmt.Sprintf("共 %d 只 · 点击个股跳转详情", len(rows)))
			columns := []ui.TableColumn{
				{Title: "名称", MinWidth: 110},
				{Title: "代码", Width: 86},
				{Title: "现价", Width: 76, Align: ui.End},
				{Title: "涨跌幅", Width: 82, Align: ui.End},
				{Title: "成交额", Width: 92, Align: ui.End},
				{Title: "总市值", Width: 96, Align: ui.End},
			}
			tableH := min(float32(34+len(rows)*33), max(float32(180), winH-210))
			tbl := dataTable(c, a.screenTheme(), "板块成分股明细", &d.boardTable, columns, len(rows), func(row, col int) {
				m := rows[row]
				cell := ui.Row(c).Grow(1).MinWidth(0).AlignSelf(ui.Stretch).AlignItems(ui.Center).
					Justify(columns[col].Align).Cursor(ui.CursorPointer).Children(func() {
					switch col {
					case 0:
						ui.Text(c, m.Name).FontWeight(600).Underline().SingleLine().Ellipsis("…").Tooltip(m.Name)
					case 1:
						analysisCell(c, m.Code)
					case 2:
						analysisCell(c, scalar(m.Price, "", false))
					case 3:
						analysisCell(c, scalar(m.ChangePercent, "%", true)).TextColor(numberColor(c, m.ChangePercent))
					case 4:
						analysisCell(c, compactQuote(m.Turnover, "元"))
					case 5:
						analysisCell(c, compactQuote(m.TotalMarketCap, "元"))
					}
				})
				if cell.Clicked() {
					d.boardOpen = false
					a.openStock(p, m.Stock())
				}
			}).Height(tableH).Grow(0)
			if tbl.Shortcut(0, ui.KeyEnter) && d.boardTable.Selected != nil {
				idx := *d.boardTable.Selected
				if idx >= 0 && idx < len(rows) {
					d.boardOpen = false
					a.openStock(p, rows[idx].Stock())
				}
			}
		})
	}).Label("板块成分股").Padding(spaceLG).Radius(dialogRadius).Background(c.Theme().Surface).Border(1, c.Theme().Border)
}

// --- 2. 资金分析 ---

func (a *app) flowView(c *ui.Context, d *stockDetail) {
	readFeedback(c, "资金分析", d.fund, func() { a.loadFund(d, true) })
	f := d.fund.value
	hasRich := f.Today != nil || len(f.Intraday) > 0 || len(f.Daily) > 0 || len(f.Margin) > 0
	if !hasRich {
		rows := f.LegacyFlows
		if len(rows) == 0 {
			rows = d.flows.value
		}
		if len(rows) == 0 {
			if !d.fund.busy() {
				analysisEmpty(c, "暂无资金分析数据")
			}
			return
		}
		a.legacyFlowTable(c, d, rows)
		return
	}

	// Today main fund hero card
	sectionCard(c, func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Wrap().Gap(spaceSM).Children(func() {
			ui.Column(c).Gap(spaceXS).Children(func() {
				statusLabel(c, "今日主力净流入").SingleLine()
				var mainNet *float64
				if f.Today != nil {
					mainNet = f.Today.MainNetIn
				}
				ui.Text(c, signedMoney(mainNet)).FontSize(metricSize).Bold().FontFeatures("tnum").
					TextColor(numberColor(c, mainNet)).SingleLine()
			})
			ui.Row(c).Wrap().AlignItems(ui.Center).Gap(spaceXS).Children(func() {
				if f.Today != nil && f.Today.MarketRank != "" {
					badgePill(c, "市场排名 "+f.Today.MarketRank, c.Theme().Text, a.screenTheme().table)
				}
				if f.Today != nil && f.Today.FloatShare != "" {
					badgePill(c, "占流通市值 "+f.Today.FloatShare, c.Theme().Text, a.screenTheme().table)
				}
				if f.StreakDays != 0 {
					lbl := fmt.Sprintf("连续 %d 日净流入", f.StreakDays)
					col := gainColor
					if f.StreakDays < 0 {
						lbl = fmt.Sprintf("连续 %d 日净流出", -f.StreakDays)
						col = lossColor
					}
					badgePill(c, lbl, col, col.Alpha(0.18))
				}
			})
		})
		quoteMetrics(c, []stockMetric{
			{"3日净流入", signedMoney(f.Net3D)},
			{"5日净流入", signedMoney(f.Net5D)},
			{"10日净流入", signedMoney(f.Net10D)},
			{"20日净流入", signedMoney(f.Net20D)},
		})
	})

	// Main vs retail game breakdown
	if f.Today != nil {
		tf := f.Today
		var mainShare *float64
		if tf.MainInRate != nil || tf.MainOutRate != nil {
			s := 0.0
			if tf.MainInRate != nil {
				s += *tf.MainInRate
			}
			if tf.MainOutRate != nil {
				s += *tf.MainOutRate
			}
			mainShare = &s
		}
		type gameRow struct {
			label string
			val   *float64
			rate  *float64
			color ui.Color
		}
		rows := []gameRow{
			{"主力流入", tf.MainIn, tf.MainInRate, gainColor},
			{"主力流出", tf.MainOut, tf.MainOutRate, lossColor},
			{"散户流入", tf.RetailIn, tf.RetailInRate, gainColor.Alpha(0.55)},
			{"散户流出", tf.RetailOut, tf.RetailOutRate, lossColor.Alpha(0.55)},
		}
		total := 0.0
		for _, r := range rows {
			if r.val != nil {
				total += math.Abs(*r.val)
			}
		}
		if total > 0 {
			sectionCard(c, func() {
				extra := ""
				if mainShare != nil {
					extra = fmt.Sprintf("主力成交占比 %.1f%%", *mainShare)
				}
				cardHeader(c, "主力散户博弈", extra)
				for _, r := range rows {
					var ratio float32
					if r.val != nil {
						ratio = float32(math.Abs(*r.val) / total)
					}
					ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(spaceSM).Children(func() {
						statusLabel(c, r.label).Width(64).SingleLine()
						ui.Column(c).Grow(1).MinWidth(0).Children(func() {
							meterBar(c, ratio, r.color)
						})
						ui.Text(c, compactQuote(r.val, "元")).Width(88).FontWeight(600).FontFeatures("tnum").TextColor(r.color).SingleLine()
						statusLabel(c, scalar(r.rate, "%", false)).Width(52).FontFeatures("tnum").SingleLine()
					})
				}
			})
		}
	}

	// Today intraday fund flow trend
	if len(f.Intraday) > 0 {
		sectionCard(c, func() {
			cardHeader(c, "今日分时主力资金", fmt.Sprintf("%d 个采样点", len(f.Intraday)))
			pts := make([]seriesPoint, len(f.Intraday))
			for i, pt := range f.Intraday {
				v := pt.MainNetInflow
				pct := pt.ChangePercent
				title := pt.Time
				if pt.Date != "" {
					title = pt.Date + " " + pt.Time
				}
				pts[i] = seriesPoint{
					Label:      pt.Time,
					Primary:    &v,
					Secondary:  &pct,
					Detail:     fmt.Sprintf("%s  主力净流入 %s  涨跌幅 %+.2f%%", pt.Time, signedMoney(&v), pct),
					PopupTitle: title,
					PopupRows: []chartPopupRow{
						{label: "主力净流入", value: signedMoney(&v), valueColor: signedChangeColor(v, c.Theme().Text), dotColor: chartPriceLine, boldValue: true},
						{label: "涨跌幅", value: scalar(&pct, "%", true), valueColor: signedChangeColor(pct, c.Theme().Text), dotColor: chartMAColors[0]},
					},
				}
			}
			a.seriesPlot(c, &d.fundChartCur[0], seriesPlotSpec{
				Key:            "fund-intraday",
				Label:          "今日主力净流入与涨跌幅图",
				Height:         168,
				Points:         pts,
				PrimaryStyle:   seriesLine,
				PrimaryColor:   chartPriceLine,
				PrimaryName:    "主力净流入",
				PrimaryFmt:     compactAxisMoney,
				HasSecondary:   true,
				SecondaryStyle: seriesLine,
				SecondaryColor: chartMAColors[0],
				SecondaryName:  "涨跌幅",
				SecondaryFmt:   func(v float64) string { return fmt.Sprintf("%.1f%%", v) },
			})
		})
	}

	// 20-day daily main net inflow chart
	if len(f.Daily) > 0 {
		sectionCard(c, func() {
			extra := ""
			if f.Net20D != nil {
				extra = "20日累计 " + signedMoney(f.Net20D)
			}
			cardHeader(c, fmt.Sprintf("近 %d 日主力净流入", len(f.Daily)), extra)
			pts := make([]seriesPoint, len(f.Daily))
			for i, pt := range f.Daily {
				v := pt.MainNetIn
				lbl := pt.Date
				if len(lbl) == 10 {
					lbl = lbl[5:]
				}
				detail := fmt.Sprintf("%s  主力净流入 %s", pt.Date, signedMoney(&v))
				rows := []chartPopupRow{
					{label: "主力净流入", value: signedMoney(&v), valueColor: signedChangeColor(v, c.Theme().Text), boldValue: true},
				}
				if pt.Price != nil {
					detail += fmt.Sprintf("  股价 %.2f", *pt.Price)
					rows = append(rows, chartPopupRow{label: "股价", value: fmt.Sprintf("%.2f", *pt.Price), dotColor: chartPriceLine})
				}
				pts[i] = seriesPoint{Label: lbl, Primary: &v, Secondary: pt.Price, Detail: detail, PopupTitle: pt.Date, PopupRows: rows}
			}
			a.seriesPlot(c, &d.fundChartCur[1], seriesPlotSpec{
				Key:            "fund-daily",
				Label:          "近20日主力净流入与股价图",
				Height:         180,
				Points:         pts,
				PrimaryStyle:   seriesBarSigned,
				PrimaryName:    "主力净流入",
				PrimaryFmt:     compactAxisMoney,
				HasSecondary:   true,
				SecondaryStyle: seriesLine,
				SecondaryColor: chartPriceLine,
				SecondaryName:  "股价",
				SecondaryFmt:   func(v float64) string { return fmt.Sprintf("%.1f", v) },
			})
		})
	}

	// Margin trading (融资融券)
	if len(f.Margin) > 0 {
		latest := f.Margin[len(f.Margin)-1]
		sectionCard(c, func() {
			cardHeader(c, "融资融券", latest.Date+" 更新")
			quoteMetrics(c, []stockMetric{
				{"融资余额", compactQuote(latest.FinancingBalance, "元")},
				{"融资净买入", signedMoney(latest.FinancingNetBuy)},
				{"融资买入", compactQuote(latest.FinancingBuy, "元")},
				{"融券余额", compactQuote(latest.ShortBalance, "元")},
			})
			pts := make([]seriesPoint, len(f.Margin))
			for i, pt := range f.Margin {
				lbl := pt.Date
				if len(lbl) == 10 {
					lbl = lbl[5:]
				}
				pts[i] = seriesPoint{
					Label:      lbl,
					Primary:    pt.FinancingNetBuy,
					Secondary:  pt.FinancingBalance,
					Detail:     fmt.Sprintf("%s  融资净买入 %s  融资余额 %s", pt.Date, signedMoney(pt.FinancingNetBuy), compactQuote(pt.FinancingBalance, "元")),
					PopupTitle: pt.Date,
					PopupRows: []chartPopupRow{
						{label: "融资净买入", value: signedMoney(pt.FinancingNetBuy), valueColor: numberColor(c, pt.FinancingNetBuy), boldValue: true},
						{label: "融资余额", value: compactQuote(pt.FinancingBalance, "元"), dotColor: chartPriceLine},
					},
				}
			}
			a.seriesPlot(c, &d.fundChartCur[2], seriesPlotSpec{
				Key:            "fund-margin",
				Label:          "融资净买入与融资余额图",
				Height:         176,
				Points:         pts,
				PrimaryStyle:   seriesBarSigned,
				PrimaryName:    "融资净买入",
				PrimaryFmt:     compactAxisMoney,
				HasSecondary:   true,
				SecondaryStyle: seriesLine,
				SecondaryColor: chartPriceLine,
				SecondaryName:  "融资余额",
				SecondaryFmt:   compactAxisMoney,
			})
		})
	}
}

func (a *app) legacyFlowTable(c *ui.Context, d *stockDetail, rows []market.Flow) {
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

// --- 3. 龙虎榜 ---

func billboardRangeLabel(rt string) string {
	switch rt {
	case "1", "one":
		return "当日"
	case "3", "three":
		return "3日"
	case "10", "ten":
		return "10日"
	case "30", "thirty":
		return "30日"
	default:
		if rt == "" {
			return "榜单"
		}
		return rt + "日"
	}
}

func (a *app) billboardView(c *ui.Context, d *stockDetail) {
	readFeedback(c, "龙虎榜历史", d.billDates, func() { a.loadBillboardSection(d, true) })
	dates := d.billDates.value
	if len(dates) == 0 {
		if !d.billDates.busy() {
			analysisEmpty(c, "近期没有上榜记录")
		}
		return
	}
	dateStrings := make([]string, len(dates))
	for i, item := range dates {
		dateStrings[i] = item.Date
	}
	if !slices.Contains(dateStrings, d.billDate) {
		d.billDate = dateStrings[0]
		d.billRangeIdx, d.billSeatSide = 0, 0
	}
	curIdx := slices.Index(dateStrings, d.billDate)
	selectDate := func(next string) {
		if next == "" || next == d.billDate {
			return
		}
		d.billDate = next
		d.billRangeIdx, d.billSeatSide = 0, 0
		d.seats = ui.ListState{}
		a.loadStockBillboard(d, next, false)
	}

	sectionCard(c, func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Wrap().Gap(spaceSM).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Wrap().Gap(spaceXS).Children(func() {
				ui.Text(c, "上榜记录").FontWeight(600).SingleLine()
				statusLabel(c, fmt.Sprintf("第 %d / %d 次", curIdx+1, len(dates))).FontFeatures("tnum").SingleLine()
			})
			ui.Row(c).AlignItems(ui.Center).Wrap().Gap(spaceXS).Children(func() {
				if secondaryAction(c, "上一日").MinHeight(fieldHeight).Padding(0, spaceSM).Disabled(curIdx >= len(dates)-1).Clicked() {
					selectDate(dateStrings[curIdx+1])
				}
				if ui.Select(c, &d.billDate, dateStrings).Label("龙虎榜上榜日期").MinHeight(fieldHeight).Changed() {
					d.billRangeIdx, d.billSeatSide = 0, 0
					d.seats = ui.ListState{}
					a.loadStockBillboard(d, d.billDate, false)
				}
				if secondaryAction(c, "下一日").MinHeight(fieldHeight).Padding(0, spaceSM).Disabled(curIdx <= 0).Clicked() {
					selectDate(dateStrings[curIdx-1])
				}
				if curIdx > 0 {
					if secondaryAction(c, "回到最新").MinHeight(fieldHeight).Padding(0, spaceSM).Clicked() {
						selectDate(dateStrings[0])
					}
				}
			})
		})

		slot := d.stockBill[d.billDate]
		if slot == nil {
			a.loadStockBillboard(d, d.billDate, false)
			return
		}
		readFeedback(c, "龙虎榜明细", *slot, func() { a.loadStockBillboard(d, d.billDate, true) })
		data := slot.value
		if len(data.Ranges) == 0 {
			if !slot.busy() {
				analysisEmpty(c, "当日暂无龙虎榜明细")
			}
			return
		}
		if d.billRangeIdx < 0 || d.billRangeIdx >= len(data.Ranges) {
			d.billRangeIdx = 0
		}
		if len(data.Ranges) > 1 {
			labels := make([]string, len(data.Ranges))
			for i, r := range data.Ranges {
				labels[i] = billboardRangeLabel(r.RangeType)
			}
			stockTabs(c, "榜单周期", &d.billRangeIdx, labels, spaceSM, func() {
				d.seats = ui.ListState{}
			})
		}
		cur := data.Ranges[d.billRangeIdx]

		ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Wrap().Gap(spaceMD).Children(func() {
			ui.Column(c).Gap(spaceXS).Children(func() {
				lbl := "龙虎榜净买额 · " + billboardRangeLabel(cur.RangeType)
				if cur.StartDate != "" && cur.EndDate != "" && cur.StartDate != cur.EndDate {
					lbl += fmt.Sprintf("（%s ~ %s）", cur.StartDate, cur.EndDate)
				}
				statusLabel(c, lbl).SingleLine()
				ui.Text(c, signedMoney(cur.NetValue)).FontSize(metricSize).Bold().FontFeatures("tnum").
					TextColor(numberColor(c, cur.NetValue)).SingleLine()
			})
			ui.Row(c).Wrap().Gap(spaceLG).Children(func() {
				for _, item := range []struct {
					label string
					val   *float64
					sign  bool
				}{
					{"总买入", cur.BuyValue, false},
					{"总卖出", cur.SellValue, false},
					{"机构净额", cur.OrgNetValue, true},
					{"游资净额", cur.HotMoneyNetValue, true},
				} {
					ui.Column(c).Gap(2).Children(func() {
						statusLabel(c, item.label).SingleLine()
						txt := compactQuote(item.val, "元")
						col := c.Theme().Text
						if item.sign {
							txt = signedMoney(item.val)
							col = numberColor(c, item.val)
						}
						ui.Text(c, txt).FontWeight(600).FontFeatures("tnum").TextColor(col).SingleLine()
					})
				}
			})
		})

		if cur.BuyValue != nil && cur.SellValue != nil {
			bVal, sVal := max(0, *cur.BuyValue), max(0, *cur.SellValue)
			if sum := bVal + sVal; sum > 0 {
				buyPct := float32(bVal / sum)
				splitBar(c, buyPct, gainColor, lossColor)
				ui.Row(c).FillWidth().Justify(ui.SpaceBetween).Children(func() {
					ui.Text(c, fmt.Sprintf("买入占比 %.1f%%", buyPct*100)).FontSize(metaSize).FontFeatures("tnum").TextColor(gainColor)
					ui.Text(c, fmt.Sprintf("卖出占比 %.1f%%", (1-buyPct)*100)).FontSize(metaSize).FontFeatures("tnum").TextColor(lossColor)
				})
			}
		}

		if len(cur.Reasons) > 0 || len(data.Concepts) > 0 {
			ui.Row(c).FillWidth().Wrap().Gap(spaceXS).Children(func() {
				for _, reason := range cur.Reasons {
					badgePill(c, reason, c.Theme().Text, a.screenTheme().table)
				}
				for _, concept := range data.Concepts {
					badgePill(c, concept, chartPriceLine, chartPriceLine.Alpha(0.16))
				}
			})
		}

		// Buy Top 5 / Sell Top 5 seats table
		buySeats, sellSeats := cur.BuySeats, cur.SellSeats
		if len(buySeats) > 5 {
			buySeats = buySeats[:5]
		}
		if len(sellSeats) > 5 {
			sellSeats = sellSeats[:5]
		}
		sideLabels := []string{
			fmt.Sprintf("买入前五 (%d)", len(buySeats)),
			fmt.Sprintf("卖出前五 (%d)", len(sellSeats)),
		}
		stockTabs(c, "买卖席位方向", &d.billSeatSide, sideLabels, spaceSM, func() {
			d.seats = ui.ListState{}
		})
		activeSeats := buySeats
		if d.billSeatSide == 1 {
			activeSeats = sellSeats
		}
		if len(activeSeats) == 0 {
			statusLabel(c, "暂无该方向席位明细")
			return
		}
		columns := []ui.TableColumn{
			{Title: "#", Width: 36, Align: ui.End},
			{Title: "营业部 / 游资标签", MinWidth: 190},
			{Title: "买入额", Width: 96, Align: ui.End},
			{Title: "卖出额", Width: 96, Align: ui.End},
			{Title: "净额", Width: 96, Align: ui.End},
		}
		a.analysisTable(c, "龙虎榜买卖席位", &d.seats, columns, len(activeSeats), func(row, col int) {
			seat := activeSeats[row]
			clickable := seat.OrgID != ""
			cell := ui.Row(c).Grow(1).MinWidth(0).AlignSelf(ui.Stretch).AlignItems(ui.Center).
				Justify(columns[col].Align).Gap(spaceXS).Children(func() {
				switch col {
				case 0:
					rank := seat.Rank
					if rank <= 0 {
						rank = row + 1
					}
					analysisCell(c, fmt.Sprintf("%d", rank))
				case 1:
					name := seat.ShortName
					if name == "" {
						name = seat.Name
					}
					lbl := ui.Text(c, name).FontWeight(600).SingleLine().Ellipsis("…").Tooltip(seat.Name)
					if clickable {
						lbl.Underline()
					}
					for _, hm := range seat.HotMoney {
						badgePill(c, hm, chartMAColors[0], chartMAColors[0].Alpha(0.18))
					}
				case 2:
					analysisCell(c, compactQuote(seat.Buy, "元")).TextColor(gainColor)
				case 3:
					analysisCell(c, compactQuote(seat.Sell, "元")).TextColor(lossColor)
				case 4:
					analysisCell(c, signedMoney(seat.Net)).TextColor(numberColor(c, seat.Net))
				}
			})
			if clickable {
				cell.Cursor(ui.CursorPointer)
				if cell.Clicked() {
					a.openSeatDetail(d, seat.OrgID, seat.Name, 1)
				}
			}
		})
	})
}

func (a *app) seatDetailDialog(c *ui.Context, p *stockBrowser, d *stockDetail) {
	ui.Modal(c, &d.seatOpen, func() {
		winW, winH := c.Size()
		w := min(float32(680), max(float32(520), winW-spaceXL*2))
		ui.Column(c).Width(w).MaxHeight(winH-spaceXL*2).Gap(spaceSM).Children(func() {
			title := d.seatName
			if d.seatDetail.value.Name != "" {
				title = d.seatDetail.value.Name
			}
			ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Wrap().Gap(spaceSM).Children(func() {
				pageTitle(c, title).SingleLine().Ellipsis("…").Tooltip(title)
				if secondaryAction(c, "关闭").MinHeight(fieldHeight).Clicked() {
					d.seatOpen = false
				}
			})
			readFeedback(c, "营业部战绩", d.seatDetail, func() {
				d.seatDetail = marketRead[market.SeatDetail]{}
				a.openSeatDetail(d, d.seatOrgID, d.seatName, d.seatPage)
			})
			sd := d.seatDetail.value
			countStr := "—"
			if sd.DeptCount != nil {
				countStr = fmt.Sprintf("%d 次", *sd.DeptCount)
			}
			recent := "—"
			if sd.RecentStock != "" {
				recent = sd.RecentStock
				if sd.RecentBoards != "" {
					recent += " " + sd.RecentBoards
				}
			}
			quoteMetrics(c, []stockMetric{
				{"上榜次数", countStr},
				{"累计成交", compactQuote(sd.TradeAmount, "元")},
				{"累计净买", signedMoney(sd.NetAmount)},
				{"近期操作", recent},
			})
			if len(sd.Trades) == 0 {
				if !d.seatDetail.busy() {
					analysisEmpty(c, "暂无该营业部历史操作流水")
				}
				return
			}
			columns := []ui.TableColumn{
				{Title: "股票", MinWidth: 120},
				{Title: "日期", Width: 96},
				{Title: "涨跌幅", Width: 82, Align: ui.End},
				{Title: "净买入", Width: 102, Align: ui.End},
			}
			tableH := min(float32(34+len(sd.Trades)*33), max(float32(160), winH-250))
			dataTable(c, a.screenTheme(), "营业部操作流水", &d.seatTable, columns, len(sd.Trades), func(row, col int) {
				tr := sd.Trades[row]
				cell := ui.Row(c).Grow(1).MinWidth(0).AlignSelf(ui.Stretch).AlignItems(ui.Center).
					Justify(columns[col].Align).Cursor(ui.CursorPointer).Children(func() {
					switch col {
					case 0:
						ui.Text(c, tr.Name+" "+tr.Code).FontWeight(600).Underline().SingleLine().Ellipsis("…").Tooltip(tr.Name + " " + tr.Code)
					case 1:
						analysisCell(c, tr.TradeDate)
					case 2:
						analysisCell(c, scalar(tr.ChangePct, "%", true)).TextColor(numberColor(c, tr.ChangePct))
					case 3:
						analysisCell(c, signedMoney(tr.NetBuy)).TextColor(numberColor(c, tr.NetBuy))
					}
				})
				if cell.Clicked() {
					d.seatOpen = false
					a.openStock(p, tr.Stock())
				}
			}).Height(tableH).Grow(0)
			totalPages := max(1, (sd.TotalTrades+29)/30)
			if totalPages > 1 {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.End).Gap(spaceXS).Children(func() {
					if secondaryAction(c, "上一页").MinHeight(fieldHeight).Disabled(d.seatPage <= 1 || d.seatDetail.busy()).Clicked() {
						a.openSeatDetail(d, d.seatOrgID, d.seatName, d.seatPage-1)
					}
					statusLabel(c, fmt.Sprintf("%d / %d", d.seatPage, totalPages)).FontFeatures("tnum")
					if secondaryAction(c, "下一页").MinHeight(fieldHeight).Disabled(d.seatPage >= totalPages || d.seatDetail.busy()).Clicked() {
						a.openSeatDetail(d, d.seatOrgID, d.seatName, d.seatPage+1)
					}
				})
			}
		})
	}).Label("营业部详情").Padding(spaceLG).Radius(dialogRadius).Background(c.Theme().Surface).Border(1, c.Theme().Border)
}

// --- 4. 热度排名（当前股票的排名信息） ---

func (a *app) hotRankView(c *ui.Context, d *stockDetail) {
	readFeedback(c, "热度排名", d.hotRank, func() { a.loadHotRank(d, true) })
	hr := d.hotRank.value
	if hr.Current == nil && len(hr.History) == 0 {
		if !d.hotRank.busy() {
			analysisEmpty(c, "该股票暂未进入人气榜")
		}
		return
	}

	windowSizes := [...]int{30, 90, 180}
	if d.hotRange < 0 || d.hotRange >= len(windowSizes) {
		d.hotRange = 0
	}
	sliceLen := windowSizes[d.hotRange]
	hist := hr.History
	if len(hist) > sliceLen {
		hist = hist[len(hist)-sliceLen:]
	}

	latestRank := "—"
	if hr.Current != nil && hr.Current.Rank > 0 {
		latestRank = fmt.Sprintf("第 %d 名", hr.Current.Rank)
	} else if len(hist) > 0 {
		latestRank = fmt.Sprintf("第 %d 名", hist[len(hist)-1].Rank)
	}
	bestRank, avgRank := "—", "—"
	minRank := math.MaxInt
	if len(hist) > 0 {
		sum := 0
		for _, pt := range hist {
			if pt.Rank < minRank {
				minRank = pt.Rank
			}
			sum += pt.Rank
		}
		bestRank = fmt.Sprintf("第 %d 名", minRank)
		avgRank = fmt.Sprintf("%.1f 名", float64(sum)/float64(len(hist)))
	}

	sectionCard(c, func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Wrap().Gap(spaceSM).Children(func() {
			stockTabs(c, "热度区间", &d.hotRange, []string{"近 30 天", "近 90 天", "全部"}, spaceSM, func() {
				d.hotCursor = -1
			})
			ui.Row(c).AlignItems(ui.Center).Gap(spaceSM).Children(func() {
				if hr.Current != nil {
					ui.Text(c, fmt.Sprintf("当前第 %d 名", hr.Current.Rank)).FontSize(titleSize).Bold().FontFeatures("tnum").SingleLine()
					if hr.Current.RankChange != nil {
						chg := *hr.Current.RankChange
						fChg := float64(chg)
						lbl := "持平"
						if chg > 0 {
							lbl = fmt.Sprintf("↑ 上升 %d", chg)
						} else if chg < 0 {
							lbl = fmt.Sprintf("↓ 下降 %d", -chg)
						}
						ui.Text(c, lbl).FontWeight(600).FontFeatures("tnum").TextColor(numberColor(c, &fChg)).SingleLine()
					}
					if hr.Current.Tag != "" {
						badgePill(c, hr.Current.Tag, chartMAColors[0], chartMAColors[0].Alpha(0.18))
					}
				}
			})
		})
		daysText := "—"
		if len(hist) > 0 {
			daysText = fmt.Sprintf("%d 天", len(hist))
		} else if hr.Current != nil {
			daysText = "实时"
		}
		quoteMetrics(c, []stockMetric{
			{"最新排名", latestRank},
			{"区间最佳", bestRank},
			{"区间平均", avgRank},
			{"上榜天数", daysText},
		})
		if hr.Current != nil && hr.Current.CalcTime != "" {
			statusLabel(c, "计算时间 "+hr.Current.CalcTime)
		} else if hr.Source == "ths" {
			statusLabel(c, "来源同花顺小时热榜（历史排名曲线待东财人气榜恢复）").TextColor(c.Theme().Warning)
		}
	})

	if len(hist) > 0 {
		sectionCard(c, func() {
			extra := "名次越小越靠前"
			var guide *float64
			if minRank <= 30 {
				g := 30.0
				guide = &g
				extra += " · 虚线为 Top 30"
			}
			cardHeader(c, "人气排名走势", extra)
			pts := make([]seriesPoint, len(hist))
			for i, pt := range hist {
				v := float64(pt.Rank)
				lbl := pt.Date
				if len(lbl) == 10 {
					lbl = lbl[5:]
				}
				detail := fmt.Sprintf("%s  第 %d 名", pt.Date, pt.Rank)
				rows := []chartPopupRow{
					{label: "人气排名", value: fmt.Sprintf("第 %d 名", pt.Rank), dotColor: chartPriceLine, boldValue: true},
				}
				if i > 0 {
					diff := hist[i-1].Rank - pt.Rank
					if diff > 0 {
						detail += fmt.Sprintf("  ↑ 升 %d 名", diff)
						rows = append(rows, chartPopupRow{label: "较前日", value: fmt.Sprintf("↑ 升 %d 名", diff), valueColor: gainColor})
					} else if diff < 0 {
						detail += fmt.Sprintf("  ↓ 降 %d 名", -diff)
						rows = append(rows, chartPopupRow{label: "较前日", value: fmt.Sprintf("↓ 降 %d 名", -diff), valueColor: lossColor})
					} else {
						detail += "  持平"
						rows = append(rows, chartPopupRow{label: "较前日", value: "持平"})
					}
				}
				pts[i] = seriesPoint{Label: lbl, Primary: &v, Detail: detail, PopupTitle: pt.Date, PopupRows: rows}
			}
			a.seriesPlot(c, &d.hotCursor, seriesPlotSpec{
				Key:          "hot-rank-trend",
				Label:        "当前股票人气排名走势图",
				Height:       210,
				Points:       pts,
				PrimaryStyle: seriesLine,
				PrimaryColor: chartPriceLine,
				PrimaryName:  "人气排名",
				PrimaryFmt:   func(v float64) string { return fmt.Sprintf("#%.0f", v) },
				InverseY:     true,
				GuideY:       guide,
				GuideLabel:   "Top 30",
				GuideColor:   gainColor,
			})
		})
	}
}

// --- 5. 涨停分析 ---

func (a *app) limitUpView(c *ui.Context, d *stockDetail) {
	readFeedback(c, "涨停分析", d.limitUps, func() { a.loadLimitUps(d, true) })
	rows := d.limitUps.value
	if len(rows) == 0 {
		if !d.limitUps.busy() {
			analysisEmpty(c, fmt.Sprintf("近 %d 个交易日无涨停记录", max(20, d.limitLookback)))
			if d.limitLookback < 60 {
				ui.Row(c).FillWidth().Justify(ui.Center).Children(func() {
					if secondaryAction(c, "查看更多交易日").MinHeight(fieldHeight).Clicked() {
						d.limitLookback = min(60, max(20, d.limitLookback)+20)
						a.loadLimitUps(d, true)
					}
				})
			}
		}
		return
	}

	latest := rows[0]
	maxBoards := 1
	for _, r := range rows {
		maxBoards = max(maxBoards, r.Boards)
	}

	sectionCard(c, func() {
		quoteMetrics(c, []stockMetric{
			{"涨停次数", fmt.Sprintf("%d 次", len(rows))},
			{"最高连板", fmt.Sprintf("%d 板", maxBoards)},
			{"最近涨停", latest.Date},
			{"最近封单", compactQuote(latest.SealMoney, "元")},
		})
	})

	// Latest limit-up detail card
	sectionCard(c, func() {
		cardHeader(c, "最近一次涨停", latest.Date+" · "+latest.BoardsText)
		ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(spaceSM).Children(func() {
			badgePill(c, latest.BoardsText, gainColor, gainColor.Alpha(0.2))
			if latest.FirstLimitTime != "" {
				statusLabel(c, "首封 "+latest.FirstLimitTime).FontFeatures("tnum").SingleLine()
			}
			if latest.LastLimitTime != "" && latest.LastLimitTime != latest.FirstLimitTime {
				statusLabel(c, "末封 "+latest.LastLimitTime).FontFeatures("tnum").SingleLine()
			}
			if latest.LimitType != "" {
				badgePill(c, latest.LimitType, c.Theme().Text, a.screenTheme().table)
			}
			if latest.ChangePercent != nil {
				ui.Text(c, scalar(latest.ChangePercent, "%", true)).FontWeight(600).FontFeatures("tnum").
					TextColor(numberColor(c, latest.ChangePercent)).SingleLine()
			}
		})
		reason := latest.Reason
		if reason == "" {
			reason = "涨停池未给出原因"
		}
		ui.Text(c, "涨停原因："+reason).Wrap()
		quoteMetrics(c, []stockMetric{
			{"收盘价", scalar(latest.Price, "", false)},
			{"换手率", scalar(latest.TurnoverRate, "%", false)},
			{"流通市值", compactQuote(latest.MarketValue, "元")},
			{"封单额", compactQuote(latest.SealMoney, "元")},
		})
	})

	// Seal money & board streak chart (oldest -> newest)
	chronological := slices.Clone(rows)
	slices.Reverse(chronological)
	sectionCard(c, func() {
		cardHeader(c, "涨停强度", "封单额 / 连板高度")
		pts := make([]seriesPoint, len(chronological))
		for i, r := range chronological {
			b := float64(max(1, r.Boards))
			lbl := r.Date
			if len(lbl) == 10 {
				lbl = lbl[5:]
			}
			rows := []chartPopupRow{
				{label: "连板高度", value: r.BoardsText, dotColor: chartMAColors[0], boldValue: true},
				{label: "封单额", value: compactQuote(r.SealMoney, "元"), dotColor: gainColor},
			}
			if r.Reason != "" {
				rows = append(rows, chartPopupRow{label: "原因", value: r.Reason})
			}
			pts[i] = seriesPoint{
				Label:      lbl,
				Primary:    r.SealMoney,
				Secondary:  &b,
				Detail:     fmt.Sprintf("%s  %s  封单 %s  %s", r.Date, r.BoardsText, compactQuote(r.SealMoney, "元"), r.Reason),
				PopupTitle: r.Date,
				PopupRows:  rows,
			}
		}
		a.seriesPlot(c, &d.limitCursor, seriesPlotSpec{
			Key:            "limit-up-strength",
			Label:          "历史涨停封单额与连板高度图",
			Height:         184,
			Points:         pts,
			PrimaryStyle:   seriesBarSolid,
			PrimaryColor:   gainColor,
			PrimaryName:    "封单额",
			PrimaryFmt:     compactAxisMoney,
			HasSecondary:   true,
			SecondaryStyle: seriesLine,
			SecondaryColor: chartMAColors[0],
			SecondaryName:  "连板高度",
			SecondaryFmt:   func(v float64) string { return fmt.Sprintf("%.0f板", v) },
		})
	})

	// Limit-up history table
	sectionCard(c, func() {
		cardHeader(c, "历史涨停记录", fmt.Sprintf("近 %d 个交易日 · %d 次", max(20, d.limitLookback), len(rows)))
		columns := []ui.TableColumn{
			{Title: "日期", Width: 98},
			{Title: "连板", Width: 76},
			{Title: "首封", Width: 76},
			{Title: "类型", Width: 76},
			{Title: "封单额", Width: 92, Align: ui.End},
			{Title: "涨停原因", MinWidth: 160},
		}
		a.analysisTable(c, "历史涨停明细", &d.tables[limitUpSection], columns, len(rows), func(row, col int) {
			r := rows[row]
			switch col {
			case 0:
				analysisCell(c, r.Date)
			case 1:
				analysisCell(c, r.BoardsText).TextColor(gainColor)
			case 2:
				analysisCell(c, r.FirstLimitTime)
			case 3:
				analysisCell(c, r.LimitType)
			case 4:
				analysisCell(c, compactQuote(r.SealMoney, "元"))
			case 5:
				analysisCell(c, r.Reason)
			}
		})
		if d.limitLookback < 60 {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
				statusLabel(c, "每次多回看 20 个交易日")
				if secondaryAction(c, "查看更多交易日").MinHeight(fieldHeight).Disabled(d.limitUps.busy()).Clicked() {
					d.limitLookback = min(60, max(20, d.limitLookback)+20)
					a.loadLimitUps(d, true)
				}
			})
		}
	})
}
