package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"adata/internal/localfile"
	"adata/internal/portfolio"
	"adata/internal/statement"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

const feeRateLabel = "服务费率（%）"

type appSettings struct {
	path string

	open      bool
	rate      string
	notice    string
	formError string
	pending   context.Context
	cancelOCR context.CancelFunc
}

type settingsFile struct {
	FeeRate string `json:"service_fee_rate_percent"`
}

func (s *appSettings) filePath() (string, error) {
	if s.path != "" {
		return s.path, nil
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "aData", "settings.json"), nil
}

func (s *appSettings) readRate() (portfolio.FeeRate, error) {
	path, err := s.filePath()
	if err != nil {
		return 0, err
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	var file settingsFile
	if err := json.Unmarshal(data, &file); err != nil {
		return 0, err
	}
	return portfolio.ParseFeeRate(file.FeeRate)
}

func (s *appSettings) saveRate(rate portfolio.FeeRate) error {
	path, err := s.filePath()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	data, err := json.Marshal(settingsFile{FeeRate: rate.String()})
	if err != nil {
		return err
	}
	return localfile.Write(path, append(data, '\n'))
}

func (a *app) openSettings() {
	s := &a.settings
	s.open, s.rate, s.notice, s.formError = true, "", "", ""
	rate, err := s.readRate()
	if err != nil {
		s.formError = "无法读取服务费率 · " + err.Error()
		return
	}
	s.rate = rate.String()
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
				switch {
				case a.dataError != nil:
					errorLabel(c, a.dataError.Error())
				case a.data.HasLongbridge():
					statusLabel(c, "长桥行情已配置")
				default:
					statusLabel(c, "港股简称搜索、币种与财报需配置长桥 OpenAPI").Wrap()
				}
			})
			ui.Row(c).Justify(ui.End).Gap(spaceSM).Children(func() {
				if secondaryAction(c, "取消").Clicked() {
					s.open = false
				}
				if primaryAction(c, "保存").Disabled(busy).Clicked() {
					rate, err := portfolio.ParseFeeRate(s.rate)
					if err != nil {
						s.formError = err.Error()
					} else if err := s.saveRate(rate); err != nil {
						s.formError = "无法保存设置 · " + err.Error()
					} else {
						s.open = false
					}
				}
			})
		})
	}).Label("设置").Padding(spaceLG).Radius(dialogRadius).Background(c.Theme().Surface).Border(1, c.Theme().Border)
	if !s.open {
		s.stopRecognition()
	}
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
