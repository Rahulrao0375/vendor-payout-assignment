package domain

import (
	"fmt"
	"math"
)

const (
	firstSlabLimit     int64 = 500
	firstSlabRatePaise int64 = 1200
	nextSlabRatePaise  int64 = 1000
	surchargePaise     int64 = 200
)

type Amounts struct {
	GrossPaise int64
	TDSPaise   int64
	NetPaise   int64
}

// CalculateAmounts applies incremental slabs, not a single rate to all
// shipments. A heavy shipment is counted once in the slab and once as a
// surcharge. All arithmetic is in paise, never binary floating point.
func CalculateAmounts(count, heavy int64) (Amounts, error) {
	if count < 0 || heavy < 0 || heavy > count {
		return Amounts{}, fmt.Errorf("%w: require 0 <= heavy <= shipment count", ErrInvalidCounts)
	}

	first := count
	if first > firstSlabLimit {
		first = firstSlabLimit
	}
	// The first slab cannot overflow because it is capped at 500 shipments.
	slab := first * firstSlabRatePaise
	remaining := count - first
	if remaining > (math.MaxInt64-slab)/nextSlabRatePaise {
		return Amounts{}, fmt.Errorf("%w: slab amount exceeds supported monetary range", ErrInvalidCounts)
	}
	slab += remaining * nextSlabRatePaise
	if heavy > (math.MaxInt64-slab)/surchargePaise {
		return Amounts{}, fmt.Errorf("%w: gross amount exceeds supported monetary range", ErrInvalidCounts)
	}
	gross := slab + heavy*surchargePaise
	tds := tdsAtTwoPercentHalfUp(gross)
	return Amounts{GrossPaise: gross, TDSPaise: tds, NetPaise: gross - tds}, nil
}

// Splitting quotient and remainder avoids overflowing gross*2, while preserving
// exactly the result of round-half-up(gross*2/100) for nonnegative amounts.
func tdsAtTwoPercentHalfUp(gross int64) int64 {
	return (gross/100)*2 + ((gross%100)*2+50)/100
}

// FormatMoney emits a fixed-scale decimal, including for the full int64 range.
// Negating the whole input would overflow at math.MinInt64, so split it first.
func FormatMoney(paise int64) string {
	if paise < 0 {
		return fmt.Sprintf("-%d.%02d", -(paise / 100), -(paise % 100))
	}
	return fmt.Sprintf("%d.%02d", paise/100, paise%100)
}
