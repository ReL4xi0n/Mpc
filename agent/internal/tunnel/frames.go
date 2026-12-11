// Package tunnel connects the agent to the relay over a WebSocket and serves
// tunnelled HTTP requests with an ordinary http.Handler.
package tunnel

import "net/http"

// chunkMax is the largest raw payload of one data frame (256 KiB).
const chunkMax = 262144

// Frame types (see frame-protocol.md).
const (
	frameReq    = "req"
	frameBody   = "body"
	frameEnd    = "end"
	frameCancel = "cancel"
	frameHead   = "head"
	frameData   = "data"
	frameDone   = "done"
	frameError  = "error"
)

// inFrame is a relay → app frame.
type inFrame struct {
	T       string            `json:"t"`
	ID      string            `json:"id"`
	Method  string            `json:"method"`
	Path    string            `json:"path"`
	Headers map[string]string `json:"headers"`
	Data    string            `json:"data"` // base64
}

// outFrame is an app → relay frame. Data is base64-encoded by encoding/json.
type outFrame struct {
	T       string      `json:"t"`
	ID      string      `json:"id"`
	Status  int         `json:"status,omitempty"`
	Headers http.Header `json:"headers,omitempty"`
	Data    []byte      `json:"data,omitempty"`
	Message string      `json:"message,omitempty"`
}

// hopByHop lists response headers never sent in a head frame (the relay drops them too).
var hopByHop = map[string]bool{"Connection": true, "Transfer-Encoding": true, "Content-Length": true}
