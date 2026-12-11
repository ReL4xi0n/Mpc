// Package apihandler serves the registry over MCP (/mcp), REST (/api/...) and OpenAPI (/openapi.json).
// It performs no authentication: the relay in front of it authenticates callers.
package apihandler

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"mpc/internal/registry"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	maxBody        = 10 << 20
	sessionTimeout = 30 * time.Minute
)

func mcpOptions() *mcp.StreamableHTTPOptions {
	return &mcp.StreamableHTTPOptions{SessionTimeout: sessionTimeout}
}

// New returns the combined handler. publicBase supplies the public URL used in the OpenAPI servers entry.
func New(reg *registry.Registry, publicBase func() string) http.Handler {
	srv := mcp.NewServer(&mcp.Implementation{Name: "mpc", Version: "0.1.0"}, nil)
	for _, spec := range reg.List() {
		name := spec.Name
		srv.AddTool(&mcp.Tool{
			Name:        name,
			Description: spec.Description,
			InputSchema: spec.InputSchema,
		}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			res, err := reg.Call(registry.WithVia(ctx, "mcp"), name, req.Params.Arguments)
			if err != nil {
				return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: err.Error()}}}, nil
			}
			b, merr := json.Marshal(res)
			if merr != nil {
				return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: "internal error: " + merr.Error()}}}, nil
			}
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(b)}}}, nil
		})
	}
	mcpH := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return srv }, mcpOptions())

	mux := http.NewServeMux()
	mux.Handle("/mcp", http.MaxBytesHandler(mcpH, maxBody))
	mux.HandleFunc("/api/tools", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			methodNotAllowed(w, http.MethodGet)
			return
		}
		type item struct {
			Name        string          `json:"name"`
			Description string          `json:"description"`
			InputSchema json.RawMessage `json:"input_schema"`
		}
		list := reg.List()
		out := make([]item, 0, len(list))
		for _, s := range list {
			out = append(out, item{s.Name, s.Description, s.InputSchema})
		}
		writeJSON(w, 200, out)
	})
	mux.HandleFunc("/api/tools/", func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(r.URL.Path, "/api/tools/")
		if name == "" || strings.Contains(name, "/") {
			writeJSON(w, 404, map[string]any{"error": "not_found"})
			return
		}
		if r.Method != http.MethodPost {
			methodNotAllowed(w, http.MethodPost)
			return
		}
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
		if err != nil {
			var mbe *http.MaxBytesError
			if errors.As(err, &mbe) {
				writeJSON(w, 413, map[string]any{"error": "too_large", "message": "request body too large"})
				return
			}
			writeJSON(w, 400, map[string]any{"error": "tool_error", "message": "cannot read body"})
			return
		}
		if len(strings.TrimSpace(string(body))) == 0 {
			body = []byte("{}")
		}
		res, err := reg.Call(registry.WithVia(r.Context(), "rest"), name, body)
		switch {
		case err == nil:
			writeJSON(w, 200, map[string]any{"result": res})
		case errors.Is(err, registry.ErrUnknownTool):
			writeJSON(w, 404, map[string]any{"error": "unknown_tool", "message": err.Error()})
		case errors.Is(err, registry.ErrPaused):
			writeJSON(w, 423, map[string]any{"error": "paused", "message": err.Error()})
		default:
			writeJSON(w, 400, map[string]any{"error": "tool_error", "message": err.Error()})
		}
	})
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 404, map[string]any{"error": "not_found"})
	})
	mux.HandleFunc("/openapi.json", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			methodNotAllowed(w, http.MethodGet)
			return
		}
		writeJSON(w, 200, buildOpenAPI(reg.List(), publicBase()))
	})
	return mux
}

func methodNotAllowed(w http.ResponseWriter, allow string) {
	w.Header().Set("Allow", allow)
	writeJSON(w, 405, map[string]any{"error": "method_not_allowed"})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	b, err := json.Marshal(v)
	if err != nil {
		status, b = 500, []byte(`{"error":"internal"}`)
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(b)
}
