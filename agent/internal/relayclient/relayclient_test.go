package relayclient

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

const (
	devID  = "0123456789abcdef01234567"
	secret = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	key1   = "mpc_0123456789abcdef01234567_1111111111111111111111111111111111111111111111111111111111111111"
	key2   = "mpc_0123456789abcdef01234567_2222222222222222222222222222222222222222222222222222222222222222"
)

func fakeRelay(t *testing.T) *httptest.Server {
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/devices", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.WriteHeader(404)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(201)
		_ = json.NewEncoder(w).Encode(map[string]string{"device_id": devID, "device_secret": secret, "api_key": key1})
	})
	mux.HandleFunc("/v1/devices/"+devID+"/rotate-key", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method != http.MethodPost || r.Header.Get("Authorization") != "Bearer "+secret {
			w.WriteHeader(401)
			_, _ = w.Write([]byte(`{"error":"unauthorized"}`))
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"api_key": key2})
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func TestRegisterAndRotate(t *testing.T) {
	srv := fakeRelay(t)
	ctx := context.Background()

	id, sec, key, err := Register(ctx, srv.URL+"/")
	require.NoError(t, err)
	require.Equal(t, devID, id)
	require.Equal(t, secret, sec)
	require.Equal(t, key1, key)

	nk, err := RotateKey(ctx, srv.URL, id, sec)
	require.NoError(t, err)
	require.Equal(t, key2, nk)

	_, err = RotateKey(ctx, srv.URL, id, strings.Repeat("b", 64))
	require.ErrorIs(t, err, ErrUnauthorized)
}

func TestRegisterErrors(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/devices", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(429)
		_, _ = w.Write([]byte(`{"error":"rate_limited","message":"Too many registrations; try again later."}`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	_, _, _, err := Register(context.Background(), srv.URL)
	require.Error(t, err)
	require.Contains(t, err.Error(), "429")
	require.Contains(t, err.Error(), "rate_limited")

	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(201)
		_, _ = w.Write([]byte(`{"device_id":"../evil","device_secret":"x","api_key":"y"}`))
	}))
	defer bad.Close()
	_, _, _, err = Register(context.Background(), bad.URL)
	require.Error(t, err)
}

func TestProbe(t *testing.T) {
	ok := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/" {
			w.WriteHeader(404)
			return
		}
		_, _ = w.Write([]byte("Mpc relay"))
	}))
	defer ok.Close()
	require.NoError(t, Probe(context.Background(), ok.URL+"/"))

	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("<html>some other site</html>"))
	}))
	defer other.Close()
	require.ErrorIs(t, Probe(context.Background(), other.URL), ErrNotRelay)

	missing := httptest.NewServer(http.NotFoundHandler())
	defer missing.Close()
	require.ErrorIs(t, Probe(context.Background(), missing.URL), ErrNotRelay)

	missing.Close()
	err := Probe(context.Background(), missing.URL)
	require.Error(t, err)
	require.NotErrorIs(t, err, ErrNotRelay) // unreachable is a different problem than "not a relay"
}
