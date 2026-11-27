package main

import (
	"context"
	"errors"
	"math"
	"time"

	"swimupstream/internal/market"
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
	ma                           [len(averages)]bool
	volume, volumeMA, macd, boll bool
}

func (d *stockDetail) resetChart() {
	d.period, d.adjust = dayChart, market.ForwardAdjusted
	d.resetChartZoom()
	d.indicators = chartIndicators{ma: [4]bool{true, true, true, true}, volume: true, volumeMA: true, macd: true}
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
