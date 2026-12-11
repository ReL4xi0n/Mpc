package main

import (
	"testing"

	"github.com/stretchr/testify/require"

	"mpc/internal/config"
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
