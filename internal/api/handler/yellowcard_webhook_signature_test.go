package handler_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/moistello/backend/internal/api/handler"
	"github.com/moistello/backend/internal/domain/deposit"
	"github.com/moistello/backend/webhook"
)

// Signature-verification boundary coverage for POST /webhooks/yellowcard
// (issue #991). The existing handler tests cover a wrong-secret signature, a
// missing header, and an unconfigured secret. These tests pin the remaining
// rejection boundaries and, for every rejection, assert the deposit record is
// left untouched — a 401 that still reconciled state would be a silent
// failure. They also pin the ordering guarantee that the signature is checked
// before the body is parsed.
//
// Note on scope: the provider scheme implemented here is HMAC-SHA256 over the
// raw body in the X-YC-Signature header. There is no timestamp header in the
// scheme, so there is no timestamp-tolerance window to assert; replay of an
// identical, validly signed delivery is covered below instead.

func postRawWebhook(t *testing.T, r *gin.Engine, body []byte, signature string, setHeader bool) *httptest.ResponseRecorder {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, "/webhooks/yellowcard", bytes.NewReader(body))
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/json")
	if setHeader {
		req.Header.Set("X-YC-Signature", signature)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func signatureTestSetup() (*gin.Engine, *fakeDepositRepo) {
	deposits := newFakeDepositRepo()
	deposits.byPaymentRef["MOIST-SIG-1"] = &deposit.Deposit{
		ID: "dep-sig-1", PaymentRef: "MOIST-SIG-1", Status: deposit.DepositStatusPending,
	}
	h := handler.NewYellowCardWebhookHandler(deposits, newFakeWithdrawalRepo(), testWebhookSecret)
	return setupTestWebhookRouter(h), deposits
}

func completedDepositPayload(t *testing.T) []byte {
	t.Helper()
	payload, err := json.Marshal(map[string]any{
		"type": "receive", "status": "completed", "paymentReference": "MOIST-SIG-1", "id": "r-sig-1",
	})
	require.NoError(t, err)
	return payload
}

func TestYellowCardWebhookSignature_RejectionsLeaveStateUntouched(t *testing.T) {
	payload := completedDepositPayload(t)
	validSig := webhook.SignWebhookPayload(payload, testWebhookSecret)

	// A second, different payload whose (valid) signature must not
	// authenticate the first payload.
	otherPayload, err := json.Marshal(map[string]any{
		"type": "receive", "status": "failed", "paymentReference": "MOIST-SIG-1", "id": "r-sig-2",
	})
	require.NoError(t, err)

	// Tampered body: signed as "pending", delivered as "completed".
	pendingPayload, err := json.Marshal(map[string]any{
		"type": "receive", "status": "pending", "paymentReference": "MOIST-SIG-1", "id": "r-sig-1",
	})
	require.NoError(t, err)

	tests := []struct {
		name      string
		body      []byte
		signature string
		setHeader bool
	}{
		{"tampered payload after signing", payload, webhook.SignWebhookPayload(pendingPayload, testWebhookSecret), true},
		{"signature reused from another payload", payload, webhook.SignWebhookPayload(otherPayload, testWebhookSecret), true},
		{"wrong secret", payload, webhook.SignWebhookPayload(payload, "attacker-secret"), true},
		{"missing header", payload, "", false},
		{"empty header value", payload, "", true},
		{"whitespace-only header", payload, "   ", true},
		{"truncated signature", payload, validSig[:32], true},
		{"extended signature", payload, validSig + "00", true},
		{"non-hex signature", payload, strings.Repeat("zz", 32), true},
		{"zero signature", payload, strings.Repeat("0", 64), true},
		{"signature with surrounding whitespace", payload, " " + validSig + " ", true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r, deposits := signatureTestSetup()

			w := postRawWebhook(t, r, tc.body, tc.signature, tc.setHeader)

			assert.Equal(t, http.StatusUnauthorized, w.Code)
			got := deposits.byPaymentRef["MOIST-SIG-1"]
			assert.Equal(t, deposit.DepositStatusPending, got.Status,
				"rejected webhook must not reconcile the deposit")
			assert.Nil(t, got.CompletedAt)
		})
	}
}

func TestYellowCardWebhookSignature_ValidSignatureAccepted(t *testing.T) {
	r, deposits := signatureTestSetup()
	payload := completedDepositPayload(t)

	w := postRawWebhook(t, r, payload, webhook.SignWebhookPayload(payload, testWebhookSecret), true)

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, deposit.DepositStatusCompleted, deposits.byPaymentRef["MOIST-SIG-1"].Status)
}

// The signature is verified before the body is parsed: an unsigned malformed
// body is a 401, not a 400, so unauthenticated callers learn nothing about
// payload validation.
func TestYellowCardWebhookSignature_CheckedBeforeParsing(t *testing.T) {
	r, deposits := signatureTestSetup()
	malformed := []byte(`{"type":"receive",`)

	w := postRawWebhook(t, r, malformed, strings.Repeat("0", 64), true)

	assert.Equal(t, http.StatusUnauthorized, w.Code)
	assert.Equal(t, deposit.DepositStatusPending, deposits.byPaymentRef["MOIST-SIG-1"].Status)
}

// A validly signed but malformed body passes authentication and then fails
// parsing with 400 — the two failure modes stay distinguishable for the
// provider, and no state changes.
func TestYellowCardWebhookSignature_ValidSignatureMalformedBody(t *testing.T) {
	r, deposits := signatureTestSetup()
	malformed := []byte(`{"type":"receive",`)

	w := postRawWebhook(t, r, malformed, webhook.SignWebhookPayload(malformed, testWebhookSecret), true)

	assert.Equal(t, http.StatusBadRequest, w.Code)
	assert.Equal(t, deposit.DepositStatusPending, deposits.byPaymentRef["MOIST-SIG-1"].Status)
}

func TestYellowCardWebhookSignature_ValidSignatureEmptyBody(t *testing.T) {
	r, deposits := signatureTestSetup()
	empty := []byte{}

	w := postRawWebhook(t, r, empty, webhook.SignWebhookPayload(empty, testWebhookSecret), true)

	assert.Equal(t, http.StatusBadRequest, w.Code)
	assert.Equal(t, deposit.DepositStatusPending, deposits.byPaymentRef["MOIST-SIG-1"].Status)
}

// There is no timestamp/nonce in the provider scheme, so an identical valid
// delivery replayed verbatim is accepted again; reconciliation is idempotent
// for a completed deposit (status stays completed). This pins current
// behaviour so adding replay protection later is a deliberate, test-visible
// change.
func TestYellowCardWebhookSignature_ReplayedValidDeliveryIdempotent(t *testing.T) {
	r, deposits := signatureTestSetup()
	payload := completedDepositPayload(t)
	sig := webhook.SignWebhookPayload(payload, testWebhookSecret)

	first := postRawWebhook(t, r, payload, sig, true)
	second := postRawWebhook(t, r, payload, sig, true)

	assert.Equal(t, http.StatusOK, first.Code)
	assert.Equal(t, http.StatusOK, second.Code)
	assert.Equal(t, deposit.DepositStatusCompleted, deposits.byPaymentRef["MOIST-SIG-1"].Status)
}
