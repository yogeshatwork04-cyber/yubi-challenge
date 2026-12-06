package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"math"
	"os"
	"runtime"
	"slices"
	"time"

	"yubi-challenge/src/bond"
)

const instrumentCount = 64

type instrument struct {
	terms      bond.Terms
	settlement bond.Date
	prepared   *bond.Prepared
}

type measurement struct {
	Mode               string   `json:"mode"`
	MedianQuotesPerSec float64  `json:"median_quotes_per_second"`
	MinQuotesPerSec    float64  `json:"min_quotes_per_second"`
	MaxQuotesPerSec    float64  `json:"max_quotes_per_second"`
	P50Microseconds    *float64 `json:"p50_microseconds,omitempty"`
	P95Microseconds    *float64 `json:"p95_microseconds,omitempty"`
	P99Microseconds    *float64 `json:"p99_microseconds,omitempty"`
	LatencyNote        string   `json:"latency_note,omitempty"`
	Checksum           float64  `json:"dirty_price_checksum"`
}

type report struct {
	Go             string        `json:"go"`
	OS             string        `json:"os"`
	Architecture   string        `json:"architecture"`
	LogicalCPUs    int           `json:"logical_cpus"`
	PricingWorkers int           `json:"pricing_workers"`
	Instruments    int           `json:"instruments"`
	QuotesPerPass  int           `json:"quotes_per_pass"`
	Passes         int           `json:"passes"`
	Results        []measurement `json:"results"`
}

func main() {
	count := flag.Int("quotes", 10000, "yield valuations per pass")
	passes := flag.Int("passes", 5, "measured passes per mode")
	flag.Parse()
	quotes, repeats := *count, *passes
	if quotes < 1 || quotes > 1_000_000 || repeats < 1 || repeats > 20 ||
		quotes*repeats > 3_000_000 || flag.NArg() != 0 {
		fmt.Fprintln(os.Stderr, "bondbench: expected 1–1000000 quotes, 1–20 passes and at most 3000000 observations per mode")
		os.Exit(1)
	}
	runtime.GOMAXPROCS(1)
	if err := run(quotes, repeats); err != nil {
		fmt.Fprintf(os.Stderr, "bondbench: %v\n", err)
		os.Exit(1)
	}
}

func run(count, passes int) error {
	instruments, calendar, err := makeInstruments()
	if err != nil {
		return err
	}
	calculate := func(rebuild bool, index int) (float64, error) {
		instrument := instruments[index%len(instruments)]
		prepared := instrument.prepared
		if rebuild {
			var err error
			prepared, err = bond.Prepare(instrument.terms, calendar, instrument.settlement, 100_000)
			if err != nil {
				return 0, err
			}
		}
		rate := 0.02 + float64(index%1501)/20000
		quote, err := prepared.PriceYield(rate, false)
		return quote.DirtyPrice, err
	}
	baseline, err := measure("compile_schedule_and_price", count, passes, func(index int) (float64, error) {
		return calculate(true, index)
	})
	if err != nil {
		return err
	}
	cached, err := measure("reprice_prepared_schedule", count, passes, func(index int) (float64, error) {
		return calculate(false, index)
	})
	if err != nil {
		return err
	}
	if baseline.Checksum != cached.Checksum {
		return fmt.Errorf("pricing checksums differ")
	}
	result := report{
		Go: runtime.Version(), OS: runtime.GOOS, Architecture: runtime.GOARCH,
		LogicalCPUs: runtime.NumCPU(), PricingWorkers: 1, Instruments: len(instruments),
		QuotesPerPass: count, Passes: passes, Results: []measurement{baseline, cached},
	}
	encoder := json.NewEncoder(os.Stdout)
	encoder.SetIndent("", "  ")
	return encoder.Encode(result)
}

func makeInstruments() ([]instrument, bond.Calendar, error) {
	start := mustDate("2020-06-30")
	cal, err := bond.NewCalendar([]bond.Date{mustDate("2026-06-30"), mustDate("2028-12-29")})
	if err != nil {
		return nil, bond.Calendar{}, err
	}
	frequencies := []int{1, 2, 4, 12}
	dayCounts := []bond.DayCount{bond.ActualICMA, bond.Actual365Fixed, bond.ThirtyEuropean, bond.Actual360}
	result := make([]instrument, 0, instrumentCount)
	for index := range instrumentCount {
		terms := bond.Terms{
			IssueDate:             start + bond.Date(index%41),
			MaturityDate:          mustDate(fmt.Sprintf("%d-06-30", 2025+(index*17)%24)),
			PaymentsPerYear:       frequencies[index%len(frequencies)],
			CouponRate:            0.0375 + float64(index%19)*0.0025,
			DayCount:              dayCounts[(index/len(frequencies))%len(dayCounts)],
			BusinessDayConvention: bond.ModifiedFollowing, EndOfMonth: true,
		}
		if index%3 == 0 {
			terms.Amortizations = []bond.Amortization{{CouponDate: mustDate("2024-06-30"), PrincipalPPB: 250_000_000}}
		}
		settlement := mustDate("2023-04-03") + bond.Date(index)
		prepared, err := bond.Prepare(terms, cal, settlement, 100_000)
		if err != nil {
			return nil, bond.Calendar{}, err
		}
		result = append(result, instrument{terms, settlement, prepared})
	}
	return result, cal, nil
}

func mustDate(text string) bond.Date {
	date, err := bond.ParseDate(text)
	if err != nil {
		panic(err)
	}
	return date
}

func measure(mode string, count, passes int, calculate func(int) (float64, error)) (measurement, error) {
	for i := range min(count, 256) {
		if _, err := calculate(i); err != nil {
			return measurement{}, err
		}
	}
	samples := make([]time.Duration, 0, count*passes)
	rates := make([]float64, 0, passes)
	var checksum float64
	for range passes {
		mark := time.Now()
		for i := range count {
			start := time.Now()
			price, err := calculate(i)
			samples = append(samples, time.Since(start))
			if err != nil {
				return measurement{}, err
			}
			checksum += price
		}
		rates = append(rates, float64(count)/time.Since(mark).Seconds())
	}
	slices.Sort(samples)
	slices.Sort(rates)
	percentile := func(q float64) float64 {
		index := int(math.Ceil(float64(len(samples))*q)) - 1
		return float64(samples[index]) / float64(time.Microsecond)
	}
	median := (rates[(passes-1)/2] + rates[passes/2]) / 2
	m := measurement{
		Mode: mode, MedianQuotesPerSec: median, MinQuotesPerSec: rates[0], MaxQuotesPerSec: rates[passes-1], Checksum: checksum,
	}
	p50, p95, p99 := percentile(0.50), percentile(0.95), percentile(0.99)
	if p50 == 0 {
		m.LatencyNote = "Individual quotes are below the system clock resolution. Measure latency in the Linux bench container."
	} else {
		m.P50Microseconds, m.P95Microseconds, m.P99Microseconds = &p50, &p95, &p99
	}
	return m, nil
}
