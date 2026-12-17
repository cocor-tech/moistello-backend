package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestStellarConfigMarshalJSON(t *testing.T) {
	data, err := (StellarConfig{
		Network:         "testnet",
		HorizonURL:      "https://horizon-testnet.stellar.org",
		MasterSecretKey: "secret-is-serialized-by-the-config-contract",
	}).MarshalJSON()

	require.NoError(t, err)
	var decoded map[string]any
	require.NoError(t, json.Unmarshal(data, &decoded))
	require.Equal(t, "testnet", decoded["Network"])
	require.Equal(t, "https://horizon-testnet.stellar.org", decoded["HorizonURL"])
}

func TestLoadEnvFileParsesSupportedLinesAndPreservesExistingValues(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".env")
	t.Setenv("MOISTELLO_TEST_EXISTING", "original")
	t.Cleanup(func() { _ = os.Unsetenv("MOISTELLO_TEST_NEW") })
	require.NoError(t, os.WriteFile(path, []byte("# comment\nexport MOISTELLO_TEST_NEW=\"new value\"\nMOISTELLO_TEST_EXISTING=replaced\nINVALID_LINE\n"), 0600))

	require.NoError(t, loadEnvFile(path))
	require.Equal(t, "new value", os.Getenv("MOISTELLO_TEST_NEW"))
	require.Equal(t, "original", os.Getenv("MOISTELLO_TEST_EXISTING"))
}

func TestLoadEnvFileRejectsTraversalAndIgnoresMissingFiles(t *testing.T) {
	require.NoError(t, loadEnvFile(filepath.Join(t.TempDir(), "missing.env")))
	require.ErrorContains(t, loadEnvFile(filepath.Join("config", "..", "outside.env")), "invalid path traversal")
}

func TestLoadDotEnvLoadsAllSupportedLocations(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(dir, "config"), 0700))
	original, err := os.Getwd()
	require.NoError(t, err)
	require.NoError(t, os.Chdir(dir))
	t.Cleanup(func() { _ = os.Chdir(original) })

	for _, key := range []string{"MOISTELLO_TEST_ROOT", "MOISTELLO_TEST_LOCAL", "MOISTELLO_TEST_CONFIG"} {
		require.NoError(t, os.Unsetenv(key))
		t.Cleanup(func() { _ = os.Unsetenv(key) })
	}
	require.NoError(t, os.WriteFile(filepath.Join(dir, ".env"), []byte("MOISTELLO_TEST_ROOT=root\n"), 0600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, ".env.local"), []byte("MOISTELLO_TEST_LOCAL=local\n"), 0600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "config", ".env"), []byte("MOISTELLO_TEST_CONFIG=config\n"), 0600))

	loadDotEnv()
	require.Equal(t, "root", os.Getenv("MOISTELLO_TEST_ROOT"))
	require.Equal(t, "local", os.Getenv("MOISTELLO_TEST_LOCAL"))
	require.Equal(t, "config", os.Getenv("MOISTELLO_TEST_CONFIG"))
}
