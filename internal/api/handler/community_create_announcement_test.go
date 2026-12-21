package handler_test

import (
	"net/http"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"

	communityMocks "github.com/moistello/backend/internal/domain/community/mocks"
)

func TestCommunityHandler_CreateAnnouncement(t *testing.T) {
	cid, uid := uuid.New(), uuid.New()
	runCommunityTestCases(t, uid, []communityTestCase{
		{
			name:   "happy path",
			method: "POST", path: "/communities/" + cid.String() + "/announcements", body: `{"content":"hello"}`,
			setup: func(r *communityMocks.Repository) {
				r.On("IsMember", mock.Anything, cid, uid).Return(true, nil)
				r.On("CreateAnnouncement", mock.Anything, mock.AnythingOfType("*community.Announcement")).Return(nil)
			},
			wantCode: http.StatusCreated, wantBody: "hello",
		},
		{
			name:     "missing content",
			method:   "POST", path: "/communities/" + cid.String() + "/announcements", body: `{}`,
			wantCode: http.StatusBadRequest,
		},
		{
			name:     "invalid community id",
			method:   "POST", path: "/communities/bad-id/announcements", body: `{"content":"hello"}`,
			wantCode: http.StatusInternalServerError, wantBody: "failed to create announcement",
		},
		{
			name:   "non-member forbidden",
			method: "POST", path: "/communities/" + cid.String() + "/announcements", body: `{"content":"hello"}`,
			setup:    func(r *communityMocks.Repository) { r.On("IsMember", mock.Anything, cid, uid).Return(false, nil) },
			wantCode: http.StatusInternalServerError, wantBody: "failed to create announcement",
		},
		{
			name:   "repository error",
			method: "POST", path: "/communities/" + cid.String() + "/announcements", body: `{"content":"hello"}`,
			setup: func(r *communityMocks.Repository) {
				r.On("IsMember", mock.Anything, cid, uid).Return(true, nil)
				r.On("CreateAnnouncement", mock.Anything, mock.AnythingOfType("*community.Announcement")).Return(assert.AnError)
			},
			wantCode: http.StatusInternalServerError, wantBody: "failed to create announcement",
		},
	})
}
