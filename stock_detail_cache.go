package main

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"adata/internal/localfile"
	"adata/internal/market"
)

const (
	maxCachedStocks      = 64
	stockInfoMaxAge      = 7 * 24 * time.Hour
	sectorsMaxAge        = 24 * time.Hour
	reportMaxAge         = 24 * time.Hour
	popularMaxAge        = 10 * time.Minute
	calendarMaxAge       = 7 * 24 * time.Hour
	intradayCacheTTL     = time.Minute
	shortSeriesCacheTTL  = 5 * time.Minute
	longSeriesCacheTTL   = 15 * time.Minute
	sessionCacheMaxAge   = 72 * time.Hour
	longSeriesMaxAge     = 7 * 24 * time.Hour
	billboardPendingTTL  = 10 * time.Minute
	billboardFinalMaxAge = 30 * 24 * time.Hour
)

type cachedEntry[T any] struct {
	At    time.Time `json:"at"`
	Value T         `json:"value"`
}

// cachedDayQuote stores non-realtime quote fields for a single trading date.
// Latest price, intraday high, and intraday low are intentionally excluded.
type cachedDayQuote struct {
	Date          string    `json:"date"`
	At            time.Time `json:"at"`
	Open          *float64  `json:"open,omitempty"`
	PreviousClose *float64  `json:"previous_close,omitempty"`
	Volume        *float64  `json:"volume,omitempty"`
	Amount        *float64  `json:"amount,omitempty"`
	Turnover      *float64  `json:"turnover,omitempty"`
}

type cachedIntraday struct {
	PreviousClose int64                `json:"previous_close,omitempty"`
	Minutes       []market.MinuteQuote `json:"minutes"`
}

type cachedStockFile struct {
	UpdatedAt time.Time                            `json:"updated_at"`
	Stock     *cachedEntry[market.Stock]           `json:"stock,omitempty"`
	DayQuote  *cachedDayQuote                      `json:"day_quote,omitempty"`
	Intraday  *cachedEntry[cachedIntraday]         `json:"intraday,omitempty"`
	Series    map[string]cachedEntry[[]market.Bar] `json:"series,omitempty"`
	Sectors   *cachedEntry[[]market.Sector]        `json:"sectors,omitempty"`
	Flows     *cachedEntry[[]market.Flow]          `json:"flows,omitempty"`
	Billboard map[string]cachedEntry[market.Billboard] `json:"billboard,omitempty"`
	Report    *cachedEntry[*market.Report]         `json:"report,omitempty"`
}

type cachedSharedFile struct {
	Popular  *cachedEntry[[]market.PopularStock] `json:"popular,omitempty"`
	Calendar map[int]cachedEntry[[]string]       `json:"calendar,omitempty"`
}

type stockDetailCache struct {
	dir    string
	stocks map[string]*cachedStockFile
	shared cachedSharedFile
}

func (a *app) openDetailCache() {
	dir, err := os.UserConfigDir()
	if err != nil {
		return
	}
	a.openDetailCacheAt(filepath.Join(dir, "aData", "stock-details"))
}

func (a *app) openDetailCacheAt(dir string) {
	a.detailCache.dir = dir
	if dir == "" {
		return
	}
	data, err := os.ReadFile(filepath.Join(dir, "shared.json"))
	if err != nil {
		return
	}
	var shared cachedSharedFile
	if json.Unmarshal(data, &shared) != nil {
		return
	}
	if shared.Popular != nil && (shared.Popular.At.IsZero() || len(shared.Popular.Value) == 0) {
		shared.Popular = nil
	}
	for year, entry := range shared.Calendar {
		if entry.At.IsZero() || len(entry.Value) == 0 {
			delete(shared.Calendar, year)
		}
	}
	a.detailCache.shared = shared
}

func (c *stockDetailCache) stock(code string) *cachedStockFile {
	if market.SecurityByCode(code).Code != code {
		return nil
	}
	if file, ok := c.stocks[code]; ok {
		return file
	}
	if c.dir == "" {
		return nil
	}
	data, err := os.ReadFile(filepath.Join(c.dir, code+".json"))
	if err != nil {
		return nil
	}
	var file cachedStockFile
	if json.Unmarshal(data, &file) != nil {
		return nil
	}
	sanitizeCachedStock(code, &file)
	if c.stocks == nil {
		c.stocks = make(map[string]*cachedStockFile)
	}
	c.stocks[code] = &file
	return &file
}

func (c *stockDetailCache) updateStock(code string, edit func(*cachedStockFile)) {
	if market.SecurityByCode(code).Code != code {
		return
	}
	file := c.stock(code)
	if file == nil {
		file = &cachedStockFile{}
		if c.stocks == nil {
			c.stocks = make(map[string]*cachedStockFile)
		}
		c.stocks[code] = file
	}
	edit(file)
	file.UpdatedAt = time.Now()
	if len(c.stocks) > maxCachedStocks {
		c.evictMemoryStocks(code)
	}
	if c.dir == "" {
		return
	}
	if err := os.MkdirAll(c.dir, 0o700); err != nil {
		return
	}
	if data, err := json.Marshal(file); err == nil {
		_ = localfile.Write(filepath.Join(c.dir, code+".json"), append(data, '\n'))
		c.pruneDiskStocks()
	}
}

func (c *stockDetailCache) evictMemoryStocks(keep string) {
	var oldestCode string
	var oldestAt time.Time
	for code, file := range c.stocks {
		if code == keep {
			continue
		}
		if oldestCode == "" || file.UpdatedAt.Before(oldestAt) {
			oldestCode, oldestAt = code, file.UpdatedAt
		}
	}
	if oldestCode != "" {
		delete(c.stocks, oldestCode)
	}
}

func (c *stockDetailCache) pruneDiskStocks() {
	entries, err := os.ReadDir(c.dir)
	if err != nil {
		return
	}
	type diskItem struct {
		name string
		at   time.Time
	}
	var items []diskItem
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || name == "shared.json" || !strings.HasSuffix(name, ".json") || strings.HasPrefix(name, ".") {
			continue
		}
		code := strings.TrimSuffix(name, ".json")
		if market.SecurityByCode(code).Code != code {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		items = append(items, diskItem{name: name, at: info.ModTime()})
	}
	if len(items) <= maxCachedStocks {
		return
	}
	slices.SortFunc(items, func(a, b diskItem) int { return a.at.Compare(b.at) })
	for _, item := range items[:len(items)-maxCachedStocks] {
		code := strings.TrimSuffix(item.name, ".json")
		delete(c.stocks, code)
		_ = os.Remove(filepath.Join(c.dir, item.name))
	}
}

func (c *stockDetailCache) saveShared() {
	if c.dir == "" {
		return
	}
	if err := os.MkdirAll(c.dir, 0o700); err != nil {
		return
	}
	if data, err := json.Marshal(c.shared); err == nil {
		_ = localfile.Write(filepath.Join(c.dir, "shared.json"), append(data, '\n'))
	}
}

func (c *stockDetailCache) saveStockInfo(code string, stock market.Stock, at time.Time) {
	c.updateStock(code, func(file *cachedStockFile) {
		if file.Stock != nil && stock.Listed == "" {
			stock.Listed = file.Stock.Value.Listed
		}
		file.Stock = &cachedEntry[market.Stock]{At: at, Value: stock}
	})
}

func (c *stockDetailCache) stockFresh(code string, now time.Time) bool {
	file := c.stock(code)
	if file == nil || file.Stock == nil {
		return false
	}
	if market.IsHongKong(code) && !market.ValidCurrency(file.Stock.Value.Currency) {
		return false
	}
	return fixedFresh(file.Stock.At, now, stockInfoMaxAge)
}

func (c *stockDetailCache) saveDayQuote(code string, day cachedDayQuote) {
	c.updateStock(code, func(file *cachedStockFile) {
		file.DayQuote = &day
	})
}

func (c *stockDetailCache) saveIntraday(code string, value cachedIntraday, at time.Time) {
	if len(value.Minutes) == 0 {
		return
	}
	c.updateStock(code, func(file *cachedStockFile) {
		file.Intraday = &cachedEntry[cachedIntraday]{At: at, Value: value}
	})
}

func seriesKey(period market.Period, adjust market.Adjustment) string {
	return fmt.Sprintf("%d:%d", period, adjust)
}

func (c *stockDetailCache) saveSeries(code string, period market.Period, adjust market.Adjustment, bars []market.Bar, at time.Time) {
	if len(bars) == 0 {
		return
	}
	c.updateStock(code, func(file *cachedStockFile) {
		if file.Series == nil {
			file.Series = make(map[string]cachedEntry[[]market.Bar])
		}
		file.Series[seriesKey(period, adjust)] = cachedEntry[[]market.Bar]{At: at, Value: bars}
	})
}

func (c *stockDetailCache) saveSectors(code string, sectors []market.Sector, at time.Time) {
	c.updateStock(code, func(file *cachedStockFile) {
		file.Sectors = &cachedEntry[[]market.Sector]{At: at, Value: sectors}
	})
}

func (c *stockDetailCache) saveFlows(code string, flows []market.Flow, at time.Time) {
	c.updateStock(code, func(file *cachedStockFile) {
		file.Flows = &cachedEntry[[]market.Flow]{At: at, Value: flows}
	})
}

func (c *stockDetailCache) saveBillboard(code, date string, value market.Billboard, at time.Time) {
	if date == "" {
		return
	}
	c.updateStock(code, func(file *cachedStockFile) {
		if file.Billboard == nil {
			file.Billboard = make(map[string]cachedEntry[market.Billboard])
		}
		file.Billboard[date] = cachedEntry[market.Billboard]{At: at, Value: value}
	})
}

func (c *stockDetailCache) saveReport(code string, report *market.Report, at time.Time) {
	c.updateStock(code, func(file *cachedStockFile) {
		file.Report = &cachedEntry[*market.Report]{At: at, Value: report}
	})
}

func (c *stockDetailCache) popular() (cachedEntry[[]market.PopularStock], bool) {
	if c.shared.Popular == nil || len(c.shared.Popular.Value) == 0 {
		return cachedEntry[[]market.PopularStock]{}, false
	}
	return *c.shared.Popular, true
}

func (c *stockDetailCache) savePopular(rows []market.PopularStock, at time.Time) {
	if len(rows) == 0 {
		return
	}
	c.shared.Popular = &cachedEntry[[]market.PopularStock]{At: at, Value: rows}
	c.saveShared()
}

func (c *stockDetailCache) calendar(year int) (cachedEntry[[]string], bool) {
	entry, ok := c.shared.Calendar[year]
	if !ok || len(entry.Value) == 0 {
		return cachedEntry[[]string]{}, false
	}
	return entry, true
}

func (c *stockDetailCache) saveCalendar(year int, days []string, at time.Time) {
	if len(days) == 0 {
		return
	}
	if c.shared.Calendar == nil {
		c.shared.Calendar = make(map[int]cachedEntry[[]string])
	}
	c.shared.Calendar[year] = cachedEntry[[]string]{At: at, Value: days}
	c.saveShared()
}

func sanitizeCachedStock(code string, file *cachedStockFile) {
	parsed := market.SecurityByCode(code)
	if file.Stock != nil {
		s := file.Stock.Value
		if file.Stock.At.IsZero() || s.Code != code || s.Exchange != parsed.Exchange {
			file.Stock = nil
		} else if s.Exchange == "HK" && s.Currency != "" && !market.ValidCurrency(s.Currency) {
			file.Stock.Value.Currency = ""
		}
	}
	if q := file.DayQuote; q != nil {
		if q.At.IsZero() || len(q.Date) != len(time.DateOnly) {
			file.DayQuote = nil
		} else {
			q.Open = cleanPositiveFloat(q.Open)
			q.PreviousClose = cleanPositiveFloat(q.PreviousClose)
			q.Volume = cleanNonNegativeFloat(q.Volume)
			q.Amount = cleanNonNegativeFloat(q.Amount)
			q.Turnover = cleanNonNegativeFloat(q.Turnover)
		}
	}
	if file.Intraday != nil {
		minutes := slices.DeleteFunc(file.Intraday.Value.Minutes, func(m market.MinuteQuote) bool {
			return m.At.IsZero() || m.Price <= 0 || m.Average < 0
		})
		if file.Intraday.At.IsZero() || len(minutes) == 0 {
			file.Intraday = nil
		} else {
			file.Intraday.Value.Minutes = minutes
		}
	}
	for key, series := range file.Series {
		bars := slices.DeleteFunc(series.Value, func(b market.Bar) bool {
			return b.At.IsZero() || !validFiniteBar(b)
		})
		if series.At.IsZero() || len(bars) == 0 {
			delete(file.Series, key)
		} else {
			series.Value = bars
			file.Series[key] = series
		}
	}
	if file.Sectors != nil && file.Sectors.At.IsZero() {
		file.Sectors = nil
	}
	if file.Flows != nil && file.Flows.At.IsZero() {
		file.Flows = nil
	}
	for date, item := range file.Billboard {
		if item.At.IsZero() || len(date) != len(time.DateOnly) {
			delete(file.Billboard, date)
		}
	}
	if file.Report != nil && file.Report.At.IsZero() {
		file.Report = nil
	}
}

func validFiniteBar(b market.Bar) bool {
	for _, v := range []float64{b.Open, b.High, b.Low, b.Close} {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return false
		}
	}
	if b.Low > min(b.Open, b.Close) || b.High < max(b.Open, b.Close) {
		return false
	}
	for _, ptr := range []*float64{b.Volume, b.Amount, b.PreviousClose, b.Turnover} {
		if ptr != nil && (math.IsNaN(*ptr) || math.IsInf(*ptr, 0)) {
			return false
		}
	}
	return true
}

func cleanPositiveFloat(v *float64) *float64 {
	if v == nil || math.IsNaN(*v) || math.IsInf(*v, 0) || *v <= 0 {
		return nil
	}
	return v
}

func cleanNonNegativeFloat(v *float64) *float64 {
	if v == nil || math.IsNaN(*v) || math.IsInf(*v, 0) || *v < 0 {
		return nil
	}
	return v
}

func fixedFresh(fetchedAt, now time.Time, maxAge time.Duration) bool {
	if fetchedAt.IsZero() || now.Before(fetchedAt) {
		return false
	}
	return now.Sub(fetchedAt) < maxAge
}

func tradingWindowBounds(code string) (openMin, closeMin int) {
	if market.IsHongKong(code) {
		return 9 * 60, 16*60 + 15
	}
	return 9*60 + 15, 15*60 + 10
}

func tradingWindowOverlap(code string, start, end time.Time) bool {
	start, end = start.In(market.Beijing), end.In(market.Beijing)
	if !end.After(start) {
		return false
	}
	if end.Sub(start) >= 7*24*time.Hour {
		return true
	}
	openMin, closeMin := tradingWindowBounds(code)
	day := time.Date(start.Year(), start.Month(), start.Day(), 0, 0, 0, 0, market.Beijing)
	for !day.After(end) {
		if wd := day.Weekday(); wd != time.Saturday && wd != time.Sunday {
			winStart := day.Add(time.Duration(openMin) * time.Minute)
			winEnd := day.Add(time.Duration(closeMin) * time.Minute)
			if start.Before(winEnd) && end.After(winStart) {
				return true
			}
		}
		day = day.AddDate(0, 0, 1)
	}
	return false
}

// sessionFresh keeps post-close and weekend entries valid until the next trading window opens.
func sessionFresh(code string, fetchedAt, now time.Time, intradayTTL, maxAge time.Duration) bool {
	if !fixedFresh(fetchedAt, now, maxAge) {
		return false
	}
	if now.Sub(fetchedAt) < intradayTTL {
		return true
	}
	return !tradingWindowOverlap(code, fetchedAt, now)
}

// dayQuoteSameSession reports whether no weekday trading session after q.Date has opened by now.
func dayQuoteSameSession(code string, q *cachedDayQuote, now time.Time) bool {
	if q == nil || !fixedFresh(q.At, now, sessionCacheMaxAge) {
		return false
	}
	quoteDay, err := time.ParseInLocation(time.DateOnly, q.Date, market.Beijing)
	if err != nil {
		return false
	}
	now = now.In(market.Beijing)
	openMin, _ := tradingWindowBounds(code)
	for day := quoteDay.AddDate(0, 0, 1); !day.After(now); day = day.AddDate(0, 0, 1) {
		if wd := day.Weekday(); wd != time.Saturday && wd != time.Sunday {
			if !now.Before(day.Add(time.Duration(openMin) * time.Minute)) {
				return false
			}
		}
	}
	return true
}

func billboardFresh(date string, entry cachedEntry[market.Billboard], now time.Time) bool {
	if entry.At.IsZero() || now.Before(entry.At) || entry.Value.SeatError != "" {
		return false
	}
	now = now.In(market.Beijing)
	today := now.Format(time.DateOnly)
	const settledMinute = 18*60 + 30
	fetched := entry.At.In(market.Beijing)
	finalized := entry.Value.Published && (date < today ||
		date == today && now.Hour()*60+now.Minute() >= settledMinute && fetched.Hour()*60+fetched.Minute() >= settledMinute)
	if finalized {
		return now.Sub(entry.At) < billboardFinalMaxAge
	}
	return now.Sub(entry.At) < billboardPendingTTL
}

func chartCachePolicy(period int) (intradayTTL, maxAge time.Duration) {
	switch period {
	case weekChart, monthChart, yearChart:
		return longSeriesCacheTTL, longSeriesMaxAge
	default:
		return shortSeriesCacheTTL, sessionCacheMaxAge
	}
}

func (a *app) hydrateStockDetail(d *stockDetail) {
	code := d.stock.Code
	if d.stock.Exchange != "HK" && (d.stock.Name == "" || d.stock.Listed == "") {
		if i := slices.IndexFunc(a.market.catalog.value, func(s market.Stock) bool { return s.Code == code }); i >= 0 {
			cat := a.market.catalog.value[i]
			if d.stock.Name == "" {
				d.stock.Name = cat.Name
			}
			if d.stock.Listed == "" {
				d.stock.Listed = cat.Listed
			}
		}
	}
	if entry, ok := a.detailCache.popular(); ok && entry.At.After(d.popular.at) {
		d.popular.value, d.popular.at = entry.Value, entry.At
	}
	file := a.detailCache.stock(code)
	if file == nil {
		if d.stock.Name != "" || market.ValidCurrency(d.stock.Currency) || d.stock.Listed != "" {
			a.detailCache.saveStockInfo(code, d.stock, time.Now())
		}
		return
	}
	if file.Stock != nil {
		cached := file.Stock.Value
		if d.stock.Name == "" && cached.Name != "" {
			d.stock.Name = cached.Name
		}
		if d.stock.Listed == "" && cached.Listed != "" {
			d.stock.Listed = cached.Listed
		}
		if d.stock.Exchange == "HK" && !market.ValidCurrency(d.stock.Currency) && market.ValidCurrency(cached.Currency) {
			d.stock.Currency = cached.Currency
		}
	}
	if d.stock.Name != "" && (file.Stock == nil || file.Stock.Value != d.stock &&
		(d.stock.Exchange != "HK" || market.ValidCurrency(d.stock.Currency))) {
		a.detailCache.saveStockInfo(code, d.stock, time.Now())
	}
	if file.DayQuote != nil {
		copyQuote := *file.DayQuote
		d.dayQuote = &copyQuote
	}
	if file.Intraday != nil && file.Intraday.At.After(d.intraday.at) {
		d.intraday.value = cachedIntraday{
			PreviousClose: file.Intraday.Value.PreviousClose,
			Minutes:       slices.Clone(file.Intraday.Value.Minutes),
		}
		d.intraday.at = file.Intraday.At
	}
	for adj := market.Unadjusted; adj <= market.BackwardAdjusted; adj++ {
		if entry, ok := file.Series[seriesKey(market.Day, adj)]; ok {
			slot := d.chartSlotFor(chartChoice{period: dayChart, adjust: adj})
			if entry.At.After(slot.at) {
				slot.value, slot.at = candleData(entry.Value), entry.At
			}
		}
		if entry, ok := file.Series[seriesKey(market.Week, adj)]; ok {
			slot := d.chartSlotFor(chartChoice{period: weekChart, adjust: adj})
			if entry.At.After(slot.at) {
				slot.value, slot.at = candleData(entry.Value), entry.At
			}
		}
		if entry, ok := file.Series[seriesKey(market.Month, adj)]; ok {
			monthSlot := d.chartSlotFor(chartChoice{period: monthChart, adjust: adj})
			if entry.At.After(monthSlot.at) {
				monthSlot.value, monthSlot.at = candleData(entry.Value), entry.At
			}
			if years := aggregateYearBars(entry.Value); len(years) > 0 {
				yearSlot := d.chartSlotFor(chartChoice{period: yearChart, adjust: adj})
				if entry.At.After(yearSlot.at) {
					yearData := candleData(years)
					yearData.raw = entry.Value
					yearSlot.value, yearSlot.at = yearData, entry.At
				}
			}
		}
	}
	if entry, ok := file.Series[seriesKey(market.FiveMinutes, market.Unadjusted)]; ok && entry.At.After(d.minutes.at) {
		d.minutes.value, d.minutes.at = minuteCharts(entry.Value, code), entry.At
	}
	if file.Sectors != nil && file.Sectors.At.After(d.sectors.at) {
		d.sectors.value, d.sectors.at = slices.Clone(file.Sectors.Value), file.Sectors.At
	}
	if file.Flows != nil && file.Flows.At.After(d.flows.at) {
		d.flows.value, d.flows.at = slices.Clone(file.Flows.Value), file.Flows.At
	}
	for date, entry := range file.Billboard {
		if existing := d.billboard[date]; existing == nil || entry.At.After(existing.at) {
			d.billboard[date] = &marketRead[market.Billboard]{value: entry.Value, at: entry.At}
		}
	}
	if file.Report != nil && file.Report.At.After(d.report.at) {
		d.report.value, d.report.at = file.Report.Value, file.Report.At
	}
}
