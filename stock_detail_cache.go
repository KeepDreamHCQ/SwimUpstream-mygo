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

	"swimupstream/internal/localfile"
	"swimupstream/internal/market"
)

const (
	maxCachedStocks      = 64
	maxCachedLimitPools  = 65
	stockInfoMaxAge      = 7 * 24 * time.Hour
	quoteMetaMaxAge      = 5 * time.Minute
	sectorsMaxAge        = 24 * time.Hour
	plateMaxAge          = 30 * time.Minute
	reportMaxAge         = 24 * time.Hour
	overviewMaxAge       = 24 * time.Hour
	noticesMaxAge        = 15 * time.Minute
	popularMaxAge        = 10 * time.Minute
	hotRankMaxAge        = 15 * time.Minute
	limitUpMaxAge        = 30 * time.Minute
	billboardDatesMaxAge = 30 * time.Minute
	calendarMaxAge       = 7 * 24 * time.Hour
	thsTradeDaysMaxAge   = 12 * time.Hour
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
	UpdatedAt  time.Time                                      `json:"updated_at"`
	Stock      *cachedEntry[market.Stock]                     `json:"stock,omitempty"`
	DayQuote   *cachedDayQuote                                `json:"day_quote,omitempty"`
	QuoteMeta  *cachedEntry[market.QuoteMeta]                 `json:"quote_meta,omitempty"`
	Intraday   *cachedEntry[cachedIntraday]                   `json:"intraday,omitempty"`
	Series     map[string]cachedEntry[[]market.Bar]           `json:"series,omitempty"`
	Sectors    *cachedEntry[[]market.Sector]                  `json:"sectors,omitempty"`
	Plate      *cachedEntry[market.PlateAnalysis]             `json:"plate,omitempty"`
	Flows      *cachedEntry[[]market.Flow]                    `json:"flows,omitempty"`
	Fund       *cachedEntry[market.FundAnalysis]              `json:"fund,omitempty"`
	DailyFlow  *cachedEntry[[]market.FundDailyPoint]          `json:"daily_flow,omitempty"`
	Billboard  map[string]cachedEntry[market.Billboard]       `json:"billboard,omitempty"`
	BillDates  *cachedEntry[[]market.BillboardHistoryDate]    `json:"bill_dates,omitempty"`
	StockBill  map[string]cachedEntry[market.StockBillboard]  `json:"stock_bill,omitempty"`
	HotRank    *cachedEntry[market.StockHotRank]              `json:"hot_rank,omitempty"`
	LimitUps   *cachedEntry[[]market.LimitUpRecord]           `json:"limit_ups,omitempty"`
	Report     *cachedEntry[*market.Report]                   `json:"report,omitempty"`
	Overview   *cachedEntry[market.OverviewData]              `json:"overview,omitempty"`
	Notices    *cachedEntry[[]market.StockNotice]             `json:"notices,omitempty"`
}

type cachedSharedFile struct {
	Popular       *cachedEntry[[]market.PopularStock]               `json:"popular,omitempty"`
	Calendar      map[int]cachedEntry[[]string]                     `json:"calendar,omitempty"`
	THSTradeDays  *cachedEntry[[]string]                            `json:"ths_trade_days,omitempty"`
	LimitPools    map[string]cachedEntry[[]market.LimitUpPoolEntry] `json:"limit_pools,omitempty"`
	IndexIntraday *cachedEntry[cachedIntraday]                      `json:"index_intraday,omitempty"`
	IndexSeries   map[string]cachedEntry[[]market.Bar]              `json:"index_series,omitempty"`
}

type stockDetailCache struct {
	dir    string
	stocks map[string]*cachedStockFile
	shared cachedSharedFile
}

func (a *app) openDetailCache() {
	dir, err := localfile.ConfigDir()
	if err != nil {
		return
	}
	a.openDetailCacheAt(filepath.Join(dir, "stock-details"))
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
	if shared.THSTradeDays != nil && (shared.THSTradeDays.At.IsZero() || len(shared.THSTradeDays.Value) == 0) {
		shared.THSTradeDays = nil
	}
	for date, entry := range shared.LimitPools {
		if entry.At.IsZero() || len(date) != len(time.DateOnly) {
			delete(shared.LimitPools, date)
		}
	}
	if shared.IndexIntraday != nil {
		minutes := slices.DeleteFunc(shared.IndexIntraday.Value.Minutes, func(m market.MinuteQuote) bool {
			return m.At.IsZero() || m.Price <= 0 || m.Average < 0
		})
		if shared.IndexIntraday.At.IsZero() || len(minutes) == 0 {
			shared.IndexIntraday = nil
		} else {
			shared.IndexIntraday.Value.Minutes = minutes
		}
	}
	for key, series := range shared.IndexSeries {
		bars := slices.DeleteFunc(series.Value, func(b market.Bar) bool {
			return b.At.IsZero() || !validFiniteBar(b)
		})
		if series.At.IsZero() || len(bars) == 0 {
			delete(shared.IndexSeries, key)
		} else {
			series.Value = bars
			shared.IndexSeries[key] = series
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

func (c *stockDetailCache) saveQuoteMeta(code string, meta market.QuoteMeta, at time.Time) {
	meta.OrderBook = nil
	c.updateStock(code, func(file *cachedStockFile) {
		file.QuoteMeta = &cachedEntry[market.QuoteMeta]{At: at, Value: meta}
	})
}

func (c *stockDetailCache) savePlate(code string, plate market.PlateAnalysis, at time.Time) {
	c.updateStock(code, func(file *cachedStockFile) {
		file.Plate = &cachedEntry[market.PlateAnalysis]{At: at, Value: plate}
	})
}

func (c *stockDetailCache) saveFund(code string, fund market.FundAnalysis, at time.Time) {
	c.updateStock(code, func(file *cachedStockFile) {
		file.Fund = &cachedEntry[market.FundAnalysis]{At: at, Value: fund}
	})
}

func (c *stockDetailCache) saveDailyFlow(code string, rows []market.FundDailyPoint, at time.Time) {
	if len(rows) == 0 {
		return
	}
	c.updateStock(code, func(file *cachedStockFile) {
		file.DailyFlow = &cachedEntry[[]market.FundDailyPoint]{At: at, Value: slices.Clone(rows)}
	})
}

func (c *stockDetailCache) saveBillDates(code string, dates []market.BillboardHistoryDate, at time.Time) {
	c.updateStock(code, func(file *cachedStockFile) {
		file.BillDates = &cachedEntry[[]market.BillboardHistoryDate]{At: at, Value: dates}
	})
}

func (c *stockDetailCache) saveStockBillboard(code, date string, value market.StockBillboard, at time.Time) {
	if date == "" {
		return
	}
	c.updateStock(code, func(file *cachedStockFile) {
		if file.StockBill == nil {
			file.StockBill = make(map[string]cachedEntry[market.StockBillboard])
		}
		file.StockBill[date] = cachedEntry[market.StockBillboard]{At: at, Value: value}
	})
}

func (c *stockDetailCache) saveHotRank(code string, rank market.StockHotRank, at time.Time) {
	c.updateStock(code, func(file *cachedStockFile) {
		file.HotRank = &cachedEntry[market.StockHotRank]{At: at, Value: rank}
	})
}

func (c *stockDetailCache) saveLimitUps(code string, rows []market.LimitUpRecord, at time.Time) {
	c.updateStock(code, func(file *cachedStockFile) {
		file.LimitUps = &cachedEntry[[]market.LimitUpRecord]{At: at, Value: rows}
	})
}

func (c *stockDetailCache) saveOverview(code string, ov market.OverviewData, at time.Time) {
	c.updateStock(code, func(file *cachedStockFile) {
		file.Overview = &cachedEntry[market.OverviewData]{At: at, Value: ov}
	})
}

func (c *stockDetailCache) saveNotices(code string, rows []market.StockNotice, at time.Time) {
	c.updateStock(code, func(file *cachedStockFile) {
		file.Notices = &cachedEntry[[]market.StockNotice]{At: at, Value: rows}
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

func (c *stockDetailCache) thsTradeDays(now time.Time) ([]string, bool) {
	if c.shared.THSTradeDays == nil || !fixedFresh(c.shared.THSTradeDays.At, now, thsTradeDaysMaxAge) {
		return nil, false
	}
	return slices.Clone(c.shared.THSTradeDays.Value), true
}

func (c *stockDetailCache) saveTHSTradeDays(days []string, at time.Time) {
	if len(days) == 0 {
		return
	}
	c.shared.THSTradeDays = &cachedEntry[[]string]{At: at, Value: slices.Clone(days)}
	c.saveShared()
}

func (c *stockDetailCache) indexIntraday() (cachedEntry[cachedIntraday], bool) {
	if c.shared.IndexIntraday == nil || len(c.shared.IndexIntraday.Value.Minutes) == 0 {
		return cachedEntry[cachedIntraday]{}, false
	}
	return cachedEntry[cachedIntraday]{
		At: c.shared.IndexIntraday.At,
		Value: cachedIntraday{
			PreviousClose: c.shared.IndexIntraday.Value.PreviousClose,
			Minutes:       slices.Clone(c.shared.IndexIntraday.Value.Minutes),
		},
	}, true
}

func (c *stockDetailCache) saveIndexIntraday(value cachedIntraday, at time.Time) {
	if len(value.Minutes) == 0 {
		return
	}
	c.shared.IndexIntraday = &cachedEntry[cachedIntraday]{
		At: at,
		Value: cachedIntraday{
			PreviousClose: value.PreviousClose,
			Minutes:       slices.Clone(value.Minutes),
		},
	}
	c.saveShared()
}

func (c *stockDetailCache) indexSeries(period market.Period) (cachedEntry[[]market.Bar], bool) {
	entry, ok := c.shared.IndexSeries[seriesKey(period, market.Unadjusted)]
	if !ok || len(entry.Value) == 0 {
		return cachedEntry[[]market.Bar]{}, false
	}
	return cachedEntry[[]market.Bar]{At: entry.At, Value: slices.Clone(entry.Value)}, true
}

func (c *stockDetailCache) saveIndexSeries(period market.Period, bars []market.Bar, at time.Time) {
	if len(bars) == 0 {
		return
	}
	if c.shared.IndexSeries == nil {
		c.shared.IndexSeries = make(map[string]cachedEntry[[]market.Bar])
	}
	c.shared.IndexSeries[seriesKey(period, market.Unadjusted)] = cachedEntry[[]market.Bar]{
		At:    at,
		Value: slices.Clone(bars),
	}
	c.saveShared()
}

func (c *stockDetailCache) limitPool(date string, now time.Time) ([]market.LimitUpPoolEntry, bool) {
	entry, ok := c.shared.LimitPools[date]
	if !ok || entry.At.IsZero() {
		return nil, false
	}
	today := now.In(market.Beijing).Format(time.DateOnly)
	if date < today {
		if now.Sub(entry.At) < 30*24*time.Hour {
			return slices.Clone(entry.Value), true
		}
		return nil, false
	}
	if now.Sub(entry.At) < time.Minute {
		return slices.Clone(entry.Value), true
	}
	return nil, false
}

func (c *stockDetailCache) saveLimitPool(date string, rows []market.LimitUpPoolEntry, at time.Time) {
	if len(date) != len(time.DateOnly) {
		return
	}
	if c.shared.LimitPools == nil {
		c.shared.LimitPools = make(map[string]cachedEntry[[]market.LimitUpPoolEntry])
	}
	c.shared.LimitPools[date] = cachedEntry[[]market.LimitUpPoolEntry]{At: at, Value: slices.Clone(rows)}
	if len(c.shared.LimitPools) > maxCachedLimitPools {
		dates := make([]string, 0, len(c.shared.LimitPools))
		for d := range c.shared.LimitPools {
			dates = append(dates, d)
		}
		slices.Sort(dates)
		for _, old := range dates[:len(dates)-maxCachedLimitPools] {
			delete(c.shared.LimitPools, old)
		}
	}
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
	if file.QuoteMeta != nil && file.QuoteMeta.At.IsZero() {
		file.QuoteMeta = nil
	}
	if file.Plate != nil && file.Plate.At.IsZero() {
		file.Plate = nil
	}
	if file.Fund != nil && file.Fund.At.IsZero() {
		file.Fund = nil
	}
	if file.DailyFlow != nil {
		rows := slices.DeleteFunc(file.DailyFlow.Value, func(pt market.FundDailyPoint) bool {
			return len(pt.Date) != len(time.DateOnly) || math.IsNaN(pt.MainNetIn) || math.IsInf(pt.MainNetIn, 0)
		})
		if file.DailyFlow.At.IsZero() || len(rows) == 0 {
			file.DailyFlow = nil
		} else {
			file.DailyFlow.Value = rows
		}
	}
	if file.BillDates != nil && file.BillDates.At.IsZero() {
		file.BillDates = nil
	}
	for date, item := range file.StockBill {
		if item.At.IsZero() || len(date) != len(time.DateOnly) {
			delete(file.StockBill, date)
		}
	}
	if file.HotRank != nil && file.HotRank.At.IsZero() {
		file.HotRank = nil
	}
	if file.LimitUps != nil && file.LimitUps.At.IsZero() {
		file.LimitUps = nil
	}
	if file.Overview != nil && file.Overview.At.IsZero() {
		file.Overview = nil
	}
	if file.Notices != nil && file.Notices.At.IsZero() {
		file.Notices = nil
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
			if quarters := aggregateQuarterBars(entry.Value); len(quarters) > 0 {
				quarterSlot := d.chartSlotFor(chartChoice{period: quarterChart, adjust: adj})
				if entry.At.After(quarterSlot.at) {
					qData := candleData(quarters)
					qData.raw = entry.Value
					quarterSlot.value, quarterSlot.at = qData, entry.At
				}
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
	if entry, ok := file.Series[seriesKey(market.OneMinute, market.Unadjusted)]; ok && entry.At.After(d.oneMinute.at) {
		d.oneMinute.value, d.oneMinute.at = candleData(entry.Value), entry.At
	}
	if file.QuoteMeta != nil && file.QuoteMeta.At.After(d.quoteMeta.at) {
		d.quoteMeta.value, d.quoteMeta.at = file.QuoteMeta.Value, file.QuoteMeta.At
	}
	if file.Sectors != nil && file.Sectors.At.After(d.sectors.at) {
		d.sectors.value, d.sectors.at = slices.Clone(file.Sectors.Value), file.Sectors.At
	}
	if file.Plate != nil && file.Plate.At.After(d.plate.at) {
		d.plate.value, d.plate.at = file.Plate.Value, file.Plate.At
	} else if file.Sectors != nil && d.plate.at.IsZero() && len(file.Sectors.Value) > 0 {
		d.plate.value, d.plate.at = legacySectorsToPlate(file.Sectors.Value), file.Sectors.At
	}
	if file.Flows != nil && file.Flows.At.After(d.flows.at) {
		d.flows.value, d.flows.at = slices.Clone(file.Flows.Value), file.Flows.At
	}
	if file.Fund != nil && file.Fund.At.After(d.fund.at) {
		d.fund.value, d.fund.at = file.Fund.Value, file.Fund.At
	} else if file.Flows != nil && d.fund.at.IsZero() && len(file.Flows.Value) > 0 {
		d.fund.value, d.fund.at = market.FundAnalysis{LegacyFlows: slices.Clone(file.Flows.Value)}, file.Flows.At
	}
	if file.DailyFlow != nil && file.DailyFlow.At.After(d.dailyFlow.at) {
		d.dailyFlow.value, d.dailyFlow.at = slices.Clone(file.DailyFlow.Value), file.DailyFlow.At
	}
	for date, entry := range file.Billboard {
		if existing := d.billboard[date]; existing == nil || entry.At.After(existing.at) {
			d.billboard[date] = &marketRead[market.Billboard]{value: entry.Value, at: entry.At}
		}
		if existing := d.stockBill[date]; existing == nil && len(entry.Value.Records) > 0 {
			d.stockBill[date] = &marketRead[market.StockBillboard]{value: legacyBillboardToStock(date, entry.Value), at: entry.At}
		}
	}
	if file.BillDates != nil && file.BillDates.At.After(d.billDates.at) {
		d.billDates.value, d.billDates.at = slices.Clone(file.BillDates.Value), file.BillDates.At
	} else if d.billDates.at.IsZero() && len(d.stockBill) > 0 {
		var dates []market.BillboardHistoryDate
		for date := range d.stockBill {
			dates = append(dates, market.BillboardHistoryDate{Date: date, RangeDays: 1})
		}
		slices.SortFunc(dates, func(a, b market.BillboardHistoryDate) int { return strings.Compare(b.Date, a.Date) })
		d.billDates.value, d.billDates.at = dates, time.Now()
	}
	for date, entry := range file.StockBill {
		if existing := d.stockBill[date]; existing == nil || entry.At.After(existing.at) {
			d.stockBill[date] = &marketRead[market.StockBillboard]{value: entry.Value, at: entry.At}
		}
	}
	if file.HotRank != nil && file.HotRank.At.After(d.hotRank.at) {
		d.hotRank.value, d.hotRank.at = file.HotRank.Value, file.HotRank.At
	}
	if file.LimitUps != nil && file.LimitUps.At.After(d.limitUps.at) {
		d.limitUps.value, d.limitUps.at = slices.Clone(file.LimitUps.Value), file.LimitUps.At
	}
	if file.Report != nil && file.Report.At.After(d.report.at) {
		d.report.value, d.report.at = file.Report.Value, file.Report.At
	}
	if file.Overview != nil && file.Overview.At.After(d.overview.at) {
		d.overview.value, d.overview.at = file.Overview.Value, file.Overview.At
	} else if file.Report != nil && d.overview.at.IsZero() && file.Report.Value != nil {
		d.overview.value = market.OverviewData{
			Profile:      market.CompanyProfile{ListedDate: d.stock.Listed},
			LegacyReport: file.Report.Value,
		}
		d.overview.at = file.Report.At
	}
	if file.Notices != nil && file.Notices.At.After(d.notices.at) {
		d.notices.value, d.notices.at = slices.Clone(file.Notices.Value), file.Notices.At
	}
}

func legacySectorsToPlate(rows []market.Sector) market.PlateAnalysis {
	var out market.PlateAnalysis
	for _, s := range rows {
		item := market.PlateItem{Name: s.Name, Code: s.Code}
		switch s.Kind {
		case "行业":
			out.Industries = append(out.Industries, item)
		case "地域":
			out.Areas = append(out.Areas, item)
		default:
			out.Concepts = append(out.Concepts, item)
		}
	}
	if len(out.Industries) > 0 {
		p := out.Industries[len(out.Industries)-1]
		out.Primary = &p
	}
	return out
}

func legacyBillboardToStock(date string, b market.Billboard) market.StockBillboard {
	var r market.BillboardRange
	r.RangeType = "1"
	r.StartDate, r.EndDate = date, date
	for _, rec := range b.Records {
		if rec.Reason != "" {
			r.Reasons = append(r.Reasons, rec.Reason)
		}
		if r.BuyValue == nil {
			r.BuyValue, r.SellValue, r.NetValue = rec.Buy, rec.Sell, rec.Net
		}
	}
	for i, seat := range b.Seats {
		bs := market.BillboardSeat{
			Name:      seat.Name,
			ShortName: seat.Name,
			Rank:      i + 1,
			Buy:       seat.Buy,
			Sell:      seat.Sell,
			Net:       seat.Net,
		}
		if seat.Net != nil && *seat.Net < 0 {
			r.SellSeats = append(r.SellSeats, bs)
		} else {
			r.BuySeats = append(r.BuySeats, bs)
		}
	}
	return market.StockBillboard{Date: date, Ranges: []market.BillboardRange{r}}
}
