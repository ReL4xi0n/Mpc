package activity

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestOpenCreatesDirAndRecords(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "logs", "x")
	l, err := Open(dir)
	require.NoError(t, err)
	l.Record(Entry{Tool: "a", Target: "t", Via: "mcp", OK: true})
	l.Record(Entry{Tool: "b", Via: "rest", Error: "boom"})
	got := l.Recent(10)
	require.Len(t, got, 2)
	require.Equal(t, "a", got[0].Tool)
	require.False(t, got[0].Time.IsZero())
	require.Len(t, l.Recent(1), 1)
	require.Equal(t, "b", l.Recent(1)[0].Tool)
	files, _ := filepath.Glob(filepath.Join(dir, "activity-*.jsonl"))
	require.Len(t, files, 1)
	b, err := os.ReadFile(files[0])
	require.NoError(t, err)
	require.Contains(t, string(b), `"tool":"a"`)
}

func TestRingCap(t *testing.T) {
	l, err := Open(t.TempDir())
	require.NoError(t, err)
	for i := 0; i < 600; i++ {
		l.Record(Entry{Tool: "x"})
	}
	require.Len(t, l.Recent(1000), 500)
}

func TestSubscribeReceives(t *testing.T) {
	l, err := Open(t.TempDir())
	require.NoError(t, err)
	ch, cancel := l.Subscribe()
	l.Record(Entry{Tool: "hello"})
	select {
	case e := <-ch:
		require.Equal(t, "hello", e.Tool)
	case <-time.After(time.Second):
		t.Fatal("no entry")
	}
	cancel()
	l.Record(Entry{Tool: "after"})
}
