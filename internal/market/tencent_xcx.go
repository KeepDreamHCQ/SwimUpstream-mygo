package market

import (
	"bytes"
	"context"
	"crypto/md5"
	"encoding/hex"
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
)

const (
	tencentXCXBaseURL = "https://proxy.finance.qq.com"
	tencentXCXAppID   = "zxg_xcx"
	tencentXCXOpenID  = "stockfe"

	detailReadTimeout = 10 * time.Second
)

var tencentXCXSignKey = strings.ToUpper(md5Hex(tencentXCXAppID + "GET"))

func md5Hex(s string) string {
	sum := md5.Sum([]byte(s))
	return hex.EncodeToString(sum[:])
}

func tencentXCXURL(path string, businessParams map[string]string, now time.Time) string {
	nowMs := now.UnixMilli()
	params := make(map[string]string, len(businessParams)+3)
	params["app"] = tencentXCXAppID
	params["openid"] = tencentXCXOpenID
	params["t"] = strconv.FormatInt(nowMs, 10)
	for k, v := range businessParams {
		if v != "" {
			params[k] = v
		}
	}
	keys := make([]string, 0, len(params))
	for k := range params {
		keys = append(keys, k)
	}
	slices.Sort(keys)

	var raw strings.Builder
	for i, k := range keys {
		if i > 0 {
			raw.WriteByte('&')
		}
		raw.WriteString(k)
		raw.WriteByte('=')
		raw.WriteString(params[k])
	}
	raw.WriteString("&key=")
	raw.WriteString(tencentXCXSignKey)
	sign := md5Hex(raw.String())

	var query strings.Builder
	for i, k := range keys {
		if i > 0 {
			query.WriteByte('&')
		}
		query.WriteString(url.QueryEscape(k))
		query.WriteByte('=')
		query.WriteString(url.QueryEscape(params[k]))
	}
	query.WriteString("&x-appid=")
	query.WriteString(tencentXCXAppID)
	query.WriteString("&x-sa-v=2&x-sa-sign=")
	query.WriteString(sign)
	query.WriteString("&x-timestamp=")
	query.WriteString(strconv.FormatInt(nowMs/1000, 10))
	return tencentXCXBaseURL + path + "?" + query.String()
}

func tencentHistoryMinuteURL(symbol, dateYYYYMMDD string) string {
	sign := md5Hex("date=" + dateYYYYMMDD + "&stockCode=" + symbol)
	q := url.Values{
		"date":      {dateYYYYMMDD},
		"stockCode": {symbol},
		"sign":      {sign},
	}
	return tencentXCXBaseURL + "/cgi/cgi-bin/generalminute/history/minute?" + q.Encode()
}

func (d Data) tencentXCX(ctx context.Context, path string, params map[string]string, out any) error {
	reqCtx, cancel := context.WithTimeout(ctx, detailReadTimeout)
	defer cancel()
	endpoint := tencentXCXURL(path, params, time.Now())
	body, err := d.readPublicResponse(reqCtx, TencentSource, endpoint, "")
	if err != nil {
		return err
	}
	var envelope struct {
		Code json.RawMessage `json:"code"`
		Msg  string          `json:"msg"`
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(body, &envelope); err != nil {
		return errors.New("腾讯接口返回格式无效")
	}
	code, ok := rawFloat(envelope.Code)
	if !ok || code != 0 {
		if msg := strings.TrimSpace(envelope.Msg); msg != "" {
			return fmt.Errorf("腾讯接口返回异常：%s", msg)
		}
		return errors.New("腾讯接口返回异常")
	}
	if len(envelope.Data) == 0 || string(bytes.TrimSpace(envelope.Data)) == "null" {
		return errors.New("腾讯接口未返回数据")
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(envelope.Data, out); err != nil {
		return fmt.Errorf("解析腾讯返回数据失败 · %w", err)
	}
	return nil
}

func (d Data) publicGetWithTimeout(ctx context.Context, timeout time.Duration, source, endpoint, referer string) ([]byte, error) {
	reqCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	return d.readPublicResponse(reqCtx, source, endpoint, referer)
}

func (d Data) publicPostJSON(ctx context.Context, source, endpoint string, payload any) ([]byte, error) {
	reqCtx, cancel := context.WithTimeout(ctx, detailReadTimeout)
	defer cancel()
	encoded, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, endpoint, bytes.NewReader(encoded))
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	client := d.httpClient
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		if reqCtx.Err() != nil {
			return nil, fmt.Errorf("%s查询未完成 · %w", source, reqCtx.Err())
		}
		return nil, fmt.Errorf("无法连接%s · %w", source, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s查询失败（HTTP %d）", source, resp.StatusCode)
	}
	const maxBody = 4 << 20
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if err != nil {
		return nil, fmt.Errorf("无法读取%s · %w", source, err)
	}
	if len(body) > maxBody {
		return nil, fmt.Errorf("%s返回的数据过长", source)
	}
	return body, nil
}

func eastmoneySecID(stock Stock) string {
	code := strings.TrimSuffix(stock.Code, ".HK")
	switch stock.Exchange {
	case "SH":
		return "1." + code
	case "SZ", "BJ":
		return "0." + code
	case "HK":
		return "116." + code
	default:
		return ""
	}
}

func eastmoneyRankCode(stock Stock) string {
	switch stock.Exchange {
	case "SH", "SZ", "BJ":
		return stock.Exchange + stock.Code
	default:
		return ""
	}
}

func rawFloat(raw json.RawMessage) (float64, bool) {
	text := strings.TrimSpace(string(raw))
	if text == "" || text == "null" || text == `""` || text == `"-"` {
		return 0, false
	}
	text = strings.Trim(text, `"`)
	text = strings.ReplaceAll(text, ",", "")
	text = strings.TrimSuffix(text, "%")
	v, err := strconv.ParseFloat(strings.TrimSpace(text), 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, false
	}
	return v, true
}

func rawFloatPtr(raw json.RawMessage) *float64 {
	v, ok := rawFloat(raw)
	if !ok {
		return nil
	}
	return &v
}

func rawString(raw json.RawMessage) string {
	text := strings.TrimSpace(string(raw))
	if text == "" || text == "null" {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return strings.TrimSpace(s)
	}
	return strings.Trim(text, `"`)
}

func formatCompactDate(raw string) string {
	raw = strings.TrimSpace(raw)
	if len(raw) == 8 && numericCode(raw) {
		return raw[:4] + "-" + raw[4:6] + "-" + raw[6:8]
	}
	if len(raw) >= 10 && raw[4] == '-' && raw[7] == '-' {
		return raw[:10]
	}
	return raw
}

func formatUnixBeijingHMS(raw json.RawMessage) string {
	ts, ok := rawFloat(raw)
	if !ok || ts <= 0 {
		return ""
	}
	return time.Unix(int64(ts), 0).In(Beijing).Format("15:04:05")
}

func (d Data) eastmoneyStockSnapshot(ctx context.Context, stock Stock) (emSnapshot, error) {
	secid := eastmoneySecID(stock)
	if secid == "" {
		return emSnapshot{}, errSecurityNotFound
	}
	params := url.Values{
		"secid":  {secid},
		"fields": {"f43,f44,f45,f46,f47,f48,f50,f51,f52,f57,f58,f60,f71,f84,f85,f92,f116,f117,f127,f128,f129,f162,f167,f168,f169,f170,f171"},
		"fltt":   {"2"},
		"invt":   {"2"},
	}
	body, err := d.publicGetWithTimeout(ctx, 8*time.Second, "东方财富", "https://push2delay.eastmoney.com/api/qt/stock/get?"+params.Encode(), "https://quote.eastmoney.com/")
	if err != nil {
		return emSnapshot{}, err
	}
	var resp struct {
		Data map[string]json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(body, &resp); err != nil || len(resp.Data) == 0 {
		return emSnapshot{}, errors.New("东方财富未返回有效个股快照")
	}
	get := resp.Data
	var concepts []string
	if raw := rawString(get["f129"]); raw != "" {
		for _, item := range strings.FieldsFunc(raw, func(r rune) bool {
			return r == ',' || r == '，' || r == '|' || r == '｜'
		}) {
			if s := strings.TrimSpace(item); s != "" {
				concepts = append(concepts, s)
			}
		}
	}
	return emSnapshot{
		Price:          rawFloatPtr(get["f43"]),
		TurnoverRate:   rawFloatPtr(get["f168"]),
		VolumeRatio:    rawFloatPtr(get["f50"]),
		PE:             rawFloatPtr(get["f162"]),
		PB:             rawFloatPtr(get["f167"]),
		TotalMarketCap: rawFloatPtr(get["f116"]),
		FloatMarketCap: rawFloatPtr(get["f117"]),
		Industry:       rawString(get["f127"]),
		Region:         rawString(get["f128"]),
		Concepts:       concepts,
	}, nil
}

type emSnapshot struct {
	Price          *float64
	TurnoverRate   *float64
	VolumeRatio    *float64
	PE             *float64
	PB             *float64
	TotalMarketCap *float64
	FloatMarketCap *float64
	Industry       string
	Region         string
	Concepts       []string
}
