package featureflag_test

import (
	"fmt"
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/moistello/backend/internal/domain/featureflag"
)

// The same flag+tenant+user must always land in the same bucket, across
// repeated requests and regardless of the rollout percentage being
// evaluated — percentage/scope changes move only the threshold.
func TestRolloutBucket_Stable(t *testing.T) {
	first, err := featureflag.RolloutBucket("premium_circles", "tenant-a", "user-1")
	require.NoError(t, err)
	assert.GreaterOrEqual(t, first, 0)
	assert.Less(t, first, featureflag.RolloutBuckets)

	for i := 0; i < 100; i++ {
		bucket, err := featureflag.RolloutBucket("premium_circles", "tenant-a", "user-1")
		require.NoError(t, err)
		assert.Equal(t, first, bucket)
	}

	// Evaluating at different percentages must not change the bucket:
	// inclusion flips at most once as the percentage grows.
	seenEnabled := false
	for pct := 0.0; pct <= 100.0; pct += 0.5 {
		enabled, err := featureflag.EvaluateRollout("premium_circles", "tenant-a", "user-1", pct)
		require.NoError(t, err)
		if seenEnabled {
			assert.True(t, enabled, "subject dropped out at %.1f%%", pct)
		}
		seenEnabled = seenEnabled || enabled
	}
	assert.True(t, seenEnabled, "subject must be included at 100%")
}

// The same user id under a different tenant buckets independently, so one
// tenant's rollout does not silently mirror another tenant's.
func TestRolloutBucket_TenantIsolation(t *testing.T) {
	bucketA, err := featureflag.RolloutBucket("premium_circles", "tenant-a", "user-1")
	require.NoError(t, err)
	bucketB, err := featureflag.RolloutBucket("premium_circles", "tenant-b", "user-1")
	require.NoError(t, err)
	assert.NotEqual(t, bucketA, bucketB)

	// Field boundaries are unambiguous: ("ab","c") != ("a","bc") subjects.
	bucketAB, err := featureflag.RolloutBucket("flag", "ab", "c")
	require.NoError(t, err)
	bucketA2, err := featureflag.RolloutBucket("flag", "a", "bc")
	require.NoError(t, err)
	assert.NotEqual(t, bucketAB, bucketA2)
}

func TestEvaluateRollout_Boundaries(t *testing.T) {
	for i := 0; i < 100; i++ {
		user := fmt.Sprintf("user-%d", i)
		enabled, err := featureflag.EvaluateRollout("premium_circles", "tenant-a", user, 0)
		require.NoError(t, err)
		assert.False(t, enabled, "0%% must include nobody")

		enabled, err = featureflag.EvaluateRollout("premium_circles", "tenant-a", user, 100)
		require.NoError(t, err)
		assert.True(t, enabled, "100%% must include everybody")
	}
}

// A 25% rollout over 10,000 subjects should include roughly a quarter of
// them (deterministic hash, generous tolerance for bucket skew).
func TestEvaluateRollout_Distribution(t *testing.T) {
	included := 0
	for i := 0; i < 10_000; i++ {
		enabled, err := featureflag.EvaluateRollout("premium_circles", "tenant-a", fmt.Sprintf("user-%d", i), 25)
		require.NoError(t, err)
		if enabled {
			included++
		}
	}
	assert.InDelta(t, 2500, included, 250)
}

// Raising the percentage never removes an already-included subject.
func TestEvaluateRollout_Monotonic(t *testing.T) {
	for i := 0; i < 200; i++ {
		user := fmt.Sprintf("user-%d", i)
		seenEnabled := false
		for pct := 0.0; pct <= 100.0; pct += 1 {
			enabled, err := featureflag.EvaluateRollout("premium_circles", "tenant-a", user, pct)
			require.NoError(t, err)
			if seenEnabled {
				require.True(t, enabled, "%s dropped out at %.0f%%", user, pct)
			}
			seenEnabled = seenEnabled || enabled
		}
	}
}

func TestRollout_Failures(t *testing.T) {
	for _, tc := range []struct{ flag, tenant, user string }{
		{"", "tenant-a", "user-1"},
		{"premium_circles", "", "user-1"},
		{"premium_circles", "tenant-a", ""},
		{"  ", "tenant-a", "user-1"},
	} {
		_, err := featureflag.RolloutBucket(tc.flag, tc.tenant, tc.user)
		assert.ErrorIs(t, err, featureflag.ErrInvalidRolloutSubject)
		_, err = featureflag.EvaluateRollout(tc.flag, tc.tenant, tc.user, 50)
		assert.ErrorIs(t, err, featureflag.ErrInvalidRolloutSubject)
	}

	for _, pct := range []float64{-0.01, -1, 100.01, 101, math.NaN(), math.Inf(1)} {
		_, err := featureflag.EvaluateRollout("premium_circles", "tenant-a", "user-1", pct)
		assert.ErrorIs(t, err, featureflag.ErrInvalidRolloutPercent, "pct %v", pct)
	}
}
