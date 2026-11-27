package market

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

type PlateItem struct {
	Name      string   `json:"name"`
	Code      string   `json:"code,omitempty"`
	Change    *float64 `json:"change,omitempty"`
	UpCount   *int     `json:"up_count,omitempty"`
	DownCount *int     `json:"down_count,omitempty"`
	Tag       string   `json:"tag,omitempty"`
	Level     int      `json:"level,omitempty"`
}

type PlateAnalysis struct {
	Primary    *PlateItem  `json:"primary,omitempty"`
	Industries []PlateItem `json:"industries,omitempty"`
	Concepts   []PlateItem `json:"concepts,omitempty"`
	Areas      []PlateItem `json:"areas,omitempty"`
}

type BoardMember struct {
	Code           string   `json:"code"`
	Exchange       string   `json:"exchange"`
	Name           string   `json:"name"`
	Price          *float64 `json:"price,omitempty"`
	ChangePercent  *float64 `json:"change_percent,omitempty"`
	Turnover       *float64 `json:"turnover,omitempty"`
	TurnoverRate   *float64 `json:"turnover_rate,omitempty"`
	TotalMarketCap *float64 `json:"total_market_cap,omitempty"`
}

func (m BoardMember) Stock() Stock {
	if s := SecurityByCode(m.Code + "." + m.Exchange); s.Code != "" {
		s.Name = m.Name
		return s
	}
	return Stock{Code: m.Code, Name: m.Name, Exchange: m.Exchange}
}

var excludedConceptNames = map[string]bool{
	"融资融券": true, "转融券标的": true, "转融通": true, "深股通": true, "沪股通": true, "港股通": true,
	"AH股": true, "大盘股": true, "中盘股": true, "小盘股": true, "高价股": true, "低价股": true,
	"百元股": true, "破净股": true, "MSCI概念": true, "纳入富时罗素": true, "标普概念": true,
	"科创企业同股同权": true, "昨日高振幅": true, "昨日大额成交": true,
}

func keepConceptName(name string) bool {
	name = strings.TrimSpace(name)
	if name == "" || excludedConceptNames[name] {
		return false
	}
	return !strings.HasSuffix(name, "股通") && !strings.HasSuffix(name, "新高") && !strings.HasSuffix(name, "新低")
}

func normalizeBoardName(name string) string {
	s := strings.TrimSpace(name)
	for _, suffix := range []string{"概念", "板块", "指数", "行业", "Ⅱ", "Ⅲ", "II", "III", "ii", "iii"} {
		s = strings.TrimSuffix(s, suffix)
	}
	s = strings.ReplaceAll(s, " ", "")
	return strings.ToLower(s)
}

type boardRankEntry struct {
	Name      string
	Code      string
	Change    *float64
	UpCount   *int
	DownCount *int
	Source    string
}

func matchBoardRank(name string, ranks []boardRankEntry) *boardRankEntry {
	name = strings.TrimSpace(name)
	if name == "" || len(ranks) == 0 {
		return nil
	}
	for i := range ranks {
		if ranks[i].Name == name {
			return &ranks[i]
		}
	}
	norm := normalizeBoardName(name)
	if norm == "" {
		return nil
	}
	for i := range ranks {
		if normalizeBoardName(ranks[i].Name) == norm {
			return &ranks[i]
		}
	}
	allTencent := true
	for _, r := range ranks {
		if r.Source != "tencent" {
			allTencent = false
			break
		}
	}
	if allTencent {
		return nil
	}
	for i := range ranks {
		rn := normalizeBoardName(ranks[i].Name)
		if rn != "" && (strings.Contains(rn, norm) || strings.Contains(norm, rn)) {
			return &ranks[i]
		}
	}
	return nil
}

func (d Data) tencentBoardRanks(ctx context.Context, kind string) ([]boardRankEntry, error) {
	action := "getHyRank"
	switch kind {
	case "gn":
		action = "getGnRank"
	case "area":
		action = "getAreaRank"
	}
	endpoint := tencentXCXBaseURL + "/ifzqgtimg/appstock/fundflow/Fundflow/" + action + "?t=zljlr&o=1"
	body, err := d.publicGetWithTimeout(ctx, 8*time.Second, TencentSource, endpoint, "")
	if err != nil {
		return nil, err
	}
	var resp struct {
		Code json.RawMessage `json:"code"`
		Data struct {
			Data []struct {
				Code string          `json:"code"`
				Name string          `json:"name"`
				Gain json.RawMessage `json:"zdf"`
				ZGB  string          `json:"zgb"`
			} `json:"data"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, err
	}
	if code, ok := rawFloat(resp.Code); !ok || code != 0 {
		return nil, errors.New("腾讯板块排行返回异常")
	}
	out := make([]boardRankEntry, 0, len(resp.Data.Data))
	for _, row := range resp.Data.Data {
		code := strings.TrimSpace(row.Code)
		name := strings.TrimSpace(row.Name)
		if code == "" || name == "" {
			continue
		}
		code = strings.TrimPrefix(strings.TrimPrefix(code, "pt"), "PT")
		entry := boardRankEntry{
			Name:   name,
			Code:   code + ".BK",
			Change: rawFloatPtr(row.Gain),
			Source: "tencent",
		}
		if left, right, ok := strings.Cut(strings.TrimSpace(row.ZGB), "/"); ok {
			if u, err := strconv.Atoi(strings.TrimSpace(left)); err == nil {
				entry.UpCount = &u
			}
			if dn, err := strconv.Atoi(strings.TrimSpace(right)); err == nil {
				entry.DownCount = &dn
			}
		}
		out = append(out, entry)
	}
	if len(out) == 0 {
		return nil, errors.New("腾讯板块排行为空")
	}
	return out, nil
}

func (d Data) eastmoneyBoardRanks(ctx context.Context, kind string) ([]boardRankEntry, error) {
	fs := "m:90+t:2"
	switch kind {
	case "gn":
		fs = "m:90+t:3"
	case "area":
		fs = "m:90+t:1"
	}
	params := url.Values{
		"pn":     {"1"},
		"pz":     {"500"},
		"po":     {"1"},
		"np":     {"1"},
		"fid":    {"f3"},
		"fs":     {fs},
		"fields": {"f12,f14,f3,f104,f105"},
		"fltt":   {"2"},
		"invt":   {"2"},
		"ut":     {"b2884a393a59ad64002292a3e90d46a5"},
	}
	body, err := d.publicGetWithTimeout(ctx, 8*time.Second, "东方财富", "https://push2delay.eastmoney.com/api/qt/clist/get?"+params.Encode(), "https://quote.eastmoney.com/")
	if err != nil {
		return nil, err
	}
	var resp struct {
		Data struct {
			Diff []map[string]json.RawMessage `json:"diff"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, err
	}
	out := make([]boardRankEntry, 0, len(resp.Data.Diff))
	for _, row := range resp.Data.Diff {
		name := rawString(row["f14"])
		code := rawString(row["f12"])
		if name == "" {
			continue
		}
		entry := boardRankEntry{
			Name:   name,
			Code:   code,
			Change: rawFloatPtr(row["f3"]),
			Source: "eastmoney",
		}
		if u, ok := rawFloat(row["f104"]); ok {
			v := int(u)
			entry.UpCount = &v
		}
		if dn, ok := rawFloat(row["f105"]); ok {
			v := int(dn)
			entry.DownCount = &v
		}
		out = append(out, entry)
	}
	return out, nil
}

func (d Data) boardRanks(ctx context.Context, kind string) []boardRankEntry {
	if rows, err := d.tencentBoardRanks(ctx, kind); err == nil && len(rows) > 0 {
		return rows
	}
	if rows, err := d.eastmoneyBoardRanks(ctx, kind); err == nil && len(rows) > 0 {
		return rows
	}
	return nil
}

func buildPlateItem(name string, matched *boardRankEntry, tag string, level int) *PlateItem {
	name = strings.TrimSpace(name)
	if name == "" && matched != nil {
		name = matched.Name
	}
	if name == "" {
		return nil
	}
	item := PlateItem{Name: name, Tag: strings.TrimSpace(tag), Level: level}
	if matched != nil {
		item.Code = matched.Code
		item.Change = matched.Change
		item.UpCount = matched.UpCount
		item.DownCount = matched.DownCount
	}
	return &item
}

type tencentJiankuangRaw struct {
	GSJJ struct {
		GSMZ  string `json:"gsmz"`
		RiQi  string `json:"riqi"`
		DY    string `json:"dy"`
		YW    string `json:"yw"`
		Plate []struct {
			ID    string          `json:"id"`
			Code  string          `json:"code"`
			Name  string          `json:"name"`
			Level json.RawMessage `json:"level"`
		} `json:"plate"`
		Concept []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
			Tag  string `json:"tag"`
		} `json:"concept"`
		Area []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"area"`
	} `json:"gsjj"`
	GDGB struct {
		ZGB  string `json:"zgb"`
		LTGB string `json:"ltgb"`
		GDRS string `json:"gdrs"`
		RJCG string `json:"rjcg"`
	} `json:"gdgb"`
	ZYZB struct {
		Detail struct {
			Date   string `json:"date"`
			MGSY   string `json:"mgsy"`
			YYZSR  string `json:"yyzsr"`
			ZSRZZL string `json:"zsrzzl"`
			JLR    string `json:"jlr"`
			JLRZZL string `json:"jlrzzl"`
			MGJZC  string `json:"mgjzc"`
			JZCSYL string `json:"jzcsyl"`
			ZCFZL  string `json:"zcfzl"`
			SYL    string `json:"syl"`
			SJL    string `json:"sjl"`
		} `json:"detail"`
	} `json:"zyzb"`
	ZYSR []struct {
		Date   string `json:"date"`
		Detail []struct {
			Type   string `json:"type"`
			Detail []struct {
				Name   string          `json:"name"`
				Income string          `json:"income"`
				ZB     json.RawMessage `json:"zb"`
			} `json:"detail"`
			Others []struct {
				Name   string          `json:"name"`
				Income string          `json:"income"`
				ZB     json.RawMessage `json:"zb"`
			} `json:"others"`
		} `json:"detail"`
	} `json:"zysr"`
	HYDB *struct {
		HyName string                     `json:"hyname"`
		Date   string                     `json:"date"`
		Stock  map[string]json.RawMessage `json:"stock"`
		Hy     map[string]json.RawMessage `json:"hy"`
		HyMax  map[string]json.RawMessage `json:"hymax"`
		HyMin  map[string]json.RawMessage `json:"hymin"`
	} `json:"hydb"`
	FHSP []struct {
		ND      string `json:"nd"`
		Date    string `json:"date"`
		Content string `json:"content"`
	} `json:"fhsp"`
	GGJJ []struct {
		GG string `json:"gg"`
		ZW string `json:"zw"`
	} `json:"ggjj"`
}

func (d Data) tencentJiankuang(ctx context.Context, stock Stock) (*tencentJiankuangRaw, error) {
	var raw tencentJiankuangRaw
	err := d.tencentXCX(ctx, "/ifzqgtimg/appstock/app/stockinfo/jiankuang", map[string]string{
		"code":    providerSymbol(stock),
		"_appver": "9.4",
	}, &raw)
	if err != nil {
		return nil, err
	}
	return &raw, nil
}

func (d Data) PlateAnalysis(ctx context.Context, code string) (PlateAnalysis, error) {
	stock := SecurityByCode(code)
	if stock.Code == "" {
		return PlateAnalysis{}, errSecurityNotFound
	}
	var (
		jk        *tencentJiankuangRaw
		jkErr     error
		hyRanks   []boardRankEntry
		gnRanks   []boardRankEntry
		areaRanks []boardRankEntry
		wg        sync.WaitGroup
	)
	wg.Go(func() { jk, jkErr = d.tencentJiankuang(ctx, stock) })
	wg.Go(func() { hyRanks = d.boardRanks(ctx, "hy") })
	wg.Go(func() { gnRanks = d.boardRanks(ctx, "gn") })
	wg.Go(func() { areaRanks = d.boardRanks(ctx, "area") })
	wg.Wait()

	var snap emSnapshot
	needSnap := jk == nil || len(jk.GSJJ.Plate) == 0 || len(jk.GSJJ.Concept) == 0 || len(jk.GSJJ.Area) == 0
	if needSnap {
		if s, err := d.eastmoneyStockSnapshot(ctx, stock); err == nil {
			snap = s
		}
	}

	var result PlateAnalysis
	if jk != nil {
		for _, p := range jk.GSJJ.Plate {
			lvl, _ := rawFloat(p.Level)
			matched := matchBoardRank(p.Name, hyRanks)
			if item := buildPlateItem(p.Name, matched, "", int(lvl)); item != nil {
				if item.Code == "" {
					if c := strings.TrimSpace(p.Code); c != "" {
						item.Code = c
					} else if c := strings.TrimSpace(p.ID); c != "" {
						item.Code = c
					}
				}
				result.Industries = append(result.Industries, *item)
			}
		}
		for _, c := range jk.GSJJ.Concept {
			if !keepConceptName(c.Name) {
				continue
			}
			if item := buildPlateItem(c.Name, matchBoardRank(c.Name, gnRanks), c.Tag, 0); item != nil {
				result.Concepts = append(result.Concepts, *item)
			}
		}
		for _, a := range jk.GSJJ.Area {
			if item := buildPlateItem(a.Name, matchBoardRank(a.Name, areaRanks), "", 0); item != nil {
				result.Areas = append(result.Areas, *item)
			}
		}
	}

	if len(result.Industries) == 0 && snap.Industry != "" {
		if item := buildPlateItem(snap.Industry, matchBoardRank(snap.Industry, hyRanks), "", 0); item != nil {
			result.Industries = append(result.Industries, *item)
		}
	}
	if len(result.Concepts) == 0 && len(snap.Concepts) > 0 {
		for _, name := range snap.Concepts {
			if !keepConceptName(name) {
				continue
			}
			if item := buildPlateItem(name, matchBoardRank(name, gnRanks), "", 0); item != nil {
				result.Concepts = append(result.Concepts, *item)
			}
		}
	}
	if len(result.Areas) == 0 && snap.Region != "" {
		if item := buildPlateItem(snap.Region, matchBoardRank(snap.Region, areaRanks), "", 0); item != nil {
			result.Areas = append(result.Areas, *item)
		}
	}

	slices.SortStableFunc(result.Concepts, func(a, b PlateItem) int {
		at, bt := 0, 0
		if a.Tag != "" {
			at = 1
		}
		if b.Tag != "" {
			bt = 1
		}
		return bt - at
	})

	if len(result.Industries) > 0 {
		primary := result.Industries[len(result.Industries)-1]
		result.Primary = &primary
	}

	if result.Primary == nil && len(result.Industries) == 0 && len(result.Concepts) == 0 && len(result.Areas) == 0 {
		// Fallback to legacy AData bridge when online endpoints are unavailable.
		if rows, err := Sectors(ctx, stock.Code); err == nil && len(rows) > 0 {
			return plateAnalysisFromLegacy(rows), nil
		}
		if jkErr != nil {
			return PlateAnalysis{}, jkErr
		}
		return PlateAnalysis{}, errors.New("暂无板块分析数据")
	}
	return result, nil
}

func plateAnalysisFromLegacy(rows []Sector) PlateAnalysis {
	var result PlateAnalysis
	for _, row := range rows {
		item := PlateItem{Name: row.Name, Code: row.Code}
		switch row.Kind {
		case "行业":
			result.Industries = append(result.Industries, item)
		case "地域":
			result.Areas = append(result.Areas, item)
		default:
			if keepConceptName(row.Name) {
				result.Concepts = append(result.Concepts, item)
			}
		}
	}
	if len(result.Industries) > 0 {
		p := result.Industries[len(result.Industries)-1]
		result.Primary = &p
	}
	return result
}

func normalizeTencentBoardCode(code string) string {
	code = strings.TrimSpace(code)
	if code == "" {
		return ""
	}
	upper := strings.ToUpper(code)
	if strings.HasPrefix(upper, "PT") {
		return "pt" + upper[2:]
	}
	if strings.HasSuffix(upper, ".BK") {
		return "pt" + strings.TrimSuffix(upper, ".BK")
	}
	if strings.HasPrefix(upper, "01") || strings.HasPrefix(upper, "02") || strings.HasPrefix(upper, "BK") {
		return "pt" + upper
	}
	return ""
}

func (d Data) BoardMembers(ctx context.Context, boardCode, boardName string) ([]BoardMember, error) {
	ptCode := normalizeTencentBoardCode(boardCode)
	if ptCode != "" {
		if members, err := d.tencentBoardMembers(ctx, ptCode); err == nil && len(members) > 0 {
			return members, nil
		}
	}
	bkCode := strings.TrimSuffix(strings.TrimPrefix(strings.ToUpper(strings.TrimSpace(boardCode)), "PT"), ".BK")
	if strings.HasPrefix(bkCode, "BK") {
		if members, err := d.eastmoneyBoardMembers(ctx, bkCode); err == nil && len(members) > 0 {
			return members, nil
		}
	}
	// Resolve Tencent smartbox board code by name if raw code wasn't usable.
	if boardName = strings.TrimSpace(boardName); boardName != "" {
		if resolved, err := d.resolveTencentBoardCode(ctx, boardName); err == nil && resolved != "" && resolved != ptCode {
			if members, err := d.tencentBoardMembers(ctx, resolved); err == nil && len(members) > 0 {
				return members, nil
			}
		}
	}
	return nil, errors.New("暂未获取到该板块成分股")
}

func (d Data) resolveTencentBoardCode(ctx context.Context, boardName string) (string, error) {
	data, err := d.tencentJSON(ctx, tencentXCXBaseURL+"/ifzqgtimg/appstock/smartbox/search/get", url.Values{"q": {boardName}})
	if err != nil {
		return "", err
	}
	var res struct {
		Stock [][]string `json:"stock"`
	}
	if err := json.Unmarshal(data, &res); err != nil {
		return "", err
	}
	norm := normalizeBoardName(boardName)
	var fallback string
	for _, row := range res.Stock {
		if len(row) < 3 || strings.ToLower(row[0]) != "pt" {
			continue
		}
		code := "pt" + strings.ToUpper(strings.TrimSpace(row[1]))
		if strings.TrimSpace(row[2]) == boardName || normalizeBoardName(row[2]) == norm {
			return code, nil
		}
		if fallback == "" {
			fallback = code
		}
	}
	return fallback, nil
}

func (d Data) tencentBoardMembers(ctx context.Context, ptCode string) ([]BoardMember, error) {
	var resp struct {
		RankList []struct {
			Code     string          `json:"code"`
			Name     string          `json:"name"`
			Price    json.RawMessage `json:"zxj"`
			Change   json.RawMessage `json:"zdf"`
			Turnover json.RawMessage `json:"turnover"`
			HSL      json.RawMessage `json:"hsl"`
			ZSZ      json.RawMessage `json:"zsz"`
		} `json:"rank_list"`
	}
	err := d.tencentXCX(ctx, "/cgi/cgi-bin/rank/hs/getBoardRankList", map[string]string{
		"board_code": ptCode,
		"sort_type":  "turnover",
		"direct":     "down",
		"offset":     "0",
		"count":      "200",
	}, &resp)
	if err != nil {
		return nil, err
	}
	out := make([]BoardMember, 0, len(resp.RankList))
	for _, row := range resp.RankList {
		rawCode := strings.ToLower(strings.TrimSpace(row.Code))
		if len(rawCode) < 7 {
			continue
		}
		var ex, num string
		switch {
		case strings.HasPrefix(rawCode, "sh"):
			ex, num = "SH", rawCode[2:]
		case strings.HasPrefix(rawCode, "sz"):
			ex, num = "SZ", rawCode[2:]
		case strings.HasPrefix(rawCode, "bj"):
			ex, num = "BJ", rawCode[2:]
		case strings.HasPrefix(rawCode, "hk"):
			ex, num = "HK", rawCode[2:]
		default:
			continue
		}
		out = append(out, BoardMember{
			Code:           num,
			Exchange:       ex,
			Name:           strings.TrimSpace(row.Name),
			Price:          rawFloatPtr(row.Price),
			ChangePercent:  rawFloatPtr(row.Change),
			Turnover:       rawFloatPtr(row.Turnover),
			TurnoverRate:   rawFloatPtr(row.HSL),
			TotalMarketCap: rawFloatPtr(row.ZSZ),
		})
	}
	return out, nil
}

func (d Data) eastmoneyBoardMembers(ctx context.Context, bkCode string) ([]BoardMember, error) {
	params := url.Values{
		"pn":     {"1"},
		"pz":     {"200"},
		"po":     {"1"},
		"np":     {"1"},
		"fltt":   {"2"},
		"invt":   {"2"},
		"fid":    {"f6"},
		"fs":     {"b:" + bkCode},
		"fields": {"f12,f13,f14,f2,f3,f6,f8,f20"},
	}
	body, err := d.publicGetWithTimeout(ctx, 8*time.Second, "东方财富", "https://push2delay.eastmoney.com/api/qt/clist/get?"+params.Encode(), "https://quote.eastmoney.com/")
	if err != nil {
		return nil, err
	}
	var resp struct {
		Data struct {
			Diff []map[string]json.RawMessage `json:"diff"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, err
	}
	out := make([]BoardMember, 0, len(resp.Data.Diff))
	for _, row := range resp.Data.Diff {
		code := rawString(row["f12"])
		if code == "" {
			continue
		}
		stock := SecurityByCode(code)
		ex := stock.Exchange
		if ex == "" {
			if rawString(row["f13"]) == "1" {
				ex = "SH"
			} else {
				ex = "SZ"
			}
		}
		out = append(out, BoardMember{
			Code:           code,
			Exchange:       ex,
			Name:           rawString(row["f14"]),
			Price:          rawFloatPtr(row["f2"]),
			ChangePercent:  rawFloatPtr(row["f3"]),
			Turnover:       rawFloatPtr(row["f6"]),
			TurnoverRate:   rawFloatPtr(row["f8"]),
			TotalMarketCap: rawFloatPtr(row["f20"]),
		})
	}
	return out, nil
}
