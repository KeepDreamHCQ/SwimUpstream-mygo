package portfolio

import (
	"math"
	"testing"
)

func TestFeeRateValidationAndTradeRounding(t *testing.T) {
	for _, input := range []string{"", "-1", "0.00001", "100.0001", "0.025%", "1e-2"} {
		if _, err := ParseFeeRate(input); err == nil {
			t.Errorf("accepted invalid rate %q", input)
		}
	}
	for _, tc := range []struct {
		rate            string
		quantity, price int64
		want            int64
	}{
		{"0", 1000, 100_000, 0},
		{"0.025", 1000, 100_000, 25_000},
		{"0.025", 1, 200_000, 100},
		{"0.025", 1, 199_999, 0},
		{"100", 2, 9_123, 18_200},
	} {
		rate, err := ParseFeeRate(tc.rate)
		if err != nil || rate.String() != tc.rate {
			t.Fatalf("parse rate %q: %s, %v", tc.rate, rate, err)
		}
		if fee, err := rate.TradeFee(tc.quantity, tc.price); err != nil || fee != tc.want {
			t.Errorf("%s%% × %d × %d: fee %d, want %d, err %v", rate, tc.quantity, tc.price, fee, tc.want, err)
		}
	}
	if _, err := FeeRate(feeRateScale).TradeFee(math.MaxInt64, math.MaxInt64); err == nil {
		t.Fatal("an unrepresentable fee must fail instead of overflowing")
	}
}
