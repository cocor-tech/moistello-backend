package incentives

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sync"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestApplyReferralCode_SameInviteeConcurrentDifferentCodes_SingleReward(t *testing.T) {
	repo := newMockRepository()
	svc := NewService(repo)
	inviteeID := uuid.New()

	codes := make([]string, 8)
	for i := range codes {
		code := fmt.Sprintf("ref-code-%02d", i)
		codes[i] = code
		repo.referralCodeMap[code] = &Referral{
			ID:           uuid.New(),
			ReferrerID:   uuid.New(),
			ReferredID:   uuid.Nil,
			ReferralCode: code,
			Status:       "pending",
		}
	}

	var wg sync.WaitGroup
	errs := make(chan error, len(codes))
	for _, c := range codes {
		wg.Add(1)
		go func(code string) {
			defer wg.Done()
			if err := svc.ApplyReferralCode(context.Background(), inviteeID.String(), code); err != nil {
				errs <- err
			}
		}(c)
	}
	wg.Wait()
	close(errs)

	var conflictCount int
	for err := range errs {
		assert.ErrorIs(t, err, ErrInviteeAlreadyReferred)
		conflictCount++
	}
	assert.Equal(t, len(codes)-1, conflictCount)
	require.Len(t, repo.createdIncentives, 1, "same invitee must trigger at most one referral reward")
	assert.Equal(t, inviteeID.String(), repo.createdIncentives[0].Metadata.String)

	// Subsequent retry by the same invitee must also fail cleanly.
	err := svc.ApplyReferralCode(context.Background(), inviteeID.String(), codes[len(codes)-1])
	assert.ErrorIs(t, err, ErrInviteeAlreadyReferred)
	assert.Len(t, repo.createdIncentives, 1)
}

func TestApplyReferralCode_RejectsPreExistingRewardForInvitee(t *testing.T) {
	repo := newMockRepository()
	referrerID := uuid.New()
	inviteeID := uuid.New()
	repo.referralCodeMap["freshcode"] = &Referral{
		ID:           uuid.New(),
		ReferrerID:   referrerID,
		ReferredID:   uuid.Nil,
		ReferralCode: "freshcode",
		Status:       "pending",
	}
	repo.userIncentives = []Incentive{{
		ID:       uuid.New(),
		UserID:   referrerID,
		Type:     IncentiveTypeReferral,
		Status:   IncentiveStatusPending,
		Metadata: sql.NullString{String: inviteeID.String(), Valid: true},
	}}

	err := NewService(repo).ApplyReferralCode(context.Background(), inviteeID.String(), "freshcode")
	require.Error(t, err)
	assert.Contains(t, err.Error(), ErrDuplicateReferralReward.Error())
	assert.Empty(t, repo.createdIncentives)
}

func TestPostgresRepository_TransactAndDuplicateInviteeGuard(t *testing.T) {
	rawDB, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer rawDB.Close()
	db := sqlx.NewDb(rawDB, "postgres")
	repo := NewPostgresRepository(db)

	inviteeID := uuid.New()
	mock.ExpectBegin()
	mock.ExpectExec("UPDATE referrals SET referred_id").
		WithArgs(inviteeID, "completed", "code-dup").
		WillReturnError(errors.New("pq: duplicate key value violates unique constraint \"uq_referrals_referred_id\""))
	mock.ExpectRollback()

	err = repo.Transact(context.Background(), func(txRepo Repository) error {
		return txRepo.UpdateReferral(context.Background(), &Referral{
			ReferredID:   inviteeID,
			ReferralCode: "code-dup",
			Status:       "completed",
		})
	})
	assert.ErrorIs(t, err, ErrInviteeAlreadyReferred)
	require.NoError(t, mock.ExpectationsWereMet())
}
