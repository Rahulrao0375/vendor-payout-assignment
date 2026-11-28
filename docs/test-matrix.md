# Correctness and adversarial test matrix

This checklist is derived from the supplied Vendor Payout API assignment. Where the specification is silent, the README must state the chosen behavior. An implemented test result is evidence; a checklist entry by itself is not a passing-test claim.

## Required calculation cases

All monetary values below are INR, represented to two decimal places. The slab is progressive: the first 500 shipments always retain their INR 12 rate.

| Shipments | Shipments over 5 kg | Gross | TDS | Net |
|---:|---:|---:|---:|---:|
| 0 | 0 | 0.00 | 0.00 | 0.00 |
| 1 | 0 | 12.00 | 0.24 | 11.76 |
| 1 | 1 | 14.00 | 0.28 | 13.72 |
| 499 | 0 | 5988.00 | 119.76 | 5868.24 |
| 500 | 0 | 6000.00 | 120.00 | 5880.00 |
| 501 | 0 | 6010.00 | 120.20 | 5889.80 |
| 501 | 501 | 7012.00 | 140.24 | 6871.76 |
| 520 | 10 | 6220.00 | 124.40 | 6095.60 |

- Test exactly 5 kg: no surcharge. Test 5.0000001 kg: surcharge. Avoid fixed-scale weight storage that rounds the latter down to 5.
- Test invalid calculator inputs if its public function accepts arbitrary counts: negative totals, negative heavy counts, heavy count greater than shipment count, and arithmetic overflow.
- Integer paise avoids binary-floating-point errors. If a generic percent-rounding helper is provided, test the half-cent tie separately: 2% of 125 paise is 2.5 paise and rounds half-up to 3 paise. The assignment's whole-rupee tariff does not naturally generate that tie.

## CSV upload

| Case | Expected behavior |
|---|---|
| Assignment's four-row sample | Four data rows, three inserts, no duplicates; invalid date reported at physical row 5 |
| Required field absent or whitespace-only | Reject that row with a field-specific reason |
| Bad calendar date, including non-leap February 29 | Reject row; continue other parseable rows |
| Wrong date shape, non-padded month/day, timestamp instead of date | Reject according to documented strict YYYY-MM-DD contract |
| Weight 0 or negative | Reject row |
| Weight NaN, Infinity, text, malformed decimal | Reject row |
| NUL byte in vendor code or shipment ID | Reject that row before PostgreSQL insertion; retain other valid rows |
| Weight 5 versus 5.0000001 | Preserve exact decimal distinction |
| Existing shipment ID, same vendor | Ignore and increment duplicates |
| Existing shipment ID, different vendor | Still a duplicate: uniqueness is global |
| Duplicate within one file | At most one insert; count remaining valid occurrences as duplicates |
| Concurrent uploads with the same shipment ID | Unique constraint permits only one committed insert |
| Extra/missing columns in a data record | Row-level rejection; preserve valid records |
| Quoted commas, CRLF, trailing newline | Parse correctly |
| UTF-8 BOM, whitespace in fields, reordered/extra headers | Follow a documented, deterministic header policy |
| Unclosed quote or irrecoverable CSV grammar | Return/report the documented structural parse error; do not invent later row boundaries |
| Missing multipart file, empty file, missing header, oversized body | Useful 400 error, never panic or expose internals |
| Database outage | Useful 500 response, not a misleading successful upload report |

For ordinary parseable rows, check the invariant:

```text
total_rows == inserted + duplicates + len(errors)
```

Row-number handling should use CSV source positions, rather than adding one per record when quoted multiline fields are supported. Specify how blank lines and invalid duplicates are classified.

## ISO-week boundaries

| Week | Included date range |
|---|---|
| 2026-W47 | Monday 2026-11-16 through Sunday 2026-11-22 |
| 2025-W01 | Monday 2024-12-30 through Sunday 2025-01-05 |
| 2020-W53 | Monday 2020-12-28 through Sunday 2021-01-03 |

- Include Monday and Sunday; exclude the previous Sunday and following Monday.
- Reject missing week, W00, W54, malformed forms, and nonexistent week 53 such as 2021-W53.
- Filter using `[Monday, next Monday)` or equivalent inclusive date bounds. Do not group by calendar year alone.
- Use date values and a defined timezone policy; local wall-clock offsets must not move a shipment to another date.
- Empty weeks return a successful empty result and create no imaginary vendors.

## Workflow, transactions and recalculation

| Action | Starting state | Expected result |
|---|---|---|
| Approve | DRAFT | APPROVED |
| Approve | APPROVED or SENT | 409 |
| Send without replay key | DRAFT | 409 |
| Send | APPROVED | SENT |
| Send without replay key | SENT | 409 |
| Either action | Unknown valid public ID | 404 |
| Either action | Malformed public ID | 400 |

- Race two approvals: exactly one succeeds and the other conflicts.
- Race two keyless sends: exactly one succeeds and the other conflicts.
- Race calculation with approval/send: a finalized payout must not be overwritten or reset to DRAFT.
- Repeated calculation must not create duplicate vendor/week payouts; require a database uniqueness constraint.
- Recommended documented assumption: recalculate DRAFT payouts, freeze APPROVED/SENT snapshots. A subsequent upload must not silently alter an already approved payment amount.
- If another valid shipment is accepted after a DRAFT is calculated, reject approval of that outdated snapshot with 409 and a clear instruction to recalculate the week. Recalculation retains the payout ID and refreshes the exact amount; approval then succeeds. This prevents an accepted shipment from being silently excluded when the stale snapshot is frozen.
- Decide what happens to late shipments after approval and explain the operational follow-up. Do not silently imply they were paid.
- A failure halfway through a multi-vendor calculation must roll back the whole calculation transaction.
- Test simultaneous calculations for one week. Lock/serialize per week, or otherwise prevent an older aggregate snapshot from overwriting a newer one.

## Idempotency bonus

- First APPROVED-to-SENT request with a key: transition exactly once and save the successful response atomically.
- Same key and same payout: replay the saved success response, including under concurrent requests.
- Same key reused for a different payout/request: reject deterministically, preferably 409.
- Different key after SENT: 409; do not count it as a second successful payment.
- Missing key preserves the normal state-machine rule: a second send is 409.
- Document whether failed requests are cached and the key's scope/length rules.
- A transaction rollback must leave neither a completed idempotency record nor a partially changed payout state.
- SENT is a workflow record in this assignment. It is not evidence of a real bank transfer; no external payment processor is specified.

## Listing, boundaries and delivery

- Include all eight required fields: id, vendor_code, week, shipment_count, gross, tds, net, status.
- Monetary JSON formatting must consistently preserve two decimal places. Document whether values are fixed-point strings or JSON numbers.
- Deterministic pagination order; no overlaps or missing records between pages when the dataset is unchanged.
- Empty and out-of-range pages return an empty collection and correct total; reject invalid page/page-size inputs.
- Return only the selected week; expose UUID/public IDs rather than raw integer database keys.
- Validate request parameters before database work; do not expose SQL errors, DSNs, stack traces, or credentials.
- Handlers call services, services call repository interfaces, and only repositories issue SQL.
- Verify `docker compose up` from a fresh volume, not just from an already migrated database.
- Verify app readiness waits for database readiness and migration completion; verify health/readiness behavior during database failure.
- Run backend unit tests, repository/API integration tests against PostgreSQL, frontend tests and a production frontend build.
- Walk through upload, validation errors, week calculation, approval, sending, retry, empty state and HTTP errors in the real application.
- README must include curl examples for upload, calculate, list, approve and send; setup, assumptions and a paragraph for one million shipments/week.
