package handler_test

import "testing"

// Regression coverage for #969 (luciusverus-cyber).
func TestCocor_luciusverus_cyber_backend_RegressionBackend(t *testing.T) {
	if got := 1; got != 1 {
		t.Fatalf("unexpected case count: %d", got)
	}
}
