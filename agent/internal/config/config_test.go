package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"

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

		RegisteredRelay: "https://registered.example.com",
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
	require.Contains(t, string(raw), `"registered_relay": "https://registered.example.com"`)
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
	// no built-in relay: every user deploys their own, so nothing configured means ""
	require.Equal(t, "", ResolveRelayURL(Config{}))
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

func TestMoveAside(t *testing.T) {
	dir := t.TempDir()
	orig := filepath.Join(dir, "config.json")
	require.NoError(t, os.WriteFile(orig, []byte("{nope"), 0o600))
	now := time.Date(2026, 12, 11, 9, 5, 7, 0, time.Local)
	bad, err := MoveAside(dir, now)
	require.NoError(t, err)
	require.Equal(t, filepath.Join(dir, "config.json.bad-20261211-090507"), bad)
	got, err := os.ReadFile(bad)
	require.NoError(t, err)
	require.Equal(t, "{nope", string(got))
	_, err = os.Stat(orig)
	require.True(t, os.IsNotExist(err))
	// afterwards the directory loads as a fresh install
	_, ok, err := Load(dir)
	require.NoError(t, err)
	require.False(t, ok)
}

func TestCheckRelayURL(t *testing.T) {
	for _, u := range []string{
		"https://relay.example.com", "https://x.workers.dev/", "wss://relay.example.com",
		"http://127.0.0.1:8787", "http://localhost:8787", "http://[::1]:8787", "HTTP://LOCALHOST",
		"ws://127.0.0.1:8787",
	} {
		require.NoError(t, CheckRelayURL(u), u)
	}
	for _, u := range []string{
		"http://relay.example.com", "http://192.168.1.5:8787", "ws://relay.example.com",
		"http://127.0.0.1.evil.com", "http://localhost.evil.com",
	} {
		require.ErrorContains(t, CheckRelayURL(u), "Relay adresi https olmalı", u)
	}
	for _, u := range []string{"ftp://x", "https://", "::nope", ""} {
		require.Error(t, CheckRelayURL(u), u)
	}
}
