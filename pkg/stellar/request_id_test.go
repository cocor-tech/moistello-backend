package stellar_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/moistello/backend/pkg/logger"
	"github.com/moistello/backend/pkg/stellar"
)

func TestClient_PropagatesRequestIDToHorizonCalls(t *testing.T) {
	var (
		mu              sync.Mutex
		capturedHeaders []string
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		capturedHeaders = append(capturedHeaders, r.Header.Get(stellar.RequestIDHeader))
		mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/accounts/" + testAccount:
			_, _ = w.Write([]byte(`{"id":"` + testAccount + `","sequence":"10","balances":[]}`))
		case "/transactions/txhash-1":
			_, _ = w.Write([]byte(`{"hash":"txhash-1","successful":true}`))
		case "/transactions/txhash-1/operations":
			_, _ = w.Write([]byte(`{"_embedded":{"records":[{"type":"payment","to":"` + testRecipient + `","amount":"50.0000000"}]}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	client := stellar.NewClient(srv.URL, srv.URL, passphrase)
	ctx := context.WithValue(context.Background(), logger.RequestIDKey, "req-horizon-propagation")

	acc, err := client.GetAccount(ctx, testAccount)
	require.NoError(t, err)
	require.Equal(t, testAccount, acc.ID)

	ok, err := client.VerifyPayment(ctx, "txhash-1", testRecipient, "50.0000000")
	require.NoError(t, err)
	require.True(t, ok)

	mu.Lock()
	got := append([]string(nil), capturedHeaders...)
	mu.Unlock()

	// GetAccount (1) + VerifyPayment -> GetTransaction (1) + operations (1) = 3 Horizon calls.
	require.Len(t, got, 3)
	for i, header := range got {
		assert.Equal(t, "req-horizon-propagation", header, "Horizon call %d must carry X-Request-ID", i)
	}
}

func TestClient_OmitsRequestIDHeaderWhenAbsentFromContext(t *testing.T) {
	var seenHeader string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenHeader = r.Header.Get(stellar.RequestIDHeader)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"` + testAccount + `","sequence":"1","balances":[]}`))
	}))
	defer srv.Close()

	client := stellar.NewClient(srv.URL, srv.URL, passphrase)
	_, err := client.GetAccount(context.Background(), testAccount)
	require.NoError(t, err)
	assert.Empty(t, seenHeader)
}

func TestSimulator_PropagatesRequestIDToSorobanRPC(t *testing.T) {
	var seenHeader string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenHeader = r.Header.Get(stellar.RequestIDHeader)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"transaction_data":"AAAA","cost":{"cpu_instructions":100,"memory_bytes":200}}}`))
	}))
	defer srv.Close()

	sim := stellar.NewSimulator(srv.URL)
	ctx := context.WithValue(context.Background(), logger.RequestIDKey, "req-soroban-sim-1")

	res, err := sim.SimulateTransaction(ctx, &stellar.Transaction{
		SourceAccount: testAccount,
		Fee:           100,
		Sequence:      1,
	})
	require.NoError(t, err)
	require.NotNil(t, res)
	assert.Equal(t, "req-soroban-sim-1", seenHeader)
}

func TestSubmitter_PropagatesRequestIDToSorobanRPC(t *testing.T) {
	var seenHeader string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenHeader = r.Header.Get(stellar.RequestIDHeader)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"status":"PENDING","hash":"submitted-hash-1"}}`))
	}))
	defer srv.Close()

	sub := stellar.NewSubmitter(srv.URL, srv.URL)
	ctx := context.WithValue(context.Background(), logger.RequestIDKey, "req-soroban-submit-1")

	hash, err := sub.SubmitWithRetry(ctx, "AAAA", stellar.SubmitConfig{
		MaxAttempts: 1,
		Backoff:     []time.Duration{time.Millisecond},
	})
	require.NoError(t, err)
	assert.Equal(t, "submitted-hash-1", hash)
	assert.Equal(t, "req-soroban-submit-1", seenHeader)
}
