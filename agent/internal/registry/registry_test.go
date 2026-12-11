package registry

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"mpc/internal/activity"

	"github.com/stretchr/testify/require"
)

func newReg(t *testing.T) (*Registry, *activity.Log, string) {
	dir := t.TempDir()
	l, err := activity.Open(filepath.Join(dir, "log"))
	require.NoError(t, err)
	r := New(l)
	for _, s := range Builtin() {
		r.Add(s)
	}
	return r, l, dir
}

func TestCallUnknownTool(t *testing.T) {
	r, _, _ := newReg(t)
	_, err := r.Call(context.Background(), "nope", nil)
	require.ErrorIs(t, err, ErrUnknownTool)
}

func TestCallPausedRejectsAndLogs(t *testing.T) {
	r, l, dir := newReg(t)
	r.SetPaused(true)
	require.True(t, r.Paused())
	args, _ := json.Marshal(map[string]string{"path": filepath.Join(dir, "x")})
	_, err := r.Call(WithVia(context.Background(), "mcp"), "list_dir", args)
	require.True(t, errors.Is(err, ErrPaused))
	require.Equal(t, "Mpc is paused by the PC owner", err.Error())
	es := l.Recent(10)
	require.Len(t, es, 1)
	require.False(t, es[0].OK)
	require.Equal(t, "mcp", es[0].Via)
}

func TestCallInvalidArgs(t *testing.T) {
	r, _, _ := newReg(t)
	_, err := r.Call(context.Background(), "list_dir", json.RawMessage(`{bad`))
	require.ErrorContains(t, err, "invalid arguments: ")
}

func TestCallLogsTargetNotContent(t *testing.T) {
	r, l, dir := newReg(t)
	p := filepath.Join(dir, "f.txt")
	args, _ := json.Marshal(map[string]string{"path": p, "content": "SECRET"})
	res, err := r.Call(WithVia(context.Background(), "rest"), "write_file", args)
	require.NoError(t, err)
	require.Equal(t, map[string]any{"bytes_written": int64(6)}, res)
	es := l.Recent(10)
	require.Len(t, es, 1)
	require.Equal(t, p, es[0].Target)
	require.Equal(t, "rest", es[0].Via)
	require.True(t, es[0].OK)
	files, _ := filepath.Glob(filepath.Join(dir, "log", "activity-*.jsonl"))
	require.Len(t, files, 1)
	b, _ := os.ReadFile(files[0])
	require.NotContains(t, string(b), "SECRET")
}

func TestCallRunCommandTargetTruncated(t *testing.T) {
	r, l, _ := newReg(t)
	long := make([]byte, 500)
	for i := range long {
		long[i] = 'a'
	}
	args, _ := json.Marshal(map[string]string{"command": "echo " + string(long)})
	_, _ = r.Call(context.Background(), "run_command", args)
	es := l.Recent(1)
	require.Len(t, es, 1)
	require.LessOrEqual(t, len([]rune(es[0].Target)), 200)
}

func TestBuiltinNamesAndSchemas(t *testing.T) {
	specs := Builtin()
	var names []string
	for _, s := range specs {
		names = append(names, s.Name)
		require.NotEmpty(t, s.Description)
		require.NotNil(t, s.Handler)
		var m map[string]any
		require.NoError(t, json.Unmarshal(s.InputSchema, &m), s.Name)
		require.Equal(t, "object", m["type"], s.Name)
		require.Equal(t, false, m["additionalProperties"], s.Name)
	}
	sort.Strings(names)
	want := []string{"copy", "create_dir", "delete", "edit_file", "file_info", "list_dir", "move", "read_file", "run_command", "search_content", "search_files", "system_info", "write_file"}
	require.Equal(t, want, names)
}

func TestBuiltinHandlerShapes(t *testing.T) {
	r, _, dir := newReg(t)
	p := filepath.Join(dir, "a.txt")
	call := func(name string, a map[string]any) any {
		b, _ := json.Marshal(a)
		res, err := r.Call(context.Background(), name, b)
		require.NoError(t, err, name)
		return res
	}
	call("write_file", map[string]any{"path": p, "content": "hello world"})
	require.Equal(t, map[string]any{"replacements": 1}, call("edit_file", map[string]any{"path": p, "old_text": "hello", "new_text": "bye"}))
	require.Equal(t, map[string]any{"ok": true}, call("create_dir", map[string]any{"path": filepath.Join(dir, "d")}))
	require.Equal(t, map[string]any{"ok": true}, call("copy", map[string]any{"src": p, "dst": filepath.Join(dir, "d", "b.txt")}))
	res := call("search_files", map[string]any{"root": dir, "pattern": "*.txt"})
	m := res.(map[string]any)
	require.Len(t, m["paths"], 2)
	require.Equal(t, false, m["truncated"])
	_ = call("system_info", map[string]any{})
}

func TestSetPausedRoundTrip(t *testing.T) {
	r := New(nil)
	require.False(t, r.Paused())
	r.SetPaused(true)
	require.True(t, r.Paused())
}

func TestRequiredArgsEnforced(t *testing.T) {
	r, l, dir := newReg(t)
	p := filepath.Join(dir, "keep.txt")
	require.NoError(t, os.WriteFile(p, []byte("keep"), 0o644))
	args, _ := json.Marshal(map[string]string{"path": p})
	_, err := r.Call(context.Background(), "write_file", args)
	require.EqualError(t, err, `invalid arguments: missing required "content"`)
	b, _ := os.ReadFile(p)
	require.Equal(t, "keep", string(b))
	require.False(t, l.Recent(1)[0].OK)

	args, _ = json.Marshal(map[string]string{"root": dir})
	_, err = r.Call(context.Background(), "search_content", args)
	require.EqualError(t, err, `invalid arguments: missing required "query"`)

	_, err = r.Call(context.Background(), "run_command", json.RawMessage(`{}`))
	require.EqualError(t, err, `invalid arguments: missing required "command"`)

	args, _ = json.Marshal(map[string]string{"path": p, "bogus": "x"})
	_, err = r.Call(context.Background(), "file_info", args)
	require.EqualError(t, err, `invalid arguments: unknown argument "bogus"`)

	// explicit empty string passes the generic check
	args, _ = json.Marshal(map[string]string{"path": filepath.Join(dir, "empty.txt"), "content": ""})
	_, err = r.Call(context.Background(), "write_file", args)
	require.NoError(t, err)

	_, err = r.Call(context.Background(), "list_dir", json.RawMessage(`[1]`))
	require.ErrorContains(t, err, "invalid arguments")
}

func TestCallRecoversPanic(t *testing.T) {
	r, l, _ := newReg(t)
	r.Add(ToolSpec{Name: "boom", InputSchema: json.RawMessage(`{"type":"object"}`),
		Handler: func(context.Context, json.RawMessage) (any, error) { panic("kaboom") }})
	_, err := r.Call(context.Background(), "boom", nil)
	require.EqualError(t, err, "internal error: kaboom")
	e := l.Recent(1)[0]
	require.False(t, e.OK)
	require.Contains(t, e.Error, "kaboom")
}

// Schema and handler decode struct must agree on argument names and JSON types.
func TestSchemaMatchesHandlerStructs(t *testing.T) {
	for _, s := range Builtin() {
		var sc struct {
			Properties map[string]struct {
				Type string `json:"type"`
			} `json:"properties"`
			Required []string `json:"required"`
		}
		require.NoError(t, json.Unmarshal(s.InputSchema, &sc), s.Name)
		fields := map[string]string{}
		if probe, err := s.Handler(context.Background(), nil); err == nil {
			if typ, ok := probe.(reflect.Type); ok {
				for i := 0; i < typ.NumField(); i++ {
					f := typ.Field(i)
					name := strings.Split(f.Tag.Get("json"), ",")[0]
					require.NotEmpty(t, name, "%s.%s needs a json tag", s.Name, f.Name)
					switch f.Type.Kind() {
					case reflect.String:
						fields[name] = "string"
					case reflect.Int, reflect.Int64:
						fields[name] = "integer"
					case reflect.Bool:
						fields[name] = "boolean"
					default:
						t.Fatalf("%s.%s: unsupported kind", s.Name, f.Name)
					}
				}
			}
		}
		props := map[string]string{}
		for n, p := range sc.Properties {
			props[n] = p.Type
		}
		require.Equal(t, fields, props, s.Name)
		for _, n := range sc.Required {
			require.Contains(t, props, n, s.Name)
		}
	}
}
