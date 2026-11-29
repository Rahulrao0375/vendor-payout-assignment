# Frontend verification

Verified on 29 November 2026 with Node.js 24.22.3. The project declares Node.js 22 or newer. Install the exact dependency graph from the committed lockfile:

```sh
npm ci
npm test
npm run build
npm audit
```

Results from the final implementation:

- **26 tests passed** across three test files.
- **TypeScript compilation and the production build passed.**
- **npm audit: 0 known vulnerabilities** in the installed dependency graph at the time checked.
- Production JavaScript: approximately **169 kB uncompressed / 54 kB gzip**.

## What the tests verify

`src/lib/format.test.ts` — six tests:

- Exact INR formatting for the assignment's worked example.
- Decimal totals use integer paise with `BigInt`, avoiding floating-point rounding loss.
- Large amounts retain their paise beyond JavaScript's safe integer range.
- Invalid monetary amounts are rejected rather than displayed as zero.
- ISO week-year boundaries, valid week 53 and invalid week inputs.
- Downloaded sample CSV dates belong to the selected week.

`src/lib/api.test.ts` — four tests:

- Selected week, server pagination and abort signal are forwarded correctly.
- Multipart uploads retain the browser-generated boundary.
- Send requests carry the supplied idempotency key; conflict messages remain actionable.
- Network failures and non-JSON server errors produce safe, readable messages.

`src/App.test.tsx` — sixteen tests:

- Page-scoped total net, sent amount and remaining payable reconcile exactly.
- Approval and failed sends preserve the payable amount; successful sends reduce it once, including after refresh.
- All-sent and empty pages show zero remaining; pagination uses the displayed page's amounts.

- Only the valid next action is shown for DRAFT, APPROVED and SENT payouts.
- Approval refreshes the server's payout state.
- Sending requires confirmation; cancelling performs no mutation.
- Network retries reuse the original idempotency key, including after remount/reload through session storage.
- Keyboard focus stays inside the confirmation dialog, including while a send is pending.
- Partial CSV success displays inserted/duplicate counts and every rejected row with its reason.
- Invalid file extensions are rejected before upload.
- Calculation uses the selected ISO week and handles empty results.
- Server failures expose an explicit retry state.
- Pagination requests the next server page.
- A stale response cannot replace data for a newly selected week.
- State conflicts are shown honestly and trigger a state refresh.

These are frontend unit/component tests with a mocked API boundary. Database atomicity, server-side validation, payout arithmetic and concurrent request correctness are backend responsibilities and must be verified by the backend test suite. The browser's idempotency key is a retry aid; the server's transactional status and idempotency checks provide the actual duplicate-send guarantee.

## Development

```sh
npm run dev
```

The development server proxies `/api` to `http://localhost:8080`. To use another backend, set `API_PROXY_TARGET`, for example:

```sh
API_PROXY_TARGET=http://localhost:18080 npm run dev
```

The production build uses relative `/api` URLs, so it works when served by the Go application without frontend-specific environment variables.
