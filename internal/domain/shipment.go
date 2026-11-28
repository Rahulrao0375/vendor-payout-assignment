package domain

import "time"

// Shipment retains the submitted decimal as text: >5kg must not lose precision.
type Shipment struct {
	Row         int
	VendorCode  string
	ShipmentID  string
	DeliveredAt time.Time
	WeightKG    string
}

type RowError struct {
	Row    int    `json:"row"`
	Reason string `json:"reason"`
}

type UploadResult struct {
	TotalRows  int        `json:"total_rows"`
	Inserted   int        `json:"inserted"`
	Duplicates int        `json:"duplicates"`
	Errors     []RowError `json:"errors"`
}

type InsertResult struct {
	Inserted   int
	Duplicates int
	Errors     []RowError
}

type PayoutPage struct {
	Items    []Payout `json:"items"`
	Page     int      `json:"page"`
	PageSize int      `json:"page_size"`
	Total    int64    `json:"total"`
}
