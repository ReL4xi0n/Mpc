// Package relayclient talks to the relay's device API: registration and API-key rotation.
package relayclient

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// ErrUnauthorized is returned when the relay rejects the device secret.
var ErrUnauthorized = errors.New("relay: unauthorized (device secret rejected)")

// ErrNotRelay is returned by Probe when the server answers but is not an Mpc relay.
var ErrNotRelay = errors.New("relay: not an Mpc relay")

// relayBanner is what the relay's GET / returns (relay/src/index.ts).
const relayBanner = "Mpc relay"

var (
	reDeviceID = regexp.MustCompile(`^[0-9a-f]{24}$`)
	reSecret   = regexp.MustCompile(`^[0-9a-f]{64}$`)
	reAPIKey   = regexp.MustCompile(`^mpc_[0-9a-f]{24}_[0-9a-f]{64}$`)
)

var httpClient = &http.Client{Timeout: 30 * time.Second}

// Register creates a new device on the relay.
func Register(ctx context.Context, relayURL string) (deviceID, secret, apiKey string, err error) {
	var out struct {
		DeviceID     string `json:"device_id"`
		DeviceSecret string `json:"device_secret"`
		APIKey       string `json:"api_key"`
	}
	if err := call(ctx, base(relayURL)+"/v1/devices", "", http.StatusCreated, &out); err != nil {
		return "", "", "", err
	}
	if !reDeviceID.MatchString(out.DeviceID) || !reSecret.MatchString(out.DeviceSecret) || !reAPIKey.MatchString(out.APIKey) {
		return "", "", "", errors.New("relay: malformed registration response")
	}
	return out.DeviceID, out.DeviceSecret, out.APIKey, nil
}

// RotateKey replaces the device's API key and returns the new one. The old key stops working.
func RotateKey(ctx context.Context, relayURL, deviceID, secret string) (string, error) {
	var out struct {
		APIKey string `json:"api_key"`
	}
	u := base(relayURL) + "/v1/devices/" + url.PathEscape(deviceID) + "/rotate-key"
	if err := call(ctx, u, secret, http.StatusOK, &out); err != nil {
		return "", err
	}
	if !reAPIKey.MatchString(out.APIKey) {
		return "", errors.New("relay: malformed rotate-key response")
	}
	return out.APIKey, nil
}

// Probe checks that relayURL points at an Mpc relay before it is saved: a typo or another
// site gives ErrNotRelay, an unreachable host a network error.
func Probe(ctx context.Context, relayURL string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base(relayURL)+"/", nil)
	if err != nil {
		return fmt.Errorf("relay: %w", err)
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("relay: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<10))
	if err != nil {
		return fmt.Errorf("relay: reading response: %w", err)
	}
	if resp.StatusCode != http.StatusOK || strings.TrimSpace(string(body)) != relayBanner {
		return ErrNotRelay
	}
	return nil
}

func base(relayURL string) string { return strings.TrimRight(relayURL, "/") }

// call POSTs to u (bearer-authenticated when secret is non-empty) and decodes a JSON reply with status want.
func call(ctx context.Context, u, secret string, want int, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, nil)
	if err != nil {
		return fmt.Errorf("relay: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	if secret != "" {
		req.Header.Set("Authorization", "Bearer "+secret)
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("relay: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if err != nil {
		return fmt.Errorf("relay: reading response: %w", err)
	}
	if resp.StatusCode == http.StatusUnauthorized && secret != "" {
		return ErrUnauthorized
	}
	if resp.StatusCode != want {
		var e struct {
			Error   string `json:"error"`
			Message string `json:"message"`
		}
		_ = json.Unmarshal(body, &e)
		msg := fmt.Sprintf("relay: HTTP %d", resp.StatusCode)
		if e.Error != "" {
			msg += ": " + e.Error
		}
		if e.Message != "" {
			msg += " (" + e.Message + ")"
		}
		return errors.New(msg)
	}
	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("relay: malformed response: %w", err)
	}
	return nil
}
