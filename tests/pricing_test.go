package tests

import (
	"fmt"
	"math"
	"math/big"
	"math/rand/v2"
	"testing"

	"yubi-challenge/src/bond"
)

func regularTerms(years, frequency int, coupon float64) bond.Terms {
	return bond.Terms{
		IssueDate: date("2020-01-15"), MaturityDate: date(fmt.Sprintf("%d-01-15", 2020+years)),
		PaymentsPerYear: frequency, DayCount: bond.ActualICMA, CouponRate: coupon,
	}
}

// This oracle sums exact rational coupons and reciprocal integer powers.
func rationalPrice(years, frequency int, couponBP, yieldDenominator, yieldNumerator int64) float64 {
	base := new(big.Rat).Add(big.NewRat(1, 1), big.NewRat(yieldNumerator, yieldDenominator*int64(frequency)))
	discount := new(big.Rat).Inv(base)
	power := big.NewRat(1, 1)
	coupon := big.NewRat(couponBP, 100*int64(frequency))
	regularPayment := new(big.Rat).Set(coupon)
	finalPayment := new(big.Rat).Add(coupon, big.NewRat(100, 1))
	pv, term := new(big.Rat), new(big.Rat)
	for period := 1; period <= years*frequency; period++ {
		power.Mul(power, discount)
		payment := regularPayment
		if period == years*frequency {
			payment = finalPayment
		}
		pv.Add(pv, term.Mul(power, payment))
	}
	result, _ := pv.Float64()
	return result
}

func TestBinary64VersusRationalOracle(t *testing.T) {
	const years, couponBP = 25, 675
	maxRelativeError := 0.0
	for _, frequency := range []int{1, 2, 3, 4, 6, 12} {
		terms := regularTerms(years, frequency, couponBP/10000.0)
		engine := prepare(t, terms, terms.IssueDate, 100)
		for _, input := range [][2]int64{{-3, 100}, {-1, 100}, {0, 1}, {1, 1_000_000_000_000}, {37, 1000}, {22, 100}} {
			rate := float64(input[0]) / float64(input[1])
			want := rationalPrice(years, frequency, couponBP, input[1], input[0])
			quote := yieldQuote(t, engine, rate, false)
			relative := math.Abs(quote.DirtyPrice/want - 1)
			maxRelativeError = max(maxRelativeError, relative)
			if relative > 2.5e-13 {
				t.Errorf("frequency %d, yield %g, got %.16g, exact rounded %.16g", frequency, rate, quote.DirtyPrice, want)
			}
		}
	}
	t.Logf("36 exact rational cases; max relative error %.3g", maxRelativeError)
}

func TestParDirtyCleanAndRisk(t *testing.T) {
	terms := regularTerms(10, 2, 0.06)
	atCoupon := yieldQuote(t, prepare(t, terms, terms.IssueDate, 100), 0.06, true)
	closeTo(t, atCoupon.DirtyPrice, 100, 2e-13)
	closeTo(t, atCoupon.AccruedPer100, 0, 0)
	engine := prepare(t, terms, date("2023-02-05"), 100)
	const rate, step = 0.056, 1e-5
	quote := yieldQuote(t, engine, rate, true)
	up := yieldQuote(t, engine, rate+step, false)
	down := yieldQuote(t, engine, rate-step, false)
	closeTo(t, quote.CleanPrice+quote.AccruedPer100, quote.DirtyPrice, 1e-13)
	closeTo(t, quote.Risk.DV01Per100, (down.DirtyPrice-up.DirtyPrice)/(2*step)*1e-4, 2e-9)
	closeTo(t, quote.Risk.ConvexityYears2, (down.DirtyPrice+up.DirtyPrice-2*quote.DirtyPrice)/(step*step*quote.DirtyPrice), 1e-5)
	var cashPV float64
	for _, flow := range quote.CashFlows {
		cashPV += flow.PresentValue
	}
	closeTo(t, cashPV, quote.SettlementValue, 2e-13)
}

func TestCurveInterpolationAndParallelRisk(t *testing.T) {
	terms := bond.Terms{IssueDate: date("2025-07-15"), MaturityDate: date("2026-07-15"),
		PaymentsPerYear: 2, DayCount: bond.ActualICMA, CouponRate: 0.08}
	engine := prepare(t, terms, terms.IssueDate, 100)
	curve := []bond.ZeroPoint{
		{Date: date("2025-12-15"), Rate: -0.02},
		{Date: date("2026-06-15"), Rate: 0.043},
		{Date: date("2026-07-15"), Rate: 0.052},
	}
	quote, err := engine.PriceCurve(curve, true)
	if err != nil {
		t.Fatal(err)
	}
	low, high := math.Exp(0.02*153.0/365), math.Exp(-0.043*335.0/365)
	weight := 31.0 / 182
	firstDF := math.Pow(low, 1-weight) * math.Pow(high, weight)
	want := 4*firstDF + 104*math.Exp(-0.052)
	closeTo(t, quote.CashFlows[0].DiscountFactor, firstDF, 2e-15)
	closeTo(t, quote.DirtyPrice, want, 5e-14)
	shift := func(delta float64) float64 {
		points := append([]bond.ZeroPoint(nil), curve...)
		for index := range points {
			points[index].Rate += delta
		}
		value, err := engine.PriceCurve(points, false)
		if err != nil {
			t.Fatal(err)
		}
		return value.DirtyPrice
	}
	closeTo(t, quote.Risk.DV01Per100, (shift(-1e-5)-shift(1e-5))/2e-5*1e-4, 1e-11)
	if _, err := engine.PriceCurve(curve[:2], false); err == nil {
		t.Error("extrapolated past the last zero-curve point")
	}
	if _, err := engine.PriceCurve([]bond.ZeroPoint{curve[2], curve[0]}, false); err == nil {
		t.Error("accepted unordered zero curve")
	}
}

func TestYieldMonotonicityAndInverseOnGeneratedTerms(t *testing.T) {
	random := rand.New(rand.NewPCG(23, 626))
	frequencies := []int{1, 2, 3, 4, 6, 12}
	conventions := []bond.DayCount{bond.ActualICMA, bond.ActualISDA, bond.Actual365Fixed, bond.Actual360, bond.ThirtyEuropean, bond.ThirtyUS}
	for i := range 240 {
		terms := regularTerms(1+random.IntN(39), frequencies[i%len(frequencies)], random.Float64()*0.16)
		terms.DayCount = conventions[(i/len(frequencies))%len(conventions)]
		terms.IssueDate += bond.Date(random.IntN(300))
		settlement := terms.IssueDate + bond.Date(random.IntN(int(terms.MaturityDate-terms.IssueDate)))
		engine := prepare(t, terms, settlement, 100+random.Float64()*1_000_000)
		rate := (random.Float64() - 0.30) * 0.7
		low := yieldQuote(t, engine, rate-0.0001, false)
		quote := yieldQuote(t, engine, rate, false)
		high := yieldQuote(t, engine, rate+0.0001, false)
		if !(low.DirtyPrice > quote.DirtyPrice && quote.DirtyPrice > high.DirtyPrice) {
			t.Fatalf("case %d violates yield monotonicity", i)
		}
		solved, err := engine.PriceTarget(quote.CleanPrice, false)
		if err != nil {
			t.Fatalf("case %d inverse failed: %v", i, err)
		}
		closeTo(t, *solved.Yield, rate, 1e-10)
		closeTo(t, solved.DirtyPrice/quote.DirtyPrice, 1, 1e-11)
	}
}

func TestVeryLongBondAndNonFiniteInputs(t *testing.T) {
	terms := regularTerms(100, 12, 0.01)
	engine := prepare(t, terms, terms.IssueDate, 100)
	quote := yieldQuote(t, engine, -0.2, true)
	if len(quote.CashFlows) != 1200 || quote.DirtyPrice <= 100 {
		t.Fatalf("unexpected long-bond result: %d flows, %.6g", len(quote.CashFlows), quote.DirtyPrice)
	}
	solved, err := engine.PriceTarget(quote.CleanPrice, false)
	if err != nil {
		t.Fatal(err)
	}
	closeTo(t, *solved.Yield, -0.2, 1e-12)
	for _, rate := range []float64{-12, -13, math.NaN(), math.Inf(1)} {
		if _, err := engine.PriceYield(rate, false); err == nil {
			t.Errorf("accepted invalid yield %v", rate)
		}
	}
	for _, target := range []float64{0, -10, math.Inf(-1), math.NaN()} {
		if _, err := engine.PriceTarget(target, false); err == nil {
			t.Errorf("accepted invalid price %v", target)
		}
	}
}
