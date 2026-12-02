# Optional public demo on Render

The repository includes `render.yaml` to deploy the existing Docker image and a separate PostgreSQL 17 database. The React interface and Go REST API share one HTTPS origin. Local Docker Compose remains the assignment's reproducible setup.

## Current live demo

**https://clearledger-vendor-payout.onrender.com/**

The deployment was verified on **1 December 2026** using 20 live checks, including public health and asset requests, CSV validation, exact money calculations, approval/send transitions, idempotent replay, invalid repeated-send rejection and duplicate-safe re-upload. A separate browser session confirmed that the dashboard loads without GitHub or Render authentication.

On **2 December 2026**, the default was expanded to **2026-W48** (23-29 November): **10,000 CSV rows, 9,500 accepted, 0 duplicates and 500 rejected**, across 20 synthetic vendors. The exact API response is recorded in `web/src/data/demo-import.json`; the downloadable file is `web/public/demo_10000.csv`. The initial report is explicitly labelled as a recorded sample import. Selecting or uploading a visitor's file clears/replaces it normally.

All 20 vendors' amounts, all 500 physical error-row numbers, two-page pagination and a duplicate-safe replay were verified live. DEMO01 has 675 shipments to exercise the beyond-500 tier; DEMO02 has 275, and the remaining 18 vendors have 475 each. At setup, two sample payouts were `SENT`, one was `APPROVED`, and 17 were `DRAFT`. Existing data in other weeks was retained, including the smaller V001/V002 example in **2026-W49**. Visitors share the same database and can change these states.

`VITE_DEMO_PREVIEW=true` enables the hosted preview during the Docker frontend build. Render supplies this non-secret setting as a build argument. Local Docker Compose defaults to normal mode, without a preloaded report or forced week. The recorded report is a historical API result, not a count of the visitor's current upload or a global upload-history feature.

## Deploy

1. Sign in at https://dashboard.render.com/ and connect the GitHub account that owns this repository. Grant Render access to `vendor-payout-assignment` when prompted; the repository can remain private.
2. Choose **New > Blueprint**, select this repository and its `main` branch, and use `render.yaml` from the repository root.
3. Review the resources: one **Free** web service and one **Free** PostgreSQL database, both in Singapore. The database connection string is supplied by Render; no credentials need to be committed. If the account has used its free database allowance, resolve that in the dashboard before deploying; this configuration does not authorize a paid upgrade.
4. Deploy the Blueprint. Wait until the database is available and the web service reports **Live**. The server applies its embedded migrations on startup.
5. Open the web service's actual `https://...onrender.com` URL from the dashboard. Copy the assigned URL rather than assuming a particular hostname is available.

The app listens on all interfaces on port `10000`. Render forwards HTTPS requests to that port and checks `/health/ready`. The database accepts internal connections only. Automatic application redeploys are disabled; use a manual deploy after reviewing later code changes.

For a newly created database, import `web/public/demo_10000.csv` through `/shipments/upload` and calculate **2026-W48** before enabling the hosted preview. Re-importing the seeded CSV returns **0 inserted, 9,500 duplicates and 500 errors**; it does not insert/pay the valid shipments twice. The recorded first-import report retains its original 9,500 accepted count.

## Verify before sharing

1. Open `/health/ready` on the assigned URL and confirm HTTP 200 with `{"status":"ready"}`.
2. Open the homepage and confirm the dashboard loads.
3. Select **2026-W47**, upload `samples/assignment.csv`, and calculate payouts. On an empty demo database, expect three inserted shipments, one rejected row, and two vendor payouts.
4. Confirm V001 has net `25.48` and V002 has net `11.76`. Approve and mark V001 sent to verify the workflow and remaining payable.
5. Open the URL in a signed-out browser to confirm a reviewer can reach the demo without repository access.

Keep shared demo data synthetic: this assignment has no login or per-reviewer isolation. Visitors share the same demo database and can upload records and change payout workflow states. Marking a payout sent records a workflow state; it transfers no money. Retain the private source repository and Docker instructions for code review.

## Free-tier lifetime

According to [Render's free-instance documentation](https://render.com/docs/free), a free web service sleeps after 15 minutes without inbound traffic and can take about one minute to wake. Free PostgreSQL expires 30 days after creation. Check the dashboard's current limits before deployment and keep this demo's review window in mind. The current verified URL is listed at the top of this document.
