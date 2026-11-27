package market

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math/big"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"adata/internal/localfile"
)

const (
	AlertAbove = iota
	AlertBelow
)

type AlertKind int

const (
	PriceRule AlertKind = iota
	OpenPercentRule
)

type PercentBase string

const (
	AlertBaseOpen          PercentBase = ""
	AlertBasePreviousClose PercentBase = "previous_close"
)

type AlertID struct {
	Kind      AlertKind
	Direction int
}

type PriceAlert struct {
	Target int64        `json:"target"`
	Hit    *MinuteQuote `json:"hit,omitempty"`
}

type WatchEntry struct {
	Stock       Stock         `json:"stock"`
	Favorite    bool          `json:"favorite,omitempty"`
	Rules       [2]PriceAlert `json:"price_alerts"`
	OpenRules   [2]PriceAlert `json:"open_alerts,omitzero"`
	PercentBase PercentBase   `json:"percent_base,omitempty"`
}

func (e WatchEntry) HitBasePrice(hit MinuteQuote) int64 {
	if e.PercentBase == AlertBasePreviousClose {
		return hit.PreviousClose
	}
	return hit.Open
}

func (e WatchEntry) valid() bool {
	stock := SecurityByCode(e.Stock.Code)
	if stock.Code == "" || stock.Exchange != e.Stock.Exchange {
		return false
	}
	if stock.Exchange == "HK" && !ValidCurrency(e.Stock.Currency) {
		return false
	}
	if e.PercentBase != AlertBaseOpen && e.PercentBase != AlertBasePreviousClose {
		return false
	}
	for _, rule := range e.Rules {
		if rule.Target < 0 || stock.Exchange != "HK" && rule.Target%(PriceScale/100) != 0 {
			return false
		}
		if rule.Hit != nil && (rule.Target == 0 || rule.Hit.At.IsZero() || rule.Hit.Price <= 0) {
			return false
		}
	}
	for i, rule := range e.OpenRules {
		if rule.Target < 0 || rule.Target%(PriceScale/100) != 0 || (i == AlertBelow && rule.Target >= 100*PriceScale) {
			return false
		}
		if rule.Hit != nil && (rule.Target == 0 || rule.Hit.At.IsZero() || rule.Hit.Price <= 0 || e.HitBasePrice(*rule.Hit) <= 0) {
			return false
		}
	}
	return true
}

func (e WatchEntry) HasActivePercentRule() bool {
	for _, rule := range e.OpenRules {
		if rule.Target > 0 && rule.Hit == nil {
			return true
		}
	}
	return false
}

func (e WatchEntry) HasActiveOpenRule() bool {
	return e.PercentBase == AlertBaseOpen && e.HasActivePercentRule()
}

func (e WatchEntry) HasActivePreviousCloseRule() bool {
	return e.PercentBase == AlertBasePreviousClose && e.HasActivePercentRule()
}

func (e WatchEntry) hasActiveRule() bool {
	if e.HasActivePercentRule() {
		return true
	}
	for _, rule := range e.Rules {
		if rule.Target > 0 && rule.Hit == nil {
			return true
		}
	}
	return false
}

func (e WatchEntry) empty() bool {
	return !e.Favorite &&
		e.Rules[AlertAbove].Target == 0 && e.Rules[AlertBelow].Target == 0 &&
		e.OpenRules[AlertAbove].Target == 0 && e.OpenRules[AlertBelow].Target == 0
}

// ApplyQuote returns the newly triggered rules. The caller checks the trading
// calendar and persists the new state before delivering notifications.
func (e *WatchEntry) ApplyQuote(now time.Time, quote Quote) []AlertID {
	latest := quote.Latest()
	if !freshAlertQuote(e.Stock.Code, now, latest) {
		return nil
	}
	var hits []AlertID
	for direction, rule := range e.Rules {
		if rule.Target <= 0 || rule.Hit != nil {
			continue
		}
		if (direction == AlertAbove && latest.Price >= rule.Target) || (direction == AlertBelow && latest.Price <= rule.Target) {
			hit := latest
			e.Rules[direction].Hit = &hit
			hits = append(hits, AlertID{Kind: PriceRule, Direction: direction})
		}
	}
	base := quote.OpeningPriceOn(now)
	if e.PercentBase == AlertBasePreviousClose {
		base = quote.PreviousClose
	}
	if base > 0 {
		for direction, rule := range e.OpenRules {
			if rule.Target <= 0 || rule.Hit != nil {
				continue
			}
			if openChangeReached(latest.Price, base, direction, rule.Target) {
				hit := latest
				if e.PercentBase == AlertBasePreviousClose {
					hit.PreviousClose = base
				} else {
					hit.Open = base
				}
				e.OpenRules[direction].Hit = &hit
				hits = append(hits, AlertID{Kind: OpenPercentRule, Direction: direction})
			}
		}
	}
	return hits
}

func openChangeReached(price, open int64, direction int, target int64) bool {
	diff := price - open
	if direction == AlertBelow {
		diff = open - price
	}
	if diff <= 0 {
		return false
	}
	lhs := new(big.Int).Mul(big.NewInt(diff), big.NewInt(100*PriceScale))
	rhs := new(big.Int).Mul(big.NewInt(open), big.NewInt(target))
	return lhs.Cmp(rhs) >= 0
}

func freshAlertQuote(code string, now time.Time, quote MinuteQuote) bool {
	age := now.Sub(quote.At)
	session := TradingSessionFor(code, now)
	return quote.Price > 0 && age >= 0 && age <= 2*time.Minute && session >= 0 &&
		TradingSessionFor(code, quote.At) == session &&
		quote.At.In(Beijing).Format(time.DateOnly) == now.In(Beijing).Format(time.DateOnly)
}

// WatchList owns the single local writer. Access it on the application UI thread.
type WatchList struct {
	path    string
	lock    *os.File
	entries map[string]WatchEntry
}

func OpenWatch(path string) (*WatchList, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	lock, err := os.OpenFile(path+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		lock.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, errors.New("另一个 aData 实例正在使用自选和提醒")
		}
		return nil, err
	}
	w := &WatchList{path: path, lock: lock, entries: make(map[string]WatchEntry)}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return w, nil
	}
	if err == nil {
		var entries []WatchEntry
		err = json.Unmarshal(data, &entries)
		if err == nil && entries == nil {
			err = errors.New("自选和提醒文件应为股票记录列表")
		}
		for _, entry := range entries {
			code := entry.Stock.Code
			if !entry.valid() || w.entries[code].Stock.Code != "" {
				err = errors.New("自选和提醒文件包含无效或重复的股票记录")
				break
			}
			w.entries[code] = entry
		}
	}
	if err != nil {
		w.Close()
		return nil, err
	}
	return w, nil
}

func (w *WatchList) Close() error {
	if w.lock == nil {
		return nil
	}
	lock := w.lock
	w.lock = nil
	return lock.Close()
}

func (w *WatchList) Entry(code string) WatchEntry { return w.entries[code] }

func (w *WatchList) Favorites() []Stock {
	var rows []Stock
	for _, entry := range w.entries {
		if entry.Favorite {
			rows = append(rows, entry.Stock)
		}
	}
	slices.SortFunc(rows, func(a, b Stock) int { return strings.Compare(a.Code, b.Code) })
	return rows
}

func (w *WatchList) ActiveStocks() []Stock {
	var rows []Stock
	for _, entry := range w.entries {
		if entry.hasActiveRule() {
			rows = append(rows, entry.Stock)
		}
	}
	return rows
}

func (w *WatchList) Update(entry WatchEntry) error {
	if w.lock == nil {
		return errors.New("自选文件已关闭")
	}
	if !entry.valid() {
		return errors.New("股票或提醒数据无效")
	}
	next := maps.Clone(w.entries)
	code := entry.Stock.Code
	if entry.empty() {
		delete(next, code)
	} else {
		next[code] = entry
	}
	rows := make([]WatchEntry, 0, len(next))
	rows = slices.AppendSeq(rows, maps.Values(next))
	slices.SortFunc(rows, func(a, b WatchEntry) int { return strings.Compare(a.Stock.Code, b.Stock.Code) })
	data, err := json.MarshalIndent(rows, "", "  ")
	if err == nil {
		err = localfile.Write(w.path, append(data, '\n'))
	}
	if err != nil {
		return fmt.Errorf("无法保存自选和提醒 · %w", err)
	}
	w.entries = next
	return nil
}
