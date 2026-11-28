// Package domain contains the payout rules, independent of HTTP and persistence.
package domain

import (
	"errors"
	"fmt"
)

type Status string

const (
	StatusDraft    Status = "DRAFT"
	StatusApproved Status = "APPROVED"
	StatusSent     Status = "SENT"
)

var (
	ErrInvalidTransition = errors.New("invalid payout status transition")
	ErrInvalidWeek       = errors.New("invalid ISO week")
	ErrInvalidCounts     = errors.New("invalid shipment counts")
)

// Payout is the public representation. Monetary values are decimal strings to
// preserve their two-place scale and avoid JSON/JavaScript floating-point loss.
type Payout struct {
	ID            string `json:"id"`
	VendorCode    string `json:"vendor_code"`
	Week          string `json:"week"`
	ShipmentCount int64  `json:"shipment_count"`
	Gross         string `json:"gross"`
	TDS           string `json:"tds"`
	Net           string `json:"net"`
	Status        Status `json:"status"`
}

// NextStatus only permits DRAFT -> APPROVED -> SENT. Repeated actions are
// conflicts too; an HTTP idempotency replay is handled above this state machine.
func NextStatus(current Status, action string) (Status, error) {
	switch {
	case current == StatusDraft && action == "approve":
		return StatusApproved, nil
	case current == StatusApproved && action == "send":
		return StatusSent, nil
	default:
		return "", fmt.Errorf("%w: cannot %s a %s payout", ErrInvalidTransition, action, current)
	}
}
