package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"

	"mpc/internal/config"
	"mpc/internal/registry"
)

func TestNeedsReregister(t *testing.T) {
	const relay = "https://relay.example.com"
	// not registered yet: the normal first registration, not a re-registration
	require.False(t, needsReregister(config.Config{}, relay))
	// registered on this relay (a trailing slash is the same relay)
	require.False(t, needsReregister(config.Config{DeviceID: "d", RegisteredRelay: relay}, relay))
	require.False(t, needsReregister(config.Config{DeviceID: "d", RegisteredRelay: relay + "/"}, relay))
	// registered elsewhere, or where unknown (config from before registered_relay existed)
	require.True(t, needsReregister(config.Config{DeviceID: "d", RegisteredRelay: "http://127.0.0.1:8787"}, relay))
	require.True(t, needsReregister(config.Config{DeviceID: "d"}, relay))
}

func TestSetRelay(t *testing.T) {
	relay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("Mpc relay"))
	}))
	defer relay.Close()
	other := httptest.NewServer(http.NotFoundHandler())
	defer other.Close()

	a := &app{
		dir: t.TempDir(), reg: registry.New(nil), ctx: context.Background(),
		changed: make(chan struct{}, 1), relaySet: make(chan struct{}), needsRelay: true,
	}
	require.Equal(t, "setup", a.status())
	require.True(t, a.uiState().NeedsRelay)

	require.ErrorContains(t, a.setRelay("http://relay.example.com"), "https olmalı")
	require.ErrorContains(t, a.setRelay(other.URL), "Mpc relay bulunamadı")
	require.ErrorContains(t, a.setRelay("   "), "Relay adresi")

	require.NoError(t, a.setRelay("  "+relay.URL+"/  "))
	select {
	case <-a.relaySet:
	default:
		t.Fatal("relaySet not closed")
	}
	cfg, _, err := config.Load(a.dir)
	require.NoError(t, err)
	require.Equal(t, relay.URL, cfg.RelayURL) // saved trimmed, so needsReregister compares like with like
	st := a.uiState()
	require.False(t, st.NeedsRelay)
	require.Equal(t, relay.URL, st.RelayURL)
	require.NotEqual(t, "setup", a.status())

	// once set it is not changed from the page (the tunnel is already using it)
	require.ErrorContains(t, a.setRelay(relay.URL), "zaten")
}
