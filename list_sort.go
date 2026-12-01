package main

import (
	"cmp"
	"encoding/json"
	"fmt"
	"math/big"
	"os"
	"slices"
	"time"

	"github.com/egoist/mygo/ui"
	"swimupstream/internal/market"
	"swimupstream/internal/portfolio"
)

const (
	customSortColumn = "custom"

	valueColumn       = "value"
	floatingColumn    = "floating"
	totalProfitColumn = "totalProfit"
	dayColumn         = "day"
	priceColumn       = "price"
	quantityColumn    = "quantity"
	weightColumn      = "weight"

	favCodeColumn     = "code"
	favNameColumn     = "name"
	favExchangeColumn = "exchange"
	favOpenColumn     = "open"
	favChangeColumn   = "change"
)

type listSortPreference struct {
	Column     string   `json:"column,omitempty"`
	Descending bool     `json:"descending,omitempty"`
	Custom     []string `json:"custom,omitempty"`
}

type sortOption struct {
	column      string
	label       string
	defaultDesc bool
}

var (
	holdingSortOptions = []sortOption{
		{column: valueColumn, label: "市值", defaultDesc: true},
		{column: floatingColumn, label: "浮动盈亏", defaultDesc: true},
		{column: totalProfitColumn, label: "总收益", defaultDesc: true},
		{column: dayColumn, label: "当日盈亏", defaultDesc: true},
		{column: priceColumn, label: "现价", defaultDesc: true},
		{column: quantityColumn, label: "持有数量", defaultDesc: true},
		{column: weightColumn, label: "仓位比", defaultDesc: true},
	}
	favoriteSortOptions = []sortOption{
		{column: favCodeColumn, label: "代码", defaultDesc: false},
		{column: favNameColumn, label: "简称", defaultDesc: false},
		{column: favExchangeColumn, label: "交易所", defaultDesc: false},
		{column: favOpenColumn, label: "开盘价", defaultDesc: true},
		{column: favChangeColumn, label: "涨跌幅", defaultDesc: true},
	}
	defaultHoldingsSort  = ui.SortOrder{Column: valueColumn, Descending: true}
	defaultFavoritesSort = ui.SortOrder{Column: favCodeColumn, Descending: false}
)

type menuBarHoldingDrag struct{ index int }
type menuBarFavoriteDrag struct{ index int }

func holdingSortKey(inst market.Instrument) string {
	return string(inst.Kind) + ":" + inst.Code + ":" + inst.CurrencyCode()
}

func isValidSortColumn(options []sortOption, column string) bool {
	if column == customSortColumn {
		return true
	}
	return slices.ContainsFunc(options, func(o sortOption) bool { return o.column == column })
}

func normalizeSortOrder(order ui.SortOrder, options []sortOption, fallback ui.SortOrder) ui.SortOrder {
	if !isValidSortColumn(options, order.Column) {
		return fallback
	}
	if order.Column == customSortColumn {
		return ui.SortOrder{Column: customSortColumn}
	}
	return order
}

func sanitizeCustomOrder(keys []string) []string {
	if len(keys) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(keys))
	clean := make([]string, 0, len(keys))
	for _, key := range keys {
		if key == "" || seen[key] {
			continue
		}
		seen[key] = true
		clean = append(clean, key)
	}
	if len(clean) == 0 {
		return nil
	}
	return clean
}

func sanitizeSortPreference(pref listSortPreference, options []sortOption, fallback ui.SortOrder) listSortPreference {
	custom := sanitizeCustomOrder(pref.Custom)
	if pref.Column == "" {
		return listSortPreference{Custom: custom}
	}
	order := normalizeSortOrder(ui.SortOrder{Column: pref.Column, Descending: pref.Descending}, options, fallback)
	return listSortPreference{
		Column:     order.Column,
		Descending: order.Descending,
		Custom:     custom,
	}
}

func (a *app) holdingsSortOrder() ui.SortOrder {
	return normalizeSortOrder(a.portfolio.sort, holdingSortOptions, defaultHoldingsSort)
}

func (a *app) favoritesSortOrder() ui.SortOrder {
	return normalizeSortOrder(a.favoritesSort, favoriteSortOptions, defaultFavoritesSort)
}

func (a *app) sortedPositionRows(includeCleared bool) []portfolio.Row {
	p := &a.portfolio
	rows := slices.Clone(p.snapshot.Rows)
	if _, ok := p.snapshot.ByCurrency[p.currency]; ok {
		rows = slices.DeleteFunc(rows, func(row portfolio.Row) bool {
			return row.Instrument.CurrencyCode() != p.currency
		})
	}
	if !includeCleared {
		rows = slices.DeleteFunc(rows, func(row portfolio.Row) bool {
			return row.Quantity <= 0
		})
	}
	sortPositionRowsWith(rows, p.quotes, a.holdingsSortOrder(), a.menuBar.preferences.HoldingsSort.Custom)
	return rows
}

func (a *app) sortedFavorites(now time.Time) []market.Stock {
	watch := a.market.watch
	if watch == nil {
		return nil
	}
	rows := watch.Favorites()
	sortFavoriteRows(rows, a.menuBar.quotes, now, a.favoritesSortOrder(), a.menuBar.preferences.FavoritesSort.Custom)
	return rows
}

func compareOptionalRat(left, right *big.Rat, descending bool) int {
	switch {
	case left == nil && right != nil:
		return 1
	case left != nil && right == nil:
		return -1
	case left != nil && right != nil:
		result := left.Cmp(right)
		if descending {
			result = -result
		}
		return result
	}
	return 0
}

func compareOptionalPositiveInt64(left, right int64, descending bool) int {
	switch {
	case left <= 0 && right > 0:
		return 1
	case left > 0 && right <= 0:
		return -1
	case left > 0 && right > 0:
		result := cmp.Compare(left, right)
		if descending {
			result = -result
		}
		return result
	}
	return 0
}

func compareHoldingTieBreak(a, b portfolio.Row) int {
	if result := cmp.Compare(a.Instrument.Code, b.Instrument.Code); result != 0 {
		return result
	}
	if result := cmp.Compare(a.Instrument.Kind, b.Instrument.Kind); result != 0 {
		return result
	}
	return cmp.Compare(a.Instrument.CurrencyCode(), b.Instrument.CurrencyCode())
}

func customRankMap(custom []string) map[string]int {
	if len(custom) == 0 {
		return nil
	}
	rank := make(map[string]int, len(custom))
	for i, key := range custom {
		if _, exists := rank[key]; !exists {
			rank[key] = i
		}
	}
	return rank
}

func compareCustomRank(rank map[string]int, leftKey, rightKey string) int {
	leftIdx, leftOK := rank[leftKey]
	rightIdx, rightOK := rank[rightKey]
	switch {
	case leftOK && rightOK:
		return cmp.Compare(leftIdx, rightIdx)
	case leftOK:
		return -1
	case rightOK:
		return 1
	default:
		return 0
	}
}

func sortPositionRowsWith(rows []portfolio.Row, quotes map[market.Instrument]market.Quote, order ui.SortOrder, custom []string) {
	order = normalizeSortOrder(order, holdingSortOptions, defaultHoldingsSort)
	var rank map[string]int
	if order.Column == customSortColumn {
		rank = customRankMap(custom)
	}
	slices.SortFunc(rows, func(a, b portfolio.Row) int {
		switch order.Column {
		case customSortColumn:
			if result := compareCustomRank(rank, holdingSortKey(a.Instrument), holdingSortKey(b.Instrument)); result != 0 {
				return result
			}
			if result := compareOptionalRat(a.Value, b.Value, true); result != 0 {
				return result
			}
		case priceColumn:
			if result := compareOptionalPositiveInt64(quotes[a.Instrument].Latest().Price, quotes[b.Instrument].Latest().Price, order.Descending); result != 0 {
				return result
			}
		case quantityColumn:
			result := cmp.Compare(a.Quantity, b.Quantity)
			if order.Descending {
				result = -result
			}
			if result != 0 {
				return result
			}
		default:
			left, right := a.Value, b.Value
			switch order.Column {
			case floatingColumn:
				left, right = a.Floating, b.Floating
			case totalProfitColumn:
				left, right = a.TotalProfit, b.TotalProfit
			case dayColumn:
				left, right = a.DayProfit, b.DayProfit
			case weightColumn:
				left, right = a.Weight, b.Weight
			}
			if result := compareOptionalRat(left, right, order.Descending); result != 0 {
				return result
			}
		}
		return compareHoldingTieBreak(a, b)
	})
}

func favoriteChangeRatio(result quoteResult) *big.Rat {
	latest := result.quote.Latest()
	prev := result.quote.PreviousClose
	if latest.Price <= 0 || prev <= 0 {
		return nil
	}
	return big.NewRat(latest.Price-prev, prev)
}

func sortFavoriteRows(rows []market.Stock, quotes map[market.Instrument]quoteResult, now time.Time, order ui.SortOrder, custom []string) {
	order = normalizeSortOrder(order, favoriteSortOptions, defaultFavoritesSort)
	var rank map[string]int
	if order.Column == customSortColumn {
		rank = customRankMap(custom)
	}
	slices.SortFunc(rows, func(a, b market.Stock) int {
		switch order.Column {
		case customSortColumn:
			if result := compareCustomRank(rank, a.Code, b.Code); result != 0 {
				return result
			}
		case favCodeColumn:
			result := cmp.Compare(a.Code, b.Code)
			if order.Descending {
				result = -result
			}
			if result != 0 {
				return result
			}
		case favNameColumn:
			result := cmp.Compare(a.Title(), b.Title())
			if order.Descending {
				result = -result
			}
			if result != 0 {
				return result
			}
		case favExchangeColumn:
			result := cmp.Compare(a.Exchange, b.Exchange)
			if order.Descending {
				result = -result
			}
			if result != 0 {
				return result
			}
		case favOpenColumn:
			left := quotes[a.Instrument()].quote.OpeningPriceOn(now)
			right := quotes[b.Instrument()].quote.OpeningPriceOn(now)
			if result := compareOptionalPositiveInt64(left, right, order.Descending); result != 0 {
				return result
			}
		case favChangeColumn:
			left := favoriteChangeRatio(quotes[a.Instrument()])
			right := favoriteChangeRatio(quotes[b.Instrument()])
			if result := compareOptionalRat(left, right, order.Descending); result != 0 {
				return result
			}
		}
		return cmp.Compare(a.Code, b.Code)
	})
}

func reorderSlice[T any](items []T, moved []int, to int) []T {
	if len(moved) == 0 || to < 0 || to > len(items) {
		return slices.Clone(items)
	}
	picked := make([]T, 0, len(moved))
	for _, idx := range moved {
		if idx >= 0 && idx < len(items) {
			picked = append(picked, items[idx])
		}
	}
	if len(picked) == 0 {
		return slices.Clone(items)
	}
	rest := make([]T, 0, len(items)-len(picked))
	insertAt := 0
	for i, item := range items {
		if i == to {
			insertAt = len(rest)
		}
		if !slices.Contains(moved, i) {
			rest = append(rest, item)
		}
	}
	if to == len(items) {
		insertAt = len(rest)
	}
	return slices.Insert(rest, insertAt, picked...)
}

// mergeCustomOrder updates only the slots occupied by visible items so hidden rows
// (other currencies or cleared-today holdings) keep their relative positions.
func mergeCustomOrder(existing, visibleBefore, visibleAfter []string, active map[string]bool) []string {
	base := make([]string, 0, len(existing)+len(visibleBefore))
	seen := make(map[string]bool, len(existing)+len(visibleBefore))
	for _, key := range existing {
		if key == "" || seen[key] {
			continue
		}
		if active != nil && !active[key] {
			continue
		}
		seen[key] = true
		base = append(base, key)
	}
	for _, key := range visibleBefore {
		if key == "" || seen[key] {
			continue
		}
		seen[key] = true
		base = append(base, key)
	}
	if len(visibleAfter) == 0 {
		return base
	}
	visSet := make(map[string]bool, len(visibleAfter))
	for _, key := range visibleAfter {
		visSet[key] = true
	}
	out := slices.Clone(base)
	next := 0
	for i, key := range out {
		if visSet[key] && next < len(visibleAfter) {
			out[i] = visibleAfter[next]
			next++
		}
	}
	for ; next < len(visibleAfter); next++ {
		if !seen[visibleAfter[next]] {
			out = append(out, visibleAfter[next])
		}
	}
	return out
}

func (a *app) canPersistMenuBarPreferences() bool {
	return a.menuBar.preferencesLoaded || a.settings.path != ""
}

func (a *app) persistMenuBarPreferences() error {
	if !a.canPersistMenuBarPreferences() {
		return nil
	}
	if !a.menuBar.preferencesLoaded {
		existing := menuBarPreferences{HoldingsExpanded: true, FavoritesExpanded: true}
		if path, err := a.menuBarPreferencesPath(); err == nil {
			if data, err := os.ReadFile(path); err == nil {
				_ = json.Unmarshal(data, &existing)
			}
		}
		a.menuBar.preferences.HoldingsExpanded = existing.HoldingsExpanded
		a.menuBar.preferences.FavoritesExpanded = existing.FavoritesExpanded
		a.menuBar.preferencesLoaded = true
	}
	return a.saveMenuBarPreferences()
}

func (a *app) invalidateSortViews() {
	if a.window != nil {
		a.window.Invalidate()
	}
	a.menuBar.invalidate()
}

func (a *app) activeHoldingKeys() map[string]bool {
	if len(a.portfolio.snapshot.Rows) == 0 {
		return nil
	}
	active := make(map[string]bool, len(a.portfolio.snapshot.Rows))
	for _, row := range a.portfolio.snapshot.Rows {
		active[holdingSortKey(row.Instrument)] = true
	}
	return active
}

func (a *app) activeFavoriteKeys() map[string]bool {
	watch := a.market.watch
	if watch == nil {
		return nil
	}
	favs := watch.Favorites()
	active := make(map[string]bool, len(favs))
	for _, stock := range favs {
		active[stock.Code] = true
	}
	return active
}

func holdingRowKeys(rows []portfolio.Row) []string {
	keys := make([]string, len(rows))
	for i, row := range rows {
		keys[i] = holdingSortKey(row.Instrument)
	}
	return keys
}

func favoriteRowKeys(rows []market.Stock) []string {
	keys := make([]string, len(rows))
	for i, stock := range rows {
		keys[i] = stock.Code
	}
	return keys
}

func hasAnyKey(custom, keys []string) bool {
	if len(custom) == 0 || len(keys) == 0 {
		return false
	}
	set := make(map[string]bool, len(custom))
	for _, key := range custom {
		set[key] = true
	}
	for _, key := range keys {
		if set[key] {
			return true
		}
	}
	return false
}

func (a *app) setHoldingsSort(order ui.SortOrder, visible []portfolio.Row, onError func(error)) {
	order = normalizeSortOrder(order, holdingSortOptions, defaultHoldingsSort)
	pref := &a.menuBar.preferences.HoldingsSort
	if order.Column == customSortColumn && len(visible) > 0 && !hasAnyKey(pref.Custom, holdingRowKeys(visible)) {
		keys := holdingRowKeys(visible)
		pref.Custom = mergeCustomOrder(pref.Custom, keys, keys, a.activeHoldingKeys())
	}
	a.portfolio.sort = order
	pref.Column = order.Column
	pref.Descending = order.Descending
	a.finishSortMutation(onError)
}

func (a *app) setFavoritesSort(order ui.SortOrder, visible []market.Stock, onError func(error)) {
	order = normalizeSortOrder(order, favoriteSortOptions, defaultFavoritesSort)
	pref := &a.menuBar.preferences.FavoritesSort
	if order.Column == customSortColumn && len(visible) > 0 && !hasAnyKey(pref.Custom, favoriteRowKeys(visible)) {
		keys := favoriteRowKeys(visible)
		pref.Custom = mergeCustomOrder(pref.Custom, keys, keys, a.activeFavoriteKeys())
	}
	a.favoritesSort = order
	pref.Column = order.Column
	pref.Descending = order.Descending
	a.finishSortMutation(onError)
}

func (a *app) reorderHoldings(visible []portfolio.Row, moved []int, to int, onError func(error)) {
	before := holdingRowKeys(visible)
	after := reorderSlice(before, moved, to)
	if slices.Equal(before, after) && a.holdingsSortOrder().Column == customSortColumn {
		return
	}
	pref := &a.menuBar.preferences.HoldingsSort
	pref.Custom = mergeCustomOrder(pref.Custom, before, after, a.activeHoldingKeys())
	a.portfolio.sort = ui.SortOrder{Column: customSortColumn}
	pref.Column = customSortColumn
	pref.Descending = false
	a.finishSortMutation(onError)
}

func (a *app) reorderFavorites(visible []market.Stock, moved []int, to int, onError func(error)) {
	before := favoriteRowKeys(visible)
	after := reorderSlice(before, moved, to)
	if slices.Equal(before, after) && a.favoritesSortOrder().Column == customSortColumn {
		return
	}
	pref := &a.menuBar.preferences.FavoritesSort
	pref.Custom = mergeCustomOrder(pref.Custom, before, after, a.activeFavoriteKeys())
	a.favoritesSort = ui.SortOrder{Column: customSortColumn}
	pref.Column = customSortColumn
	pref.Descending = false
	a.finishSortMutation(onError)
}

func (a *app) pruneFavoriteCustomOrder(code string) {
	pref := &a.menuBar.preferences.FavoritesSort
	if !slices.Contains(pref.Custom, code) {
		return
	}
	pref.Custom = slices.DeleteFunc(slices.Clone(pref.Custom), func(key string) bool { return key == code })
	_ = a.persistMenuBarPreferences()
}

func (a *app) finishSortMutation(onError func(error)) {
	if err := a.persistMenuBarPreferences(); err != nil {
		if onError != nil {
			onError(fmt.Errorf("无法保存排序设置 · %w", err))
		}
	} else if onError != nil {
		onError(nil)
	}
	a.invalidateSortViews()
}

func sortSummaryLabel(options []sortOption, order ui.SortOrder) string {
	if order.Column == customSortColumn {
		return "自定义"
	}
	arrow := "↑"
	if order.Descending {
		arrow = "↓"
	}
	for _, opt := range options {
		if opt.column == order.Column {
			return opt.label + " " + arrow
		}
	}
	return "默认"
}

func buildSortMenu(m *ui.Menu, options []sortOption, current ui.SortOrder, onSelect func(ui.SortOrder)) {
	m.MaxWidth(180)
	isCustom := current.Column == customSortColumn
	if m.Item("自定义顺序").Radio(isCustom).Chosen() {
		onSelect(ui.SortOrder{Column: customSortColumn})
		return
	}
	m.Separator()
	for _, opt := range options {
		active := !isCustom && current.Column == opt.column
		if m.Item(opt.label).ID(opt.column).Radio(active).Chosen() {
			if active {
				onSelect(ui.SortOrder{Column: opt.column, Descending: !current.Descending})
			} else {
				onSelect(ui.SortOrder{Column: opt.column, Descending: opt.defaultDesc})
			}
			return
		}
	}
	if !isCustom {
		m.Separator()
		if m.Item("升序").Radio(!current.Descending).Chosen() {
			onSelect(ui.SortOrder{Column: current.Column, Descending: false})
			return
		}
		if m.Item("降序").Radio(current.Descending).Chosen() {
			onSelect(ui.SortOrder{Column: current.Column, Descending: true})
			return
		}
	}
}

func toolbarSortButton(c *ui.Context, label string, options []sortOption, current ui.SortOrder, onSelect func(ui.SortOrder)) ui.Element {
	summary := sortSummaryLabel(options, current)
	return secondaryAction(c, "排序："+summary).Label(label).Value(summary).PopoverMenuButton(func(m *ui.Menu) {
		buildSortMenu(m, options, current, onSelect)
	}, ui.PopoverMenuButtonOptions{
		At: ui.AnchorBottomEnd, Self: ui.AnchorTopEnd,
		Panel: func(panel ui.Element) {
			_, height := c.Size()
			panel.MaxHeight(max(180, height-140))
		},
	})
}

func menuBarSortButton(c *ui.Context, label string, options []sortOption, current ui.SortOrder, onSelect func(ui.SortOrder)) ui.Element {
	t := c.Theme()
	summary := sortSummaryLabel(options, current)
	btn := ui.ButtonBase(c).Label(label).Value(summary).Shrink(0).
		Padding(2, 6).MinHeight(22).Radius(t.Radius).Cursor(ui.CursorPointer)
	if btn.Pressed() {
		btn.Background(t.SurfacePressed)
	} else if btn.Hovered() {
		btn.Background(t.SurfaceHover)
	}
	btn.Children(func() {
		ui.Text(c, summary).FontSize(11).TextColor(t.TextMuted).SingleLine()
	})
	return btn.PopoverMenuButton(func(m *ui.Menu) {
		buildSortMenu(m, options, current, onSelect)
	}, ui.PopoverMenuButtonOptions{
		At: ui.AnchorBottomEnd, Self: ui.AnchorTopEnd,
		Panel: func(panel ui.Element) {
			_, height := c.Size()
			panel.MaxHeight(min(260, max(160, height-64)))
		},
	})
}
