package handler

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type mockRabbit struct {
	alive bool
}

func (m *mockRabbit) IsAlive() bool {
	return m.alive
}

type mockMobileMoney struct {
	providers  []string
	currencies []string
}

func (m *mockMobileMoney) ActiveProviderNames() []string {
	return m.providers
}

func (m *mockMobileMoney) SupportedCurrencies() []string {
	return m.currencies
}

func setupTestHealthHandler(t *testing.T) (*HealthHandler, sqlmock.Sqlmock, func()) {
	gin.SetMode(gin.TestMode)
	mockDB, mock, err := sqlmock.New(sqlmock.MonitorPingsOption(true))
	require.NoError(t, err)

	mr, err := miniredis.Run()
	require.NoError(t, err)

	rds := redis.NewClient(&redis.Options{Addr: mr.Addr()})

	// Stub Stellar RPC + Horizon so the health check sees them as reachable
	// without requiring external services on fixed localhost ports.
	stellarRPC := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `{"jsonrpc":"2.0","id":1,"result":{"status":"healthy"}}`)
	}))
	horizon := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	h := NewHealthHandler(mockDB, rds, stellarRPC.URL, horizon.URL)
	h.WithRabbitMQ(&mockRabbit{alive: true})

	cleanup := func() {
		stellarRPC.Close()
		horizon.Close()
		_ = mockDB.Close()
		_ = rds.Close()
		mr.Close()
	}

	return h, mock, cleanup
}

func TestHealthHandler_Health_AllHealthy(t *testing.T) {
	h, mock, cleanup := setupTestHealthHandler(t)
	defer cleanup()

	mock.ExpectPing()

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/health", nil)

	h.Health(c)

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), "ok")
}

func TestHealthHandler_Health_PostgresDown(t *testing.T) {
	h, mock, cleanup := setupTestHealthHandler(t)
	defer cleanup()

	mock.ExpectPing().WillReturnError(sql.ErrConnDone)

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/health", nil)

	h.Health(c)

	assert.Equal(t, http.StatusServiceUnavailable, w.Code)
	assert.Contains(t, w.Body.String(), "degraded")
	assert.Contains(t, w.Body.String(), "unhealthy")
}

func TestHealthHandler_Readiness_Unhealthy(t *testing.T) {
	h, mock, cleanup := setupTestHealthHandler(t)
	defer cleanup()

	h.WithRabbitMQ(&mockRabbit{alive: false})
	mock.ExpectPing()

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/health/ready", nil)

	h.Readiness(c)

	assert.Equal(t, http.StatusServiceUnavailable, w.Code)
	assert.Contains(t, w.Body.String(), "not ready")
}

func TestHealthHandler_Readiness_ReportsPerDependencyStatus(t *testing.T) {
	h, mock, cleanup := setupTestHealthHandler(t)
	defer cleanup()

	mock.ExpectPing().WillReturnError(sql.ErrConnDone)

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/health/ready", nil)

	h.Readiness(c)

	var resp HealthResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.Equal(t, http.StatusServiceUnavailable, w.Code)
	assert.Equal(t, "not ready", resp.Status)
	assert.Equal(t, "unhealthy", resp.Dependencies["postgres"].Status)
	assert.Equal(t, "healthy", resp.Dependencies["redis"].Status)
	assert.Equal(t, "healthy", resp.Dependencies["rabbitmq"].Status)
}

func TestHealthHandler_Readiness_RedisDown(t *testing.T) {
	gin.SetMode(gin.TestMode)
	mockDB, mock, err := sqlmock.New(sqlmock.MonitorPingsOption(true))
	require.NoError(t, err)
	defer func() { _ = mockDB.Close() }()
	mock.ExpectPing()

	// Nothing listens on this address, so the Redis check must fail.
	rds := redis.NewClient(&redis.Options{Addr: "127.0.0.1:1", MaxRetries: -1})
	defer func() { _ = rds.Close() }()

	h := NewHealthHandler(mockDB, rds, "", "")
	h.WithRabbitMQ(&mockRabbit{alive: true})
	h.SetTimeout(200 * time.Millisecond)

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/health/ready", nil)

	h.Readiness(c)

	var resp HealthResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.Equal(t, http.StatusServiceUnavailable, w.Code)
	assert.Equal(t, "unhealthy", resp.Dependencies["redis"].Status)
	assert.Equal(t, "healthy", resp.Dependencies["postgres"].Status)
}

func TestHealthHandler_Liveness(t *testing.T) {
	h, _, cleanup := setupTestHealthHandler(t)
	defer cleanup()

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/health/live", nil)

	h.Liveness(c)

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), "ok")
}

func TestHealthHandler_WithMobileMoney(t *testing.T) {
	first := &mockMobileMoney{providers: []string{"yellowcard"}, currencies: []string{"NGN"}}
	second := &mockMobileMoney{providers: []string{"flutterwave"}, currencies: []string{"GHS"}}

	tests := []struct {
		name    string
		initial mobileMoneyChecker
		attach  mobileMoneyChecker
		want    mobileMoneyChecker
	}{
		{
			name:   "attaches non-nil mobile money checker",
			attach: first,
			want:   first,
		},
		{
			name:    "replaces existing mobile money checker",
			initial: first,
			attach:  second,
			want:    second,
		},
		{
			name:    "clears mobile money checker when nil is passed",
			initial: first,
			attach:  nil,
			want:    nil,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			h := NewHealthHandler(nil, nil, "", "")
			h.mm = tc.initial

			got := h.WithMobileMoney(tc.attach)

			assert.Same(t, h, got)
			assert.Equal(t, tc.want, h.mm)
		})
	}
}

func TestHealthHandler_CheckMobileMoney(t *testing.T) {
	tests := []struct {
		name       string
		checker    mobileMoneyChecker
		wantStatus string
		wantMsg    string
	}{
		{
			name:       "nil checker reports not configured",
			checker:    nil,
			wantStatus: "healthy",
			wantMsg:    "not configured",
		},
		{
			name:       "zero active providers",
			checker:    &mockMobileMoney{providers: nil, currencies: nil},
			wantStatus: "healthy",
			wantMsg:    "0 active providers (no mobile money configured)",
		},
		{
			name:       "single active provider with currencies",
			checker:    &mockMobileMoney{providers: []string{"yellowcard"}, currencies: []string{"NGN", "KES"}},
			wantStatus: "healthy",
			wantMsg:    "1 active provider(s): yellowcard (supported currencies: NGN, KES)",
		},
		{
			name:       "multiple active providers with currencies",
			checker:    &mockMobileMoney{providers: []string{"yellowcard", "flutterwave"}, currencies: []string{"NGN", "GHS"}},
			wantStatus: "healthy",
			wantMsg:    "2 active provider(s): yellowcard, flutterwave (supported currencies: NGN, GHS)",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			h := NewHealthHandler(nil, nil, "", "").WithMobileMoney(tc.checker)

			got := h.checkMobileMoney()

			assert.Equal(t, tc.wantStatus, got.Status)
			assert.Equal(t, tc.wantMsg, got.Message)
		})
	}
}

func TestHealthHandler_Health_IncludesMobileMoneyWhenConfigured(t *testing.T) {
	h, mock, cleanup := setupTestHealthHandler(t)
	defer cleanup()

	h.WithMobileMoney(&mockMobileMoney{
		providers:  []string{"yellowcard"},
		currencies: []string{"NGN", "KES"},
	})
	mock.ExpectPing()

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/health", nil)

	h.Health(c)

	var resp HealthResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.Equal(t, http.StatusOK, w.Code)
	mmStatus, ok := resp.Dependencies["mobile_money"]
	require.True(t, ok, "expected mobile_money dependency in health response")
	assert.Equal(t, "healthy", mmStatus.Status)
	assert.Equal(t, "1 active provider(s): yellowcard (supported currencies: NGN, KES)", mmStatus.Message)
}

func TestHealthHandler_IndexerLag(t *testing.T) {
	gin.SetMode(gin.TestMode)

	tests := []struct {
		name           string
		useNilRedis    bool
		redisVal       string
		setRedisKey    bool
		target         string
		acceptHeader   string
		wantContentTyp string
		wantLag        int64
		wantPrometheus bool
	}{
		{
			name:        "json response with lag value from redis",
			setRedisKey: true,
			redisVal:    "42",
			target:      "/internal/indexer/lag",
			wantLag:     42,
		},
		{
			name:        "json response defaults to 0 when key is missing",
			setRedisKey: false,
			target:      "/internal/indexer/lag",
			wantLag:     0,
		},
		{
			name:        "json response defaults to 0 on non-integer redis value",
			setRedisKey: true,
			redisVal:    "not-a-number",
			target:      "/internal/indexer/lag",
			wantLag:     0,
		},
		{
			name:        "json response defaults to 0 when redis is nil",
			useNilRedis: true,
			target:      "/internal/indexer/lag",
			wantLag:     0,
		},
		{
			name:           "prometheus format via Accept header",
			setRedisKey:    true,
			redisVal:       "15",
			target:         "/internal/indexer/lag",
			acceptHeader:   "text/plain",
			wantContentTyp: "text/plain; version=0.0.4",
			wantLag:        15,
			wantPrometheus: true,
		},
		{
			name:           "prometheus format via query param with nil redis",
			useNilRedis:    true,
			target:         "/internal/indexer/lag?format=prometheus",
			wantContentTyp: "text/plain; version=0.0.4",
			wantLag:        0,
			wantPrometheus: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var rds *redis.Client
			if !tc.useNilRedis {
				mr, err := miniredis.Run()
				require.NoError(t, err)
				defer mr.Close()

				if tc.setRedisKey {
					require.NoError(t, mr.Set("indexer:lag_seconds", tc.redisVal))
				}

				rds = redis.NewClient(&redis.Options{Addr: mr.Addr()})
				defer func() { _ = rds.Close() }()
			}

			h := NewHealthHandler(nil, rds, "", "")

			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			req := httptest.NewRequest(http.MethodGet, tc.target, nil)
			if tc.acceptHeader != "" {
				req.Header.Set("Accept", tc.acceptHeader)
			}
			c.Request = req

			h.IndexerLag(c)

			assert.Equal(t, http.StatusOK, w.Code)
			if tc.wantPrometheus {
				assert.Equal(t, tc.wantContentTyp, w.Header().Get("Content-Type"))
				body := w.Body.String()
				assert.Contains(t, body, fmt.Sprintf("moistello_indexer_ledger_lag %d\n", tc.wantLag))
				assert.Contains(t, body, "moistello_indexer_queue_depth 0\n")
				assert.Contains(t, body, "moistello_indexer_processing_rate 10.00\n")
				return
			}

			var resp struct {
				LedgerLag      int64   `json:"ledgerLag"`
				QueueDepth     int     `json:"queueDepth"`
				ProcessingRate float64 `json:"processingRate"`
			}
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
			assert.Equal(t, tc.wantLag, resp.LedgerLag)
			assert.Equal(t, 0, resp.QueueDepth)
			assert.Equal(t, 10.0, resp.ProcessingRate)
		})
	}
}
