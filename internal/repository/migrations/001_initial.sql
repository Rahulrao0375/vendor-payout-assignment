CREATE TABLE IF NOT EXISTS shipments (
    shipment_id TEXT PRIMARY KEY CHECK (char_length(shipment_id) BETWEEN 1 AND 128),
    vendor_code TEXT NOT NULL CHECK (char_length(vendor_code) BETWEEN 1 AND 128),
    delivered_at DATE NOT NULL,
    weight_kg NUMERIC NOT NULL CHECK (weight_kg > 0 AND weight_kg NOT IN ('NaN'::numeric, 'Infinity'::numeric, '-Infinity'::numeric)),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS shipments_delivered_vendor_idx ON shipments(delivered_at, vendor_code)
    INCLUDE (weight_kg);

CREATE TABLE IF NOT EXISTS payouts (
    id UUID PRIMARY KEY,
    vendor_code TEXT NOT NULL,
    week TEXT NOT NULL CHECK (week ~ '^[0-9]{4}-W[0-9]{2}$'),
    shipment_count BIGINT NOT NULL CHECK (shipment_count >= 0),
    gross_paise BIGINT NOT NULL CHECK (gross_paise >= 0),
    tds_paise BIGINT NOT NULL CHECK (tds_paise >= 0 AND tds_paise <= gross_paise),
    net_paise BIGINT NOT NULL CHECK (net_paise = gross_paise - tds_paise),
    status TEXT NOT NULL DEFAULT 'DRAFT' CHECK (status IN ('DRAFT', 'APPROVED', 'SENT')),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (vendor_code, week)
);
CREATE INDEX IF NOT EXISTS payouts_week_vendor_idx ON payouts(week, vendor_code, id);

CREATE TABLE IF NOT EXISTS send_idempotency (
    key TEXT PRIMARY KEY CHECK (octet_length(key) BETWEEN 1 AND 200),
    payout_id UUID NOT NULL REFERENCES payouts(id),
    response JSONB NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
