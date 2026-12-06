package bond

import (
	"fmt"
	"slices"
	"time"
)

const (
	principalScale = 1_000_000_000
	maxTermDays    = 36_600
)

// Terms describes a fixed-rate bond. Rate steps apply at accrual starts.
// Amortizations pay fractions of original face before the final redemption.
type Terms struct {
	IssueDate             Date                  `json:"issue_date"`
	MaturityDate          Date                  `json:"maturity_date"`
	CouponRate            float64               `json:"coupon_rate"`
	PaymentsPerYear       int                   `json:"payments_per_year"`
	DayCount              DayCount              `json:"day_count"`
	BusinessDayConvention BusinessDayConvention `json:"business_day_convention,omitempty"`
	EndOfMonth            bool                  `json:"end_of_month,omitempty"`
	RollDay               int                   `json:"roll_day,omitempty"`
	FirstCouponDate       Date                  `json:"first_coupon_date,omitempty"`
	PenultimateCouponDate Date                  `json:"penultimate_coupon_date,omitempty"`
	ExCouponBusinessDays  int                   `json:"ex_coupon_business_days,omitempty"`
	RateSteps             []RateStep            `json:"rate_steps,omitempty"`
	Amortizations         []Amortization        `json:"amortizations,omitempty"`
}

type RateStep struct {
	EffectiveDate Date    `json:"effective_date"`
	CouponRate    float64 `json:"coupon_rate"`
}

type Amortization struct {
	CouponDate   Date `json:"coupon_date"`
	PrincipalPPB int  `json:"principal_ppb"`
}

type couponGrid struct {
	dates      []Date
	frequency  int
	endOfMonth bool
}

func makeCouponGrid(terms Terms, anchor, lastCoveredDate Date) (couponGrid, error) {
	anchorYear, anchorMonth, anchorDay := anchor.time().Date()
	rollDay := anchorDay
	if terms.RollDay != 0 {
		rollDay = terms.RollDay
	}
	months := 12 / terms.PaymentsPerYear
	at := func(index int) Date {
		// Normalize the month before choosing its day to avoid February drift.
		date := time.Date(anchorYear, anchorMonth+time.Month(index*months), 1, 0, 0, 0, 0, time.UTC)
		year, month, _ := date.Date()
		last := monthEnd(year, month)
		day := min(rollDay, last)
		if terms.EndOfMonth {
			day = last
		}
		return civilDate(year, month, day)
	}
	if at(0) != anchor {
		return couponGrid{}, fmt.Errorf("coupon anchor %s does not match roll convention", anchor)
	}
	monthOffset := func(date Date) int {
		year, month, _ := date.time().Date()
		return 12*(year-anchorYear) + int(month-anchorMonth)
	}
	first := monthOffset(terms.IssueDate) / months
	if at(first) > terms.IssueDate {
		first--
	}
	last := monthOffset(lastCoveredDate) / months
	if at(last) < lastCoveredDate {
		last++
	}
	grid := couponGrid{
		dates:      make([]Date, last-first+1),
		frequency:  terms.PaymentsPerYear,
		endOfMonth: terms.EndOfMonth,
	}
	for i := range grid.dates {
		grid.dates[i] = at(first + i)
	}
	return grid, nil
}

type gridPosition struct {
	index    int
	fraction float64
}

func (g couponGrid) position(date Date) gridPosition {
	upper, exact := slices.BinarySearch(g.dates, date)
	if exact {
		return gridPosition{index: upper}
	}
	lower := upper - 1
	return gridPosition{index: lower, fraction: float64(date-g.dates[lower]) / float64(g.dates[upper]-g.dates[lower])}
}

func (p gridPosition) periodsUntil(other gridPosition) float64 {
	return float64(other.index-p.index) + (other.fraction - p.fraction)
}

func (g couponGrid) periods(start, end Date) float64 {
	return g.position(start).periodsUntil(g.position(end))
}

type couponPeriod struct {
	start, end, payment, exDate Date
	couponRate, yearFraction    float64
	coupon, principal           float64 // Amounts per unit of original face.
	principalPPB                int
	balancePPB                  int
}

type schedule struct {
	grid    couponGrid
	periods []couponPeriod
}

func validCoupon(rate float64) bool {
	return finite(rate) && rate >= 0 && rate <= 1
}

func compileSchedule(terms Terms, calendar Calendar) (schedule, error) {
	if !terms.IssueDate.valid() || !terms.MaturityDate.valid() ||
		terms.MaturityDate <= terms.IssueDate || terms.MaturityDate-terms.IssueDate > maxTermDays {
		return schedule{}, fmt.Errorf("issue and maturity must be valid, ordered and within %d days", maxTermDays)
	}
	frequency := terms.PaymentsPerYear
	if frequency <= 0 || 12%frequency != 0 {
		return schedule{}, fmt.Errorf("payments_per_year must be one of 1, 2, 3, 4, 6, 12")
	}
	if !terms.DayCount.supported() {
		return schedule{}, fmt.Errorf("unknown day_count %q", terms.DayCount)
	}
	if !validCoupon(terms.CouponRate) {
		return schedule{}, fmt.Errorf("coupon_rate must be between 0 and 1")
	}
	if terms.RollDay < 0 || terms.RollDay > 31 || (terms.EndOfMonth && terms.RollDay != 0) {
		return schedule{}, fmt.Errorf("roll_day must be 1–31 and cannot be combined with end_of_month")
	}
	if terms.ExCouponBusinessDays < 0 || terms.ExCouponBusinessDays > 30 {
		return schedule{}, fmt.Errorf("ex_coupon_business_days must be between 0 and 30")
	}
	anchor := terms.MaturityDate
	if terms.PenultimateCouponDate != 0 {
		anchor = terms.PenultimateCouponDate
		if anchor <= terms.IssueDate || anchor >= terms.MaturityDate {
			return schedule{}, fmt.Errorf("penultimate_coupon_date must be between issue and maturity")
		}
	}
	first := terms.FirstCouponDate
	if first != 0 && (first <= terms.IssueDate || first > anchor) {
		return schedule{}, fmt.Errorf("first_coupon_date must be after issue and on or before the anchor")
	}
	finalPayment, err := calendar.Adjust(terms.MaturityDate, terms.BusinessDayConvention)
	if err != nil {
		return schedule{}, fmt.Errorf("payment on %s: %w", terms.MaturityDate, err)
	}
	grid, err := makeCouponGrid(terms, anchor, max(terms.MaturityDate, finalPayment))
	if err != nil {
		return schedule{}, err
	}
	ends := make([]Date, 0, len(grid.dates))
	for _, date := range grid.dates {
		if date > terms.IssueDate && date >= first && date <= anchor {
			ends = append(ends, date)
		}
	}
	if first != 0 && ends[0] != first {
		return schedule{}, fmt.Errorf("first_coupon_date must be on the regular coupon grid")
	}
	if anchor != terms.MaturityDate {
		ends = append(ends, terms.MaturityDate)
	}
	steps, payments, err := indexTerms(terms, ends)
	if err != nil {
		return schedule{}, err
	}

	periods := make([]couponPeriod, 0, len(ends))
	start, previousPayment := terms.IssueDate, terms.IssueDate
	rate, balance := terms.CouponRate, principalScale
	for _, end := range ends {
		if step, ok := steps[start]; ok {
			rate = step
		}
		principal := payments[end]
		if end == terms.MaturityDate {
			principal = balance
		}
		fraction := terms.DayCount.fraction(start, end, grid)
		payment := finalPayment
		if end != terms.MaturityDate {
			payment, err = calendar.Adjust(end, terms.BusinessDayConvention)
			if err != nil {
				return schedule{}, fmt.Errorf("payment on %s: %w", end, err)
			}
		}
		if payment <= terms.IssueDate || payment < previousPayment {
			return schedule{}, fmt.Errorf("adjusted payment dates must follow issue and be nondecreasing")
		}
		var exDate Date
		if terms.ExCouponBusinessDays > 0 && rate > 0 && fraction > 0 {
			exDate, err = calendar.Shift(payment, -terms.ExCouponBusinessDays)
			if err != nil {
				return schedule{}, fmt.Errorf("ex-coupon date for %s: %w", payment, err)
			}
		}
		periods = append(periods, couponPeriod{
			start: start, end: end, payment: payment, exDate: exDate, couponRate: rate,
			yearFraction: fraction, coupon: float64(balance) / principalScale * rate * fraction,
			principal: float64(principal) / principalScale, principalPPB: principal, balancePPB: balance,
		})
		balance -= principal
		start, previousPayment = end, payment
	}
	return schedule{grid: grid, periods: periods}, nil
}

func indexTerms(terms Terms, ends []Date) (map[Date]float64, map[Date]int, error) {
	// The coupon ends before maturity are both amortization dates and rate-step boundaries.
	boundaries := ends[:len(ends)-1]
	steps := make(map[Date]float64, len(terms.RateSteps))
	for _, step := range terms.RateSteps {
		if _, ok := slices.BinarySearch(boundaries, step.EffectiveDate); !ok || !validCoupon(step.CouponRate) {
			return nil, nil, fmt.Errorf("rate step must use a coupon boundary and a rate between 0 and 1")
		}
		if _, exists := steps[step.EffectiveDate]; exists {
			return nil, nil, fmt.Errorf("duplicate rate step on %s", step.EffectiveDate)
		}
		steps[step.EffectiveDate] = step.CouponRate
	}
	payments := make(map[Date]int, len(terms.Amortizations))
	total := 0
	for _, payment := range terms.Amortizations {
		if _, ok := slices.BinarySearch(boundaries, payment.CouponDate); !ok ||
			payment.PrincipalPPB <= 0 || payment.PrincipalPPB >= principalScale-total {
			return nil, nil, fmt.Errorf("amortizations must be on coupon boundaries and leave principal at maturity")
		}
		if _, exists := payments[payment.CouponDate]; exists {
			return nil, nil, fmt.Errorf("duplicate amortization on %s", payment.CouponDate)
		}
		payments[payment.CouponDate] = payment.PrincipalPPB
		total += payment.PrincipalPPB
	}
	return steps, payments, nil
}
