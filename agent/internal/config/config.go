// Package config persists device credentials; secrets are DPAPI-protected on disk.
package config

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

const defaultRelayURL = "http://127.0.0.1:8787"

// Config holds in-memory (plaintext) settings and credentials.
type Config struct {
	RelayURL     string
	DeviceID     string
	DeviceSecret string
	APIKey       string
	Accepted     bool
}

type fileConfig struct {
	RelayURL        string `json:"relay_url"`
	DeviceID        string `json:"device_id"`
	DeviceSecretEnc string `json:"device_secret_enc"`
	APIKeyEnc       string `json:"api_key_enc"`
	Accepted        bool   `json:"accepted"`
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

// ResolveRelayURL: env MPC_RELAY_URL > c.RelayURL > default.
func ResolveRelayURL(c Config) string {
	if v := os.Getenv("MPC_RELAY_URL"); v != "" {
		return v
	}
	if c.RelayURL != "" {
		return c.RelayURL
	}
	return defaultRelayURL
}
