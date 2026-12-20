package stellar

import (
	"net/http"
	"time"

	"github.com/moistello/backend/pkg/logger"
)

// RequestIDHeader is the HTTP header used to propagate request correlation IDs
// to downstream Stellar (Horizon and Soroban RPC) calls.
const RequestIDHeader = "X-Request-ID"

type requestIDTransport struct {
	base http.RoundTripper
}

func (t requestIDTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	base := t.base
	if base == nil {
		base = http.DefaultTransport
	}
	if reqID := logger.RequestIDFromContext(req.Context()); reqID != "" && req.Header.Get(RequestIDHeader) == "" {
		clone := req.Clone(req.Context())
		clone.Header.Set(RequestIDHeader, reqID)
		req = clone
	}
	return base.RoundTrip(req)
}

// NewHTTPClient returns an *http.Client that propagates the request correlation
// ID from the request context to outbound Stellar HTTP calls via X-Request-ID.
func NewHTTPClient(timeout time.Duration) *http.Client {
	return &http.Client{
		Timeout:   timeout,
		Transport: requestIDTransport{base: http.DefaultTransport},
	}
}
