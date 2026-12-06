package bond

import (
	"fmt"
	"math"
)

// ZeroPoint quotes a continuously compounded rate on an ACT/365F clock.
type ZeroPoint struct {
	Date Date    `json:"date"`
	Rate float64 `json:"rate"`
}

type discountNode struct {
	date Date
	logD float64
}

type discountCurve []discountNode

func makeCurve(settlement Date, points []ZeroPoint) (discountCurve, error) {
	if len(points) == 0 || len(points) > 4096 {
		return nil, fmt.Errorf("zero_curve requires 1–4096 dated points")
	}
	curve := make(discountCurve, 1, len(points)+1)
	curve[0] = discountNode{date: settlement}
	previous := settlement
	for i, point := range points {
		if !point.Date.valid() || point.Date <= previous {
			return nil, fmt.Errorf("zero_curve point %d must be later than settlement and preceding points", i+1)
		}
		if !finite(point.Rate) || math.Abs(point.Rate) > 10 {
			return nil, fmt.Errorf("zero_curve point %d needs a finite rate between -10 and 10", i+1)
		}
		curve = append(curve, discountNode{
			date: point.Date, logD: -point.Rate * (float64(point.Date-settlement) / 365),
		})
		previous = point.Date
	}
	return curve, nil
}

func (c discountCurve) logDiscount(date Date, next *int) float64 {
	// An ordered stream of payments visits each discount segment at most once.
	for c[*next].date < date {
		(*next)++
	}
	left, right := c[*next-1], c[*next]
	fraction := float64(date-left.date) / float64(right.date-left.date)
	return left.logD + fraction*(right.logD-left.logD)
}
