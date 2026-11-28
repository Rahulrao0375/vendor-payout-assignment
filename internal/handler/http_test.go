package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rahulyadav/vendor-payout/internal/domain"
	"github.com/rahulyadav/vendor-payout/internal/service"
)

type repoStub struct {
	err      error
	readyErr error
	replay   bool
}

func (r *repoStub) InsertShipments(_ context.Context, s []domain.Shipment) (domain.InsertResult, error) {
	return domain.InsertResult{Inserted: len(s), Errors: []domain.RowError{}}, r.err
}
func (r *repoStub) Calculate(context.Context, domain.Week) ([]domain.Payout, error) {
	return []domain.Payout{}, r.err
}
func (r *repoStub) List(_ context.Context, _ domain.Week, p, n int) (domain.PayoutPage, error) {
	return domain.PayoutPage{Items: []domain.Payout{}, Page: p, PageSize: n}, r.err
}
func (r *repoStub) Transition(_ context.Context, id, action, key string) (domain.Payout, bool, error) {
	return domain.Payout{ID: id, Status: domain.StatusSent}, r.replay, r.err
}
func (r *repoStub) Ping(context.Context) error { return r.readyErr }

func TestHTTPStatusMappingAndInputValidation(t *testing.T) {
	id := "7a8b39f3-f9c8-4310-bd6b-f8ce5c86ea83"
	tests := []struct {
		name, method, path string
		err                error
		status             int
		code               string
	}{
		{"list", http.MethodGet, "/payouts?week=2026-W47", nil, 200, ""},
		{"alias", http.MethodGet, "/api/payouts?week=2026-W47", nil, 200, ""},
		{"missing week", http.MethodGet, "/payouts", nil, 400, "invalid_input"},
		{"bad week", http.MethodPost, "/payouts/calculate?week=2021-W53", nil, 400, "invalid_input"},
		{"page not integer", http.MethodGet, "/payouts?week=2026-W47&page=x", nil, 400, "invalid_input"},
		{"bad size", http.MethodGet, "/payouts?week=2026-W47&page_size=101", nil, 400, "invalid_input"},
		{"bad UUID", http.MethodPost, "/payouts/not-uuid/send", nil, 400, "invalid_input"},
		{"missing resource", http.MethodPost, "/payouts/" + id + "/approve", domain.ErrNotFound, 404, "not_found"},
		{"state conflict", http.MethodPost, "/payouts/" + id + "/send", domain.ErrInvalidTransition, 409, "invalid_transition"},
		{"stale draft", http.MethodPost, "/payouts/" + id + "/approve", domain.ErrStalePayout, 409, "stale_payout"},
		{"key conflict", http.MethodPost, "/payouts/" + id + "/send", domain.ErrKeyConflict, 409, "idempotency_conflict"},
		{"unexpected", http.MethodPost, "/payouts/calculate?week=2026-W47", errors.New("secret database detail swordfish"), 500, "internal_error"},
		{"unknown API", http.MethodGet, "/api/no-such-endpoint", nil, 404, "http_error"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := New(service.New(&repoStub{err: tt.err}), slog.New(slog.NewTextHandler(io.Discard, nil)), "")
			rec := httptest.NewRecorder()
			e.ServeHTTP(rec, httptest.NewRequest(tt.method, tt.path, nil))
			if rec.Code != tt.status {
				t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
			}
			if !strings.Contains(rec.Header().Get("Content-Type"), "application/json") {
				t.Fatal("response is not JSON")
			}
			if strings.Contains(rec.Body.String(), "swordfish") {
				t.Fatal("internal error leaked")
			}
			if tt.code != "" {
				var body struct {
					Error struct {
						Code string `json:"code"`
					} `json:"error"`
				}
				if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || body.Error.Code != tt.code {
					t.Fatal("wrong error envelope", rec.Body.String())
				}
			}
		})
	}
}

func TestUploadPartialResponseAndMissingFile(t *testing.T) {
	e := New(service.New(&repoStub{}), slog.New(slog.NewTextHandler(io.Discard, nil)), "")
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	file, err := writer.CreateFormFile("file", "shipments.csv")
	if err != nil {
		t.Fatal(err)
	}
	io.WriteString(file, "vendor_code,shipment_id,delivered_at,weight_kg\nV1,S1,2026-11-16,1\nV1,S2,invalid,2\n")
	writer.Close()
	req := httptest.NewRequest(http.MethodPost, "/shipments/upload", &body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)
	var result domain.UploadResult
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &result) != nil || result.Inserted != 1 || len(result.Errors) != 1 || result.Errors[0].Row != 3 {
		t.Fatalf("response=%d %s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	e.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/shipments/upload", nil))
	if rec.Code != 400 {
		t.Fatal(rec.Code)
	}
	var empty bytes.Buffer
	w := multipart.NewWriter(&empty)
	w.WriteField("not_a_file", "test")
	w.Close()
	req = httptest.NewRequest(http.MethodPost, "/shipments/upload", &empty)
	req.Header.Set("Content-Type", w.FormDataContentType())
	rec = httptest.NewRecorder()
	e.ServeHTTP(rec, req)
	if rec.Code != 400 {
		t.Fatal(rec.Code)
	}
}

func TestSendReplayHeaderAndHealth(t *testing.T) {
	repo := &repoStub{replay: true}
	e := New(service.New(repo), slog.New(slog.NewTextHandler(io.Discard, nil)), "")
	req := httptest.NewRequest(http.MethodPost, "/api/payouts/7a8b39f3-f9c8-4310-bd6b-f8ce5c86ea83/send", nil)
	req.Header.Set("Idempotency-Key", "retry-key")
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)
	if rec.Code != 200 || rec.Header().Get("Idempotency-Replayed") != "true" {
		t.Fatal(rec.Code, rec.Header())
	}
	for _, path := range []string{"/health/live", "/health/ready"} {
		rec = httptest.NewRecorder()
		e.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != 200 {
			t.Fatal(path, rec.Code)
		}
	}
	repo.readyErr = errors.New("offline")
	rec = httptest.NewRecorder()
	e.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/health/ready", nil))
	if rec.Code != 503 {
		t.Fatal(rec.Code)
	}
}

func TestStaticFrontendDoesNotSwallowAPIErrors(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("<html>payout-ui</html>"), 0600); err != nil {
		t.Fatal(err)
	}
	e := New(service.New(&repoStub{}), slog.New(slog.NewTextHandler(io.Discard, nil)), dir)
	for _, path := range []string{"/", "/dashboard"} {
		rec := httptest.NewRecorder()
		e.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != 200 || !strings.Contains(rec.Body.String(), "payout-ui") {
			t.Fatal(path, rec.Code)
		}
	}
	for _, path := range []string{"/api/unknown", "/payouts/unknown", "/health/unknown", "/missing.js"} {
		rec := httptest.NewRecorder()
		e.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != 404 {
			t.Fatal(path, rec.Code)
		}
	}
}
