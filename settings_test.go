package main

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"
	"swimupstream/internal/market"
	"swimupstream/internal/portfolio"
)

func TestSettingsDialogWorkflow(t *testing.T) {
	for _, size := range [][2]int{{windowWidth, windowHeight}, {minWindowWidth, minWindowHeight}} {
		t.Run(fmt.Sprintf("%dx%d", size[0], size[1]), func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "settings.json")
			a := &app{ctx: t.Context(), settings: appSettings{path: path}}
			view := ui.NewTester(a.view, size[0], size[1])
			click := func(label string) {
				t.Helper()
				if err := view.Click(label); err != nil {
					t.Fatalf("click %q: %v\n%q", label, err, view.Texts())
				}
			}
			button, ok := view.AccessByRole(ui.RoleButton, "设置")
			tab, tabOK := view.AccessByRole(ui.RoleTab, "自选")
			if !ok || button.Bounds.H < controlHeight || button.Bounds.X+button.Bounds.W != float32(size[0]-spaceXL) ||
				!tabOK || tab.Bounds.X+tab.Bounds.W/2 != float32(size[0])/2 {
				t.Fatalf("settings button or navigation misplaced: %+v, %+v", button, tab)
			}
			click("设置")
			field, ok := view.AccessByRole(ui.RoleTextField, feeRateLabel)
			if !ok || !field.Focused || field.Value != "0" || field.Bounds.H < fieldHeight {
				t.Fatalf("expected the initial 0%% rate with keyboard focus: %+v", field)
			}
			for _, label := range []string{"识别交割单", "取消", "保存"} {
				button, ok := view.AccessByRole(ui.RoleButton, label)
				if !ok || button.Offscreen || button.Bounds.H < controlHeight || button.Bounds.Y+button.Bounds.H > float32(size[1]) {
					t.Fatalf("dialog action %q is not reachable: %+v", label, button)
				}
			}
			view.Key(ui.Cmd, ui.KeyA)
			view.Type("0.00001")
			click("保存")
			if !a.settings.open || !view.HasText("请输入 0 到 100 之间的费率，最多四位小数") {
				t.Fatalf("invalid rate should leave the form open: %q", view.Texts())
			}
			view.ClickAt(field.Bounds.X+field.Bounds.W/2, field.Bounds.Y+field.Bounds.H/2)
			view.Key(ui.Cmd, ui.KeyA)
			view.Type("0.025")
			click("保存")
			if a.settings.open {
				t.Fatalf("valid rate did not save: %q", view.Texts())
			}

			a = &app{ctx: t.Context(), settings: appSettings{path: path}}
			view = ui.NewTester(a.view, size[0], size[1])
			click("设置")
			field, ok = view.AccessByRole(ui.RoleTextField, feeRateLabel)
			if !ok || field.Value != "0.025" {
				t.Fatalf("saved rate was not reloaded: %+v", field)
			}
			view.Key(ui.Cmd, ui.KeyA)
			view.Type("0.05")
			pending, cancel := context.WithCancel(t.Context())
			defer cancel()
			a.settings.pending, a.settings.cancelOCR = pending, cancel
			view.Frame()
			if button, ok := view.AccessByRole(ui.RoleButton, "保存"); !ok || !button.Disabled {
				t.Fatal("pending OCR should prevent a competing save")
			}
			view.Key(0, ui.KeyEscape)
			if a.settings.open || pending.Err() != context.Canceled {
				t.Fatal("Escape did not dismiss the dialog and cancel OCR")
			}
			click("设置")
			if a.settings.rate != "0.025" {
				t.Fatalf("unsaved draft replaced the saved rate: %q", a.settings.rate)
			}
			click("取消")
			if a.settings.open {
				t.Fatal("Cancel did not dismiss the dialog")
			}
		})
	}
}

func TestStatusBarSettingsWorkflow(t *testing.T) {
	for _, size := range [][2]int{{windowWidth, windowHeight}, {minWindowWidth, minWindowHeight}} {
		t.Run(fmt.Sprintf("%dx%d", size[0], size[1]), func(t *testing.T) {
			a := newMenuBarFixture(t)
			bank := market.Stock{Code: "601288", Name: "农业银行", Exchange: "SH"}
			etf := market.Stock{Code: "159915", Name: "创业板ETF", Exchange: "SZ"}
			hk := market.Stock{Code: "00700.HK", Name: "腾讯控股", Exchange: "HK", Currency: "HKD"}
			a.portfolio.snapshot.Rows = []portfolio.Row{
				{Instrument: bank.Instrument(), Name: bank.Name, Quantity: 100},
				{Instrument: etf.Instrument(), Name: etf.Name, Quantity: 100},
			}
			for _, stock := range []market.Stock{bank, hk} {
				if err := a.market.watch.Update(market.WatchEntry{Stock: stock, Favorite: true}); err != nil {
					t.Fatal(err)
				}
			}
			if err := a.settings.saveFile(settingsFile{FeeRate: "0.025"}); err != nil {
				t.Fatal(err)
			}
			options := ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}}
			view := ui.NewTesterWith(a.view, size[0], size[1], options)
			click := func(label string) {
				t.Helper()
				if err := view.Click(label); err != nil {
					t.Fatalf("click %q: %v\n%q", label, err, view.Texts())
				}
			}
			openPicker := func(label string) {
				t.Helper()
				picker, ok := view.AccessByRole(ui.RoleMenuButton, label)
				if !ok || picker.Offscreen || picker.Bounds.X+picker.Bounds.W > float32(size[0]) || picker.Bounds.H < fieldHeight {
					t.Fatalf("picker %q is not reachable: %+v", label, picker)
				}
				view.ClickAt(picker.Bounds.X+picker.Bounds.W/2, picker.Bounds.Y+picker.Bounds.H/2)
			}
			const first, second = "第一只股票", "第二只股票（选填）"
			click("设置")
			if a.settings.statusBar.Mode != statusBarModeIcon || view.HasText(first) {
				t.Fatal("a fee-only settings file should default to the icon")
			}
			for _, label := range []string{statusBarIconLabel, statusBarPriceLabel, statusBarPercentLabel} {
				radio, ok := view.AccessByRole(ui.RoleRadio, label)
				if !ok || radio.Offscreen || radio.Bounds.X+radio.Bounds.W > float32(size[0]) || radio.Bounds.H < fieldHeight {
					t.Fatalf("radio %q is not reachable: %+v", label, radio)
				}
			}
			click(statusBarPriceLabel)
			click("保存")
			if !a.settings.open || !view.HasText("请选择至少一只股票") {
				t.Fatalf("empty price mode should leave the form open: %q", view.Texts())
			}
			click(statusBarPercentLabel)
			click("保存")
			if !a.settings.open || !view.HasText("请选择至少一只股票") {
				t.Fatalf("empty percent mode should leave the form open: %q", view.Texts())
			}
			click(statusBarPriceLabel)
			openPicker(first)
			var picks int
			for _, node := range view.AccessAll() {
				if node.Role == ui.RoleMenuItemRadio {
					picks++
				}
			}
			if picks != 4 || !view.HasText("创业板ETF · 159915") {
				t.Fatalf("expected three distinct securities and a clear option: %q", view.Texts())
			}
			click("农业银行 · 601288")
			openPicker(second)
			if _, ok := view.AccessByRole(ui.RoleMenuItemRadio, "农业银行 · 601288"); ok {
				t.Fatal("the other picker should exclude a stock already selected")
			}
			click("腾讯控股 · 00700.HK")
			click("保存")
			wantPrice := statusBarSettings{Mode: statusBarModePrice, Stocks: [2]market.Stock{bank, hk}}
			if a.settings.open || a.menuBar.status != wantPrice {
				t.Fatalf("settings did not apply the two selections: %+v", a.menuBar.status)
			}
			file, err := a.settings.readFile()
			if err != nil || file.FeeRate != "0.025" || file.StatusBar != wantPrice {
				t.Fatalf("saved settings = %+v, %v", file, err)
			}

			click("设置")
			click(statusBarPercentLabel)
			click("保存")
			wantPercent := statusBarSettings{Mode: statusBarModePercent, Stocks: [2]market.Stock{bank, hk}}
			if a.settings.open || a.menuBar.status != wantPercent {
				t.Fatalf("settings did not switch to percent mode: %+v", a.menuBar.status)
			}
			file, err = a.settings.readFile()
			if err != nil || file.FeeRate != "0.025" || file.StatusBar != wantPercent {
				t.Fatalf("saved percent settings = %+v, %v", file, err)
			}

			click("设置")
			click(statusBarIconLabel)
			click("取消")
			if a.menuBar.status != wantPercent {
				t.Fatal("cancel applied a draft mode change")
			}
			click("设置")
			click(statusBarIconLabel)
			click("保存")
			if a.menuBar.status.Mode != statusBarModeIcon || a.menuBar.status.Stocks != wantPercent.Stocks {
				t.Fatal("returning to the icon should remember the selections")
			}

			a = &app{ctx: t.Context(), settings: appSettings{path: a.settings.path}}
			view = ui.NewTesterWith(a.view, size[0], size[1], options)
			click("设置")
			if a.settings.statusBar.Mode != statusBarModeIcon || a.settings.statusBar.Stocks != wantPercent.Stocks {
				t.Fatal("the saved mode and selections were not restored")
			}
			click(statusBarPercentLabel)
			openPicker(first)
			click(statusBarNoStock)
			click("保存")
			if a.menuBar.status.Mode != statusBarModePercent {
				t.Fatalf("expected percent mode after saving: %+v", a.menuBar.status)
			}
			if got := a.menuBar.status.activeStocks(); len(got) != 1 || got[0] != hk {
				t.Fatalf("an empty first slot should leave only the second stock: %+v", got)
			}

			a = &app{ctx: t.Context(), settings: appSettings{path: a.settings.path}}
			view = ui.NewTesterWith(a.view, size[0], size[1], options)
			click("设置")
			if a.settings.statusBar.Mode != statusBarModePercent || a.settings.statusBar.Stocks != [2]market.Stock{{}, hk} {
				t.Fatalf("percent mode and second stock were not restored: %+v", a.settings.statusBar)
			}
		})
	}
}
