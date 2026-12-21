package config_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/moistello/backend/config"
)

func TestLoad_EachRequiredVariableMissing(t *testing.T) {
	cases := []struct {
		name        string
		clearEnv    []string
		wantContain string
	}{
		{
			name:        "database.url missing",
			clearEnv:    []string{"MOISTELLO_DATABASE_URL", "DATABASE_URL"},
			wantContain: "database.url",
		},
		{
			name:        "stellar.master_secret_key missing",
			clearEnv:    []string{"MOISTELLO_STELLAR_MASTER_SECRET_KEY", "STELLAR_MASTER_SECRET_KEY"},
			wantContain: "stellar.master_secret_key",
		},
		{
			name:        "stellar.master_public_key missing",
			clearEnv:    []string{"MOISTELLO_STELLAR_MASTER_PUBLIC_KEY", "STELLAR_MASTER_PUBLIC_KEY"},
			wantContain: "stellar.master_public_key",
		},
		{
			name:        "security.wallet_pepper missing",
			clearEnv:    []string{"MOISTELLO_WALLET_PEPPER"},
			wantContain: "security.wallet_pepper",
		},
		{
			name:        "security.encryption_key missing",
			clearEnv:    []string{"ENCRYPTION_KEY"},
			wantContain: "security.encryption_key",
		},
		{
			name:        "auth.jwt_private_key_pem missing",
			clearEnv:    []string{"JWT_PRIVATE_KEY", "MOISTELLO_AUTH_JWT_PRIVATE_KEY_PATH"},
			wantContain: "auth.jwt_private_key_pem",
		},
		{
			name:        "auth.jwt_public_key_pem missing",
			clearEnv:    []string{"JWT_PUBLIC_KEY", "MOISTELLO_AUTH_JWT_PUBLIC_KEY_PATH"},
			wantContain: "auth.jwt_public_key_pem",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			setRequiredConfigEnv(t)
			for _, envKey := range tc.clearEnv {
				t.Setenv(envKey, "")
			}

			var (
				cfg *config.Config
				err error
			)
			require.NotPanics(t, func() {
				cfg, err = config.Load("")
			})
			require.Error(t, err, "startup must fail when %s is missing", tc.wantContain)
			assert.Nil(t, cfg)
			assert.Contains(t, err.Error(), tc.wantContain, "error must name the missing variable")
		})
	}
}

func TestLoad_RequiredVariableWhitespaceOnlyFails(t *testing.T) {
	setRequiredConfigEnv(t)
	t.Setenv("MOISTELLO_WALLET_PEPPER", "   ")

	cfg, err := config.Load("")
	require.Error(t, err)
	assert.Nil(t, cfg)
	assert.Contains(t, err.Error(), "security.wallet_pepper")
}

func TestLoad_OutOfRangeNumericValues(t *testing.T) {
	cases := []struct {
		name        string
		envKey      string
		envVal      string
		wantContain string
	}{
		{
			name:        "server.port zero",
			envKey:      "MOISTELLO_SERVER_PORT",
			envVal:      "0",
			wantContain: "server.port",
		},
		{
			name:        "server.port negative",
			envKey:      "MOISTELLO_SERVER_PORT",
			envVal:      "-1",
			wantContain: "server.port",
		},
		{
			name:        "server.port above max",
			envKey:      "MOISTELLO_SERVER_PORT",
			envVal:      "65536",
			wantContain: "server.port",
		},
		{
			name:        "server.http_redirect_port zero",
			envKey:      "MOISTELLO_SERVER_HTTP_REDIRECT_PORT",
			envVal:      "0",
			wantContain: "server.http_redirect_port",
		},
		{
			name:        "server.http_redirect_port above max",
			envKey:      "MOISTELLO_SERVER_HTTP_REDIRECT_PORT",
			envVal:      "70000",
			wantContain: "server.http_redirect_port",
		},
		{
			name:        "database.max_open_conns zero",
			envKey:      "MOISTELLO_DATABASE_MAX_OPEN_CONNS",
			envVal:      "0",
			wantContain: "database.max_open_conns",
		},
		{
			name:        "database.max_open_conns negative",
			envKey:      "MOISTELLO_DATABASE_MAX_OPEN_CONNS",
			envVal:      "-5",
			wantContain: "database.max_open_conns",
		},
		{
			name:        "database.max_idle_conns negative",
			envKey:      "MOISTELLO_DATABASE_MAX_IDLE_CONNS",
			envVal:      "-1",
			wantContain: "database.max_idle_conns",
		},
		{
			name:        "redis.db negative",
			envKey:      "MOISTELLO_REDIS_DB",
			envVal:      "-1",
			wantContain: "redis.db",
		},
		{
			name:        "redis.pool_size zero",
			envKey:      "MOISTELLO_REDIS_POOL_SIZE",
			envVal:      "0",
			wantContain: "redis.pool_size",
		},
		{
			name:        "redis.pool_size negative",
			envKey:      "MOISTELLO_REDIS_POOL_SIZE",
			envVal:      "-10",
			wantContain: "redis.pool_size",
		},
		{
			name:        "indexer.batch_size zero",
			envKey:      "MOISTELLO_INDEXER_BATCH_SIZE",
			envVal:      "0",
			wantContain: "indexer.batch_size",
		},
		{
			name:        "indexer.batch_size negative",
			envKey:      "MOISTELLO_INDEXER_BATCH_SIZE",
			envVal:      "-1",
			wantContain: "indexer.batch_size",
		},
		{
			name:        "security.argon2_time zero",
			envKey:      "MOISTELLO_SECURITY_ARGON2_TIME",
			envVal:      "0",
			wantContain: "security.argon2_time",
		},
		{
			name:        "security.argon2_time negative",
			envKey:      "MOISTELLO_SECURITY_ARGON2_TIME",
			envVal:      "-1",
			wantContain: "security.argon2_time",
		},
		{
			name:        "security.argon2_memory zero",
			envKey:      "MOISTELLO_SECURITY_ARGON2_MEMORY",
			envVal:      "0",
			wantContain: "security.argon2_memory",
		},
		{
			name:        "security.argon2_memory negative",
			envKey:      "MOISTELLO_SECURITY_ARGON2_MEMORY",
			envVal:      "-1024",
			wantContain: "security.argon2_memory",
		},
		{
			name:        "security.argon2_threads zero",
			envKey:      "MOISTELLO_SECURITY_ARGON2_THREADS",
			envVal:      "0",
			wantContain: "security.argon2_threads",
		},
		{
			name:        "security.argon2_threads negative",
			envKey:      "MOISTELLO_SECURITY_ARGON2_THREADS",
			envVal:      "-2",
			wantContain: "security.argon2_threads",
		},
		{
			name:        "tracing.sample_rate negative",
			envKey:      "MOISTELLO_TRACING_SAMPLE_RATE",
			envVal:      "-0.1",
			wantContain: "tracing.sample_rate",
		},
		{
			name:        "tracing.sample_rate above one",
			envKey:      "MOISTELLO_TRACING_SAMPLE_RATE",
			envVal:      "1.5",
			wantContain: "tracing.sample_rate",
		},
		{
			name:        "rate_limit.global zero",
			envKey:      "MOISTELLO_RATE_LIMIT_GLOBAL",
			envVal:      "0",
			wantContain: "rate_limit.global",
		},
		{
			name:        "rate_limit.authenticated zero",
			envKey:      "MOISTELLO_RATE_LIMIT_AUTHENTICATED",
			envVal:      "0",
			wantContain: "rate_limit.authenticated",
		},
		{
			name:        "rate_limit.auth negative",
			envKey:      "MOISTELLO_RATE_LIMIT_AUTH",
			envVal:      "-1",
			wantContain: "rate_limit.auth",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			setRequiredConfigEnv(t)
			t.Setenv(tc.envKey, tc.envVal)

			var (
				cfg *config.Config
				err error
			)
			require.NotPanics(t, func() {
				cfg, err = config.Load("")
			})
			require.Error(t, err, "startup must fail for %s=%s", tc.envKey, tc.envVal)
			assert.Nil(t, cfg)
			assert.Contains(t, err.Error(), tc.wantContain, "error must name the offending variable")
		})
	}
}

func TestLoad_ValidBoundaryNumericValues(t *testing.T) {
	cases := []struct {
		name   string
		envKey string
		envVal string
	}{
		{name: "server.port min", envKey: "MOISTELLO_SERVER_PORT", envVal: "1"},
		{name: "server.port max", envKey: "MOISTELLO_SERVER_PORT", envVal: "65535"},
		{name: "database.max_idle_conns zero", envKey: "MOISTELLO_DATABASE_MAX_IDLE_CONNS", envVal: "0"},
		{name: "redis.db zero", envKey: "MOISTELLO_REDIS_DB", envVal: "0"},
		{name: "tracing.sample_rate zero", envKey: "MOISTELLO_TRACING_SAMPLE_RATE", envVal: "0"},
		{name: "tracing.sample_rate one", envKey: "MOISTELLO_TRACING_SAMPLE_RATE", envVal: "1"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			setRequiredConfigEnv(t)
			t.Setenv(tc.envKey, tc.envVal)

			cfg, err := config.Load("")
			require.NoError(t, err)
			require.NotNil(t, cfg)
		})
	}
}

func TestLoad_CollectsMultipleInvalidValuesInSinglePass(t *testing.T) {
	setRequiredConfigEnv(t)
	t.Setenv("ENCRYPTION_KEY", "not-valid-hex")
	t.Setenv("MOISTELLO_SERVER_PORT", "70000")
	t.Setenv("MOISTELLO_SECURITY_ARGON2_TIME", "0")
	t.Setenv("MOISTELLO_TRACING_SAMPLE_RATE", "2.0")
	t.Setenv("MOISTELLO_ENVIRONMENT", "production")
	t.Setenv("MOISTELLO_DATABASE_URL", "postgres://localhost:5432/db?sslmode=disable")

	cfg, err := config.Load("")
	require.Error(t, err)
	assert.Nil(t, cfg)

	errMsg := err.Error()
	assert.Contains(t, errMsg, "security.encryption_key")
	assert.Contains(t, errMsg, "server.port")
	assert.Contains(t, errMsg, "security.argon2_time")
	assert.Contains(t, errMsg, "tracing.sample_rate")
	assert.Contains(t, errMsg, "database.url")
}
