package handler_test

import (
	"net/http"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"

	"github.com/moistello/backend/internal/domain/community"
	communityMocks "github.com/moistello/backend/internal/domain/community/mocks"
)

func TestCommunityHandler_GetMembers(t *testing.T) {
	cid, uid := uuid.New(), uuid.New()
	runCommunityTestCases(t, uid, []communityTestCase{
		{
			name:   "happy path",
			method: "GET", path: "/communities/" + cid.String() + "/members",
			setup:    func(r *communityMocks.Repository) { r.On("GetMembers", mock.Anything, cid).Return([]community.CommunityMember{{UserID: uid}}, nil) },
			wantCode: http.StatusOK, wantBody: uid.String(),
		},
		{
			name:     "invalid community id",
			method:   "GET", path: "/communities/bad-id/members",
			wantCode: http.StatusInternalServerError, wantBody: "failed to get members",
		},
		{
			name:   "repository error",
			method: "GET", path: "/communities/" + cid.String() + "/members",
			setup:    func(r *communityMocks.Repository) { r.On("GetMembers", mock.Anything, cid).Return(nil, assert.AnError) },
			wantCode: http.StatusInternalServerError, wantBody: "failed to get members",
		},
	})
}
