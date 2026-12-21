package handler_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/moistello/backend/internal/api/handler"
)

func TestConsentHandler_SaveConsent(t *testing.T) {
	gin.SetMode(gin.TestMode)

	fixedTime := time.Date(2026, 1, 15, 10, 30, 0, 0, time.UTC)
	userID := "user-123"
	sessionID := "anon-abc123"
	recordID := "consent-uuid-1"
	remoteIP := "192.0.2.10"
	userAgent := "MoistelloTest/1.0"
	dbErr := errors.New("database unavailable")

	columns := []string{"id", "user_id", "session_id", "analytics", "marketing", "created_at", "updated_at"}

	tests := []struct {
		name           string
		authUserID     string
		body           string
		setupMock      func(mock sqlmock.Sqlmock)
		wantStatus     int
		wantSuccess    bool
		wantErrorMsg   string
		wantErrorField string
		wantRecord     *handler.ConsentRecord
	}{
		{
			name:       "authenticated user saves consent successfully",
			authUserID: userID,
			body:       `{"analytics":true,"marketing":false}`,
			setupMock: func(mock sqlmock.Sqlmock) {
				mock.ExpectQuery(`INSERT INTO cookie_consents \(id, user_id, analytics, marketing, ip_address, user_agent, created_at, updated_at\)`).
					WithArgs(sqlmock.AnyArg(), userID, true, false, remoteIP, userAgent, sqlmock.AnyArg()).
					WillReturnRows(sqlmock.NewRows(columns).AddRow(
						recordID, userID, nil, true, false, fixedTime, fixedTime,
					))
			},
			wantStatus:  http.StatusOK,
			wantSuccess: true,
			wantRecord: &handler.ConsentRecord{
				ID:        recordID,
				UserID:    &userID,
				SessionID: nil,
				Analytics: true,
				Marketing: false,
				CreatedAt: fixedTime,
				UpdatedAt: fixedTime,
			},
		},
		{
			name:       "authenticated user takes precedence over sessionId",
			authUserID: userID,
			body:       `{"analytics":true,"marketing":true,"sessionId":"anon-ignored"}`,
			setupMock: func(mock sqlmock.Sqlmock) {
				mock.ExpectQuery(`INSERT INTO cookie_consents \(id, user_id, analytics, marketing, ip_address, user_agent, created_at, updated_at\)`).
					WithArgs(sqlmock.AnyArg(), userID, true, true, remoteIP, userAgent, sqlmock.AnyArg()).
					WillReturnRows(sqlmock.NewRows(columns).AddRow(
						recordID, userID, nil, true, true, fixedTime, fixedTime,
					))
			},
			wantStatus:  http.StatusOK,
			wantSuccess: true,
			wantRecord: &handler.ConsentRecord{
				ID:        recordID,
				UserID:    &userID,
				SessionID: nil,
				Analytics: true,
				Marketing: true,
				CreatedAt: fixedTime,
				UpdatedAt: fixedTime,
			},
		},
		{
			name: "anonymous user saves consent with sessionId",
			body: `{"analytics":false,"marketing":true,"sessionId":"anon-abc123"}`,
			setupMock: func(mock sqlmock.Sqlmock) {
				mock.ExpectQuery(`INSERT INTO cookie_consents \(id, session_id, analytics, marketing, ip_address, user_agent, created_at, updated_at\)`).
					WithArgs(sqlmock.AnyArg(), sessionID, false, true, remoteIP, userAgent, sqlmock.AnyArg()).
					WillReturnRows(sqlmock.NewRows(columns).AddRow(
						recordID, nil, sessionID, false, true, fixedTime, fixedTime,
					))
			},
			wantStatus:  http.StatusOK,
			wantSuccess: true,
			wantRecord: &handler.ConsentRecord{
				ID:        recordID,
				UserID:    nil,
				SessionID: &sessionID,
				Analytics: false,
				Marketing: true,
				CreatedAt: fixedTime,
				UpdatedAt: fixedTime,
			},
		},
		{
			name:         "invalid JSON returns bad request",
			body:         `{"analytics":`,
			setupMock:    func(mock sqlmock.Sqlmock) {},
			wantStatus:   http.StatusBadRequest,
			wantErrorMsg: "invalid request body",
		},
		{
			name:         "anonymous request without sessionId returns bad request",
			body:         `{"analytics":true,"marketing":false}`,
			setupMock:    func(mock sqlmock.Sqlmock) {},
			wantStatus:   http.StatusBadRequest,
			wantErrorMsg: "sessionId is required for anonymous consent",
		},
		{
			name:       "authenticated database error returns internal server error",
			authUserID: userID,
			body:       `{"analytics":true,"marketing":false}`,
			setupMock: func(mock sqlmock.Sqlmock) {
				mock.ExpectQuery(`INSERT INTO cookie_consents \(id, user_id, analytics, marketing, ip_address, user_agent, created_at, updated_at\)`).
					WithArgs(sqlmock.AnyArg(), userID, true, false, remoteIP, userAgent, sqlmock.AnyArg()).
					WillReturnError(dbErr)
			},
			wantStatus:     http.StatusInternalServerError,
			wantErrorField: "failed to save consent",
		},
		{
			name: "anonymous database error returns internal server error",
			body: `{"analytics":true,"marketing":false,"sessionId":"anon-abc123"}`,
			setupMock: func(mock sqlmock.Sqlmock) {
				mock.ExpectQuery(`INSERT INTO cookie_consents \(id, session_id, analytics, marketing, ip_address, user_agent, created_at, updated_at\)`).
					WithArgs(sqlmock.AnyArg(), sessionID, true, false, remoteIP, userAgent, sqlmock.AnyArg()).
					WillReturnError(dbErr)
			},
			wantStatus:     http.StatusInternalServerError,
			wantErrorField: "failed to save consent",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			db, mock, err := sqlmock.New()
			require.NoError(t, err)
			defer db.Close()

			tc.setupMock(mock)

			h := handler.NewConsentHandler(db)
			r := gin.New()
			r.POST("/v1/consent", func(c *gin.Context) {
				if tc.authUserID != "" {
					c.Set("userID", tc.authUserID)
				}
				h.SaveConsent(c)
			})

			req := httptest.NewRequest(http.MethodPost, "/v1/consent", bytes.NewBufferString(tc.body))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("User-Agent", userAgent)
			req.RemoteAddr = remoteIP + ":54321"

			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)

			assert.Equal(t, tc.wantStatus, w.Code)

			if tc.wantRecord != nil {
				var resp struct {
					Success bool                  `json:"success"`
					Data    handler.ConsentRecord `json:"data"`
				}
				require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
				assert.Equal(t, tc.wantSuccess, resp.Success)
				assert.Equal(t, *tc.wantRecord, resp.Data)
			} else if tc.wantErrorMsg != "" {
				var resp struct {
					Success bool   `json:"success"`
					Message string `json:"message"`
					Detail  string `json:"detail"`
				}
				require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
				assert.False(t, resp.Success)
				assert.Equal(t, tc.wantErrorMsg, resp.Message)
			} else if tc.wantErrorField != "" {
				var resp struct {
					Error string `json:"error"`
				}
				require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
				assert.Equal(t, tc.wantErrorField, resp.Error)
			}

			require.NoError(t, mock.ExpectationsWereMet())
		})
	}
}
