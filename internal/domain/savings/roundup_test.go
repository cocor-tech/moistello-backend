package savings_test

import (
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/moistello/backend/internal/domain/savings"
)

func TestFloorCeilStroops_Boundaries(t *testing.T) {
	tests := []struct {
		name      string
		amount    float64
		wantFloor int64
		wantCeil  int64
	}{
		{"zero", 0, 0, 0},
		{"tenth of a stroop", 0.00000001, 0, 1},
		{"half stroop", 0.00000005, 0, 1},
		{"exact one stroop", 0.0000001, 1, 1},
		{"one and a half stroops", 0.00000015, 1, 2},
		{"just under two stroops", 0.00000019, 1, 2},
		{"exact whole unit", 1, savings.StroopsPerUnit, savings.StroopsPerUnit},
		{"fractional beyond stroop precision", 1.23456789, 12345678, 12345679},
		{"tiny amount plus whole units", 2.00000005, 20000000, 20000001},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			floor, err := savings.FloorStroops(tc.amount)
			require.NoError(t, err)
			assert.Equal(t, tc.wantFloor, floor)

			ceil, err := savings.CeilStroops(tc.amount)
			require.NoError(t, err)
			assert.Equal(t, tc.wantCeil, ceil)
		})
	}
}

func TestFloorCeilStroops_Failures(t *testing.T) {
	for _, amount := range []float64{-0.0000001, -1, math.NaN(), math.Inf(1), math.Inf(-1)} {
		_, err := savings.FloorStroops(amount)
		assert.ErrorIs(t, err, savings.ErrInvalidAmount, "amount %v", amount)
		_, err = savings.CeilStroops(amount)
		assert.ErrorIs(t, err, savings.ErrInvalidAmount, "amount %v", amount)
	}
	_, err := savings.CeilStroops(1e30)
	assert.ErrorIs(t, err, savings.ErrAmountOverflow)
}

func TestRoundUpToIncrement(t *testing.T) {
	tests := []struct {
		name      string
		amount    int64
		increment int64
		wantRound int64
		wantSaved int64
	}{
		{"zero saves nothing", 0, savings.StroopsPerUnit, 0, 0},
		{"one stroop rounds to whole unit", 1, savings.StroopsPerUnit, savings.StroopsPerUnit, savings.StroopsPerUnit - 1},
		{"exact multiple saves nothing", 3 * savings.StroopsPerUnit, savings.StroopsPerUnit, 3 * savings.StroopsPerUnit, 0},
		{"just past multiple", 3*savings.StroopsPerUnit + 1, savings.StroopsPerUnit, 4 * savings.StroopsPerUnit, savings.StroopsPerUnit - 1},
		{"half-unit increment", 15000001, savings.StroopsPerUnit / 2, 20000000, 4999999},
		{"increment of one stroop", 12345, 1, 12345, 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rounded, saved, err := savings.RoundUpToIncrement(tc.amount, tc.increment)
			require.NoError(t, err)
			assert.Equal(t, tc.wantRound, rounded)
			assert.Equal(t, tc.wantSaved, saved)
			// Ledger invariant: the saved posting reconciles exactly.
			assert.Equal(t, rounded, tc.amount+saved)
		})
	}
}

func TestRoundUpToIncrement_Failures(t *testing.T) {
	_, _, err := savings.RoundUpToIncrement(-1, savings.StroopsPerUnit)
	assert.ErrorIs(t, err, savings.ErrInvalidAmount)

	for _, increment := range []int64{0, -1} {
		_, _, err = savings.RoundUpToIncrement(100, increment)
		assert.ErrorIs(t, err, savings.ErrInvalidIncrement)
	}

	_, _, err = savings.RoundUpToIncrement(math.MaxInt64-1, savings.StroopsPerUnit)
	assert.ErrorIs(t, err, savings.ErrAmountOverflow)
}

// A batch of tiny round-ups must sum to the ledger total exactly, with no
// float64 drift: each purchase is converted once, then all math is integer.
func TestRoundUp_LedgerTotalMatchesExactly(t *testing.T) {
	purchases := []float64{0.0000001, 0.00000015, 1.23456789, 2.5, 0.00000001}
	var savedBatch []int64
	var wantTotal int64
	for _, purchase := range purchases {
		amountStroops, err := savings.CeilStroops(purchase)
		require.NoError(t, err)
		rounded, saved, err := savings.RoundUpToIncrement(amountStroops, savings.StroopsPerUnit)
		require.NoError(t, err)
		assert.Equal(t, rounded, amountStroops+saved)
		savedBatch = append(savedBatch, saved)
		wantTotal += saved
	}
	total, err := savings.SumStroops(savedBatch)
	require.NoError(t, err)
	assert.Equal(t, wantTotal, total)
}

func TestSumStroops_Failures(t *testing.T) {
	_, err := savings.SumStroops([]int64{100, -1})
	assert.ErrorIs(t, err, savings.ErrInvalidAmount)

	_, err = savings.SumStroops([]int64{math.MaxInt64, 1})
	assert.ErrorIs(t, err, savings.ErrAmountOverflow)

	total, err := savings.SumStroops(nil)
	require.NoError(t, err)
	assert.Equal(t, int64(0), total)
}
