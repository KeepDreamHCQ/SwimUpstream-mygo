package statement

import (
	"cmp"
	"errors"
	"math"
	"math/big"
	"regexp"
	"slices"
	"strings"

	"swimupstream/internal/market"
	"swimupstream/internal/portfolio"
)

type Estimate struct {
	Rate               portfolio.FeeRate
	Amount, Commission int64 // In market.PriceScale units per yuan. Zero amount means a printed rate.
}

type word struct {
	Text       string
	Confidence float64
	X, Y, W, H float64
}

const (
	minConfidence = 0.5
	amountLabel   = `(?:成交金额|成交额)`
	feeLabel      = `(?:券商|交易)?佣金`
	rateLabel     = feeLabel + `(?:费率|率|比例)`
	decimal       = `(?:[0-9]+(?:\.[0-9]+)?|\.[0-9]+)`
	printedRate   = `(?:` + decimal + `\s*[%‰‱]|万(?:分之)?\s*` + decimal + `)`
	printedAmount = `(?:(?:¥|人民币)\s*)?(?:[0-9]{1,3}(?:,[0-9]{3})+|[0-9]+)(?:\.[0-9]{1,4})?(?:\s*元)?`
)

var (
	amountHeader = regexp.MustCompile(`^` + amountLabel + `$`)
	feeHeader    = regexp.MustCompile(`^` + feeLabel + `$`)
	rateHeader   = regexp.MustCompile(`^` + rateLabel + `$`)
	amountDetail = regexp.MustCompile(`(?:^|\s)` + amountLabel + `(?:\s*\(元\))?\s*:?\s*(` + printedAmount + `)(?:$|\s)`)
	feeDetail    = regexp.MustCompile(`(?:^|\s)` + feeLabel + `(?:\s*\(元\))?\s*:?\s*(` + printedAmount + `)(?:$|\s)`)
	rateDetail   = regexp.MustCompile(rateLabel + `\s*:?\s*(` + printedRate + `)(?:$|[ ,;。)])`)
	validRate    = regexp.MustCompile(`^` + printedRate + `$`)
	validAmount  = regexp.MustCompile(`^` + printedAmount + `$`)
	feeTotal     = regexp.MustCompile(`(?:费用|税费|手续费)(?:合计|总计)|总手续费`)
	subtotal     = regexp.MustCompile(`合计|小计|总计|汇总|累计`)
)

func estimateRate(pages [][]word) (Estimate, error) {
	var explicit *big.Rat
	var best Estimate
	var ambiguous, hasFeeTotal bool
	for _, page := range pages {
		rates, samples, pageHasFeeTotal := scanPage(page)
		hasFeeTotal = hasFeeTotal || pageHasFeeTotal
		for _, rate := range rates {
			if explicit != nil && explicit.Cmp(rate) != 0 {
				return Estimate{}, errors.New("识别到多个佣金费率，请手动填写")
			}
			explicit = rate
		}
		for _, sample := range samples {
			if sample.Amount <= 0 || sample.Commission > sample.Amount {
				continue
			}
			if sample.Amount > best.Amount {
				best, ambiguous = sample, false
			} else if sample.Amount == best.Amount && sample.Commission != best.Commission {
				ambiguous = true
			}
		}
	}
	rate := explicit
	if explicit != nil {
		best = Estimate{}
	} else if best.Amount > 0 && !ambiguous {
		rate = big.NewRat(best.Commission, best.Amount)
		rate.Mul(rate, big.NewRat(100, 1))
	} else if hasFeeTotal && best.Amount == 0 {
		return Estimate{}, errors.New("已读到费用合计。请导入含「成交金额」和「佣金」的交割明细，或手动填写。")
	} else {
		return Estimate{}, errors.New("未能确认交割单上的成交金额和佣金，请更换交割单或手动填写")
	}
	if rate.Cmp(big.NewRat(100, 1)) > 0 {
		return Estimate{}, errors.New("识别的佣金费率超出范围，请手动填写")
	}
	var err error
	best.Rate, err = portfolio.ParseFeeRate(rate.FloatString(market.PriceDecimals))
	if err != nil {
		return Estimate{}, err
	}
	return best, nil
}

func scanPage(page []word) (rates []*big.Rat, samples []Estimate, hasFeeTotal bool) {
	var amountCol, feeCol, rateCol column
	var labeledAmounts, labeledFees []int64
	for _, row := range pageRows(page) {
		text := joinedText(row)
		hasFeeTotal = hasFeeTotal || feeTotal.MatchString(text)
		for _, match := range rateDetail.FindAllStringSubmatch(text, -1) {
			if rate := parsePrintedRate(match[1]); rate != nil {
				rates = append(rates, rate)
			}
		}
		if subtotal.MatchString(text) {
			amountCol, feeCol, rateCol = column{}, column{}, column{}
			continue
		}
		amount, fee, rate := headerColumn(row, amountHeader), headerColumn(row, feeHeader), headerColumn(row, rateHeader)
		if (amount.valid() && fee.valid()) || (rate.valid() && (amount.valid() || fee.valid())) {
			amountCol, feeCol, rateCol = amount, fee, rate
			continue
		}
		if rate := parsePrintedRate(rateCol.text(row)); rate != nil {
			rates = append(rates, rate)
		}
		if amount, err := parseMoney(amountCol.text(row)); err == nil {
			if fee, err := parseMoney(feeCol.text(row)); err == nil {
				samples = append(samples, Estimate{Amount: amount, Commission: fee})
			}
		}
		amounts, fees := detailMoney(text, amountDetail), detailMoney(text, feeDetail)
		if len(amounts) == 1 && len(fees) == 1 {
			samples = append(samples, Estimate{Amount: amounts[0], Commission: fees[0]})
		}
		labeledAmounts = append(labeledAmounts, amounts...)
		labeledFees = append(labeledFees, fees...)
	}
	// A single-trade detail can put its two labeled values on separate lines.
	if len(labeledAmounts) == 1 && len(labeledFees) == 1 {
		samples = append(samples, Estimate{Amount: labeledAmounts[0], Commission: labeledFees[0]})
	}
	return rates, samples, hasFeeTotal
}

func detailMoney(text string, pattern *regexp.Regexp) []int64 {
	var results []int64
	for _, match := range pattern.FindAllStringSubmatch(text, -1) {
		if amount, err := parseMoney(match[1]); err == nil {
			results = append(results, amount)
		}
	}
	return results
}

func parseMoney(text string) (int64, error) {
	if !validAmount.MatchString(text) {
		return 0, errors.New("无效的交割单金额")
	}
	text = strings.TrimPrefix(strings.TrimPrefix(text, "¥"), "人民币")
	return portfolio.ParseAmount(strings.ReplaceAll(strings.TrimSuffix(text, "元"), ",", ""), market.PriceDecimals)
}

func parsePrintedRate(text string) *big.Rat {
	if !validRate.MatchString(text) {
		return nil
	}
	text = strings.Join(strings.Fields(text), "")
	divisor := int64(1)
	switch {
	case strings.HasPrefix(text, "万"):
		divisor = 100
		text = strings.TrimPrefix(strings.TrimPrefix(text, "万"), "分之")
	case strings.HasSuffix(text, "‰"):
		divisor = 10
		text = strings.TrimSuffix(text, "‰")
	case strings.HasSuffix(text, "‱"):
		divisor = 100
		text = strings.TrimSuffix(text, "‱")
	default:
		text = strings.TrimSuffix(text, "%")
	}
	rate, ok := new(big.Rat).SetString(text)
	if !ok {
		return nil
	}
	return rate.Quo(rate, big.NewRat(divisor, 1))
}

func pageRows(page []word) [][]word {
	page = slices.DeleteFunc(page, func(w word) bool { return w.W <= 0 || w.H <= 0 || strings.TrimSpace(w.Text) == "" })
	for i := range page {
		page[i].Text = strings.TrimSpace(strings.Map(func(r rune) rune {
			if r >= '！' && r <= '～' {
				return r - ('！' - '!')
			}
			if r == '￥' {
				return '¥'
			}
			return r
		}, page[i].Text))
	}
	centerY := func(w word) float64 { return w.Y + w.H/2 }
	slices.SortStableFunc(page, func(a, b word) int { return cmp.Compare(centerY(a), centerY(b)) })
	var rows [][]word
	for _, w := range page {
		if len(rows) > 0 {
			last := &rows[len(rows)-1]
			anchor := (*last)[0]
			if math.Abs(centerY(w)-centerY(anchor)) <= 0.6*min(w.H, anchor.H) {
				*last = append(*last, w)
				continue
			}
		}
		rows = append(rows, []word{w})
	}
	for _, row := range rows {
		slices.SortStableFunc(row, func(a, b word) int { return cmp.Compare(a.X, b.X) })
	}
	return rows
}

type column struct{ left, right float64 }

func (c column) valid() bool { return c.left < c.right }

func headerColumn(row []word, label *regexp.Regexp) column {
	var matched column
	for i, w := range row {
		if w.Confidence < minConfidence || !label.MatchString(strings.TrimSuffix(w.Text, "(元)")) {
			continue
		}
		if matched.valid() {
			return column{}
		}
		matched = column{0, 1}
		if i > 0 {
			prev := row[i-1]
			matched.left = (prev.X + prev.W + w.X) / 2
		}
		if i+1 < len(row) {
			matched.right = (w.X + w.W + row[i+1].X) / 2
		}
		if i == 0 && len(row) > 1 {
			matched.left = max(0, w.X-(matched.right-w.X-w.W))
		}
		if i == len(row)-1 && i > 0 {
			matched.right = min(1, w.X+w.W+(w.X-matched.left))
		}
	}
	return matched
}

func (c column) text(row []word) string {
	var words []word
	for _, w := range row {
		if x := w.X + w.W/2; x >= c.left && x < c.right {
			words = append(words, w)
		}
	}
	return joinedText(words)
}

func joinedText(words []word) string {
	var text strings.Builder
	for _, w := range words {
		if text.Len() > 0 {
			text.WriteByte(' ')
		}
		if w.Confidence >= minConfidence {
			text.WriteString(w.Text)
		} else {
			text.WriteByte('?')
		}
	}
	return text.String()
}
