package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
	"golang.org/x/sys/windows/registry"
)

func sample() Config {
	return Config{
		RelayURL:     "https://relay.example.com",
		DeviceID:     "0123456789abcdef01234567",
		DeviceSecret: "s3cr3t-device-secret-value-xyz",
		APIKey:       "mpc_0123456789abcdef01234567_api-key-marker-abc",
		Accepted:     true,
	}
}

func TestSaveLoadRoundTrip(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "sub")
	_, ok, err := Load(dir)
	require.NoError(t, err)
	require.False(t, ok)

	require.NoError(t, Save(dir, sample()))
	got, ok, err := Load(dir)
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, sample(), got)
}

func TestSecretsNotPlaintextOnDisk(t *testing.T) {
	dir := t.TempDir()
	c := sample()
	require.NoError(t, Save(dir, c))
	raw, err := os.ReadFile(filepath.Join(dir, "config.json"))
	require.NoError(t, err)
	require.NotContains(t, string(raw), c.DeviceSecret)
	require.NotContains(t, string(raw), c.APIKey)
	require.Contains(t, string(raw), "device_secret_enc")
	require.Contains(t, string(raw), "api_key_enc")
	require.Contains(t, string(raw), "relay_url")
}

func TestLoadCorrupt(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "config.json"), []byte("{nope"), 0o600))
	_, _, err := Load(dir)
	require.Error(t, err)

	require.NoError(t, os.WriteFile(filepath.Join(dir, "config.json"), []byte(`{"device_secret_enc":"AAAA"}`), 0o600))
	_, _, err = Load(dir)
	require.Error(t, err)
}

func TestResolveRelayURLPrecedence(t *testing.T) {
	t.Setenv("MPC_RELAY_URL", "")
	require.Equal(t, "http://127.0.0.1:8787", ResolveRelayURL(Config{}))
	require.Equal(t, "https://cfg", ResolveRelayURL(Config{RelayURL: "https://cfg"}))
	t.Setenv("MPC_RELAY_URL", "https://env")
	require.Equal(t, "https://env", ResolveRelayURL(Config{RelayURL: "https://cfg"}))
}

func TestAutostartToggle(t *testing.T) {
	old := autostartValueName
	autostartValueName = "MpcTest"
	t.Cleanup(func() {
		autostartValueName = old
		k, err := registry.OpenKey(registry.CURRENT_USER, runKeyPath, registry.SET_VALUE)
		if err == nil {
			_ = k.DeleteValue("MpcTest")
			k.Close()
		}
	})

	exe := `C:\Program Files\Mpc\mpc.exe`
	require.NoError(t, SetAutostart(true, exe))
	on, err := Autostart()
	require.NoError(t, err)
	require.True(t, on)

	k, err := registry.OpenKey(registry.CURRENT_USER, runKeyPath, registry.QUERY_VALUE)
	require.NoError(t, err)
	v, _, err := k.GetStringValue("MpcTest")
	k.Close()
	require.NoError(t, err)
	require.Equal(t, `"`+exe+`"`, v)

	require.NoError(t, SetAutostart(false, exe))
	on, err = Autostart()
	require.NoError(t, err)
	require.False(t, on)
	// disabling twice is fine
	require.NoError(t, SetAutostart(false, exe))
}
