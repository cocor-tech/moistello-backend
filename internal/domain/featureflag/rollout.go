package featureflag

import (
	"errors"
	"fmt"
	"hash/fnv"
	"math"
	"strings"
)

// RolloutBuckets is the bucket resolution for percentage rollouts: 10,000
// buckets give 0.01% granularity.
const RolloutBuckets = 10_000

var (
	ErrInvalidRolloutSubject = errors.New("featureflag: flag, tenant id and user id are required")
	ErrInvalidRolloutPercent = errors.New("featureflag: rollout percentage must be between 0 and 100")
)

// RolloutBucket returns the stable bucket in [0, RolloutBuckets) for a
// subject. The bucket key is exactly flag + tenant + user: it deliberately
// excludes the rollout percentage and any mutable flag scope/configuration,
// so changing the percentage (or other scope settings) can never move a
// subject to a different bucket — only the threshold moves. The same tenant
// and user therefore keep a consistent experience across requests, while
// the same user id under a different tenant buckets independently.
func RolloutBucket(flag, tenantID, userID string) (int, error) {
	if strings.TrimSpace(flag) == "" || strings.TrimSpace(tenantID) == "" || strings.TrimSpace(userID) == "" {
		return 0, ErrInvalidRolloutSubject
	}
	h := fnv.New64a()
	// NUL separators prevent ambiguity between fields, e.g. ("ab", "c")
	// versus ("a", "bc") hashing to the same key.
	_, _ = h.Write([]byte(flag))
	_, _ = h.Write([]byte{0})
	_, _ = h.Write([]byte(tenantID))
	_, _ = h.Write([]byte{0})
	_, _ = h.Write([]byte(userID))
	return int(h.Sum64() % RolloutBuckets), nil
}

// EvaluateRollout reports whether the subject is inside a percentage
// rollout. percentage is in [0, 100] with 0.01% granularity. Evaluation is
// monotonic in percentage: raising the percentage can only add subjects,
// never remove one who was already included, because the subject's bucket
// is fixed (see RolloutBucket) and only the threshold grows.
func EvaluateRollout(flag, tenantID, userID string, percentage float64) (bool, error) {
	if math.IsNaN(percentage) || math.IsInf(percentage, 0) || percentage < 0 || percentage > 100 {
		return false, fmt.Errorf("%w: %v", ErrInvalidRolloutPercent, percentage)
	}
	bucket, err := RolloutBucket(flag, tenantID, userID)
	if err != nil {
		return false, err
	}
	threshold := int(math.Round(percentage * RolloutBuckets / 100))
	return bucket < threshold, nil
}
