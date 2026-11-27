package market

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/shopspring/decimal"
	"golang.org/x/text/encoding/simplifiedchinese"
)

const (
	SinaSource    = "新浪财经"
	TencentSource = "腾讯行情"

	publicReadTimeout = 5 * time.Second
	tencentChartHost  = "https://web.ifzq.gtimg.cn/appstock/app/"
)

var errSecurityNotFound = errors.New("未找到该证券")

func (d Data) publicGet(ctx context.Context, source, endpoint string, referer string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, publicReadTimeout)
	defer cancel()
	return d.readPublicResponse(ctx, source, endpoint, referer)
}

func (d Data) readPublicResponse(ctx context.Context, source, endpoint, referer string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0")
	if referer != "" {
		req.Header.Set("Referer", referer)
	}
	client := d.httpClient
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, fmt.Errorf("%s查询未完成 · %w", source, ctx.Err())
		}
		return nil, fmt.Errorf("无法连接%s · %w", source, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s查询失败（HTTP %d）", source, resp.StatusCode)
	}
	const maxBody = 2 << 20
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if err != nil {
		return nil, fmt.Errorf("无法读取%s · %w", source, err)
	}
	if len(body) > maxBody {
		return nil, fmt.Errorf("%s返回的数据过长", source)
	}
	return body, nil
}

func (d Data) tencentJSON(ctx context.Context, endpoint string, params url.Values) (json.RawMessage, error) {
	body, err := d.publicGet(ctx, TencentSource, endpoint+"?"+params.Encode(), "")
	if err != nil {
		return nil, err
	}
	var response struct {
		Code *int            `json:"code"`
		Data json.RawMessage `json:"data"`
	}
	if json.Unmarshal(body, &response) != nil || response.Code == nil || *response.Code != 0 || len(response.Data) == 0 {
		return nil, errors.New("腾讯未返回有效数据")
	}
	return response.Data, nil
}

func providerSymbol(stock Stock) string {
	return strings.ToLower(stock.Exchange) + strings.TrimSuffix(stock.Code, ".HK")
}

func quoteAssignments(body []byte) (map[string]string, error) {
	decoded, err := simplifiedchinese.GB18030.NewDecoder().Bytes(body)
	if err != nil {
		return nil, err
	}
	assignments := make(map[string]string)
	for line := range strings.SplitSeq(string(decoded), ";") {
		key, value, ok := strings.Cut(strings.TrimSpace(line), "=")
		if ok {
			key = strings.TrimSpace(strings.TrimPrefix(key, "var "))
			assignments[key] = strings.TrimSpace(value)
		}
	}
	return assignments, nil
}

func assignmentFields(assignments map[string]string, variable, separator string) ([]string, error) {
	value, ok := assignments[variable]
	if !ok {
		return nil, errors.New("报价未包含请求的证券")
	}
	if len(value) < 2 || value[0] != '"' || value[len(value)-1] != '"' {
		return nil, errors.New("报价格式无效")
	}
	if len(value) == 2 {
		return nil, errSecurityNotFound
	}
	return strings.Split(value[1:len(value)-1], separator), nil
}

func finiteNumber(text string) *float64 {
	n, err := strconv.ParseFloat(strings.TrimSpace(text), 64)
	if err != nil || math.IsNaN(n) || math.IsInf(n, 0) {
		return nil
	}
	return &n
}

func quoteNumber(text string) *float64 {
	if n := finiteNumber(text); n != nil && *n >= 0 {
		return n
	}
	return nil
}

func priceUnits(text string) int64 {
	text = strings.TrimSpace(text)
	if len(text) > 24 || strings.ContainsAny(text, "eE") {
		return 0
	}
	value, err := decimal.NewFromString(text)
	if err != nil || value.Sign() <= 0 {
		return 0
	}
	units := value.Shift(PriceDecimals).Round(0)
	if units.GreaterThan(decimal.NewFromInt(math.MaxInt64)) {
		return 0
	}
	return units.IntPart()
}

func (d Data) publicSnapshot(ctx context.Context, stock Stock) (Stock, Quote, error) {
	result := d.publicSnapshots(ctx, []Stock{stock})[0]
	return result.stock, result.quote, result.err
}

type snapshotResult struct {
	stock Stock
	quote Quote
	err   error
}

// publicSnapshots reads securities belonging to a single quote provider.
func (d Data) publicSnapshots(ctx context.Context, stocks []Stock) []snapshotResult {
	source, endpoint, variablePrefix := SinaSource, "https://hq.sinajs.cn/list=", "hq_str_"
	symbolPrefix, separator, referer := "", ",", "http://finance.sina.com.cn/"
	parse := sinaSnapshot
	if stocks[0].Exchange == "HK" {
		source, endpoint, variablePrefix = TencentSource, "https://qt.gtimg.cn/q=", "v_r_"
		symbolPrefix, separator, referer = "r_", "~", ""
		parse = tencentHKSnapshot
	}
	symbols := make([]string, len(stocks))
	for i, stock := range stocks {
		symbols[i] = symbolPrefix + providerSymbol(stock)
	}
	body, err := d.publicGet(ctx, source, endpoint+strings.Join(symbols, ","), referer)
	var assignments map[string]string
	if err == nil {
		assignments, err = quoteAssignments(body)
	}
	results := make([]snapshotResult, len(stocks))
	for i, stock := range stocks {
		if err != nil {
			results[i].err = err
			continue
		}
		fields, fieldErr := assignmentFields(assignments, variablePrefix+providerSymbol(stock), separator)
		if fieldErr != nil {
			results[i].err = fmt.Errorf("%s · %w", source, fieldErr)
			continue
		}
		results[i].stock, results[i].quote, results[i].err = parse(stock, fields)
	}
	return results
}

type QuoteResult struct {
	Quote Quote
	Err   error
}

// LatestQuotes reads price snapshots for unique securities. Results use canonical codes.
func (d Data) LatestQuotes(ctx context.Context, codes []string) map[string]QuoteResult {
	const batchSize = 30
	var mainland, hongKong []Stock
	seen := make(map[string]bool, len(codes))
	results := make(map[string]QuoteResult, len(codes))
	for _, code := range codes {
		stock := SecurityByCode(code)
		if stock.Code == "" {
			results[code] = QuoteResult{Err: errSecurityNotFound}
			continue
		}
		if seen[stock.Code] {
			continue
		}
		seen[stock.Code] = true
		if stock.Exchange == "HK" {
			hongKong = append(hongKong, stock)
		} else {
			mainland = append(mainland, stock)
		}
	}
	for _, stocks := range [][]Stock{mainland, hongKong} {
		for batch := range slices.Chunk(stocks, batchSize) {
			if ctx.Err() != nil {
				return results
			}
			for i, row := range d.publicSnapshots(ctx, batch) {
				if row.err == nil {
					row.err = row.quote.validateSnapshot()
				}
				results[batch[i].Code] = QuoteResult{Quote: row.quote, Err: row.err}
			}
		}
	}
	return results
}

func sinaSnapshot(stock Stock, fields []string) (Stock, Quote, error) {
	if len(fields) < 32 || strings.TrimSpace(fields[0]) == "" {
		return Stock{}, Quote{}, errors.New("新浪未返回有效证券信息")
	}
	stock.Name = strings.TrimSpace(fields[0])
	at, _ := time.ParseInLocation(time.DateTime, fields[30]+" "+fields[31], Beijing)
	return stock, Quote{
		Source: SinaSource, Last: MinuteQuote{At: at, Price: priceUnits(fields[3])},
		PreviousClose: priceUnits(fields[2]), Open: priceUnits(fields[1]),
		High: priceUnits(fields[4]), Low: priceUnits(fields[5]),
		Volume: quoteNumber(fields[8]), Amount: quoteNumber(fields[9]),
	}, nil
}

func tencentHKSnapshot(stock Stock, fields []string) (Stock, Quote, error) {
	if len(fields) < 64 || fields[2]+".HK" != stock.Code || strings.TrimSpace(fields[1]) == "" {
		return Stock{}, Quote{}, errors.New("腾讯未返回有效港股信息")
	}
	if !tencentSecurityType(stock, fields[63]) {
		return Stock{}, Quote{}, errSecurityNotFound
	}
	stock.Name = strings.TrimSpace(fields[1])
	if len(fields) > 75 {
		currency := strings.ToUpper(strings.TrimSpace(fields[75]))
		if ValidCurrency(currency) {
			stock.Currency = currency
		}
	}
	at, _ := time.ParseInLocation("2006/01/02 15:04:05", fields[30], Beijing)
	return stock, Quote{
		Source: TencentSource, Currency: stock.Currency, Last: MinuteQuote{At: at, Price: priceUnits(fields[3])},
		PreviousClose: priceUnits(fields[4]), Open: priceUnits(fields[5]),
		High: priceUnits(fields[33]), Low: priceUnits(fields[34]),
		Volume: quoteNumber(fields[36]), Amount: quoteNumber(fields[37]),
	}, nil
}

func (d Data) HongKongStock(ctx context.Context, code string) (Stock, error) {
	stock := StockByCode(code)
	if stock.Exchange != "HK" {
		return Stock{}, errors.New("请输入有效港股代码")
	}
	stock, _, err := d.publicSnapshot(ctx, stock)
	if err == nil && !ValidCurrency(stock.Currency) {
		err = errors.New("腾讯未返回有效交易币种")
	}
	return stock, err
}

// SearchSecurities searches the two supported markets. A full code uses the quote's exact identity.
func (d Data) SearchSecurities(ctx context.Context, query string) ([]Stock, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return nil, nil
	}
	if stock := SecurityByCode(query); stock.Code != "" {
		stock, _, err := d.publicSnapshot(ctx, stock)
		if errors.Is(err, errSecurityNotFound) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		return []Stock{stock}, nil
	}
	data, err := d.tencentJSON(ctx, "https://proxy.finance.qq.com/ifzqgtimg/appstock/smartbox/search/get", url.Values{"q": {query}})
	if err != nil {
		return nil, err
	}
	var result struct {
		Stocks [][]string `json:"stock"`
	}
	if string(data) == "[]" {
		return nil, nil
	}
	if err := json.Unmarshal(data, &result); err != nil {
		return nil, errors.New("腾讯证券搜索格式无效")
	}
	var stocks []Stock
	seen := make(map[string]bool)
	for _, row := range result.Stocks {
		if len(row) < 5 {
			continue
		}
		exchange := strings.ToUpper(row[0])
		stock := SecurityByCode(row[1] + "." + exchange)
		stock.Name = strings.TrimSpace(row[2])
		if stock.Code == "" || stock.Name == "" || !tencentSecurityType(stock, row[4]) || seen[stock.Code] {
			continue
		}
		stocks = append(stocks, stock)
		seen[stock.Code] = true
	}
	return stocks, nil
}

func tencentSecurityType(stock Stock, kind string) bool {
	if stock.Exchange == "HK" {
		return kind == "GP" || kind == "GP-FUND" || kind == "GP-ETF"
	}
	if stock.Instrument().Kind == ETFKind {
		return kind == "ETF" || strings.HasSuffix(kind, "-ETF")
	}
	return kind == "GP" || kind == "GP-A" || strings.HasPrefix(kind, "GP-A-")
}

func (d Data) tencentMinutes(ctx context.Context, stock Stock, quoteAt time.Time) ([]MinuteQuote, error) {
	symbol := providerSymbol(stock)
	data, err := d.tencentJSON(ctx, tencentChartHost+"minute/query", url.Values{"code": {symbol}})
	if err != nil {
		return nil, err
	}
	var response map[string]struct {
		Series struct {
			Date string   `json:"date"`
			Rows []string `json:"data"`
		} `json:"data"`
	}
	if err := json.Unmarshal(data, &response); err != nil {
		return nil, errors.New("腾讯分时格式无效")
	}
	series := response[symbol].Series
	if series.Date != quoteAt.In(Beijing).Format("20060102") {
		return nil, errors.New("腾讯分时与报价交易日不一致")
	}
	shareFactor := float64(100)
	if stock.Exchange == "HK" {
		shareFactor = 1
	}
	byTime := make(map[time.Time]MinuteQuote, len(series.Rows))
	for _, row := range series.Rows {
		fields := strings.Fields(row)
		if len(fields) < 2 || len(fields[0]) != 4 {
			continue
		}
		at, err := time.ParseInLocation("200601021504", series.Date+fields[0], Beijing)
		price := priceUnits(fields[1])
		if err != nil || price <= 0 || TradingSessionFor(stock.Code, at) < 0 {
			continue
		}
		point := MinuteQuote{At: at, Price: price}
		if len(fields) >= 4 {
			volume, amount := quoteNumber(fields[2]), quoteNumber(fields[3])
			if volume != nil && amount != nil && *volume > 0 && *amount > 0 {
				average := math.Round(*amount / (*volume * shareFactor) * PriceScale)
				if average > 0 && average < math.MaxInt64 {
					point.Average = int64(average)
				}
			}
		}
		byTime[at] = point
	}
	if len(byTime) == 0 {
		return nil, errors.New("腾讯未返回有效分时")
	}
	minutes := make([]MinuteQuote, 0, len(byTime))
	for _, point := range byTime {
		minutes = append(minutes, point)
	}
	slices.SortFunc(minutes, func(a, b MinuteQuote) int { return a.At.Compare(b.At) })
	return minutes, nil
}
