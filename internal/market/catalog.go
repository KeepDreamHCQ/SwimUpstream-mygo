package market

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"adata/internal/localfile"
)

const StockCatalogMaxAge = 24 * time.Hour

type stockCatalogCache struct {
	UpdatedAt time.Time `json:"updated_at"`
	Stocks    []Stock   `json:"stocks"`
}

func stockCatalogPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "aData", "stock-catalog.json"), nil
}

// LocalStocks serves search using the bundled list and the last successful online update.
func LocalStocks(ctx context.Context) ([]Stock, error) {
	stocks, err := Stocks(ctx)
	if path, pathErr := stockCatalogPath(); pathErr == nil {
		stocks = mergeStockCatalog(stocks, readStockCatalog(path).Stocks)
	}
	if len(stocks) != 0 {
		return stocks, nil
	}
	if err == nil {
		err = errors.New("没有可用的 A 股名单")
	}
	return nil, err
}

// RefreshStockCatalog fetches at most one update and keeps entries missing from partial responses.
func RefreshStockCatalog(ctx context.Context, current []Stock) ([]Stock, time.Time, error) {
	path, err := stockCatalogPath()
	if err != nil {
		return nil, time.Time{}, err
	}
	return refreshStockCatalog(ctx, path, current, finShareStocks)
}

func refreshStockCatalog(ctx context.Context, path string, current []Stock, load func(context.Context) ([]Stock, error)) ([]Stock, time.Time, error) {
	cached := readStockCatalog(path)
	if age := time.Since(cached.UpdatedAt); len(cached.Stocks) != 0 && age >= 0 && age < StockCatalogMaxAge {
		return mergeStockCatalog(current, cached.Stocks), cached.UpdatedAt.Add(StockCatalogMaxAge), nil
	}
	rows, err := load(ctx)
	if err != nil {
		return nil, time.Time{}, err
	}
	rows = mergeStockCatalog(nil, rows)
	if len(rows) == 0 {
		return nil, time.Time{}, errors.New("FinShare 未返回有效 A 股名单")
	}
	if err := ctx.Err(); err != nil {
		return nil, time.Time{}, err
	}
	cached = stockCatalogCache{UpdatedAt: time.Now(), Stocks: mergeStockCatalog(cached.Stocks, rows)}
	data, err := json.Marshal(cached)
	if err != nil {
		return nil, time.Time{}, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, time.Time{}, err
	}
	if err := localfile.Write(path, data); err != nil {
		return nil, time.Time{}, err
	}
	return mergeStockCatalog(current, cached.Stocks), cached.UpdatedAt.Add(StockCatalogMaxAge), nil
}

func readStockCatalog(path string) stockCatalogCache {
	var cached stockCatalogCache
	data, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(data, &cached) != nil {
		return stockCatalogCache{}
	}
	cached.Stocks = mergeStockCatalog(nil, cached.Stocks)
	return cached
}

func mergeStockCatalog(base, updates []Stock) []Stock {
	if len(updates) == 0 {
		return base
	}
	byCode := make(map[string]Stock, len(base)+len(updates))
	for _, stock := range base {
		byCode[stock.Code] = stock
	}
	for _, stock := range updates {
		parsed := StockByCode(stock.Code)
		stock.Name = strings.TrimSpace(stock.Name)
		if parsed.Code == "" || parsed.Code != stock.Code || parsed.Exchange == "HK" || parsed.Exchange != stock.Exchange ||
			stock.Currency != "" || stock.Name == "" || stock.Name == "-" || stock.Name == "--" || stock.Name == "—" {
			continue
		}
		if stock.Listed == "" {
			stock.Listed = byCode[stock.Code].Listed
		}
		byCode[stock.Code] = stock
	}
	var merged []Stock
	for _, stock := range byCode {
		merged = append(merged, stock)
	}
	slices.SortFunc(merged, func(a, b Stock) int { return strings.Compare(a.Code, b.Code) })
	return merged
}

func finShareStocks(ctx context.Context) ([]Stock, error) {
	var rows []struct {
		Code   string `json:"code"`
		Name   string `json:"name"`
		Market int    `json:"market"`
	}
	if err := run(ctx, &rows, "finshare-stocks"); err != nil {
		return nil, err
	}
	var stocks []Stock
	for _, row := range rows {
		stock := StockByCode(row.Code)
		marketID := 0
		if stock.Exchange == "SH" {
			marketID = 1
		}
		if stock.Code == "" || stock.Code != row.Code || stock.Exchange == "HK" || row.Market != marketID {
			continue
		}
		stock.Name = row.Name
		stocks = append(stocks, stock)
	}
	return stocks, nil
}
