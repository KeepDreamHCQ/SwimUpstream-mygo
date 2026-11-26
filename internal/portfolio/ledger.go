package portfolio

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/big"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"adata/internal/localfile"
	"adata/internal/market"
)

type Side string

const (
	Buy  Side = "buy"
	Sell Side = "sell"
)

// Price and Fee are in market.PriceScale units of the instrument's currency.
type Trade struct {
	ID         uint64            `json:"id"`
	Instrument market.Instrument `json:"instrument"`
	Name       string            `json:"name,omitempty"`
	At         time.Time         `json:"at"`
	Side       Side              `json:"side"`
	Quantity   int64             `json:"quantity"`
	Price      int64             `json:"price"`
	Fee        int64             `json:"fee"`
}

func (t Trade) validate() error {
	if err := t.Instrument.Validate(); err != nil {
		return err
	}
	if market.IsHongKong(t.Instrument.Code) && !market.ValidCurrency(t.Instrument.Currency) {
		return errors.New("港股成交须有有效的交易币种")
	}
	switch {
	case t.At.IsZero() || t.At.Year() < 1 || t.At.Year() > 9999:
		return errors.New("请输入有效成交时间")
	case t.Side != Buy && t.Side != Sell:
		return errors.New("请选择买入或卖出")
	case t.Quantity <= 0:
		return errors.New("成交数量必须是正整数")
	case t.Price <= 0:
		return errors.New("成交价必须大于 0")
	case t.Fee < 0 || t.Fee%(market.PriceScale/100) != 0:
		return errors.New("手续费须为非负金额，精确到分")
	}
	return nil
}

// ParseAmount converts decimal yuan to fixed price units without floating-point rounding.
func ParseAmount(input string, digits int) (int64, error) {
	input = strings.TrimSpace(input)
	whole, fraction, _ := strings.Cut(input, ".")
	if whole == "" && fraction == "" || len(fraction) > min(digits, market.PriceDecimals) {
		return 0, fmt.Errorf("请输入非负金额，最多 %d 位小数", digits)
	}
	for _, digit := range whole + fraction {
		if digit < '0' || digit > '9' {
			return 0, fmt.Errorf("请输入非负金额，最多 %d 位小数", digits)
		}
	}
	amount, err := strconv.ParseInt(whole+fraction+strings.Repeat("0", market.PriceDecimals-len(fraction)), 10, 64)
	if err != nil {
		return 0, errors.New("金额超出可录入范围")
	}
	return amount, nil
}

func Yuan(units int64) *big.Rat {
	return big.NewRat(units, market.PriceScale)
}

// Ledger owns a single writer lock for its lifetime. The window uses it on the UI thread.
type Ledger struct {
	path   string
	lock   *os.File
	trades []Trade
}

func DefaultPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "aData", "trades.json"), nil
}

func Open(path string) (*Ledger, error) {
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
			return nil, errors.New("成交簿正在由另一个 aData 实例使用")
		}
		return nil, err
	}
	ledger := &Ledger{path: path, lock: lock, trades: []Trade{}}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return ledger, nil
	}
	if err == nil {
		err = json.Unmarshal(data, &ledger.trades)
		if err == nil && ledger.trades == nil {
			err = errors.New("成交簿应为成交记录列表")
		}
		if err == nil {
			err = prepare(ledger.trades)
		}
	}
	if err != nil {
		ledger.Close()
		return nil, err
	}
	return ledger, nil
}

func (l *Ledger) Close() error {
	if l.lock == nil {
		return nil
	}
	err := l.lock.Close()
	l.lock = nil
	return err
}

func (l *Ledger) Trades() []Trade {
	return slices.Clone(l.trades)
}

func (l *Ledger) Upsert(trade Trade) error {
	if err := trade.validate(); err != nil {
		return err
	}
	trade.At = trade.At.In(market.Beijing).Truncate(time.Second)
	if trade.At.After(time.Now()) {
		return errors.New("成交时间不能晚于现在")
	}
	trade.Name = strings.TrimSpace(trade.Name)
	next := l.Trades()
	if trade.ID != 0 {
		index := slices.IndexFunc(next, func(existing Trade) bool { return existing.ID == trade.ID })
		if index < 0 {
			return errors.New("找不到要修改的成交")
		}
		next[index] = trade
		return l.save(next)
	}
	for _, existing := range next {
		trade.ID = max(trade.ID, existing.ID)
	}
	if trade.ID == math.MaxUint64 {
		return errors.New("成交编号已用尽")
	}
	trade.ID++
	return l.save(append(next, trade))
}

func (l *Ledger) Delete(id uint64) error {
	next := l.Trades()
	index := slices.IndexFunc(next, func(trade Trade) bool { return trade.ID == id })
	if index < 0 {
		return errors.New("找不到要删除的成交")
	}
	return l.save(slices.Delete(next, index, index+1))
}

func prepare(trades []Trade) error {
	seen := make(map[uint64]bool, len(trades))
	registered := make(map[string]market.Instrument)
	for _, trade := range trades {
		if trade.ID == 0 || seen[trade.ID] {
			return errors.New("成交编号缺失或重复")
		}
		if err := trade.validate(); err != nil {
			return fmt.Errorf("成交 #%d · %w", trade.ID, err)
		}
		if instrument := trade.Instrument; market.IsHongKong(instrument.Code) {
			if existing, ok := registered[instrument.Code]; ok && existing != instrument {
				return fmt.Errorf("%s 的成交币种或证券品种不一致", instrument.Code)
			}
			registered[instrument.Code] = instrument
		}
		seen[trade.ID] = true
	}
	slices.SortFunc(trades, func(a, b Trade) int {
		if order := a.At.Compare(b.At); order != 0 {
			return order
		}
		return cmp.Compare(a.ID, b.ID)
	})
	_, err := replay(trades, time.Time{})
	return err
}

func (l *Ledger) save(next []Trade) error {
	if l.lock == nil {
		return errors.New("成交簿已关闭")
	}
	if err := prepare(next); err != nil {
		return err
	}
	data, err := json.MarshalIndent(next, "", "  ")
	if err != nil {
		return err
	}
	if err := localfile.Write(l.path, append(data, '\n')); err != nil {
		return fmt.Errorf("无法保存成交簿 · %w", err)
	}
	l.trades = next
	return nil
}
