// Package repository owns all persistence and transaction boundaries.
package repository

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/rahulyadav/vendor-payout/internal/domain"
)

//go:embed migrations/001_initial.sql
var initialSchema string

// All mutations take this transaction-scoped lock. This deliberate small-service
// tradeoff gives uploads, calculations and finalization one consistent ordering.
// Read-only requests use MVCC and do not wait on this application lock.
const mutationLock int64 = 734802961

type Postgres struct{ pool *pgxpool.Pool }

func Open(ctx context.Context, dsn string) (*Postgres, error) {
	config, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, fmt.Errorf("parse database config: %w", err)
	}
	config.MaxConns = 10
	config.MinConns = 1
	config.MaxConnLifetime = 30 * time.Minute
	config.ConnConfig.RuntimeParams["timezone"] = "UTC"
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		return nil, fmt.Errorf("open database: %w", err)
	}
	if err = pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("ping database: %w", err)
	}
	return &Postgres{pool: pool}, nil
}

func (p *Postgres) Close()                         { p.pool.Close() }
func (p *Postgres) Ping(ctx context.Context) error { return p.pool.Ping(ctx) }

func (p *Postgres) Migrate(ctx context.Context) error {
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", mutationLock); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, initialSchema); err != nil {
		return fmt.Errorf("apply initial schema: %w", err)
	}
	return tx.Commit(ctx)
}

func (p *Postgres) beginMutation(ctx context.Context) (pgx.Tx, error) {
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	if _, err = tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", mutationLock); err != nil {
		tx.Rollback(ctx)
		return nil, err
	}
	return tx, nil
}

func (p *Postgres) InsertShipments(ctx context.Context, shipments []domain.Shipment) (domain.InsertResult, error) {
	result := domain.InsertResult{Errors: []domain.RowError{}}
	if len(shipments) == 0 {
		return result, nil
	}
	tx, err := p.beginMutation(ctx)
	if err != nil {
		return result, err
	}
	defer tx.Rollback(ctx)
	ids, vendors, weeks := make([]string, 0, len(shipments)), make([]string, 0, len(shipments)), make([]string, 0, len(shipments))
	for _, s := range shipments {
		ids = append(ids, s.ShipmentID)
		vendors = append(vendors, s.VendorCode)
		y, w := s.DeliveredAt.ISOWeek()
		weeks = append(weeks, fmt.Sprintf("%04d-W%02d", y, w))
	}
	rows, err := tx.Query(ctx, "SELECT shipment_id FROM shipments WHERE shipment_id = ANY($1::text[])", ids)
	if err != nil {
		return result, err
	}
	seen := make(map[string]bool, len(ids))
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			rows.Close()
			return result, err
		}
		seen[id] = true
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return result, err
	}
	rows, err = tx.Query(ctx, "SELECT vendor_code,week FROM payouts WHERE status <> 'DRAFT' AND vendor_code = ANY($1::text[]) AND week = ANY($2::text[])", vendors, weeks)
	if err != nil {
		return result, err
	}
	type vendorWeek struct{ vendor, week string }
	frozen := map[vendorWeek]bool{}
	for rows.Next() {
		var v, w string
		if err = rows.Scan(&v, &w); err != nil {
			rows.Close()
			return result, err
		}
		frozen[vendorWeek{v, w}] = true
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return result, err
	}
	newIDs, newVendors, dates, weights := []string{}, []string{}, []string{}, []string{}
	for i, s := range shipments {
		if seen[s.ShipmentID] {
			result.Duplicates++
			continue
		}
		if frozen[vendorWeek{s.VendorCode, weeks[i]}] {
			result.Errors = append(result.Errors, domain.RowError{Row: s.Row, Reason: "payout already approved or sent for vendor/week"})
			continue
		}
		seen[s.ShipmentID] = true
		newIDs = append(newIDs, s.ShipmentID)
		newVendors = append(newVendors, s.VendorCode)
		dates = append(dates, s.DeliveredAt.Format("2006-01-02"))
		weights = append(weights, s.WeightKG)
	}
	if len(newIDs) > 0 {
		tag, insertErr := tx.Exec(ctx, `INSERT INTO shipments (shipment_id,vendor_code,delivered_at,weight_kg)
			SELECT i.shipment_id,i.vendor_code,i.delivered_at::date,i.weight_kg::numeric
			FROM unnest($1::text[],$2::text[],$3::text[],$4::text[]) AS i(shipment_id,vendor_code,delivered_at,weight_kg)
			ON CONFLICT (shipment_id) DO NOTHING`, newIDs, newVendors, dates, weights)
		if insertErr != nil {
			return result, insertErr
		}
		result.Inserted = int(tag.RowsAffected())
		result.Duplicates += len(newIDs) - result.Inserted
	}
	if err = tx.Commit(ctx); err != nil {
		return domain.InsertResult{}, err
	}
	return result, nil
}

const payoutColumns = "id::text,vendor_code,week,shipment_count,gross_paise,tds_paise,net_paise,status"

type scanner interface{ Scan(...any) error }

func scanPayout(row scanner) (domain.Payout, error) {
	var p domain.Payout
	var gross, tds, net int64
	var status string
	err := row.Scan(&p.ID, &p.VendorCode, &p.Week, &p.ShipmentCount, &gross, &tds, &net, &status)
	if err != nil {
		return p, err
	}
	p.Gross = domain.FormatMoney(gross)
	p.TDS = domain.FormatMoney(tds)
	p.Net = domain.FormatMoney(net)
	p.Status = domain.Status(status)
	return p, nil
}

func (p *Postgres) Calculate(ctx context.Context, week domain.Week) ([]domain.Payout, error) {
	tx, err := p.beginMutation(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	rows, err := tx.Query(ctx, `SELECT vendor_code,count(*),count(*) FILTER (WHERE weight_kg > 5)
		FROM shipments WHERE delivered_at >= $1::date AND delivered_at < $2::date GROUP BY vendor_code ORDER BY vendor_code`, week.Start, week.End)
	if err != nil {
		return nil, err
	}
	type counts struct {
		vendor       string
		total, heavy int64
	}
	stats := []counts{}
	for rows.Next() {
		var s counts
		if err = rows.Scan(&s.vendor, &s.total, &s.heavy); err != nil {
			rows.Close()
			return nil, err
		}
		stats = append(stats, s)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	payouts := make([]domain.Payout, 0, len(stats))
	for _, s := range stats {
		amounts, calcErr := domain.CalculateAmounts(s.total, s.heavy)
		if calcErr != nil {
			return nil, calcErr
		}
		result, upsertErr := scanPayout(tx.QueryRow(ctx, `INSERT INTO payouts(id,vendor_code,week,shipment_count,gross_paise,tds_paise,net_paise,status)
			VALUES($1,$2,$3,$4,$5,$6,$7,'DRAFT')
			ON CONFLICT(vendor_code,week) DO UPDATE SET shipment_count=EXCLUDED.shipment_count,gross_paise=EXCLUDED.gross_paise,
			tds_paise=EXCLUDED.tds_paise,net_paise=EXCLUDED.net_paise,updated_at=now()
			WHERE payouts.status='DRAFT' RETURNING `+payoutColumns,
			uuid.NewString(), s.vendor, week.Label, s.total, amounts.GrossPaise, amounts.TDSPaise, amounts.NetPaise))
		if errors.Is(upsertErr, pgx.ErrNoRows) {
			result, upsertErr = scanPayout(tx.QueryRow(ctx, "SELECT "+payoutColumns+" FROM payouts WHERE vendor_code=$1 AND week=$2", s.vendor, week.Label))
		}
		if upsertErr != nil {
			return nil, upsertErr
		}
		payouts = append(payouts, result)
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, err
	}
	return payouts, nil
}

func (p *Postgres) List(ctx context.Context, week domain.Week, pageNumber, pageSize int) (domain.PayoutPage, error) {
	result := domain.PayoutPage{Items: []domain.Payout{}, Page: pageNumber, PageSize: pageSize}
	tx, err := p.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return result, err
	}
	defer tx.Rollback(ctx)
	if err = tx.QueryRow(ctx, "SELECT count(*) FROM payouts WHERE week=$1", week.Label).Scan(&result.Total); err != nil {
		return result, err
	}
	offset := (int64(pageNumber) - 1) * int64(pageSize)
	rows, err := tx.Query(ctx, "SELECT "+payoutColumns+" FROM payouts WHERE week=$1 ORDER BY vendor_code,id LIMIT $2 OFFSET $3", week.Label, pageSize, offset)
	if err != nil {
		return result, err
	}
	for rows.Next() {
		var item domain.Payout
		item, err = scanPayout(rows)
		if err != nil {
			rows.Close()
			return result, err
		}
		result.Items = append(result.Items, item)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return result, err
	}
	if err = tx.Commit(ctx); err != nil {
		return result, err
	}
	return result, nil
}

func (p *Postgres) Transition(ctx context.Context, id, action, key string) (domain.Payout, bool, error) {
	tx, err := p.beginMutation(ctx)
	if err != nil {
		return domain.Payout{}, false, err
	}
	defer tx.Rollback(ctx)
	if action == "send" && key != "" {
		var priorID string
		var raw []byte
		err = tx.QueryRow(ctx, "SELECT payout_id::text,response FROM send_idempotency WHERE key=$1", key).Scan(&priorID, &raw)
		if err == nil {
			if priorID != id {
				return domain.Payout{}, false, domain.ErrKeyConflict
			}
			var prior domain.Payout
			if err = json.Unmarshal(raw, &prior); err != nil {
				return prior, false, err
			}
			if err = tx.Commit(ctx); err != nil {
				return prior, false, err
			}
			return prior, true, nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return domain.Payout{}, false, err
		}
	}
	current, err := scanPayout(tx.QueryRow(ctx, "SELECT "+payoutColumns+" FROM payouts WHERE id=$1 FOR UPDATE", id))
	if errors.Is(err, pgx.ErrNoRows) {
		return current, false, domain.ErrNotFound
	}
	if err != nil {
		return current, false, err
	}
	// Uploads can add shipments after calculation while a payout is still DRAFT.
	// Approval must never silently freeze an outdated financial snapshot.
	if action == "approve" && current.Status == domain.StatusDraft {
		week, weekErr := domain.ParseWeek(current.Week)
		if weekErr != nil {
			return current, false, weekErr
		}
		var count, heavy int64
		err = tx.QueryRow(ctx, `SELECT count(*),count(*) FILTER (WHERE weight_kg > 5) FROM shipments
			WHERE vendor_code=$1 AND delivered_at >= $2::date AND delivered_at < $3::date`, current.VendorCode, week.Start, week.End).Scan(&count, &heavy)
		if err != nil {
			return current, false, err
		}
		amounts, amountErr := domain.CalculateAmounts(count, heavy)
		if amountErr != nil {
			return current, false, amountErr
		}
		if count != current.ShipmentCount || domain.FormatMoney(amounts.GrossPaise) != current.Gross ||
			domain.FormatMoney(amounts.TDSPaise) != current.TDS || domain.FormatMoney(amounts.NetPaise) != current.Net {
			return current, false, domain.ErrStalePayout
		}
	}
	next, err := domain.NextStatus(current.Status, action)
	if err != nil {
		return current, false, err
	}
	if _, err = tx.Exec(ctx, "UPDATE payouts SET status=$2,updated_at=now() WHERE id=$1", id, string(next)); err != nil {
		return current, false, err
	}
	current.Status = next
	if action == "send" && key != "" {
		raw, marshalErr := json.Marshal(current)
		if marshalErr != nil {
			return current, false, marshalErr
		}
		if _, err = tx.Exec(ctx, "INSERT INTO send_idempotency(key,payout_id,response) VALUES($1,$2,$3::jsonb)", key, id, string(raw)); err != nil {
			return current, false, err
		}
	}
	if err = tx.Commit(ctx); err != nil {
		return domain.Payout{}, false, err
	}
	return current, false, nil
}
