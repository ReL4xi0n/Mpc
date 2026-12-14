package localui

import (
	"bufio"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"mpc/internal/activity"

	"github.com/stretchr/testify/require"
)

type fixture struct {
	base   string
	token  string
	log    *activity.Log
	paused *atomic.Int32
	relay  *atomic.Value
	stop   func()
}

func start(t *testing.T, accepted bool) *fixture {
	t.Helper()
	log, err := activity.Open(t.TempDir())
	require.NoError(t, err)
	paused := &atomic.Int32{}
	relay := &atomic.Value{}
	relay.Store("")
	a := Actions{
		State: func() State {
			return State{Status: "connected", Accepted: accepted, MCPURL: "https://r/k/KEY/mcp", APIKey: "KEY", Notice: "Kayıt yenilendi."}
		},
		Accept:    func() error { return nil },
		Pause:     func() { paused.Add(1) },
		Resume:    func() {},
		RotateKey: func() error { return nil },
		SetRelay: func(u string) error {
			if u == "https://bad.example.com" {
				return errors.New("Bu adreste bir Mpc relay bulunamadı.")
			}
			relay.Store(u)
			return nil
		},
	}
	raw, stop, err := Start(log, a)
	require.NoError(t, err)
	t.Cleanup(stop)
	u, err := url.Parse(raw)
	require.NoError(t, err)
	require.Equal(t, "127.0.0.1", u.Hostname())
	tok := u.Query().Get("t")
	require.Regexp(t, `^[0-9a-f]{32}$`, tok)
	return &fixture{base: "http://" + u.Host, token: tok, log: log, paused: paused, relay: relay, stop: stop}
}

func do(t *testing.T, method, url, host string, hdr map[string]string) *http.Response {
	t.Helper()
	req, err := http.NewRequest(method, url, nil)
	require.NoError(t, err)
	if host != "" {
		req.Host = host
	}
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	t.Cleanup(func() { resp.Body.Close() })
	return resp
}

func TestRejectsWrongHost(t *testing.T) {
	f := start(t, true)
	resp := do(t, "GET", f.base+"/?t="+f.token, "evil.com", nil)
	require.Equal(t, 403, resp.StatusCode)
	resp = do(t, "GET", f.base+"/api/state", "evil.com:80", map[string]string{"X-Mpc-Token": f.token})
	require.Equal(t, 403, resp.StatusCode)
}

func TestRejectsMissingToken(t *testing.T) {
	f := start(t, true)
	require.Equal(t, 403, do(t, "GET", f.base+"/api/state", "", nil).StatusCode)
	require.Equal(t, 403, do(t, "GET", f.base+"/", "", nil).StatusCode)
	require.Equal(t, 403, do(t, "GET", f.base+"/?t=wrong", "", nil).StatusCode)
	require.Equal(t, 403, do(t, "POST", f.base+"/api/pause", "", nil).StatusCode)
	// cookie alone must not authorize a POST (CSRF)
	require.Equal(t, 403, do(t, "POST", f.base+"/api/pause", "", map[string]string{"Cookie": "mpc_t=" + f.token}).StatusCode)
	require.EqualValues(t, 0, f.paused.Load())
}

func TestStateWithToken(t *testing.T) {
	f := start(t, true)
	resp := do(t, "GET", f.base+"/api/state", "", map[string]string{"X-Mpc-Token": f.token})
	require.Equal(t, 200, resp.StatusCode)
	var m map[string]any
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&m))
	require.Equal(t, "https://r/k/KEY/mcp", m["MCPURL"])
	require.Equal(t, "Kayıt yenilendi.", m["Notice"])
	// cookie works for GET
	resp = do(t, "GET", f.base+"/api/state", "localhost:"+strings.Split(f.base, ":")[2], map[string]string{"Cookie": "mpc_t=" + f.token})
	require.Equal(t, 200, resp.StatusCode)
}

func TestPageSetsCookieAndHeaders(t *testing.T) {
	f := start(t, false)
	resp := do(t, "GET", f.base+"/?t="+f.token, "", nil)
	require.Equal(t, 200, resp.StatusCode)
	require.Empty(t, resp.Header.Get("Access-Control-Allow-Origin"))
	require.Equal(t, "no-store", resp.Header.Get("Cache-Control"))
	require.Equal(t, "nosniff", resp.Header.Get("X-Content-Type-Options"))
	require.Contains(t, resp.Header.Get("Content-Security-Policy"), "default-src 'self'")
	var c *http.Cookie
	for _, k := range resp.Cookies() {
		if k.Name == "mpc_t" {
			c = k
		}
	}
	require.NotNil(t, c)
	require.True(t, c.HttpOnly)
	require.Equal(t, http.SameSiteStrictMode, c.SameSite)
	require.Equal(t, f.token, c.Value)
	sc := bufio.NewScanner(resp.Body)
	var body strings.Builder
	for sc.Scan() {
		body.WriteString(sc.Text())
	}
	require.Contains(t, body.String(), `data-token="`+f.token+`"`)
	require.Contains(t, body.String(), "Anladım, devam et")
	// M4: the risks are explained at first launch, after the original sentence
	require.Contains(t, body.String(), "silebilir ve komut çalıştırabilir. Adres ve anahtar başkasının eline geçerse o kişi de aynı erişime sahip olur; anahtarı paylaşmayın, gerekirse yenileyin. AI'ın okuduğu bir dosya veya web sayfası onu zararlı bir işleme yönlendirebilir; işlem günlüğünü izleyin ve gerektiğinde duraklatın.</p>")
	// M5: the CSP allows only the nonce'd <style>, so no inline style attributes; one h1
	require.NotContains(t, body.String(), "style=")
	require.Equal(t, 1, strings.Count(body.String(), "<h1"))
	require.Contains(t, body.String(), "es.onopen")
}

func TestPauseCallsAction(t *testing.T) {
	f := start(t, true)
	resp := do(t, "POST", f.base+"/api/pause", "", map[string]string{"X-Mpc-Token": f.token})
	require.Equal(t, 200, resp.StatusCode)
	require.EqualValues(t, 1, f.paused.Load())
	resp = do(t, "GET", f.base+"/api/pause", "", map[string]string{"X-Mpc-Token": f.token})
	require.Equal(t, 405, resp.StatusCode)
}

func TestActivitySSE(t *testing.T) {
	f := start(t, true)
	f.log.Record(activity.Entry{Tool: "read_file", Target: "C:\\a.txt", Via: "mcp", OK: true})
	resp := do(t, "GET", f.base+"/api/activity", "", map[string]string{"X-Mpc-Token": f.token})
	require.Equal(t, 200, resp.StatusCode)
	require.Contains(t, resp.Header.Get("Content-Type"), "text/event-stream")
	lines := make(chan string, 16)
	go func() {
		sc := bufio.NewScanner(resp.Body)
		for sc.Scan() {
			lines <- sc.Text()
		}
		close(lines)
	}()
	want := func(sub string) {
		deadline := time.After(3 * time.Second)
		for {
			select {
			case l := <-lines:
				if strings.HasPrefix(l, "data:") && strings.Contains(l, sub) {
					return
				}
			case <-deadline:
				t.Fatalf("no SSE data line containing %q", sub)
			}
		}
	}
	want("read_file")
	f.log.Record(activity.Entry{Tool: "run_command", Via: "api", OK: true})
	want("run_command")
}

func TestStopClosesServer(t *testing.T) {
	f := start(t, true)
	resp := do(t, "GET", f.base+"/api/activity", "", map[string]string{"X-Mpc-Token": f.token})
	require.Equal(t, 200, resp.StatusCode)
	done := make(chan struct{})
	go func() { f.stop(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("stop blocked on open SSE stream")
	}
}

func postJSON(t *testing.T, url, token, body string) *http.Response {
	t.Helper()
	req, err := http.NewRequest("POST", url, strings.NewReader(body))
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("X-Mpc-Token", token)
	}
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	t.Cleanup(func() { resp.Body.Close() })
	return resp
}

func TestSetRelay(t *testing.T) {
	f := start(t, true)
	resp := postJSON(t, f.base+"/api/relay", f.token, `{"url":"https://relay.example.com"}`)
	require.Equal(t, 200, resp.StatusCode)
	require.Equal(t, "https://relay.example.com", f.relay.Load())

	// the action's (Turkish) error goes back to the page as a 400
	resp = postJSON(t, f.base+"/api/relay", f.token, `{"url":"https://bad.example.com"}`)
	require.Equal(t, 400, resp.StatusCode)
	var e map[string]string
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&e))
	require.Equal(t, "Bu adreste bir Mpc relay bulunamadı.", e["error"])

	require.Equal(t, 400, postJSON(t, f.base+"/api/relay", f.token, `not json`).StatusCode)
	require.Equal(t, 400, postJSON(t, f.base+"/api/relay", f.token, `{"url":"https://x/`+strings.Repeat("a", 9000)+`"}`).StatusCode)
	require.Equal(t, 403, postJSON(t, f.base+"/api/relay", "", `{"url":"https://relay.example.com"}`).StatusCode)
	require.Equal(t, 405, do(t, "GET", f.base+"/api/relay", "", map[string]string{"X-Mpc-Token": f.token}).StatusCode)
}

func TestPageHasRelaySetup(t *testing.T) {
	f := start(t, true)
	resp := do(t, "GET", f.base+"/?t="+f.token, "", nil)
	require.Equal(t, 200, resp.StatusCode)
	sc := bufio.NewScanner(resp.Body)
	var body strings.Builder
	for sc.Scan() {
		body.WriteString(sc.Text())
	}
	require.Contains(t, body.String(), `id="relayform"`)
	require.Contains(t, body.String(), `type="url"`)
	require.Contains(t, body.String(), "kendi relay")
	// where to find the address: deploy output, Cloudflare dashboard, and how to check it
	require.Contains(t, body.String(), `id="relayhelp"`)
	require.Contains(t, body.String(), "npx wrangler deploy")
	require.Contains(t, body.String(), "Workers &amp; Pages")
	require.Contains(t, body.String(), `aria-describedby="relayhelp"`)
}
