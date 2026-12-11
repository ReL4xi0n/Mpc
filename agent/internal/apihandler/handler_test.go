package apihandler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"mpc/internal/registry"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"
)

func newServer(t *testing.T) (*registry.Registry, *httptest.Server) {
	reg := registry.New(nil)
	for _, s := range registry.Builtin() {
		reg.Add(s)
	}
	srv := httptest.NewServer(New(reg, func() string { return "https://relay.example/d/abc" }))
	t.Cleanup(srv.Close)
	return reg, srv
}

func post(t *testing.T, url, body string) (*http.Response, map[string]any) {
	resp, err := http.Post(url, "application/json", strings.NewReader(body))
	require.NoError(t, err)
	defer resp.Body.Close()
	var m map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&m)
	return resp, m
}

func TestMCPListAndCall(t *testing.T) {
	_, srv := newServer(t)
	tmp := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(tmp, "hello_marker.txt"), []byte("x"), 0o644))

	ctx := context.Background()
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "0"}, nil)
	cs, err := client.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: srv.URL + "/mcp", DisableStandaloneSSE: true}, nil)
	require.NoError(t, err)
	defer cs.Close()

	lt, err := cs.ListTools(ctx, nil)
	require.NoError(t, err)
	require.Len(t, lt.Tools, 13)

	res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "list_dir", Arguments: map[string]any{"path": tmp}})
	require.NoError(t, err)
	require.False(t, res.IsError)
	require.Len(t, res.Content, 1)
	require.Contains(t, res.Content[0].(*mcp.TextContent).Text, "hello_marker.txt")

	res, err = cs.CallTool(ctx, &mcp.CallToolParams{Name: "list_dir", Arguments: map[string]any{"bogus": 1}})
	require.NoError(t, err)
	require.True(t, res.IsError)
}

func TestMCPPausedIsToolError(t *testing.T) {
	reg, srv := newServer(t)
	reg.SetPaused(true)
	ctx := context.Background()
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "0"}, nil)
	cs, err := client.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: srv.URL + "/mcp", DisableStandaloneSSE: true}, nil)
	require.NoError(t, err)
	defer cs.Close()
	res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "system_info", Arguments: map[string]any{}})
	require.NoError(t, err)
	require.True(t, res.IsError)
	require.Contains(t, res.Content[0].(*mcp.TextContent).Text, "paused")
}

func TestRESTCall(t *testing.T) {
	_, srv := newServer(t)
	f := filepath.Join(t.TempDir(), "a.txt")
	require.NoError(t, os.WriteFile(f, []byte("hi"), 0o644))
	b, _ := json.Marshal(map[string]string{"path": f})
	resp, err := http.Post(srv.URL+"/api/tools/file_info", "application/json", strings.NewReader(string(b)))
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, 200, resp.StatusCode)
	require.Equal(t, "application/json", resp.Header.Get("Content-Type"))
	var out struct{ Result struct{ Type string } }
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&out))
	require.Equal(t, "file", out.Result.Type)
}

func TestRESTErrors(t *testing.T) {
	_, srv := newServer(t)
	resp, m := post(t, srv.URL+"/api/tools/nope", `{}`)
	require.Equal(t, 404, resp.StatusCode)
	require.Equal(t, "unknown_tool", m["error"])

	resp, m = post(t, srv.URL+"/api/tools/file_info", `{}`)
	require.Equal(t, 400, resp.StatusCode)
	require.Equal(t, "tool_error", m["error"])

	resp, _ = post(t, srv.URL+"/api/tools/file_info", `{not json`)
	require.Equal(t, 400, resp.StatusCode)

	resp, err := http.Get(srv.URL + "/api/tools/file_info")
	require.NoError(t, err)
	resp.Body.Close()
	require.Equal(t, 405, resp.StatusCode)

	resp, err = http.Get(srv.URL + "/api/other")
	require.NoError(t, err)
	resp.Body.Close()
	require.Equal(t, 404, resp.StatusCode)

	// empty body = {}
	resp, err = http.Post(srv.URL+"/api/tools/system_info", "application/json", nil)
	require.NoError(t, err)
	resp.Body.Close()
	require.Equal(t, 200, resp.StatusCode)
}

func TestRESTList(t *testing.T) {
	_, srv := newServer(t)
	resp, err := http.Get(srv.URL + "/api/tools")
	require.NoError(t, err)
	defer resp.Body.Close()
	var l []struct {
		Name        string          `json:"name"`
		Description string          `json:"description"`
		InputSchema json.RawMessage `json:"input_schema"`
	}
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&l))
	require.Len(t, l, 13)
	require.NotEmpty(t, l[0].InputSchema)
}

func TestRESTPaused423(t *testing.T) {
	reg, srv := newServer(t)
	reg.SetPaused(true)
	resp, m := post(t, srv.URL+"/api/tools/system_info", `{}`)
	require.Equal(t, 423, resp.StatusCode)
	require.Equal(t, "paused", m["error"])
	require.Contains(t, m["message"], "paused")
}

func TestOpenAPIServersAndOps(t *testing.T) {
	_, srv := newServer(t)
	resp, err := http.Get(srv.URL + "/openapi.json")
	require.NoError(t, err)
	defer resp.Body.Close()
	var doc struct {
		OpenAPI string `json:"openapi"`
		Servers []struct {
			URL string `json:"url"`
		} `json:"servers"`
		Paths map[string]map[string]struct {
			OperationID string `json:"operationId"`
			Summary     string `json:"summary"`
			Description string `json:"description"`
		} `json:"paths"`
		Components struct {
			SecuritySchemes map[string]map[string]string `json:"securitySchemes"`
		} `json:"components"`
		Security []map[string][]string `json:"security"`
	}
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&doc))
	require.Equal(t, "3.1.0", doc.OpenAPI)
	require.Equal(t, "https://relay.example/d/abc", doc.Servers[0].URL)
	require.Len(t, doc.Paths, 13)
	for p, ops := range doc.Paths {
		require.Equal(t, "/api/tools/"+ops["post"].OperationID, p)
		require.NotEmpty(t, ops["post"].Summary)
		require.LessOrEqual(t, utf8.RuneCountInString(ops["post"].Summary), 300)
		require.LessOrEqual(t, utf8.RuneCountInString(ops["post"].Description), 300)
	}
	require.Equal(t, "bearer", doc.Components.SecuritySchemes["bearerAuth"]["scheme"])
	require.Len(t, doc.Security, 1)
}

func TestMCPNilArguments(t *testing.T) {
	_, srv := newServer(t)
	ctx := context.Background()
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "0"}, nil)
	cs, err := client.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: srv.URL + "/mcp", DisableStandaloneSSE: true}, nil)
	require.NoError(t, err)
	defer cs.Close()
	res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "system_info"})
	require.NoError(t, err)
	require.False(t, res.IsError)
}

func TestMCPBodyLimit(t *testing.T) {
	_, srv := newServer(t)
	big := strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"x","params":{"p":"` + strings.Repeat("a", maxBody+1024) + `"}}`)
	req, _ := http.NewRequest(http.MethodPost, srv.URL+"/mcp", big)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	resp.Body.Close()
	require.GreaterOrEqual(t, resp.StatusCode, 400)
}

func TestRESTOversize413(t *testing.T) {
	_, srv := newServer(t)
	resp, _ := post(t, srv.URL+"/api/tools/system_info", `{"x":"`+strings.Repeat("a", maxBody+1024)+`"}`)
	require.Equal(t, 413, resp.StatusCode)
}

func TestMCPSessionTimeoutSet(t *testing.T) {
	require.Equal(t, 30*time.Minute, mcpOptions().SessionTimeout)
}

func TestOpenAPIOmitsEmptyServers(t *testing.T) {
	doc := buildOpenAPI(nil, "")
	_, has := doc["servers"]
	require.False(t, has)
}

func TestOpenAPIDescriptionCapped(t *testing.T) {
	doc := buildOpenAPI([]registry.ToolSpec{{Name: "t", Description: strings.Repeat("é", 500)}}, "x")
	d := doc["paths"].(map[string]any)["/api/tools/t"].(map[string]any)["post"].(map[string]any)["description"].(string)
	require.Equal(t, 300, utf8.RuneCountInString(d))
	require.True(t, strings.HasSuffix(d, "…"))
}

func TestFirstSentence(t *testing.T) {
	require.Equal(t, "Reads a file (e.g. a log) fully.", firstSentence("Reads a file (e.g. a log) fully. More text."))
	require.Equal(t, "One.", firstSentence("One. Two."))
	require.Equal(t, "Only one.", firstSentence("Only one."))
	require.Equal(t, "Line one", firstSentence("Line one\nLine two"))
	require.Len(t, []rune(firstSentence(strings.Repeat("a", 400))), 300)
}
