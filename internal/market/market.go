package market

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const ReadTimeout = 20 * time.Second

type Stock struct {
	Code     string `json:"stock_code"`
	Name     string `json:"short_name"`
	Exchange string `json:"exchange"`
	Listed   string `json:"list_date,omitempty"`
	Currency string `json:"currency,omitempty"`
}

// StockByCode recognizes A-share codes and the Hong Kong code formats used by search.
// The caller still needs a catalog match or a quote to confirm the stock exists.
func StockByCode(code string) Stock {
	code = strings.ToUpper(strings.TrimSpace(code))
	number, exchange, hasExchange := strings.Cut(code, ".")
	if exchange == "HK" || !hasExchange && len(number) == 5 {
		if len(number) == 0 || len(number) > 5 || !numericCode(number) || strings.Trim(number, "0") == "" {
			return Stock{}
		}
		return Stock{Code: strings.Repeat("0", 5-len(number)) + number + ".HK", Exchange: "HK"}
	}
	if len(number) != 6 || !numericCode(number) {
		return Stock{}
	}
	var actual string
	switch number[:2] {
	case "60", "68":
		actual = "SH"
	case "00", "30":
		actual = "SZ"
	case "43", "83", "87", "92":
		actual = "BJ"
	}
	if actual == "" || hasExchange && exchange != actual {
		return Stock{}
	}
	return Stock{Code: number, Exchange: actual}
}

// SecurityByCode recognizes stock and mainland ETF code formats without a catalog.
func SecurityByCode(code string) Stock {
	if stock := StockByCode(code); stock.Code != "" {
		return stock
	}
	return etfByCode(code)
}

func etfByCode(code string) Stock {
	number, exchange, hasExchange := strings.Cut(strings.ToUpper(strings.TrimSpace(code)), ".")
	if len(number) != 6 || !numericCode(number) {
		return Stock{}
	}
	var actual string
	switch number[:3] {
	case "510", "511", "512", "513", "515", "516", "517", "518", "520", "551",
		"560", "561", "562", "563", "565", "566", "567", "581", "587", "588", "589":
		actual = "SH"
	case "158", "159":
		actual = "SZ"
	}
	if actual == "" || hasExchange && exchange != actual {
		return Stock{}
	}
	return Stock{Code: number, Exchange: actual}
}

func (s Stock) Instrument() Instrument {
	instrument := Instrument{Kind: StockKind, Code: s.Code, Currency: s.Currency}
	if fund := etfByCode(s.Code); fund.Code != "" {
		instrument.Kind, instrument.Code = ETFKind, fund.Code
	} else if stock := StockByCode(s.Code); stock.Code != "" {
		instrument.Code = stock.Code
	}
	return instrument
}

func (s Stock) Title() string {
	if s.Name == "" {
		return s.Code
	}
	return s.Name
}

type DailyBar struct {
	TradeDate string  `json:"trade_date"`
	Open      float64 `json:"open"`
	High      float64 `json:"high"`
	Low       float64 `json:"low"`
	Close     float64 `json:"close"`
	Volume    int64   `json:"volume"`
	Amount    float64 `json:"amount"`
}

//go:embed bridge.py
var bridge string

// Stocks reads the stock catalog bundled with the installed AData version.
func Stocks(ctx context.Context) ([]Stock, error) {
	var stocks []Stock
	err := run(ctx, &stocks, "stocks")
	return stocks, err
}

// ETFs reads the exchange-traded fund catalog from Eastmoney.
func ETFs(ctx context.Context) ([]Stock, error) {
	var funds []Stock
	err := run(ctx, &funds, "etfs")
	return funds, err
}

// Daily returns forward-adjusted bars over the inclusive range of trade dates.
func Daily(ctx context.Context, code string, start, end time.Time) ([]DailyBar, error) {
	var bars []DailyBar
	err := run(ctx, &bars, "daily", code, start.Format(time.DateOnly), end.Format(time.DateOnly))
	return bars, err
}

func run(ctx context.Context, result any, args ...string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	source := "AData"
	if len(args) > 0 && strings.HasPrefix(args[0], "finshare-") {
		source = "FinShare"
	}
	python, err := projectPython()
	if err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, python, append([]string{"-I", "-X", "utf8", "-c", bridge}, args...)...)
	output, err := cmd.Output()
	if err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return fmt.Errorf("%s 查询超时，请稍后重试（%w）", source, context.DeadlineExceeded)
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			stderr := strings.TrimSpace(string(exit.Stderr))
			if stderr != "" {
				return errors.New(stderr[strings.LastIndexByte(stderr, '\n')+1:])
			}
		}
		return fmt.Errorf("无法运行 %s（%w）", source, err)
	}
	if err := json.Unmarshal(output, result); err != nil {
		return fmt.Errorf("无法读取 %s 返回的数据（%w）", source, err)
	}
	return nil
}

func projectPython() (string, error) {
	executable, _ := os.Executable()
	workDir, _ := os.Getwd()
	// A local .app can be launched by Finder with a different working directory.
	for _, dir := range []string{filepath.Dir(executable), workDir} {
		for filepath.IsAbs(dir) {
			if _, err := os.Stat(filepath.Join(dir, "mygo.json")); err == nil {
				python := filepath.Join(dir, ".venv", "bin", "python")
				if info, err := os.Stat(python); err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0o111 != 0 {
					return python, nil
				}
				break
			}
			parent := filepath.Dir(dir)
			if parent == dir {
				break
			}
			dir = parent
		}
	}
	return "", errors.New("找不到项目的 Python 环境，请在项目目录运行 uv sync --locked")
}
