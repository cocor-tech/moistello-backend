package handler_test

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/moistello/backend/internal/api/handler"
	"github.com/moistello/backend/internal/domain/contribution"
)

type stubContributionService struct{}

func (s *stubContributionService) Record(ctx context.Context, input contribution.RecordInput) (*contribution.Contribution, error) {
	return nil, nil
}

func (s *stubContributionService) GetUserHistory(ctx context.Context, userID string, page, limit int) ([]contribution.Contribution, int, error) {
	return nil, 0, nil
}

func (s *stubContributionService) GetCircleHistory(ctx context.Context, circleID string, page, limit int) ([]contribution.Contribution, int, error) {
	return nil, 0, nil
}

func (s *stubContributionService) UpdateVerification(ctx context.Context, id string, verifiedOnchain bool, status contribution.VerificationStatus) error {
	return nil
}

type stubContributionRepository struct{}

func (s *stubContributionRepository) FindByID(ctx context.Context, id uuid.UUID) (*contribution.Contribution, error) {
	return nil, nil
}

func (s *stubContributionRepository) FindByCircleAndUser(ctx context.Context, circleID, userID uuid.UUID) (*contribution.Contribution, error) {
	return nil, nil
}

func (s *stubContributionRepository) FindByTxnHash(ctx context.Context, txnHash string) (*contribution.Contribution, error) {
	return nil, nil
}

func (s *stubContributionRepository) Create(ctx context.Context, c *contribution.Contribution) error {
	return nil
}

func (s *stubContributionRepository) UpdateStatus(ctx context.Context, id uuid.UUID, status contribution.ContributionStatus, txnHash string) error {
	return nil
}

func (s *stubContributionRepository) UpdateVerificationStatus(ctx context.Context, id uuid.UUID, verifiedOnchain bool, status contribution.VerificationStatus) error {
	return nil
}

func (s *stubContributionRepository) ListByUser(ctx context.Context, userID uuid.UUID, page, limit int) ([]contribution.Contribution, int, error) {
	return nil, 0, nil
}

func (s *stubContributionRepository) ListByCircle(ctx context.Context, circleID uuid.UUID, page, limit int) ([]contribution.Contribution, int, error) {
	return nil, 0, nil
}

func TestNewContributionHandler(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		svc  contribution.Service
		repo contribution.Repository
	}{
		{
			name: "valid service and repository",
			svc:  &stubContributionService{},
			repo: &stubContributionRepository{},
		},
		{
			name: "nil service and repository",
			svc:  nil,
			repo: nil,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			h := handler.NewContributionHandler(tc.svc, tc.repo)
			require.NotNil(t, h)
			assert.IsType(t, &handler.ContributionHandler{}, h)
		})
	}
}
