package main

import (
	"fmt"
	"slices"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"swimupstream/internal/market"
)

var overviewTabs = [...]string{"基本信息", "财务分析", "股本股东", "题材概念", "公司公告"}

func (a *app) stockOverview(c *ui.Context, d *stockDetail) {
	readFeedback(c, "概览", d.overview, func() { a.loadOverview(d, true) })
	ov := d.overview.value

	// Hong Kong or legacy-only fallback keeps the classic facts & statements view.
	hasRich := len(ov.CoreMetrics) > 0 || len(ov.FinancePeriods) > 0 || len(ov.HolderGroups) > 0 || ov.Profile.FullName != ""
	if d.stock.Exchange == "HK" || !hasRich {
		a.legacyOverviewCard(c, d, ov.LegacyReport)
		return
	}

	stockTabs(c, "概览子项", &d.overviewTab, overviewTabs[:], spaceSM, func() {
		if d.overviewTab == 4 {
			a.loadNotices(d, false)
		}
	})

	switch d.overviewTab {
	case 0:
		a.overviewBasicTab(c, d, ov)
	case 1:
		a.overviewFinanceTab(c, d, ov)
	case 2:
		a.overviewHoldersTab(c, d, ov)
	case 3:
		a.overviewConceptsTab(c, ov)
	case 4:
		a.overviewNoticesTab(c, d)
	}
}

func (a *app) legacyOverviewCard(c *ui.Context, d *stockDetail, report *market.Report) {
	if report == nil {
		report = d.report.value
	}
	sectionCard(c, func() {
		listed := d.stock.Listed
		if listed == "" {
			listed = "—"
		}
		facts := []stockMetric{{"股票代码", d.stock.Code}, {"交易所", d.stock.Exchange}, {"上市日期", listed}}
		if d.stock.Exchange == "HK" {
			facts = append(facts, stockMetric{"交易币种", d.stock.Currency})
		}
		quoteMetrics(c, facts)
		if report != nil {
			if d.stock.Exchange == "HK" {
				for _, statement := range report.Statements {
					statusLabel(c, statement.Title)
					metrics := make([]stockMetric, 0, len(statement.Metrics))
					for _, metric := range statement.Metrics {
						metrics = append(metrics, stockMetric{metric.Name, compactQuote(&metric.Value, metric.Unit)})
					}
					quoteMetrics(c, metrics)
				}
				return
			}
			status := "报告期 " + report.Date
			if report.Notice != "" {
				status += " · 公告 " + report.Notice
			}
			statusLabel(c, status)
			quoteMetrics(c, []stockMetric{
				{"每股收益", scalar(report.EPS, "元", false)},
				{"每股净资产", scalar(report.NetAssetsPerShare, "元", false)},
				{"营业收入", compactQuote(report.Revenue, "元")},
				{"归母净利润", compactQuote(report.NetIncome, "元")},
				{"净资产收益率", scalar(report.ROE, "%", false)},
			})
		} else if !d.overview.busy() && !d.report.busy() {
			statusLabel(c, "暂无财务摘要")
		}
	})
}

func (a *app) overviewBasicTab(c *ui.Context, d *stockDetail, ov market.OverviewData) {
	if len(ov.CoreMetrics) > 0 {
		sectionCard(c, func() {
			cardHeader(c, "核心指标", "")
			for row := 0; row < len(ov.CoreMetrics); row += 4 {
				ui.Row(c).FillWidth().Gap(spaceMD).Children(func() {
					for _, m := range ov.CoreMetrics[row:min(row+4, len(ov.CoreMetrics))] {
						ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(2).Children(func() {
							statusLabel(c, m.Label).SingleLine()
							ui.Text(c, m.Value).FontWeight(600).FontFeatures("tnum").SingleLine().Ellipsis("…").Tooltip(m.Value)
							if m.Sub != "" {
								col := c.Theme().TextMuted
								if m.SubSign != nil {
									col = numberColor(c, m.SubSign)
								}
								ui.Text(c, m.Sub).FontSize(metaSize).FontFeatures("tnum").TextColor(col).SingleLine().Ellipsis("…")
							}
						})
					}
				})
			}
		})
	}

	// Performance pulse (YoY revenue & net profit growth)
	if len(ov.FinancePeriods) > 0 {
		latest := ov.FinancePeriods[0]
		chronological := slices.Clone(ov.FinancePeriods)
		slices.Reverse(chronological)
		sectionCard(c, func() {
			cardHeader(c, "业绩脉搏", fmt.Sprintf("%s · 近 %d 个报告期同比", latest.Label, len(chronological)))
			quoteMetrics(c, []stockMetric{
				{"营收同比", scalar(latest.RevenueGrowth, "%", true)},
				{"净利同比", scalar(latest.ProfitGrowth, "%", true)},
				{"净利率", scalar(latest.NetMargin, "%", false)},
				{"净资产收益率", scalar(latest.ROE, "%", false)},
			})
			pts := make([]seriesPoint, len(chronological))
			for i, p := range chronological {
				pts[i] = seriesPoint{
					Label:      p.Label,
					Primary:    p.RevenueGrowth,
					Secondary:  p.ProfitGrowth,
					Detail:     fmt.Sprintf("%s  营收同比 %s  净利同比 %s", p.Label, scalar(p.RevenueGrowth, "%", true), scalar(p.ProfitGrowth, "%", true)),
					PopupTitle: p.Label,
					PopupRows: []chartPopupRow{
						{label: "营收同比", value: scalar(p.RevenueGrowth, "%", true), valueColor: numberColor(c, p.RevenueGrowth), dotColor: chartPriceLine, boldValue: true},
						{label: "净利同比", value: scalar(p.ProfitGrowth, "%", true), valueColor: numberColor(c, p.ProfitGrowth), dotColor: gainColor, boldValue: true},
					},
				}
			}
			a.seriesPlot(c, &d.overviewChartCur[0], seriesPlotSpec{
				Key:            "ov-pulse",
				Label:          "营收与归母净利润同比增速图",
				Height:         172,
				Points:         pts,
				PrimaryStyle:   seriesLine,
				PrimaryColor:   chartPriceLine,
				PrimaryName:    "营收同比",
				PrimaryFmt:     func(v float64) string { return fmt.Sprintf("%.0f%%", v) },
				HasSecondary:   true,
				SecondaryStyle: seriesLine,
				SecondaryColor: gainColor,
				SecondaryName:  "净利同比",
				SecondaryFmt:   func(v float64) string { return fmt.Sprintf("%.0f%%", v) },
			})
		})
	}

	// Company profile & main business
	p := ov.Profile
	sectionCard(c, func() {
		listed := p.ListedDate
		if listed == "" {
			listed = d.stock.Listed
		}
		extra := ""
		if listed != "" {
			extra = listed + " 上市"
		}
		cardHeader(c, "公司资料", extra)
		if p.FullName != "" {
			ui.Text(c, p.FullName).FontWeight(600).Wrap()
		}
		quoteMetrics(c, []stockMetric{
			{"所属行业", dashBlank(p.Industry)},
			{"所属地域", dashBlank(p.Region)},
			{"总股本", dashBlank(p.TotalShares)},
			{"流通股本", dashBlank(p.FloatShares)},
			{"股东户数", dashBlank(p.HolderCount)},
			{"户均持股", dashBlank(p.AvgHolding)},
			{"总市值", compactQuote(p.TotalMarketCap, "元")},
			{"代码", d.stock.Code + "." + d.stock.Exchange},
		})
		if biz := strings.TrimSpace(p.Business); biz != "" {
			runes := []rune(biz)
			display := biz
			collapsible := len(runes) > 140
			if collapsible && !d.overviewBizExpanded {
				display = string(runes[:140]) + "…"
			}
			ui.Text(c, display).TextColor(c.Theme().TextMuted).Wrap()
			if collapsible {
				lbl := "展开全文"
				if d.overviewBizExpanded {
					lbl = "收起"
				}
				if secondaryAction(c, lbl).MinHeight(fieldHeight).AlignSelf(ui.Start).Clicked() {
					d.overviewBizExpanded = !d.overviewBizExpanded
				}
			}
		}
	})

	// Revenue composition
	if len(ov.RevenuePeriods) > 0 {
		if d.overviewRevPeriod < 0 || d.overviewRevPeriod >= len(ov.RevenuePeriods) {
			d.overviewRevPeriod = 0
		}
		rp := ov.RevenuePeriods[d.overviewRevPeriod]
		sectionCard(c, func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Wrap().Gap(spaceSM).Children(func() {
				ui.Text(c, "主营构成").FontWeight(600)
				if len(ov.RevenuePeriods) > 1 {
					periodLabels := make([]string, len(ov.RevenuePeriods))
					for i, item := range ov.RevenuePeriods {
						periodLabels[i] = item.Date
					}
					sel := periodLabels[d.overviewRevPeriod]
					if ui.Select(c, &sel, periodLabels).Label("主营构成报告期").MinHeight(fieldHeight).Changed() {
						if idx := slices.Index(periodLabels, sel); idx >= 0 {
							d.overviewRevPeriod = idx
							rp = ov.RevenuePeriods[idx]
						}
					}
				} else {
					statusLabel(c, rp.Date).SingleLine()
				}
			})
			typeIdx := 0
			typeLabels := make([]string, len(rp.Groups))
			for i, g := range rp.Groups {
				typeLabels[i] = g.Label
				if g.Type == d.overviewRevType {
					typeIdx = i
				}
			}
			if len(rp.Groups) > 1 {
				stockTabs(c, "主营构成维度", &typeIdx, typeLabels, spaceSM, func() {
					d.overviewRevType = rp.Groups[typeIdx].Type
				})
			}
			group := rp.Groups[typeIdx]
			for i, item := range group.Items {
				col := chartMAColors[i%len(chartMAColors)]
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(spaceSM).Children(func() {
					ui.Text(c, item.Name).Width(132).SingleLine().Ellipsis("…").Tooltip(item.Name)
					ui.Column(c).Grow(1).MinWidth(0).Children(func() {
						meterBar(c, float32(item.Percent/100), col)
					})
					statusLabel(c, item.Income).Width(84).FontFeatures("tnum").SingleLine()
					ui.Text(c, fmt.Sprintf("%.2f%%", item.Percent)).Width(58).FontWeight(600).FontFeatures("tnum").SingleLine()
				})
			}
		})
	}

	// Industry comparison
	if len(ov.IndustryCompare) > 0 {
		sectionCard(c, func() {
			extra := ov.IndustryName
			if ov.IndustryDate != "" {
				extra += " · " + ov.IndustryDate
			}
			cardHeader(c, "行业对比", extra)
			for _, item := range ov.IndustryCompare {
				compRatio, avgRatio := float32(0.5), float32(0.5)
				if item.CompanyVal != nil && item.AverageVal != nil && item.MinVal != nil && item.MaxVal != nil && *item.MaxVal > *item.MinVal {
					span := *item.MaxVal - *item.MinVal
					compRatio = float32((*item.CompanyVal - *item.MinVal) / span)
					avgRatio = float32((*item.AverageVal - *item.MinVal) / span)
				}
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(spaceSM).Children(func() {
					statusLabel(c, item.Label).Width(92).SingleLine()
					ui.Column(c).Grow(1).MinWidth(0).Children(func() {
						rangePositionBar(c, compRatio, avgRatio)
					})
					ui.Text(c, item.Company).Width(68).FontWeight(600).FontFeatures("tnum").SingleLine()
					statusLabel(c, "均值 "+item.Average).Width(92).FontFeatures("tnum").SingleLine()
				})
			}
		})
	}

	// Dividends & executives
	if len(ov.Dividends) > 0 {
		sectionCard(c, func() {
			cardHeader(c, "分红送配", fmt.Sprintf("最近 %d 次", len(ov.Dividends)))
			for _, dv := range ov.Dividends {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Wrap().Gap(spaceSM).Children(func() {
					statusLabel(c, dv.Date+" · "+dv.Year+"年度").FontFeatures("tnum").SingleLine()
					ui.Text(c, dv.Content).FontWeight(600).Wrap()
				})
			}
		})
	}
	if len(ov.Executives) > 0 {
		sectionCard(c, func() {
			cardHeader(c, "主要高管", "")
			for _, ex := range ov.Executives {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(spaceSM).Children(func() {
					ui.Text(c, ex.Name).FontWeight(600).SingleLine()
					statusLabel(c, ex.Role).SingleLine().Ellipsis("…").Tooltip(ex.Role)
				})
			}
		})
	}
}

func (a *app) overviewFinanceTab(c *ui.Context, d *stockDetail, ov market.OverviewData) {
	if len(ov.FinancePeriods) == 0 && len(ov.ProfitRatios) == 0 && len(ov.SolvencyRatios) == 0 {
		analysisEmpty(c, "暂无财务分析数据")
		return
	}
	if len(ov.FinancePeriods) > 0 {
		latest := ov.FinancePeriods[0]
		sectionCard(c, func() {
			cardHeader(c, "最新一期 · "+latest.Label, "累计口径")
			quoteMetrics(c, []stockMetric{
				{"营业收入", compactQuote(latest.Revenue, "元")},
				{"归母净利润", compactQuote(latest.Profit, "元")},
				{"扣非净利润", compactQuote(latest.Deduct, "元")},
				{"经营现金流", compactQuote(latest.CashFlow, "元")},
			})
		})

		type finMetricSpec struct {
			label string
			kind  string // amount | number | percent
			val   func(market.FinancePeriod) *float64
			grow  func(market.FinancePeriod) *float64
		}
		specs := []finMetricSpec{
			{"营业收入", "amount", func(p market.FinancePeriod) *float64 { return p.Revenue }, func(p market.FinancePeriod) *float64 { return p.RevenueGrowth }},
			{"归母净利润", "amount", func(p market.FinancePeriod) *float64 { return p.Profit }, func(p market.FinancePeriod) *float64 { return p.ProfitGrowth }},
			{"扣非净利润", "amount", func(p market.FinancePeriod) *float64 { return p.Deduct }, func(p market.FinancePeriod) *float64 { return p.DeductGrowth }},
			{"经营现金流", "amount", func(p market.FinancePeriod) *float64 { return p.CashFlow }, func(p market.FinancePeriod) *float64 { return p.CashFlowGrowth }},
			{"每股收益", "number", func(p market.FinancePeriod) *float64 { return p.EPS }, func(p market.FinancePeriod) *float64 { return p.EPSGrowth }},
			{"ROE", "percent", func(p market.FinancePeriod) *float64 { return p.ROE }, func(p market.FinancePeriod) *float64 { return p.ROEGrowth }},
			{"净利率", "percent", func(p market.FinancePeriod) *float64 { return p.NetMargin }, func(p market.FinancePeriod) *float64 { return p.NetMarginGrow }},
		}
		if d.overviewFinMetric < 0 || d.overviewFinMetric >= len(specs) {
			d.overviewFinMetric = 0
		}
		labels := make([]string, len(specs))
		for i, sp := range specs {
			labels[i] = sp.label
		}
		curSpec := specs[d.overviewFinMetric]
		chronological := slices.Clone(ov.FinancePeriods)
		slices.Reverse(chronological)

		sectionCard(c, func() {
			cardHeader(c, "财务趋势", fmt.Sprintf("%s · 近 %d 期", curSpec.label, len(chronological)))
			stockTabs(c, "财务趋势指标", &d.overviewFinMetric, labels, spaceSM, func() {
				d.overviewChartCur[1] = -1
			})
			fmtMetric := func(v float64) string {
				switch curSpec.kind {
				case "amount":
					return compactAxisMoney(v)
				case "percent":
					return fmt.Sprintf("%.1f%%", v)
				default:
					return fmt.Sprintf("%.2f", v)
				}
			}
			pts := make([]seriesPoint, len(chronological))
			for i, p := range chronological {
				val, grow := curSpec.val(p), curSpec.grow(p)
				valText := "—"
				if val != nil {
					if curSpec.kind == "amount" {
						valText = compactQuote(val, "元")
					} else if curSpec.kind == "percent" {
						valText = scalar(val, "%", false)
					} else {
						valText = scalar(val, "", false)
					}
				}
				pts[i] = seriesPoint{
					Label:      p.Label,
					Primary:    val,
					Secondary:  grow,
					Detail:     fmt.Sprintf("%s  %s %s  同比 %s", p.Label, curSpec.label, valText, scalar(grow, "%", true)),
					PopupTitle: p.Label,
					PopupRows: []chartPopupRow{
						{label: curSpec.label, value: valText, dotColor: chartPriceLine, boldValue: true},
						{label: "同比", value: scalar(grow, "%", true), valueColor: numberColor(c, grow), dotColor: chartMAColors[0]},
					},
				}
			}
			a.seriesPlot(c, &d.overviewChartCur[1], seriesPlotSpec{
				Key:            "ov-fin-trend",
				Label:          curSpec.label + "历期趋势图",
				Height:         190,
				Points:         pts,
				PrimaryStyle:   seriesBarSolid,
				PrimaryColor:   chartPriceLine,
				PrimaryName:    curSpec.label,
				PrimaryFmt:     fmtMetric,
				HasSecondary:   true,
				SecondaryStyle: seriesLine,
				SecondaryColor: chartMAColors[0],
				SecondaryName:  "同比",
				SecondaryFmt:   func(v float64) string { return fmt.Sprintf("%.0f%%", v) },
			})
		})

		// ROE & net margin trend
		sectionCard(c, func() {
			cardHeader(c, "盈利能力趋势", "ROE / 净利率")
			pts := make([]seriesPoint, len(chronological))
			for i, p := range chronological {
				pts[i] = seriesPoint{
					Label:      p.Label,
					Primary:    p.ROE,
					Secondary:  p.NetMargin,
					Detail:     fmt.Sprintf("%s  ROE %s  净利率 %s", p.Label, scalar(p.ROE, "%", false), scalar(p.NetMargin, "%", false)),
					PopupTitle: p.Label,
					PopupRows: []chartPopupRow{
						{label: "ROE", value: scalar(p.ROE, "%", false), dotColor: chartPriceLine, boldValue: true},
						{label: "净利率", value: scalar(p.NetMargin, "%", false), dotColor: chartMAColors[0]},
					},
				}
			}
			a.seriesPlot(c, &d.overviewChartCur[2], seriesPlotSpec{
				Key:            "ov-profit-trend",
				Label:          "ROE与净利率趋势图",
				Height:         172,
				Points:         pts,
				PrimaryStyle:   seriesLine,
				PrimaryColor:   chartPriceLine,
				PrimaryName:    "ROE",
				PrimaryFmt:     func(v float64) string { return fmt.Sprintf("%.0f%%", v) },
				HasSecondary:   true,
				SecondaryStyle: seriesLine,
				SecondaryColor: chartMAColors[0],
				SecondaryName:  "净利率",
				SecondaryFmt:   func(v float64) string { return fmt.Sprintf("%.0f%%", v) },
			})
		})
	}

	if len(ov.ProfitRatios) > 0 {
		sectionCard(c, func() {
			cardHeader(c, "盈利能力", "")
			metrics := make([]stockMetric, len(ov.ProfitRatios))
			for i, m := range ov.ProfitRatios {
				metrics[i] = stockMetric{m.Label, m.Value}
			}
			quoteMetrics(c, metrics)
		})
	}
	if len(ov.SolvencyRatios) > 0 {
		sectionCard(c, func() {
			cardHeader(c, "偿债与运营能力", "")
			metrics := make([]stockMetric, len(ov.SolvencyRatios))
			for i, m := range ov.SolvencyRatios {
				metrics[i] = stockMetric{m.Label, m.Value}
			}
			quoteMetrics(c, metrics)
		})
	}
}

func (a *app) overviewHoldersTab(c *ui.Context, d *stockDetail, ov market.OverviewData) {
	if len(ov.HolderCounts) == 0 && len(ov.HolderGroups) == 0 {
		analysisEmpty(c, "暂无股本股东数据")
		return
	}
	if len(ov.HolderCounts) > 0 {
		latest := ov.HolderCounts[0]
		chronological := slices.Clone(ov.HolderCounts)
		slices.Reverse(chronological)
		sectionCard(c, func() {
			cardHeader(c, "股东户数", latest.Date)
			quoteMetrics(c, []stockMetric{
				{"最新户数", dashBlank(latest.CountText)},
				{"户均市值", dashBlank(latest.AvgCapText)},
				{"较上期", scalar(latest.ChangePct, "%", true)},
				{"统计期数", fmt.Sprintf("%d 期", len(chronological))},
			})
			pts := make([]seriesPoint, len(chronological))
			for i, pt := range chronological {
				lbl := pt.Date
				if len(lbl) == 10 {
					lbl = lbl[5:]
				}
				pts[i] = seriesPoint{
					Label:      lbl,
					Primary:    pt.Count,
					Secondary:  pt.AvgCapValue,
					Detail:     fmt.Sprintf("%s  股东户数 %s  户均市值 %s", pt.Date, pt.CountText, dashBlank(pt.AvgCapText)),
					PopupTitle: pt.Date,
					PopupRows: []chartPopupRow{
						{label: "股东户数", value: dashBlank(pt.CountText), dotColor: chartPriceLine, boldValue: true},
						{label: "户均市值", value: dashBlank(pt.AvgCapText), dotColor: chartBandColor},
					},
				}
			}
			a.seriesPlot(c, &d.overviewChartCur[3], seriesPlotSpec{
				Key:            "ov-holders",
				Label:          "股东户数与户均市值趋势图",
				Height:         176,
				Points:         pts,
				PrimaryStyle:   seriesLine,
				PrimaryColor:   chartPriceLine,
				PrimaryName:    "股东户数",
				PrimaryFmt:     compactAxisMoney,
				HasSecondary:   true,
				SecondaryStyle: seriesBarSolid,
				SecondaryColor: chartBandColor,
				SecondaryName:  "户均市值(万)",
				SecondaryFmt:   func(v float64) string { return fmt.Sprintf("%.0f万", v) },
			})
		})
	}

	if len(ov.HolderGroups) > 0 {
		if d.overviewHolderTab < 0 || d.overviewHolderTab >= len(ov.HolderGroups) {
			d.overviewHolderTab = 0
		}
		labels := make([]string, len(ov.HolderGroups))
		for i, g := range ov.HolderGroups {
			labels[i] = g.Label
		}
		group := ov.HolderGroups[d.overviewHolderTab]
		maxPct := 0.01
		for _, item := range group.Items {
			maxPct = max(maxPct, item.Percent)
		}
		sectionCard(c, func() {
			cardHeader(c, "持股结构", group.Date)
			if len(ov.HolderGroups) > 1 {
				stockTabs(c, "股东类型", &d.overviewHolderTab, labels, spaceSM, func() {})
				group = ov.HolderGroups[d.overviewHolderTab]
			}
			for i, item := range group.Items {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(spaceSM).Children(func() {
					statusLabel(c, fmt.Sprintf("%d", i+1)).Width(22).FontFeatures("tnum").SingleLine()
					ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
						ui.Text(c, item.Name).SingleLine().Ellipsis("…").Tooltip(item.Name)
						meterBar(c, float32(item.Percent/maxPct), chartPriceLine)
					})
					statusLabel(c, item.Shares).Width(86).FontFeatures("tnum").SingleLine()
					ui.Text(c, fmt.Sprintf("%.2f%%", item.Percent)).Width(58).FontWeight(600).FontFeatures("tnum").SingleLine()
				})
			}
		})
	}
}

func (a *app) overviewConceptsTab(c *ui.Context, ov market.OverviewData) {
	if len(ov.IndustryTags) == 0 && len(ov.ConceptGroups) == 0 && len(ov.Areas) == 0 {
		analysisEmpty(c, "暂无题材概念数据")
		return
	}
	if len(ov.IndustryTags) > 0 {
		sectionCard(c, func() {
			cardHeader(c, "行业归属", "")
			ui.Row(c).FillWidth().Wrap().Gap(spaceXS).Children(func() {
				for _, item := range ov.IndustryTags {
					lbl := item.Name
					if item.Level > 0 {
						lbl += fmt.Sprintf(" L%d", item.Level)
					}
					badgePill(c, lbl, c.Theme().Text, a.screenTheme().table)
				}
			})
		})
	}
	if len(ov.ConceptGroups) > 0 {
		total := 0
		for _, g := range ov.ConceptGroups {
			total += len(g.Items)
		}
		sectionCard(c, func() {
			cardHeader(c, "概念题材", fmt.Sprintf("%d 个", total))
			for _, g := range ov.ConceptGroups {
				statusLabel(c, fmt.Sprintf("%s（%d）", g.Label, len(g.Items)))
				ui.Row(c).FillWidth().Wrap().Gap(spaceXS).Children(func() {
					for _, name := range g.Items {
						badgePill(c, name, c.Theme().Text, a.screenTheme().table)
					}
				})
			}
		})
	}
	if len(ov.Areas) > 0 {
		sectionCard(c, func() {
			cardHeader(c, "地域板块", "")
			ui.Row(c).FillWidth().Wrap().Gap(spaceXS).Children(func() {
				for _, area := range ov.Areas {
					badgePill(c, area, c.Theme().Text, a.screenTheme().table)
				}
			})
		})
	}
}

func (a *app) overviewNoticesTab(c *ui.Context, d *stockDetail) {
	readFeedback(c, "公司公告", d.notices, func() { a.loadNotices(d, true) })
	rows := d.notices.value
	sectionCard(c, func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Wrap().Gap(spaceSM).Children(func() {
			title := "公司公告"
			if len(rows) > 0 {
				title += fmt.Sprintf(" · 最近 %d 条", len(rows))
			}
			ui.Text(c, title).FontWeight(600)
			if secondaryAction(c, "查看全部公告").MinHeight(fieldHeight).Padding(0, spaceSM).Clicked() {
				d.actionError = mygo.Shell.OpenExternal("https://data.eastmoney.com/notices/stock/" + d.stock.Code + ".html")
			}
		})
		if len(rows) == 0 {
			if !d.notices.busy() {
				analysisEmpty(c, "近期暂无公告")
			}
			return
		}
		for _, item := range rows {
			item := item
			row := ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(spaceSM).
				Padding(spaceXS, spaceSM).Radius(spaceSM).Cursor(ui.CursorPointer).
				Role(ui.RoleButton).Label(item.Title).Tooltip("在浏览器中打开公告原文").Children(func() {
				statusLabel(c, item.Date).Width(86).FontFeatures("tnum").SingleLine()
				ui.Text(c, item.Title).Grow(1).MinWidth(0).SingleLine().Ellipsis("…")
				if item.Category != "" {
					badgePill(c, item.Category, chartPriceLine, chartPriceLine.Alpha(0.16))
				}
			})
			if row.Hovered() {
				row.Background(c.Theme().SurfaceHover)
			}
			if row.Clicked() {
				d.actionError = mygo.Shell.OpenExternal(item.URL)
			}
		}
	})
}

func dashBlank(s string) string {
	if strings.TrimSpace(s) == "" {
		return "—"
	}
	return s
}
