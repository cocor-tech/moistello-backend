package contribution_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/moistello/backend/internal/domain/circle"
	circleMocks "github.com/moistello/backend/internal/domain/circle/mocks"
	"github.com/moistello/backend/internal/domain/contribution"
	contribMocks "github.com/moistello/backend/internal/domain/contribution/mocks"
	"github.com/moistello/backend/pkg/apperrors"
	"github.com/moistello/backend/pkg/money"
)

// accountingStore connects real contribution.Service and circle.Service over
// shared in-memory state so late-fee and strike accounting can be verified end
// to end across payments inside the grace window, at the grace boundary, and
// missed rounds.
type accountingStore struct {
	mu            sync.Mutex
	circles       map[uuid.UUID]*circle.Circle
	members       map[uuid.UUID][]circle.CircleMember
	contributions []*contribution.Contribution
	penalties     []circle.Penalty
}

type accountingCircleRepo struct {
	*circleMocks.Repository
	store *accountingStore
}

func (r *accountingCircleRepo) FindByID(_ context.Context, id uuid.UUID) (*circle.Circle, error) {
	r.store.mu.Lock()
	defer r.store.mu.Unlock()
	c, ok := r.store.circles[id]
	if !ok {
		return nil, circle.ErrCircleNotFound
	}
	cp := *c
	return &cp, nil
}

func (r *accountingCircleRepo) GetMembers(_ context.Context, circleID uuid.UUID) ([]circle.CircleMember, error) {
	r.store.mu.Lock()
	defer r.store.mu.Unlock()
	return append([]circle.CircleMember(nil), r.store.members[circleID]...), nil
}

func (r *accountingCircleRepo) FindMemberByCircleAndUser(_ context.Context, circleID, userID uuid.UUID) (*circle.CircleMember, error) {
	r.store.mu.Lock()
	defer r.store.mu.Unlock()
	for _, m := range r.store.members[circleID] {
		if m.UserID == userID {
			cp := m
			return &cp, nil
		}
	}
	return nil, circle.ErrNotMember
}

func (r *accountingCircleRepo) GetContributionsByCircleAndRound(_ context.Context, circleID uuid.UUID, roundNumber int) ([]uuid.UUID, error) {
	r.store.mu.Lock()
	defer r.store.mu.Unlock()
	var out []uuid.UUID
	for _, c := range r.store.contributions {
		if c.CircleID == circleID && c.RoundNumber == roundNumber {
			out = append(out, c.UserID)
		}
	}
	return out, nil
}

func (r *accountingCircleRepo) CreatePenalty(_ context.Context, p *circle.Penalty) error {
	r.store.mu.Lock()
	defer r.store.mu.Unlock()
	r.store.penalties = append(r.store.penalties, *p)
	return nil
}

func (r *accountingCircleRepo) GetPenaltiesByCircle(_ context.Context, circleID uuid.UUID) ([]circle.Penalty, error) {
	r.store.mu.Lock()
	defer r.store.mu.Unlock()
	var out []circle.Penalty
	for _, p := range r.store.penalties {
		if p.CircleID == circleID {
			out = append(out, p)
		}
	}
	return out, nil
}

type accountingContribRepo struct {
	*contribMocks.Repository
	store *accountingStore
}

func (r *accountingContribRepo) FindByTxnHash(_ context.Context, txnHash string) (*contribution.Contribution, error) {
	r.store.mu.Lock()
	defer r.store.mu.Unlock()
	for _, c := range r.store.contributions {
		if c.TxnHash.Valid && c.TxnHash.String == txnHash {
			cp := *c
			return &cp, nil
		}
	}
	return nil, apperrors.ErrNotFound
}

func (r *accountingContribRepo) Create(_ context.Context, c *contribution.Contribution) error {
	r.store.mu.Lock()
	defer r.store.mu.Unlock()
	cp := *c
	r.store.contributions = append(r.store.contributions, &cp)
	return nil
}

func (r *accountingContribRepo) ListByCircle(_ context.Context, circleID uuid.UUID, _, _ int) ([]contribution.Contribution, int, error) {
	r.store.mu.Lock()
	defer r.store.mu.Unlock()
	var out []contribution.Contribution
	for _, c := range r.store.contributions {
		if c.CircleID == circleID {
			out = append(out, *c)
		}
	}
	return out, len(out), nil
}

func TestContributionAccounting_GracePeriodNoFeeAndBoundaryExactFee(t *testing.T) {
	ctx := context.Background()
	circleID := uuid.New()
	inGraceMember := uuid.New()
	boundaryMember := uuid.New()
	lateMember := uuid.New()

	dueAt := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
	const graceHours = 24
	const contributionAmount = 125.0
	const lateFeePercent = 4.0 // exact fee: 5.0000000

	store := &accountingStore{
		circles: map[uuid.UUID]*circle.Circle{
			circleID: {
				ID:                 circleID,
				Name:               "Grace Accounting Circle",
				Status:             circle.CircleStatusActive,
				CurrentRound:       1,
				ContributionAmount: contributionAmount,
				LateFeePercent:     lateFeePercent,
				GracePeriodHours:   graceHours,
				MaxStrikes:         3,
			},
		},
		members: map[uuid.UUID][]circle.CircleMember{
			circleID: {
				{CircleID: circleID, UserID: inGraceMember, Status: circle.MemberStatusActive},
				{CircleID: circleID, UserID: boundaryMember, Status: circle.MemberStatusActive},
				{CircleID: circleID, UserID: lateMember, Status: circle.MemberStatusActive},
			},
		},
	}

	circleRepo := &accountingCircleRepo{Repository: new(circleMocks.Repository), store: store}
	contribRepo := &accountingContribRepo{Repository: new(contribMocks.Repository), store: store}
	circleSvc := circle.NewService(circleRepo, nil, circle.Dependencies{})
	contribSvc := contribution.NewService(contribRepo, nil, nil, nil, "", circleSvc)

	amt := money.MustFromFloat64(contributionAmount)

	// 1. Payment inside the grace window (12 hours after dueAt, within 24h grace) incurs no fee.
	inGraceTime := dueAt.Add(12 * time.Hour)
	fee, err := circle.LateFeeForPayment(amt, lateFeePercent, dueAt, inGraceTime, graceHours)
	require.NoError(t, err)
	assert.Equal(t, money.Zero(), fee, "payment inside grace period must have zero fee")

	rec1, err := contribSvc.Record(ctx, contribution.RecordInput{
		CircleID:    circleID.String(),
		UserID:      inGraceMember.String(),
		RoundNumber: 1,
		Amount:      contributionAmount,
		TxnHash:     "tx-in-grace",
	})
	require.NoError(t, err)
	assert.True(t, rec1.OnTime)

	// 2. Payment at the exact grace boundary (dueAt + 24h) incurs no fee.
	boundaryTime := dueAt.Add(time.Duration(graceHours) * time.Hour)
	fee, err = circle.LateFeeForPayment(amt, lateFeePercent, dueAt, boundaryTime, graceHours)
	require.NoError(t, err)
	assert.Equal(t, money.Zero(), fee, "payment at exact grace boundary must have zero fee")

	rec2, err := contribSvc.Record(ctx, contribution.RecordInput{
		CircleID:    circleID.String(),
		UserID:      boundaryMember.String(),
		RoundNumber: 1,
		Amount:      contributionAmount,
		TxnHash:     "tx-at-boundary",
	})
	require.NoError(t, err)
	assert.True(t, rec2.OnTime)

	// 3. Payment 1 second past the grace boundary incurs exact late fee.
	pastGraceTime := boundaryTime.Add(time.Second)
	fee, err = circle.LateFeeForPayment(amt, lateFeePercent, dueAt, pastGraceTime, graceHours)
	require.NoError(t, err)
	assert.Equal(t, "5.0000000", fee.String())

	// 4. Process missed contributions for round 1 twice — only lateMember gets
	// penalized, with exact late fee (5.0) and strictly one strike (no duplicate).
	require.NoError(t, circleSvc.ProcessMissedContributions(ctx, circleID.String(), 1))
	require.NoError(t, circleSvc.ProcessMissedContributions(ctx, circleID.String(), 1))

	penalties, err := circleRepo.GetPenaltiesByCircle(ctx, circleID)
	require.NoError(t, err)
	require.Len(t, penalties, 1, "missed round must record exactly one strike even when processed repeatedly")
	assert.Equal(t, lateMember, penalties[0].UserID)
	assert.Equal(t, 1, penalties[0].RoundNumber)
	assert.Equal(t, 5.0, penalties[0].Amount)
	assert.Equal(t, 1, penalties[0].StrikesApplied)
}

func TestContributionAccounting_MultiRoundStrikeProgressionNoEarlyRemoval(t *testing.T) {
	ctx := context.Background()
	circleID := uuid.New()
	member := uuid.New()

	store := &accountingStore{
		circles: map[uuid.UUID]*circle.Circle{
			circleID: {
				ID:                 circleID,
				Name:               "Strike Progression Circle",
				Status:             circle.CircleStatusActive,
				CurrentRound:       1,
				ContributionAmount: 100.0,
				LateFeePercent:     5.0,
				GracePeriodHours:   12,
				MaxStrikes:         3,
			},
		},
		members: map[uuid.UUID][]circle.CircleMember{
			circleID: {
				{CircleID: circleID, UserID: member, Status: circle.MemberStatusActive},
			},
		},
	}

	circleRepo := &accountingCircleRepo{Repository: new(circleMocks.Repository), store: store}
	contribRepo := &accountingContribRepo{Repository: new(contribMocks.Repository), store: store}
	circleSvc := circle.NewService(circleRepo, nil, circle.Dependencies{})
	contribSvc := contribution.NewService(contribRepo, nil, nil, nil, "", circleSvc)

	// Round 1: missed (processed twice -> 1 strike total).
	require.NoError(t, circleSvc.ProcessMissedContributions(ctx, circleID.String(), 1))
	require.NoError(t, circleSvc.ProcessMissedContributions(ctx, circleID.String(), 1))

	// Round 2: member pays inside grace window -> 0 new strikes.
	store.circles[circleID].CurrentRound = 2
	_, err := contribSvc.Record(ctx, contribution.RecordInput{
		CircleID:    circleID.String(),
		UserID:      member.String(),
		RoundNumber: 2,
		Amount:      100.0,
		TxnHash:     "tx-round-2-on-time",
	})
	require.NoError(t, err)
	require.NoError(t, circleSvc.ProcessMissedContributions(ctx, circleID.String(), 2))

	// Round 3: missed (processed twice -> 2 strikes total; still < MaxStrikes=3).
	store.circles[circleID].CurrentRound = 3
	require.NoError(t, circleSvc.ProcessMissedContributions(ctx, circleID.String(), 3))
	require.NoError(t, circleSvc.ProcessMissedContributions(ctx, circleID.String(), 3))

	penalties, err := circleRepo.GetPenaltiesByCircle(ctx, circleID)
	require.NoError(t, err)
	require.Len(t, penalties, 2)
	assert.False(t, circle.ShouldRemoveMember(len(penalties), 3), "member with 2 strikes must not be removed early")

	// Round 4: missed -> 3 strikes total == MaxStrikes, eligible for removal.
	store.circles[circleID].CurrentRound = 4
	require.NoError(t, circleSvc.ProcessMissedContributions(ctx, circleID.String(), 4))
	require.NoError(t, circleSvc.ProcessMissedContributions(ctx, circleID.String(), 4))

	penalties, err = circleRepo.GetPenaltiesByCircle(ctx, circleID)
	require.NoError(t, err)
	require.Len(t, penalties, 3)

	totalFee := 0.0
	totalStrikes := 0
	for _, p := range penalties {
		totalFee += p.Amount
		totalStrikes += p.StrikesApplied
	}
	assert.Equal(t, 15.0, totalFee, "three missed rounds at 5% of 100 must total exactly 15.0")
	assert.Equal(t, 3, totalStrikes)
	assert.True(t, circle.ShouldRemoveMember(totalStrikes, 3))
}
