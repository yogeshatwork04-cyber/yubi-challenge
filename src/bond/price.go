package bond

import (
	"fmt"
	"math"
)

type CashFlow struct {
	AccrualStart    Date    `json:"accrual_start"`
	ContractualDate Date    `json:"contractual_date"`
	PaymentDate     Date    `json:"payment_date"`
	ExCouponDate    Date    `json:"ex_coupon_date,omitempty"`
	CouponRate      float64 `json:"coupon_rate"`
	YearFraction    float64 `json:"year_fraction"`
	CouponAmount    float64 `json:"coupon_amount"`
	PrincipalAmount float64 `json:"principal_amount"`
	PrincipalPPB    int     `json:"principal_ppb"`
	CouponIncluded  bool    `json:"coupon_included"`
	DiscountFactor  float64 `json:"discount_factor"`
	PresentValue    float64 `json:"present_value"`
}

type Risk struct {
	Basis           string   `json:"basis"`
	DurationYears   float64  `json:"duration_years"`
	ConvexityYears2 float64  `json:"convexity_years_squared"`
	DV01Per100      float64  `json:"dv01_per_100"`
	MacaulayYears   *float64 `json:"macaulay_years,omitempty"`
}

type Quote struct {
	SettlementDate  Date       `json:"settlement_date"`
	OutstandingFace float64    `json:"outstanding_face"`
	CleanPrice      float64    `json:"clean_price"`
	DirtyPrice      float64    `json:"dirty_price"`
	AccruedPer100   float64    `json:"accrued_per_100"`
	SettlementValue float64    `json:"settlement_value"`
	Yield           *float64   `json:"yield,omitempty"`
	Risk            Risk       `json:"risk"`
	CashFlows       []CashFlow `json:"cash_flows,omitempty"`
}

type eligibleFlow struct {
	period         couponPeriod
	amountPer100   float64
	periodsToPay   float64
	yearsToPay     float64
	couponIncluded bool
}

// Prepared holds cash entitlements, times and accrued interest for one settlement.
// It is immutable and may be priced concurrently at different market rates.
type Prepared struct {
	flows                     []eligibleFlow
	settlement                Date
	frequency                 float64
	originalFace, outstanding float64
	accruedPer100             float64
}

func Prepare(terms Terms, calendar Calendar, settlement Date, face float64) (*Prepared, error) {
	if !settlement.valid() || settlement < terms.IssueDate {
		return nil, fmt.Errorf("settlement_date must be valid and on or after issue")
	}
	if !finite(face) || face < 1e-9 || face > 1e15 {
		return nil, fmt.Errorf("face_value must be between 1e-9 and 1e15")
	}
	schedule, err := compileSchedule(terms, calendar)
	if err != nil {
		return nil, err
	}
	periods := schedule.periods
	first := 0
	for first < len(periods) && periods[first].payment <= settlement {
		first++
	}
	if first == len(periods) {
		return nil, fmt.Errorf("settlement must precede final payment")
	}
	remaining := periods[first:]
	outstandingFraction := float64(remaining[0].balancePPB) / principalScale
	priceScale := 100 / outstandingFraction
	prepared := &Prepared{
		settlement: settlement, frequency: float64(terms.PaymentsPerYear),
		originalFace: face, outstanding: face * outstandingFraction,
		flows: make([]eligibleFlow, 0, len(remaining)),
	}

	var accrued compensatedSum
	settlementPosition := schedule.grid.position(settlement)
	for _, period := range remaining {
		accrualEnd := min(settlement, period.end)
		if accrualEnd > period.start {
			earned := terms.DayCount.fraction(period.start, accrualEnd, schedule.grid)
			accrued.add(float64(period.balancePPB) / principalScale * period.couponRate * earned)
		}
		included := period.exDate == 0 || settlement < period.exDate
		amount := period.principal
		if included {
			amount += period.coupon
		} else {
			accrued.add(-period.coupon)
		}
		prepared.flows = append(prepared.flows, eligibleFlow{
			period: period, amountPer100: amount * priceScale, couponIncluded: included,
			periodsToPay: settlementPosition.periodsUntil(schedule.grid.position(period.payment)),
			yearsToPay:   float64(period.payment-settlement) / 365,
		})
	}
	prepared.accruedPer100 = accrued.sum * priceScale
	return prepared, nil
}

func (p *Prepared) PriceYield(yield float64, includeCashFlows bool) (Quote, error) {
	if !finite(yield) || yield <= -p.frequency {
		return Quote{}, fmt.Errorf("yield must be finite and strictly above -payments_per_year")
	}
	base := 1 + yield/p.frequency
	return p.quote(math.Log1p(yield/p.frequency), base, &yield, nil, includeCashFlows)
}

func (p *Prepared) PriceCurve(points []ZeroPoint, includeCashFlows bool) (Quote, error) {
	curve, err := makeCurve(p.settlement, points)
	if err != nil {
		return Quote{}, err
	}
	lastPayment := p.flows[len(p.flows)-1].period.payment
	if curve[len(curve)-1].date < lastPayment {
		return Quote{}, fmt.Errorf("zero_curve must cover final payment on %s", lastPayment)
	}
	return p.quote(0, 1, nil, curve, includeCashFlows)
}

// compensatedSum preserves small positive cash flows alongside large redemptions.
type compensatedSum struct {
	sum, correction float64
}

func (s *compensatedSum) add(amount float64) {
	corrected := amount - s.correction
	total := s.sum + corrected
	s.correction = (total - s.sum) - corrected
	s.sum = total
}

func (p *Prepared) quote(logBase, base float64, yield *float64, curve discountCurve, details bool) (Quote, error) {
	var pv, first, second compensatedSum
	var flows []CashFlow
	if details {
		flows = make([]CashFlow, 0, len(p.flows))
	}
	curveIndex := 1
	for _, flow := range p.flows {
		period := flow.period
		time := flow.periodsToPay / p.frequency
		logDiscount := -logBase * flow.periodsToPay
		if curve != nil {
			time = flow.yearsToPay
			logDiscount = curve.logDiscount(period.payment, &curveIndex)
		}
		discount := math.Exp(logDiscount)
		// An omitted zero cash flow cannot make an otherwise valid price overflow.
		if flow.amountPer100 == 0 && !details {
			continue
		}
		value := flow.amountPer100 * discount
		if !finite(value) {
			return Quote{}, fmt.Errorf("cash flow value exceeds floating-point range")
		}
		pv.add(value)
		first.add(value * time)
		second.add(value * time * time)
		if details {
			flows = append(flows, CashFlow{
				AccrualStart: period.start, ContractualDate: period.end, PaymentDate: period.payment,
				ExCouponDate: period.exDate, CouponRate: period.couponRate, YearFraction: period.yearFraction,
				CouponAmount: period.coupon * p.originalFace, PrincipalAmount: period.principal * p.originalFace,
				PrincipalPPB: period.principalPPB, CouponIncluded: flow.couponIncluded, DiscountFactor: discount,
				PresentValue: value * (p.outstanding / 100),
			})
		}
	}
	dirty := pv.sum
	if dirty <= 0 || !finite(dirty) || !finite(first.sum) || !finite(second.sum) {
		return Quote{}, fmt.Errorf("present value or risk outside floating-point range")
	}
	settlementValue := dirty * (p.outstanding / 100)
	macaulay := first.sum / dirty
	duration, convexity := macaulay, second.sum/dirty
	risk := Risk{Basis: "parallel_continuous_zero_curve"}
	if yield != nil {
		risk.Basis = "nominal_periodic_yield"
		risk.MacaulayYears = &macaulay
		duration = macaulay / base
		convexity = (convexity + macaulay/p.frequency) / base / base
	}
	risk.DurationYears, risk.ConvexityYears2 = duration, convexity
	risk.DV01Per100 = (dirty * 1e-4) * duration
	if !finite(settlementValue) || !finite(convexity) || !finite(risk.DV01Per100) {
		return Quote{}, fmt.Errorf("settlement value or risk outside floating-point range")
	}
	return Quote{
		SettlementDate: p.settlement, OutstandingFace: p.outstanding,
		CleanPrice: dirty - p.accruedPer100, DirtyPrice: dirty, AccruedPer100: p.accruedPer100,
		SettlementValue: settlementValue, Yield: yield, Risk: risk, CashFlows: flows,
	}, nil
}
