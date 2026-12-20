package handler_test

import (
	"net/http"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"

	communityMocks "github.com/moistello/backend/internal/domain/community/mocks"
)

func TestCommunityHandler_IsMember(t *testing.T) {
	cid, uid := uuid.New(), uuid.New()
	runCommunityTestCases(t, uid, []communityTestCase{
		{
			name:   "member true",
			method: "GET", path: "/communities/" + cid.String() + "/membership",
			setup:    func(r *communityMocks.Repository) { r.On("IsMember", mock.Anything, cid, uid).Return(true, nil) },
			wantCode: http.StatusOK, wantBody: `"isMember":true`,
		},
		{
			name:   "member false",
			method: "GET", path: "/communities/" + cid.String() + "/membership",
			setup:    func(r *communityMocks.Repository) { r.On("IsMember", mock.Anything, cid, uid).Return(false, nil) },
			wantCode: http.StatusOK, wantBody: `"isMember":false`,
		},
		{
			name:     "invalid community id",
			method:   "GET", path: "/communities/bad-id/membership",
			wantCode: http.StatusInternalServerError, wantBody: "failed to check membership",
		},
		{
			name:   "repository error",
			method: "GET", path: "/communities/" + cid.String() + "/membership",
			setup:    func(r *communityMocks.Repository) { r.On("IsMember", mock.Anything, cid, uid).Return(false, assert.AnError) },
			wantCode: http.StatusInternalServerError, wantBody: "failed to check membership",
		},
	})
}
