package handler

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"

	"github.com/moistello/backend/internal/domain/governance"
)

func TestProposalResponse(t *testing.T) {
	now := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
	executedAt := now.Add(48 * time.Hour)
	executableAt := now.Add(24 * time.Hour)
	cancelledAt := now.Add(12 * time.Hour)
	snapshotAt := now.Add(-1 * time.Hour)

	proposalID := uuid.New()
	creatorID := uuid.New()
	voterID := uuid.New()

	tests := []struct {
		name     string
		proposal *governance.Proposal
		assertFn func(t *testing.T, got map[string]any)
	}{
		{
			name: "full proposal with timelock and snapshot fields",
			proposal: &governance.Proposal{
				ID:                  proposalID,
				Title:               "Increase Quorum",
				Description:         "Raise quorum to 60%",
				ProposalType:        "parameter_change",
				CreatorID:           creatorID,
				Status:              governance.ProposalStatusPassed,
				ForVotes:            10,
				AgainstVotes:        2,
				ForWeight:           1000,
				AgainstWeight:       200,
				ExecutedAt:          &executedAt,
				ExecutableAt:        &executableAt,
				CancelledAt:         &cancelledAt,
				CancellationVotes:   1,
				CreatedAt:           now,
				UpdatedAt:           now,
				SnapshotAt:          &snapshotAt,
				SnapshotTotalWeight: 1500,
				WeightSnapshot:      map[uuid.UUID]int64{voterID: 500},
			},
			assertFn: func(t *testing.T, got map[string]any) {
				assert.Equal(t, proposalID, got["id"])
				assert.Equal(t, "Increase Quorum", got["title"])
				assert.Equal(t, "Raise quorum to 60%", got["description"])
				assert.Equal(t, "parameter_change", got["proposalType"])
				assert.Equal(t, creatorID, got["creatorId"])
				assert.Equal(t, governance.ProposalStatusPassed, got["status"])
				assert.Equal(t, 10, got["forVotes"])
				assert.Equal(t, 2, got["againstVotes"])
				assert.Equal(t, int64(1000), got["forWeight"])
				assert.Equal(t, int64(200), got["againstWeight"])
				assert.Equal(t, &executedAt, got["executedAt"])
				assert.Equal(t, &executableAt, got["executableAt"])
				assert.Equal(t, &cancelledAt, got["cancelledAt"])
				assert.Equal(t, 1, got["cancellationVotes"])
				assert.Equal(t, now, got["createdAt"])
				assert.Equal(t, now, got["updatedAt"])
				assert.Equal(t, governance.TimelockRule, got["timelockRule"])
				assert.Equal(t, governance.SnapshotRule, got["weightSnapshotRule"])
				assert.Equal(t, &snapshotAt, got["snapshotAt"])
				assert.Equal(t, int64(1500), got["snapshotTotalWeight"])
				assert.Equal(t, map[uuid.UUID]int64{voterID: 500}, got["weightSnapshot"])
			},
		},
		{
			name: "minimal proposal with nil optional fields",
			proposal: &governance.Proposal{
				ID:        proposalID,
				Title:     "Minimal",
				Status:    governance.ProposalStatusPending,
				CreatedAt: now,
				UpdatedAt: now,
			},
			assertFn: func(t *testing.T, got map[string]any) {
				assert.Equal(t, proposalID, got["id"])
				assert.Equal(t, "Minimal", got["title"])
				assert.Equal(t, governance.ProposalStatusPending, got["status"])
				assert.Nil(t, got["executedAt"])
				assert.Nil(t, got["executableAt"])
				assert.Nil(t, got["cancelledAt"])
				assert.Nil(t, got["snapshotAt"])
				assert.Nil(t, got["weightSnapshot"])
				assert.Equal(t, 0, got["forVotes"])
				assert.Equal(t, int64(0), got["snapshotTotalWeight"])
				assert.Equal(t, governance.TimelockRule, got["timelockRule"])
				assert.Equal(t, governance.SnapshotRule, got["weightSnapshotRule"])
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := proposalResponse(tc.proposal)
			tc.assertFn(t, got)
		})
	}
}
