package domain

import (
	"errors"
	"math"
	"math/big"
	"testing"
)

func TestCalculateAmounts(t *testing.T) {
	tests := []struct {
		name            string
		count, heavy    int64
		gross, tds, net string
	}{
		{"no shipments", 0, 0, "0.00", "0.00", "0.00"},
		{"one light", 1, 0, "12.00", "0.24", "11.76"},
		{"one heavy", 1, 1, "14.00", "0.28", "13.72"},
		{"below slab boundary", 499, 0, "5988.00", "119.76", "5868.24"},
		{"exact first slab", 500, 0, "6000.00", "120.00", "5880.00"},
		{"first second-slab shipment", 501, 0, "6010.00", "120.20", "5889.80"},
		{"all heavy across boundary", 501, 501, "7012.00", "140.24", "6871.76"},
		{"assignment worked example", 520, 10, "6220.00", "124.40", "6095.60"},
		{"one million shipments", 1000000, 100000, "10201000.00", "204020.00", "9996980.00"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			amounts, err := CalculateAmounts(test.count, test.heavy)
			if err != nil {
				t.Fatal(err)
			}
			if got := FormatMoney(amounts.GrossPaise); got != test.gross {
				t.Errorf("gross = %s; want %s", got, test.gross)
			}
			if got := FormatMoney(amounts.TDSPaise); got != test.tds {
				t.Errorf("tds = %s; want %s", got, test.tds)
			}
			if got := FormatMoney(amounts.NetPaise); got != test.net {
				t.Errorf("net = %s; want %s", got, test.net)
			}
			if amounts.GrossPaise != amounts.TDSPaise+amounts.NetPaise {
				t.Error("gross must equal TDS plus net")
			}
		})
	}
}

func TestCalculateAmountsRejectsInvalidCounts(t *testing.T) {
	for _, counts := range [][2]int64{{-1, 0}, {1, -1}, {0, 1}, {5, 6}, {math.MaxInt64, 0}, {math.MaxInt64, math.MaxInt64}} {
		amounts, err := CalculateAmounts(counts[0], counts[1])
		if !errors.Is(err, ErrInvalidCounts) {
			t.Errorf("CalculateAmounts(%d,%d) error = %v; want ErrInvalidCounts", counts[0], counts[1], err)
		}
		if amounts != (Amounts{}) {
			t.Errorf("an invalid calculation must not expose partial amounts: %+v", amounts)
		}
	}
}

func TestCalculateAmountsMonetaryLimit(t *testing.T) {
	// Beyond the first slab, gross = count*1000 + 100000 + heavy*200.
	maxCount := (int64(math.MaxInt64) - 100000) / 1000
	amounts, err := CalculateAmounts(maxCount, 4)
	if err != nil {
		t.Fatal(err)
	}
	if amounts.GrossPaise != math.MaxInt64-7 {
		t.Fatalf("gross = %d; want %d", amounts.GrossPaise, int64(math.MaxInt64)-7)
	}
	for _, counts := range [][2]int64{{maxCount + 1, 0}, {maxCount, 5}} {
		if _, err := CalculateAmounts(counts[0], counts[1]); !errors.Is(err, ErrInvalidCounts) {
			t.Errorf("overflow should be rejected for %v; error %v", counts, err)
		}
	}
}

func TestTDSUsesHalfUpWithoutOverflow(t *testing.T) {
	for _, test := range []struct{ gross, want int64 }{{0, 0}, {24, 0}, {25, 1}, {26, 1}, {74, 1}, {75, 2}, {76, 2}, {100, 2}, {125, 3}} {
		if got := tdsAtTwoPercentHalfUp(test.gross); got != test.want {
			t.Errorf("TDS(%d) = %d; want %d", test.gross, got, test.want)
		}
	}
	// Compare near overflow against arbitrary-precision arithmetic rather than
	// duplicating the implementation's quotient/remainder technique.
	for _, gross := range []int64{math.MaxInt64, math.MaxInt64 - 7, math.MaxInt64 / 2, 1234567890123456789} {
		want := new(big.Int).Mul(big.NewInt(gross), big.NewInt(2))
		want.Add(want, big.NewInt(50)).Div(want, big.NewInt(100))
		if got := tdsAtTwoPercentHalfUp(gross); got != want.Int64() {
			t.Errorf("TDS(%d) = %d; want %d", gross, got, want.Int64())
		}
	}
}

func TestFormatMoney(t *testing.T) {
	for _, test := range []struct {
		paise int64
		want  string
	}{{0, "0.00"}, {1, "0.01"}, {99, "0.99"}, {100, "1.00"}, {12345, "123.45"}, {-1, "-0.01"}, {-99, "-0.99"}, {-100, "-1.00"}, {math.MaxInt64, "92233720368547758.07"}, {math.MinInt64, "-92233720368547758.08"}} {
		if got := FormatMoney(test.paise); got != test.want {
			t.Errorf("FormatMoney(%d) = %q; want %q", test.paise, got, test.want)
		}
	}
}

func FuzzCalculateAmounts(f *testing.F) {
	for _, seed := range [][2]int64{{0, 0}, {500, 500}, {501, 0}, {520, 10}, {1000000, 100000}, {math.MaxInt64, 0}} {
		f.Add(seed[0], seed[1])
	}
	f.Fuzz(func(t *testing.T, count, heavy int64) {
		amounts, err := CalculateAmounts(count, heavy)
		if count < 0 || heavy < 0 || heavy > count {
			if !errors.Is(err, ErrInvalidCounts) || amounts != (Amounts{}) {
				t.Fatalf("invalid counts accepted: %d,%d -> %+v, %v", count, heavy, amounts, err)
			}
			return
		}
		// An independent arbitrary-precision oracle exercises both accepted and
		// rejected values around int64 arithmetic boundaries.
		first := count
		if first > 500 {
			first = 500
		}
		gross := new(big.Int).Mul(big.NewInt(first), big.NewInt(1200))
		gross.Add(gross, new(big.Int).Mul(big.NewInt(count-first), big.NewInt(1000)))
		gross.Add(gross, new(big.Int).Mul(big.NewInt(heavy), big.NewInt(200)))
		if !gross.IsInt64() {
			if !errors.Is(err, ErrInvalidCounts) || amounts != (Amounts{}) {
				t.Fatalf("overflow accepted: %d,%d -> %+v, %v", count, heavy, amounts, err)
			}
			return
		}
		if err != nil {
			t.Fatalf("valid counts rejected: %d,%d: %v", count, heavy, err)
		}
		tds := new(big.Int).Mul(gross, big.NewInt(2))
		tds.Add(tds, big.NewInt(50)).Div(tds, big.NewInt(100))
		net := new(big.Int).Sub(gross, tds)
		want := Amounts{GrossPaise: gross.Int64(), TDSPaise: tds.Int64(), NetPaise: net.Int64()}
		if amounts != want {
			t.Fatalf("CalculateAmounts(%d,%d) = %+v; want %+v", count, heavy, amounts, want)
		}
		if amounts.NetPaise+amounts.TDSPaise != amounts.GrossPaise {
			t.Fatal("money is not conserved")
		}
	})
}
