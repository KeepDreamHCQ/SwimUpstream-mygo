package main

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"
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
