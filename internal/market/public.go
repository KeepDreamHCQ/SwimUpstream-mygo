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

func parseSinaOrderBook(fields []string, at time.Time) *OrderBook {
	if len(fields) < 30 {
		return nil
	}
	var book OrderBook
	book.At = at
	for i := range 5 {
		if vol := quoteNumber(fields[10+i*2]); vol != nil {
			book.Buy[i].Volume = *vol
		}
		book.Buy[i].Price = priceUnits(fields[11+i*2])
		if vol := quoteNumber(fields[20+i*2]); vol != nil {
			book.Sell[i].Volume = *vol
		}
		book.Sell[i].Price = priceUnits(fields[21+i*2])
	}
	if !book.Valid() {
		return nil
	}
	return &book
}

func parseTencentOrderBook(fields []string, shareFactor float64, at time.Time) *OrderBook {
	if len(fields) < 29 {
		return nil
	}
	var book OrderBook
	book.At = at
	for i := range 5 {
		book.Buy[i].Price = priceUnits(fields[9+i*2])
		if vol := quoteNumber(fields[10+i*2]); vol != nil {
			book.Buy[i].Volume = *vol * shareFactor
		}
		book.Sell[i].Price = priceUnits(fields[19+i*2])
		if vol := quoteNumber(fields[20+i*2]); vol != nil {
			book.Sell[i].Volume = *vol * shareFactor
		}
	}
	if !book.Valid() {
		return nil
	}
	return &book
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
		OrderBook: parseSinaOrderBook(fields, at),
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
		OrderBook: parseTencentOrderBook(fields, 1, at),
	}, nil
}

func (d Data) QuoteMeta(ctx context.Context, stock Stock) (QuoteMeta, error) {
	if canonical := SecurityByCode(stock.Code); canonical.Code != "" {
		stock = canonical
	}
	if stock.Code == "" {
		return QuoteMeta{}, errSecurityNotFound
	}
	sym := providerSymbol(stock)
	prefix, varPrefix, shareFactor := "", "v_", 100.0
	if stock.Exchange == "HK" {
		prefix, varPrefix, shareFactor = "r_", "v_r_", 1.0
	}
	var meta QuoteMeta
	var tencentErr error
	if body, err := d.publicGet(ctx, TencentSource, "https://qt.gtimg.cn/q="+prefix+sym, ""); err == nil {
		if assignments, parseErr := quoteAssignments(body); parseErr == nil {
			if fields, fErr := assignmentFields(assignments, varPrefix+sym, "~"); fErr == nil && len(fields) >= 47 {
				var at time.Time
				if len(fields) > 30 {
					stamp := strings.ReplaceAll(strings.TrimSpace(fields[30]), "/", "")
					if len(stamp) >= 14 {
						at, _ = time.ParseInLocation("20060102150405", stamp[:14], Beijing)
					}
				}
				meta.OrderBook = parseTencentOrderBook(fields, shareFactor, at)
				meta.Turnover = quoteNumber(fields[38])
				if pe := finiteNumber(fields[39]); pe != nil && *pe != 0 {
					meta.PE = pe
				}
				if fmc := quoteNumber(fields[44]); fmc != nil && *fmc > 0 {
					v := *fmc * 1e8
					meta.FloatMarketCap = &v
				}
				if tmc := quoteNumber(fields[45]); tmc != nil && *tmc > 0 {
					v := *tmc * 1e8
					meta.TotalMarketCap = &v
				}
				if pb := finiteNumber(fields[46]); pb != nil && *pb != 0 {
					meta.PB = pb
				}
				if len(fields) > 49 {
					if vr := quoteNumber(fields[49]); vr != nil && *vr > 0 {
						meta.VolumeRatio = vr
					}
				}
				// ETF IOPV & premium rate when Tencent field 77 provides IOPV.
				if stock.Instrument().Kind == ETFKind && len(fields) > 77 {
					price := quoteNumber(fields[3])
					iopv := quoteNumber(fields[77])
					if price != nil && iopv != nil && *price > 0 && *iopv > 0 {
						rate := (*price - *iopv) / *iopv * 100
						meta.PremiumRate = &rate
					}
				}
			} else {
				tencentErr = fErr
			}
		} else {
			tencentErr = parseErr
		}
	} else {
		tencentErr = err
	}

	if stock.Exchange != "HK" && (meta.TotalMarketCap == nil || meta.VolumeRatio == nil || (stock.Instrument().Kind == ETFKind && meta.PremiumRate == nil)) {
		if snap, err := d.eastmoneyStockSnapshot(ctx, stock); err == nil {
			if meta.Turnover == nil {
				meta.Turnover = snap.TurnoverRate
			}
			if meta.VolumeRatio == nil {
				meta.VolumeRatio = snap.VolumeRatio
			}
			if meta.PE == nil && snap.PE != nil && *snap.PE != 0 {
				meta.PE = snap.PE
			}
			if meta.PB == nil && snap.PB != nil && *snap.PB != 0 {
				meta.PB = snap.PB
			}
			if meta.TotalMarketCap == nil {
				meta.TotalMarketCap = snap.TotalMarketCap
			}
			if meta.FloatMarketCap == nil {
				meta.FloatMarketCap = snap.FloatMarketCap
			}
		}
	}
	if meta.Turnover == nil && meta.VolumeRatio == nil && meta.PE == nil && meta.PB == nil && meta.TotalMarketCap == nil && meta.PremiumRate == nil && !meta.OrderBook.Valid() {
		if tencentErr != nil {
			return QuoteMeta{}, tencentErr
		}
		return QuoteMeta{}, errors.New("未获取到扩展报价指标")
	}
	return meta, nil
}

func (d Data) HistoryIntraday(ctx context.Context, stock Stock, date string) (HistoryIntraday, error) {
	if canonical := SecurityByCode(stock.Code); canonical.Code != "" {
		stock = canonical
	}
	if stock.Code == "" {
		return HistoryIntraday{}, errSecurityNotFound
	}
	formatted := formatCompactDate(date)
	compact := strings.ReplaceAll(formatted, "-", "")
	if len(compact) != 8 || !numericCode(compact) {
		return HistoryIntraday{}, errors.New("无效历史分时日期")
	}
	hist, tencentErr := d.tencentHistoryIntraday(ctx, stock, compact, formatted)
	if tencentErr == nil && len(hist.Points) > 0 {
		return hist, nil
	}
	emHist, emErr := d.eastmoneyHistoryIntraday(ctx, stock, compact, formatted)
	if emErr == nil && len(emHist.Points) > 0 {
		return emHist, nil
	}
	if tencentErr != nil {
		return HistoryIntraday{}, tencentErr
	}
	return HistoryIntraday{}, emErr
}

func (d Data) tencentHistoryIntraday(ctx context.Context, stock Stock, compact, formatted string) (HistoryIntraday, error) {
	endpoint := tencentHistoryMinuteURL(providerSymbol(stock), compact)
	body, err := d.publicGetWithTimeout(ctx, detailReadTimeout, TencentSource, endpoint, "")
	if err != nil {
		return HistoryIntraday{}, err
	}
	var resp struct {
		Code json.RawMessage `json:"code"`
		Msg  string          `json:"msg"`
		Data *struct {
			PreClose json.RawMessage `json:"preClose"`
			MinList  []string        `json:"minList"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &resp); err != nil || resp.Data == nil {
		return HistoryIntraday{}, errors.New("腾讯历史分时格式无效")
	}
	if code, ok := rawFloat(resp.Code); !ok || code != 0 {
		return HistoryIntraday{}, errors.New("腾讯历史分时暂不可用")
	}
	shareFactor := 100.0
	if stock.Exchange == "HK" {
		shareFactor = 1.0
	}
	var prevVol, prevAmt float64
	points := make([]HistoryIntradayPoint, 0, len(resp.Data.MinList))
	for _, row := range resp.Data.MinList {
		fields := strings.Fields(row)
		if len(fields) < 4 {
			continue
		}
		hhmm := strings.ReplaceAll(fields[0], ":", "")
		if len(hhmm) != 4 {
			continue
		}
		at, err := time.ParseInLocation("200601021504", compact+hhmm, Beijing)
		price := priceUnits(fields[1])
		cumVol, okV := rawFloat(json.RawMessage(fields[2]))
		cumAmt, okA := rawFloat(json.RawMessage(fields[3]))
		if err != nil || price <= 0 || !okV || !okA {
			continue
		}
		volDelta := max(0, cumVol-prevVol) * shareFactor
		amtDelta := max(0, cumAmt-prevAmt)
		prevVol, prevAmt = cumVol, cumAmt
		avg := price
		if cumVol > 0 && cumAmt > 0 {
			avgFloat := cumAmt / (cumVol * shareFactor)
			priceFloat := float64(price) / PriceScale
			if avgFloat > priceFloat*10 {
				avgFloat /= 100
			} else if avgFloat < priceFloat/10 {
				avgFloat *= 100
			}
			if scaled := math.Round(avgFloat * PriceScale); scaled > 0 && scaled < math.MaxInt64 {
				avg = int64(scaled)
			}
		}
		points = append(points, HistoryIntradayPoint{
			At:      at,
			Price:   price,
			Average: avg,
			Volume:  volDelta,
			Amount:  amtDelta,
		})
	}
	if len(points) == 0 {
		return HistoryIntraday{}, errors.New("该交易日暂无历史分时数据")
	}
	var preClose int64
	if pc, ok := rawFloat(resp.Data.PreClose); ok && pc > 0 {
		preClose = int64(math.Round(pc * PriceScale))
	}
	return HistoryIntraday{
		Date:          formatted,
		PreviousClose: preClose,
		Points:        points,
		HasAverage:    true,
	}, nil
}

func (d Data) eastmoneyHistoryIntraday(ctx context.Context, stock Stock, compact, formatted string) (HistoryIntraday, error) {
	secid := eastmoneySecID(stock)
	if secid == "" {
		return HistoryIntraday{}, errSecurityNotFound
	}
	params := url.Values{
		"secid":   {secid},
		"fields1": {"f1,f2,f3,f4,f5,f6,f7,f8,f9,f10,f11,f12,f13,f14"},
		"fields2": {"f51,f52,f53,f54,f55,f56,f57,f58"},
		"beg":     {compact},
		"end":     {compact},
		"iscr":    {"0"},
	}
	body, err := d.publicGetWithTimeout(ctx, detailReadTimeout, "东方财富", "https://push2his.eastmoney.com/api/qt/stock/trends2/get?"+params.Encode(), "https://quote.eastmoney.com/")
	if err != nil {
		return HistoryIntraday{}, err
	}
	var resp struct {
		Data *struct {
			PreClose json.RawMessage `json:"preClose"`
			Trends   []string        `json:"trends"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &resp); err != nil || resp.Data == nil {
		return HistoryIntraday{}, errors.New("东方财富历史分时格式无效")
	}
	shareFactor := 100.0
	if stock.Exchange == "HK" {
		shareFactor = 1.0
	}
	points := make([]HistoryIntradayPoint, 0, len(resp.Data.Trends))
	for _, row := range resp.Data.Trends {
		parts := strings.Split(row, ",")
		if len(parts) < 8 || !strings.HasPrefix(parts[0], formatted+" ") {
			continue
		}
		at, err := time.ParseInLocation("2006-01-02 15:04", parts[0][:min(len(parts[0]), 16)], Beijing)
		price := priceUnits(parts[2])
		if err != nil || price <= 0 {
			continue
		}
		vol := 0.0
		if v := quoteNumber(parts[5]); v != nil {
			vol = *v * shareFactor
		}
		amt := 0.0
		if a := quoteNumber(parts[6]); a != nil {
			amt = *a
		}
		avg := priceUnits(parts[7])
		if avg <= 0 {
			avg = price
		}
		points = append(points, HistoryIntradayPoint{
			At:      at,
			Price:   price,
			Average: avg,
			Volume:  vol,
			Amount:  amt,
		})
	}
	if len(points) == 0 {
		return HistoryIntraday{}, errors.New("东财未返回目标交易日历史分时")
	}
	var preClose int64
	if pc, ok := rawFloat(resp.Data.PreClose); ok && pc > 0 {
		preClose = int64(math.Round(pc * PriceScale))
	}
	return HistoryIntraday{
		Date:          formatted,
		PreviousClose: preClose,
		Points:        points,
		HasAverage:    true,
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
