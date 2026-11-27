package market

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
)

// --- Dragon & Tiger List (龙虎榜) ---

type BillboardHistoryDate struct {
	Date      string   `json:"date"`
	RangeDays int      `json:"range_days,omitempty"`
	BuyValue  *float64 `json:"buy_value,omitempty"`
	SellValue *float64 `json:"sell_value,omitempty"`
}

type BillboardSeat struct {
	ID        string   `json:"id,omitempty"`
	OrgID     string   `json:"org_id,omitempty"`
	Name      string   `json:"name"`
	ShortName string   `json:"short_name,omitempty"`
	Rank      int      `json:"rank,omitempty"`
	Buy       *float64 `json:"buy,omitempty"`
	Sell      *float64 `json:"sell,omitempty"`
	Net       *float64 `json:"net,omitempty"`
	HotMoney  []string `json:"hot_money,omitempty"`
}

type BillboardRange struct {
	RangeType        string          `json:"range_type"` // "1", "3", "10", "30"
	StartDate        string          `json:"start_date,omitempty"`
	EndDate          string          `json:"end_date,omitempty"`
	Reasons          []string        `json:"reasons,omitempty"`
	NetValue         *float64        `json:"net_value,omitempty"`
	BuyValue         *float64        `json:"buy_value,omitempty"`
	SellValue        *float64        `json:"sell_value,omitempty"`
	OrgNetValue      *float64        `json:"org_net_value,omitempty"`
	HotMoneyNetValue *float64        `json:"hot_money_net_value,omitempty"`
	BuySeats         []BillboardSeat `json:"buy_seats,omitempty"`
	SellSeats        []BillboardSeat `json:"sell_seats,omitempty"`
}

type StockBillboard struct {
	Date     string           `json:"date"`
	Concepts []string         `json:"concepts,omitempty"`
	Ranges   []BillboardRange `json:"ranges,omitempty"`
}

type SeatTrade struct {
	Code      string   `json:"code"`
	Exchange  string   `json:"exchange"`
	Name      string   `json:"name"`
	TradeDate string   `json:"trade_date"`
	ChangePct *float64 `json:"change_pct,omitempty"`
	NetBuy    *float64 `json:"net_buy,omitempty"`
}

func (t SeatTrade) Stock() Stock {
	if s := SecurityByCode(t.Code + "." + t.Exchange); s.Code != "" {
		s.Name = t.Name
		return s
	}
	return Stock{Code: t.Code, Name: t.Name, Exchange: t.Exchange}
}

type SeatDetail struct {
	OrgID          string      `json:"org_id"`
	Name           string      `json:"name"`
	DeptCount      *int        `json:"dept_count,omitempty"`
	TradeAmount    *float64    `json:"trade_amount,omitempty"`
	NetAmount      *float64    `json:"net_amount,omitempty"`
	RecentStock    string      `json:"recent_stock,omitempty"`
	RecentBoards   string      `json:"recent_boards,omitempty"`
	TotalTrades    int         `json:"total_trades,omitempty"`
	Page           int         `json:"page,omitempty"`
	Trades         []SeatTrade `json:"trades,omitempty"`
}

func (d Data) BillboardDates(ctx context.Context, code string) ([]BillboardHistoryDate, error) {
	num := strings.Split(strings.TrimSpace(code), ".")[0]
	if num == "" {
		return nil, errSecurityNotFound
	}
	endpoint := "https://data.10jqka.com.cn/dataapi/transaction/stock/v1/history_date?" + url.Values{"code": {num}}.Encode()
	body, err := d.publicGetWithTimeout(ctx, detailReadTimeout, "同花顺龙虎榜", endpoint, "https://data.10jqka.com.cn/")
	if err != nil {
		return nil, err
	}
	var resp struct {
		StatusCode int `json:"status_code"`
		Data       []struct {
			Date      string          `json:"date"`
			RangeDays json.RawMessage `json:"range_days"`
			BuyValue  json.RawMessage `json:"buy_value"`
			SellValue json.RawMessage `json:"sell_value"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &resp); err != nil || resp.StatusCode != 0 {
		return nil, errors.New("同花顺龙虎榜历史日期解析失败")
	}
	seen := make(map[string]bool, len(resp.Data))
	out := make([]BillboardHistoryDate, 0, len(resp.Data))
	for _, row := range resp.Data {
		date := formatCompactDate(row.Date)
		if date == "" || seen[date] {
			continue
		}
		seen[date] = true
		days := 1
		if v, ok := rawFloat(row.RangeDays); ok && v > 0 {
			days = int(v)
		}
		out = append(out, BillboardHistoryDate{
			Date:      date,
			RangeDays: days,
			BuyValue:  rawFloatPtr(row.BuyValue),
			SellValue: rawFloatPtr(row.SellValue),
		})
	}
	slices.SortFunc(out, func(a, b BillboardHistoryDate) int { return strings.Compare(b.Date, a.Date) })
	return out, nil
}

func parseTHSSeat(raw map[string]json.RawMessage) BillboardSeat {
	name := rawString(raw["name"])
	short := rawString(raw["short_name"])
	if short == "" {
		short = name
	}
	rank := 0
	if v, ok := rawFloat(raw["rank_value"]); ok {
		rank = int(v)
	}
	var hot []string
	if hmRaw := raw["hot_money"]; len(hmRaw) > 0 {
		var items []json.RawMessage
		if json.Unmarshal(hmRaw, &items) == nil {
			for _, item := range items {
				if s := rawString(item); s != "" && !strings.HasPrefix(s, "{") {
					hot = append(hot, s)
					continue
				}
				var obj struct {
					Name string `json:"name"`
				}
				if json.Unmarshal(item, &obj) == nil && strings.TrimSpace(obj.Name) != "" {
					hot = append(hot, strings.TrimSpace(obj.Name))
				}
			}
		}
	}
	return BillboardSeat{
		ID:        rawString(raw["id"]),
		OrgID:     rawString(raw["org_id"]),
		Name:      name,
		ShortName: short,
		Rank:      rank,
		Buy:       rawFloatPtr(raw["buy_value"]),
		Sell:      rawFloatPtr(raw["sell_value"]),
		Net:       rawFloatPtr(raw["net_value"]),
		HotMoney:  hot,
	}
}

func (d Data) StockBillboard(ctx context.Context, code, date string) (StockBillboard, error) {
	num := strings.Split(strings.TrimSpace(code), ".")[0]
	if num == "" {
		return StockBillboard{}, errSecurityNotFound
	}
	params := url.Values{"code": {num}, "date": {date}}
	endpoint := "https://data.10jqka.com.cn/dataapi/transaction/stock/v1/info?" + params.Encode()
	body, err := d.publicGetWithTimeout(ctx, detailReadTimeout, "同花顺龙虎榜", endpoint, "https://data.10jqka.com.cn/")
	if err == nil {
		if parsed, parseErr := parseTHSStockBillboard(date, body); parseErr == nil {
			return parsed, nil
		}
	}
	// Fallback to legacy bridge DailyBillboard if Tonghuashun fails.
	legacy, legacyErr := DailyBillboard(ctx, num, date)
	if legacyErr == nil && len(legacy.Records) > 0 {
		return stockBillboardFromLegacy(date, legacy), nil
	}
	if err != nil {
		return StockBillboard{}, err
	}
	return StockBillboard{}, errors.New("当日暂无龙虎榜明细")
}

func parseTHSStockBillboard(date string, body []byte) (StockBillboard, error) {
	var resp struct {
		StatusCode int `json:"status_code"`
		Data       *struct {
			ConceptList []struct {
				Name string `json:"name"`
			} `json:"concept_list"`
			Details struct {
				One    []map[string]json.RawMessage `json:"one"`
				Three  []map[string]json.RawMessage `json:"three"`
				Ten    []map[string]json.RawMessage `json:"ten"`
				Thirty []map[string]json.RawMessage `json:"thirty"`
			} `json:"details"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &resp); err != nil || resp.StatusCode != 0 || resp.Data == nil {
		return StockBillboard{}, errors.New("同花顺龙虎榜详情解析失败")
	}
	result := StockBillboard{Date: date}
	for _, c := range resp.Data.ConceptList {
		if name := strings.TrimSpace(c.Name); name != "" {
			result.Concepts = append(result.Concepts, name)
		}
	}
	buckets := []struct {
		key  string
		rows []map[string]json.RawMessage
	}{
		{"1", resp.Data.Details.One},
		{"3", resp.Data.Details.Three},
		{"10", resp.Data.Details.Ten},
		{"30", resp.Data.Details.Thirty},
	}
	for _, b := range buckets {
		for _, item := range b.rows {
			rt := rawString(item["range_type"])
			if rt == "" {
				rt = b.key
			}
			r := BillboardRange{
				RangeType:        rt,
				StartDate:        formatCompactDate(rawString(item["start_date"])),
				EndDate:          formatCompactDate(rawString(item["end_date"])),
				NetValue:         rawFloatPtr(item["net_value"]),
				BuyValue:         rawFloatPtr(item["buy_value"]),
				SellValue:        rawFloatPtr(item["sell_value"]),
				OrgNetValue:      rawFloatPtr(item["org_net_value"]),
				HotMoneyNetValue: rawFloatPtr(item["hot_money_net_value"]),
			}
			var reasons []struct {
				Content string `json:"content"`
			}
			if json.Unmarshal(item["reason"], &reasons) == nil {
				for _, rs := range reasons {
					if content := strings.TrimSpace(rs.Content); content != "" {
						r.Reasons = append(r.Reasons, content)
					}
				}
			}
			var buyRaw, sellRaw []map[string]json.RawMessage
			if json.Unmarshal(item["buy_items"], &buyRaw) == nil {
				for _, s := range buyRaw {
					r.BuySeats = append(r.BuySeats, parseTHSSeat(s))
				}
			}
			if json.Unmarshal(item["sell_items"], &sellRaw) == nil {
				for _, s := range sellRaw {
					r.SellSeats = append(r.SellSeats, parseTHSSeat(s))
				}
			}
			result.Ranges = append(result.Ranges, r)
		}
	}
	return result, nil
}

func stockBillboardFromLegacy(date string, legacy Billboard) StockBillboard {
	var r BillboardRange
	r.RangeType = "1"
	r.StartDate, r.EndDate = date, date
	for _, rec := range legacy.Records {
		if rec.Reason != "" {
			r.Reasons = append(r.Reasons, rec.Reason)
		}
		if r.BuyValue == nil {
			r.BuyValue, r.SellValue, r.NetValue = rec.Buy, rec.Sell, rec.Net
		}
	}
	for i, seat := range legacy.Seats {
		bs := BillboardSeat{
			Name:      seat.Name,
			ShortName: seat.Name,
			Rank:      i + 1,
			Buy:       seat.Buy,
			Sell:      seat.Sell,
			Net:       seat.Net,
		}
		if seat.Net != nil && *seat.Net < 0 {
			r.SellSeats = append(r.SellSeats, bs)
		} else {
			r.BuySeats = append(r.BuySeats, bs)
		}
	}
	return StockBillboard{Date: date, Ranges: []BillboardRange{r}}
}

func (d Data) SeatDetail(ctx context.Context, orgID string, page int) (SeatDetail, error) {
	orgID = strings.TrimSpace(orgID)
	if orgID == "" {
		return SeatDetail{}, errors.New("缺少营业部标识")
	}
	if page < 1 {
		page = 1
	}
	var (
		infoBody, opBody []byte
		infoErr, opErr   error
		wg               sync.WaitGroup
	)
	wg.Go(func() {
		endpoint := "https://dq.10jqka.com.cn/fuyao/lhb/info/v1/basic_info?" + url.Values{"id": {orgID}, "type": {"1"}}.Encode()
		infoBody, infoErr = d.publicGetWithTimeout(ctx, detailReadTimeout, "同花顺营业部", endpoint, "https://data.10jqka.com.cn/")
	})
	wg.Go(func() {
		params := url.Values{
			"id":         {orgID},
			"type":       {"1"},
			"sort_type":  {"DESC"},
			"sort_field": {"0"},
			"page":       {strconv.Itoa(page)},
			"page_size":  {"30"},
		}
		endpoint := "https://dq.10jqka.com.cn/fuyao/lhb_service/trade/v1/operation?" + params.Encode()
		opBody, opErr = d.publicGetWithTimeout(ctx, detailReadTimeout, "同花顺营业部", endpoint, "https://data.10jqka.com.cn/")
	})
	wg.Wait()

	detail := SeatDetail{OrgID: orgID, Page: page}
	if infoErr == nil {
		var infoResp struct {
			StatusCode int `json:"status_code"`
			Data       *struct {
				ID          json.RawMessage `json:"id"`
				TradeAmount json.RawMessage `json:"trade_amount"`
				NetAmount   json.RawMessage `json:"net_amount"`
				DeptCount   json.RawMessage `json:"dept_count"`
				SalesDept   struct {
					OrgID    json.RawMessage `json:"org_id"`
					FullName string          `json:"full_name"`
					Name     string          `json:"name"`
				} `json:"sales_dept_info"`
				StockInfo *struct {
					Name          string `json:"name"`
					FewDaysBoards string `json:"few_days_boards"`
				} `json:"stock_info"`
			} `json:"data"`
		}
		if json.Unmarshal(infoBody, &infoResp) == nil && infoResp.StatusCode == 0 && infoResp.Data != nil {
			dInfo := infoResp.Data
			detail.Name = strings.TrimSpace(dInfo.SalesDept.FullName)
			if detail.Name == "" {
				detail.Name = strings.TrimSpace(dInfo.SalesDept.Name)
			}
			detail.TradeAmount = rawFloatPtr(dInfo.TradeAmount)
			detail.NetAmount = rawFloatPtr(dInfo.NetAmount)
			if c, ok := rawFloat(dInfo.DeptCount); ok {
				v := int(c)
				detail.DeptCount = &v
			}
			if dInfo.StockInfo != nil {
				detail.RecentStock = strings.TrimSpace(dInfo.StockInfo.Name)
				detail.RecentBoards = strings.TrimSpace(dInfo.StockInfo.FewDaysBoards)
			}
		}
	}
	if opErr == nil {
		var opResp struct {
			StatusCode int `json:"status_code"`
			Data       *struct {
				Total json.RawMessage `json:"total"`
				List  []struct {
					Code      string          `json:"code"`
					StockCode string          `json:"stock_code"`
					MarketID  json.RawMessage `json:"market_id"`
					Name      string          `json:"name"`
					TradeDate string          `json:"trade_date"`
					Change    json.RawMessage `json:"change"`
					NetBuy    json.RawMessage `json:"net_buy_amount"`
				} `json:"list"`
			} `json:"data"`
		}
		if json.Unmarshal(opBody, &opResp) == nil && opResp.StatusCode == 0 && opResp.Data != nil {
			if total, ok := rawFloat(opResp.Data.Total); ok {
				detail.TotalTrades = int(total)
			}
			for _, item := range opResp.Data.List {
				num := strings.TrimSpace(item.StockCode)
				if num == "" {
					num = strings.Split(strings.TrimSpace(item.Code), ".")[0]
				}
				if num == "" {
					continue
				}
				ex := StockByCode(num).Exchange
				if ex == "" {
					if rawString(item.MarketID) == "17" {
						ex = "SH"
					} else {
						ex = "SZ"
					}
				}
				detail.Trades = append(detail.Trades, SeatTrade{
					Code:      num,
					Exchange:  ex,
					Name:      strings.TrimSpace(item.Name),
					TradeDate: formatCompactDate(item.TradeDate),
					ChangePct: rawFloatPtr(item.Change),
					NetBuy:    rawFloatPtr(item.NetBuy),
				})
			}
		}
	}
	if infoErr != nil && opErr != nil {
		return SeatDetail{}, infoErr
	}
	return detail, nil
}

// --- Per-Stock Hot Rank (当前股票热度排名) ---

type HotRankCurrent struct {
	Rank           int      `json:"rank"`
	RankChange     *int     `json:"rank_change,omitempty"`
	MarketAllCount *int     `json:"market_all_count,omitempty"`
	CalcTime       string   `json:"calc_time,omitempty"`
	Heat           *float64 `json:"heat,omitempty"`
	Tag            string   `json:"tag,omitempty"`
}

type HotRankPoint struct {
	Date string `json:"date"`
	Rank int    `json:"rank"`
}

type StockHotRank struct {
	Current *HotRankCurrent `json:"current,omitempty"`
	History []HotRankPoint  `json:"history,omitempty"`
	Source  string          `json:"source,omitempty"` // "eastmoney" | "ths" | "none"
}

const eastmoneyHotGlobalID = "786e4c21-70dc-435a-93bb-38"

func (d Data) StockHotRank(ctx context.Context, code string) (StockHotRank, error) {
	stock := SecurityByCode(code)
	if stock.Code == "" {
		return StockHotRank{}, errSecurityNotFound
	}
	rankCode := eastmoneyRankCode(stock)
	if rankCode != "" {
		if em, err := d.eastmoneyStockHotRank(ctx, rankCode); err == nil && (em.Current != nil || len(em.History) > 0) {
			return em, nil
		}
	}
	return d.thsStockHotRankFallback(ctx, stock.Code)
}

func (d Data) eastmoneyStockHotRank(ctx context.Context, srcCode string) (StockHotRank, error) {
	payload := map[string]string{
		"appId":           "appId01",
		"globalId":        eastmoneyHotGlobalID,
		"srcSecurityCode": srcCode,
	}
	var (
		curBody, hisBody []byte
		curErr, hisErr   error
		wg               sync.WaitGroup
	)
	wg.Go(func() {
		curBody, curErr = d.publicPostJSON(ctx, "东方财富人气榜", "https://emappdata.eastmoney.com/stockrank/getCurrentLatest", payload)
	})
	wg.Go(func() {
		hisBody, hisErr = d.publicPostJSON(ctx, "东方财富人气榜", "https://emappdata.eastmoney.com/stockrank/getHisList", payload)
	})
	wg.Wait()
	if curErr != nil && hisErr != nil {
		return StockHotRank{}, curErr
	}

	result := StockHotRank{Source: "eastmoney"}
	if curErr == nil {
		var curResp struct {
			Status int `json:"status"`
			Code   int `json:"code"`
			Data   *struct {
				Rank           json.RawMessage `json:"rank"`
				RankChange     json.RawMessage `json:"rankChange"`
				MarketAllCount json.RawMessage `json:"marketAllCount"`
				CalcTime       string          `json:"calcTime"`
			} `json:"data"`
		}
		if json.Unmarshal(curBody, &curResp) == nil && curResp.Status == 0 && curResp.Code == 0 && curResp.Data != nil {
			if rank, ok := rawFloat(curResp.Data.Rank); ok && rank > 0 {
				cur := &HotRankCurrent{
					Rank:     int(math.Round(rank)),
					CalcTime: strings.TrimSpace(curResp.Data.CalcTime),
				}
				if chg, ok := rawFloat(curResp.Data.RankChange); ok {
					v := int(math.Round(chg))
					cur.RankChange = &v
				}
				if total, ok := rawFloat(curResp.Data.MarketAllCount); ok && total > 0 {
					v := int(math.Round(total))
					cur.MarketAllCount = &v
				}
				result.Current = cur
			}
		}
	}
	if hisErr == nil {
		var hisResp struct {
			Status int `json:"status"`
			Code   int `json:"code"`
			Data   []struct {
				Rank     json.RawMessage `json:"rank"`
				CalcTime string          `json:"calcTime"`
			} `json:"data"`
		}
		if json.Unmarshal(hisBody, &hisResp) == nil && hisResp.Status == 0 && hisResp.Code == 0 {
			for _, item := range hisResp.Data {
				rank, ok := rawFloat(item.Rank)
				date := formatCompactDate(item.CalcTime)
				if !ok || rank <= 0 || date == "" {
					continue
				}
				result.History = append(result.History, HotRankPoint{Date: date, Rank: int(math.Round(rank))})
			}
			slices.SortFunc(result.History, func(a, b HotRankPoint) int { return strings.Compare(a.Date, b.Date) })
		}
	}
	if result.Current == nil && len(result.History) == 0 {
		return StockHotRank{}, errors.New("东方财富未返回该股人气排名")
	}
	return result, nil
}

func (d Data) thsStockHotRankFallback(ctx context.Context, stockCode string) (StockHotRank, error) {
	endpoint := "https://dq.10jqka.com.cn/fuyao/hot_list_data/out/hot_list/v1/stock?stock_type=a&type=hour&list_type=normal&limit=100"
	body, err := d.publicGetWithTimeout(ctx, detailReadTimeout, "同花顺热榜", endpoint, "https://eq.10jqka.com.cn/")
	if err != nil {
		return StockHotRank{}, err
	}
	var resp struct {
		Data struct {
			StockList []struct {
				Code       string          `json:"code"`
				Order      json.RawMessage `json:"order"`
				HotRankChg json.RawMessage `json:"hot_rank_chg"`
				Rate       json.RawMessage `json:"rate"`
				Tag        struct {
					PopularityTag string `json:"popularity_tag"`
				} `json:"tag"`
			} `json:"stock_list"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return StockHotRank{}, errors.New("同花顺热榜格式无效")
	}
	for i, item := range resp.Data.StockList {
		if strings.TrimSpace(item.Code) != stockCode {
			continue
		}
		rank := i + 1
		if ord, ok := rawFloat(item.Order); ok && ord > 0 {
			rank = int(math.Round(ord))
		}
		cur := &HotRankCurrent{
			Rank: rank,
			Heat: rawFloatPtr(item.Rate),
			Tag:  strings.TrimSpace(item.Tag.PopularityTag),
		}
		if chg, ok := rawFloat(item.HotRankChg); ok {
			v := int(math.Round(chg))
			cur.RankChange = &v
		}
		return StockHotRank{Current: cur, Source: "ths"}, nil
	}
	return StockHotRank{Source: "none"}, nil
}

// --- Limit-Up Analysis (涨停分析) ---

type LimitUpRecord struct {
	Date           string   `json:"date"`
	Boards         int      `json:"boards"`
	BoardsText     string   `json:"boards_text"`
	Reason         string   `json:"reason,omitempty"`
	FirstLimitTime string   `json:"first_limit_time,omitempty"`
	LastLimitTime  string   `json:"last_limit_time,omitempty"`
	LimitType      string   `json:"limit_type,omitempty"`
	SealMoney      *float64 `json:"seal_money,omitempty"`
	Price          *float64 `json:"price,omitempty"`
	ChangePercent  *float64 `json:"change_percent,omitempty"`
	TurnoverRate   *float64 `json:"turnover_rate,omitempty"`
	MarketValue    *float64 `json:"market_value,omitempty"`
}

type LimitUpPoolEntry struct {
	Code string `json:"code"`
	LimitUpRecord
}

func (d Data) THSTradeDays(ctx context.Context) ([]string, error) {
	endpoint := "https://data.10jqka.com.cn/dataapi/transaction/market/v1/trade_day"
	body, err := d.publicGetWithTimeout(ctx, detailReadTimeout, "同花顺交易日历", endpoint, "https://data.10jqka.com.cn/")
	if err != nil {
		return nil, err
	}
	var resp struct {
		StatusCode int `json:"status_code"`
		Data       struct {
			TradeDayList []string `json:"trade_day_list"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &resp); err != nil || resp.StatusCode != 0 || len(resp.Data.TradeDayList) == 0 {
		return nil, errors.New("同花顺交易日历不可用")
	}
	days := make([]string, 0, len(resp.Data.TradeDayList))
	for _, day := range resp.Data.TradeDayList {
		if formatted := formatCompactDate(day); formatted != "" {
			days = append(days, formatted)
		}
	}
	slices.Sort(days)
	return days, nil
}

func (d Data) LimitUpPoolByDate(ctx context.Context, date string) ([]LimitUpPoolEntry, error) {
	compact := strings.ReplaceAll(formatCompactDate(date), "-", "")
	if len(compact) != 8 {
		return nil, errors.New("无效涨停日期")
	}
	formattedDate := formatCompactDate(compact)
	var all []LimitUpPoolEntry
	page := 1
	totalPages := 1
	for page <= totalPages && page <= 10 {
		params := url.Values{
			"page":        {strconv.Itoa(page)},
			"limit":       {"200"},
			"field":       {"199112,10,9001,330323,330324,330325,9002,330329,133971,133970,1968584,3475914,9003,9004"},
			"filter":      {"HS,GEM2STAR"},
			"order_field": {"330324"},
			"order_type":  {"0"},
			"date":        {compact},
		}
		endpoint := "https://data.10jqka.com.cn/dataapi/limit_up/limit_up_pool?" + params.Encode()
		body, err := d.publicGetWithTimeout(ctx, detailReadTimeout, "同花顺涨停池", endpoint, "https://data.10jqka.com.cn/")
		if err != nil {
			return nil, err
		}
		var resp struct {
			StatusCode int `json:"status_code"`
			Data       *struct {
				Page struct {
					Count json.RawMessage `json:"count"`
				} `json:"page"`
				Info []map[string]json.RawMessage `json:"info"`
			} `json:"data"`
		}
		if err := json.Unmarshal(body, &resp); err != nil || resp.StatusCode != 0 || resp.Data == nil {
			return nil, errors.New("同花顺涨停池解析失败")
		}
		if page == 1 {
			if c, ok := rawFloat(resp.Data.Page.Count); ok && c > 1 {
				totalPages = int(c)
			}
		}
		for _, row := range resp.Data.Info {
			code := rawString(row["code"])
			if code == "" {
				continue
			}
			boards := 1
			if rawVal, ok := rawFloat(row["high_days_value"]); ok && rawVal > 0 {
				boards = max(1, int(math.Floor(rawVal/65536)))
			}
			boardsText := rawString(row["high_days"])
			if boardsText == "" {
				boardsText = fmt.Sprintf("%d板", boards)
			}
			all = append(all, LimitUpPoolEntry{
				Code: code,
				LimitUpRecord: LimitUpRecord{
					Date:           formattedDate,
					Boards:         boards,
					BoardsText:     boardsText,
					Reason:         rawString(row["reason_type"]),
					FirstLimitTime: formatUnixBeijingHMS(row["first_limit_up_time"]),
					LastLimitTime:  formatUnixBeijingHMS(row["last_limit_up_time"]),
					LimitType:      rawString(row["limit_up_type"]),
					SealMoney:      rawFloatPtr(row["order_amount"]),
					Price:          rawFloatPtr(row["latest"]),
					ChangePercent:  rawFloatPtr(row["change_rate"]),
					TurnoverRate:   rawFloatPtr(row["turnover_rate"]),
					MarketValue:    rawFloatPtr(row["currency_value"]),
				},
			})
		}
		page++
	}
	return all, nil
}

func (d Data) StockLimitUpHistory(
	ctx context.Context,
	code string,
	lookbackDays int,
	tradeDays []string,
	cachedPool func(date string) ([]LimitUpPoolEntry, bool),
	savePool func(date string, rows []LimitUpPoolEntry),
) ([]LimitUpRecord, []string, error) {
	num := strings.Split(strings.TrimSpace(code), ".")[0]
	if num == "" {
		return nil, nil, errSecurityNotFound
	}
	if lookbackDays <= 0 {
		lookbackDays = 20
	}
	if len(tradeDays) == 0 {
		days, err := d.THSTradeDays(ctx)
		if err != nil {
			return nil, nil, err
		}
		tradeDays = days
	}
	start := max(0, len(tradeDays)-lookbackDays)
	target := slices.Clone(tradeDays[start:])
	slices.Reverse(target)

	results := make([]*LimitUpRecord, len(target))
	var (
		mu       sync.Mutex
		nextIdx  int
		firstErr error
		anyOK    bool
		wg       sync.WaitGroup
	)
	workers := min(3, len(target))
	for range workers {
		wg.Go(func() {
			for {
				mu.Lock()
				if nextIdx >= len(target) || ctx.Err() != nil {
					mu.Unlock()
					return
				}
				idx := nextIdx
				nextIdx++
				mu.Unlock()

				day := target[idx]
				var pool []LimitUpPoolEntry
				var err error
				if cachedPool != nil {
					mu.Lock()
					rows, ok := cachedPool(day)
					mu.Unlock()
					if ok {
						pool = rows
					}
				}
				if pool == nil {
					pool, err = d.LimitUpPoolByDate(ctx, day)
					if err == nil && savePool != nil {
						mu.Lock()
						savePool(day, pool)
						mu.Unlock()
					}
				}
				if err != nil {
					mu.Lock()
					if firstErr == nil {
						firstErr = err
					}
					mu.Unlock()
					continue
				}
				mu.Lock()
				anyOK = true
				mu.Unlock()
				for _, entry := range pool {
					if entry.Code == num {
						rec := entry.LimitUpRecord
						results[idx] = &rec
						break
					}
				}
			}
		})
	}
	wg.Wait()

	if !anyOK && firstErr != nil {
		return nil, tradeDays, firstErr
	}
	var out []LimitUpRecord
	for _, rec := range results {
		if rec != nil {
			out = append(out, *rec)
		}
	}
	return out, tradeDays, nil
}
