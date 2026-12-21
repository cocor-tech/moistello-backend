package circle_test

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
	"github.com/moistello/backend/pkg/money"
)

func TestLateFee_GraceWindowBoundaryExactMath(t *testing.T) {
	dueAt := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	const graceHours = 24
	deadline := circle.GraceDeadline(dueAt, graceHours)
	require.Equal(t, time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC), deadline)

	contribution := money.MustFromString("250.5000000")
	const lateFeePct = 5.0
	expectedFee := money.MustFromString("12.5250000")

	cases := []struct {
		name         string
		paidAt       time.Time
		graceHours   int
		withinGrace  bool
		expectedFee  money.Money
		expectedText string
	}{
		{
			name:         "early payment before dueAt has no fee",
			paidAt:       dueAt.Add(-6 * time.Hour),
			graceHours:   graceHours,
			withinGrace:  true,
			expectedFee:  money.Zero(),
			expectedText: "0.0000000",
		},
		{
			name:         "payment at exact dueAt has no fee",
			paidAt:       dueAt,
			graceHours:   graceHours,
			withinGrace:  true,
			expectedFee:  money.Zero(),
			expectedText: "0.0000000",
		},
		{
			name:         "payment midway inside grace window has no fee",
			paidAt:       dueAt.Add(12 * time.Hour),
			graceHours:   graceHours,
			withinGrace:  true,
			expectedFee:  money.Zero(),
			expectedText: "0.0000000",
		},
		{
			name:         "payment 1 nanosecond before grace deadline has no fee",
			paidAt:       deadline.Add(-time.Nanosecond),
			graceHours:   graceHours,
			withinGrace:  true,
			expectedFee:  money.Zero(),
			expectedText: "0.0000000",
		},
		{
			name:         "payment at exact grace deadline boundary has no fee",
			paidAt:       deadline,
			graceHours:   graceHours,
			withinGrace:  true,
			expectedFee:  money.Zero(),
			expectedText: "0.0000000",
		},
		{
			name:         "payment 1 nanosecond after grace deadline incurs exact late fee",
			paidAt:       deadline.Add(time.Nanosecond),
			graceHours:   graceHours,
			withinGrace:  false,
			expectedFee:  expectedFee,
			expectedText: "12.5250000",
		},
		{
			name:         "payment 1 second after grace deadline incurs exact late fee",
			paidAt:       deadline.Add(time.Second),
			graceHours:   graceHours,
			withinGrace:  false,
			expectedFee:  expectedFee,
			expectedText: "12.5250000",
		},
		{
			name:         "zero-hour grace window charges fee immediately after dueAt",
			paidAt:       dueAt.Add(time.Second),
			graceHours:   0,
			withinGrace:  false,
			expectedFee:  expectedFee,
			expectedText: "12.5250000",
		},
		{
			name:         "zero-hour grace window has no fee at exact dueAt",
			paidAt:       dueAt,
			graceHours:   0,
			withinGrace:  true,
			expectedFee:  money.Zero(),
			expectedText: "0.0000000",
		},
		{
			name:         "negative grace hours clamped to zero",
			paidAt:       dueAt.Add(time.Millisecond),
			graceHours:   -5,
			withinGrace:  false,
			expectedFee:  expectedFee,
			expectedText: "12.5250000",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.withinGrace, circle.IsWithinGracePeriod(dueAt, tc.paidAt, tc.graceHours))
			fee, err := circle.LateFeeForPayment(contribution, lateFeePct, dueAt, tc.paidAt, tc.graceHours)
			require.NoError(t, err)
			assert.Equal(t, tc.expectedFee, fee)
			assert.Equal(t, tc.expectedText, fee.String())
		})
	}
}

func TestLateFee_StroopPrecisionRounding(t *testing.T) {
	// 33.3333333 * 7.5% = 2.4999999975 -> rounds to exact stroop 2.5000000
	fee, err := circle.LateFee(money.MustFromString("33.3333333"), 7.5)
	require.NoError(t, err)
	assert.Equal(t, "2.5000000", fee.String())

	// 100.0000000 * 2.5% = 2.5000000
	fee, err = circle.LateFee(money.MustFromString("100.0000000"), 2.5)
	require.NoError(t, err)
	assert.Equal(t, "2.5000000", fee.String())

	// 0.0000001 (1 stroop) * 50% = 0.5 stroop -> rounds half up to 1 stroop
	fee, err = circle.LateFee(money.MustFromString("0.0000001"), 50.0)
	require.NoError(t, err)
	assert.Equal(t, "0.0000001", fee.String())
}

func TestStrikeAndRemovalAccounting(t *testing.T) {
	member := &circle.CircleMember{UserID: uuid.New(), Status: circle.MemberStatusActive}
	assert.Equal(t, 1, circle.ApplyStrikes(member, "late"))
	assert.Equal(t, 3, circle.ApplyStrikes(member, "severe"))

	// MaxStrikes = 3: member must never be removed at 0, 1, or 2 strikes.
	assert.False(t, circle.ShouldRemoveMember(0, 3))
	assert.False(t, circle.ShouldRemoveMember(1, 3))
	assert.False(t, circle.ShouldRemoveMember(2, 3))
	assert.True(t, circle.ShouldRemoveMember(3, 3))
	assert.True(t, circle.ShouldRemoveMember(4, 3))

	// EarlyExitPenalty: (strikes+1)/10 * collateral, capped at totalContributed.
	collateral := money.MustFromString("100.0000000")
	contributed := money.MustFromString("25.0000000")

	p0, err := circle.EarlyExitPenalty(contributed, collateral, 0)
	require.NoError(t, err)
	assert.Equal(t, "10.0000000", p0.String())

	p1, err := circle.EarlyExitPenalty(contributed, collateral, 1)
	require.NoError(t, err)
	assert.Equal(t, "20.0000000", p1.String())

	// At 2 strikes: 3/10 * 100 = 30, capped at totalContributed = 25.
	p2, err := circle.EarlyExitPenalty(contributed, collateral, 2)
	require.NoError(t, err)
	assert.Equal(t, "25.0000000", p2.String())

	// Zero total contributed forfeits full collateral.
	pZero, err := circle.EarlyExitPenalty(money.Zero(), collateral, 0)
	require.NoError(t, err)
	assert.Equal(t, "100.0000000", pZero.String())
}

type penaltyAccountingRepo struct {
	*circleMocks.Repository
	mu            sync.Mutex
	circles       map[uuid.UUID]*circle.Circle
	members       map[uuid.UUID][]circle.CircleMember
	contributions map[int][]uuid.UUID
	penalties     []circle.Penalty
}

func (r *penaltyAccountingRepo) FindByID(_ context.Context, id uuid.UUID) (*circle.Circle, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	c, ok := r.circles[id]
	if !ok {
		return nil, circle.ErrCircleNotFound
	}
	cp := *c
	return &cp, nil
}

func (r *penaltyAccountingRepo) GetMembers(_ context.Context, circleID uuid.UUID) ([]circle.CircleMember, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]circle.CircleMember(nil), r.members[circleID]...), nil
}

func (r *penaltyAccountingRepo) GetContributionsByCircleAndRound(_ context.Context, _ uuid.UUID, roundNumber int) ([]uuid.UUID, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]uuid.UUID(nil), r.contributions[roundNumber]...), nil
}

func (r *penaltyAccountingRepo) CreatePenalty(_ context.Context, p *circle.Penalty) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.penalties = append(r.penalties, *p)
	return nil
}

func (r *penaltyAccountingRepo) GetPenaltiesByCircle(_ context.Context, circleID uuid.UUID) ([]circle.Penalty, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []circle.Penalty
	for _, p := range r.penalties {
		if p.CircleID == circleID {
			out = append(out, p)
		}
	}
	return out, nil
}

func TestProcessMissedContributions_SingleStrikePerMissedRoundNoDuplicates(t *testing.T) {
	cid := uuid.New()
	paidMember := uuid.New()
	missedMember := uuid.New()
	exitedMember := uuid.New()

	repo := &penaltyAccountingRepo{
		Repository: new(circleMocks.Repository),
		circles: map[uuid.UUID]*circle.Circle{
			cid: {
				ID:                 cid,
				ContributionAmount: 200.0,
				LateFeePercent:     7.5, // exact fee: 15.0
				GracePeriodHours:   24,
				MaxStrikes:         3,
				Status:             circle.CircleStatusActive,
				CurrentRound:       1,
			},
		},
		members: map[uuid.UUID][]circle.CircleMember{
			cid: {
				{CircleID: cid, UserID: paidMember, Status: circle.MemberStatusActive},
				{CircleID: cid, UserID: missedMember, Status: circle.MemberStatusActive},
				{CircleID: cid, UserID: exitedMember, Status: circle.MemberStatusExited},
			},
		},
		contributions: map[int][]uuid.UUID{
			1: {paidMember},
			2: {paidMember},
			3: {paidMember},
		},
	}

	svc := circle.NewService(repo, nil, circle.Dependencies{})
	ctx := context.Background()

	// Run missed-contribution accounting three times for round 1 (simulating retries/re-runs).
	for attempt := 0; attempt < 3; attempt++ {
		require.NoError(t, svc.ProcessMissedContributions(ctx, cid.String(), 1))
	}

	penalties, err := repo.GetPenaltiesByCircle(ctx, cid)
	require.NoError(t, err)
	require.Len(t, penalties, 1, "exactly one penalty/strike must be recorded per missed round despite repeated processing")
	assert.Equal(t, missedMember, penalties[0].UserID)
	assert.Equal(t, 1, penalties[0].RoundNumber)
	assert.Equal(t, circle.PenaltyTypeLate, penalties[0].PenaltyType)
	assert.Equal(t, 15.0, penalties[0].Amount)
	assert.Equal(t, 1, penalties[0].StrikesApplied)
	assert.False(t, circle.ShouldRemoveMember(penalties[0].StrikesApplied, 3), "member must not be removed after 1 strike")

	// Round 2 missed (run twice -> still only 1 additional strike, total 2).
	require.NoError(t, svc.ProcessMissedContributions(ctx, cid.String(), 2))
	require.NoError(t, svc.ProcessMissedContributions(ctx, cid.String(), 2))

	penalties, err = repo.GetPenaltiesByCircle(ctx, cid)
	require.NoError(t, err)
	require.Len(t, penalties, 2)
	totalStrikes := 0
	for _, p := range penalties {
		assert.NotEqual(t, paidMember, p.UserID, "member who paid inside grace must never be penalized")
		assert.NotEqual(t, exitedMember, p.UserID, "exited member must not be penalized")
		totalStrikes += p.StrikesApplied
	}
	assert.Equal(t, 2, totalStrikes)
	assert.False(t, circle.ShouldRemoveMember(totalStrikes, 3), "member must not be removed early at 2 of 3 strikes")

	// Round 3 missed -> reaches MaxStrikes (3) exactly once.
	require.NoError(t, svc.ProcessMissedContributions(ctx, cid.String(), 3))
	require.NoError(t, svc.ProcessMissedContributions(ctx, cid.String(), 3))

	penalties, err = repo.GetPenaltiesByCircle(ctx, cid)
	require.NoError(t, err)
	require.Len(t, penalties, 3)
	totalStrikes = 0
	for _, p := range penalties {
		totalStrikes += p.StrikesApplied
	}
	assert.Equal(t, 3, totalStrikes)
	assert.True(t, circle.ShouldRemoveMember(totalStrikes, 3), "member reaches removal threshold at exactly MaxStrikes")
}
