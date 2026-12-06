package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"yubi-challenge/src/bond"
)

func TestSampleTableAndJSONFromCLI(t *testing.T) {
	path := "../../../examples/portfolio.json"
	var output, diagnostic bytes.Buffer
	if err := run([]string{"-in", path, "-format", "table"}, strings.NewReader(""), &output, &diagnostic); err != nil {
		t.Fatal(err)
	}
	table := output.String()
	for _, text := range []string{"REGULAR-YIELD", "2026-11-03", "ODD-STEP-AMORT", "101.375000", "-0.40000%"} {
		if !strings.Contains(table, text) {
			t.Errorf("missing %q from table", text)
		}
	}
	output.Reset()
	if err := run([]string{"-in", path, "-cash-flows", "-jobs", "4"}, strings.NewReader(""), &output, &diagnostic); err != nil {
		t.Fatal(err)
	}
	var response struct {
		Results []bond.Result `json:"results"`
	}
	if err := json.Unmarshal(output.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if len(response.Results) != 4 {
		t.Fatalf("got %d sample quotes", len(response.Results))
	}
	ex := response.Results[1]
	if len(ex.Quote.CashFlows) == 0 || ex.Quote.CashFlows[0].CouponIncluded || ex.Demand == nil || ex.Demand.Source != "fitted" {
		t.Fatalf("missing expected ex-coupon cash-flow or demand details: %+v", ex)
	}
}

func TestInvalidInputProducesNoPartialOutput(t *testing.T) {
	for _, input := range []string{
		`{}`,
		`{"requests":[],"unsupported":1}`,
		`{"requests":[]} {}`,
		`{"requests":[{"id":"bad","settlement_date":"2025-02-29"}]}`,
		`{"requests":[{"id":"bad","yield":1e999}]}`,
		`{"requests":[{"id":"no-market-data"}]}`,
	} {
		var output, diagnostic bytes.Buffer
		err := run(nil, strings.NewReader(input), &output, &diagnostic)
		if err == nil || output.Len() != 0 {
			t.Errorf("accepted invalid input or returned partial output: %q", input)
		}
	}
}

func TestPortfolioSizeLimit(t *testing.T) {
	_, err := decodeBatch(strings.NewReader(strings.Repeat(" ", maxInputBytes+1)))
	if err == nil || !strings.Contains(err.Error(), "16 MiB") {
		t.Fatalf("did not enforce portfolio size limit: %v", err)
	}
}
