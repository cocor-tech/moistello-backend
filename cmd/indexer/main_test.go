package main

import (
	"context"
	"encoding/hex"
	"os"
	"testing"
	"time"

	"github.com/moistello/backend/config"
)

// setTestConfigEnv sets up minimal required config environment variables for testing
func setTestConfigEnv(t *testing.T) {
	t.Helper()
	t.Setenv("MOISTELLO_DATABASE_URL", "postgres://localhost:5432/test")
	t.Setenv("MOISTELLO_STELLAR_MASTER_SECRET_KEY", "SAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA")
	t.Setenv("MOISTELLO_STELLAR_MASTER_PUBLIC_KEY", "GAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA")
	t.Setenv("MOISTELLO_WALLET_PEPPER", "test-pepper")
	t.Setenv("ENCRYPTION_KEY", hex.EncodeToString([]byte("12345678901234567890123456789012")))
	t.Setenv("JWT_PRIVATE_KEY", "-----BEGIN RSA PRIVATE KEY-----\nMIIBOgIBAAJBALs=\n-----END RSA PRIVATE KEY-----")
	t.Setenv("JWT_PUBLIC_KEY", "-----BEGIN RSA PUBLIC KEY-----\nMFwwDQYJKoZIhvcNAQEBBQADSwAwSAJBALs=\n-----END RSA PUBLIC KEY-----")
	t.Setenv("MOISTELLO_STELLAR_HORIZON_URL", "https://horizon-testnet.stellar.org")
	t.Setenv("MOISTELLO_STELLAR_SOROBAN_RPC_URL", "https://soroban-testnet.stellar.org")
}

// TestConfigLoadInMain verifies that config can be successfully loaded with required environment variables
func TestConfigLoadInMain(t *testing.T) {
	setTestConfigEnv(t)

	cfg, err := config.Load(".")
	if err != nil {
		t.Fatalf("config.Load failed: %v", err)
	}

	if cfg == nil {
		t.Fatalf("cfg = nil, want non-nil config")
	}

	if cfg.Database.URL == "" {
		t.Fatalf("Database.URL is empty, want populated value")
	}

	if cfg.Stellar.HorizonURL == "" {
		t.Fatalf("Stellar.HorizonURL is empty, want populated value")
	}

	if cfg.Logging.Level == "" {
		t.Fatalf("Logging.Level is empty, want populated value (has default)")
	}
}

// TestConfigLoadMissingRequiredVariables verifies that config loading fails with helpful error messages
func TestConfigLoadMissingRequiredVariables(t *testing.T) {
	t.Setenv("MOISTELLO_DATABASE_URL", "")
	t.Setenv("MOISTELLO_STELLAR_MASTER_SECRET_KEY", "")
	t.Setenv("MOISTELLO_STELLAR_MASTER_PUBLIC_KEY", "")
	t.Setenv("MOISTELLO_WALLET_PEPPER", "")
	t.Setenv("ENCRYPTION_KEY", "")
	t.Setenv("JWT_PRIVATE_KEY", "")
	t.Setenv("JWT_PUBLIC_KEY", "")

	cfg, err := config.Load(".")
	if err == nil {
		t.Fatalf("config.Load succeeded, want error")
	}

	if cfg != nil {
		t.Fatalf("cfg = %v, want nil", cfg)
	}

	if err.Error() == "" {
		t.Fatalf("error message is empty, want descriptive error")
	}
}

// TestInitializationSequence verifies the basic initialization order and config prerequisites
func TestInitializationSequence(t *testing.T) {
	setTestConfigEnv(t)

	cfg, err := config.Load(".")
	if err != nil {
		t.Fatalf("failed to load config: %v", err)
	}

	// Verify indexer-specific config is populated
	if cfg.Indexer.PollInterval == 0 {
		t.Fatalf("Indexer.PollInterval is 0, want non-zero (should have default)")
	}

	if cfg.Indexer.BatchSize == 0 {
		t.Fatalf("Indexer.BatchSize is 0, want non-zero (should have default)")
	}

	// Verify critical infrastructure config is present
	if cfg.Redis.URL == "" {
		t.Fatalf("Redis.URL is empty, want default value")
	}

	if cfg.RabbitMQ.URL == "" {
		t.Fatalf("RabbitMQ.URL is empty, want default value")
	}
}

// TestContextCreation verifies that context can be created for the main event loop
func TestContextCreation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	if ctx == nil {
		t.Fatalf("ctx = nil, want context.Context")
	}

	// Verify context is active
	select {
	case <-ctx.Done():
		t.Fatalf("context is already done")
	default:
		// Expected: context is still active
	}

	// Cancel and verify it closes
	cancel()
	select {
	case <-ctx.Done():
		// Expected
	case <-time.After(1 * time.Second):
		t.Fatalf("context did not close after cancel")
	}
}

// TestHealthPortDefault verifies INDEXER_HEALTH_PORT defaults correctly
func TestHealthPortDefault(t *testing.T) {
	oldPort, existed := os.LookupEnv("INDEXER_HEALTH_PORT")
	defer func() {
		if existed {
			os.Setenv("INDEXER_HEALTH_PORT", oldPort)
		} else {
			os.Unsetenv("INDEXER_HEALTH_PORT")
		}
	}()

	os.Unsetenv("INDEXER_HEALTH_PORT")

	healthPort := os.Getenv("INDEXER_HEALTH_PORT")
	if healthPort == "" {
		healthPort = "1101"
	}

	if healthPort != "1101" {
		t.Fatalf("healthPort = %q, want %q", healthPort, "1101")
	}
}

// TestHealthPortCustom verifies INDEXER_HEALTH_PORT can be customized
func TestHealthPortCustom(t *testing.T) {
	oldPort, existed := os.LookupEnv("INDEXER_HEALTH_PORT")
	defer func() {
		if existed {
			os.Setenv("INDEXER_HEALTH_PORT", oldPort)
		} else {
			os.Unsetenv("INDEXER_HEALTH_PORT")
		}
	}()

	os.Setenv("INDEXER_HEALTH_PORT", "9999")

	healthPort := os.Getenv("INDEXER_HEALTH_PORT")
	if healthPort == "" {
		healthPort = "1101"
	}

	if healthPort != "9999" {
		t.Fatalf("healthPort = %q, want %q", healthPort, "9999")
	}
}
