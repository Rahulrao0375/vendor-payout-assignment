package domain

import "errors"

var (
	ErrNotFound    = errors.New("payout not found")
	ErrKeyConflict = errors.New("idempotency key belongs to a different payout")
	ErrStalePayout = errors.New("draft payout no longer matches its shipments")
)
