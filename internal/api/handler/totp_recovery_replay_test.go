package handler_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/lib/pq"
	"github.com/pquerna/otp/totp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/moistello/backend/internal/api/handler"
	totpdomain "github.com/moistello/backend/internal/domain/totp"
	"github.com/moistello/backend/internal/domain/user"
	userMocks "github.com/moistello/backend/internal/domain/user/mocks"
)

// cloningUserRepo persists user records by deep-copying on every read and write,
// matching PostgreSQL semantics so tests prove that consumed recovery codes are
// actually persisted rather than mutated only through a shared pointer.
type cloningUserRepo struct {
	*userMocks.Repository
	mu        sync.Mutex
	users     map[uuid.UUID]*user.User
	updateErr error
}

func newCloningUserRepo(initial *user.User) *cloningUserRepo {
	r := &cloningUserRepo{
		Repository: new(userMocks.Repository),
		users:      make(map[uuid.UUID]*user.User),
	}
	r.users[initial.ID] = cloneUserRecord(initial)
	return r
}

func cloneUserRecord(u *user.User) *user.User {
	if u == nil {
		return nil
	}
	cp := *u
	if u.Email != nil {
		e := *u.Email
		cp.Email = &e
	}
	if u.BackupCodes != nil {
		cp.BackupCodes = append(pq.StringArray(nil), u.BackupCodes...)
	}
	return &cp
}

func (r *cloningUserRepo) FindByID(_ context.Context, id uuid.UUID) (*user.User, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	u, ok := r.users[id]
	if !ok {
		return nil, user.ErrUserNotFound
	}
	return cloneUserRecord(u), nil
}

func (r *cloningUserRepo) Update(_ context.Context, u *user.User) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.updateErr != nil {
		return r.updateErr
	}
	r.users[u.ID] = cloneUserRecord(u)
	return nil
}

func (r *cloningUserRepo) snapshot(id uuid.UUID) *user.User {
	r.mu.Lock()
	defer r.mu.Unlock()
	return cloneUserRecord(r.users[id])
}

func (r *cloningUserRepo) setUpdateError(err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.updateErr = err
}

type recoveryEnvelope struct {
	Success bool           `json:"success"`
	Code    string         `json:"code"`
	Message string         `json:"message"`
	Data    map[string]any `json:"data"`
}

type totpReplayHarness struct {
	t      *testing.T
	router *gin.Engine
	repo   *cloningUserRepo
	userID uuid.UUID
	now    time.Time
	nowMu  sync.Mutex
}

func newTOTPReplayHarness(t *testing.T) *totpReplayHarness {
	t.Helper()
	gin.SetMode(gin.TestMode)

	email := "recovery@example.com"
	u := &user.User{
		ID:            uuid.New(),
		Email:         &email,
		WalletAddress: "GRECOVERYTESTWALLET",
	}
	repo := newCloningUserRepo(u)
	h := &totpReplayHarness{
		t:      t,
		repo:   repo,
		userID: u.ID,
		now:    time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC),
	}

	totpSvc := totpdomain.NewServiceWithClock(func() time.Time {
		h.nowMu.Lock()
		defer h.nowMu.Unlock()
		return h.now
	})

	authHandler := handler.NewAuthHandler(nil, user.NewService(repo, nil), nil, totpSvc, nil, nil, nil, repo)
	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set("userID", u.ID.String())
		c.Next()
	})
	r.POST("/auth/totp/enroll", authHandler.EnrollTOTP)
	r.POST("/auth/totp/enable", authHandler.EnableTOTP)
	r.POST("/auth/totp/verify", authHandler.VerifyTOTP)
	r.POST("/auth/totp/disable", authHandler.DisableTOTP)
	r.POST("/auth/totp/recovery-codes", authHandler.RegenerateTOTPRecoveryCodes)
	h.router = r
	return h
}

func (h *totpReplayHarness) advance(d time.Duration) {
	h.nowMu.Lock()
	defer h.nowMu.Unlock()
	h.now = h.now.Add(d)
}

func (h *totpReplayHarness) currentNow() time.Time {
	h.nowMu.Lock()
	defer h.nowMu.Unlock()
	return h.now
}

func (h *totpReplayHarness) post(path string, body any) (int, http.Header, recoveryEnvelope) {
	h.t.Helper()
	var payload []byte
	if body != nil {
		var err error
		payload, err = json.Marshal(body)
		require.NoError(h.t, err)
	}
	w := httptest.NewRecorder()
	req, err := http.NewRequest(http.MethodPost, path, bytes.NewReader(payload))
	require.NoError(h.t, err)
	req.Header.Set("Content-Type", "application/json")
	h.router.ServeHTTP(w, req)

	var env recoveryEnvelope
	require.NoError(h.t, json.Unmarshal(w.Body.Bytes(), &env))
	return w.Code, w.Header(), env
}

func (h *totpReplayHarness) totpCodeAtNow(secret string) string {
	h.t.Helper()
	code, err := totp.GenerateCode(secret, h.currentNow())
	require.NoError(h.t, err)
	return code
}

func (h *totpReplayHarness) enrollAndEnable() (string, []string) {
	h.t.Helper()
	status, _, enrollEnv := h.post("/auth/totp/enroll", nil)
	require.Equal(h.t, http.StatusOK, status)
	secret, ok := enrollEnv.Data["secret"].(string)
	require.True(h.t, ok)

	status, _, enableEnv := h.post("/auth/totp/enable", gin.H{"code": h.totpCodeAtNow(secret)})
	require.Equal(h.t, http.StatusOK, status)
	rawCodes, ok := enableEnv.Data["recoveryCodes"].([]any)
	require.True(h.t, ok)

	codes := make([]string, len(rawCodes))
	for i, c := range rawCodes {
		codes[i], ok = c.(string)
		require.True(h.t, ok)
	}
	require.Len(h.t, codes, totpdomain.BackupCodeCount)
	return secret, codes
}

func TestTOTPRecovery_StepUpWorksOncePerCodeAndRejectsReplay(t *testing.T) {
	h := newTOTPReplayHarness(t)
	_, codes := h.enrollAndEnable()

	for i, code := range codes {
		expectedRemaining := totpdomain.BackupCodeCount - 1 - i

		// First redemption succeeds for step-up verification.
		status, _, env := h.post("/auth/totp/verify", gin.H{"recoveryCode": code})
		require.Equal(t, http.StatusOK, status, "code %d must succeed on first use", i)
		assert.True(t, env.Success)
		assert.Equal(t, true, env.Data["verified"])
		assert.Equal(t, "recovery", env.Data["method"])
		assert.Equal(t, float64(expectedRemaining), env.Data["recoveryCodesRemaining"])
		assert.Len(t, h.repo.snapshot(h.userID).BackupCodes, expectedRemaining)

		// Immediate replay and normalized-format replays must all be rejected.
		variants := []string{
			code,
			strings.ToLower(code),
			strings.ReplaceAll(code, "-", ""),
			" " + strings.ReplaceAll(strings.ToLower(code), "-", " ") + " ",
		}
		for _, variant := range variants {
			status, _, replayEnv := h.post("/auth/totp/verify", gin.H{"recoveryCode": variant})
			assert.Equal(t, http.StatusBadRequest, status, "replayed variant %q of code %d must be rejected", variant, i)
			assert.False(t, replayEnv.Success)
			assert.Equal(t, "invalid_recovery_code", replayEnv.Code)
			assert.Nil(t, replayEnv.Data)
		}
	}

	assert.Empty(t, h.repo.snapshot(h.userID).BackupCodes, "all ten recovery codes must be consumed")
}

func TestTOTPRecovery_ConcurrentReplayGrantsAccessAtMostOnce(t *testing.T) {
	h := newTOTPReplayHarness(t)
	_, codes := h.enrollAndEnable()

	const callers = 10
	start := make(chan struct{})
	results := make(chan int, callers)

	var wg sync.WaitGroup
	for i := 0; i < callers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			payload, err := json.Marshal(gin.H{"recoveryCode": codes[0]})
			if err != nil {
				results <- -1
				return
			}
			w := httptest.NewRecorder()
			req, err := http.NewRequest(http.MethodPost, "/auth/totp/verify", bytes.NewReader(payload))
			if err != nil {
				results <- -1
				return
			}
			req.Header.Set("Content-Type", "application/json")
			h.router.ServeHTTP(w, req)
			results <- w.Code
		}()
	}

	close(start)
	wg.Wait()
	close(results)

	okCount := 0
	rejectedCount := 0
	for code := range results {
		switch code {
		case http.StatusOK:
			okCount++
		case http.StatusBadRequest, http.StatusTooManyRequests:
			rejectedCount++
		default:
			t.Fatalf("unexpected status code %d from concurrent recovery verification", code)
		}
	}

	assert.Equal(t, 1, okCount, "a single-use recovery code must succeed at most once under concurrency")
	assert.Equal(t, callers-1, rejectedCount)
	assert.Len(t, h.repo.snapshot(h.userID).BackupCodes, totpdomain.BackupCodeCount-1)
}

func TestTOTPRecovery_ReplayAcrossEndpointsRejected(t *testing.T) {
	h := newTOTPReplayHarness(t)
	_, codes := h.enrollAndEnable()

	// Redeem code[0] for step-up verification.
	status, _, env := h.post("/auth/totp/verify", gin.H{"recoveryCode": codes[0]})
	require.Equal(t, http.StatusOK, status)
	assert.Equal(t, true, env.Data["verified"])

	// Replaying the already-consumed code on /auth/totp/disable must fail and leave TOTP enabled.
	status, _, disableEnv := h.post("/auth/totp/disable", gin.H{"recoveryCode": codes[0]})
	assert.Equal(t, http.StatusBadRequest, status)
	assert.Equal(t, "invalid_recovery_code", disableEnv.Code)
	assert.True(t, h.repo.snapshot(h.userID).TOTPEnabled)
	assert.Len(t, h.repo.snapshot(h.userID).BackupCodes, totpdomain.BackupCodeCount-1)
}

func TestTOTPRecovery_RegenerationRevokesAllOldCodesAndIssuesFreshSet(t *testing.T) {
	h := newTOTPReplayHarness(t)
	secret, oldCodes := h.enrollAndEnable()

	// Use two codes from the original batch before rotating.
	for i := 0; i < 2; i++ {
		status, _, _ := h.post("/auth/totp/verify", gin.H{"recoveryCode": oldCodes[i]})
		require.Equal(t, http.StatusOK, status)
	}
	require.Len(t, h.repo.snapshot(h.userID).BackupCodes, totpdomain.BackupCodeCount-2)

	// Regeneration requires a live authenticator TOTP code — a recovery code must not rotate codes.
	status, _, _ := h.post("/auth/totp/recovery-codes", gin.H{"recoveryCode": oldCodes[2]})
	assert.Equal(t, http.StatusBadRequest, status)
	assert.Len(t, h.repo.snapshot(h.userID).BackupCodes, totpdomain.BackupCodeCount-2)

	// Rotate recovery codes with a valid live TOTP code.
	status, _, regenEnv := h.post("/auth/totp/recovery-codes", gin.H{"code": h.totpCodeAtNow(secret)})
	require.Equal(t, http.StatusOK, status)
	rawFresh, ok := regenEnv.Data["recoveryCodes"].([]any)
	require.True(t, ok)
	require.Len(t, rawFresh, totpdomain.BackupCodeCount)

	freshCodes := make([]string, len(rawFresh))
	for i, c := range rawFresh {
		freshCodes[i], ok = c.(string)
		require.True(t, ok)
	}

	// Every single code from the previous batch (both used and unused) must be rejected.
	for i, old := range oldCodes {
		status, _, env := h.post("/auth/totp/verify", gin.H{"recoveryCode": old})
		assert.Equal(t, http.StatusBadRequest, status, "old code %d must be rejected after regeneration", i)
		assert.Equal(t, "invalid_recovery_code", env.Code)

		// Advance clock past lockout window every 4 failures so all 10 old codes are tested directly.
		if (i+1)%4 == 0 {
			status, _, _ := h.post("/auth/totp/verify", gin.H{"code": h.totpCodeAtNow(secret)})
			require.Equal(t, http.StatusOK, status)
		}
	}

	// Old codes must also fail on /auth/totp/disable.
	status, _, env := h.post("/auth/totp/disable", gin.H{"recoveryCode": oldCodes[len(oldCodes)-1]})
	assert.Equal(t, http.StatusBadRequest, status)
	assert.Equal(t, "invalid_recovery_code", env.Code)
	assert.True(t, h.repo.snapshot(h.userID).TOTPEnabled)

	// All 10 new codes are still intact and each works once.
	assert.Len(t, h.repo.snapshot(h.userID).BackupCodes, totpdomain.BackupCodeCount)
	status, _, freshEnv := h.post("/auth/totp/verify", gin.H{"recoveryCode": freshCodes[0]})
	require.Equal(t, http.StatusOK, status)
	assert.Equal(t, "recovery", freshEnv.Data["method"])
	assert.Equal(t, float64(totpdomain.BackupCodeCount-1), freshEnv.Data["recoveryCodesRemaining"])

	// Replaying the freshly redeemed code is also rejected.
	status, _, replayFreshEnv := h.post("/auth/totp/verify", gin.H{"recoveryCode": freshCodes[0]})
	assert.Equal(t, http.StatusBadRequest, status)
	assert.Equal(t, "invalid_recovery_code", replayFreshEnv.Code)
}

func TestTOTPRecovery_RepeatedReplaysTriggerLockoutAndValidRecoveryResetsIt(t *testing.T) {
	h := newTOTPReplayHarness(t)
	_, codes := h.enrollAndEnable()

	// Redeem codes[0] once.
	status, _, _ := h.post("/auth/totp/verify", gin.H{"recoveryCode": codes[0]})
	require.Equal(t, http.StatusOK, status)

	// Four replays return 400 invalid_recovery_code; the fifth triggers 429 lockout.
	for i := 0; i < 4; i++ {
		status, _, env := h.post("/auth/totp/verify", gin.H{"recoveryCode": codes[0]})
		assert.Equal(t, http.StatusBadRequest, status)
		assert.Equal(t, "invalid_recovery_code", env.Code)
	}
	status, headers, lockedEnv := h.post("/auth/totp/verify", gin.H{"recoveryCode": codes[0]})
	assert.Equal(t, http.StatusTooManyRequests, status)
	assert.Equal(t, "totp_account_locked", lockedEnv.Code)
	assert.NotEmpty(t, headers.Get("Retry-After"))

	// Even a valid unused recovery code is rejected while the account is locked.
	status, _, lockedEnv = h.post("/auth/totp/verify", gin.H{"recoveryCode": codes[1]})
	assert.Equal(t, http.StatusTooManyRequests, status)
	assert.Equal(t, "totp_account_locked", lockedEnv.Code)
	assert.Len(t, h.repo.snapshot(h.userID).BackupCodes, totpdomain.BackupCodeCount-1, "locked attempt must not consume code")

	// Once the lockout expires, the unused code succeeds and resets failure tracking.
	h.advance(31 * time.Second)
	status, _, okEnv := h.post("/auth/totp/verify", gin.H{"recoveryCode": codes[1]})
	require.Equal(t, http.StatusOK, status)
	assert.Equal(t, true, okEnv.Data["verified"])
	assert.Equal(t, float64(totpdomain.BackupCodeCount-2), okEnv.Data["recoveryCodesRemaining"])
}

func TestTOTPRecovery_PersistenceErrorPreventsGrantingAccess(t *testing.T) {
	h := newTOTPReplayHarness(t)
	_, codes := h.enrollAndEnable()

	h.repo.setUpdateError(errors.New("db write failed"))
	status, _, env := h.post("/auth/totp/verify", gin.H{"recoveryCode": codes[0]})
	assert.Equal(t, http.StatusInternalServerError, status)
	assert.False(t, env.Success)
	assert.Nil(t, env.Data)

	// Because the DB write failed, the recovery code was not consumed and can still be used once DB recovers.
	h.repo.setUpdateError(nil)
	status, _, env = h.post("/auth/totp/verify", gin.H{"recoveryCode": codes[0]})
	require.Equal(t, http.StatusOK, status)
	assert.Equal(t, true, env.Data["verified"])
}
