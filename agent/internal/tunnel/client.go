package tunnel

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
)

// Status is the state of the tunnel connection.
type Status string

const (
	StatusConnecting Status = "connecting"
	StatusConnected  Status = "connected"
	StatusOffline    Status = "offline"
	StatusReplaced   Status = "replaced" // a newer connection for this device took over; Run stopped
	// StatusUnauthorized: the relay rejected the device secret (401 on connect); Run stopped.
	StatusUnauthorized Status = "unauthorized"
)

// ErrReplaced is returned by Run when the relay closed the socket with code 4000
// (another connection for the same device replaced this one).
var ErrReplaced = errors.New("tunnel: connection replaced by a newer one")

// ErrUnauthorized is returned by Run when the relay answers the connect request with 401:
// the relay does not know this device or its secret (relay changed or its state was wiped).
// Retrying cannot help; the caller must register again.
var ErrUnauthorized = errors.New("tunnel: relay rejected the device credentials")

const (
	closeReplaced = 4000
	readLimit     = 1 << 20   // largest relay frame accepted: 256 KiB base64 + JSON overhead fits easily
	bodyQueue     = 64        // queued body frames per request; the relay sends at most 40 (10 MiB / 256 KiB)
	remoteAddr    = "relay:0" // RemoteAddr of tunnelled requests
)

var (
	errBodyOverflow = errors.New("tunnel: request body frames overflowed")
	errDisconnected = errors.New("tunnel: relay connection lost")
	errFinished     = errors.New("tunnel: response already finished")
)

// Client keeps an outbound WebSocket to the relay and serves tunnelled requests with h.
type Client struct {
	relayURL, deviceID, secret string
	h                          http.Handler

	// Tunables; unexported so tests can shorten them.
	minBackoff   time.Duration // first retry delay
	maxBackoff   time.Duration // retry delay cap
	stableAfter  time.Duration // a connection lasting this long resets the backoff
	pingInterval time.Duration // keepalive "ping" period
	dialTimeout  time.Duration
	writeTimeout time.Duration // per WebSocket message

	mu        sync.Mutex
	status    Status
	listeners []func(Status)
}

// NewClient returns a client for device deviceID on the relay at relayURL (http/https or ws/wss).
// h serves the tunnelled requests; it never sees the caller's credentials.
func NewClient(relayURL, deviceID, secret string, h http.Handler) *Client {
	return &Client{
		relayURL:     relayURL,
		deviceID:     deviceID,
		secret:       secret,
		h:            h,
		minBackoff:   time.Second,
		maxBackoff:   60 * time.Second,
		stableAfter:  30 * time.Second,
		pingInterval: 30 * time.Second,
		dialTimeout:  30 * time.Second,
		writeTimeout: 30 * time.Second,
		status:       StatusOffline,
	}
}

// Status returns the current connection status.
func (c *Client) Status() Status {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.status
}

// OnStatus registers f to be called (from Run's goroutine) on every status change. f must not block.
func (c *Client) OnStatus(f func(Status)) {
	c.mu.Lock()
	c.listeners = append(c.listeners, f)
	c.mu.Unlock()
}

func (c *Client) setStatus(s Status) {
	c.mu.Lock()
	if c.status == s {
		c.mu.Unlock()
		return
	}
	c.status = s
	ls := slices.Clone(c.listeners)
	c.mu.Unlock()
	for _, f := range ls {
		f(s)
	}
}

// Run connects to the relay and serves requests until ctx is cancelled (returns nil), the
// connection is replaced by a newer one (returns ErrReplaced) or the relay rejects the device
// credentials (returns ErrUnauthorized). Dropped connections are retried
// with a backoff of 1 s doubling to 60 s, reset after a connection that lasted 30 s.
// Run must not be called concurrently on the same Client.
func (c *Client) Run(ctx context.Context) error {
	u, err := connectURL(c.relayURL, c.deviceID)
	if err != nil {
		c.setStatus(StatusOffline)
		return err
	}
	host := ""
	if pu, perr := url.Parse(u); perr == nil {
		host = pu.Host
	}
	delay := c.minBackoff
	for {
		c.setStatus(StatusConnecting)
		connectedFor, err := c.runOnce(ctx, u, host)
		if errors.Is(err, ErrReplaced) && ctx.Err() == nil {
			c.setStatus(StatusReplaced)
			return ErrReplaced
		}
		if errors.Is(err, ErrUnauthorized) && ctx.Err() == nil {
			c.setStatus(StatusUnauthorized)
			return ErrUnauthorized
		}
		c.setStatus(StatusOffline)
		if ctx.Err() != nil {
			return nil
		}
		var wait time.Duration
		wait, delay = c.retryDelay(delay, connectedFor)
		t := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			t.Stop()
			return nil
		case <-t.C:
		}
	}
}

// retryDelay returns how long to wait before the next dial and the delay to use after that.
func (c *Client) retryDelay(cur, connectedFor time.Duration) (wait, next time.Duration) {
	if connectedFor >= c.stableAfter || cur < c.minBackoff {
		cur = c.minBackoff
	}
	cur = min(cur, c.maxBackoff)
	return cur, min(cur*2, c.maxBackoff)
}

// connectURL builds the WebSocket URL of the device's connect endpoint.
func connectURL(relayURL, deviceID string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(relayURL))
	if err != nil {
		return "", fmt.Errorf("tunnel: invalid relay URL: %w", err)
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "ws":
		u.Scheme = "ws"
	case "https", "wss":
		u.Scheme = "wss"
	default:
		return "", fmt.Errorf("tunnel: unsupported relay URL scheme %q", u.Scheme)
	}
	if u.Host == "" {
		return "", errors.New("tunnel: relay URL has no host")
	}
	u.RawQuery, u.Fragment = "", ""
	return u.JoinPath("v1", "devices", deviceID, "connect").String(), nil
}

// runOnce dials, serves one connection until it ends, and reports how long it was up.
func (c *Client) runOnce(ctx context.Context, u, host string) (time.Duration, error) {
	dctx, cancel := context.WithTimeout(ctx, c.dialTimeout)
	conn, resp, err := websocket.Dial(dctx, u, &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": {"Bearer " + c.secret}},
	})
	cancel()
	if err != nil {
		if resp != nil && resp.StatusCode == http.StatusUnauthorized {
			return 0, ErrUnauthorized
		}
		return 0, err
	}
	conn.SetReadLimit(readLimit)
	c.setStatus(StatusConnected)
	start := time.Now()
	s := &session{c: c, conn: conn, host: host, reqs: map[string]*inflight{}}
	err = s.serve(ctx)
	return time.Since(start), err
}

// ---- one connection --------------------------------------------------------

type session struct {
	c    *Client
	conn *websocket.Conn
	host string

	ctx    context.Context // cancelled when the connection ends; parent of every request context
	cancel context.CancelFunc

	wmu      sync.Mutex // serialises every socket write (frames and pings)
	lastRecv atomic.Int64

	mu   sync.Mutex
	reqs map[string]*inflight
}

// inflight is one tunnelled request. body and ended are touched only by the read loop.
type inflight struct {
	cancel context.CancelFunc
	pw     *io.PipeWriter
	body   chan []byte
	ended  bool
}

func (s *session) serve(ctx context.Context) error {
	s.ctx, s.cancel = context.WithCancel(ctx)
	defer s.cancel()
	// On shutdown close gracefully; the read below then returns.
	stop := context.AfterFunc(ctx, func() { _ = s.conn.Close(websocket.StatusNormalClosure, "shutdown") })
	defer stop()

	s.lastRecv.Store(time.Now().UnixNano())
	go s.keepalive()

	for {
		typ, b, err := s.conn.Read(context.Background())
		if err != nil {
			s.cancel()
			s.abortAll()
			s.conn.CloseNow()
			if websocket.CloseStatus(err) == closeReplaced {
				return ErrReplaced
			}
			return err
		}
		s.lastRecv.Store(time.Now().UnixNano())
		if typ == websocket.MessageText {
			s.dispatch(b)
		}
	}
}

// keepalive sends "ping" every pingInterval (the relay answers "pong") and drops a silent connection.
func (s *session) keepalive() {
	t := time.NewTicker(s.c.pingInterval)
	defer t.Stop()
	deadAfter := 2*s.c.pingInterval + s.c.pingInterval/2
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-t.C:
			if time.Since(time.Unix(0, s.lastRecv.Load())) > deadAfter {
				s.conn.CloseNow() // nothing (not even pong) heard: reconnect
				return
			}
			if s.write([]byte("ping")) != nil {
				return
			}
		}
	}
}

func (s *session) write(b []byte) error {
	s.wmu.Lock()
	defer s.wmu.Unlock()
	ctx, cancel := context.WithTimeout(s.ctx, s.c.writeTimeout)
	defer cancel()
	return s.conn.Write(ctx, websocket.MessageText, b)
}

func (s *session) writeFrame(f outFrame) error {
	b, err := json.Marshal(f)
	if err != nil {
		return err
	}
	return s.write(b)
}

func (s *session) dispatch(b []byte) {
	var f inFrame
	if json.Unmarshal(b, &f) != nil || f.ID == "" {
		return // "pong" and anything malformed
	}
	switch f.T {
	case frameReq:
		s.startRequest(f)
	case frameBody:
		s.feed(f.ID, f.Data)
	case frameEnd:
		if inf := s.get(f.ID); inf != nil && !inf.ended {
			inf.ended = true
			close(inf.body)
		}
	case frameCancel:
		if inf := s.get(f.ID); inf != nil {
			inf.cancel()
			inf.pw.CloseWithError(context.Canceled)
		}
	}
}

func (s *session) get(id string) *inflight {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.reqs[id]
}

func (s *session) feed(id, data string) {
	inf := s.get(id)
	if inf == nil || inf.ended {
		return
	}
	b, err := base64.StdEncoding.DecodeString(data)
	if err != nil {
		inf.cancel() // corrupt body: fail the request rather than serve a truncated body
		inf.pw.CloseWithError(errors.New("tunnel: invalid body frame"))
		return
	}
	if len(b) == 0 {
		return
	}
	select {
	case inf.body <- b:
	default:
		inf.cancel()
		inf.pw.CloseWithError(errBodyOverflow)
	}
}

// abortAll fails every request of this connection (their contexts are already cancelled).
func (s *session) abortAll() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, inf := range s.reqs {
		inf.cancel()
		inf.pw.CloseWithError(errDisconnected)
	}
}

func (s *session) sendError(id, msg string) {
	_ = s.writeFrame(outFrame{T: frameError, ID: id, Message: msg})
}

func (s *session) startRequest(f inFrame) {
	if s.get(f.ID) != nil {
		return // duplicate id: ignore
	}
	method := f.Method
	if method == "" {
		method = http.MethodGet
	}
	if !strings.HasPrefix(f.Path, "/") {
		s.sendError(f.ID, "invalid request path")
		return
	}
	rctx, cancel := context.WithCancel(s.ctx)
	pr, pw := io.Pipe()
	r, err := http.NewRequestWithContext(rctx, method, f.Path, pr)
	if err != nil {
		cancel()
		s.sendError(f.ID, "invalid request")
		return
	}
	// Shape it like a server-side request. No http.LocalAddrContextKey is set, so loopback-only
	// checks (such as the MCP SDK's DNS-rebinding guard) do not apply: the relay authenticated the caller.
	r.RequestURI = f.Path
	r.Host = s.host
	r.RemoteAddr = remoteAddr
	r.ContentLength = -1
	r.Header = make(http.Header, len(f.Headers))
	for k, v := range f.Headers {
		ck := http.CanonicalHeaderKey(k)
		if ck == "Host" {
			continue
		}
		r.Header[ck] = []string{v}
	}

	inf := &inflight{cancel: cancel, pw: pw, body: make(chan []byte, bodyQueue)}
	s.mu.Lock()
	s.reqs[f.ID] = inf
	s.mu.Unlock()

	go feedPipe(rctx, inf.body, pw)
	go s.serveRequest(f.ID, r, inf, pr)
}

// feedPipe copies queued body chunks into the request body pipe; the channel closing means `end`.
func feedPipe(ctx context.Context, body <-chan []byte, pw *io.PipeWriter) {
	for {
		select {
		case b, ok := <-body:
			if !ok {
				_ = pw.Close()
				return
			}
			if _, err := pw.Write(b); err != nil {
				return
			}
		case <-ctx.Done():
			pw.CloseWithError(ctx.Err())
			return
		}
	}
}

func (s *session) serveRequest(id string, r *http.Request, inf *inflight, pr *io.PipeReader) {
	rw := &responseWriter{s: s, id: id, ctx: r.Context(), header: make(http.Header)}
	panicked := callHandler(s.c.h, rw, r)
	switch {
	case panicked:
		rw.fail("internal error in the Mpc app")
	case r.Context().Err() != nil:
		rw.fail("request cancelled")
	default:
		rw.finish()
	}
	s.mu.Lock()
	if s.reqs[id] == inf {
		delete(s.reqs, id)
	}
	s.mu.Unlock()
	inf.cancel()
	_ = pr.Close()
}

// callHandler runs h, converting a panic (including http.ErrAbortHandler) into a true result.
func callHandler(h http.Handler, w http.ResponseWriter, r *http.Request) (panicked bool) {
	defer func() {
		if recover() != nil {
			panicked = true
		}
	}()
	h.ServeHTTP(w, r)
	return false
}

// ---- response writer -------------------------------------------------------

// responseWriter streams a response as head, data... and done frames. Writes are coalesced
// into data frames of at most chunkMax bytes; Flush sends what is buffered.
type responseWriter struct {
	s   *session
	id  string
	ctx context.Context

	mu       sync.Mutex
	header   http.Header
	status   int
	wroteHdr bool
	finished bool
	buf      []byte
	err      error // first socket write error
}

func (w *responseWriter) Header() http.Header { return w.header }

func (w *responseWriter) WriteHeader(code int) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.finished {
		w.writeHeaderLocked(code)
	}
}

func (w *responseWriter) writeHeaderLocked(code int) {
	if w.wroteHdr || (code >= 100 && code < 200) {
		return // informational responses are not tunnelled
	}
	if code < 100 || code > 599 {
		code = http.StatusInternalServerError // the relay drops a head without a valid status
	}
	hdr := make(http.Header, len(w.header))
	for k, v := range w.header {
		if !hopByHop[http.CanonicalHeaderKey(k)] {
			hdr[k] = slices.Clone(v)
		}
	}
	w.wroteHdr = true
	w.status = code
	w.sendLocked(outFrame{T: frameHead, ID: w.id, Status: code, Headers: hdr})
}

func (w *responseWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.finished {
		return 0, errFinished
	}
	if w.err != nil {
		return 0, w.err
	}
	if err := w.ctx.Err(); err != nil {
		return 0, err
	}
	if !w.wroteHdr {
		if _, ok := w.header["Content-Type"]; !ok && w.header.Get("Content-Encoding") == "" && len(p) > 0 {
			w.header.Set("Content-Type", http.DetectContentType(p))
		}
		w.writeHeaderLocked(http.StatusOK)
	}
	if w.status == http.StatusNoContent || w.status == http.StatusNotModified {
		return 0, http.ErrBodyNotAllowed
	}
	n := len(p)
	for len(p) > 0 {
		if w.buf == nil {
			w.buf = make([]byte, 0, chunkMax)
		}
		k := min(chunkMax-len(w.buf), len(p))
		w.buf = append(w.buf, p[:k]...)
		p = p[k:]
		if len(w.buf) == chunkMax {
			if err := w.flushLocked(); err != nil {
				return 0, err
			}
		}
	}
	return n, w.err
}

// Flush implements http.Flusher.
func (w *responseWriter) Flush() { _ = w.FlushError() }

// FlushError is used by http.ResponseController.
func (w *responseWriter) FlushError() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.finished {
		return errFinished
	}
	if w.err != nil {
		return w.err
	}
	if err := w.ctx.Err(); err != nil {
		return err
	}
	w.writeHeaderLocked(http.StatusOK)
	return w.flushLocked()
}

func (w *responseWriter) flushLocked() error {
	if len(w.buf) == 0 {
		return w.err
	}
	err := w.sendLocked(outFrame{T: frameData, ID: w.id, Data: w.buf})
	w.buf = w.buf[:0]
	return err
}

func (w *responseWriter) sendLocked(f outFrame) error {
	if w.err != nil {
		return w.err
	}
	if err := w.s.writeFrame(f); err != nil {
		w.err = err
	}
	return w.err
}

// finish ends a normally completed response: head (if never sent), remaining data, done.
func (w *responseWriter) finish() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.finished {
		return
	}
	w.finished = true
	w.writeHeaderLocked(http.StatusOK)
	_ = w.flushLocked()
	_ = w.sendLocked(outFrame{T: frameDone, ID: w.id})
}

// fail ends the response with an error frame: a 502 before head, an aborted stream after it.
func (w *responseWriter) fail(msg string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.finished {
		return
	}
	w.finished = true
	w.buf = nil
	_ = w.sendLocked(outFrame{T: frameError, ID: w.id, Message: msg})
}
