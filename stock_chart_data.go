package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"sort"
	"strings"
	"time"

	"swimupstream/internal/market"
	"swimupstream/internal/portfolio"
)

const (
	intradayChart = iota
	fiveDayChart
	dayChart
	weekChart
	monthChart
	quarterChart
	yearChart
	twoHourChart
	hourChart
	halfHourChart
	quarterHourChart
	fiveMinuteChart
	oneMinuteChart
)

var chartPeriods = [...]string{"分时", "五日", "日 K", "周 K", "月 K", "季 K", "年 K", "120 分", "60 分", "30 分", "15 分", "5 分", "1 分"}
var averages = [...]int{5, 10, 30, 60}

const defaultCandleCount = 240

type chartChoice struct {
	period int
	adjust market.Adjustment
}

type chartIndicators struct {
	ma                                         [len(averages)]bool
	average, prevClose, extremes, tradeMarkers bool
	volume, volumeMA, macd, boll               bool
}

func defaultChartIndicators() chartIndicators {
	return chartIndicators{
		average:      true,
		prevClose:    true,
		tradeMarkers: true,
		volume:       true,
		volumeMA:     true,
		macd:         true,
	}
}

func (d *stockDetail) resetChart() {
	d.period, d.adjust = dayChart, market.ForwardAdjusted
	d.showSHIndex = true
	d.showMainFlow = true
	d.indicatorMenuOpen = false
	d.resetChartZoom()
	d.indicators = defaultChartIndicators()
}

func (d *stockDetail) resetChartZoom() {
	d.candleZoom, d.cursor = candleZoom{}, -1
}

type candleZoom struct {
	count, offset float64 // Number of visible candles and candles to their right.
}

func (z candleZoom) fit(total int) candleZoom {
	if z.count == 0 {
		z.count = defaultCandleCount
	}
	z.count = min(float64(total), max(1, z.count))
	z.offset = min(float64(total)-z.count, max(0, z.offset))
	return z
}

func (z candleZoom) bounds(total int) (start, end int) {
	z = z.fit(total)
	count := int(math.Round(z.count))
	end = max(count, total-int(math.Round(z.offset)))
	return end - count, end
}

func (z candleZoom) canPan(total int) bool {
	start, end := z.bounds(total)
	return end-start < total
}

func (d *stockDetail) zoomCandles(total int, count, anchor float64) {
	z := d.candleZoom.fit(total)
	count = min(float64(total), max(1, count))
	if count != z.count {
		// Keep the candle under the pointer in place until a history edge is reached.
		anchor = min(1, max(0, anchor))
		offset := z.offset + (z.count-count)*(1-anchor)
		d.candleZoom = candleZoom{count: count, offset: offset}.fit(total)
		d.cursor = -1
	}
}

func (d *stockDetail) panCandles(total int, delta float64) bool {
	if delta == 0 || math.IsNaN(delta) || math.IsInf(delta, 0) {
		return false
	}
	z := d.candleZoom.fit(total)
	next := candleZoom{count: z.count, offset: z.offset + delta}.fit(total)
	if next.offset == z.offset {
		return false
	}
	d.candleZoom = next
	d.cursor = -1
	return true
}

func (d *stockDetail) chartChoice() chartChoice {
	return chartChoice{period: d.period, adjust: d.adjust}
}

func (d *stockDetail) chartSlot() *marketRead[chartData] {
	return d.chartSlotFor(d.chartChoice())
}

func (d *stockDetail) chartSlotFor(key chartChoice) *marketRead[chartData] {
	if d.charts[key] == nil {
		d.charts[key] = new(marketRead[chartData])
	}
	return d.charts[key]
}

type indicatorValues struct {
	ma                  [len(averages)]float64
	boll, upper, lower  float64
	volumeMA            float64
	dif, dea, histogram float64
}

type chartPoint struct {
	bar     market.Bar
	x       float32
	average float64
	values  indicatorValues
}

type chartData struct {
	points        []chartPoint
	raw           []market.Bar
	line          bool
	previousClose float64
	sessions      int
}

func (data chartData) xAt(i int) float32 {
	if data.line {
		return data.points[i].x
	}
	return (float32(i) + 0.5) / float32(len(data.points))
}

func chartSeriesPeriod(period int) (market.Period, bool) {
	switch period {
	case dayChart:
		return market.Day, true
	case weekChart:
		return market.Week, true
	case monthChart, quarterChart, yearChart:
		return market.Month, true
	default:
		return 0, false
	}
}

func aggregateQuarterBars(bars []market.Bar) []market.Bar {
	return aggregateBars(bars, func(at time.Time) (int, bool) {
		at = at.In(market.Beijing)
		return at.Year()*4 + (int(at.Month())-1)/3, true
	})
}

func aggregateYearBars(bars []market.Bar) []market.Bar {
	return aggregateBars(bars, func(at time.Time) (int, bool) { return at.In(market.Beijing).Year(), true })
}

func (a *app) loadChart(ctx context.Context, code string, choice chartChoice, now time.Time) (chartData, error) {
	now = now.In(market.Beijing)
	var start time.Time
	period, ok := chartSeriesPeriod(choice.period)
	if !ok {
		return chartData{}, errors.New("未知行情周期")
	}
	switch choice.period {
	case dayChart:
		start = now.AddDate(-2, 0, 0)
	case weekChart:
		start = now.AddDate(-6, 0, 0)
	case monthChart, quarterChart, yearChart:
		start = time.Date(1990, 1, 1, 0, 0, 0, 0, market.Beijing)
	}
	bars, err := a.data.Series(ctx, code, period, choice.adjust, start, now)
	if err != nil {
		return chartData{}, err
	}
	raw := bars
	if choice.period == quarterChart {
		bars = aggregateQuarterBars(bars)
	} else if choice.period == yearChart {
		bars = aggregateYearBars(bars)
	}
	if len(bars) == 0 {
		return chartData{}, errors.New("该周期暂无有效行情")
	}
	data := candleData(bars)
	data.raw = raw
	return data, nil
}

func usesMinuteBars(period int) bool {
	return period == fiveDayChart || (period >= twoHourChart && period <= fiveMinuteChart)
}

func (a *app) loadMinuteCharts(ctx context.Context, code string, now time.Time) ([len(chartPeriods)]chartData, error) {
	now = now.In(market.Beijing)
	bars, err := a.data.Series(ctx, code, market.FiveMinutes, market.Unadjusted, now.AddDate(0, 0, -45), now)
	if err != nil {
		return [len(chartPeriods)]chartData{}, err
	}
	return minuteCharts(bars, code), nil
}

func minuteCharts(bars []market.Bar, code string) [len(chartPeriods)]chartData {
	var result [len(chartPeriods)]chartData
	result[fiveDayChart], result[fiveMinuteChart] = fiveDayData(bars, code), candleData(bars)
	for i, interval := range [...]int{120, 60, 30, 15} {
		grouped := aggregateBars(bars, func(at time.Time) (int, bool) { return minuteBucket(at, interval, code) })
		result[twoHourChart+i] = candleData(grouped)
	}
	return result
}

func minuteBucket(at time.Time, interval int, code string) (int, bool) {
	at = at.In(market.Beijing)
	session := market.TradingSessionFor(code, at)
	if session < 0 {
		return 0, false
	}
	elapsed := at.Hour()*60 + at.Minute() - market.SessionBounds(code)[session][0]
	// Both feeds are normalized to candle closing time.
	bucket := max(0, elapsed-1) / interval
	return (at.Year()*366+at.YearDay())*240 + session*120 + bucket, true
}

// A group keeps its first open, last close, extremes and sums of known totals.
func aggregateBars(bars []market.Bar, group func(time.Time) (int, bool)) []market.Bar {
	var result []market.Bar
	var last int
	sum := func(a, b *float64) *float64 {
		if a == nil || b == nil {
			return nil
		}
		value := *a + *b
		return &value
	}
	for _, bar := range bars {
		key, valid := group(bar.At)
		if !valid {
			continue
		}
		if len(result) == 0 || key != last {
			result = append(result, bar)
			last = key
			continue
		}
		current := &result[len(result)-1]
		current.At, current.Close = bar.At, bar.Close
		current.High, current.Low = max(current.High, bar.High), min(current.Low, bar.Low)
		current.Volume, current.Amount = sum(current.Volume, bar.Volume), sum(current.Amount, bar.Amount)
	}
	return result
}

func candleData(bars []market.Bar) chartData {
	if len(bars) == 0 {
		return chartData{}
	}
	values := calculateIndicators(bars)
	points := make([]chartPoint, len(bars))
	for i, bar := range bars {
		points[i] = chartPoint{bar: bar, values: values[i]}
	}
	return chartData{points: points, raw: bars}
}

func calculateIndicators(bars []market.Bar) []indicatorValues {
	result := make([]indicatorValues, len(bars))
	if len(bars) == 0 {
		return result
	}
	nan := math.NaN()
	fast, slow, signal := bars[0].Close, bars[0].Close, 0.0
	for i, bar := range bars {
		out := &result[i]
		for j, period := range averages {
			out.ma[j] = nan
			if i+1 >= period {
				sum := 0.0
				for _, sample := range bars[i+1-period : i+1] {
					sum += sample.Close
				}
				out.ma[j] = sum / float64(period)
			}
		}
		out.boll, out.upper, out.lower = nan, nan, nan
		if i >= 19 {
			samples := bars[i-19 : i+1]
			sum := 0.0
			for _, sample := range samples {
				sum += sample.Close
			}
			out.boll = sum / 20
			variance := 0.0
			for _, sample := range samples {
				diff := sample.Close - out.boll
				variance += diff * diff
			}
			delta := 2 * math.Sqrt(variance/20)
			out.upper, out.lower = out.boll+delta, out.boll-delta
		}
		out.volumeMA = nan
		if i >= 4 {
			sum := 0.0
			for _, sample := range bars[i-4 : i+1] {
				if sample.Volume == nil {
					sum = nan
					break
				}
				sum += *sample.Volume
			}
			out.volumeMA = sum / 5
		}
		// Standard recursive EMA, warmed up using bars before the visible range.
		fast += (bar.Close - fast) * (2.0 / 13)
		slow += (bar.Close - slow) * (2.0 / 27)
		diff := fast - slow
		signal += (diff - signal) * (2.0 / 10)
		out.dif, out.dea, out.histogram = nan, nan, nan
		if i >= 33 {
			out.dif, out.dea, out.histogram = diff, signal, 2*(diff-signal)
		}
	}
	return result
}

func sessionOffset(at time.Time, code string) (offset, duration float32) {
	at = at.In(market.Beijing)
	minute := at.Hour()*60 + at.Minute()
	for _, session := range market.SessionBounds(code) {
		length := session[1] - session[0]
		offset += float32(min(max(minute-session[0], 0), length))
		duration += float32(length)
	}
	return
}

func intradayData(quote market.Quote, code string) chartData {
	points := make([]chartPoint, len(quote.Minutes))
	for i, minute := range quote.Minutes {
		offset, duration := sessionOffset(minute.At, code)
		points[i] = chartPoint{
			bar: market.Bar{At: minute.At, Close: float64(minute.Price) / market.PriceScale},
			x:   offset / duration, average: float64(minute.Average) / market.PriceScale,
		}
	}
	return chartData{points: points, line: true, previousClose: float64(quote.PreviousClose) / market.PriceScale, sessions: 1}
}

func fiveDayData(bars []market.Bar, code string) chartData {
	start, count, day := len(bars), 0, ""
	for start > 0 {
		date := bars[start-1].At.In(market.Beijing).Format(time.DateOnly)
		if date != day {
			if count == 5 {
				break
			}
			day = date
			count++
		}
		start--
	}
	points := make([]chartPoint, len(bars)-start)
	day, index := "", -1
	for i, bar := range bars[start:] {
		if next := bar.At.In(market.Beijing).Format(time.DateOnly); day != next {
			day = next
			index++
		}
		offset, duration := sessionOffset(bar.At, code)
		points[i] = chartPoint{bar: bar, x: (float32(index) + offset/duration) / float32(count)}
	}
	return chartData{points: points, line: true, sessions: count}
}

type shanghaiIndexState struct {
	intraday  marketRead[market.Quote]
	oneMinute marketRead[[]market.Bar]
	fiveMin   marketRead[[]market.Bar]
	series    map[market.Period]*marketRead[[]market.Bar]
}

func (s *shanghaiIndexState) seriesSlot(period market.Period) *marketRead[[]market.Bar] {
	if s.series == nil {
		s.series = make(map[market.Period]*marketRead[[]market.Bar])
	}
	if s.series[period] == nil {
		s.series[period] = new(marketRead[[]market.Bar])
	}
	return s.series[period]
}

type indexOverlayPoint struct {
	valid  bool
	value  float64 // SSE Composite index level.
	pct    float64 // Relative change from the aligned baseline (e.g. 0.0125 for +1.25%).
	mapped float64 // Equivalent level mapped onto the stock price Y-axis.
}

type indexOverlay struct {
	points        []indexOverlayPoint
	previousClose float64
	hasAny        bool
}

type indexOverlayStatus struct {
	loading bool
	err     error
	hasData bool
	overlay indexOverlay
}

func (a *app) hydrateShanghaiIndex(period int) {
	switch {
	case period == intradayChart:
		if a.shIndex.intraday.at.IsZero() {
			if entry, ok := a.detailCache.indexIntraday(); ok && len(entry.Value.Minutes) > 0 {
				a.shIndex.intraday.value = market.Quote{
					PreviousClose: entry.Value.PreviousClose,
					Minutes:       entry.Value.Minutes,
					Last:          entry.Value.Minutes[len(entry.Value.Minutes)-1],
				}
				a.shIndex.intraday.at = entry.At
			}
		}
	case period == oneMinuteChart:
		if a.shIndex.oneMinute.at.IsZero() {
			if entry, ok := a.detailCache.indexSeries(market.OneMinute); ok {
				a.shIndex.oneMinute.value, a.shIndex.oneMinute.at = entry.Value, entry.At
			}
		}
	case usesMinuteBars(period):
		if a.shIndex.fiveMin.at.IsZero() {
			if entry, ok := a.detailCache.indexSeries(market.FiveMinutes); ok {
				a.shIndex.fiveMin.value, a.shIndex.fiveMin.at = entry.Value, entry.At
			}
		}
	default:
		if sp, ok := chartSeriesPeriod(period); ok {
			slot := a.shIndex.seriesSlot(sp)
			if slot.at.IsZero() {
				if entry, cached := a.detailCache.indexSeries(sp); cached {
					slot.value, slot.at = entry.Value, entry.At
				}
			}
		}
	}
}

func (a *app) loadShanghaiIndex(period int, force bool) {
	a.hydrateShanghaiIndex(period)
	scope := a.ctx
	if scope == nil {
		scope = context.Background()
	}
	now := time.Now()
	const shCode = "000001"

	if period == intradayChart {
		stale := force || len(a.shIndex.intraday.value.Minutes) == 0 ||
			!sessionFresh(shCode, a.shIndex.intraday.at, now, intradayCacheTTL, sessionCacheMaxAge)
		readSection(a, scope, &a.shIndex.intraday, stale, func(ctx context.Context) (market.Quote, error) {
			return a.data.ShanghaiIndexIntraday(ctx)
		}, func(q market.Quote, at time.Time) {
			a.detailCache.saveIndexIntraday(cachedIntraday{
				PreviousClose: q.PreviousClose,
				Minutes:       slices.Clone(q.Minutes),
			}, at)
		})
		return
	}
	if period == oneMinuteChart {
		stale := force || !sessionFresh(shCode, a.shIndex.oneMinute.at, now, intradayCacheTTL, sessionCacheMaxAge)
		readSection(a, scope, &a.shIndex.oneMinute, stale, func(ctx context.Context) ([]market.Bar, error) {
			nowBJ := time.Now().In(market.Beijing)
			return a.data.ShanghaiIndexSeries(ctx, market.OneMinute, nowBJ.AddDate(0, 0, -5), nowBJ)
		}, func(bars []market.Bar, at time.Time) {
			a.detailCache.saveIndexSeries(market.OneMinute, bars, at)
		})
		return
	}
	if usesMinuteBars(period) {
		stale := force || !sessionFresh(shCode, a.shIndex.fiveMin.at, now, shortSeriesCacheTTL, sessionCacheMaxAge)
		readSection(a, scope, &a.shIndex.fiveMin, stale, func(ctx context.Context) ([]market.Bar, error) {
			nowBJ := time.Now().In(market.Beijing)
			return a.data.ShanghaiIndexSeries(ctx, market.FiveMinutes, nowBJ.AddDate(0, 0, -45), nowBJ)
		}, func(bars []market.Bar, at time.Time) {
			a.detailCache.saveIndexSeries(market.FiveMinutes, bars, at)
		})
		return
	}
	sp, ok := chartSeriesPeriod(period)
	if !ok {
		return
	}
	slot := a.shIndex.seriesSlot(sp)
	intradayTTL, maxAge := chartCachePolicy(period)
	stale := force || !sessionFresh(shCode, slot.at, now, intradayTTL, maxAge)
	readSection(a, scope, slot, stale, func(ctx context.Context) ([]market.Bar, error) {
		nowBJ := time.Now().In(market.Beijing)
		var start time.Time
		switch sp {
		case market.Day:
			start = nowBJ.AddDate(-2, 0, 0)
		case market.Week:
			start = nowBJ.AddDate(-6, 0, 0)
		case market.Month:
			start = time.Date(1990, 1, 1, 0, 0, 0, 0, market.Beijing)
		}
		return a.data.ShanghaiIndexSeries(ctx, sp, start, nowBJ)
	}, func(bars []market.Bar, at time.Time) {
		a.detailCache.saveIndexSeries(sp, bars, at)
	})
}

func (a *app) shanghaiIndexOverlay(period int, data chartData) indexOverlayStatus {
	a.hydrateShanghaiIndex(period)
	var status indexOverlayStatus
	var idxQuote market.Quote
	var idxBars []market.Bar
	switch {
	case period == intradayChart:
		status.loading = a.shIndex.intraday.busy()
		status.err = a.shIndex.intraday.err
		idxQuote = a.shIndex.intraday.value
		status.hasData = len(idxQuote.Minutes) > 0
	case period == oneMinuteChart:
		status.loading = a.shIndex.oneMinute.busy()
		status.err = a.shIndex.oneMinute.err
		idxBars = a.shIndex.oneMinute.value
		status.hasData = len(idxBars) > 0
	case usesMinuteBars(period):
		status.loading = a.shIndex.fiveMin.busy()
		status.err = a.shIndex.fiveMin.err
		idxBars = a.shIndex.fiveMin.value
		status.hasData = len(idxBars) > 0
	default:
		if sp, ok := chartSeriesPeriod(period); ok {
			slot := a.shIndex.seriesSlot(sp)
			status.loading = slot.busy()
			status.err = slot.err
			idxBars = slot.value
			status.hasData = len(idxBars) > 0
		}
	}
	if status.hasData && len(data.points) > 0 {
		status.overlay = alignIndexOverlay(data.points, period, data.previousClose, idxQuote, idxBars)
	}
	return status
}

func indexBarKey(at time.Time, period int) string {
	at = at.In(market.Beijing)
	switch period {
	case dayChart:
		return at.Format(time.DateOnly)
	case weekChart:
		year, week := at.ISOWeek()
		return fmt.Sprintf("%04d-W%02d", year, week)
	case monthChart:
		return at.Format("2006-01")
	case quarterChart:
		return fmt.Sprintf("%04d-Q%d", at.Year(), (int(at.Month())-1)/3+1)
	case yearChart:
		return at.Format("2006")
	default:
		return at.Format("2006-01-02 15:04")
	}
}

func alignIndexOverlay(points []chartPoint, period int, stockPreClose float64, idxQuote market.Quote, idxBars []market.Bar) indexOverlay {
	if len(points) == 0 {
		return indexOverlay{}
	}
	raw := make([]float64, len(points))
	matched := make([]bool, len(points))

	if period == intradayChart {
		if len(idxQuote.Minutes) == 0 {
			return indexOverlay{}
		}
		stockDay := points[len(points)-1].bar.At.In(market.Beijing).Format(time.DateOnly)
		idxDay := idxQuote.Minutes[len(idxQuote.Minutes)-1].At.In(market.Beijing).Format(time.DateOnly)
		if stockDay != idxDay {
			return indexOverlay{}
		}
		byMinute := make(map[string]float64, len(idxQuote.Minutes))
		for _, m := range idxQuote.Minutes {
			if m.Price > 0 {
				byMinute[m.At.In(market.Beijing).Format("2006-01-02 15:04")] = float64(m.Price) / market.PriceScale
			}
		}
		for i, pt := range points {
			if v, ok := byMinute[pt.bar.At.In(market.Beijing).Format("2006-01-02 15:04")]; ok && v > 0 {
				raw[i], matched[i] = v, true
			}
		}
	} else {
		if len(idxBars) == 0 {
			return indexOverlay{}
		}
		bars := idxBars
		switch period {
		case quarterChart:
			bars = aggregateQuarterBars(idxBars)
		case yearChart:
			bars = aggregateYearBars(idxBars)
		case twoHourChart:
			bars = aggregateBars(idxBars, func(at time.Time) (int, bool) { return minuteBucket(at, 120, market.ShanghaiIndex.Code) })
		case hourChart:
			bars = aggregateBars(idxBars, func(at time.Time) (int, bool) { return minuteBucket(at, 60, market.ShanghaiIndex.Code) })
		case halfHourChart:
			bars = aggregateBars(idxBars, func(at time.Time) (int, bool) { return minuteBucket(at, 30, market.ShanghaiIndex.Code) })
		case quarterHourChart:
			bars = aggregateBars(idxBars, func(at time.Time) (int, bool) { return minuteBucket(at, 15, market.ShanghaiIndex.Code) })
		}
		byKey := make(map[string]float64, len(bars))
		for _, b := range bars {
			if b.Close > 0 {
				byKey[indexBarKey(b.At, period)] = b.Close
			}
		}
		for i, pt := range points {
			if v, ok := byKey[indexBarKey(pt.bar.At, period)]; ok && v > 0 {
				raw[i], matched[i] = v, true
			}
		}
	}

	firstValid := -1
	for i := range points {
		if matched[i] && points[i].bar.Close > 0 {
			firstValid = i
			break
		}
	}
	if firstValid < 0 {
		return indexOverlay{}
	}

	var stockBase, idxBase float64
	overlay := indexOverlay{points: make([]indexOverlayPoint, len(points))}
	if period == intradayChart {
		idxPre := float64(idxQuote.PreviousClose) / market.PriceScale
		overlay.previousClose = idxPre
		if stockPreClose > 0 && idxPre > 0 {
			stockBase, idxBase = stockPreClose, idxPre
		} else {
			stockBase, idxBase = points[firstValid].bar.Close, raw[firstValid]
		}
	} else {
		stockBase, idxBase = points[firstValid].bar.Close, raw[firstValid]
	}
	if stockBase <= 0 || idxBase <= 0 {
		return indexOverlay{}
	}

	for i := range points {
		if !matched[i] {
			continue
		}
		pct := (raw[i] - idxBase) / idxBase
		mapped := stockBase * (1 + pct)
		if math.IsNaN(mapped) || math.IsInf(mapped, 0) {
			continue
		}
		overlay.points[i] = indexOverlayPoint{
			valid:  true,
			value:  raw[i],
			pct:    pct,
			mapped: mapped,
		}
		overlay.hasAny = true
	}
	return overlay
}

type mainFlowPoint struct {
	valid   bool
	net     float64  // Main-force net inflow (元 or 港元): >0 inflow, <0 outflow.
	inflow  *float64 // Cumulative main inflow (intraday when available).
	outflow *float64 // Cumulative main outflow (intraday when available).
}

type mainFlowOverlay struct {
	points   []mainFlowPoint
	intraday bool
	hasAny   bool
}

type mainFlowStatus struct {
	supported bool
	loading   bool
	err       error
	hasData   bool
	overlay   mainFlowOverlay
}

func supportsMainFlowPeriod(period int) bool {
	switch period {
	case intradayChart, dayChart, weekChart, monthChart:
		return true
	default:
		return false
	}
}

func mergeDailyMainFlows(emDaily, tencentDaily []market.FundDailyPoint, legacy []market.Flow) []market.FundDailyPoint {
	byDate := make(map[string]float64, len(emDaily)+len(tencentDaily)+len(legacy))
	put := func(date string, net float64) {
		if len(date) != len(time.DateOnly) || math.IsNaN(net) || math.IsInf(net, 0) {
			return
		}
		byDate[date] = net
	}
	for _, row := range legacy {
		if row.Main != nil {
			put(row.Date, *row.Main)
		}
	}
	for _, pt := range emDaily {
		put(pt.Date, pt.MainNetIn)
	}
	for _, pt := range tencentDaily {
		put(pt.Date, pt.MainNetIn)
	}
	if len(byDate) == 0 {
		return nil
	}
	out := make([]market.FundDailyPoint, 0, len(byDate))
	for date, net := range byDate {
		out = append(out, market.FundDailyPoint{Date: date, MainNetIn: net})
	}
	slices.SortFunc(out, func(a, b market.FundDailyPoint) int { return strings.Compare(a.Date, b.Date) })
	return out
}

func alignMainFlowOverlay(points []chartPoint, period int, fund market.FundAnalysis, fundAt time.Time, emDaily []market.FundDailyPoint) mainFlowOverlay {
	if len(points) == 0 || !supportsMainFlowPeriod(period) {
		return mainFlowOverlay{}
	}
	overlay := mainFlowOverlay{
		points:   make([]mainFlowPoint, len(points)),
		intraday: period == intradayChart,
	}
	if period == intradayChart {
		if len(fund.Intraday) == 0 {
			return overlay
		}
		stockDay := points[len(points)-1].bar.At.In(market.Beijing).Format(time.DateOnly)
		var fundDay string
		for _, pt := range fund.Intraday {
			if pt.Date != "" {
				fundDay = pt.Date
				break
			}
		}
		if fundDay == "" && len(fund.Daily) > 0 {
			fundDay = fund.Daily[len(fund.Daily)-1].Date
		}
		if fundDay == "" && !fundAt.IsZero() {
			fundDay = fundAt.In(market.Beijing).Format(time.DateOnly)
		}
		if fundDay == "" || fundDay != stockDay {
			return overlay
		}
		byMinute := make(map[string]market.FundIntradayPoint, len(fund.Intraday))
		for _, pt := range fund.Intraday {
			if pt.Time != "" && !math.IsNaN(pt.MainNetInflow) && !math.IsInf(pt.MainNetInflow, 0) {
				byMinute[pt.Time] = pt
			}
		}
		for i, pt := range points {
			key := pt.bar.At.In(market.Beijing).Format("15:04")
			if fp, ok := byMinute[key]; ok {
				overlay.points[i] = mainFlowPoint{
					valid:   true,
					net:     fp.MainNetInflow,
					inflow:  fp.MainInflow,
					outflow: fp.MainOutflow,
				}
				overlay.hasAny = true
			}
		}
		return overlay
	}

	daily := mergeDailyMainFlows(emDaily, fund.Daily, fund.LegacyFlows)
	if len(daily) == 0 {
		return overlay
	}
	if period == dayChart {
		byDate := make(map[string]float64, len(daily))
		for _, pt := range daily {
			byDate[pt.Date] = pt.MainNetIn
		}
		for i, pt := range points {
			if v, ok := byDate[pt.bar.At.In(market.Beijing).Format(time.DateOnly)]; ok {
				overlay.points[i] = mainFlowPoint{valid: true, net: v}
				overlay.hasAny = true
			}
		}
		return overlay
	}

	type flowBucket struct {
		sum   float64
		count int
	}
	buckets := make(map[string]*flowBucket)
	var firstKey string
	for _, pt := range daily {
		at, err := time.ParseInLocation(time.DateOnly, pt.Date, market.Beijing)
		if err != nil {
			continue
		}
		key := indexBarKey(at, period)
		if firstKey == "" {
			firstKey = key
		}
		b := buckets[key]
		if b == nil {
			b = &flowBucket{}
			buckets[key] = b
		}
		b.sum += pt.MainNetIn
		b.count++
	}
	// Drop a stubby leading partial bucket when backed by multi-month daily history.
	if len(daily) >= 25 && len(buckets) > 1 && firstKey != "" {
		minDays := 3
		if period == monthChart {
			minDays = 10
		}
		if b := buckets[firstKey]; b != nil && b.count < minDays {
			delete(buckets, firstKey)
		}
	}
	for i, pt := range points {
		if b := buckets[indexBarKey(pt.bar.At, period)]; b != nil {
			overlay.points[i] = mainFlowPoint{valid: true, net: b.sum}
			overlay.hasAny = true
		}
	}
	return overlay
}

func (a *app) mainFlowOverlay(d *stockDetail, data chartData) mainFlowStatus {
	status := mainFlowStatus{supported: supportsMainFlowPeriod(d.period)}
	if !status.supported {
		return status
	}
	if d.period == intradayChart {
		if d.stock.Exchange == "HK" {
			return status
		}
		status.loading = d.fund.busy()
		status.err = d.fund.err
		status.hasData = len(d.fund.value.Intraday) > 0
	} else {
		merged := mergeDailyMainFlows(d.dailyFlow.value, d.fund.value.Daily, d.fund.value.LegacyFlows)
		status.hasData = len(merged) > 0
		status.loading = d.dailyFlow.busy() || (d.stock.Exchange != "HK" && d.fund.busy())
		switch {
		case d.stock.Exchange == "HK":
			status.err = d.dailyFlow.err
		case d.dailyFlow.err != nil && d.fund.err != nil:
			status.err = d.dailyFlow.err
		case !status.hasData && d.dailyFlow.err != nil:
			status.err = d.dailyFlow.err
		case !status.hasData && d.fund.err != nil:
			status.err = d.fund.err
		}
	}
	if status.hasData && len(data.points) > 0 {
		status.overlay = alignMainFlowOverlay(data.points, d.period, d.fund.value, d.fund.at, d.dailyFlow.value)
	}
	return status
}

type tradeMarkerPoint struct {
	trades  []portfolio.Trade
	hasBuy  bool
	hasSell bool
}

type tradeMarkerOverlay struct {
	points  []tradeMarkerPoint
	hasAny  bool
	hasBuy  bool
	hasSell bool
}

func supportsTradeMarkerPeriod(period int) bool {
	return period == intradayChart || period == dayChart
}

func alignTradeMarkers(points []chartPoint, period int, trades []portfolio.Trade) tradeMarkerOverlay {
	if len(points) == 0 || len(trades) == 0 || !supportsTradeMarkerPeriod(period) {
		return tradeMarkerOverlay{}
	}
	ordered := slices.Clone(trades)
	slices.SortFunc(ordered, func(a, b portfolio.Trade) int {
		if order := a.At.Compare(b.At); order != 0 {
			return order
		}
		return cmp.Compare(a.ID, b.ID)
	})

	overlay := tradeMarkerOverlay{points: make([]tradeMarkerPoint, len(points))}
	add := func(idx int, tr portfolio.Trade) {
		pt := &overlay.points[idx]
		pt.trades = append(pt.trades, tr)
		if tr.Side == portfolio.Sell {
			pt.hasSell = true
			overlay.hasSell = true
		} else {
			pt.hasBuy = true
			overlay.hasBuy = true
		}
		overlay.hasAny = true
	}

	if period == dayChart {
		byDate := make(map[string]int, len(points))
		for i, pt := range points {
			byDate[pt.bar.At.In(market.Beijing).Format(time.DateOnly)] = i
		}
		for _, tr := range ordered {
			if idx, ok := byDate[tr.At.In(market.Beijing).Format(time.DateOnly)]; ok {
				add(idx, tr)
			}
		}
		return overlay
	}

	stockDay := points[len(points)-1].bar.At.In(market.Beijing).Format(time.DateOnly)
	pointMins := make([]time.Time, len(points))
	byMinute := make(map[string]int, len(points))
	for i, pt := range points {
		t := pt.bar.At.In(market.Beijing).Truncate(time.Minute)
		pointMins[i] = t
		byMinute[t.Format("15:04")] = i
	}
	for _, tr := range ordered {
		at := tr.At.In(market.Beijing)
		if at.Format(time.DateOnly) != stockDay {
			continue
		}
		if idx, ok := byMinute[at.Format("15:04")]; ok {
			add(idx, tr)
			continue
		}
		// Snap pre-open, midday-break, and post-close trades on the same date to the nearest minute point.
		tradeMin := at.Truncate(time.Minute)
		i := sort.Search(len(pointMins), func(i int) bool { return !pointMins[i].Before(tradeMin) })
		var idx int
		switch {
		case i == 0:
			idx = 0
		case i == len(pointMins):
			idx = len(pointMins) - 1
		case tradeMin.Sub(pointMins[i-1]) <= pointMins[i].Sub(tradeMin):
			idx = i - 1
		default:
			idx = i
		}
		add(idx, tr)
	}
	return overlay
}

func (a *app) tradeMarkerOverlay(d *stockDetail, data chartData, period int) tradeMarkerOverlay {
	if !d.indicators.tradeMarkers || !supportsTradeMarkerPeriod(period) || len(data.points) == 0 {
		return tradeMarkerOverlay{}
	}
	return alignTradeMarkers(data.points, period, a.portfolio.stockTrades(d.stock.Instrument()))
}
