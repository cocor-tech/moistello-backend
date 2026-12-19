package handler

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/moistello/backend/internal/domain/governance"
)

func TestProposalResponse(t *testing.T) {
	t.Parallel()

	now := time.Now().UTC().Truncate(time.Second)
	execAt := now.Add(24 * time.Hour)
	cancelledAt := now.Add(2 * time.Hour)
	snapshotAt := now.Add(-1 * time.Hour)

	tests := []struct {
		name     string
		proposal *governance.Proposal
		check    func(t *testing.T, got map[string]any)
	}{
		{
			name: "populated proposal",
			proposal: &governance.Proposal{
				ID:                  "prop-1",
				Title:               "Increase Quorum",
				Description:         "Raise quorum to 60%",
				ProposalType:        "parameter",
				CreatorID:           "user-1",
				Status:              "active",
				ForVotes:            10,
				AgainstVotes:        2,
				ForWeight:           100.5,
				AgainstWeight:       20.0,
				ExecutedAt:          &now,
				ExecutableAt:        &execAt,
				CancelledAt:         &cancelledAt,
				CancellationVotes:   1,
				CreatedAt:           now,
				UpdatedAt:           now,
				SnapshotAt:          &snapshotAt,
				SnapshotTotalWeight: 120.5,
				WeightSnapshot:      map[string]float64{"user-1": 100.5},
			},
			check: func(t *testing.T, got map[string]any) {
				assert.Equal(t, "prop-1", got["id"])
				assert.Equal(t, "Increase Quorum", got["title"])
				assert.Equal(t, "Raise quorum to 60%", got["description"])
				assert.Equal(t, "parameter", got["proposalType"])
				assert.Equal(t, "user-1", got["creatorId"])
				assert.Equal(t, "active", got["status"])
				assert.Equal(t, 10, got["forVotes"])
				assert.Equal(t, 2, got["againstVotes"])
				assert.Equal(t, 100.5, got["forWeight"])
				assert.Equal(t, 20.0, got["againstWeight"])
				assert.Equal(t, &now, got["executedAt"])
				assert.Equal(t, &execAt, got["executableAt"])
				assert.Equal(t, &cancelledAt, got["cancelledAt"])
				assert.Equal(t, 1, got["cancellationVotes"])
				assert.Equal(t, now, got["createdAt"])
				assert.Equal(t, now, got["updatedAt"])
				assert.Equal(t, governance.TimelockRule, got["timelockRule"])
				assert.Equal(t, governance.SnapshotRule, got["weightSnapshotRule"])
				assert.Equal(t, &snapshotAt, got["snapshotAt"])
				assert.Equal(t, 120.5, got["snapshotTotalWeight"])
				assert.Equal(t, map[string]float64{"user-1": 100.5}, got["weightSnapshot"])
			},
		},
		{
			name:     "zero-value proposal",
			proposal: &governance.Proposal{},
			check: func(t *testing.T, got map[string]any) {
				assert.Equal(t, "", got["id"])
				assert.Equal(t, 0, got["forVotes"])
				assert.Nil(t, got["executedAt"])
				assert.Nil(t, got["executableAt"])
				assert.Nil(t, got["cancelledAt"])
				assert.Nil(t, got["snapshotAt"])
				assert.Equal(t, governance.TimelockRule, got["timelockRule"])
				assert.Equal(t, governance.SnapshotRule, got["weightSnapshotRule"])
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := proposalResponse(tc.proposal)
			require.NotNil(t, got)
			tc.check(t, got)
		})
	}
}
