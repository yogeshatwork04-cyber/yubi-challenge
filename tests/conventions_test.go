package tests

import (
	"math"
	"testing"

	"yubi-challenge/src/bond"
)

func date(text string) bond.Date {
	d, err := bond.ParseDate(text)
	if err != nil {
		panic(err)
	}
	return d
}

func pointer[T any](value T) *T { return &value }

func closeTo(t *testing.T, got, want, tolerance float64) {
	t.Helper()
	if math.IsNaN(got) || math.Abs(got-want) > tolerance {
		t.Errorf("got %.17g, want %.17g (absolute tolerance %g)", got, want, tolerance)
	}
}

func prepare(t *testing.T, terms bond.Terms, settlement bond.Date, face float64, holidays ...bond.Date) *bond.Prepared {
	t.Helper()
	calendar, err := bond.NewCalendar(holidays)
	if err != nil {
		t.Fatal(err)
	}
	prepared, err := bond.Prepare(terms, calendar, settlement, face)
	if err != nil {
		t.Fatal(err)
	}
	return prepared
}

func yieldQuote(t *testing.T, prepared *bond.Prepared, rate float64, cashFlows bool) bond.Quote {
	t.Helper()
	quote, err := prepared.PriceYield(rate, cashFlows)
	if err != nil {
		t.Fatal(err)
	}
	return quote
}

func TestParseDate(t *testing.T) {
	for _, accepted := range []string{"0001-01-01", "1970-01-01", "2000-02-29", "9999-12-31"} {
		if date(accepted).String() != accepted {
			t.Fatalf("date failed round-trip: %s", accepted)
		}
	}
	for _, invalid := range []string{"0000-01-01", "1900-02-29", "2024-2-29", "2025-02-29", "2024-02-29Z"} {
		if _, err := bond.ParseDate(invalid); err == nil {
			t.Errorf("accepted %q", invalid)
		}
	}
}

func TestCalendarConventionsAndSettlement(t *testing.T) {
	calendar, err := bond.NewCalendar([]bond.Date{date("2024-09-02")})
	if err != nil {
		t.Fatal(err)
	}
	for _, check := range []struct {
		convention  bond.BusinessDayConvention
		input, want string
	}{
		{bond.Unadjusted, "2024-08-31", "2024-08-31"},
		{bond.Following, "2024-08-31", "2024-09-03"},
		{bond.ModifiedFollowing, "2024-08-31", "2024-08-30"},
		{bond.Preceding, "2024-09-01", "2024-08-30"},
		{bond.ModifiedPreceding, "2024-09-01", "2024-09-03"},
	} {
		got, err := calendar.Adjust(date(check.input), check.convention)
		if err != nil || got != date(check.want) {
			t.Errorf("%s(%s) = %s, %v. want %s", check.convention, check.input, got, err, check.want)
		}
	}
	got, err := calendar.Shift(date("2024-08-29"), 2)
	if err != nil || got != date("2024-09-03") {
		t.Fatalf("T+2 = %s, %v", got, err)
	}
}

func TestModifiedFollowingAcrossCalendarYear(t *testing.T) {
	closed, next := date("2025-03-01"), date("2026-03-02")
	holidays := make([]bond.Date, 0, 366)
	for day := closed; day < next; day++ {
		holidays = append(holidays, day)
	}
	calendar, err := bond.NewCalendar(holidays)
	if err != nil {
		t.Fatal(err)
	}
	got, err := calendar.Adjust(closed, bond.ModifiedFollowing)
	if err != nil || got != date("2025-02-28") {
		t.Fatalf("modified following crossed the original calendar month: %s, %v", got, err)
	}
}

func TestCouponDayCountConventions(t *testing.T) {
	for _, check := range []struct {
		name       string
		count      bond.DayCount
		start, end string
		endOfMonth bool
		want       float64
	}{
		{"fixed365 leap", bond.Actual365Fixed, "2024-02-28", "2024-03-01", false, 2.0 / 365},
		{"fixed360 leap", bond.Actual360, "2024-02-28", "2024-03-01", false, 2.0 / 360},
		{"ISDA year boundary", bond.ActualISDA, "2023-12-31", "2024-01-02", false, 1.0/365 + 1.0/366},
		{"ICMA leap reference", bond.ActualICMA, "2024-02-28", "2024-03-01", false, 2.0 / 366},
		{"30E/360 February stays actual", bond.ThirtyEuropean, "2024-02-29", "2024-08-31", true, 181.0 / 360},
		{"30U/360 February roll enabled", bond.ThirtyUS, "2024-02-29", "2024-08-31", true, 180.0 / 360},
		{"30U/360 February roll disabled", bond.ThirtyUS, "2024-02-29", "2024-08-31", false, 182.0 / 360},
	} {
		t.Run(check.name, func(t *testing.T) {
			terms := bond.Terms{IssueDate: date(check.start), MaturityDate: date(check.end),
				PaymentsPerYear: 1, CouponRate: 0.06, DayCount: check.count, EndOfMonth: check.endOfMonth}
			quote := yieldQuote(t, prepare(t, terms, terms.IssueDate, 100), 0, true)
			closeTo(t, quote.CashFlows[0].YearFraction, check.want, 2e-16)
			closeTo(t, quote.CashFlows[0].CouponAmount, 6*check.want, 2e-14)
		})
	}
}

func TestLongFirstAndShortLastICMA(t *testing.T) {
	terms := bond.Terms{IssueDate: date("2024-10-15"), MaturityDate: date("2026-10-15"),
		PaymentsPerYear: 2, CouponRate: 0.08, DayCount: bond.ActualICMA, EndOfMonth: true,
		FirstCouponDate: date("2025-06-30"), PenultimateCouponDate: date("2026-06-30")}
	quote := yieldQuote(t, prepare(t, terms, terms.IssueDate, 1000), 0.035, true)
	if len(quote.CashFlows) != 4 {
		t.Fatalf("want four cash flows, got %d", len(quote.CashFlows))
	}
	closeTo(t, quote.CashFlows[0].YearFraction, (77.0/184+1)/2, 1e-15)
	closeTo(t, quote.CashFlows[3].YearFraction, 107.0/184/2, 1e-15)
	// Independent Decimal valuation, with coupon-period exponents
	// 1+77/184, 2+77/184, 3+77/184 and 4 at 3.5% nominal.
	closeTo(t, quote.DirtyPrice, 108.60729927086591605, 8e-13)
}

func TestExplicitRollDayDoesNotDriftFromShortMonth(t *testing.T) {
	terms := bond.Terms{IssueDate: date("2025-08-30"), MaturityDate: date("2026-02-28"),
		PaymentsPerYear: 12, CouponRate: 0.06, DayCount: bond.ActualICMA, RollDay: 30}
	quote := yieldQuote(t, prepare(t, terms, terms.IssueDate, 100), 0, true)
	want := []string{"2025-09-30", "2025-10-30", "2025-11-30", "2025-12-30", "2026-01-30", "2026-02-28"}
	if len(quote.CashFlows) != len(want) {
		t.Fatalf("got %d coupons, want %d", len(quote.CashFlows), len(want))
	}
	for i, flow := range quote.CashFlows {
		if flow.ContractualDate != date(want[i]) {
			t.Errorf("coupon %d = %s, want %s", i, flow.ContractualDate, want[i])
		}
	}
}

func TestFollowingPaymentLagAndSettlementCutoff(t *testing.T) {
	terms := bond.Terms{IssueDate: date("2024-02-29"), MaturityDate: date("2025-02-28"),
		PaymentsPerYear: 2, CouponRate: 0.08, DayCount: bond.ActualICMA, EndOfMonth: true,
		BusinessDayConvention: bond.Following}
	holiday := date("2024-09-02")
	unpaid := yieldQuote(t, prepare(t, terms, date("2024-08-31"), 100, holiday), 0, true)
	if unpaid.CashFlows[0].PaymentDate != date("2024-09-03") {
		t.Error("holiday did not delay cash")
	}
	closeTo(t, unpaid.AccruedPer100, 4, 1e-14)
	closeTo(t, unpaid.DirtyPrice, 108, 1e-14)
	paid := yieldQuote(t, prepare(t, terms, date("2024-09-03"), 100, holiday), 0, true)
	closeTo(t, paid.DirtyPrice, 104, 1e-14)
	closeTo(t, paid.AccruedPer100, 4*3.0/181, 1e-14)
}

func TestExCouponDetachesInterestButNotPrincipal(t *testing.T) {
	terms := bond.Terms{IssueDate: date("2024-06-30"), MaturityDate: date("2025-06-30"),
		PaymentsPerYear: 2, CouponRate: 0.08, DayCount: bond.ActualICMA, EndOfMonth: true,
		ExCouponBusinessDays: 2}
	cum := yieldQuote(t, prepare(t, terms, date("2025-06-25"), 100), 0, true)
	ex := yieldQuote(t, prepare(t, terms, date("2025-06-26"), 100), 0, true)
	closeTo(t, cum.DirtyPrice-ex.DirtyPrice, 4, 1e-14)
	closeTo(t, ex.AccruedPer100, -4*4.0/181, 1e-14)
	closeTo(t, ex.CashFlows[0].PrincipalAmount, 100, 1e-14)
	closeTo(t, ex.CashFlows[0].PresentValue, 100, 1e-14)
	if ex.CashFlows[0].CouponIncluded || !cum.CashFlows[0].CouponIncluded {
		t.Error("wrong coupon entitlement at the ex date")
	}
	if _, err := bond.Prepare(terms, bond.Calendar{}, terms.MaturityDate, 100); err == nil {
		t.Error("accepted settlement on final payment")
	}
}

func TestAmortizationConservationAndRateStep(t *testing.T) {
	terms := bond.Terms{IssueDate: date("2026-06-30"), MaturityDate: date("2027-06-30"),
		PaymentsPerYear: 2, CouponRate: 0.04, DayCount: bond.ActualICMA, EndOfMonth: true,
		RateSteps:     []bond.RateStep{{EffectiveDate: date("2026-12-31"), CouponRate: 0.06}},
		Amortizations: []bond.Amortization{{CouponDate: date("2026-12-31"), PrincipalPPB: 200_000_000}}}
	start := yieldQuote(t, prepare(t, terms, terms.IssueDate, 1_000_000), 0, true)
	one, two := start.CashFlows[0], start.CashFlows[1]
	if one.PrincipalPPB != 200_000_000 || one.PrincipalPPB+two.PrincipalPPB != 1_000_000_000 {
		t.Fatalf("principal parts did not conserve original face: %d + %d", one.PrincipalPPB, two.PrincipalPPB)
	}
	closeTo(t, one.PrincipalAmount+two.PrincipalAmount, 1_000_000, 1e-10)
	closeTo(t, one.CouponAmount, 20_000, 1e-10)
	closeTo(t, two.CouponAmount, 24_000, 1e-10)
	after := yieldQuote(t, prepare(t, terms, date("2026-12-31"), 1_000_000), 0.06, true)
	closeTo(t, after.OutstandingFace, 800_000, 1e-10)
	closeTo(t, after.CleanPrice, 100, 1e-13)
	closeTo(t, after.SettlementValue, 800_000, 5e-10)
}

func TestInvalidTermsFailEarly(t *testing.T) {
	valid := bond.Terms{IssueDate: date("2026-06-30"), MaturityDate: date("2027-06-30"),
		PaymentsPerYear: 2, CouponRate: 0.04, DayCount: bond.ActualICMA, EndOfMonth: true}
	for name, change := range map[string]func(*bond.Terms){
		"inverted dates":                  func(terms *bond.Terms) { terms.MaturityDate = terms.IssueDate },
		"unsupported frequency":           func(terms *bond.Terms) { terms.PaymentsPerYear = 5 },
		"conflicting roll rules":          func(terms *bond.Terms) { terms.RollDay = 30 },
		"first not on grid":               func(terms *bond.Terms) { terms.FirstCouponDate = date("2026-12-30") },
		"invalid rate":                    func(terms *bond.Terms) { terms.CouponRate = math.NaN() },
		"unsupported day count":           func(terms *bond.Terms) { terms.DayCount = "" },
		"unsupported calendar convention": func(terms *bond.Terms) { terms.BusinessDayConvention = "NEAREST" },
		"amortization exhausts face": func(terms *bond.Terms) {
			terms.Amortizations = []bond.Amortization{{CouponDate: date("2026-12-31"), PrincipalPPB: 1_000_000_000}}
		},
		"step off grid": func(terms *bond.Terms) {
			terms.RateSteps = []bond.RateStep{{EffectiveDate: date("2026-12-30"), CouponRate: 0.06}}
		},
	} {
		t.Run(name, func(t *testing.T) {
			terms := valid
			change(&terms)
			if _, err := bond.Prepare(terms, bond.Calendar{}, valid.IssueDate, 100); err == nil {
				t.Fatal("accepted invalid terms")
			}
		})
	}
}
