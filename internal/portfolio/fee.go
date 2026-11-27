package portfolio

import (
	"errors"
	"math/big"
	"strings"

	"swimupstream/internal/market"
)

// FeeRate is a fraction of the trade amount in millionths (0.025% is 250).
type FeeRate int64

const feeRateScale = 100 * market.PriceScale

func ParseFeeRate(percent string) (FeeRate, error) {
	rate, err := ParseAmount(percent, market.PriceDecimals)
	if err != nil || rate > feeRateScale {
		return 0, errors.New("请输入 0 到 100 之间的费率，最多四位小数")
	}
	return FeeRate(rate), nil
}

func (rate FeeRate) String() string {
	return strings.TrimRight(strings.TrimRight(Yuan(int64(rate)).FloatString(market.PriceDecimals), "0"), ".")
}

func (rate FeeRate) TradeFee(quantity, price int64) (int64, error) {
	amount := total(quantity, price)
	if amount == nil {
		return 0, errors.New("成交价必须大于 0")
	}
	amount.Mul(amount, big.NewRat(int64(rate), feeRateScale))
	return ParseAmount(amount.FloatString(2), 2)
}
