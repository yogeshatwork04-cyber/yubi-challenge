package bond

import (
	"fmt"
	"math"
)

const (
	logBaseLimit   = 32.0
	priceTolerance = 5e-14
)

// PriceTarget solves for the nominal yield of a supplied clean price, then
// recomputes the quote from the returned yield so both representations agree.
func (p *Prepared) PriceTarget(cleanPrice float64, includeCashFlows bool) (Quote, error) {
	target := cleanPrice + p.accruedPer100
	if !finite(target) || target <= 0 {
		return Quote{}, fmt.Errorf("target clean price plus accrued must be finite and positive")
	}
	x, err := p.solveLogBase(target)
	if err != nil {
		return Quote{}, err
	}
	yield := p.frequency * math.Expm1(x)
	quote, err := p.PriceYield(yield, includeCashFlows)
	if err != nil {
		return Quote{}, err
	}
	if math.Abs(quote.DirtyPrice/target-1) > 1e-11 {
		return Quote{}, fmt.Errorf("target is beyond the resolution of a representable yield")
	}
	return quote, nil
}

func (p *Prepared) solveLogBase(target float64) (float64, error) {
	low, high := 0.0, 0.0
	pv, _ := p.yieldValue(0)
	if math.Abs(pv/target-1) <= priceTolerance {
		return 0, nil
	}
	direction := 1.0
	if pv < target {
		direction = -1
	}
	for step := 0.0625; ; step *= 2 {
		end := direction * min(step, logBaseLimit)
		value, _ := p.yieldValue(end)
		if (direction > 0 && value <= target) || (direction < 0 && value >= target) {
			low, high = min(0, end), max(0, end)
			break
		}
		if math.Abs(end) == logBaseLimit {
			return 0, fmt.Errorf("target dirty price lies outside the supported yield bracket")
		}
	}

	x := (low + high) / 2
	for range 128 {
		value, slope := p.yieldValue(x)
		if math.Abs(value/target-1) <= priceTolerance {
			return x, nil
		}
		if value > target {
			low = x
		} else {
			high = x
		}
		next := (low + high) / 2
		if finite(value) && finite(slope) && slope < 0 {
			newton := x - (value-target)/slope
			if newton > low && newton < high {
				next = newton
			}
		}
		if next == x {
			break
		}
		x = next
	}
	return 0, fmt.Errorf("yield solver could not reach the price tolerance")
}

func (p *Prepared) yieldValue(logBase float64) (float64, float64) {
	var pv, weighted compensatedSum
	for _, flow := range p.flows {
		if flow.amountPer100 == 0 {
			continue
		}
		value := flow.amountPer100 * math.Exp(-logBase*flow.periodsToPay)
		if !finite(value) {
			return math.Inf(1), math.Inf(-1)
		}
		pv.add(value)
		weighted.add(value * flow.periodsToPay)
		if !finite(pv.sum) {
			return math.Inf(1), math.Inf(-1)
		}
	}
	return pv.sum, -weighted.sum
}
