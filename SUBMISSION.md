# Problem 1 · High-Precision Bond Pricing Engine

| Field | Value |
| --- | --- |
| Submission Header | Problem 1 · High-Precision Bond Pricing Engine |
| Candidate Name | Yogesh Vashisth |
| Institution & Roll Identifier | VIT Bhopal University, Bhopal · 23BAI10056 |
| GitHub Repository Link | <https://github.com/yogeshatwork04-cyber/yubi-challenge> |
| Target Commit Hash | `0dec1cd1fbe4bebf4452b3cf542cd95e0b44356d` |

## 1. Problem Definition

A desk needs repeatable prices for fixed-income securities whose coupons, payment calendars and outstanding principal vary by term sheet. Given settlement and either a quoted yield, a dated zero curve or a clean price, the engine returns the applicable valuation and rate risk. An optional demand model estimates the change in order quantity under a price move.

## 2. Solution Approach with Use Case

1. Supply a portfolio JSON containing terms, market inputs and holidays. Use an explicit settlement date or derive it from trade date and business-day lag.
2. Inspect clean and dirty prices, accrued interest, settlement value and DV01. Select cash-flow detail to reconcile coupon entitlement and principal.
3. For pricing a placement, compare modeled demand at price shocks or solve for the price associated with a target quantity. Calibrate elasticity from comparable observations or supply an assumption for sparse issues.

## 3. User Interface Design

The terminal table supports a quick portfolio review. The same CLI emits structured JSON in input order, with optional payment dates, discount factors and currency present values. Errors identify the affected request and produce a nonzero exit status.

## 4. System Architecture & Technical Approach

A Gregorian civil-date grid sets unadjusted accrual boundaries and reference periods. Holiday conventions adjust actual cash dates. Coupon cash equals opening principal times annual rate times day-count fraction. Principal is conserved in integer parts per billion of original face.

An immutable preparation step resolves entitlement, signed accrued and time weights. Nominal-yield discount is `exp(-n × log1p(y/f))`, where `n` is the distance in ICMA coupon periods and `f` the frequency. Curve pricing interpolates log discounts on ACT/365F. A bracketed Newton solver in log discount-base space inverts dirty price. Compensated sums preserve small cash flows alongside large redemptions. Demand uses `Qref × (P/Pref)^(-elasticity)`, with optional log-space regression.

## 5. Invariants, Concurrency & Edge Conditions

Settlement excludes paid cash. Ex-coupon detachment removes interest entitlement while retaining principal. Clean plus signed accrued equals dirty to floating-point precision. Positive redemption makes the analytical dirty price strictly decreasing with valid yield. Worker slots write disjoint result indexes and the batch reports the first error in input order.

Tests cover leap dates, irregular stubs, holiday closures, post-maturity payment lag, negative yields, principal conservation, an inverse-price round trip on 240 generated terms and concurrent repricing. An exact rational oracle checks 36 regular cases, with maximum relative error 2.22e-16. An independent 70-digit Decimal valuation checks an irregular bond. The Linux race run passed, and a fuzz run exercised 150,218 inputs without a failure.

## 6. Empirical Benchmarks & Performance Metrics

Go 1.26.11, Linux amd64 in Docker Desktop on an Intel Core i5-1240P with 16 logical CPUs. A single pricing worker ran five passes over 64 synthetic bonds with 1, 2, 4 or 12 annual payments, 5–28-year terms and yields of 2.0–9.5%. Both modes used the same ordered inputs, with equal dirty-price checksums.

| Quotes/pass | Mode | Median quotes/s | p50 / p95 / p99, µs |
| ---: | --- | ---: | ---: |
| 10,000 | Compile and price | 33,167 | 14.22 / 101.86 / 167.04 |
| 10,000 | Prepared | 461,965 | 1.10 / 7.62 / 8.11 |
| 100,000 | Compile and price | 36,942 | 12.45 / 85.03 / 140.08 |
| 100,000 | Prepared | 453,378 | 1.06 / 6.75 / 8.62 |

The measured 100,000-quote speedup was 12.3×. These timings cover engine calls, including risk, with JSON and detailed cash flows excluded. The one-command Docker build, tests and sample took 37.6 seconds with the base image present. [Raw measurements](benchmarks/linux-amd64.json)

## 7. Trade-Off Analysis & Scalability Limits

Binary64 with an exact rational oracle gives fast prices at a measured error tolerance. Cash amounts remain unrounded for downstream currency handling. The demand fit assumes comparable observations and stable conditions. Curve inputs require coverage through final payment.

For `N` contractual periods, preparation builds the schedule and looks up coupon-clock positions in `O(N log N)`. Prepared yield valuation is `O(C)` for `C` eligible cash flows. At ten times the quote volume, repeated schedule compilation remains the bottleneck. For ten times as many instruments, use a bounded cache keyed by normalized terms, calendar version and settlement, partition workers across instruments, and constrain cash-flow output separately from quote throughput.

## 8. AI Assistance Audit Log

Used OpenAI Codex (GPT-6) for design, Go implementation, tests and documentation. The generated modified-following rule originally compared month numbers alone. A synthetic calendar closing March 2025 through the start of March 2026 reproduced a wrong adjustment to March 2, 2026. The fix compares year and month, and the regression test now requires February 28, 2025.
