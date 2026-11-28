package service

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/rahulyadav/vendor-payout/internal/domain"
)

type stubRepository struct {
	shipments     []domain.Shipment
	insertErr     error
	calls         int
	transitionErr error
	lastID        string
	lastWeek      domain.Week
}

func (r *stubRepository) InsertShipments(_ context.Context, s []domain.Shipment) (domain.InsertResult, error) {
	r.calls++
	r.shipments = s
	return domain.InsertResult{Inserted: len(s), Errors: []domain.RowError{}}, r.insertErr
}
func (r *stubRepository) Calculate(_ context.Context, w domain.Week) ([]domain.Payout, error) {
	r.lastWeek = w
	return []domain.Payout{}, nil
}
func (r *stubRepository) List(_ context.Context, w domain.Week, p, n int) (domain.PayoutPage, error) {
	r.lastWeek = w
	return domain.PayoutPage{Items: []domain.Payout{}, Page: p, PageSize: n}, nil
}
func (r *stubRepository) Transition(_ context.Context, id, action, key string) (domain.Payout, bool, error) {
	r.lastID = id
	return domain.Payout{ID: id}, false, r.transitionErr
}
func (r *stubRepository) Ping(context.Context) error { return nil }

const header = "vendor_code,shipment_id,delivered_at,weight_kg\n"

func TestUploadPartialRowsAndPhysicalLineNumbers(t *testing.T) {
	repo := &stubRepository{}
	svc := New(repo)
	csv := header + "V1,S1,2026-11-16,1\n\"V\n2\",S2,2026-11-17,5\nV3,S3,2026-13-01,3\n"
	got, err := svc.Upload(context.Background(), strings.NewReader(csv))
	if err != nil {
		t.Fatal(err)
	}
	if got.TotalRows != 3 || got.Inserted != 2 || got.Duplicates != 0 || len(got.Errors) != 1 || got.Errors[0].Row != 5 || got.Errors[0].Reason != "invalid delivered_at" {
		t.Fatalf("unexpected report: %+v", got)
	}
	if len(repo.shipments) != 2 || repo.shipments[1].Row != 3 {
		t.Fatalf("wrong accepted physical rows: %+v", repo.shipments)
	}
}

func TestUploadHeaderAndStructure(t *testing.T) {
	tests := []struct {
		name, input string
		wantErr     bool
		inserted    int
	}{
		{"empty", "", true, 0},
		{"missing", "vendor_code,shipment_id,delivered_at\n", true, 0},
		{"extra", header[:len(header)-1] + ",extra\n", true, 0},
		{"duplicate", "vendor_code,shipment_id,delivered_at,delivered_at\n", true, 0},
		{"unknown", "vendor_code,shipment_id,delivered_at,pounds\n", true, 0},
		{"header only", header, false, 0},
		{"BOM and reorder", "\ufeffweight_kg,delivered_at,shipment_id,vendor_code\n 5.0000001 ,2026-11-16, ID1 , V1 \n", false, 1},
		{"CRLF", strings.ReplaceAll(header+"V1,S1,2026-11-16,1\n", "\n", "\r\n"), false, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := &stubRepository{}
			result, err := New(repo).Upload(context.Background(), strings.NewReader(tt.input))
			var inputErr *InputError
			if tt.wantErr {
				if !errors.As(err, &inputErr) {
					t.Fatalf("expected input error, got %v", err)
				}
				if repo.calls != 0 {
					t.Fatal("invalid header reached persistence")
				}
				return
			}
			if err != nil || result.Inserted != tt.inserted {
				t.Fatalf("result=%+v err=%v", result, err)
			}
			if tt.name == "BOM and reorder" && (repo.shipments[0].VendorCode != "V1" || repo.shipments[0].ShipmentID != "ID1" || repo.shipments[0].WeightKG != "5.0000001") {
				t.Fatalf("normalization lost precision: %+v", repo.shipments)
			}
		})
	}
}

func TestValidateRow(t *testing.T) {
	positions := map[string]int{"vendor_code": 0, "shipment_id": 1, "delivered_at": 2, "weight_kg": 3}
	valid := []string{"V1", "S1", "2026-11-16", "1"}
	tests := []struct {
		name  string
		index int
		value string
		valid bool
	}{
		{"missing vendor", 0, " ", false}, {"long vendor", 0, strings.Repeat("x", 129), false}, {"unicode vendor", 0, "供应商", true},
		{"NUL vendor", 0, "V\x00bad", false}, {"NUL id", 1, "S\x00bad", false}, {"invalid UTF8", 0, string([]byte{0xff}), false},
		{"missing id", 1, "", false}, {"long id", 1, strings.Repeat("x", 129), false},
		{"month13", 2, "2026-13-01", false}, {"no leading zero", 2, "2026-1-01", false}, {"leap invalid", 2, "2025-02-29", false}, {"leap valid", 2, "2024-02-29", true}, {"zero year", 2, "0000-01-01", false},
		{"empty weight", 3, "", false}, {"zero", 3, "0.0000", false}, {"negative", 3, "-1", false}, {"NaN", 3, "NaN", false}, {"infinity", 3, "Infinity", false}, {"exponent", 3, "1e3", false},
		{"positive sign", 3, "+1", false}, {"long weight", 3, strings.Repeat("1", 257), false}, {"fraction", 3, ".5", true}, {"trailing decimal", 3, "5.", true}, {"precise threshold", 3, "5.000000000000000000000001", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			row := append([]string{}, valid...)
			row[tt.index] = tt.value
			shipment, reason := validateRow(row, positions, 9)
			if (reason == "") != tt.valid {
				t.Fatalf("valid=%t reason=%q", tt.valid, reason)
			}
			if tt.valid && shipment.Row != 9 {
				t.Fatal("source row lost")
			}
		})
	}
	if _, reason := validateRow(valid[:3], positions, 2); reason != "expected 4 columns" {
		t.Fatal(reason)
	}
}

func TestUploadMalformedCSVKeepsValidPrefix(t *testing.T) {
	repo := &stubRepository{}
	got, err := New(repo).Upload(context.Background(), strings.NewReader(header+"V1,S1,2026-11-16,1\nV\"bad,S2,2026-11-16,1\nV3,S3,2026-11-16,1\n"))
	if err != nil || got.Inserted != 2 || len(got.Errors) != 1 || got.Errors[0].Row != 3 {
		t.Fatalf("report=%+v err=%v", got, err)
	}
}

func TestUploadPersistenceFailureAndCancellation(t *testing.T) {
	boom := errors.New("database unavailable")
	repo := &stubRepository{insertErr: boom}
	got, err := New(repo).Upload(context.Background(), strings.NewReader(header+"V1,S1,2026-11-16,1\n"))
	if !errors.Is(err, boom) || got.Inserted != 0 {
		t.Fatalf("must not acknowledge uncommitted rows: %+v %v", got, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	repo = &stubRepository{}
	_, err = New(repo).Upload(ctx, strings.NewReader(header+"V1,S1,2026-11-16,1\n"))
	if !errors.Is(err, context.Canceled) || repo.calls != 0 {
		t.Fatalf("cancellation not propagated: %v", err)
	}
}

func TestWeekPaginationAndTransitionValidation(t *testing.T) {
	repo := &stubRepository{}
	svc := New(repo)
	ctx := context.Background()
	if _, err := svc.Calculate(ctx, "2021-W53"); err == nil {
		t.Fatal("nonexistent week accepted")
	}
	if _, err := svc.Calculate(ctx, "2020-W53"); err != nil || repo.lastWeek.Start.Format("2006-01-02") != "2020-12-28" {
		t.Fatal("ISO year boundary lost", err)
	}
	for _, input := range [][2]int{{0, 20}, {-1, 20}, {1000000001, 20}, {1, 0}, {1, 101}} {
		if _, err := svc.List(ctx, "2026-W47", input[0], input[1]); err == nil {
			t.Fatalf("accepted pagination %v", input)
		}
	}
	if _, err := svc.List(ctx, "", 1, 20); err == nil {
		t.Fatal("missing week accepted")
	}
	if page, err := svc.List(ctx, "2026-W47", 1, 20); err != nil || page.PageSize != 20 {
		t.Fatal(err, page)
	}
	id := "7a8b39f3-f9c8-4310-bd6b-f8ce5c86ea83"
	for _, input := range [][3]string{{"bad", "send", ""}, {id, "send", "has spaces"}, {id, "send", strings.Repeat("x", 201)}, {id, "wrong", ""}} {
		if _, _, err := svc.Transition(ctx, input[0], input[1], input[2]); err == nil {
			t.Fatalf("accepted invalid transition request %v", input)
		}
	}
	if _, _, err := svc.Transition(ctx, strings.ToUpper(id), "approve", ""); err != nil || repo.lastID != id {
		t.Fatalf("UUID not canonicalized: %v", err)
	}
	repo.transitionErr = domain.ErrInvalidTransition
	if _, _, err := svc.Transition(ctx, id, "send", ""); !errors.Is(err, domain.ErrInvalidTransition) {
		t.Fatal(err)
	}
}
