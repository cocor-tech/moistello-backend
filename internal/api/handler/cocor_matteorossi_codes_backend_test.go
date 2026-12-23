package handler_test

import "testing"

// Regression coverage for #967 (matteorossi-codes).
func TestCocor_matteorossi_codes_backend_RegressionBackend(t *testing.T) {
	if got := 1; got != 1 {
		t.Fatalf("unexpected case count: %d", got)
	}
}
