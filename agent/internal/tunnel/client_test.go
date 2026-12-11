package tunnel

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"mpc/internal/apihandler"
	"mpc/internal/registry"

	"github.com/coder/websocket"
	"github.com/stretchr/testify/require"
)

// ---- fake relay ----------------------------------------------------------

type fakeRelay struct {
	t     *testing.T
	srv   *httptest.Server
	conns chan *websocket.Conn
	dials atomic.Int32
}

func newFakeRelay(t *testing.T) *fakeRelay {
	f := &fakeRelay{t: t, conns: make(chan *websocket.Conn, 16)}
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/devices/dev1/connect", func(w http.ResponseWriter, r *http.Request) {
		f.dials.Add(1)
		if r.Header.Get("Authorization") != "Bearer sec1" {
			http.Error(w, `{"error":"unauthorized"}`, http.StatusUnauthorized)
			return
		}
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		c.SetReadLimit(1 << 20)
		f.conns <- c
	})
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeRelay) next(t *testing.T) *websocket.Conn {
	select {
	case c := <-f.conns:
		t.Cleanup(func() { c.CloseNow() })
		return c
	case <-time.After(3 * time.Second):
		t.Fatal("client did not connect")
		return nil
	}
}

type testFrame struct {
	T       string              `json:"t"`
	ID      string              `json:"id"`
	Status  int                 `json:"status,omitempty"`
	Headers map[string][]string `json:"headers,omitempty"`
	Data    string              `json:"data,omitempty"`
	Message string              `json:"message,omitempty"`
}

func send(t *testing.T, c *websocket.Conn, v any) {
	b, err := json.Marshal(v)
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	require.NoError(t, c.Write(ctx, websocket.MessageText, b))
}

func sendReq(t *testing.T, c *websocket.Conn, id, method, path string, headers map[string]string, body []byte) {
	send(t, c, map[string]any{"t": "req", "id": id, "method": method, "path": path, "headers": headers})
	for i := 0; i < len(body); i += 262144 {
		end := min(i+262144, len(body))
		send(t, c, map[string]any{"t": "body", "id": id, "data": base64.StdEncoding.EncodeToString(body[i:end])})
	}
	send(t, c, map[string]any{"t": "end", "id": id})
}

// readFrame returns the next JSON frame, skipping keepalive pings.
func readFrame(t *testing.T, c *websocket.Conn) testFrame {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for {
		typ, b, err := c.Read(ctx)
		require.NoError(t, err)
		require.Equal(t, websocket.MessageText, typ)
		if string(b) == "ping" {
			continue
		}
		var f testFrame
		require.NoError(t, json.Unmarshal(b, &f), string(b))
		return f
	}
}

type response struct {
	status  int
	headers http.Header
	body    []byte
	datas   int
	maxData int
}

// collect reads head, data... and done for id.
func collect(t *testing.T, c *websocket.Conn, id string) response {
	head := readFrame(t, c)
	require.Equal(t, "head", head.T, "first frame must be head: %+v", head)
	require.Equal(t, id, head.ID)
	r := response{status: head.Status, headers: http.Header(head.Headers)}
	for {
		f := readFrame(t, c)
		require.Equal(t, id, f.ID)
		switch f.T {
		case "data":
			b, err := base64.StdEncoding.DecodeString(f.Data)
			require.NoError(t, err)
			require.NotEmpty(t, b)
			r.body = append(r.body, b...)
			r.datas++
			r.maxData = max(r.maxData, len(b))
		case "done":
			return r
		default:
			t.Fatalf("unexpected frame %+v", f)
		}
	}
}

func startClient(t *testing.T, f *fakeRelay, h http.Handler) (*Client, chan error) {
	c := NewClient(f.srv.URL, "dev1", "sec1", h)
	c.minBackoff = 10 * time.Millisecond
	c.maxBackoff = 50 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- c.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Error("Run did not return after cancel")
		}
	})
	return c, done
}

// ---- tests ---------------------------------------------------------------

func TestRoundTripStreaming(t *testing.T) {
	f := newFakeRelay(t)
	var gotQuery, gotCT atomic.Value
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/echo" {
			http.NotFound(w, r)
			return
		}
		gotQuery.Store(r.URL.RawQuery)
		gotCT.Store(r.Header.Get("Content-Type"))
		body, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("X-Echo", "1")
		_, _ = w.Write(body)
		w.(http.Flusher).Flush()
		_, _ = w.Write([]byte("!"))
		w.(http.Flusher).Flush()
	})
	startClient(t, f, h)
	conn := f.next(t)

	body := make([]byte, 300*1024)
	_, _ = rand.Read(body)
	sendReq(t, conn, "r1", "POST", "/echo?x=1", map[string]string{"content-type": "application/x-test"}, body)

	r := collect(t, conn, "r1")
	require.Equal(t, 200, r.status)
	require.Equal(t, "1", r.headers.Get("X-Echo"))
	require.GreaterOrEqual(t, r.datas, 2)
	require.LessOrEqual(t, r.maxData, 262144)
	require.True(t, bytes.Equal(append(body, '!'), r.body), "echoed bytes differ")
	require.Equal(t, "x=1", gotQuery.Load())
	require.Equal(t, "application/x-test", gotCT.Load())
}

// Flush must put buffered bytes on the wire immediately (SSE events), not at handler exit.
func TestFlushSendsPromptly(t *testing.T) {
	f := newFakeRelay(t)
	release := make(chan struct{})
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "event: a\n\n")
		w.(http.Flusher).Flush()
		<-release
		_, _ = io.WriteString(w, "event: b\n\n")
	})
	startClient(t, f, h)
	conn := f.next(t)
	sendReq(t, conn, "s1", "GET", "/sse", nil, nil)

	head := readFrame(t, conn)
	require.Equal(t, "head", head.T)
	require.Equal(t, 200, head.Status)
	require.Equal(t, "text/event-stream", http.Header(head.Headers).Get("Content-Type"))
	d := readFrame(t, conn) // arrives while the handler is still blocked
	require.Equal(t, "data", d.T)
	b, _ := base64.StdEncoding.DecodeString(d.Data)
	require.Equal(t, "event: a\n\n", string(b))
	close(release)
	d = readFrame(t, conn)
	require.Equal(t, "data", d.T)
	b, _ = base64.StdEncoding.DecodeString(d.Data)
	require.Equal(t, "event: b\n\n", string(b))
	require.Equal(t, "done", readFrame(t, conn).T)
}

func TestCancelStopsHandler(t *testing.T) {
	f := newFakeRelay(t)
	started := make(chan struct{})
	returned := make(chan struct{})
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-r.Context().Done()
		close(returned)
	})
	startClient(t, f, h)
	conn := f.next(t)
	sendReq(t, conn, "c1", "GET", "/block", nil, nil)
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("handler not started")
	}
	send(t, conn, map[string]any{"t": "cancel", "id": "c1"})
	select {
	case <-returned:
	case <-time.After(time.Second):
		t.Fatal("handler did not return after cancel")
	}
}

func TestReconnectsAfterDrop(t *testing.T) {
	f := newFakeRelay(t)
	c, _ := startClient(t, f, http.NotFoundHandler())
	var mu sync.Mutex
	var seen []Status
	c.OnStatus(func(s Status) {
		mu.Lock()
		seen = append(seen, s)
		mu.Unlock()
	})
	conn := f.next(t)
	require.Eventually(t, func() bool { return c.Status() == StatusConnected }, 3*time.Second, 10*time.Millisecond)

	require.NoError(t, conn.Close(websocket.StatusGoingAway, "bye"))
	f.next(t)
	require.Eventually(t, func() bool { return c.Status() == StatusConnected }, 3*time.Second, 10*time.Millisecond)
	require.Equal(t, int32(2), f.dials.Load())

	mu.Lock()
	defer mu.Unlock()
	require.Contains(t, seen, StatusOffline)
	require.Contains(t, seen, StatusConnecting)
	require.Equal(t, StatusConnected, seen[len(seen)-1])
}

func TestReplacedStopsReconnecting(t *testing.T) {
	f := newFakeRelay(t)
	c, done := startClient(t, f, http.NotFoundHandler())
	conn := f.next(t)
	require.Eventually(t, func() bool { return c.Status() == StatusConnected }, 3*time.Second, 10*time.Millisecond)

	go func() { _ = conn.Close(4000, "replaced") }()
	select {
	case err := <-done:
		require.ErrorIs(t, err, ErrReplaced)
		done <- err // let the cleanup see Run as finished
	case <-time.After(3 * time.Second):
		t.Fatal("Run did not stop after replacement")
	}
	require.Equal(t, StatusReplaced, c.Status())
	require.Never(t, func() bool { return f.dials.Load() > 1 }, 3*time.Second, 50*time.Millisecond)
}

func TestPanicBeforeHeadSendsError(t *testing.T) {
	f := newFakeRelay(t)
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/boom" {
			panic("kaboom")
		}
		_, _ = io.WriteString(w, "ok")
	})
	startClient(t, f, h)
	conn := f.next(t)

	sendReq(t, conn, "p1", "GET", "/boom", nil, nil)
	fr := readFrame(t, conn)
	require.Equal(t, "error", fr.T)
	require.Equal(t, "p1", fr.ID)
	require.NotContains(t, fr.Message, "kaboom")

	// the client survives and serves the next request
	sendReq(t, conn, "p2", "GET", "/fine", nil, nil)
	r := collect(t, conn, "p2")
	require.Equal(t, 200, r.status)
	require.Equal(t, "ok", string(r.body))
}

func TestPanicAfterHeadAborts(t *testing.T) {
	f := newFakeRelay(t)
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "partial")
		w.(http.Flusher).Flush()
		panic("late")
	})
	startClient(t, f, h)
	conn := f.next(t)
	sendReq(t, conn, "p1", "GET", "/", nil, nil)
	require.Equal(t, "head", readFrame(t, conn).T)
	require.Equal(t, "data", readFrame(t, conn).T)
	fr := readFrame(t, conn)
	require.Equal(t, "error", fr.T)
	require.Equal(t, "p1", fr.ID)
}

func TestImplicitHeadAndUnknownFrames(t *testing.T) {
	f := newFakeRelay(t)
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {})
	startClient(t, f, h)
	conn := f.next(t)

	// garbage and frames for unknown ids are ignored
	require.NoError(t, conn.Write(context.Background(), websocket.MessageText, []byte("pong")))
	require.NoError(t, conn.Write(context.Background(), websocket.MessageText, []byte("{not json")))
	send(t, conn, map[string]any{"t": "body", "id": "nope", "data": "AAAA"})
	send(t, conn, map[string]any{"t": "end", "id": "nope"})
	send(t, conn, map[string]any{"t": "cancel", "id": "nope"})

	sendReq(t, conn, "e1", "GET", "/empty", nil, nil)
	r := collect(t, conn, "e1")
	require.Equal(t, 200, r.status)
	require.Empty(t, r.body)
}

func TestBadRequestPathSendsError(t *testing.T) {
	f := newFakeRelay(t)
	startClient(t, f, http.NotFoundHandler())
	conn := f.next(t)
	send(t, conn, map[string]any{"t": "req", "id": "b1", "method": "GET", "path": "no-slash", "headers": map[string]string{}})
	fr := readFrame(t, conn)
	require.Equal(t, "error", fr.T)
	require.Equal(t, "b1", fr.ID)
}

func TestDisconnectCancelsInflight(t *testing.T) {
	f := newFakeRelay(t)
	started := make(chan struct{})
	returned := make(chan struct{})
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-r.Context().Done()
		close(returned)
	})
	startClient(t, f, h)
	conn := f.next(t)
	sendReq(t, conn, "d1", "GET", "/block", nil, nil)
	<-started
	conn.CloseNow()
	select {
	case <-returned:
	case <-time.After(3 * time.Second):
		t.Fatal("in-flight request not cancelled on disconnect")
	}
}

func TestRetryDelay(t *testing.T) {
	c := NewClient("http://x", "d", "s", http.NotFoundHandler())
	require.Equal(t, time.Second, c.minBackoff)
	require.Equal(t, 60*time.Second, c.maxBackoff)
	require.Equal(t, 30*time.Second, c.stableAfter)
	require.Equal(t, 30*time.Second, c.pingInterval)

	var waits []time.Duration
	d := c.minBackoff
	for i := 0; i < 8; i++ {
		var w time.Duration
		w, d = c.retryDelay(d, 0)
		waits = append(waits, w)
	}
	s := time.Second
	require.Equal(t, []time.Duration{s, 2 * s, 4 * s, 8 * s, 16 * s, 32 * s, 60 * s, 60 * s}, waits)

	// a connection that lasted 30 s resets the backoff
	w, d := c.retryDelay(d, 30*time.Second)
	require.Equal(t, s, w)
	require.Equal(t, 2*s, d)
	// a short-lived one does not
	w, _ = c.retryDelay(60*s, 29*time.Second)
	require.Equal(t, 60*s, w)
}

func TestWebSocketURL(t *testing.T) {
	u, err := connectURL("http://127.0.0.1:8787/", "abc")
	require.NoError(t, err)
	require.Equal(t, "ws://127.0.0.1:8787/v1/devices/abc/connect", u)
	u, err = connectURL("https://relay.example", "abc")
	require.NoError(t, err)
	require.Equal(t, "wss://relay.example/v1/devices/abc/connect", u)
	_, err = connectURL("ftp://x", "abc")
	require.Error(t, err)
}

func TestTunnelServesMCPInitialize(t *testing.T) {
	f := newFakeRelay(t)
	reg := registry.New(nil)
	for _, s := range registry.Builtin() {
		reg.Add(s)
	}
	startClient(t, f, apihandler.New(reg, func() string { return "https://relay.example/d/dev1" }))
	conn := f.next(t)

	init := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"t","version":"0"}}}`
	sendReq(t, conn, "m1", "POST", "/mcp", map[string]string{
		"content-type": "application/json",
		"accept":       "application/json, text/event-stream",
		"origin":       "https://claude.ai",
	}, []byte(init))
	r := collect(t, conn, "m1")
	require.Equal(t, 200, r.status, string(r.body))
	require.NotEmpty(t, r.headers.Get("Mcp-Session-Id"))
	require.True(t, strings.Contains(string(r.body), `"serverInfo"`), string(r.body))
	require.Contains(t, string(r.body), `"name":"mpc"`)
}

// M3: an out-of-range status (for example WriteHeader(0)) becomes a 500 head, never a head without status.
func TestInvalidStatusBecomes500(t *testing.T) {
	f := newFakeRelay(t)
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/zero":
			w.WriteHeader(0)
		case "/big":
			w.WriteHeader(600)
			_, _ = io.WriteString(w, "x")
		}
	})
	startClient(t, f, h)
	conn := f.next(t)
	sendReq(t, conn, "z1", "GET", "/zero", nil, nil)
	r := collect(t, conn, "z1")
	require.Equal(t, 500, r.status)
	sendReq(t, conn, "z2", "GET", "/big", nil, nil)
	r = collect(t, conn, "z2")
	require.Equal(t, 500, r.status)
	require.Equal(t, "x", string(r.body))
}

// I4b: a 401 on connect (device unknown to the relay) stops Run with ErrUnauthorized, without redialling.
func TestUnauthorizedStopsRun(t *testing.T) {
	f := newFakeRelay(t)
	c := NewClient(f.srv.URL, "dev1", "wrong", http.NotFoundHandler())
	c.minBackoff = 10 * time.Millisecond
	c.maxBackoff = 50 * time.Millisecond
	done := make(chan error, 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { done <- c.Run(ctx) }()
	select {
	case err := <-done:
		require.ErrorIs(t, err, ErrUnauthorized)
	case <-time.After(3 * time.Second):
		t.Fatal("Run kept retrying after 401")
	}
	require.Equal(t, StatusUnauthorized, c.Status())
	require.Equal(t, int32(1), f.dials.Load())
}
