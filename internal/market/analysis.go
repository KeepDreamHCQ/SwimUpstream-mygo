package market

import (
	"context"
	"strconv"
	"time"
)

type Sector struct {
	Code string `json:"plate_code"`
	Name string `json:"plate_name"`
	Kind string `json:"plate_type"`
}

type Flow struct {
	Date       string   `json:"trade_date"`
	Main       *float64 `json:"main_net_inflow"`
	ExtraLarge *float64 `json:"max_net_inflow"`
	Large      *float64 `json:"lg_net_inflow"`
	Medium     *float64 `json:"mid_net_inflow"`
	Small      *float64 `json:"sm_net_inflow"`
}

type Billboard struct {
	Published bool      `json:"published"`
	Records   []Listing `json:"records"`
	Seats     []Seat    `json:"seats"`
	SeatError string    `json:"seat_error"`
}

type Listing struct {
	Reason string   `json:"reason"`
	Buy    *float64 `json:"a_buy_amount"`
	Sell   *float64 `json:"a_sell_amount"`
	Net    *float64 `json:"a_net_amount"`
}

type Seat struct {
	Listing
	Name string `json:"operate_name"`
}

type PopularStock struct {
	Rank   int      `json:"rank"`
	Code   string   `json:"stock_code"`
	Name   string   `json:"short_name"`
	Change *float64 `json:"change_pct"`
	Heat   string   `json:"hot_value"`
}

type Report struct {
	Date              string            `json:"report_date"`
	Notice            string            `json:"notice_date"`
	EPS               *float64          `json:"basic_eps"`
	NetAssetsPerShare *float64          `json:"net_asset_ps"`
	Revenue           *float64          `json:"total_rev"`
	NetIncome         *float64          `json:"net_profit_attr_sh"`
	ROE               *float64          `json:"roe_wtd"`
	Statements        []ReportStatement `json:"statements,omitempty"`
}

type ReportStatement struct {
	Title   string         `json:"title"`
	Metrics []ReportMetric `json:"metrics"`
}

type ReportMetric struct {
	Name  string  `json:"name"`
	Value float64 `json:"value"`
	Unit  string  `json:"unit,omitempty"`
}

func Sectors(ctx context.Context, code string) ([]Sector, error) {
	var rows []Sector
	err := run(ctx, &rows, "sectors", code)
	return rows, err
}

func MoneyFlows(ctx context.Context, code string, end time.Time) ([]Flow, error) {
	var rows []Flow
	err := run(ctx, &rows, "flows", code, end.In(Beijing).Format(time.DateOnly))
	return rows, err
}

func DailyBillboard(ctx context.Context, code, date string) (Billboard, error) {
	var data Billboard
	err := run(ctx, &data, "billboard", code, date)
	return data, err
}

func Popularity(ctx context.Context) ([]PopularStock, error) {
	var rows []PopularStock
	err := run(ctx, &rows, "popular")
	return rows, err
}

func LatestReport(ctx context.Context, code string) (*Report, error) {
	var report *Report
	err := run(ctx, &report, "report", code)
	return report, err
}

func TradingDays(ctx context.Context, year int) ([]string, error) {
	var days []string
	err := run(ctx, &days, "calendar", strconv.Itoa(year))
	return days, err
}
