package config

import (
	"encoding/hex"
	"os"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestCollectRequiredString(t *testing.T) {
	var errs []string
	require.Equal(t, "value", collectRequiredString(&errs, "field", "  value  ", "hint"))
	require.Empty(t, errs)

	require.Empty(t, collectRequiredString(&errs, "missing", "  ", "set MISSING"))
	require.Len(t, errs, 1)
	require.Contains(t, errs[0], "missing is required")
}

func TestValidateHexKeyFormat(t *testing.T) {
	valid := hex.EncodeToString([]byte("12345678901234567890123456789012"))
	require.NoError(t, validateHexKeyFormat("key", valid))
	require.NoError(t, validateHexKeyFormat("key", ""))
	require.Error(t, validateHexKeyFormat("key", "not-hex"))
}

func TestCheckMainnetIssues(t *testing.T) {
	base := Config{Stellar: StellarConfig{
		Network:           "mainnet",
		HorizonURL:        "https://horizon-testnet.stellar.org",
		SorobanRPCURL:     "https://soroban-testnet.stellar.org",
		NetworkPassphrase: "Test SDF Network ; September 2015",
		USDCIssuer:        "GAX23V3WWDPPR5WRER3KTEUTDLSCGZYMSJY5FDRRKKCIQ4JADF5T27RC",
	}}
	issues := checkMainnetIssues(&base)
	require.Len(t, issues, 5)

	base.Stellar.HorizonURL = "https://horizon.stellar.org"
	base.Stellar.SorobanRPCURL = "https://soroban.stellar.org"
	base.Stellar.NetworkPassphrase = "Public Global Stellar Network ; September 2015"
	base.Stellar.USDCIssuer = "GISSUER"
	require.Empty(t, checkMainnetIssues(&base))
}

func TestHotReloaderWatchWithoutConfigFile(t *testing.T) {
	dir := t.TempDir()
	original, err := os.Getwd()
	require.NoError(t, err)
	require.NoError(t, os.Chdir(dir))
	t.Cleanup(func() { _ = os.Chdir(original) })

	reloader := NewHotReloader(&Config{Logging: LoggingConfig{Level: "info"}})
	require.NoError(t, reloader.Watch(func(HotConfig) { t.Fatal("unexpected config change") }, func(error) { t.Fatal("unexpected config error") }))
}
