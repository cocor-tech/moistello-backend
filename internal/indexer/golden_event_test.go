package indexer_test

import (
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"testing"

	"github.com/moistello/backend/internal/indexer"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var updateGoldens = flag.Bool("update", false, "update golden snapshot files")

func TestGolden_EventDecoding(t *testing.T) {
	testCases := []struct {
		name       string
		event      indexer.ContractEvent
		goldenFile string
	}{
		{
			name: "CircleCreated",
			event: indexer.ContractEvent{
				ContractID: "CCIRCLE1234567890",
				EventType:  indexer.EventCircleCreated,
				Ledger:     123456,
				TxHash:     "tx-circle-created-123",
				Payload: map[string]any{
					"circle_id":   "550e8400-e29b-41d4-a716-446655440000",
					"creator":     "GCREATOR123",
					"config_hash": "a1b2c3d4e5f6",
				},
			},
			goldenFile: "circle_created.golden.json",
		},
		{
			name: "ContributionReceived",
			event: indexer.ContractEvent{
				ContractID: "CCIRCLE1234567890",
				EventType:  indexer.EventContributionReceived,
				Ledger:     123457,
				TxHash:     "tx-contrib-123",
				Payload: map[string]any{
					"circle_id": "550e8400-e29b-41d4-a716-446655440000",
					"member":    "GMEMBER123",
					"amount":    100.0,
					"round":     float64(1),
				},
			},
			goldenFile: "contribution_received.golden.json",
		},
		{
			name: "PayoutExecuted",
			event: indexer.ContractEvent{
				ContractID: "CCIRCLE1234567890",
				EventType:  indexer.EventPayoutExecuted,
				Ledger:     123458,
				TxHash:     "tx-payout-123",
				Payload: map[string]any{
					"circle_id":  "550e8400-e29b-41d4-a716-446655440000",
					"recipient":  "GRECIPIENT123",
					"amount":     500.0,
					"fee_amount": 5.0,
					"round":      float64(1),
				},
			},
			goldenFile: "payout_executed.golden.json",
		},
		{
			name: "MemberJoined",
			event: indexer.ContractEvent{
				ContractID: "CCIRCLE1234567890",
				EventType:  indexer.EventMemberJoined,
				Ledger:     123459,
				TxHash:     "tx-member-joined-123",
				Payload: map[string]any{
					"circle_id":           "550e8400-e29b-41d4-a716-446655440000",
					"member":              "GMEMBER123",
					"contribution_amount": 100.0,
				},
			},
			goldenFile: "member_joined.golden.json",
		},
		{
			name: "LateReported",
			event: indexer.ContractEvent{
				ContractID: "CCIRCLE1234567890",
				EventType:  indexer.EventLateReported,
				Ledger:     123460,
				TxHash:     "tx-late-reported-123",
				Payload: map[string]any{
					"circle_id":      "550e8400-e29b-41d4-a716-446655440000",
					"member":         "GMEMBER123",
					"penalty_amount": 5.0,
					"strikes":        float64(1),
				},
			},
			goldenFile: "late_reported.golden.json",
		},
		{
			name: "MemberExited",
			event: indexer.ContractEvent{
				ContractID: "CCIRCLE1234567890",
				EventType:  indexer.EventMemberExited,
				Ledger:     123461,
				TxHash:     "tx-member-exited-123",
				Payload: map[string]any{
					"circle_id": "550e8400-e29b-41d4-a716-446655440000",
					"member":    "GMEMBER123",
					"penalty":   10.0,
				},
			},
			goldenFile: "member_exited.golden.json",
		},
		{
			name: "DefaultRecorded",
			event: indexer.ContractEvent{
				ContractID: "CCIRCLE1234567890",
				EventType:  indexer.EventDefaultRecorded,
				Ledger:     123462,
				TxHash:     "tx-default-recorded-123",
				Payload: map[string]any{
					"circle_id": "550e8400-e29b-41d4-a716-446655440000",
					"member":    "GMEMBER123",
				},
			},
			goldenFile: "default_recorded.golden.json",
		},
		{
			name: "CircleCompleted",
			event: indexer.ContractEvent{
				ContractID: "CCIRCLE1234567890",
				EventType:  indexer.EventCircleCompleted,
				Ledger:     123463,
				TxHash:     "tx-circle-completed-123",
				Payload: map[string]any{
					"circle_id":           "550e8400-e29b-41d4-a716-446655440000",
					"total_contributions": 1500.0,
				},
			},
			goldenFile: "circle_completed.golden.json",
		},
		{
			name: "AuctionBid",
			event: indexer.ContractEvent{
				ContractID: "CCIRCLE1234567890",
				EventType:  indexer.EventAuctionBid,
				Ledger:     123464,
				TxHash:     "tx-auction-bid-123",
				Payload: map[string]any{
					"circle_id":     "550e8400-e29b-41d4-a716-446655440000",
					"bidder":        "GBIDDER123",
					"discount_bips": float64(250),
					"round":         float64(2),
				},
			},
			goldenFile: "auction_bid.golden.json",
		},
		{
			name: "VoteCast",
			event: indexer.ContractEvent{
				ContractID: "CCIRCLE1234567890",
				EventType:  indexer.EventVoteCast,
				Ledger:     123465,
				TxHash:     "tx-vote-cast-123",
				Payload: map[string]any{
					"circle_id": "550e8400-e29b-41d4-a716-446655440000",
					"voter":     "GVOTER123",
					"vote_for":  "GRECIPIENT123",
					"round":     float64(2),
				},
			},
			goldenFile: "vote_cast.golden.json",
		},
		{
			name: "DisputeRaised",
			event: indexer.ContractEvent{
				ContractID: "CCIRCLE1234567890",
				EventType:  indexer.EventDisputeRaised,
				Ledger:     123466,
				TxHash:     "tx-dispute-raised-123",
				Payload: map[string]any{
					"circle_id":     "550e8400-e29b-41d4-a716-446655440000",
					"member":        "GMEMBER123",
					"evidence_hash": "sha256:deadbeef",
				},
			},
			goldenFile: "dispute_raised.golden.json",
		},
		{
			name: "FeeDeposited",
			event: indexer.ContractEvent{
				ContractID: "CCIRCLE1234567890",
				EventType:  indexer.EventFeeDeposited,
				Ledger:     123467,
				TxHash:     "tx-fee-deposited-123",
				Payload: map[string]any{
					"circle_id": "550e8400-e29b-41d4-a716-446655440000",
					"amount":    12.5,
				},
			},
			goldenFile: "fee_deposited.golden.json",
		},
	}

	// Ensure every one of the 12 contract event types has a golden fixture.
	require.Len(t, testCases, 12)

	testDataDir := filepath.Join("testdata")
	_ = os.MkdirAll(testDataDir, 0755)

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			filePath := filepath.Join(testDataDir, tc.goldenFile)
			actualBytes, err := json.MarshalIndent(tc.event, "", "  ")
			require.NoError(t, err)

			if *updateGoldens {
				err := os.WriteFile(filePath, actualBytes, 0644)
				require.NoError(t, err)
			}

			expectedBytes, err := os.ReadFile(filePath)
			require.NoError(t, err, "golden file must exist; run with -update to generate")

			var expected, actual indexer.ContractEvent
			require.NoError(t, json.Unmarshal(expectedBytes, &expected))
			require.NoError(t, json.Unmarshal(actualBytes, &actual))

			assert.Equal(t, expected, actual)
		})
	}
}
