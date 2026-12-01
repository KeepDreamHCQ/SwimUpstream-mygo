package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"swimupstream/internal/localfile"
	"swimupstream/internal/market"
	"swimupstream/internal/portfolio"
	"swimupstream/internal/statement"
)

const feeRateLabel = "服务费率（%）"

type appSettings struct {
	path string

	open      bool
	rate      string
	notice    string
	formError string
	statusBar statusBarSettings
	pending   context.Context
	cancelOCR context.CancelFunc
}

type settingsFile struct {
	FeeRate   string            `json:"service_fee_rate_percent"`
	StatusBar statusBarSettings `json:"status_bar,omitzero"`
}

func (s *appSettings) filePath() (string, error) {
	if s.path != "" {
		return s.path, nil
	}
	dir, err := localfile.ConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "settings.json"), nil
}

func (s *appSettings) readFile() (settingsFile, error) {
	path, err := s.filePath()
	if err != nil {
		return settingsFile{}, err
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return settingsFile{FeeRate: "0"}, nil
	}
	if err != nil {
		return settingsFile{}, err
	}
	var file settingsFile
	if err := json.Unmarshal(data, &file); err != nil {
		return settingsFile{}, err
	}
	return file, nil
}

func (s *appSettings) readRate() (portfolio.FeeRate, error) {
	file, err := s.readFile()
	if err != nil {
		return 0, err
	}
	return portfolio.ParseFeeRate(file.FeeRate)
}

func (s *appSettings) saveFile(file settingsFile) error {
	path, err := s.filePath()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	data, err := json.Marshal(file)
	if err != nil {
		return err
	}
	return localfile.Write(path, append(data, '\n'))
}

func (a *app) openSettings() {
	s := &a.settings
	s.open, s.rate, s.notice, s.formError = true, "", "", ""
	s.statusBar = a.menuBar.status
	file, err := s.readFile()
	if err != nil {
		s.formError = "无法读取设置 · " + err.Error()
		return
	}
	if err := file.StatusBar.validate(); err != nil {
		s.formError = "无法读取状态栏设置 · " + err.Error()
	} else {
		s.statusBar = file.StatusBar
	}
	rate, err := portfolio.ParseFeeRate(file.FeeRate)
	if err != nil {
		s.formError = "无法读取服务费率 · " + err.Error()
		return
	}
	s.rate = rate.String()
}

func (a *app) saveSettings() {
	s := &a.settings
	rate, err := portfolio.ParseFeeRate(s.rate)
	if err != nil {
		s.formError = err.Error()
		return
	}
	if err := s.statusBar.validate(); err != nil {
		s.formError = err.Error()
		return
	}
	if err := s.saveFile(settingsFile{FeeRate: rate.String(), StatusBar: s.statusBar}); err != nil {
		s.formError = "无法保存设置 · " + err.Error()
		return
	}
	s.open = false
	a.setStatusBarSettings(s.statusBar)
}

func (a *app) settingsView(c *ui.Context) {
	s := &a.settings
	if !s.open {
		return
	}
	_, height := c.Size()
	busy := s.pending != nil
	ui.Modal(c, &s.open, func() {
		ui.Column(c).Width(420).Gap(spaceMD).Children(func() {
			pageTitle(c, "设置")
			ui.Scroll(c).FillWidth().MaxHeight(height - 160).Gap(spaceSM).Children(func() {
				ui.Row(c).FillWidth().Gap(spaceSM).AlignItems(ui.End).Children(func() {
					ui.Field(c, feeRateLabel, func() {
						input := ui.TextInput(c, &s.rate).Label(feeRateLabel).MinHeight(fieldHeight).
							FillWidth().AutoFocus().Disabled(busy)
						if input.Changed() {
							s.notice, s.formError = "", ""
						}
					}).Grow(1).MinWidth(0)
					if secondaryAction(c, "识别交割单").Disabled(busy).Clicked() {
						a.recognizeFeeRate()
					}
				})
				if s.notice != "" {
					statusLabel(c, s.notice).Wrap()
				}
				if s.formError != "" {
					errorLabel(c, s.formError)
				}
				a.statusBarSettingsFields(c, busy)
				switch {
				case a.dataError != nil:
					errorLabel(c, a.dataError.Error())
				case a.data.HasLongbridge():
					statusLabel(c, "长桥已配置，用于港股日历、财报和部分 K 线").Wrap()
				default:
					statusLabel(c, "港股日历和财报可配置长桥 OpenAPI").Wrap()
				}
			})
			ui.Row(c).Justify(ui.End).Gap(spaceSM).Children(func() {
				if secondaryAction(c, "取消").Clicked() {
					s.open = false
				}
				if primaryAction(c, "保存").Disabled(busy).Clicked() {
					a.saveSettings()
				}
			})
		})
	}).Label("设置").Padding(spaceLG).Radius(dialogRadius).Background(c.Theme().Surface).Border(1, c.Theme().Border)
	if !s.open {
		s.stopRecognition()
	}
}

const (
	statusBarLabel        = "状态栏显示"
	statusBarIconLabel    = "原图标"
	statusBarPriceLabel   = "实时价格"
	statusBarPercentLabel = "较昨收涨跌幅"
	statusBarNoStock      = "不显示"
)

func (a *app) statusBarSettingsFields(c *ui.Context, busy bool) {
	s := &a.settings
	draft := &s.statusBar
	ui.Field(c, statusBarLabel, func() {
		ui.RadioGroup(c, func() {
			icon := ui.Radio(c, &draft.Mode, statusBarModeIcon, statusBarIconLabel).MinHeight(fieldHeight).Disabled(busy)
			price := ui.Radio(c, &draft.Mode, statusBarModePrice, statusBarPriceLabel).MinHeight(fieldHeight).Disabled(busy)
			percent := ui.Radio(c, &draft.Mode, statusBarModePercent, statusBarPercentLabel).MinHeight(fieldHeight).Disabled(busy)
			if icon.Changed() || price.Changed() || percent.Changed() {
				s.formError = ""
			}
		}).Row().Gap(spaceMD).Label(statusBarLabel)
	})
	if !draft.showsQuotes() {
		return
	}
	choices := a.statusBarStockChoices()
	ui.Row(c).FillWidth().Gap(spaceSM).Children(func() {
		for i, label := range [2]string{"第一只股票", "第二只股票（选填）"} {
			stock := &draft.Stocks[i]
			ui.Field(c, label, func() {
				value := statusBarNoStock
				if stock.Code != "" {
					value = (tradeSecurity{stock.Instrument(), stock.Name}).label()
				}
				ui.PopoverMenuButton(c, value, func(m *ui.Menu) {
					m.MaxWidth(280)
					if m.Item(statusBarNoStock).Radio(stock.Code == "").Chosen() {
						*stock = market.Stock{}
						s.formError = ""
					}
					for _, option := range choices {
						if option.Code == draft.Stocks[1-i].Code {
							continue
						}
						label := (tradeSecurity{option.Instrument(), option.Name}).label()
						if m.Item(label).ID(option.Code).Radio(option.Code == stock.Code).Tooltip(label).Chosen() {
							*stock = option
							s.formError = ""
						}
					}
				}, ui.PopoverMenuButtonOptions{
					Panel: func(panel ui.Element) { panel.MaxHeight(5 * fieldHeight) },
				}).Label(label).Value(value).MinHeight(fieldHeight).FillWidth().Disabled(busy)
			}).Grow(1).Basis(0).MinWidth(0)
		}
	})
	if len(choices) == 0 && draft.Stocks[0].Code == "" && draft.Stocks[1].Code == "" {
		statusLabel(c, "暂无持仓或自选股票")
	}
}

func (a *app) statusBarStockChoices() []market.Stock {
	locals := a.localTradeSecurities()
	choices := make([]market.Stock, 0, len(locals))
	for _, code := range slices.Sorted(maps.Keys(locals)) {
		stock := market.SecurityByCode(code)
		if stock.Code == "" {
			continue
		}
		security := locals[code]
		if stock.Exchange == "HK" {
			stock.Currency = security.Currency
		}
		stock.Name = a.portfolio.instrumentName(stock.Instrument(), security.name)
		choices = append(choices, stock)
	}
	return choices
}

func (s *appSettings) stopRecognition() {
	if s.pending != nil {
		s.cancelOCR()
		s.pending, s.cancelOCR = nil, nil
	}
}

func (a *app) recognizeFeeRate() {
	if a.window == nil {
		return
	}
	s, window := &a.settings, a.window
	ctx, cancel := context.WithCancel(a.ctx)
	s.pending, s.cancelOCR = ctx, cancel
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Parent: window, Title: "选择交割单", ButtonLabel: "识别",
			Filters: []mygo.FileFilter{{Name: "交割单", Extensions: []string{"pdf", "png", "jpg", "jpeg"}}},
		})
		if ctx.Err() != nil {
			return
		}
		var estimate statement.Estimate
		if err != nil {
			err = fmt.Errorf("无法选择交割单 · %w", err)
		} else if len(paths) > 0 {
			window.Update(func() {
				if s.open && s.pending == ctx {
					s.notice, s.formError = "正在识别交割单…", ""
				}
			})
			estimate, err = statement.Recognize(ctx, paths[0])
		}
		window.Update(func() {
			if !s.open || s.pending != ctx || ctx.Err() != nil {
				return
			}
			s.stopRecognition()
			if err != nil {
				s.notice, s.formError = "", err.Error()
			} else if len(paths) > 0 {
				s.rate, s.formError = estimate.Rate.String(), ""
				s.notice = "已识别佣金费率，请核对后保存。"
				if estimate.Amount > 0 {
					s.notice = fmt.Sprintf("按成交额 %s 元和佣金 %s 元估算，请核对后保存。",
						priceText(portfolio.Yuan(estimate.Amount)), priceText(portfolio.Yuan(estimate.Commission)))
				}
			}
		})
	}()
}
