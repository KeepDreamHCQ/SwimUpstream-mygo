package market

import (
	"context"
	"errors"
	"strconv"
	"time"
)

type Period int

const (
	Day         Period = 1
	Week        Period = 2
	Month       Period = 3
	FiveMinutes Period = 5
)

type Adjustment int

const (
	Unadjusted Adjustment = iota
	ForwardAdjusted
	BackwardAdjusted
)

type Bar struct {
	At            time.Time `json:"at"`
	Open          float64   `json:"open"`
	High          float64   `json:"high"`
	Low           float64   `json:"low"`
	Close         float64   `json:"close"`
	Volume        *float64  `json:"volume"`
	Amount        *float64  `json:"amount"`
	PreviousClose *float64  `json:"pre_close"`
	Turnover      *float64  `json:"turnover_ratio"`
}

func (d Data) adataSeries(ctx context.Context, code string, period Period, adjust Adjustment, start, end time.Time) ([]Bar, error) {
	var bars []Bar
	err := d.runBridge(ctx, &bars, "series", code, start.In(Beijing).Format(time.DateOnly), end.In(Beijing).Format(time.DateOnly),
		strconv.Itoa(int(period)), strconv.Itoa(int(adjust)))
	if err == nil && len(bars) == 0 {
		err = errors.New("AData 未返回有效 K 线")
	}
	return bars, err
}

func (d Data) finShareSeries(ctx context.Context, code string, period Period, adjust Adjustment, start, end time.Time) ([]Bar, error) {
	var bars []Bar
	err := d.runBridge(ctx, &bars, "finshare-series", code, start.In(Beijing).Format(time.DateOnly), end.In(Beijing).Format(time.DateOnly),
		strconv.Itoa(int(period)), strconv.Itoa(int(adjust)))
	if err == nil && len(bars) == 0 {
		err = errors.New("FinShare 未返回有效 K 线")
	}
	return bars, err
}
