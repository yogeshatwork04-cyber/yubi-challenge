# Yubi Bond Pricing Engine

**Problem 1 · High-Precision Bond Pricing Engine**

Price fixed-rate, step-rate, zero-coupon and amortizing bonds from a nominal yield or a dated zero curve. The engine also solves yield from a clean quote and estimates quantity demanded under price changes. It works offline from an input portfolio and holiday list.

## Run the evaluated sample

With Docker and the Compose plugin, run this from the repository root.

```sh
docker compose run --build --rm demo
```

The command builds against a digest-pinned Go 1.26.11 image, runs the automated tests, and prints four synthetic quotes from [the sample portfolio](examples/portfolio.json). The final image has a non-root, read-only runtime and Compose disables its network. The build needs registry access on the first image pull.

| Sample bond | Market input | Clean | Dirty | What to inspect |
| --- | --- | ---: | ---: | --- |
| REGULAR-YIELD | 7.75% yield | 98.453588 | 100.935925 | T+2 skips a holiday and a weekend |
| ODD-STEP-AMORT | Dated zero curve | 103.556283 | 103.525033 | Long first stub, short final stub, rate steps, amortization and negative ex-coupon accrual |
| INVERSE-QUOTED | 101.375 clean | 101.375000 | 103.311111 | Solved nominal yield of 8.11034% |
| NEGATIVE-YIELD-STRIP | −0.40% yield | 100.804826 | 100.804826 | Negative-yield zero-coupon bond priced above par |

### Read cash flows or quote your own portfolio

```sh
docker compose run --rm -T demo -in /portfolio.json -cash-flows
docker compose run --rm -T demo -in - < my-portfolio.json
```

In PowerShell, pipe the portfolio with `Get-Content -Raw my-portfolio.json | docker compose run --rm -T demo -in -`. The CLI defaults to JSON. `-format table` prints a compact view, `-cash-flows` adds detail to JSON and `-jobs 1` through `-jobs 64` controls concurrent work. A successful batch keeps input order. A failed batch exits nonzero and reports the first invalid request in input order on stderr.

## Input contract

Send a JSON object containing `requests` and an optional `holidays` array of ISO dates. Weekends are Saturday and Sunday. The CLI accepts one document up to 16 MiB, with up to 10,000 requests or 100 when listing cash flows. See [portfolio.json](examples/portfolio.json) for all three pricing modes and both demand modes.

| Request field | Contract |
| --- | --- |
| `id` | Unique, 1–80 ASCII letters, digits, dots, hyphens or underscores |
| `face_value` | Original face in one currency, from `1e-9` through `1e15` |
| `settlement_date` | Explicit valuation date, including calendar dates used for hypothetical valuations |
| `trade_date` and `settlement_lag_business_days` | Alternative to `settlement_date`. The trade date is a business day and the lag is an integer from 0 through 30. |
| `yield` | Nominal annual rate as a decimal. The lower bound is strictly above minus the payment frequency. |
| `zero_curve` | Alternative market input. An array of 1–4,096 `{"date":"YYYY-MM-DD","rate":0.05}` points with increasing dates. Rates are continuously compounded on ACT/365F. The final point covers the last payment. |
| `target_clean_price` | Alternative market input. Solves the yield at the supplied price per 100 of outstanding face. Target price plus accrued must be positive. |
| `demand` | Optional demand spec. Supply `reference_price`, `reference_quantity` and nonnegative `elasticity`, or supply 3–4,096 `observations` with positive `price` and `quantity`. Fitted demand derives reference quantity and defaults reference price to the geometric mean. `relative_price_move_bp` and `target_quantity` request scenarios and an inverse demand quote. |
| `terms` | Contractual terms described below |

Supply one settlement form and one market input. Dates use the Gregorian `YYYY-MM-DD` format. Rates use decimals, so 7.25% is `0.0725`.

| Term | Semantics |
| --- | --- |
| `issue_date` and `maturity_date` | Contractual accrual boundaries, with a term of at most 36,600 calendar days |
| `coupon_rate` | Annual fixed rate between 0 and 1. Zero produces a zero-coupon instrument. |
| `payments_per_year` | 1, 2, 3, 4, 6 or 12 |
| `day_count` | `ACT/365F`, `ACT/360`, `ACT/ACT-ISDA`, `ACT/ACT-ICMA`, `30E/360` or `30U/360` |
| `business_day_convention` | `UNADJUSTED` by default, or `FOLLOWING`, `MODIFIED_FOLLOWING`, `PRECEDING` or `MODIFIED_PRECEDING`. Applies to payments. |
| `end_of_month` or `roll_day` | End-of-month roll or an explicit day from 1 through 31, clipped to short months. The default roll day is the anchor’s day of month. US 30/360 uses its February month-end adjustments when end-of-month is enabled. |
| `first_coupon_date` | Optional first payment boundary on the regular coupon grid. Skipping one or more grid dates creates a long first stub. |
| `penultimate_coupon_date` | Optional grid anchor before maturity. Its following accrual period ends at contractual maturity and may be a short or long final stub. By default the grid anchors on maturity. |
| `rate_steps` | Optional `{"effective_date":"YYYY-MM-DD","coupon_rate":0.06}` entries applied at the start of a subsequent coupon period |
| `amortizations` | Optional `{"coupon_date":"YYYY-MM-DD","principal_ppb":200000000}` entries. Parts per billion refer to original face. Maturity redeems the positive remainder. |
| `ex_coupon_business_days` | Integer from 0 through 30. The coupon detaches this many business days before adjusted payment. Zero disables detachment. |

## Execution flow

```mermaid
flowchart LR
  A[Portfolio JSON] --> B[Validate input and resolve settlement]
  B --> C[Compile coupon grid and payment calendar]
  C --> D[Prepare entitlements, accrual and time weights]
  D --> E[Price by yield, curve or inverse solve]
  E --> F[Accrued, risk and demand]
  F --> G[Ordered JSON or terminal table]
```

1. Build accrual dates on the nominal coupon grid. Apply the holiday convention to cash dates. ACT/ACT-ICMA prorates stubs over quasi-coupon periods. ACT/ACT-ISDA splits the date range by calendar year.
2. Exclude cash paid on or before settlement. Accrued interest comes from unpaid coupon periods through settlement, with a full coupon subtracted when detached. The ex-coupon rule leaves principal entitlement intact. If a scheduled cash date moves forward, the completed coupon accrual remains until payment or detachment.
3. Discount entitled cash. Periodic yield uses `exp(-n * log1p(y/f))` with nominal frequency `f` and coupon-grid distance `n` to the actual pay date. The zero-curve path interpolates log discount factors starting at `DF(settlement) = 1`. It requires curve coverage through the last payment.
4. Quote `clean_price = dirty_price - accrued_per_100` per **100 of outstanding face**. `settlement_value = dirty_price * outstanding_face / 100` is in input currency. Cash-flow detail includes scheduled coupon, principal, coupon entitlement, discount factor and currency PV. The table rounds for reading and the JSON preserves binary64 results.
5. Report duration, convexity and DV01 in the relevant quote convention. Yield risk differentiates with respect to nominal annual yield. Curve risk differentiates with respect to a parallel move in continuous zero rates. The demand model uses `Q = Qref * (P/Pref)^(-elasticity)` in clean-price space. A `+100` bp scenario uses `1.01 × P`. A fitted model uses ordinary least squares on log-price and log-quantity.

The supported instruments have scheduled fixed or stepped coupons and known principal payments. The demand fit describes comparable observations under stable market conditions. The user supplies the relevant holiday and market inputs.

## Verify and benchmark locally

Install Go 1.26.11 for the matching native toolchain. The module uses Go’s standard library.

```sh
go test ./...
go vet ./...
go run ./src/cmd/bondquote -in examples/portfolio.json -format table
```

Use the Linux benchmark container for per-quote latency measurements.

```sh
docker compose run --build --rm bench -quotes 10000 -passes 5
docker compose run --rm bench -quotes 100000 -passes 5
```

To reproduce the schedule fuzz check, run `go test ./tests -fuzz FuzzScheduleAndYield -fuzztime 12s`. On hosts with a supported C compiler, `go test -race ./...` checks concurrent paths.

The benchmark holds the 64 synthetic instruments and yield series fixed across modes. It measures recompiling terms for every quote and repricing the same immutable prepared schedules. It checks equal dirty-price checksums, reports per-quote latency percentiles and records the median throughput across repeats. See [SUBMISSION.md](SUBMISSION.md) for measured results and the AI audit. The same benchmark runs natively with `go run ./src/cmd/bondbench`.

## GitHub submission

1. Confirm the candidate name in [SUBMISSION.md](SUBMISSION.md). Fill in the institution, college roll number and exact GitHub repository URL. Create an empty GitHub repository that the evaluator can access.
2. Commit the candidate and repository fields. Record that commit’s exact SHA with `git rev-parse HEAD`. This target contains the evaluation code and completed candidate metadata. Write that SHA into the report’s **Target Commit Hash** field and commit that one-line metadata update. Git derives each commit ID from its contents.
3. Push `main` to your GitHub repository. Send the coordinator your full name and college roll number, **Problem 1 · High-Precision Bond Pricing Engine**, the repository URL and the recorded evaluation SHA before the stated Sunday 5:00 PM IST cutoff.

```sh
git add SUBMISSION.md
git commit -m "Add candidate and repository details"
git rev-parse HEAD
# Put the printed SHA in SUBMISSION.md and commit that field.
git add SUBMISSION.md
git commit -m "Record frozen evaluation commit"
git remote add origin YOUR_GITHUB_REPOSITORY_URL
git push -u origin main
```
