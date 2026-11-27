package market

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"swimupstream/internal/localfile"
)

type stockCatalogCache struct {
	Stocks []Stock `json:"stocks"`
}

func stockCatalogPath() (string, error) {
	dir, err := localfile.ConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "stock-catalog.json"), nil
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
