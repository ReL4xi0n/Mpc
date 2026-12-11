package registry

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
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
