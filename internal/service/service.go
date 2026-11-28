// Package service validates input and orchestrates business rules, without HTTP.
package service

import (
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"math/big"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/rahulyadav/vendor-payout/internal/domain"
)

const MaxRows = 100000

type InputError struct{ Message string }

func (e *InputError) Error() string { return e.Message }
func invalid(message string) error  { return &InputError{Message: message} }

type Repository interface {
	InsertShipments(context.Context, []domain.Shipment) (domain.InsertResult, error)
	Calculate(context.Context, domain.Week) ([]domain.Payout, error)
	List(context.Context, domain.Week, int, int) (domain.PayoutPage, error)
	Transition(context.Context, string, string, string) (domain.Payout, bool, error)
	Ping(context.Context) error
}

type Service struct{ repo Repository }

func New(repo Repository) *Service                 { return &Service{repo: repo} }
func (s *Service) Ready(ctx context.Context) error { return s.repo.Ping(ctx) }

var decimalPattern = regexp.MustCompile(`^(?:[0-9]+(?:\.[0-9]*)?|\.[0-9]+)$`)

func (s *Service) Upload(ctx context.Context, input io.Reader) (domain.UploadResult, error) {
	result := domain.UploadResult{Errors: []domain.RowError{}}
	r := csv.NewReader(input)
	r.FieldsPerRecord = -1
	headers, err := r.Read()
	if err != nil {
		return result, invalid("CSV must contain a valid header")
	}
	if len(headers) != 4 {
		return result, invalid("CSV header must contain vendor_code, shipment_id, delivered_at, weight_kg exactly once")
	}
	positions := map[string]int{}
	for i, h := range headers {
		if i == 0 {
			h = strings.TrimPrefix(h, "\ufeff")
		}
		h = strings.TrimSpace(h)
		switch h {
		case "vendor_code", "shipment_id", "delivered_at", "weight_kg":
		default:
			return result, invalid("unrecognized CSV header: " + h)
		}
		if _, exists := positions[h]; exists {
			return result, invalid("duplicate CSV header: " + h)
		}
		positions[h] = i
	}
	valid := []domain.Shipment{}
	for {
		if err = ctx.Err(); err != nil {
			return result, err
		}
		record, readErr := r.Read()
		if errors.Is(readErr, io.EOF) {
			break
		}
		result.TotalRows++
		if result.TotalRows > MaxRows {
			return domain.UploadResult{}, invalid("CSV exceeds the 100000-row upload limit; split it into smaller files")
		}
		row := result.TotalRows + 1
		if readErr != nil {
			var parseErr *csv.ParseError
			if errors.As(readErr, &parseErr) {
				row = parseErr.StartLine
				result.Errors = append(result.Errors, domain.RowError{Row: row, Reason: "invalid CSV record: " + parseErr.Err.Error()})
				continue
			}
			return domain.UploadResult{}, invalid("unable to read CSV")
		}
		if len(record) > 0 {
			row, _ = r.FieldPos(0)
		}
		shipment, reason := validateRow(record, positions, row)
		if reason != "" {
			result.Errors = append(result.Errors, domain.RowError{Row: row, Reason: reason})
			continue
		}
		valid = append(valid, shipment)
	}
	inserted, err := s.repo.InsertShipments(ctx, valid)
	if err != nil {
		return domain.UploadResult{}, err
	}
	result.Inserted = inserted.Inserted
	result.Duplicates = inserted.Duplicates
	result.Errors = append(result.Errors, inserted.Errors...)
	sort.SliceStable(result.Errors, func(i, j int) bool { return result.Errors[i].Row < result.Errors[j].Row })
	return result, nil
}

func validateRow(record []string, positions map[string]int, row int) (domain.Shipment, string) {
	s := domain.Shipment{Row: row}
	if len(record) != 4 {
		return s, "expected 4 columns"
	}
	for i := range record {
		record[i] = strings.TrimSpace(record[i])
		if !utf8.ValidString(record[i]) {
			return s, "invalid UTF-8 text"
		}
	}
	s.VendorCode = record[positions["vendor_code"]]
	s.ShipmentID = record[positions["shipment_id"]]
	if s.VendorCode == "" {
		return s, "vendor_code is required"
	}
	if strings.ContainsRune(s.VendorCode, '\x00') {
		return s, "vendor_code must not contain NUL characters"
	}
	if utf8.RuneCountInString(s.VendorCode) > 128 {
		return s, "vendor_code exceeds 128 characters"
	}
	if s.ShipmentID == "" {
		return s, "shipment_id is required"
	}
	if strings.ContainsRune(s.ShipmentID, '\x00') {
		return s, "shipment_id must not contain NUL characters"
	}
	if utf8.RuneCountInString(s.ShipmentID) > 128 {
		return s, "shipment_id exceeds 128 characters"
	}
	date := record[positions["delivered_at"]]
	t, err := time.Parse("2006-01-02", date)
	if err != nil || len(date) != 10 || t.Year() < 1 || t.Format("2006-01-02") != date {
		return s, "invalid delivered_at"
	}
	s.DeliveredAt = t
	weight := record[positions["weight_kg"]]
	if weight == "" {
		return s, "weight_kg is required"
	}
	if len(weight) > 256 || !decimalPattern.MatchString(weight) {
		return s, "invalid weight_kg: expected a positive decimal"
	}
	value, ok := new(big.Rat).SetString(weight)
	if !ok {
		return s, "invalid weight_kg"
	}
	if value.Sign() <= 0 {
		return s, "weight_kg must be greater than 0"
	}
	s.WeightKG = weight
	return s, ""
}

func parseWeek(value string) (domain.Week, error) {
	w, err := domain.ParseWeek(value)
	if err != nil {
		return w, invalid("week must be a valid ISO week, for example 2026-W47")
	}
	return w, nil
}

func (s *Service) Calculate(ctx context.Context, label string) ([]domain.Payout, error) {
	week, err := parseWeek(label)
	if err != nil {
		return nil, err
	}
	return s.repo.Calculate(ctx, week)
}

func (s *Service) List(ctx context.Context, label string, page, pageSize int) (domain.PayoutPage, error) {
	week, err := parseWeek(label)
	if err != nil {
		return domain.PayoutPage{}, err
	}
	if page < 1 || page > 1000000000 {
		return domain.PayoutPage{}, invalid("page must be between 1 and 1000000000")
	}
	if pageSize < 1 || pageSize > 100 {
		return domain.PayoutPage{}, invalid("page_size must be between 1 and 100")
	}
	return s.repo.List(ctx, week, page, pageSize)
}

func (s *Service) Transition(ctx context.Context, id, action, key string) (domain.Payout, bool, error) {
	parsed, err := uuid.Parse(id)
	if err != nil || len(id) != 36 {
		return domain.Payout{}, false, invalid("id must be a UUID")
	}
	if key != "" {
		if len(key) > 200 {
			return domain.Payout{}, false, invalid("Idempotency-Key must be at most 200 ASCII characters")
		}
		for _, r := range key {
			if r < 33 || r > 126 {
				return domain.Payout{}, false, invalid("Idempotency-Key must contain visible ASCII characters without spaces")
			}
		}
	}
	if action != "approve" && action != "send" {
		return domain.Payout{}, false, fmt.Errorf("unknown internal transition action %q", action)
	}
	return s.repo.Transition(ctx, parsed.String(), action, key)
}
