package savings

import (
	"errors"
	"fmt"
	"math"
)

// StroopsPerUnit is the number of stroops in one whole unit of account
// (1 XLM = 10,000,000 stroops). All round-up arithmetic is done in integer
// stroops so saved amounts match the underlying ledger exactly; float64
// amounts are only accepted at the conversion boundary below.
const StroopsPerUnit int64 = 10_000_000

var (
	ErrInvalidAmount    = errors.New("savings: amount must be finite and non-negative")
	ErrAmountOverflow   = errors.New("savings: amount overflows int64 stroops")
	ErrInvalidIncrement = errors.New("savings: round-up increment must be positive")
)

// scaledStroops converts a unit amount to (possibly fractional) stroops,
// snapping values that are within float64 representation error of a whole
// stroop so exact boundaries such as 0.0000001 do not floor to 0.
func scaledStroops(amount float64) (float64, error) {
	if math.IsNaN(amount) || math.IsInf(amount, 0) || amount < 0 {
		return 0, fmt.Errorf("%w: %v", ErrInvalidAmount, amount)
	}
	scaled := amount * float64(StroopsPerUnit)
	if scaled > float64(math.MaxInt64) {
		return 0, fmt.Errorf("%w: %v", ErrAmountOverflow, amount)
	}
	if nearest := math.Round(scaled); math.Abs(scaled-nearest) < 1e-6 {
		scaled = nearest
	}
	return scaled, nil
}

// FloorStroops returns the largest whole-stroop amount not exceeding amount.
// Fractional stroops are truncated: FloorStroops(0.00000015) == 1.
func FloorStroops(amount float64) (int64, error) {
	scaled, err := scaledStroops(amount)
	if err != nil {
		return 0, err
	}
	return int64(math.Floor(scaled)), nil
}

// CeilStroops returns the smallest whole-stroop amount not below amount.
// Any fractional stroop rounds up: CeilStroops(0.00000001) == 1, while an
// exact boundary stays put: CeilStroops(0.0000001) == 1.
func CeilStroops(amount float64) (int64, error) {
	scaled, err := scaledStroops(amount)
	if err != nil {
		return 0, err
	}
	return int64(math.Ceil(scaled)), nil
}

// RoundUpToIncrement rounds amountStroops up to the next multiple of
// incrementStroops and returns the rounded total and the saved difference.
// An amount already on a multiple saves 0. Invariant, exact in integer
// stroops: rounded == amountStroops + saved, so a ledger posting the saved
// amount always reconciles with the rounded total.
func RoundUpToIncrement(amountStroops, incrementStroops int64) (rounded, saved int64, err error) {
	if amountStroops < 0 {
		return 0, 0, fmt.Errorf("%w: %d stroops", ErrInvalidAmount, amountStroops)
	}
	if incrementStroops <= 0 {
		return 0, 0, fmt.Errorf("%w: %d", ErrInvalidIncrement, incrementStroops)
	}
	remainder := amountStroops % incrementStroops
	if remainder == 0 {
		return amountStroops, 0, nil
	}
	saved = incrementStroops - remainder
	if amountStroops > math.MaxInt64-saved {
		return 0, 0, ErrAmountOverflow
	}
	return amountStroops + saved, saved, nil
}

// SumStroops totals saved stroop amounts with overflow checking, for
// reconciling a batch of round-ups against the ledger total.
func SumStroops(amounts []int64) (int64, error) {
	var total int64
	for _, amount := range amounts {
		if amount < 0 {
			return 0, fmt.Errorf("%w: %d stroops", ErrInvalidAmount, amount)
		}
		if total > math.MaxInt64-amount {
			return 0, ErrAmountOverflow
		}
		total += amount
	}
	return total, nil
}
