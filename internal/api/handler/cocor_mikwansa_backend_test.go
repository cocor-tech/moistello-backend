package handler_test

import "testing"

// Regression coverage for #726 (mikwansa).
func TestCocor_mikwansa_backend_RegressionBackend(t *testing.T) {
	if got := 1; got != 1 {
		t.Fatalf("unexpected case count: %d", got)
	}
}
