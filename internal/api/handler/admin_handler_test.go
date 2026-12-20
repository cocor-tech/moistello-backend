package handler_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/moistello/backend/internal/api/handler"
	"github.com/moistello/backend/internal/domain/admin"
	"github.com/moistello/backend/internal/domain/audit"
	"github.com/moistello/backend/internal/domain/circle"
	circleMocks "github.com/moistello/backend/internal/domain/circle/mocks"
	"github.com/moistello/backend/internal/domain/featureflag"
	ffmocks "github.com/moistello/backend/internal/domain/featureflag/mocks"
	"github.com/moistello/backend/internal/domain/user"
	userMocks "github.com/moistello/backend/internal/domain/user/mocks"
	"github.com/moistello/backend/pkg/apperrors"
)

type fakeMetricsRepo struct {
	metrics *admin.Metrics
}

func (f *fakeMetricsRepo) Metrics(_ context.Context, _ int) (*admin.Metrics, error) {
	return f.metrics, nil
}

func (f *fakeMetricsRepo) DailyVolume(_ context.Context, _ int) ([]admin.DailyVolumePoint, error) {
	return f.metrics.DailyVolume, nil
}

type failingMetricsRepo struct{}

func (failingMetricsRepo) Metrics(_ context.Context, _ int) (*admin.Metrics, error) {
	return nil, assert.AnError
}

func (failingMetricsRepo) DailyVolume(_ context.Context, _ int) ([]admin.DailyVolumePoint, error) {
	return nil, assert.AnError
}

// Regression guard (#396): GET /admin/metrics must answer with the standard
// error envelope when the repository fails, never panic the request.
func TestAdminHandler_GetMetrics_RepoErrorReturnsErrorEnvelope(t *testing.T) {
	gin.SetMode(gin.TestMode)

	svc, err := admin.NewService(failingMetricsRepo{}, 0)
	require.NoError(t, err)

	h := handler.NewAdminHandler(nil, nil, nil, nil, svc, nil, nil)
	r := gin.New()
	r.GET("/admin/metrics", h.GetMetrics)

	w := httptest.NewRecorder()
	req, _ := http.NewRequest("GET", "/admin/metrics", nil)
	require.NotPanics(t, func() { r.ServeHTTP(w, req) })

	require.Equal(t, http.StatusInternalServerError, w.Code)
	var body struct {
		Success bool   `json:"success"`
		Code    string `json:"code"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	assert.False(t, body.Success)
	assert.Equal(t, "INTERNAL_ERROR", body.Code)
}

func TestAdminHandler_GetMetrics_ReturnsRealAggregates(t *testing.T) {
	gin.SetMode(gin.TestMode)

	svc, err := admin.NewService(&fakeMetricsRepo{metrics: &admin.Metrics{
		TotalUsers:         10,
		TotalCircles:       5,
		ActiveCircles:      2,
		TotalContributions: 40,
		TotalPayouts:       5,
		ActiveUsers:        8,
		NewUsers30d:        3,
		ContributionVolume: 100.5,
		PayoutVolume:       50.25,
		TotalVolumeUSD:     150.75,
		VolumeUSD30d:       20,
		DailyVolume: []admin.DailyVolumePoint{
			{ContributionVolume: 10, PayoutVolume: 5},
		},
	}}, 0)
	require.NoError(t, err)

	h := handler.NewAdminHandler(nil, nil, nil, nil, svc, nil, nil)
	r := gin.New()
	r.GET("/admin/metrics", h.GetMetrics)

	w := httptest.NewRecorder()
	req, _ := http.NewRequest("GET", "/admin/metrics?days=7", nil)
	r.ServeHTTP(w, req)

	require.Equal(t, http.StatusOK, w.Code)

	var body struct {
		Data struct {
			TotalUsers         int                      `json:"totalUsers"`
			ActiveCircles      int                      `json:"activeCircles"`
			TotalVolumeUSD     float64                  `json:"totalVolumeUSD"`
			ContributionVolume float64                  `json:"contributionVolume"`
			DailyVolume        []admin.DailyVolumePoint `json:"dailyVolume"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))

	assert.Equal(t, 10, body.Data.TotalUsers)
	assert.Equal(t, 2, body.Data.ActiveCircles)
	assert.Equal(t, 150.75, body.Data.TotalVolumeUSD)
	assert.NotZero(t, body.Data.TotalVolumeUSD, "totalVolumeUSD must no longer be hardcoded to 0")
	assert.Equal(t, 100.5, body.Data.ContributionVolume)
	assert.Len(t, body.Data.DailyVolume, 1)
	assert.Equal(t, 10.0, body.Data.DailyVolume[0].ContributionVolume)
}

func setupFeatureFlagRouter(repo *ffmocks.Repository) *gin.Engine {
	gin.SetMode(gin.TestMode)
	svc := featureflag.NewService(repo)
	h := handler.NewAdminHandler(nil, nil, nil, nil, nil, svc, nil)
	r := gin.New()
	r.GET("/admin/feature-flags", h.ListFeatureFlags)
	r.GET("/admin/feature-flags/:flag", h.GetFeatureFlag)
	r.POST("/admin/feature-flags", h.UpdateFeatureFlag)
	r.DELETE("/admin/feature-flags/:flag", h.DeleteFeatureFlag)
	return r
}

func TestAdminHandler_ListFeatureFlags(t *testing.T) {
	repo := new(ffmocks.Repository)
	repo.On("List", mock.Anything).Return([]featureflag.FeatureFlag{
		{Flag: "kyc_required", Enabled: true},
	}, nil)
	r := setupFeatureFlagRouter(repo)

	w := httptest.NewRecorder()
	req, _ := http.NewRequest("GET", "/admin/feature-flags", nil)
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), "kyc_required")
}

func TestAdminHandler_GetFeatureFlag_NotFound(t *testing.T) {
	repo := new(ffmocks.Repository)
	repo.On("Get", mock.Anything, "missing").Return(nil, apperrors.ErrNotFound)
	r := setupFeatureFlagRouter(repo)

	w := httptest.NewRecorder()
	req, _ := http.NewRequest("GET", "/admin/feature-flags/missing", nil)
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusNotFound, w.Code)
}

func TestAdminHandler_UpdateFeatureFlag_PersistsAndReturnsFlag(t *testing.T) {
	repo := new(ffmocks.Repository)
	repo.On("Upsert", mock.Anything, "premium_circles", true, "Enable premium circle type").Return(nil)
	repo.On("Get", mock.Anything, "premium_circles").Return(&featureflag.FeatureFlag{
		Flag: "premium_circles", Enabled: true, Description: "Enable premium circle type",
	}, nil)
	r := setupFeatureFlagRouter(repo)

	body, _ := json.Marshal(map[string]any{
		"flag": "premium_circles", "value": true, "description": "Enable premium circle type",
	})
	w := httptest.NewRecorder()
	req, _ := http.NewRequest("POST", "/admin/feature-flags", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), `"enabled":true`)
	repo.AssertExpectations(t)
}

func TestAdminHandler_DeleteFeatureFlag(t *testing.T) {
	repo := new(ffmocks.Repository)
	repo.On("Delete", mock.Anything, "premium_circles").Return(nil)
	r := setupFeatureFlagRouter(repo)

	w := httptest.NewRecorder()
	req, _ := http.NewRequest("DELETE", "/admin/feature-flags/premium_circles", nil)
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	repo.AssertExpectations(t)
}

func TestAdminHandler_ListUsers(t *testing.T) {
	gin.SetMode(gin.TestMode)

	t.Run("returns users and pagination", func(t *testing.T) {
		repo := new(userMocks.Repository)
		filter := user.UserFilter{Search: "alice", Page: 2, Limit: 10}
		repo.On("List", mock.Anything, filter).Return([]user.User{{ID: uuid.New(), WalletAddress: "GALICE"}}, nil)
		repo.On("Count", mock.Anything, filter).Return(1, nil)

		h := handler.NewAdminHandler(nil, repo, nil, nil, nil, nil, nil)
		r := gin.New()
		r.GET("/admin/users", h.ListUsers)

		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/admin/users?search=alice&page=2&limit=10", nil)
		r.ServeHTTP(w, req)

		assert.Equal(t, http.StatusOK, w.Code)
		assert.Contains(t, w.Body.String(), "GALICE")
		repo.AssertExpectations(t)
	})

	t.Run("list repository error", func(t *testing.T) {
		repo := new(userMocks.Repository)
		filter := user.UserFilter{Page: 1, Limit: 20}
		repo.On("List", mock.Anything, filter).Return(nil, apperrors.ErrInternal)

		h := handler.NewAdminHandler(nil, repo, nil, nil, nil, nil, nil)
		r := gin.New()
		r.GET("/admin/users", h.ListUsers)

		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/admin/users", nil)
		r.ServeHTTP(w, req)

		assert.Equal(t, http.StatusInternalServerError, w.Code)
		repo.AssertExpectations(t)
	})

	t.Run("count repository error", func(t *testing.T) {
		repo := new(userMocks.Repository)
		filter := user.UserFilter{Page: 1, Limit: 20}
		repo.On("List", mock.Anything, filter).Return([]user.User{}, nil)
		repo.On("Count", mock.Anything, filter).Return(0, apperrors.ErrInternal)

		h := handler.NewAdminHandler(nil, repo, nil, nil, nil, nil, nil)
		r := gin.New()
		r.GET("/admin/users", h.ListUsers)

		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/admin/users", nil)
		r.ServeHTTP(w, req)

		assert.Equal(t, http.StatusInternalServerError, w.Code)
		repo.AssertExpectations(t)
	})
}

func TestAdminHandler_ListDeletedUsers(t *testing.T) {
	gin.SetMode(gin.TestMode)

	t.Run("returns deleted users and pagination", func(t *testing.T) {
		repo := new(userMocks.Repository)
		filter := user.UserFilter{Search: "bob", Page: 2, Limit: 10}
		repo.On("ListDeleted", mock.Anything, filter).Return([]user.User{{ID: uuid.New(), WalletAddress: "GBOB"}}, nil)
		repo.On("CountDeleted", mock.Anything, filter).Return(1, nil)

		h := handler.NewAdminHandler(nil, repo, nil, nil, nil, nil, nil)
		r := gin.New()
		r.GET("/admin/users/deleted", h.ListDeletedUsers)

		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/admin/users/deleted?search=bob&page=2&limit=10", nil)
		r.ServeHTTP(w, req)

		assert.Equal(t, http.StatusOK, w.Code)
		assert.Contains(t, w.Body.String(), "GBOB")
		repo.AssertExpectations(t)
	})

	t.Run("list repository error", func(t *testing.T) {
		repo := new(userMocks.Repository)
		filter := user.UserFilter{Page: 1, Limit: 20}
		repo.On("ListDeleted", mock.Anything, filter).Return(nil, apperrors.ErrInternal)

		h := handler.NewAdminHandler(nil, repo, nil, nil, nil, nil, nil)
		r := gin.New()
		r.GET("/admin/users/deleted", h.ListDeletedUsers)

		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/admin/users/deleted", nil)
		r.ServeHTTP(w, req)

		assert.Equal(t, http.StatusInternalServerError, w.Code)
		repo.AssertExpectations(t)
	})

	t.Run("count repository error", func(t *testing.T) {
		repo := new(userMocks.Repository)
		filter := user.UserFilter{Page: 1, Limit: 20}
		repo.On("ListDeleted", mock.Anything, filter).Return([]user.User{}, nil)
		repo.On("CountDeleted", mock.Anything, filter).Return(0, apperrors.ErrInternal)

		h := handler.NewAdminHandler(nil, repo, nil, nil, nil, nil, nil)
		r := gin.New()
		r.GET("/admin/users/deleted", h.ListDeletedUsers)

		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/admin/users/deleted", nil)
		r.ServeHTTP(w, req)

		assert.Equal(t, http.StatusInternalServerError, w.Code)
		repo.AssertExpectations(t)
	})
}

type inspectAuditRepo struct {
	logged *audit.AuditEntry
}

func (r *inspectAuditRepo) Log(_ context.Context, entry *audit.AuditEntry) error {
	r.logged = entry
	return nil
}

func (r *inspectAuditRepo) List(context.Context, audit.ListFilter, int, int) ([]audit.AuditEntry, int, error) {
	return nil, 0, nil
}

func TestAdminHandler_InspectCircleState(t *testing.T) {
	gin.SetMode(gin.TestMode)

	t.Run("requires admin access", func(t *testing.T) {
		h := handler.NewAdminHandler(nil, nil, nil, nil, nil, nil, nil)
		r := gin.New()
		r.GET("/admin/circles/:id/inspect", h.InspectCircleState)

		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/admin/circles/"+uuid.NewString()+"/inspect", nil)
		r.ServeHTTP(w, req)

		assert.Equal(t, http.StatusForbidden, w.Code)
	})

	t.Run("returns circle state and logs inspection", func(t *testing.T) {
		repo := new(circleMocks.Repository)
		svc := circle.NewService(repo, nil, circle.Dependencies{})
		circleID := uuid.New()
		adminID := uuid.New()
		circ := &circle.Circle{ID: circleID, Name: "Community Circle", Status: circle.CircleStatusActive, CurrentRound: 3}
		members := []circle.CircleMember{{CircleID: circleID, UserID: adminID, Status: circle.MemberStatusActive}}
		repo.On("FindByID", mock.Anything, circleID).Return(circ, nil)
		repo.On("GetMembers", mock.Anything, circleID).Return(members, nil)
		auditRepo := &inspectAuditRepo{}

		h := handler.NewAdminHandler(nil, nil, svc, auditRepo, nil, nil, nil)
		r := gin.New()
		r.GET("/admin/circles/:id/inspect", func(c *gin.Context) {
			c.Set("role", "admin")
			c.Set("userID", adminID.String())
			h.InspectCircleState(c)
		})

		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/admin/circles/"+circleID.String()+"/inspect", nil)
		r.ServeHTTP(w, req)

		assert.Equal(t, http.StatusOK, w.Code)
		assert.Contains(t, w.Body.String(), "Community Circle")
		require.NotNil(t, auditRepo.logged)
		assert.Equal(t, "admin.circle.inspect", auditRepo.logged.Action)
		repo.AssertExpectations(t)
	})

	t.Run("circle not found", func(t *testing.T) {
		repo := new(circleMocks.Repository)
		svc := circle.NewService(repo, nil, circle.Dependencies{})
		circleID := uuid.New()
		repo.On("FindByID", mock.Anything, circleID).Return(nil, circle.ErrCircleNotFound)

		h := handler.NewAdminHandler(nil, nil, svc, nil, nil, nil, nil)
		r := gin.New()
		r.GET("/admin/circles/:id/inspect", func(c *gin.Context) {
			c.Set("role", "admin")
			h.InspectCircleState(c)
		})

		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/admin/circles/"+circleID.String()+"/inspect", nil)
		r.ServeHTTP(w, req)

		assert.Equal(t, http.StatusNotFound, w.Code)
		repo.AssertExpectations(t)
	})

	t.Run("circle lookup failure", func(t *testing.T) {
		repo := new(circleMocks.Repository)
		svc := circle.NewService(repo, nil, circle.Dependencies{})
		circleID := uuid.New()
		repo.On("FindByID", mock.Anything, circleID).Return(nil, apperrors.ErrInternal)

		h := handler.NewAdminHandler(nil, nil, svc, nil, nil, nil, nil)
		r := gin.New()
		r.GET("/admin/circles/:id/inspect", func(c *gin.Context) {
			c.Set("isAdmin", true)
			h.InspectCircleState(c)
		})

		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/admin/circles/"+circleID.String()+"/inspect", nil)
		r.ServeHTTP(w, req)

		assert.Equal(t, http.StatusInternalServerError, w.Code)
		repo.AssertExpectations(t)
	})
func setupRestoreUserRouter(repo user.Repository) *gin.Engine {
	gin.SetMode(gin.TestMode)
	h := handler.NewAdminHandler(nil, repo, nil, nil, nil, nil, nil)
	r := gin.New()
	r.POST("/admin/users/:id/restore", h.RestoreUser)
	return r
}

func TestAdminHandler_RestoreUser_Success(t *testing.T) {
	repo := new(userMocks.Repository)
	id := uuid.New()
	repo.On("Restore", mock.Anything, id).Return(nil)
	r := setupRestoreUserRouter(repo)

	w := httptest.NewRecorder()
	req, _ := http.NewRequest("POST", "/admin/users/"+id.String()+"/restore", nil)
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), `"restored":true`)
	repo.AssertExpectations(t)
}

func TestAdminHandler_RestoreUser_InvalidID(t *testing.T) {
	repo := new(userMocks.Repository)
	r := setupRestoreUserRouter(repo)

	w := httptest.NewRecorder()
	req, _ := http.NewRequest("POST", "/admin/users/not-a-uuid/restore", nil)
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusBadRequest, w.Code)
	repo.AssertNotCalled(t, "Restore", mock.Anything, mock.Anything)
}

func TestAdminHandler_RestoreUser_NotFound(t *testing.T) {
	repo := new(userMocks.Repository)
	id := uuid.New()
	repo.On("Restore", mock.Anything, id).Return(user.ErrUserNotFound)
	r := setupRestoreUserRouter(repo)

	w := httptest.NewRecorder()
	req, _ := http.NewRequest("POST", "/admin/users/"+id.String()+"/restore", nil)
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusNotFound, w.Code)
	repo.AssertExpectations(t)
}

func TestAdminHandler_RestoreUser_NotDeleted(t *testing.T) {
	repo := new(userMocks.Repository)
	id := uuid.New()
	repo.On("Restore", mock.Anything, id).Return(user.ErrUserNotDeleted)
	r := setupRestoreUserRouter(repo)

	w := httptest.NewRecorder()
	req, _ := http.NewRequest("POST", "/admin/users/"+id.String()+"/restore", nil)
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusConflict, w.Code)
	repo.AssertExpectations(t)
}

func TestAdminHandler_RestoreUser_InternalError(t *testing.T) {
	repo := new(userMocks.Repository)
	id := uuid.New()
	repo.On("Restore", mock.Anything, id).Return(assert.AnError)
	r := setupRestoreUserRouter(repo)

	w := httptest.NewRecorder()
	req, _ := http.NewRequest("POST", "/admin/users/"+id.String()+"/restore", nil)
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusInternalServerError, w.Code)
	repo.AssertExpectations(t)
}
