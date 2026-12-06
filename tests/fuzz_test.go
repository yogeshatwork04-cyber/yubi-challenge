package tests

import (
	"math"
	"testing"

	"yubi-challenge/src/bond"
)

func FuzzScheduleAndYield(f *testing.F) {
	f.Add(uint16(91), uint16(1501), uint16(400), uint8(0), int16(400))
	f.Add(uint16(0), uint16(1), uint16(0), uint8(120), int16(-2000))
	f.Add(uint16(42_200), uint16(36_599), uint16(8_959), uint8(23), int16(8000))
	f.Add(uint16(832), uint16(361), uint16(359), uint8(255), int16(-350))
	f.Fuzz(func(t *testing.T, offset, term, mark uint16, selector uint8, yieldBP int16) {
		start := date("1970-01-01") + bond.Date(offset)
		duration := bond.Date(1 + int(term)%36_600)
		settlement := start + bond.Date(int(mark)%int(duration))
		frequencies := []int{1, 2, 3, 4, 6, 12}
		dayCounts := []bond.DayCount{
			bond.ActualICMA, bond.ActualISDA, bond.Actual365Fixed, bond.Actual360, bond.ThirtyEuropean, bond.ThirtyUS,
		}
		adjustments := []bond.BusinessDayConvention{
			bond.Unadjusted, bond.ModifiedFollowing, bond.Following, bond.Preceding, bond.ModifiedPreceding,
		}
		terms := bond.Terms{
			IssueDate: start, MaturityDate: start + duration,
			CouponRate: float64(selector%51) / 200, PaymentsPerYear: frequencies[int(selector)%len(frequencies)],
			DayCount:              dayCounts[(int(selector)/6)%len(dayCounts)],
			BusinessDayConvention: adjustments[(int(selector)/12)%len(adjustments)],
		}
		engine, err := bond.Prepare(terms, bond.Calendar{}, settlement, 10_000)
		if err != nil {
			// Adjustment can move a short final cash date onto issue or before settlement.
			return
		}
		yield := float64(yieldBP) / 10000
		yield = max(-0.5, min(0.8, yield))
		quote := yieldQuote(t, engine, yield, true)
		if quote.DirtyPrice <= 0 || quote.SettlementValue <= 0 ||
			quote.Risk.DurationYears <= 0 || quote.Risk.DV01Per100 <= 0 {
			t.Fatalf("unexpected nonpositive value or first-order risk: %+v", quote)
		}
		next := yieldQuote(t, engine, yield+0.001, false)
		if next.DirtyPrice >= quote.DirtyPrice {
			t.Fatal("raising yield did not reduce price")
		}
		remainingPPB := 0
		for i, flow := range quote.CashFlows {
			if flow.PaymentDate <= settlement || (i > 0 && flow.PaymentDate < quote.CashFlows[i-1].PaymentDate) ||
				flow.CouponAmount < 0 || math.IsNaN(flow.PresentValue) {
				t.Fatalf("invalid unpaid cash flow at index %d: %+v", i, flow)
			}
			remainingPPB += flow.PrincipalPPB
		}
		if remainingPPB != 1_000_000_000 {
			t.Fatalf("principal did not conserve original face: %d parts", remainingPPB)
		}
	})
}

func TestFinalFollowingPaymentAfterContractualMaturity(t *testing.T) {
	terms := bond.Terms{
		IssueDate: date("2026-07-30"), MaturityDate: date("2027-01-30"),
		PaymentsPerYear: 2, CouponRate: 0.07, DayCount: bond.ActualICMA, BusinessDayConvention: bond.Following,
	}
	settlement := date("2027-02-01")
	engine := prepare(t, terms, settlement, 100, settlement)
	quote := yieldQuote(t, engine, 0, true)
	if len(quote.CashFlows) != 1 || quote.CashFlows[0].PaymentDate != date("2027-02-02") {
		t.Fatalf("wanted an unpaid February 2 flow, got %+v", quote.CashFlows)
	}
	closeTo(t, quote.AccruedPer100, 3.5, 1e-14)
	closeTo(t, quote.DirtyPrice, 103.5, 5e-14)
	closeTo(t, quote.CleanPrice, 100, 5e-14)
}
