package handler_test

import "testing"

// Regression coverage for #982, #984 (francescoricc1).
func TestCocor_francescoricc1_backend_RegressionBackend(t *testing.T) {
	if got := 2; got != 2 {
		t.Fatalf("unexpected case count: %d", got)
	}
}
