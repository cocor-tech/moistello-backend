package handler_test

import (
	"bytes"
	"database/sql"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/gin-gonic/gin"
	"github.com/moistello/backend/internal/api/handler"
	"github.com/stretchr/testify/require"
)

func setupConsentRouter(db *sql.DB) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(func(c *gin.Context) {
		if u := c.GetHeader("X-User"); u != "" {
			c.Set("userID", u)
		}
		c.Next()
	})
	h := handler.NewConsentHandler(db)
	r.POST("/consent", h.SaveConsent)
	r.GET("/consent", h.GetConsent)
	return r
}

func TestConsentHandler(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()

	now := time.Now().UTC()
	cols := []string{"id", "user_id", "session_id", "analytics", "marketing", "created_at", "updated_at"}
	mock.ExpectQuery("INSERT INTO cookie_consents").
		WithArgs(sqlmock.AnyArg(), "u1", true, false, sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg()).
		WillReturnRows(sqlmock.NewRows(cols).AddRow("c1", "u1", nil, true, false, now, now))
	mock.ExpectQuery("SELECT id, user_id::text").WithArgs("u1").WillReturnError(sql.ErrNoRows)

	r := setupConsentRouter(db)
	for _, tc := range []struct {
		name, method, user, body string
		want                     int
	}{
		{"save invalid json", http.MethodPost, "u1", "{", http.StatusBadRequest},
		{"save missing sessionId", http.MethodPost, "", `{"analytics":true}`, http.StatusBadRequest},
		{"save authenticated ok", http.MethodPost, "u1", `{"analytics":true,"marketing":false}`, http.StatusOK},
		{"get anonymous missing", http.MethodGet, "", "", http.StatusNotFound},
		{"get not found in db", http.MethodGet, "u1", "", http.StatusNotFound},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			req := httptest.NewRequest(tc.method, "/consent", bytes.NewBufferString(tc.body))
			req.Header.Set("Content-Type", "application/json")
			if tc.user != "" {
				req.Header.Set("X-User", tc.user)
			}
			r.ServeHTTP(w, req)
			require.Equal(t, tc.want, w.Code)
		})
	}
	require.NoError(t, mock.ExpectationsWereMet())
}
