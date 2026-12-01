# Optional public demo on Render

The repository includes `render.yaml` to deploy the existing Docker image and a separate PostgreSQL 17 database. The React interface and Go REST API share one HTTPS origin. Local Docker Compose remains the assignment's reproducible setup.

## Current live demo

**https://clearledger-vendor-payout.onrender.com/**

The deployment was verified on **1 December 2026** using 20 live checks, including public health and asset requests, CSV validation, exact money calculations, approval/send transitions, idempotent replay, invalid repeated-send rejection and duplicate-safe re-upload. A separate browser session confirmed that the dashboard loads without GitHub or Render authentication.

The seeded synthetic examples use **2026-W49** (30 November-6 December 2026). At verification, V001 was `SENT` with net `25.48`, and V002 was `DRAFT` with net `11.76`; total net was `37.24`. The shared demo can change when visitors use it. The existing `samples/assignment.csv` remains the separate **2026-W47** walkthrough fixture.

## Deploy

1. Sign in at https://dashboard.render.com/ and connect the GitHub account that owns this repository. Grant Render access to `vendor-payout-assignment` when prompted; the repository can remain private.
2. Choose **New > Blueprint**, select this repository and its `main` branch, and use `render.yaml` from the repository root.
3. Review the resources: one **Free** web service and one **Free** PostgreSQL database, both in Singapore. The database connection string is supplied by Render; no credentials need to be committed. If the account has used its free database allowance, resolve that in the dashboard before deploying; this configuration does not authorize a paid upgrade.
4. Deploy the Blueprint. Wait until the database is available and the web service reports **Live**. The server applies its embedded migrations on startup.
5. Open the web service's actual `https://...onrender.com` URL from the dashboard. Copy the assigned URL rather than assuming a particular hostname is available.

The app listens on all interfaces on port `10000`. Render forwards HTTPS requests to that port and checks `/health/ready`. The database accepts internal connections only. Automatic application redeploys are disabled; use a manual deploy after reviewing later code changes.

## Verify before sharing

1. Open `/health/ready` on the assigned URL and confirm HTTP 200 with `{"status":"ready"}`.
2. Open the homepage and confirm the dashboard loads.
3. Select **2026-W47**, upload `samples/assignment.csv`, and calculate payouts. On an empty demo database, expect three inserted shipments, one rejected row, and two vendor payouts.
4. Confirm V001 has net `25.48` and V002 has net `11.76`. Approve and mark V001 sent to verify the workflow and remaining payable.
5. Open the URL in a signed-out browser to confirm a reviewer can reach the demo without repository access.

Keep shared demo data synthetic: this assignment has no login or per-reviewer isolation. Visitors share the same demo database and can upload records and change payout workflow states. Marking a payout sent records a workflow state; it transfers no money. Retain the private source repository and Docker instructions for code review.

## Free-tier lifetime

According to [Render's free-instance documentation](https://render.com/docs/free), a free web service sleeps after 15 minutes without inbound traffic and can take about one minute to wake. Free PostgreSQL expires 30 days after creation. Check the dashboard's current limits before deployment and keep this demo's review window in mind. The current verified URL is listed at the top of this document.
