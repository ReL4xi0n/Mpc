// Package config persists device credentials; secrets are DPAPI-protected on disk.
package config

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)


// Config holds in-memory (plaintext) settings and credentials.
type Config struct {
	RelayURL     string
	DeviceID     string
	DeviceSecret string
	APIKey       string
	Accepted     bool

	// RegisteredRelay is the relay URL the device was registered on. RelayURL is only the
	// user's override in the URL precedence; this records where DeviceID actually exists.
	RegisteredRelay string
}

type fileConfig struct {
	RelayURL        string `json:"relay_url"`
	DeviceID        string `json:"device_id"`
	DeviceSecretEnc string `json:"device_secret_enc"`
	APIKeyEnc       string `json:"api_key_enc"`
	Accepted        bool   `json:"accepted"`
	RegisteredRelay string `json:"registered_relay,omitempty"`
}

// Dir returns %APPDATA%\Mpc.
func Dir() (string, error) {
	base := os.Getenv("APPDATA")
	if base == "" {
		return "", errors.New("APPDATA is not set")
	}
	return filepath.Join(base, "Mpc"), nil
}

func encrypt(s string) (string, error) {
	if s == "" {
		return "", nil
	}
	b, err := protect([]byte(s))
	if err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(b), nil
}

func decrypt(s string) (string, error) {
	if s == "" {
		return "", nil
	}
	raw, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		return "", err
	}
	b, err := unprotect(raw)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// Load reads config.json from dir. A missing file yields (Config{}, false, nil).
func Load(dir string) (Config, bool, error) {
	data, err := os.ReadFile(filepath.Join(dir, "config.json"))
	if errors.Is(err, fs.ErrNotExist) {
		return Config{}, false, nil
	}
	if err != nil {
		return Config{}, false, err
	}
	var fc fileConfig
	if err := json.Unmarshal(data, &fc); err != nil {
		return Config{}, false, fmt.Errorf("config: corrupt config.json: %w", err)
	}
	secret, err := decrypt(fc.DeviceSecretEnc)
	if err != nil {
		return Config{}, false, fmt.Errorf("config: device secret: %w", err)
	}
	key, err := decrypt(fc.APIKeyEnc)
	if err != nil {
		return Config{}, false, fmt.Errorf("config: api key: %w", err)
	}
	return Config{
		RelayURL:     fc.RelayURL,
		DeviceID:     fc.DeviceID,
		DeviceSecret: secret,
		APIKey:       key,
		Accepted:     fc.Accepted,

		RegisteredRelay: fc.RegisteredRelay,
	}, true, nil
}

// Save atomically writes config.json into dir (created if missing).
func Save(dir string, c Config) error {
	secretEnc, err := encrypt(c.DeviceSecret)
	if err != nil {
		return err
	}
	keyEnc, err := encrypt(c.APIKey)
	if err != nil {
		return err
	}
	data, err := json.MarshalIndent(fileConfig{
		RelayURL:        c.RelayURL,
		DeviceID:        c.DeviceID,
		DeviceSecretEnc: secretEnc,
		APIKeyEnc:       keyEnc,
		Accepted:        c.Accepted,
		RegisteredRelay: c.RegisteredRelay,
	}, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "config-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := func() { _ = os.Remove(tmpName) }
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		cleanup()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return err
	}
	// os.Rename uses MoveFileEx with REPLACE_EXISTING on Windows.
	if err := os.Rename(tmpName, filepath.Join(dir, "config.json")); err != nil {
		cleanup()
		return err
	}
	return nil
}

// ResolveRelayURL: env MPC_RELAY_URL > c.RelayURL > "". There is no built-in relay: every
// user deploys their own, so "" means the user still has to enter one on the control page.
func ResolveRelayURL(c Config) string {
	if v := os.Getenv("MPC_RELAY_URL"); v != "" {
		return v
	}
	return c.RelayURL
}

// MoveAside renames dir\config.json to config.json.bad-<YYYYMMDD-HHMMSS> (local time of now)
// so that an unreadable config can be replaced by a fresh one. It returns the new path.
func MoveAside(dir string, now time.Time) (string, error) {
	bad := filepath.Join(dir, "config.json.bad-"+now.Format("20060102-150405"))
	if err := os.Rename(filepath.Join(dir, "config.json"), bad); err != nil {
		return "", err
	}
	return bad, nil
}

// CheckRelayURL accepts https/wss relay URLs, and http/ws only for a loopback host
// (127.0.0.1, ::1, localhost): the device secret must never travel in clear text.
// Its errors are Turkish because they are shown to the user.
func CheckRelayURL(raw string) error {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return fmt.Errorf("Relay adresi geçersiz: %q", raw)
	}
	switch strings.ToLower(u.Scheme) {
	case "https", "wss":
		return nil
	case "http", "ws":
		switch strings.ToLower(u.Hostname()) {
		case "127.0.0.1", "::1", "localhost":
			return nil
		}
		return fmt.Errorf("Relay adresi https olmalı: %s", raw)
	default:
		return fmt.Errorf("Relay adresi geçersiz: %q", raw)
	}
}
