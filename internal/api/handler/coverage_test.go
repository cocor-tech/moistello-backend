package handler_test

import (
	"bytes"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/moistello/backend/internal/api/handler"
	"github.com/moistello/backend/internal/domain/circle"
	circleMocks "github.com/moistello/backend/internal/domain/circle/mocks"
	"github.com/moistello/backend/internal/domain/community"
	communityMocks "github.com/moistello/backend/internal/domain/community/mocks"
)

func TestCommunityHandler_List(t *testing.T) {
	repo := new(communityMocks.Repository)
	svc := community.NewService(repo, nil)
	repo.On("List", mock.Anything, community.CommunityFilter{Page: 1, Limit: 20}).Return([]community.Community{}, nil)

	r := gin.New()
	r.GET("/communities", handler.NewCommunityHandler(svc).List)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/communities", nil))

	require.Equal(t, http.StatusOK, w.Code)
	repo.AssertExpectations(t)
}

func TestCircleHandler_RemoveMember(t *testing.T) {
	repo := new(circleMocks.Repository)
	svc := circle.NewService(repo, nil, circle.Dependencies{})
	circleID, organizerID, memberID := uuid.New(), uuid.New(), uuid.New()
	repo.On("FindByID", mock.Anything, circleID).Return(&circle.Circle{ID: circleID, OrganizerID: organizerID}, nil)
	repo.On("FindMemberByCircleAndUser", mock.Anything, circleID, memberID).Return(&circle.CircleMember{CircleID: circleID, UserID: memberID, Status: circle.MemberStatusActive}, nil)
	repo.On("UpdateMemberStatus", mock.Anything, circleID, memberID, circle.MemberStatusRemoved).Return(nil)

	r := gin.New()
	r.Use(func(c *gin.Context) { c.Set("userID", organizerID.String()); c.Next() })
	r.POST("/circles/:id/members/:address/remove", handler.NewCircleHandler(svc, nil, nil, nil).RemoveMember)
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/circles/"+circleID.String()+"/members/"+memberID.String()+"/remove", bytes.NewBufferString(`{"reason":"inactive"}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)

	require.Equal(t, http.StatusOK, w.Code)
	repo.AssertExpectations(t)
}

func TestAdminHandler_ListCircles(t *testing.T) {
	repo := new(circleMocks.Repository)
	svc := circle.NewService(repo, nil, circle.Dependencies{})
	repo.On("List", mock.Anything, circle.CircleFilter{Page: 1, Limit: 20}).Return([]circle.Circle{}, nil)
	repo.On("Count", mock.Anything, circle.CircleFilter{Page: 1, Limit: 20}).Return(0, nil)

	r := gin.New()
	r.GET("/admin/circles", handler.NewAdminHandler(nil, nil, svc, nil, nil, nil, nil).ListCircles)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/admin/circles", nil))

	require.Equal(t, http.StatusOK, w.Code)
	repo.AssertExpectations(t)
}

func TestAdminIndexerHandler_WithoutStore(t *testing.T) {
	r := gin.New()
	r.GET("/admin/indexer/dead-letter", handler.NewAdminIndexerHandler(nil).GetDeadLetterEvents)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/admin/indexer/dead-letter", nil))

	require.Equal(t, http.StatusOK, w.Code)
}

func TestCoverageHandlers_ServiceErrors(t *testing.T) {
	t.Run("admin circles", func(t *testing.T) {
		repo := new(circleMocks.Repository)
		svc := circle.NewService(repo, nil, circle.Dependencies{})
		repo.On("List", mock.Anything, circle.CircleFilter{Page: 1, Limit: 20}).Return([]circle.Circle(nil), errors.New("list failed"))

		r := gin.New()
		r.GET("/admin/circles", handler.NewAdminHandler(nil, nil, svc, nil, nil, nil, nil).ListCircles)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/admin/circles", nil))
		require.Equal(t, http.StatusInternalServerError, w.Code)
		repo.AssertExpectations(t)
	})

	t.Run("communities", func(t *testing.T) {
		repo := new(communityMocks.Repository)
		svc := community.NewService(repo, nil)
		repo.On("List", mock.Anything, community.CommunityFilter{Page: 1, Limit: 20}).Return([]community.Community(nil), 0, errors.New("list failed"))

		r := gin.New()
		r.GET("/communities", handler.NewCommunityHandler(svc).List)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/communities", nil))
		require.Equal(t, http.StatusInternalServerError, w.Code)
		repo.AssertExpectations(t)
	})

	t.Run("remove member", func(t *testing.T) {
		repo := new(circleMocks.Repository)
		svc := circle.NewService(repo, nil, circle.Dependencies{})
		circleID, organizerID, memberID := uuid.New(), uuid.New(), uuid.New()
		repo.On("FindByID", mock.Anything, circleID).Return(&circle.Circle{ID: circleID, OrganizerID: organizerID}, nil)
		repo.On("FindMemberByCircleAndUser", mock.Anything, circleID, memberID).Return(&circle.CircleMember{CircleID: circleID, UserID: memberID, Status: circle.MemberStatusActive}, nil)
		repo.On("UpdateMemberStatus", mock.Anything, circleID, memberID, circle.MemberStatusRemoved).Return(errors.New("update failed"))

		r := gin.New()
		r.Use(func(c *gin.Context) { c.Set("userID", organizerID.String()); c.Next() })
		r.POST("/circles/:id/members/:address/remove", handler.NewCircleHandler(svc, nil, nil, nil).RemoveMember)
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/circles/"+circleID.String()+"/members/"+memberID.String()+"/remove", bytes.NewBufferString(`{"reason":"inactive"}`))
		req.Header.Set("Content-Type", "application/json")
		r.ServeHTTP(w, req)
		require.Equal(t, http.StatusBadRequest, w.Code)
		repo.AssertExpectations(t)
	})
}

func TestNewConsentHandler(t *testing.T) {
	h := handler.NewConsentHandler(nil)
	require.NotNil(t, h)
}
