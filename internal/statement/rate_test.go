package statement

import (
	"slices"
	"strings"
	"testing"
)

func fixtureRow(y float64, cells ...string) []word {
	var words []word
	for i, text := range cells {
		if text != "" {
			words = append(words, word{Text: text, Confidence: 0.95, X: 0.04 + float64(i)*0.18, Y: y, W: 0.12, H: 0.04})
		}
	}
	return words
}

func TestRateFromLargestTradeAndCommissionColumn(t *testing.T) {
	head := func() []word {
		return fixtureRow(0.1, "证券代码", "成交金额（元）", "佣金", "印花税", "过户费")
	}
	first := slices.Concat(head(), fixtureRow(0.3, "601288", "1,000.00", "5.00", "0.50", "0.01"))
	second := slices.Concat(
		fixtureRow(0.8, "合计", "70,000.00", "20.00", "10.50", "0.20"),
		fixtureRow(0.5, "000001", "50,000.00", "", "25.00", "0.50"),
		head(),
		fixtureRow(0.3, "601288", "２０，０００．００", "5.00", "10.00", "0.20"),
	)
	got, err := estimateRate([][]word{first, second})
	if err != nil || got.Rate.String() != "0.025" || got.Amount != 200_000_000 || got.Commission != 50_000 {
		t.Fatalf("estimate = %+v, err = %v", got, err)
	}
}

func TestPrintedCommissionRateTakesPrecedence(t *testing.T) {
	page := slices.Concat(
		fixtureRow(0.1, "佣金费率：万分之2.5"),
		fixtureRow(0.2, "交易佣金比例", "0.25 ‰"),
		fixtureRow(0.3, "成交金额:10,000.00", "佣金:5.00"),
	)
	got, err := estimateRate([][]word{page})
	if err != nil || got.Rate.String() != "0.025" || got.Amount != 0 {
		t.Fatalf("printed rate = %+v, err = %v", got, err)
	}
	conflict := fixtureRow(0.1, "佣金费率", "0.030%")
	if _, err := estimateRate([][]word{page, conflict}); err == nil || !strings.Contains(err.Error(), "多个佣金费率") {
		t.Fatalf("expected conflicting rates to require manual entry, got %v", err)
	}
}

func TestCommissionRateNeedsMatchingSourceFields(t *testing.T) {
	weakFee := fixtureRow(0.2, "佣金:5.00")
	weakFee[0].Confidence = 0.1
	for name, pages := range map[string][][]word{
		"total fees only":           {fixtureRow(0.1, "成交金额:10,000.00", "手续费:9.00")},
		"values on different pages": {fixtureRow(0.1, "成交额:10,000.00"), fixtureRow(0.2, "佣金:5.00")},
		"uncertain commission":      {slices.Concat(fixtureRow(0.1, "成交额:10,000.00"), weakFee)},
		"tied largest with conflicting commissions": {slices.Concat(
			fixtureRow(0.1, "成交额:10,000.00", "佣金:5.00"), fixtureRow(0.2, "成交额:10,000.00", "佣金:6.00"),
		)},
	} {
		t.Run(name, func(t *testing.T) {
			if got, err := estimateRate(pages); err == nil {
				t.Fatalf("unexpected rate from ambiguous OCR: %+v", got)
			}
		})
	}
	page := slices.Concat(fixtureRow(0.1, "成交金额", "人民币 20,000.00 元"), fixtureRow(0.2, "券商佣金", "￥5.00"))
	got, err := estimateRate([][]word{page})
	if err != nil || got.Rate.String() != "0.025" {
		t.Fatalf("single-trade detail = %+v, err = %v", got, err)
	}
}

func TestFeeTotalNeedsCommissionDetail(t *testing.T) {
	summary := slices.Concat(
		fixtureRow(0.1, "证券买入"),
		fixtureRow(0.2, "发生金额", "-20005.000"),
		fixtureRow(0.3, "成交数量", "1000", "费用合计", "5.000"),
		fixtureRow(0.4, "证券卖出"),
		fixtureRow(0.5, "发生金额", "19985.000"),
		fixtureRow(0.6, "成交数量", "1000", "费用合计", "15.000"),
	)
	if _, err := estimateRate([][]word{summary}); err == nil ||
		!strings.Contains(err.Error(), "已读到费用合计") || !strings.Contains(err.Error(), "手动填写") {
		t.Fatalf("expected guidance for total fees without commission details, got %v", err)
	}

	printedRate := fixtureRow(0.1, "券商佣金率", "0.025%")
	got, err := estimateRate([][]word{summary, printedRate})
	if err != nil || got.Rate.String() != "0.025" || got.Amount != 0 {
		t.Fatalf("expected the printed rate to take precedence, got %+v, err = %v", got, err)
	}
}
