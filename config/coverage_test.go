package config

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestStellarConfigMarshalJSON(t *testing.T) {
	value := StellarConfig{
		Network:          "testnet",
		HorizonURL:       "https://horizon-testnet.stellar.org",
		WalletMinBalance: 10.5,
		MasterSecretKey:  "do-not-log-this",
	}

	raw, err := json.Marshal(value)
	require.NoError(t, err)
	var decoded map[string]any
	require.NoError(t, json.Unmarshal(raw, &decoded))
	require.Equal(t, "testnet", decoded["Network"])
	require.Equal(t, "do-not-log-this", decoded["MasterSecretKey"])
}

func TestDurationConfigValues(t *testing.T) {
	value := ServerConfig{ReadTimeout: 10 * time.Second, WriteTimeout: 30 * time.Second}
	require.Equal(t, 10*time.Second, value.ReadTimeout)
	require.Equal(t, 30*time.Second, value.WriteTimeout)
}
