package bond

import (
	"fmt"
	"math"
)

type DemandObservation struct {
	Price    float64 `json:"price"`
	Quantity float64 `json:"quantity"`
}

type DemandSpec struct {
	ReferencePrice      float64             `json:"reference_price,omitempty"`
	ReferenceQuantity   float64             `json:"reference_quantity,omitempty"`
	Elasticity          *float64            `json:"elasticity,omitempty"`
	Observations        []DemandObservation `json:"observations,omitempty"`
	RelativePriceMoveBP []float64           `json:"relative_price_move_bp,omitempty"`
	TargetQuantity      *float64            `json:"target_quantity,omitempty"`
}

type DemandScenario struct {
	RelativePriceMoveBP float64 `json:"relative_price_move_bp"`
	CleanPrice          float64 `json:"clean_price"`
	Quantity            float64 `json:"quantity"`
}

type DemandEstimate struct {
	Source            string           `json:"source"`
	ReferencePrice    float64          `json:"reference_price"`
	ReferenceQuantity float64          `json:"reference_quantity"`
	PriceElasticity   float64          `json:"price_elasticity"`
	Quantity          float64          `json:"quantity_at_clean_price"`
	RSquared          *float64         `json:"log_space_r_squared,omitempty"`
	ObservationCount  int              `json:"observation_count,omitempty"`
	Scenarios         []DemandScenario `json:"scenarios,omitempty"`
	TargetCleanPrice  *float64         `json:"target_clean_price,omitempty"`
}

func positive(value float64) bool {
	return finite(value) && value > 0
}

func EstimateDemand(cleanPrice float64, spec DemandSpec) (DemandEstimate, error) {
	if !positive(cleanPrice) {
		return DemandEstimate{}, fmt.Errorf("demand requires a positive clean price")
	}
	if len(spec.RelativePriceMoveBP) > 64 {
		return DemandEstimate{}, fmt.Errorf("demand accepts at most 64 relative price moves")
	}
	estimate, err := calibrateDemand(spec)
	if err != nil {
		return DemandEstimate{}, err
	}
	logReference := math.Log(estimate.ReferencePrice)
	logQuantity := math.Log(estimate.ReferenceQuantity)
	quantity := func(price float64) (float64, error) {
		if !positive(price) {
			return 0, fmt.Errorf("demand price outside floating-point range")
		}
		if price == estimate.ReferencePrice || estimate.PriceElasticity == 0 {
			return estimate.ReferenceQuantity, nil
		}
		value := math.Exp(logQuantity + estimate.PriceElasticity*logPriceRatio(price, estimate.ReferencePrice))
		if !positive(value) {
			return 0, fmt.Errorf("demand price or quantity outside floating-point range")
		}
		return value, nil
	}
	estimate.Quantity, err = quantity(cleanPrice)
	if err != nil {
		return DemandEstimate{}, err
	}
	for _, move := range spec.RelativePriceMoveBP {
		if !finite(move) || move <= -10000 {
			return DemandEstimate{}, fmt.Errorf("relative price moves must be finite and above -10000 bp")
		}
		price := cleanPrice * (1 + move/10000)
		value, err := quantity(price)
		if err != nil {
			return DemandEstimate{}, err
		}
		estimate.Scenarios = append(estimate.Scenarios, DemandScenario{move, price, value})
	}
	if spec.TargetQuantity != nil {
		if !positive(*spec.TargetQuantity) || estimate.PriceElasticity == 0 {
			return DemandEstimate{}, fmt.Errorf("target quantity requires a positive quantity and nonzero elasticity")
		}
		price := math.Exp(logReference + (math.Log(*spec.TargetQuantity)-logQuantity)/estimate.PriceElasticity)
		if !positive(price) {
			return DemandEstimate{}, fmt.Errorf("target demand price outside floating-point range")
		}
		estimate.TargetCleanPrice = &price
	}
	return estimate, nil
}

func logPriceRatio(price, reference float64) float64 {
	relativeChange := (price - reference) / reference
	if math.Abs(relativeChange) < 0.5 {
		return math.Log1p(relativeChange)
	}
	return math.Log(price) - math.Log(reference)
}

func calibrateDemand(spec DemandSpec) (DemandEstimate, error) {
	if spec.Elasticity != nil {
		if len(spec.Observations) != 0 {
			return DemandEstimate{}, fmt.Errorf("choose either configured elasticity or demand observations")
		}
		if !positive(spec.ReferencePrice) || !positive(spec.ReferenceQuantity) ||
			!finite(*spec.Elasticity) || *spec.Elasticity < 0 {
			return DemandEstimate{}, fmt.Errorf("configured demand needs positive reference price and quantity and nonnegative elasticity")
		}
		return DemandEstimate{
			Source: "configured", ReferencePrice: spec.ReferencePrice,
			ReferenceQuantity: spec.ReferenceQuantity, PriceElasticity: -*spec.Elasticity,
		}, nil
	}
	if len(spec.Observations) < 3 || len(spec.Observations) > 4096 || spec.ReferenceQuantity != 0 {
		return DemandEstimate{}, fmt.Errorf("fitted demand requires 3–4096 observations and derives reference_quantity")
	}
	var logPrices, logQuantities compensatedSum
	for _, observation := range spec.Observations {
		if !positive(observation.Price) || !positive(observation.Quantity) {
			return DemandEstimate{}, fmt.Errorf("demand observations require positive finite prices and quantities")
		}
		logPrices.add(math.Log(observation.Price))
		logQuantities.add(math.Log(observation.Quantity))
	}
	count := float64(len(spec.Observations))
	meanPrice, meanQuantity := logPrices.sum/count, logQuantities.sum/count
	var priceSquares, quantitySquares, products compensatedSum
	for _, observation := range spec.Observations {
		x := math.Log(observation.Price) - meanPrice
		y := math.Log(observation.Quantity) - meanQuantity
		priceSquares.add(x * x)
		quantitySquares.add(y * y)
		products.add(x * y)
	}
	if priceSquares.sum/count < 1e-12 {
		return DemandEstimate{}, fmt.Errorf("demand observations have insufficient log-price variation")
	}
	var slope float64
	var rSquared *float64
	if quantitySquares.sum/count > 1e-28 {
		slope = products.sum / priceSquares.sum
		if slope > 0 {
			return DemandEstimate{}, fmt.Errorf("fitted demand is upward sloping")
		}
		explained := min(1, slope*(products.sum/quantitySquares.sum))
		rSquared = &explained
	}
	referencePrice := spec.ReferencePrice
	if referencePrice == 0 {
		referencePrice = math.Exp(meanPrice)
	}
	if !positive(referencePrice) {
		return DemandEstimate{}, fmt.Errorf("reference_price must be positive")
	}
	referenceQuantity := math.Exp(meanQuantity + slope*(math.Log(referencePrice)-meanPrice))
	if !positive(referenceQuantity) {
		return DemandEstimate{}, fmt.Errorf("reference quantity outside floating-point range")
	}
	return DemandEstimate{
		Source: "fitted", ReferencePrice: referencePrice, ReferenceQuantity: referenceQuantity,
		PriceElasticity: slope, RSquared: rSquared, ObservationCount: len(spec.Observations),
	}, nil
}
