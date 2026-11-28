package repository

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/rahulyadav/vendor-payout/internal/domain"
)

// Every integration test owns a random schema. Nothing truncates, migrates, or
// drops public tables, even when TEST_DATABASE_URL points at a nonempty database.
type integrationFixture struct {
	repo *Postgres
	ctx  context.Context
}

func newIntegrationFixture(t *testing.T) integrationFixture {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set TEST_DATABASE_URL to run PostgreSQL integration tests")
	}
	parsed, err := url.Parse(dsn)
	if err != nil || (parsed.Scheme != "postgres" && parsed.Scheme != "postgresql") {
		t.Fatal("TEST_DATABASE_URL must be a postgres:// or postgresql:// URL")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	var random [12]byte
	if _, err := rand.Read(random[:]); err != nil {
		cancel()
		t.Fatal(err)
	}
	schema := "payout_it_" + hex.EncodeToString(random[:])
	admin, err := pgx.Connect(ctx, dsn)
	if err != nil {
		cancel()
		t.Fatalf("connect integration database: %v", err)
	}
	quotedSchema := pgx.Identifier{schema}.Sanitize()
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+quotedSchema); err != nil {
		admin.Close(context.Background())
		cancel()
		t.Fatalf("create owned integration schema: %v", err)
	}
	var repo *Postgres
	t.Cleanup(func() {
		if repo != nil {
			repo.Close()
		}
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cleanupCancel()
		defer cancel()
		defer admin.Close(cleanupCtx)
		// This is intentionally stricter than SQL identifier escaping: cleanup
		// must only ever remove the exact random namespace created above.
		suffix := strings.TrimPrefix(schema, "payout_it_")
		decoded, decodeErr := hex.DecodeString(suffix)
		if schema == "public" || !strings.HasPrefix(schema, "payout_it_") || decodeErr != nil || len(decoded) != len(random) {
			t.Errorf("refusing cleanup of unexpected schema %q", schema)
			return
		}
		if _, err := admin.Exec(cleanupCtx, "DROP SCHEMA "+quotedSchema+" CASCADE"); err != nil {
			t.Errorf("drop owned integration schema %q: %v", schema, err)
		}
	})
	query := parsed.Query()
	query.Set("search_path", schema)
	parsed.RawQuery = query.Encode()
	repo, err = Open(ctx, parsed.String())
	if err != nil {
		t.Fatal(err)
	}
	var activeSchema string
	if err := repo.pool.QueryRow(ctx, "SELECT current_schema()").Scan(&activeSchema); err != nil || activeSchema != schema {
		t.Fatalf("repository search_path is not isolated: schema=%q error=%v", activeSchema, err)
	}
	if err := repo.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	return integrationFixture{repo: repo, ctx: ctx}
}

func integrationShipment(vendor, id, date, weight string) domain.Shipment {
	delivered, err := time.Parse(time.DateOnly, date)
	if err != nil {
		panic(err)
	}
	return domain.Shipment{Row: 2, VendorCode: vendor, ShipmentID: id, DeliveredAt: delivered, WeightKG: weight}
}

func (f integrationFixture) insert(t *testing.T, shipments ...domain.Shipment) {
	t.Helper()
	result, err := f.repo.InsertShipments(f.ctx, shipments)
	if err != nil || result.Inserted != len(shipments) || result.Duplicates != 0 || len(result.Errors) != 0 {
		t.Fatalf("insert fixtures: %+v, %v", result, err)
	}
}

func (f integrationFixture) calculate(t *testing.T, label string) []domain.Payout {
	t.Helper()
	week, err := domain.ParseWeek(label)
	if err != nil {
		t.Fatal(err)
	}
	items, err := f.repo.Calculate(f.ctx, week)
	if err != nil {
		t.Fatal(err)
	}
	return items
}

func (f integrationFixture) storedPayout(t *testing.T, id string) domain.Payout {
	t.Helper()
	item, err := scanPayout(f.repo.pool.QueryRow(f.ctx, "SELECT "+payoutColumns+" FROM payouts WHERE id=$1", id))
	if err != nil {
		t.Fatal(err)
	}
	return item
}

func TestPostgresCalculateRollsBackTheWholeWeek(t *testing.T) {
	f := newIntegrationFixture(t)
	f.insert(t,
		integrationShipment("A_FIRST", "atomic-first", "2026-11-16", "1"),
		integrationShipment("Z_LAST", "atomic-last", "2026-11-16", "1"),
	)
	// Vendor ordering means A_FIRST is inserted before this later vendor fails.
	if _, err := f.repo.pool.Exec(f.ctx, "ALTER TABLE payouts ADD CONSTRAINT injected_calculation_failure CHECK (vendor_code <> 'Z_LAST')"); err != nil {
		t.Fatal(err)
	}
	week, _ := domain.ParseWeek("2026-W47")
	if _, err := f.repo.Calculate(f.ctx, week); err == nil {
		t.Fatal("calculation unexpectedly succeeded despite forced second-vendor failure")
	}
	var count int
	if err := f.repo.pool.QueryRow(f.ctx, "SELECT count(*) FROM payouts").Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Fatalf("week calculation partially committed %d payouts", count)
	}
	if _, err := f.repo.pool.Exec(f.ctx, "ALTER TABLE payouts DROP CONSTRAINT injected_calculation_failure"); err != nil {
		t.Fatal(err)
	}
	if got := f.calculate(t, "2026-W47"); len(got) != 2 {
		t.Fatalf("retry after rollback returned %d payouts; want 2", len(got))
	}
}

func TestPostgresSendRollsBackStatusAndIdempotencyTogether(t *testing.T) {
	f := newIntegrationFixture(t)
	f.insert(t,
		integrationShipment("A", "send-first", "2026-11-16", "1"),
		integrationShipment("B", "send-second", "2026-11-16", "1"),
	)
	items := f.calculate(t, "2026-W47")
	for _, item := range items {
		if _, _, err := f.repo.Transition(f.ctx, item.ID, "approve", ""); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := f.repo.pool.Exec(f.ctx, "ALTER TABLE send_idempotency ADD CONSTRAINT injected_send_failure CHECK (key <> 'force-rollback')"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.repo.Transition(f.ctx, items[0].ID, "send", "force-rollback"); err == nil {
		t.Fatal("send unexpectedly succeeded despite forced idempotency insert failure")
	}
	if got := f.storedPayout(t, items[0].ID); got.Status != domain.StatusApproved {
		t.Fatalf("failed send persisted status %s; want APPROVED", got.Status)
	}
	var count int
	if err := f.repo.pool.QueryRow(f.ctx, "SELECT count(*) FROM send_idempotency").Scan(&count); err != nil || count != 0 {
		t.Fatalf("failed send left %d idempotency rows: %v", count, err)
	}
	if _, err := f.repo.pool.Exec(f.ctx, "ALTER TABLE send_idempotency DROP CONSTRAINT injected_send_failure"); err != nil {
		t.Fatal(err)
	}
	sent, replay, err := f.repo.Transition(f.ctx, items[0].ID, "send", "force-rollback")
	if err != nil || replay || sent.Status != domain.StatusSent {
		t.Fatalf("retry: %+v replay=%v error=%v", sent, replay, err)
	}
	duplicate, replay, err := f.repo.Transition(f.ctx, items[0].ID, "send", "force-rollback")
	if err != nil || !replay || duplicate != sent {
		t.Fatalf("same-key replay differs: %+v replay=%v error=%v; original %+v", duplicate, replay, err, sent)
	}
	if _, _, err := f.repo.Transition(f.ctx, items[1].ID, "send", "force-rollback"); !errors.Is(err, domain.ErrKeyConflict) {
		t.Fatalf("key reuse across payouts: %v; want ErrKeyConflict", err)
	}
	if got := f.storedPayout(t, items[1].ID); got.Status != domain.StatusApproved {
		t.Fatalf("conflicting key changed other payout to %s", got.Status)
	}
	if err := f.repo.pool.QueryRow(f.ctx, "SELECT count(*) FROM send_idempotency").Scan(&count); err != nil || count != 1 {
		t.Fatalf("successful send/replay left %d keys; want 1: %v", count, err)
	}
	if _, _, err := f.repo.Transition(f.ctx, uuid.NewString(), "approve", ""); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("missing payout: %v; want ErrNotFound", err)
	}
}

func TestPostgresExactWeightAndWeekBoundaries(t *testing.T) {
	f := newIntegrationFixture(t)
	f.insert(t,
		integrationShipment("THRESHOLD", "exact-five", "2026-11-16", "5.0000000000000000000000000000"),
		integrationShipment("THRESHOLD", "just-over-five", "2026-11-22", "5.0000000000000000000000000001"),
		integrationShipment("THRESHOLD", "previous-sunday", "2026-11-15", "99"),
		integrationShipment("THRESHOLD", "following-monday", "2026-11-23", "99"),
		integrationShipment("YEAR_END", "iso-monday", "2020-12-28", "1"),
		integrationShipment("YEAR_END", "iso-sunday", "2021-01-03", "6"),
		integrationShipment("YEAR_END", "next-iso-year", "2021-01-04", "99"),
	)
	for _, week := range []string{"2026-W47", "2020-W53"} {
		items := f.calculate(t, week)
		if len(items) != 1 || items[0].ShipmentCount != 2 || items[0].Gross != "26.00" || items[0].TDS != "0.52" || items[0].Net != "25.48" {
			t.Fatalf("%s exact-weight/half-open-week result: %+v", week, items)
		}
		if _, err := uuid.Parse(items[0].ID); err != nil {
			t.Fatalf("public payout ID is not a UUID: %q", items[0].ID)
		}
	}
}

func TestPostgresRecalculateDraftAndFreezeFinalizedPayouts(t *testing.T) {
	f := newIntegrationFixture(t)
	first := integrationShipment("VENDOR", "draft-first", "2026-11-16", "1")
	f.insert(t, first)
	initial := f.calculate(t, "2026-W47")[0]
	f.insert(t, integrationShipment("VENDOR", "draft-second", "2026-11-17", "6"))
	// The root repository guards against approving a stale draft. A refresh
	// follows before the approved/frozen cases below.
	if _, _, err := f.repo.Transition(f.ctx, initial.ID, "approve", ""); !errors.Is(err, domain.ErrStalePayout) {
		t.Fatalf("stale draft error = %v; want ErrStalePayout", err)
	}
	refreshed := f.calculate(t, "2026-W47")[0]
	if refreshed.ID != initial.ID || refreshed.ShipmentCount != 2 || refreshed.Gross != "26.00" || refreshed.Status != domain.StatusDraft {
		t.Fatalf("draft recalculation did not preserve ID/update totals: old %+v new %+v", initial, refreshed)
	}
	approved, _, err := f.repo.Transition(f.ctx, initial.ID, "approve", "")
	if err != nil {
		t.Fatal(err)
	}
	late := integrationShipment("VENDOR", "approved-late", "2026-11-18", "1")
	late.Row = 40
	first.Row = 41
	allowed := integrationShipment("OTHER", "other-vendor", "2026-11-18", "1")
	result, err := f.repo.InsertShipments(f.ctx, []domain.Shipment{late, first, allowed})
	if err != nil || result.Inserted != 1 || result.Duplicates != 1 || len(result.Errors) != 1 || result.Errors[0].Row != 40 {
		t.Fatalf("finalized period upload must reject new row, ignore duplicate, insert other vendor: %+v, %v", result, err)
	}
	items := f.calculate(t, "2026-W47")
	if len(items) != 2 || f.storedPayout(t, initial.ID) != approved {
		t.Fatalf("recalculation changed approved payout: %+v", items)
	}
	sent, _, err := f.repo.Transition(f.ctx, initial.ID, "send", "freeze-test")
	if err != nil {
		t.Fatal(err)
	}
	late.ShipmentID = "sent-late"
	result, err = f.repo.InsertShipments(f.ctx, []domain.Shipment{late})
	if err != nil || result.Inserted != 0 || len(result.Errors) != 1 {
		t.Fatalf("sent period accepted new shipment: %+v, %v", result, err)
	}
	f.calculate(t, "2026-W47")
	if got := f.storedPayout(t, initial.ID); got != sent {
		t.Fatalf("recalculation changed sent payout: old %+v new %+v", sent, got)
	}
}

func TestPostgresConcurrentTransitionsAndIdempotentReplay(t *testing.T) {
	f := newIntegrationFixture(t)
	f.insert(t,
		integrationShipment("A", "race-unkeyed", "2026-11-16", "1"),
		integrationShipment("B", "race-keyed", "2026-11-16", "1"),
	)
	items := f.calculate(t, "2026-W47")
	const requests = 12
	type outcome struct {
		payout domain.Payout
		replay bool
		err    error
	}
	race := func(id, action, key string) []outcome {
		start := make(chan struct{})
		results := make(chan outcome, requests)
		var wait sync.WaitGroup
		for i := 0; i < requests; i++ {
			wait.Add(1)
			go func() {
				defer wait.Done()
				<-start
				payout, replay, err := f.repo.Transition(f.ctx, id, action, key)
				results <- outcome{payout: payout, replay: replay, err: err}
			}()
		}
		close(start)
		wait.Wait()
		close(results)
		all := make([]outcome, 0, requests)
		for result := range results {
			all = append(all, result)
		}
		return all
	}
	for _, action := range []string{"approve", "send"} {
		successes, conflicts := 0, 0
		for _, result := range race(items[0].ID, action, "") {
			switch {
			case result.err == nil:
				successes++
				if result.replay {
					t.Error("unkeyed transition reported a replay")
				}
			case errors.Is(result.err, domain.ErrInvalidTransition):
				conflicts++
			default:
				t.Errorf("concurrent %s returned unexpected error: %v", action, result.err)
			}
		}
		if successes != 1 || conflicts != requests-1 {
			t.Fatalf("concurrent %s had %d successes and %d conflicts; want 1 and %d", action, successes, conflicts, requests-1)
		}
	}
	if _, _, err := f.repo.Transition(f.ctx, items[1].ID, "approve", ""); err != nil {
		t.Fatal(err)
	}
	originals, replays := 0, 0
	for _, result := range race(items[1].ID, "send", "same-concurrent-key") {
		if result.err != nil || result.payout.Status != domain.StatusSent || result.payout.ID != items[1].ID {
			t.Fatalf("concurrent keyed send: %+v", result)
		}
		if result.replay {
			replays++
		} else {
			originals++
		}
	}
	if originals != 1 || replays != requests-1 {
		t.Fatalf("keyed send had %d originals and %d replays; want 1 and %d", originals, replays, requests-1)
	}
	var keys int
	if err := f.repo.pool.QueryRow(f.ctx, "SELECT count(*) FROM send_idempotency").Scan(&keys); err != nil || keys != 1 {
		t.Fatalf("concurrent replays left %d keys; want 1: %v", keys, err)
	}
}

func TestPostgresListUsesDeterministicPagination(t *testing.T) {
	f := newIntegrationFixture(t)
	f.insert(t,
		integrationShipment("Z", "page-z", "2026-11-16", "1"),
		integrationShipment("A", "page-a", "2026-11-16", "1"),
		integrationShipment("M", "page-m", "2026-11-16", "1"),
	)
	f.calculate(t, "2026-W47")
	week, _ := domain.ParseWeek("2026-W47")
	first, err := f.repo.List(f.ctx, week, 1, 2)
	if err != nil || first.Total != 3 || first.Page != 1 || first.PageSize != 2 || len(first.Items) != 2 || first.Items[0].VendorCode != "A" || first.Items[1].VendorCode != "M" {
		t.Fatalf("first page: %+v, %v", first, err)
	}
	second, err := f.repo.List(f.ctx, week, 2, 2)
	if err != nil || second.Total != 3 || len(second.Items) != 1 || second.Items[0].VendorCode != "Z" {
		t.Fatalf("second page: %+v, %v", second, err)
	}
	empty, err := f.repo.List(f.ctx, week, 99, 2)
	if err != nil || empty.Total != 3 || empty.Items == nil || len(empty.Items) != 0 {
		t.Fatalf("out-of-range page: %+v, %v", empty, err)
	}
}
