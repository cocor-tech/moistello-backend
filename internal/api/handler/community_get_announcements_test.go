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

func TestCommunityHandler_GetAnnouncements(t *testing.T) {
	cid, uid := uuid.New(), uuid.New()
	runCommunityTestCases(t, uid, []communityTestCase{
		{
			name:   "happy path",
			method: "GET", path: "/communities/" + cid.String() + "/announcements",
			setup:    func(r *communityMocks.Repository) { r.On("GetAnnouncements", mock.Anything, cid, false).Return([]community.Announcement{{Content: "news"}}, nil) },
			wantCode: http.StatusOK, wantBody: "news",
		},
		{
			name:     "invalid community id",
			method:   "GET", path: "/communities/bad-id/announcements",
			wantCode: http.StatusInternalServerError, wantBody: "failed to get announcements",
		},
		{
			name:   "repository error",
			method: "GET", path: "/communities/" + cid.String() + "/announcements",
			setup:    func(r *communityMocks.Repository) { r.On("GetAnnouncements", mock.Anything, cid, false).Return(nil, assert.AnError) },
			wantCode: http.StatusInternalServerError, wantBody: "failed to get announcements",
		},
	})
}
