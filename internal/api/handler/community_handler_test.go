type communityHandlerTC struct {
	name, arg string
	mock      func(*communityMocks.Repository)
	want      int
}

func runCommunityTC(t *testing.T, method, path string, tc communityHandlerTC) {
	t.Run(tc.name, func(t *testing.T) {
		repo := new(communityMocks.Repository)
		tc.mock(repo)
		r := setupCommunityRouter(handler.NewCommunityHandler(community.NewService(repo, nil)), tc.arg)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(method, path, nil))
		assert.Equal(t, tc.want, w.Code)
		repo.AssertExpectations(t)
	})
}

func TestCommunityHandler_DeleteAnnouncement(t *testing.T) {
	annID, authorID := uuid.New(), uuid.New()
	for _, tc := range []communityHandlerTC{
		{"ok", authorID.String(), func(r *communityMocks.Repository) {
			r.On("GetAnnouncementByID", mock.Anything, annID).Return(&community.Announcement{ID: annID, AuthorID: authorID}, nil)
			r.On("DeleteAnnouncement", mock.Anything, annID).Return(nil)
		}, http.StatusOK},
		{"not found", authorID.String(), func(r *communityMocks.Repository) {
			r.On("GetAnnouncementByID", mock.Anything, annID).Return(nil, apperrors.ErrNotFound)
		}, http.StatusBadRequest},
	} {
		runCommunityTC(t, http.MethodDelete, "/communities/"+uuid.New().String()+"/announcements/"+annID.String(), tc)
	}
}

func TestCommunityHandler_GetActivity(t *testing.T) {
	cid := uuid.New()
	for _, tc := range []communityHandlerTC{
		{"ok", cid.String(), func(r *communityMocks.Repository) {
			r.On("GetActivity", mock.Anything, cid, 50).Return([]community.ActivityEvent{{ID: uuid.New()}}, nil)
		}, http.StatusOK},
		{"invalid id", "bad-id", func(r *communityMocks.Repository) {}, http.StatusInternalServerError},
		{"repo error", cid.String(), func(r *communityMocks.Repository) {
			r.On("GetActivity", mock.Anything, cid, 50).Return(nil, apperrors.ErrNotFound)
		}, http.StatusInternalServerError},
	} {
		runCommunityTC(t, http.MethodGet, "/communities/"+tc.arg+"/activity", tc)
	}
}

func TestCommunityHandler_GetMyCommunities(t *testing.T) {
	uid := uuid.New()
	for _, tc := range []communityHandlerTC{
		{"ok", uid.String(), func(r *communityMocks.Repository) {
			r.On("FindByUserID", mock.Anything, uid).Return([]community.Community{{ID: uuid.New(), Name: "Mine"}}, nil)
		}, http.StatusOK},
		{"invalid user", "bad-user", func(r *communityMocks.Repository) {}, http.StatusInternalServerError},
		{"repo error", uid.String(), func(r *communityMocks.Repository) {
			r.On("FindByUserID", mock.Anything, uid).Return(nil, apperrors.ErrNotFound)
		}, http.StatusInternalServerError},
	} {
		runCommunityTC(t, http.MethodGet, "/my-communities", tc)
