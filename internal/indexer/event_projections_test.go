package indexer

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"github.com/lib/pq"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/stellar/go/xdr"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/moistello/backend/internal/domain/circle"
	"github.com/moistello/backend/internal/domain/contribution"
	"github.com/moistello/backend/internal/domain/payout"
	"github.com/moistello/backend/internal/domain/reputation"
	"github.com/moistello/backend/internal/domain/user"
)

func loadEventFixture(t *testing.T, filename string) ContractEvent {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", filename))
	require.NoError(t, err)
	var ev ContractEvent
	require.NoError(t, json.Unmarshal(raw, &ev))
	return ev
}

func newSQLBackedProcessor(t *testing.T, knownContracts ...string) (*EventProcessor, sqlmock.Sqlmock, *EventCounters, prometheus.Counter) {
	t.Helper()
	rawDB, mockDB, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { _ = rawDB.Close() })

	db := sqlx.NewDb(rawDB, "postgres")
	p := NewEventProcessor(
		db,
		nil,
		circle.NewRepository(db),
		contribution.NewRepository(db),
		payout.NewRepository(db),
		reputation.NewRepository(db),
		user.NewRepository(db),
	)
	reg := prometheus.NewRegistry()
	counters := NewEventCounters(reg)
	unknownCtr := prometheus.NewCounter(prometheus.CounterOpts{Name: "test_unknown_contract_events"})
	reg.MustRegister(unknownCtr)

	p.SetEventCounters(counters)
	p.unknownEvents = unknownCtr
	p.SetDeadLetterStore(NewDeadLetterStore(db))
	if len(knownContracts) > 0 {
		p.SetKnownContracts(knownContracts)
	}
	return p, mockDB, counters, unknownCtr
}

func mockCircleRow(cid, orgID uuid.UUID, contractID string) *sqlmock.Rows {
	now := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	cols := []string{
		"id", "contract_id", "community_id", "name", "description", "circle_type", "payout_type",
		"contribution_amount", "currency", "frequency", "max_members", "min_moi_score",
		"collateral_percent", "late_fee_percent", "grace_period_hours", "max_strikes",
		"member_count", "requires_invite", "start_date", "end_date", "status",
		"current_round", "total_contributions", "organizer_id", "created_at", "updated_at",
	}
	return sqlmock.NewRows(cols).AddRow(
		cid, contractID, nil, "Fixture Circle", "desc", "public", "fixed",
		100.0, "USDC", "weekly", 5, 0,
		10.0, 5.0, 24, 3,
		3, false, now, nil, "active",
		1, 200.0, orgID, now, now,
	)
}

func mockUserRow(uid uuid.UUID, wallet string, moiScore int) *sqlmock.Rows {
	now := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	cols := []string{
		"id", "wallet_address", "email", "phone", "display_name", "avatar_ipfs_hash",
		"country_code", "preferred_language", "moi_score", "role",
		"session_ttl_minutes", "password_hash", "totp_secret", "totp_enabled", "backup_codes",
		"email_verified", "passkey_credential_id", "notification_channels", "notifications_muted",
		"digest_enabled", "digest_interval_minutes", "push_token", "created_at", "updated_at", "deleted_at",
	}
	return sqlmock.NewRows(cols).AddRow(
		uid, wallet, nil, nil, nil, nil,
		nil, "en", moiScore, "user",
		60, nil, nil, false, pq.StringArray{},
		true, nil, pq.StringArray{"in_app"}, false,
		false, 60, nil, now, now, nil,
	)
}

func expectContractEventAuditInsert(mockDB sqlmock.Sqlmock, ev ContractEvent, closeTime time.Time) {
	mockDB.ExpectExec(`INSERT INTO contract_events \(tx_hash, ledger, contract_id, event_type, contract_version, payload, processed_at\)`).
		WithArgs(ev.TxHash, ev.Ledger, ev.ContractID, ev.EventType, ContractVersionUnknown, sqlmock.AnyArg(), closeTime).
		WillReturnResult(sqlmock.NewResult(1, 1))
}

func TestEventProjections_AllTwelveContractEvents(t *testing.T) {
	ctx := context.Background()
	closeTime := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	circleID := uuid.MustParse("550e8400-e29b-41d4-a716-446655440000")
	orgID := uuid.New()
	memberID := uuid.New()
	recipientID := uuid.New()
	bidderID := uuid.New()
	voterID := uuid.New()

	covered := make(map[string]bool)

	t.Run("01_CircleCreated_writes_contract_events_only", func(t *testing.T) {
		ev := loadEventFixture(t, "circle_created.golden.json")
		covered[ev.EventType] = true
		p, mockDB, counters, _ := newSQLBackedProcessor(t, ev.ContractID)

		mockDB.ExpectQuery(`FROM circles WHERE contract_id = \$1`).
			WithArgs(circleID.String()).
			WillReturnRows(mockCircleRow(circleID, orgID, circleID.String()))
		expectContractEventAuditInsert(mockDB, ev, closeTime)

		p.processContractEvents(ctx, ev.TxHash, []ContractEvent{ev}, closeTime)

		require.NoError(t, mockDB.ExpectationsWereMet())
		assert.Equal(t, 1.0, testutil.ToFloat64(counters.Decoded.WithLabelValues(EventCircleCreated)))
	})

	t.Run("02_MemberJoined_writes_circle_members_and_contract_events", func(t *testing.T) {
		ev := loadEventFixture(t, "member_joined.golden.json")
		covered[ev.EventType] = true
		p, mockDB, counters, _ := newSQLBackedProcessor(t, ev.ContractID)

		mockDB.ExpectQuery(`FROM circles WHERE contract_id = \$1`).
			WithArgs(circleID.String()).
			WillReturnRows(mockCircleRow(circleID, orgID, circleID.String()))
		mockDB.ExpectQuery(`FROM users WHERE wallet_address = \$1`).
			WithArgs("GMEMBER123").
			WillReturnRows(mockUserRow(memberID, "GMEMBER123", 100))
		mockDB.ExpectExec(`INSERT INTO circle_members \(circle_id, user_id, position, status, joined_at\)`).
			WithArgs(circleID, memberID, 0, circle.MemberStatusActive, closeTime).
			WillReturnResult(sqlmock.NewResult(1, 1))
		expectContractEventAuditInsert(mockDB, ev, closeTime)

		p.processContractEvents(ctx, ev.TxHash, []ContractEvent{ev}, closeTime)

		require.NoError(t, mockDB.ExpectationsWereMet())
		assert.Equal(t, 1.0, testutil.ToFloat64(counters.Decoded.WithLabelValues(EventMemberJoined)))
	})

	t.Run("03_ContributionReceived_writes_contributions_and_updates_circles_atomically", func(t *testing.T) {
		ev := loadEventFixture(t, "contribution_received.golden.json")
		covered[ev.EventType] = true
		p, mockDB, counters, _ := newSQLBackedProcessor(t, ev.ContractID)

		mockDB.ExpectQuery(`FROM circles WHERE contract_id = \$1`).
			WithArgs(circleID.String()).
			WillReturnRows(mockCircleRow(circleID, orgID, circleID.String()))
		mockDB.ExpectQuery(`FROM users WHERE wallet_address = \$1`).
			WithArgs("GMEMBER123").
			WillReturnRows(mockUserRow(memberID, "GMEMBER123", 100))

		mockDB.ExpectBegin()
		mockDB.ExpectExec(`SELECT pg_advisory_xact_lock`).
			WithArgs(circleLockKey(circleID)).
			WillReturnResult(sqlmock.NewResult(0, 1))
		mockDB.ExpectExec(`INSERT INTO contributions`).
			WithArgs(sqlmock.AnyArg(), circleID, memberID, 1, 100.0, ev.TxHash, contribution.StatusConfirmed, true, false, contribution.VerificationStatus(""), sqlmock.AnyArg(), sqlmock.AnyArg()).
			WillReturnResult(sqlmock.NewResult(1, 1))
		mockDB.ExpectQuery(`SELECT COUNT\(DISTINCT user_id\) FROM contributions`).
			WithArgs(circleID, 1).
			WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(3))
		mockDB.ExpectQuery(`SELECT COUNT\(\*\) FROM circle_members`).
			WithArgs(circleID).
			WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(3))
		mockDB.ExpectExec(`UPDATE circles SET total_contributions = total_contributions \+ \$2`).
			WithArgs(circleID, 100.0, true, 2).
			WillReturnResult(sqlmock.NewResult(0, 1))
		mockDB.ExpectCommit()

		expectContractEventAuditInsert(mockDB, ev, closeTime)

		p.processContractEvents(ctx, ev.TxHash, []ContractEvent{ev}, closeTime)

		require.NoError(t, mockDB.ExpectationsWereMet())
		assert.Equal(t, 1.0, testutil.ToFloat64(counters.Decoded.WithLabelValues(EventContributionReceived)))
	})

	t.Run("04_PayoutExecuted_writes_payouts_and_advances_circles_round", func(t *testing.T) {
		ev := loadEventFixture(t, "payout_executed.golden.json")
		covered[ev.EventType] = true
		p, mockDB, counters, _ := newSQLBackedProcessor(t, ev.ContractID)

		mockDB.ExpectQuery(`FROM circles WHERE contract_id = \$1`).
			WithArgs(circleID.String()).
			WillReturnRows(mockCircleRow(circleID, orgID, circleID.String()))
		mockDB.ExpectQuery(`FROM users WHERE wallet_address = \$1`).
			WithArgs("GRECIPIENT123").
			WillReturnRows(mockUserRow(recipientID, "GRECIPIENT123", 100))

		mockDB.ExpectBegin()
		mockDB.ExpectExec(`SELECT pg_advisory_xact_lock`).
			WithArgs(circleLockKey(circleID)).
			WillReturnResult(sqlmock.NewResult(0, 1))
		mockDB.ExpectExec(`INSERT INTO payouts`).
			WithArgs(sqlmock.AnyArg(), circleID, recipientID, 1, 500.0, 0.0, ev.TxHash, payout.PayoutTypeRandom, false, payout.VerificationStatus(""), sqlmock.AnyArg()).
			WillReturnResult(sqlmock.NewResult(1, 1))
		mockDB.ExpectExec(`UPDATE circles SET current_round = GREATEST\(current_round, \$2\)`).
			WithArgs(circleID, 2).
			WillReturnResult(sqlmock.NewResult(0, 1))
		mockDB.ExpectCommit()

		expectContractEventAuditInsert(mockDB, ev, closeTime)

		p.processContractEvents(ctx, ev.TxHash, []ContractEvent{ev}, closeTime)

		require.NoError(t, mockDB.ExpectationsWereMet())
		assert.Equal(t, 1.0, testutil.ToFloat64(counters.Decoded.WithLabelValues(EventPayoutExecuted)))
	})

	t.Run("05_LateReported_writes_contract_events_only", func(t *testing.T) {
		ev := loadEventFixture(t, "late_reported.golden.json")
		covered[ev.EventType] = true
		p, mockDB, counters, _ := newSQLBackedProcessor(t, ev.ContractID)

		mockDB.ExpectQuery(`FROM circles WHERE contract_id = \$1`).
			WithArgs(circleID.String()).
			WillReturnRows(mockCircleRow(circleID, orgID, circleID.String()))
		mockDB.ExpectQuery(`FROM users WHERE wallet_address = \$1`).
			WithArgs("GMEMBER123").
			WillReturnRows(mockUserRow(memberID, "GMEMBER123", 100))
		expectContractEventAuditInsert(mockDB, ev, closeTime)

		p.processContractEvents(ctx, ev.TxHash, []ContractEvent{ev}, closeTime)

		require.NoError(t, mockDB.ExpectationsWereMet())
		assert.Equal(t, 1.0, testutil.ToFloat64(counters.Decoded.WithLabelValues(EventLateReported)))
	})

	t.Run("06_MemberExited_updates_circle_members_status_to_exited", func(t *testing.T) {
		ev := loadEventFixture(t, "member_exited.golden.json")
		covered[ev.EventType] = true
		p, mockDB, counters, _ := newSQLBackedProcessor(t, ev.ContractID)

		mockDB.ExpectQuery(`FROM circles WHERE contract_id = \$1`).
			WithArgs(circleID.String()).
			WillReturnRows(mockCircleRow(circleID, orgID, circleID.String()))
		mockDB.ExpectQuery(`FROM users WHERE wallet_address = \$1`).
			WithArgs("GMEMBER123").
			WillReturnRows(mockUserRow(memberID, "GMEMBER123", 100))
		mockDB.ExpectExec(`UPDATE circle_members SET status = \$1 WHERE circle_id = \$2 AND user_id = \$3`).
			WithArgs(circle.MemberStatusExited, circleID, memberID).
			WillReturnResult(sqlmock.NewResult(0, 1))
		expectContractEventAuditInsert(mockDB, ev, closeTime)

		p.processContractEvents(ctx, ev.TxHash, []ContractEvent{ev}, closeTime)

		require.NoError(t, mockDB.ExpectationsWereMet())
		assert.Equal(t, 1.0, testutil.ToFloat64(counters.Decoded.WithLabelValues(EventMemberExited)))
	})

	t.Run("07_DefaultRecorded_updates_reputation_snapshots_and_users_moi_score", func(t *testing.T) {
		ev := loadEventFixture(t, "default_recorded.golden.json")
		covered[ev.EventType] = true
		p, mockDB, counters, _ := newSQLBackedProcessor(t, ev.ContractID)

		mockDB.ExpectQuery(`FROM users WHERE wallet_address = \$1`).
			WithArgs("GMEMBER123").
			WillReturnRows(mockUserRow(memberID, "GMEMBER123", 400))
		mockDB.ExpectQuery(`FROM reputation_snapshots WHERE user_id = \$1`).
			WithArgs(memberID).
			WillReturnRows(sqlmock.NewRows([]string{"user_id", "score", "level", "breakdown", "month", "created_at"}).
				AddRow(memberID, 400, "Silver", []byte(`{}`), closeTime, closeTime))
		mockDB.ExpectExec(`INSERT INTO reputation_snapshots`).
			WithArgs(memberID, 350, "Silver", sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg(), 350, "Silver", sqlmock.AnyArg(), sqlmock.AnyArg()).
			WillReturnResult(sqlmock.NewResult(1, 1))
		mockDB.ExpectExec(`UPDATE users SET moi_score = \$1, updated_at = NOW\(\) WHERE id = \$2`).
			WithArgs(350, memberID).
			WillReturnResult(sqlmock.NewResult(0, 1))
		expectContractEventAuditInsert(mockDB, ev, closeTime)

		p.processContractEvents(ctx, ev.TxHash, []ContractEvent{ev}, closeTime)

		require.NoError(t, mockDB.ExpectationsWereMet())
		assert.Equal(t, 1.0, testutil.ToFloat64(counters.Decoded.WithLabelValues(EventDefaultRecorded)))
	})

	t.Run("08_CircleCompleted_updates_circles_status_and_total_contributions", func(t *testing.T) {
		ev := loadEventFixture(t, "circle_completed.golden.json")
		covered[ev.EventType] = true
		p, mockDB, counters, _ := newSQLBackedProcessor(t, ev.ContractID)

		mockDB.ExpectQuery(`FROM circles WHERE contract_id = \$1`).
			WithArgs(circleID.String()).
			WillReturnRows(mockCircleRow(circleID, orgID, circleID.String()))
		mockDB.ExpectExec(`UPDATE circles SET`).
			WillReturnResult(sqlmock.NewResult(0, 1))
		expectContractEventAuditInsert(mockDB, ev, closeTime)

		p.processContractEvents(ctx, ev.TxHash, []ContractEvent{ev}, closeTime)

		require.NoError(t, mockDB.ExpectationsWereMet())
		assert.Equal(t, 1.0, testutil.ToFloat64(counters.Decoded.WithLabelValues(EventCircleCompleted)))
	})

	t.Run("09_AuctionBid_upserts_circle_auction_bids", func(t *testing.T) {
		ev := loadEventFixture(t, "auction_bid.golden.json")
		covered[ev.EventType] = true
		p, mockDB, counters, _ := newSQLBackedProcessor(t, ev.ContractID)

		mockDB.ExpectQuery(`FROM circles WHERE contract_id = \$1`).
			WithArgs(circleID.String()).
			WillReturnRows(mockCircleRow(circleID, orgID, circleID.String()))
		mockDB.ExpectQuery(`FROM users WHERE wallet_address = \$1`).
			WithArgs("GBIDDER123").
			WillReturnRows(mockUserRow(bidderID, "GBIDDER123", 100))
		mockDB.ExpectExec(`INSERT INTO circle_auction_bids`).
			WithArgs(sqlmock.AnyArg(), circleID, bidderID, 2, 250.0, sqlmock.AnyArg()).
			WillReturnResult(sqlmock.NewResult(1, 1))
		expectContractEventAuditInsert(mockDB, ev, closeTime)

		p.processContractEvents(ctx, ev.TxHash, []ContractEvent{ev}, closeTime)

		require.NoError(t, mockDB.ExpectationsWereMet())
		assert.Equal(t, 1.0, testutil.ToFloat64(counters.Decoded.WithLabelValues(EventAuctionBid)))
	})

	t.Run("10_VoteCast_inserts_circle_votes", func(t *testing.T) {
		ev := loadEventFixture(t, "vote_cast.golden.json")
		covered[ev.EventType] = true
		p, mockDB, counters, _ := newSQLBackedProcessor(t, ev.ContractID)

		mockDB.ExpectQuery(`FROM circles WHERE contract_id = \$1`).
			WithArgs(circleID.String()).
			WillReturnRows(mockCircleRow(circleID, orgID, circleID.String()))
		mockDB.ExpectQuery(`FROM users WHERE wallet_address = \$1`).
			WithArgs("GVOTER123").
			WillReturnRows(mockUserRow(voterID, "GVOTER123", 100))
		mockDB.ExpectQuery(`FROM users WHERE wallet_address = \$1`).
			WithArgs("GRECIPIENT123").
			WillReturnRows(mockUserRow(recipientID, "GRECIPIENT123", 100))
		mockDB.ExpectExec(`INSERT INTO circle_votes`).
			WithArgs(sqlmock.AnyArg(), circleID, voterID, recipientID, 2, sqlmock.AnyArg()).
			WillReturnResult(sqlmock.NewResult(1, 1))
		expectContractEventAuditInsert(mockDB, ev, closeTime)

		p.processContractEvents(ctx, ev.TxHash, []ContractEvent{ev}, closeTime)

		require.NoError(t, mockDB.ExpectationsWereMet())
		assert.Equal(t, 1.0, testutil.ToFloat64(counters.Decoded.WithLabelValues(EventVoteCast)))
	})

	t.Run("11_DisputeRaised_freezes_circles_and_inserts_circle_disputes", func(t *testing.T) {
		ev := loadEventFixture(t, "dispute_raised.golden.json")
		covered[ev.EventType] = true
		p, mockDB, counters, _ := newSQLBackedProcessor(t, ev.ContractID)

		mockDB.ExpectQuery(`FROM circles WHERE contract_id = \$1`).
			WithArgs(circleID.String()).
			WillReturnRows(mockCircleRow(circleID, orgID, circleID.String()))
		mockDB.ExpectExec(`UPDATE circles SET`).
			WillReturnResult(sqlmock.NewResult(0, 1))
		mockDB.ExpectQuery(`FROM users WHERE wallet_address = \$1`).
			WithArgs("GMEMBER123").
			WillReturnRows(mockUserRow(memberID, "GMEMBER123", 100))
		mockDB.ExpectExec(`INSERT INTO circle_disputes`).
			WithArgs(circleID.String(), memberID.String(), "Dispute raised via on-chain event", "evidence_hash: sha256:deadbeef, tx_hash: tx-dispute-raised-123", sqlmock.AnyArg()).
			WillReturnResult(sqlmock.NewResult(1, 1))
		expectContractEventAuditInsert(mockDB, ev, closeTime)

		p.processContractEvents(ctx, ev.TxHash, []ContractEvent{ev}, closeTime)

		require.NoError(t, mockDB.ExpectationsWereMet())
		assert.Equal(t, 1.0, testutil.ToFloat64(counters.Decoded.WithLabelValues(EventDisputeRaised)))
	})

	t.Run("12_FeeDeposited_inserts_treasury_fees", func(t *testing.T) {
		ev := loadEventFixture(t, "fee_deposited.golden.json")
		covered[ev.EventType] = true
		p, mockDB, counters, _ := newSQLBackedProcessor(t, ev.ContractID)

		mockDB.ExpectExec(`INSERT INTO treasury_fees \(circle_id, amount, tx_hash, ledger, created_at\)`).
			WithArgs(circleID.String(), 12.5, ev.TxHash, ev.Ledger, closeTime).
			WillReturnResult(sqlmock.NewResult(1, 1))
		expectContractEventAuditInsert(mockDB, ev, closeTime)

		p.processContractEvents(ctx, ev.TxHash, []ContractEvent{ev}, closeTime)

		require.NoError(t, mockDB.ExpectationsWereMet())
		assert.Equal(t, 1.0, testutil.ToFloat64(counters.Decoded.WithLabelValues(EventFeeDeposited)))
	})

	// Guarantee every single declared event type constant was exercised.
	for _, evType := range knownEventTypes() {
		assert.True(t, covered[evType], "event type %s must be covered by projection tests", evType)
	}
	assert.Len(t, covered, 12)
}

func TestEventProjections_UnknownEventTypeQuarantinedWithoutCorruptState(t *testing.T) {
	ctx := context.Background()
	closeTime := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)

	unknownEv := ContractEvent{
		ContractID: "CCIRCLE1234567890",
		EventType:  "CollateralSlashed",
		Ledger:     200001,
		TxHash:     "tx-unknown-event-1",
		Payload:    map[string]any{"circle_id": "550e8400-e29b-41d4-a716-446655440000", "amount": 99.0},
	}
	validSibling := loadEventFixture(t, "fee_deposited.golden.json")

	p, mockDB, counters, _ := newSQLBackedProcessor(t, "CCIRCLE1234567890")

	// Unknown event type must be quarantined into indexer_dead_letter with zero domain writes.
	mockDB.ExpectQuery(`INSERT INTO indexer_dead_letter`).
		WithArgs("stellar", unknownEv.TxHash, unknownEv.Ledger, "unknown contract event type: CollateralSlashed", 1, sqlmock.AnyArg()).
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(uuid.New().String()))

	// Valid sibling event in the same batch must still project cleanly into treasury_fees.
	mockDB.ExpectExec(`INSERT INTO treasury_fees \(circle_id, amount, tx_hash, ledger, created_at\)`).
		WithArgs("550e8400-e29b-41d4-a716-446655440000", 12.5, validSibling.TxHash, validSibling.Ledger, closeTime).
		WillReturnResult(sqlmock.NewResult(1, 1))

	// Audit log captures both raw events.
	expectContractEventAuditInsert(mockDB, unknownEv, closeTime)
	expectContractEventAuditInsert(mockDB, validSibling, closeTime)

	p.processContractEvents(ctx, "tx-batch-mixed", []ContractEvent{unknownEv, validSibling}, closeTime)

	require.NoError(t, mockDB.ExpectationsWereMet())
	assert.Equal(t, 1.0, testutil.ToFloat64(counters.Received.WithLabelValues("CollateralSlashed")))
	assert.Equal(t, 1.0, testutil.ToFloat64(counters.Decoded.WithLabelValues(EventFeeDeposited)))
}

func TestEventProjections_UnknownContractQuarantinedWithoutDomainWrites(t *testing.T) {
	ctx := context.Background()
	closeTime := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)

	strangerEv := ContractEvent{
		ContractID: "CSTRANGER999999999",
		EventType:  EventFeeDeposited,
		Ledger:     200002,
		TxHash:     "tx-stranger-contract",
		Payload:    map[string]any{"circle_id": "550e8400-e29b-41d4-a716-446655440000", "amount": 500.0},
	}

	p, mockDB, counters, unknownCtr := newSQLBackedProcessor(t, "CCIRCLE1234567890")

	// Zero writes to treasury_fees or any domain table; quarantined in indexer_dead_letter + audit row.
	mockDB.ExpectQuery(`INSERT INTO indexer_dead_letter`).
		WithArgs("stellar", strangerEv.TxHash, strangerEv.Ledger, "unknown contract CSTRANGER999999999 for event FeeDeposited", 1, sqlmock.AnyArg()).
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(uuid.New().String()))
	expectContractEventAuditInsert(mockDB, strangerEv, closeTime)

	p.processContractEvents(ctx, strangerEv.TxHash, []ContractEvent{strangerEv}, closeTime)

	require.NoError(t, mockDB.ExpectationsWereMet())
	assert.Equal(t, 1.0, testutil.ToFloat64(unknownCtr))
	assert.Equal(t, 1.0, testutil.ToFloat64(counters.DLQ.WithLabelValues(EventFeeDeposited)))
	assert.Equal(t, 0.0, testutil.ToFloat64(counters.Decoded.WithLabelValues(EventFeeDeposited)))
}

func TestEventProjections_MalformedXDRQuarantinedWithoutStalling(t *testing.T) {
	ctx := context.Background()
	p, mockDB, counters, _ := newSQLBackedProcessor(t, "CCIRCLE1234567890")

	badTx := &Transaction{
		Hash:   "tx-corrupt-xdr",
		Ledger: 200003,
		Operations: []Operation{
			{
				Type:          "invoke_host_function",
				ResultMetaXDR: "not-valid-base64!!!",
			},
		},
	}

	// Expect quarantine write to indexer_dead_letter and zero domain table mutations.
	mockDB.ExpectQuery(`INSERT INTO indexer_dead_letter`).
		WithArgs("stellar", badTx.Hash, badTx.Ledger, sqlmock.AnyArg(), 1, sqlmock.AnyArg()).
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(uuid.New().String()))

	err := p.ProcessTransaction(ctx, badTx)
	require.NoError(t, err, "malformed XDR must be quarantined rather than stalling the poll loop")
	require.NoError(t, mockDB.ExpectationsWereMet())
	assert.Equal(t, 0, testutil.CollectAndCount(counters.Received))
}

func TestEventProjections_MalformedContractEventInMetaSkippedWhileValidSiblingProjects(t *testing.T) {
	ctx := context.Background()
	closeTime := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)

	var contractHash xdr.ContractId
	copy(contractHash[:], []byte("12345678901234567890123456789012"))
	sym := xdr.ScSymbol(EventFeeDeposited)
	val := xdr.Int64(10)

	// Build a TransactionMeta V3 with 1 malformed event (empty topics) + 1 valid FeeDeposited event.
	malformedEv := xdr.ContractEvent{
		Type:       xdr.ContractEventTypeContract,
		ContractId: &contractHash,
		Body: xdr.ContractEventBody{
			V: 0,
			V0: &xdr.ContractEventV0{
				Topics: []xdr.ScVal{}, // malformed: no topic[0]
				Data:   xdr.ScVal{Type: xdr.ScValTypeScvVoid},
			},
		},
	}
	validEv := xdr.ContractEvent{
		Type:       xdr.ContractEventTypeContract,
		ContractId: &contractHash,
		Body: xdr.ContractEventBody{
			V: 0,
			V0: &xdr.ContractEventV0{
				Topics: []xdr.ScVal{{Type: xdr.ScValTypeScvSymbol, Sym: &sym}},
				Data:   xdr.ScVal{Type: xdr.ScValTypeScvI64, I64: &val},
			},
		},
	}

	meta := xdr.TransactionMeta{
		V: 3,
		V3: &xdr.TransactionMetaV3{
			SorobanMeta: &xdr.SorobanTransactionMeta{
				Events:      []xdr.ContractEvent{malformedEv, validEv},
				ReturnValue: xdr.ScVal{Type: xdr.ScValTypeScvVoid},
			},
		},
	}
	rawMeta, err := meta.MarshalBinary()
	require.NoError(t, err)
	metaB64 := base64.StdEncoding.EncodeToString(rawMeta)

	p, mockDB, counters, _ := newSQLBackedProcessor(t)

	// Valid sibling FeeDeposited writes to treasury_fees and contract_events;
	// malformed event is skipped and counted in DecodeSkipped.
	mockDB.ExpectExec(`INSERT INTO treasury_fees`).
		WithArgs("", 0.0, "tx-mixed-meta", int64(200004), closeTime).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mockDB.ExpectExec(`INSERT INTO contract_events`).
		WithArgs("tx-mixed-meta", int64(200004), sqlmock.AnyArg(), EventFeeDeposited, ContractVersionUnknown, sqlmock.AnyArg(), closeTime).
		WillReturnResult(sqlmock.NewResult(1, 1))

	err = p.ProcessTransaction(ctx, &Transaction{
		Hash:            "tx-mixed-meta",
		Ledger:          200004,
		LedgerCloseTime: closeTime,
		Operations: []Operation{
			{
				Type:          "invoke_host_function",
				ResultMetaXDR: metaB64,
			},
		},
	})
	require.NoError(t, err)
	require.NoError(t, mockDB.ExpectationsWereMet())
	assert.Equal(t, 1.0, testutil.ToFloat64(counters.DecodeSkipped.WithLabelValues("malformed_event")))
	assert.Equal(t, 1.0, testutil.ToFloat64(counters.Decoded.WithLabelValues(EventFeeDeposited)))
}
