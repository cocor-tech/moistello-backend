package middleware_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/moistello/backend/internal/api/middleware"
	"github.com/moistello/backend/pkg/logger"
	"github.com/moistello/backend/pkg/stellar"
)

func TestRequestID_GeneratedWhenNoHeaderSupplied(t *testing.T) {
	gin.SetMode(gin.TestMode)

	r := gin.New()
	r.Use(middleware.LoggingMiddleware())
	r.GET("/check", func(c *gin.Context) {
		// Verify the ID is stable across multiple reads within the same request.
		ctxID1 := middleware.GetRequestID(c.Request.Context())
		ctxID2 := logger.RequestIDFromContext(c.Request.Context())
		ginID := c.GetString("requestID")
		ginSnakeID := c.GetString("request_id")

		assert.Equal(t, ctxID1, ctxID2)
		assert.Equal(t, ctxID1, ginID)
		assert.Equal(t, ctxID1, ginSnakeID)
		c.Status(http.StatusOK)
	})

	req1, err := http.NewRequest(http.MethodGet, "/check", nil)
	require.NoError(t, err)
	w1 := httptest.NewRecorder()
	r.ServeHTTP(w1, req1)

	req2, err := http.NewRequest(http.MethodGet, "/check", nil)
	require.NoError(t, err)
	w2 := httptest.NewRecorder()
	r.ServeHTTP(w2, req2)

	id1 := w1.Header().Get("X-Request-ID")
	id2 := w2.Header().Get("X-Request-ID")
	require.NotEmpty(t, id1)
	require.NotEmpty(t, id2)

	_, err = uuid.Parse(id1)
	assert.NoError(t, err, "generated request ID should be a valid UUID")
	_, err = uuid.Parse(id2)
	assert.NoError(t, err, "generated request ID should be a valid UUID")
	assert.NotEqual(t, id1, id2, "separate requests must receive distinct generated IDs")
}

func TestRequestID_PreservesIncomingHeader(t *testing.T) {
	gin.SetMode(gin.TestMode)

	cases := []struct {
		name       string
		headerName string
		headerVal  string
	}{
		{
			name:       "canonical X-Request-ID header",
			headerName: "X-Request-ID",
			headerVal:  "client-trace-abc-123",
		},
		{
			name:       "title-case X-Request-Id header",
			headerName: "X-Request-Id",
			headerVal:  "client-trace-xyz-789",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var seenCtx, seenGin, seenSnake string

			r := gin.New()
			r.Use(middleware.LoggingMiddleware())
			r.GET("/preserve", func(c *gin.Context) {
				seenCtx = middleware.GetRequestID(c.Request.Context())
				seenGin = c.GetString("requestID")
				seenSnake = c.GetString("request_id")
				c.Status(http.StatusOK)
			})

			req, err := http.NewRequest(http.MethodGet, "/preserve", nil)
			require.NoError(t, err)
			req.Header.Set(tc.headerName, tc.headerVal)

			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)

			require.Equal(t, http.StatusOK, w.Code)
			assert.Equal(t, tc.headerVal, seenCtx)
			assert.Equal(t, tc.headerVal, seenGin)
			assert.Equal(t, tc.headerVal, seenSnake)
			assert.Equal(t, tc.headerVal, w.Header().Get("X-Request-ID"))
		})
	}
}

func TestRequestID_AppearsOnAllLogLinesForRequest(t *testing.T) {
	gin.SetMode(gin.TestMode)

	cases := []struct {
		name       string
		incomingID string
	}{
		{name: "incoming request ID", incomingID: "req-log-propagation-42"},
		{name: "generated request ID", incomingID: ""},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			origLogger := log.Logger
			origLevel := zerolog.GlobalLevel()
			zerolog.SetGlobalLevel(zerolog.DebugLevel)
			log.Logger = zerolog.New(&buf)
			t.Cleanup(func() {
				log.Logger = origLogger
				zerolog.SetGlobalLevel(origLevel)
			})

			nestedCall := func(ctx context.Context) {
				l := logger.Ctx(ctx)
				l.Warn().Str("stage", "downstream").Msg("downstream operation warning")
			}

			r := gin.New()
			r.Use(middleware.LoggingMiddleware())
			r.GET("/work", func(c *gin.Context) {
				ctx := c.Request.Context()
				l := logger.Ctx(ctx)
				l.Info().Str("stage", "handler-start").Msg("handling request")
				nestedCall(ctx)
				l.Info().Str("stage", "handler-end").Msg("handler finished")
				c.Status(http.StatusOK)
			})

			req, err := http.NewRequest(http.MethodGet, "/work", nil)
			require.NoError(t, err)
			if tc.incomingID != "" {
				req.Header.Set("X-Request-ID", tc.incomingID)
			}

			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)
			require.Equal(t, http.StatusOK, w.Code)

			wantID := w.Header().Get("X-Request-ID")
			require.NotEmpty(t, wantID)
			if tc.incomingID != "" {
				require.Equal(t, tc.incomingID, wantID)
			}

			rawLines := strings.Split(strings.TrimSpace(buf.String()), "\n")
			require.Len(t, rawLines, 4, "expected 3 handler/nested log lines plus 1 request completed log line")

			for i, line := range rawLines {
				var entry map[string]any
				require.NoError(t, json.Unmarshal([]byte(line), &entry), "log line %d must be valid JSON", i)
				assert.Equal(t, wantID, entry["requestID"], "log line %d (%v) must include the request ID", i, entry["message"])
			}
		})
	}
}

func TestRequestID_PropagatesEndToEndToStellarCalls(t *testing.T) {
	gin.SetMode(gin.TestMode)

	cases := []struct {
		name       string
		incomingID string
	}{
		{name: "incoming request ID reaches Horizon", incomingID: "req-e2e-stellar-928"},
		{name: "generated request ID reaches Horizon", incomingID: ""},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var capturedHeader string
			horizonSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				capturedHeader = r.Header.Get(stellar.RequestIDHeader)
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"id":"GTEST","sequence":"1","balances":[]}`))
			}))
			defer horizonSrv.Close()

			stellarClient := stellar.NewClient(horizonSrv.URL, horizonSrv.URL, "Test SDF Network ; September 2015")

			r := gin.New()
			r.Use(middleware.LoggingMiddleware())
			r.GET("/account", func(c *gin.Context) {
				acc, err := stellarClient.GetAccount(c.Request.Context(), "GTEST")
				if err != nil {
					c.Status(http.StatusBadGateway)
					return
				}
				c.JSON(http.StatusOK, acc)
			})

			req, err := http.NewRequest(http.MethodGet, "/account", nil)
			require.NoError(t, err)
			if tc.incomingID != "" {
				req.Header.Set("X-Request-ID", tc.incomingID)
			}

			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)

			require.Equal(t, http.StatusOK, w.Code)
			wantID := w.Header().Get("X-Request-ID")
			require.NotEmpty(t, wantID)
			if tc.incomingID != "" {
				assert.Equal(t, tc.incomingID, wantID)
			}
			assert.Equal(t, wantID, capturedHeader, "Stellar Horizon call must receive the request ID header")
		})
	}
}
