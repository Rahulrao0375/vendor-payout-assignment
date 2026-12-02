# Vendor Payouts

A small shipment-to-payout application: upload shipment CSVs, calculate a vendor's weekly payment, review it, approve it, and mark it sent. The React interface and Go API are served from one origin. PostgreSQL is the source of truth for shipments, payouts, workflow state, and successful send-idempotency responses.

## Live demo

**[Open ClearLedger](https://clearledger-vendor-payout.onrender.com/)** — public access; no GitHub sign-in required.

The hosted dashboard defaults to a **10,000-row synthetic import in 2026-W48**: **9,500 accepted, 0 duplicates and 500 rejected** across 20 vendors. These counts were recorded from an actual API import on **2 December 2026**; the recorded sample report is visible to new visitors. Download the same CSV from the dashboard or [the repository](web/public/demo_10000.csv). A visitor's own file selection clears the recorded report, and their upload displays its actual result.

All 20 vendors' amounts, all 500 physical error-row numbers, two-page pagination and duplicate-safe re-upload were verified against the live service. The earlier 20-check smoke test also covered health, dashboard assets, approval/send transitions and send idempotency. The smaller example remains in **2026-W49**. Visitors share the same demo data, so later actions can change payout figures. Marking a payout sent does not transfer money.

The free web service may take about a minute to wake after inactivity. The free database expires 30 days after creation. See [deployment and demo notes](docs/PUBLIC_DEMO.md).

## Application screenshots

The screenshots below show the React dashboard consuming the Go REST API with synthetic shipment data. They capture different stages of the demo. Financial overview cards apply to the current page; the vendor count covers the selected week. The screenshots use the native local preview on port `18080`; Docker Compose uses port `8080` by default.

### Payout overview and remaining payable

Total net payout, sent amount and remaining payable reconcile after a payout is marked `SENT`. Approving a payout keeps its amount in remaining payable.

![Payout overview showing total net, sent amount and remaining payable](docs/screenshots/payout-overview.png)

### Weekly payouts and workflow actions

The vendor table shows shipment counts, gross amounts, TDS, net payouts and workflow states. Draft payouts expose the approval action; sent payouts are marked completed.

![Weekly vendor payouts with draft and sent statuses and approval actions](docs/screenshots/weekly-payouts.png)

### Pagination and duplicate-safe re-upload

The table supports server-side pagination. This import report shows a repeat upload of `mixed_10000.csv`: **0 inserted, 9,500 duplicates ignored and 500 rejected**. On its first upload to a database without these IDs, the same file produces **8,500 inserts, 1,000 duplicates and 500 rejections**.

![Second payout page and the duplicate-safe repeat-upload report](docs/screenshots/pagination-and-reupload.png)

### Row-level validation feedback

Rejected records include their physical CSV row number and a reason, such as an invalid delivery date or missing/nonpositive weight. Valid records can be saved while invalid records are reported for correction.

![CSV import report listing rejected row numbers and validation reasons](docs/screenshots/import-validation.png)

## Stack

| Component | Choice |
| --- | --- |
| Backend | Go, Echo, pgx, PostgreSQL |
| Frontend | React, TypeScript, Tailwind CSS, Vite |
| Packaging | Multi-stage Docker image; Docker Compose app + PostgreSQL 17 |
| Money | Checked integer-paise arithmetic; fixed-scale decimal strings in JSON |
| Public identifiers | UUIDs |

The module targets Go 1.26+. The Docker build uses Go 1.27.4 and Node 22. No separate Node process is needed in the runtime container: Go serves the compiled frontend.

## Run

Install Docker Engine/Desktop with the Compose v2 plugin, then run from this directory:

```sh
docker compose up --build
```

Open **http://localhost:8080**. Plain `docker compose up` also builds the image when it does not exist. The database has a readiness probe; Compose waits for it before starting the app. Embedded schema migrations run during application startup. The runtime application runs as an unprivileged user.

An optional `.env` overrides the local defaults:

```sh
cp .env.example .env
```

On Windows PowerShell, use `Copy-Item .env.example .env` instead of `cp`. The provided credentials are local demonstration values. If changing them, use URL-safe values or provide an appropriately URL-encoded connection string when running the server directly.

| Setting | Default | Purpose |
| --- | --- | --- |
| `APP_PORT` | `8080` | Published localhost port in Compose |
| `POSTGRES_DB` | `vendor_payout` | Database created by the PostgreSQL container |
| `POSTGRES_USER` | `payout` | Local database user |
| `POSTGRES_PASSWORD` | `payout_local_only` | Local database password |
| `APP_ADDR` | `:8080` | Server bind address; Compose sets it explicitly |
| `DATABASE_URL` | Set by Compose | PostgreSQL connection string for the server |
| `STATIC_DIR` | `/app/web` in Docker | Built frontend directory |

The database is private to the Compose network, and only the app's localhost port is published. `postgres_data` is a named volume: stopping/restarting the stack preserves uploaded shipments and payouts. Changing PostgreSQL credentials in `.env` does not rewrite credentials in an already initialized database volume.

```sh
docker compose ps
docker compose logs -f app
docker compose down
```

`docker compose down` stops the stack without deleting the named database volume.

### Docker runtime screenshots

Docker Desktop shows the `app` and PostgreSQL `db` services running, with the application exposed on port `8080`. The application logs show successful readiness requests.

![Docker Desktop showing the app and PostgreSQL services running with HTTP 200 readiness logs](docs/screenshots/docker-desktop-running.png)

The VS Code terminal shows the Docker Compose log stream, including repeated `GET /health/ready` requests returning HTTP `200`. These screenshots demonstrate local container startup and readiness; the automated verification commands are documented below.

![VS Code terminal showing Docker Compose application logs and successful readiness checks](docs/screenshots/docker-compose-terminal.png)

### A quick walkthrough

1. Open the dashboard and select **2026-W47**.
2. Upload `samples/assignment.csv`. On a fresh database, three rows are inserted and physical CSV line 5 is reported as invalid.
3. Calculate the week. There is one `DRAFT` payout for each of `V001` and `V002`.
4. Approve a payout, then mark it sent. The other workflow actions are disabled when they are not valid.
5. Upload the same file again. Its three valid saved shipments count as duplicates, not new payable shipments.

The first sample's expected calculated amounts are:

| Vendor | Shipments | Gross | TDS | Net |
| --- | ---: | ---: | ---: | ---: |
| V001 | 2 | 26.00 | 0.52 | 25.48 |
| V002 | 1 | 12.00 | 0.24 | 11.76 |

### Optional public demo

The live demo above uses `render.yaml` to deploy the same Docker application and PostgreSQL 17 database on Render. See [public demo deployment and verification](docs/PUBLIC_DEMO.md). The configuration uses free instance plans; Render's free service can sleep when idle, and its free database expires after 30 days.

## API

The exact assignment routes below are available. The same routes also work under `/api`, which is the prefix used by the frontend. All successful business endpoints return **200 OK**. These examples use a POSIX-compatible shell; in Windows PowerShell, call `curl.exe` instead of the `curl` alias and use a literal URL or set `$env:BASE_URL`.

```sh
BASE_URL=http://localhost:8080
```

### Upload shipments

```sh
curl -sS -X POST "$BASE_URL/shipments/upload" \
  -F "file=@samples/assignment.csv;type=text/csv"
```

The multipart field name is `file`. A fresh database returns:

```json
{
  "total_rows": 4,
  "inserted": 3,
  "duplicates": 0,
  "errors": [{ "row": 5, "reason": "invalid delivered_at" }]
}
```

`total_rows` counts data records, excluding the header and blank lines. Row numbers identify the physical starting CSV line, including the header: the first data record starts on line 2. A quoted multiline record still counts as one record. Invalid rows are reported and skipped; they do not prevent valid rows in an otherwise valid upload from being stored.

The required columns are `vendor_code`, `shipment_id`, `delivered_at`, and `weight_kg`. Column order may vary, but headers must contain each column exactly once, with no extra columns. A UTF-8 BOM at the start of the file is accepted. Leading/trailing field whitespace is trimmed.

Validation and limits:

- `vendor_code` and `shipment_id` must be nonempty UTF-8 strings, at most 128 characters each. Identifiers are case-sensitive.
- NUL bytes (`\u0000`) in input fields are rejected as row-level validation errors before database access; other valid rows in that upload can still be inserted.
- `shipment_id` is globally unique, across vendors and weeks.
- `delivered_at` must be a real calendar date in exact `YYYY-MM-DD` form. Year `0000` is rejected.
- `weight_kg` must be a positive plain decimal literal, at most 256 characters. Values such as `5`, `5.0`, `.5`, and `5.` are accepted; zero, negatives, exponent notation, NaN, infinity, and nonnumeric values are rejected.
- Weights are validated exactly and stored as PostgreSQL `NUMERIC`, without silently rounding their precision. `5.0000000000000000000000000001` is greater than 5; `5.0000` is not.
- Upload limit: a 16 MiB multipart request (including form overhead) and 100,000 data records per request. Split larger inputs into multiple files. A missing/invalid header, unreadable file, or whole-file limit violation is a request error before persistence.
- Header-only CSV is a successful empty upload. Malformed data records are rejected with line-specific errors when the CSV reader can identify them.
- Field validation happens before duplicate detection. A row with an already-known ID but an invalid date/weight remains a validation error. Valid existing IDs and repeated valid IDs within the upload are counted as duplicates; the first successfully inserted occurrence wins.
- Valid existing IDs are ignored before checking whether a vendor's week has been finalized. A new shipment for an `APPROVED` or `SENT` vendor/week is rejected with a row error. This prevents silently changing an already-reviewed amount.

`samples/duplicates.csv` demonstrates duplicate IDs plus a new vendor. `samples/edge-cases.csv` demonstrates the strict 5 kg boundary, the following Monday, invalid weights, an invalid date, and a missing identifier. Counts depend on what has already been uploaded.

### Calculate an ISO week

```sh
curl -sS -X POST "$BASE_URL/payouts/calculate?week=2026-W47"
```

```json
{
  "week": "2026-W47",
  "payout_count": 2,
  "payouts": [
    {
      "id": "a-public-uuid",
      "vendor_code": "V001",
      "week": "2026-W47",
      "shipment_count": 2,
      "gross": "26.00",
      "tds": "0.52",
      "net": "25.48",
      "status": "DRAFT"
    }
  ]
}
```

The example list is abbreviated. The response contains all calculated weekly payouts, including any already-finalized payouts kept unchanged. A week with no shipments returns an empty list and zero payouts.

`week` is required and strictly formatted as `YYYY-Www`, with a real ISO week number. The interval is Monday inclusive through the following Monday exclusive, in UTC. For example, `2026-W47` covers November 16-22, 2026. ISO week-years are respected: `2020-W53` is valid, `2021-W53` is not.

Each vendor has at most one payout per week. Calculation is atomic across the week. Recalculating updates existing `DRAFT` amounts from the saved shipments, keeping the public payout ID; it does not add the amount a second time. `APPROVED` and `SENT` payouts are immutable snapshots and keep their status and amount.

### List payouts with pagination

```sh
curl -sS "$BASE_URL/payouts?week=2026-W47&page=1&page_size=20"
```

```json
{
  "items": [],
  "page": 1,
  "page_size": 20,
  "total": 0
}
```

The empty response above illustrates the envelope. Each populated item contains exactly the public payout fields shown in the calculation response. `page` defaults to 1 and `page_size` to 20; `page_size` must be 1-100. Ordering is deterministic by vendor code, then UUID. An out-of-range page returns an empty `items` list, retaining the total. The count and items are read in one repeatable-read snapshot.

### Approve a payout

Copy an actual UUID from the calculate/list response:

```sh
PAYOUT_ID='<uuid-from-calculate-or-list>'
curl -sS -X POST "$BASE_URL/payouts/$PAYOUT_ID/approve"
```

This returns the payout object with `status: "APPROVED"`. Only `DRAFT -> APPROVED` is permitted.

If additional shipments were accepted after that DRAFT was calculated, approval returns **409** with an instruction to recalculate the week first. Recalculation refreshes the amount while retaining the payout ID; approval then succeeds. This prevents approving an outdated amount that omits already-accepted shipments.

### Mark a payout sent

```sh
curl -sS -X POST "$BASE_URL/payouts/$PAYOUT_ID/send" \
  -H 'Idempotency-Key: sample-send-2026-W47-V001'
```

This returns the payout object with `status: "SENT"`. Only `APPROVED -> SENT` is permitted. The header is optional; this is also valid:

```sh
curl -sS -X POST "$BASE_URL/payouts/$PAYOUT_ID/send"
```

Use the last command with a different, still-approved payout: sending the same payout again without a matching saved key is a conflict.

The state machine is strictly:

```text
DRAFT -> APPROVED -> SENT
```

No reverse, skipped, or repeated transition succeeds. In particular, sending a draft payout, approving twice, or sending twice without an exact idempotent replay returns 409.

**Idempotency policy:** keys are global to the send operation, case-sensitive, and limited to 200 visible ASCII characters with no spaces. Repeating the same successful send with the same key and payout returns the original 200 response without a second state change. Reusing the key for another payout returns 409. A key is stored only after a successful send, in the same transaction as the status change. Failed sends do not consume it. A new key on an already-sent payout is still an invalid transition.

**Scope:** `SENT` is a durable workflow state in this exercise. There is no bank/payment-provider integration and no real money transfer. A production payment integration would need an outbox, provider idempotency, reconciliation, and explicit handling of provider timeouts.

### Health

```sh
curl -sS "$BASE_URL/health/live"
curl -sS "$BASE_URL/health/ready"
```

Liveness reports that the process can serve requests. Readiness checks the PostgreSQL connection and returns 503 if it is unavailable. The application binary also supports `-healthcheck` for its container probe.

### Errors

Errors use a consistent object: `{"error":{"code":"...","message":"..."}}`. Internal database/stack details are logged server-side rather than sent to clients.

| HTTP status | Meaning |
| --- | --- |
| 400 | Invalid week, pagination, UUID syntax, idempotency header, upload, or other bad input |
| 404 | Well-formed payout UUID does not exist |
| 409 | Invalid workflow transition, outdated DRAFT requiring recalculation, or idempotency key belongs to another payout |
| 500 | Unexpected failure; the affected mutation transaction is rolled back |

Row-level CSV validation failures are represented in a successful upload report, not as a request-wide 400.

## Calculation and rounding

For `n` shipments and `h` shipments weighing strictly more than 5 kg:

```text
slab      = min(n, 500) * 12.00 + max(n - 500, 0) * 10.00
surcharge = h * 2.00
gross     = slab + surcharge
tds       = round_half_up(gross * 0.02, 2)
net       = gross - tds
```

These are **incremental slabs**, so the first 500 shipments always retain the 12.00 rate, even when a vendor has more than 500 shipments. Surcharge is per qualifying shipment, not per kilogram. All shipment statuses are implicit: the CSV represents delivered shipments and contains no separate delivery-state field.

The backend stores monetary totals as `BIGINT` paise and uses checked integer arithmetic, including half-up tax rounding. API money is serialized as two-decimal strings, such as `"124.40"`, to preserve scale and avoid JavaScript floating-point precision loss. Exact shipment weights use decimal validation and PostgreSQL `NUMERIC`; float approximations never decide the surcharge boundary.

Assignment worked example: 520 shipments, 10 heavy -> gross **6220.00**, TDS **124.40**, net **6095.60**. Domain tests also cover 0, 1, 499, 500, and 501 shipments; all-heavy inputs; invalid counts; and overflow boundaries.

## Architecture and decisions

```text
React / TypeScript / Tailwind
             |
        HTTP handlers       route/query/file handling; HTTP error mapping
             |
          service           CSV validation; business orchestration
             |
         repository         parameterized PostgreSQL SQL; transactions
             |
         PostgreSQL

domain: pure week parsing, money calculation, payout model, state machine
```

Handlers do not issue SQL or access the database directly. Repository and service boundaries allow business behavior to be tested without HTTP or a database. Pure domain calculations have no external dependencies.

- Database uniqueness enforces global shipment IDs, one payout per vendor/week, and one successful use of a send key.
- Shipment batches, week calculations, and status changes use database transactions. A transaction-scoped PostgreSQL advisory lock serializes mutations so uploads, recalculations, approvals, and sends have a consistent ordering. It is a deliberately simple correctness-first choice for this assignment, rather than an attempt to maximize write throughput.
- Status transitions also lock their payout row. This complements database constraints and prevents competing requests from independently advancing the same payout.
- Read-only payout lists use MVCC and a repeatable-read transaction; they do not take the mutation advisory lock.
- Requests are bounded, SQL is parameterized, and the runtime container uses a nonroot user. The exercise does not add an authentication system or client-side-only approval authorization.
- The UI presents upload errors and duplicates, loading/empty/failure states, pagination, workflow state, and action results. The server remains authoritative for every transition.
- Financial overview cards show **Total net payout**, **Sent amount**, and **Remaining payable** for the current page. Remaining payable includes DRAFT and APPROVED payouts; it decreases only after a successful SENT transition. Exact integer-paise totals are refreshed from the server after actions. The vendor count covers the selected week; the draft count is page-scoped.

## Tests and local development

### Backend

Install Go 1.26+ and run:

```sh
go test ./...
go vet ./...
```

Run the race detector on a supported Go/CGO environment, such as Linux CI:

```sh
go test -race ./...
```

Windows race builds may require a supported C toolchain and `CGO_ENABLED=1`; a machine without these prerequisites should run the normal tests instead of reporting a race result it did not obtain.

### PostgreSQL repository integration tests

Use a dedicated PostgreSQL test database and an account permitted to create schemas:

```sh
TEST_DATABASE_URL='postgres://payout:payout_local_only@127.0.0.1:5432/vendor_payout_test?sslmode=disable' \
  go test ./internal/repository -count=1 -v
```

In Windows PowerShell:

```powershell
$env:TEST_DATABASE_URL='postgres://payout:payout_local_only@127.0.0.1:5432/vendor_payout_test?sslmode=disable'
go test ./internal/repository -count=1 -v
```

Each integration test creates its own randomly named `payout_it_...` schema, verifies its search path, and removes only that schema during cleanup. Public tables are not truncated, migrated, or dropped by these tests. The groups cover real PostgreSQL behavior, including transaction rollback, duplicate ingestion, recalculation, stale approvals, concurrent transitions, and send idempotency. Without `TEST_DATABASE_URL`, the database integration tests explicitly skip; a skipped run is not evidence of database verification.

### Run the application without Docker

To run Go directly, use a reachable PostgreSQL database. The Compose database is intentionally not published to the host. For a separate local PostgreSQL instance, a typical environment is:

```sh
export DATABASE_URL='postgres://payout:payout_local_only@127.0.0.1:5432/vendor_payout?sslmode=disable'
export APP_ADDR=':8080'
export STATIC_DIR='./web/dist'
go run ./cmd/server
```

For Windows PowerShell:

```powershell
$env:DATABASE_URL='postgres://payout:payout_local_only@127.0.0.1:5432/vendor_payout?sslmode=disable'
$env:APP_ADDR=':8080'
$env:STATIC_DIR='./web/dist'
go run ./cmd/server
```

Create that database/user first. The application installs its embedded schema, not PostgreSQL itself.

### Frontend

Install Node 22+, then:

```sh
cd web
npm ci
npm test
npm run build
```

For interactive development, keep the Go API running at port 8080 and run `npm run dev` inside `web`. Vite proxies `/api` requests to `http://localhost:8080`; `API_PROXY_TARGET` can override that target. The production build is served by Go and needs no permissive cross-origin configuration.

### HTTP acceptance checks

With Python 3.10+ and the stack running against a fresh, isolated test database (the script uses only Python's standard library):

```sh
python scripts/verify_api.py --base-url http://localhost:8080
```

This suite uploads test shipments and performs calculations and state transitions, so use a test database rather than data you need to preserve. Its 20 named check groups verify business responses in addition to HTTP success, including malformed CSV, NUL row rejection, exact weight boundaries, ISO years, stale approvals, idempotency and concurrent requests. The recorded HTTP run is in `docs/acceptance-results.txt`; it is not a Docker execution claim. Domain fuzzing can also be run independently:

```sh
go test ./internal/domain -run '^$' -fuzz '^FuzzCalculateAmounts$' -fuzztime=5s
```

Tests cover the slab and surcharge boundaries, ISO-year transitions, exact decimal comparisons, partial CSV success, duplicates, invalid transitions, and idempotent sends. Commands above are reproducible verification instructions; they are not a claim that Docker, the race detector, or every environment was executed during authoring.

### Continuous integration

[The GitHub Actions workflow](.github/workflows/ci.yml) runs Linux Go race tests with an isolated PostgreSQL service, `go vet`, and Node 22 frontend installation/tests/build/audit. A separate job builds a fresh Compose stack, waits for readiness, checks the compiled frontend, runs the same HTTP acceptance script, and always removes its disposable stack and volumes. [The baseline CI run](https://github.com/Rahulrao0375/vendor-payout-assignment/actions/runs/46171290951) passed both jobs, including the fresh Docker stack and Linux race tests. Each subsequent source push triggers a new run.

## If volume grows to 10 lakh shipments per week

At one million shipments per week, keep the exact-money and immutable-finalization rules but replace synchronous request-sized ingestion with staged files, asynchronous jobs, and PostgreSQL `COPY` into a staging table followed by set-based validation/deduplication. Partition shipments by delivery date, retain indexed week/vendor access, batch the vendor aggregates, and move from a global mutation lock to consistent per-week/per-vendor locking plus row locks. Use keyset pagination for deep result sets, job progress for long calculations, and measured query/lock/latency/error metrics to guide capacity planning. If actual payments are added, use an outbox and provider-level idempotency/reconciliation before parallelizing payment execution.
