package bond

import (
	"fmt"
	"sync"
)

const (
	MaxBatchRequests  = 10_000
	MaxDetailRequests = 100
	MaxWorkers        = 64
)

type Request struct {
	ID                        string      `json:"id"`
	Terms                     Terms       `json:"terms"`
	FaceValue                 float64     `json:"face_value"`
	SettlementDate            Date        `json:"settlement_date,omitempty"`
	TradeDate                 Date        `json:"trade_date,omitempty"`
	SettlementLagBusinessDays *int        `json:"settlement_lag_business_days,omitempty"`
	Yield                     *float64    `json:"yield,omitempty"`
	ZeroCurve                 []ZeroPoint `json:"zero_curve,omitempty"`
	TargetCleanPrice          *float64    `json:"target_clean_price,omitempty"`
	Demand                    *DemandSpec `json:"demand,omitempty"`
}

type Batch struct {
	Holidays []Date    `json:"holidays,omitempty"`
	Requests []Request `json:"requests"`
}

type Result struct {
	ID     string          `json:"id"`
	Quote  Quote           `json:"quote"`
	Demand *DemandEstimate `json:"demand,omitempty"`
}

func (r Request) settlement(calendar Calendar) (Date, error) {
	if r.SettlementDate != 0 {
		if r.TradeDate != 0 || r.SettlementLagBusinessDays != nil {
			return 0, fmt.Errorf("choose settlement_date or trade_date with settlement lag")
		}
		return r.SettlementDate, nil
	}
	if !calendar.IsBusinessDay(r.TradeDate) {
		return 0, fmt.Errorf("trade_date must be a business day when settlement_date is omitted")
	}
	if r.SettlementLagBusinessDays == nil || *r.SettlementLagBusinessDays < 0 || *r.SettlementLagBusinessDays > 30 {
		return 0, fmt.Errorf("settlement_lag_business_days must be supplied and between 0 and 30")
	}
	return calendar.Shift(r.TradeDate, *r.SettlementLagBusinessDays)
}

// Evaluate prices one request against the given calendar.
func Evaluate(request Request, calendar Calendar, cashFlows bool) (Result, error) {
	modes := 0
	if request.Yield != nil {
		modes++
	}
	if request.ZeroCurve != nil {
		modes++
	}
	if request.TargetCleanPrice != nil {
		modes++
	}
	if modes != 1 {
		return Result{}, fmt.Errorf("supply exactly one of yield, zero_curve and target_clean_price")
	}
	settlement, err := request.settlement(calendar)
	if err != nil {
		return Result{}, err
	}
	prepared, err := Prepare(request.Terms, calendar, settlement, request.FaceValue)
	if err != nil {
		return Result{}, err
	}
	var quote Quote
	switch {
	case request.Yield != nil:
		quote, err = prepared.PriceYield(*request.Yield, cashFlows)
	case request.ZeroCurve != nil:
		quote, err = prepared.PriceCurve(request.ZeroCurve, cashFlows)
	default:
		quote, err = prepared.PriceTarget(*request.TargetCleanPrice, cashFlows)
	}
	if err != nil {
		return Result{}, err
	}
	result := Result{ID: request.ID, Quote: quote}
	if request.Demand != nil {
		estimate, err := EstimateDemand(quote.CleanPrice, *request.Demand)
		if err != nil {
			return Result{}, fmt.Errorf("demand: %w", err)
		}
		result.Demand = &estimate
	}
	return result, nil
}

// EvaluateBatch uses independent worker slots and preserves request order.
// If quotes fail, it returns the first failing request in input order.
func EvaluateBatch(batch Batch, workers int, cashFlows bool) ([]Result, error) {
	count := len(batch.Requests)
	if workers < 1 || workers > MaxWorkers {
		return nil, fmt.Errorf("worker count must be between 1 and %d", MaxWorkers)
	}
	if count == 0 || count > MaxBatchRequests || (cashFlows && count > MaxDetailRequests) {
		return nil, fmt.Errorf("provide 1–%d requests, or at most %d with cash flows", MaxBatchRequests, MaxDetailRequests)
	}
	ids := make(map[string]struct{}, count)
	for index, request := range batch.Requests {
		if !validID(request.ID) {
			return nil, fmt.Errorf("request %d: id needs 1–80 letters, digits, dots, underscores or hyphens", index+1)
		}
		if _, exists := ids[request.ID]; exists {
			return nil, fmt.Errorf("request %d: duplicate id %q", index+1, request.ID)
		}
		ids[request.ID] = struct{}{}
	}
	calendar, err := NewCalendar(batch.Holidays)
	if err != nil {
		return nil, err
	}
	results := make([]Result, count)
	errors := make([]error, count)
	evaluate := func(i int) {
		results[i], errors[i] = Evaluate(batch.Requests[i], calendar, cashFlows)
	}
	workers = min(workers, count)
	if workers == 1 {
		for i := range batch.Requests {
			evaluate(i)
		}
	} else {
		jobs := make(chan int, workers)
		var group sync.WaitGroup
		for range workers {
			group.Go(func() {
				for index := range jobs {
					evaluate(index)
				}
			})
		}
		for i := range batch.Requests {
			jobs <- i
		}
		close(jobs)
		group.Wait()
	}
	for index, err := range errors {
		if err != nil {
			return nil, fmt.Errorf("request %d (%s): %w", index+1, batch.Requests[index].ID, err)
		}
	}
	return results, nil
}

func validID(id string) bool {
	if len(id) == 0 || len(id) > 80 {
		return false
	}
	for i := range len(id) {
		c := id[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') && c != '.' && c != '_' && c != '-' {
			return false
		}
	}
	return true
}
