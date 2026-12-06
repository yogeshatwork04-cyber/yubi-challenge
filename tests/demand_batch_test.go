package tests

import (
	"fmt"
	"math"
	"reflect"
	"strings"
	"sync"
	"testing"

	"yubi-challenge/src/bond"
)

func TestConfiguredElasticityScenariosAndInverse(t *testing.T) {
	result, err := bond.EstimateDemand(100, bond.DemandSpec{
		ReferencePrice: 100, ReferenceQuantity: 12_000, Elasticity: pointer(2.0),
		RelativePriceMoveBP: []float64{-1000, 0, 1000}, TargetQuantity: pointer(3_000.0),
	})
	if err != nil {
		t.Fatal(err)
	}
	closeTo(t, result.PriceElasticity, -2, 0)
	closeTo(t, result.Quantity, 12_000, 2e-11)
	closeTo(t, result.Scenarios[0].Quantity, 12_000/0.81, 4e-11)
	closeTo(t, result.Scenarios[2].Quantity, 12_000/1.21, 4e-11)
	closeTo(t, *result.TargetCleanPrice, 200, 1e-12)
}

func TestLogRegressionOnSyntheticDemand(t *testing.T) {
	var observations []bond.DemandObservation
	for _, price := range []float64{84, 91, 98, 103, 111, 128} {
		observations = append(observations, bond.DemandObservation{Price: price, Quantity: 500_000 * math.Pow(price/100, -3)})
	}
	result, err := bond.EstimateDemand(100, bond.DemandSpec{Observations: observations})
	if err != nil {
		t.Fatal(err)
	}
	closeTo(t, result.PriceElasticity, -3, 1e-13)
	closeTo(t, result.Quantity, 500_000, 1e-8)
	if result.RSquared == nil {
		t.Fatal("missing log-space R²")
	}
	closeTo(t, *result.RSquared, 1, 1e-14)
}

func TestFlatDemandIsAValidFitWithUndefinedRSquared(t *testing.T) {
	result, err := bond.EstimateDemand(100, bond.DemandSpec{Observations: []bond.DemandObservation{
		{Price: 91, Quantity: 71}, {Price: 106, Quantity: 71}, {Price: 118, Quantity: 71},
	}, RelativePriceMoveBP: []float64{500}})
	if err != nil {
		t.Fatal(err)
	}
	if result.PriceElasticity != 0 || result.RSquared != nil || result.Quantity != result.Scenarios[0].Quantity {
		t.Fatalf("invalid flat demand fit: %+v", result)
	}
	closeTo(t, result.Quantity, 71, 1e-12)
}

func TestRejectUnusableDemand(t *testing.T) {
	for _, check := range []bond.DemandSpec{
		{Observations: []bond.DemandObservation{{Price: 100, Quantity: 30}, {Price: 100, Quantity: 40}, {Price: 100, Quantity: 50}}},
		{Observations: []bond.DemandObservation{{Price: 100, Quantity: 30}, {Price: 110, Quantity: 40}, {Price: 120, Quantity: 50}}},
		{ReferencePrice: 100, ReferenceQuantity: 5, Elasticity: pointer(-1.0)},
		{ReferencePrice: 100, ReferenceQuantity: 5, Elasticity: pointer(0.0), TargetQuantity: pointer(4.0)},
		{ReferencePrice: 100, ReferenceQuantity: 5, Elasticity: pointer(1.0), RelativePriceMoveBP: []float64{-10000}},
	} {
		if _, err := bond.EstimateDemand(100, check); err == nil {
			t.Errorf("accepted invalid demand %+v", check)
		}
	}
}

func TestBatchPreservesOrderAndFirstErrorAcrossWorkers(t *testing.T) {
	batch := bond.Batch{}
	for i := range 60 {
		terms := regularTerms(6+i%5, 2, 0.065)
		batch.Requests = append(batch.Requests, bond.Request{
			ID: fmt.Sprintf("issue-%03d", i), Terms: terms, FaceValue: 100_000,
			SettlementDate: date("2023-02-10"), Yield: pointer(0.05 + float64(i%13)*0.002),
		})
	}
	serial, err := bond.EvaluateBatch(batch, 1, true)
	if err != nil {
		t.Fatal(err)
	}
	concurrent, err := bond.EvaluateBatch(batch, 16, true)
	if err != nil || !reflect.DeepEqual(serial, concurrent) {
		t.Fatalf("parallel result differs from serial result: %v", err)
	}
	batch.Requests[3].FaceValue = -100
	batch.Requests[7].Yield = nil
	for _, workers := range []int{1, 4, 16} {
		result, err := bond.EvaluateBatch(batch, workers, false)
		if result != nil || err == nil || !strings.Contains(err.Error(), "issue-003") {
			t.Fatalf("worker count %d did not report first failure: %v", workers, err)
		}
	}
}

func TestSinglePreparedBondSupportsConcurrentPricing(t *testing.T) {
	terms := regularTerms(30, 4, 0.08)
	engine := prepare(t, terms, date("2021-02-19"), 100)
	want := yieldQuote(t, engine, 0.065, true)
	var group sync.WaitGroup
	for range 32 {
		group.Go(func() {
			got, err := engine.PriceYield(0.065, true)
			if err != nil || !reflect.DeepEqual(want, got) {
				t.Error("concurrent reprice changed the quote")
			}
		})
	}
	group.Wait()
}

func TestRequestValidationAndCalendarUsedBySettlement(t *testing.T) {
	terms := regularTerms(10, 2, 0.07)
	calendar, err := bond.NewCalendar([]bond.Date{date("2024-09-02")})
	if err != nil {
		t.Fatal(err)
	}
	request := bond.Request{ID: "t2", Terms: terms, FaceValue: 100, TradeDate: date("2024-08-29"),
		SettlementLagBusinessDays: pointer(2), Yield: pointer(0.05)}
	result, err := bond.Evaluate(request, calendar, false)
	if err != nil || result.Quote.SettlementDate != date("2024-09-03") {
		t.Fatalf("invalid T+2 result: %v, %v", result.Quote.SettlementDate, err)
	}
	mixed := request
	mixed.TargetCleanPrice = pointer(100.0)
	if _, err := bond.Evaluate(mixed, calendar, false); err == nil {
		t.Error("accepted conflicting market inputs")
	}
	mixed = request
	mixed.SettlementDate = date("2024-08-29")
	if _, err := bond.Evaluate(mixed, calendar, false); err == nil {
		t.Error("accepted conflicting settlement inputs")
	}
	duplicate := bond.Batch{Requests: []bond.Request{request, request}}
	if _, err := bond.EvaluateBatch(duplicate, 2, false); err == nil {
		t.Error("accepted duplicate request ids")
	}
}
