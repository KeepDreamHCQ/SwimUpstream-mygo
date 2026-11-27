package main

import (
	"path/filepath"
	"slices"
	"strconv"
	"testing"

	"github.com/egoist/mygo/ui"
	"swimupstream/internal/market"
)

func TestMarketSearchHistory(t *testing.T) {
	a := &app{ctx: t.Context()}
	a.market.catalog.value = []market.Stock{
		{Code: "601288", Name: "农业银行", Exchange: "SH"},
		{Code: "601398", Name: "工商银行", Exchange: "SH"},
	}
	path := filepath.Join(t.TempDir(), "SwimUpstream", "search-history.json")
	if err := a.market.history.load(path); err != nil {
		t.Fatal(err)
	}
	defer a.market.history.close()

	view := ui.NewTester(a.view, windowWidth, windowHeight)
	click := func(label string) {
		t.Helper()
		if err := view.Click(label); err != nil {
			t.Fatal(err)
		}
	}
	click("搜索记录")
	if got := view.Menu(); !slices.Equal(got, []string{"暂无搜索记录"}) {
		t.Fatalf("empty search history menu = %q", got)
	}
	view.Key(0, ui.KeyEscape)
	if view.Menu() != nil || !view.Focused("搜索记录") {
		t.Fatal("Escape did not restore focus to the history button")
	}

	for _, query := range []string{" ", " 601288 ", "银行", "601288"} {
		a.market.query = query
		view.Frame()
		click("搜索")
		if a.market.detail != nil {
			click("返回")
		}
	}

	view.SetSize(minWindowWidth, minWindowHeight)
	button, ok := view.AccessByRole(ui.RoleMenuButton, "搜索记录")
	if !ok || button.Disabled || button.Bounds.H < controlHeight ||
		button.Bounds.X+button.Bounds.W > minWindowWidth || button.Bounds.Y+button.Bounds.H > minWindowHeight {
		t.Fatalf("history button is outside the minimum window: %+v", button)
	}
	click("搜索记录")
	if got := view.Menu(); !slices.Equal(got, []string{"601288", "银行"}) {
		t.Fatalf("history menu = %q, want the two distinct queries, newest first", got)
	}
	view.Key(0, ui.KeyEnd)
	view.Key(0, ui.KeyEnter)
	if view.Menu() != nil || a.market.query != "银行" || len(a.market.matches) != 2 {
		t.Fatalf("choosing a record did not repeat the search: %q %v", a.market.query, a.market.matches)
	}
	if !view.HasText("搜索结果") || !view.HasText("农业银行") {
		t.Fatalf("search results are missing: %q", view.Texts())
	}

	a.market.history.close()
	var reopened searchHistory
	if err := reopened.load(path); err != nil {
		t.Fatal(err)
	}
	defer reopened.close()
	if !slices.Equal(reopened.queries, []string{"银行", "601288"}) {
		t.Fatalf("saved search history = %q", reopened.queries)
	}
}

func TestSearchHistoryLimit(t *testing.T) {
	var history searchHistory
	for i := range searchHistoryLimit + 1 {
		history.remember(strconv.Itoa(i))
	}
	if count := len(history.queries); count != searchHistoryLimit ||
		history.queries[0] != strconv.Itoa(searchHistoryLimit) || history.queries[count-1] != "1" {
		t.Fatalf("history did not drop the oldest search: %v", history.queries)
	}
}
