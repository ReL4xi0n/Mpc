package tools

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func writeTree(t *testing.T, root, rel, content string) string {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(rel))
	require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o755))
	require.NoError(t, os.WriteFile(p, []byte(content), 0o644))
	return p
}

func TestSearchFilesCaseInsensitive(t *testing.T) {
	root := t.TempDir()
	want := writeTree(t, root, "x/y/a.txt", "hi")
	writeTree(t, root, "x/b.md", "no")
	got, trunc, err := SearchFiles(context.Background(), root, "*.TXT", 0)
	require.NoError(t, err)
	require.False(t, trunc)
	require.Equal(t, []string{want}, got)
}

func TestSearchFilesMaxResults(t *testing.T) {
	root := t.TempDir()
	for i := 0; i < 250; i++ {
		writeTree(t, root, fmt.Sprintf("f%03d.txt", i), "x")
	}
	got, trunc, err := SearchFiles(context.Background(), root, "*.txt", 10)
	require.NoError(t, err)
	require.Len(t, got, 10)
	require.True(t, trunc)
}

func TestSearchFilesBadPattern(t *testing.T) {
	_, _, err := SearchFiles(context.Background(), t.TempDir(), "[", 0)
	require.Error(t, err)
}

func TestSearchContentTurkish(t *testing.T) {
	root := t.TempDir()
	p := writeTree(t, root, "d/notlar.md", "bir\niki\nBugün ÇALIŞMA var\nçalışma\n")
	got, trunc, err := SearchContent(context.Background(), root, "çalışma", "*.md", false, 0)
	require.NoError(t, err)
	require.False(t, trunc)
	require.Equal(t, []Match{{p, 3, "Bugün ÇALIŞMA var"}, {p, 4, "çalışma"}}, got)

	got, _, err = SearchContent(context.Background(), root, "çalışma", "", true, 0)
	require.NoError(t, err)
	require.Equal(t, []Match{{p, 4, "çalışma"}}, got)
}

func TestSearchContentTurkishDottedI(t *testing.T) {
	root := t.TempDir()
	p := writeTree(t, root, "a.txt", "İSTANBUL ışık\n")
	got, _, err := SearchContent(context.Background(), root, "istanbul", "", false, 0)
	require.NoError(t, err)
	require.Equal(t, []Match{{p, 1, "İSTANBUL ışık"}}, got)
	got, _, err = SearchContent(context.Background(), root, "IŞIK", "", false, 0)
	require.NoError(t, err)
	require.Len(t, got, 1)
}

func TestSearchContentSkipsBinary(t *testing.T) {
	root := t.TempDir()
	writeTree(t, root, "bin.dat", "needle\x00needle")
	writeTree(t, root, "bad.txt", "needle \xff\xfe")
	ok := writeTree(t, root, "ok.txt", "needle")
	got, _, err := SearchContent(context.Background(), root, "needle", "", false, 0)
	require.NoError(t, err)
	require.Equal(t, []Match{{ok, 1, "needle"}}, got)
}

func TestSearchContentSkipsHugeAndTrimsAndLimits(t *testing.T) {
	root := t.TempDir()
	writeTree(t, root, "huge.txt", "needle\n"+strings.Repeat("a", maxSearchFileSize))
	long := writeTree(t, root, "long.txt", "needle"+strings.Repeat("ç", 500)+"\n")
	got, _, err := SearchContent(context.Background(), root, "needle", "", false, 0)
	require.NoError(t, err)
	require.Len(t, got, 1)
	require.Equal(t, long, got[0].Path)
	require.Equal(t, 300, len([]rune(got[0].Text)))

	writeTree(t, root, "many.txt", strings.Repeat("needle\n", 20))
	got, trunc, err := SearchContent(context.Background(), root, "needle", "many.txt", false, 5)
	require.NoError(t, err)
	require.Len(t, got, 5)
	require.True(t, trunc)
}

func TestSearchStopsOnContextCancel(t *testing.T) {
	root := t.TempDir()
	writeTree(t, root, "a.txt", "needle")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, _, err := SearchFiles(ctx, root, "*", 0)
	require.ErrorIs(t, err, context.Canceled)
	_, _, err = SearchContent(ctx, root, "needle", "", false, 0)
	require.ErrorIs(t, err, context.Canceled)
}

// expiringCtx reports DeadlineExceeded after okCalls successful Err() calls.
type expiringCtx struct {
	context.Context
	okCalls int
}

func (c *expiringCtx) Err() error {
	if c.okCalls > 0 {
		c.okCalls--
		return nil
	}
	return context.DeadlineExceeded
}

func TestSearchDeadlineReturnsPartial(t *testing.T) {
	root := t.TempDir()
	writeTree(t, root, "a.txt", "needle")
	writeTree(t, root, "b.txt", "needle")
	writeTree(t, root, "c.txt", "needle")
	// root + a.txt pass the walk's check, then the deadline hits.
	paths, trunc, err := SearchFiles(&expiringCtx{Context: context.Background(), okCalls: 2}, root, "*.txt", 0)
	require.NoError(t, err)
	require.True(t, trunc)
	require.Len(t, paths, 1)
}

func TestSearchContentDeadlineReturnsPartial(t *testing.T) {
	root := t.TempDir()
	writeTree(t, root, "a.txt", "needle")
	writeTree(t, root, "b.txt", "needle")
	writeTree(t, root, "c.txt", "needle")
	ms, trunc, err := SearchContent(&expiringCtx{Context: context.Background(), okCalls: 3}, root, "needle", "", false, 0)
	require.NoError(t, err)
	require.True(t, trunc)
	require.NotEmpty(t, ms)
	require.Less(t, len(ms), 3)
}

// M6: name matching folds Turkish I/İ/ı/i like content search does.
func TestSearchFilesTurkishFold(t *testing.T) {
	root := t.TempDir()
	want := writeTree(t, root, "ışık.txt", "x")
	writeTree(t, root, "other.txt", "x")
	for _, pat := range []string{"*ISIK*", "*IŞIK*", "*ışık*", "*İŞİK*", "*isik*"} {
		got, _, err := SearchFiles(context.Background(), root, pat, 0)
		require.NoError(t, err)
		require.Equal(t, []string{want}, got, pat)
	}
	ms, _, err := SearchContent(context.Background(), root, "x", "*ISIK*", false, 0)
	require.NoError(t, err)
	require.Len(t, ms, 1)
	require.Equal(t, want, ms[0].Path)

	// content search uses the same folding
	writeTree(t, root, "notlar.md", "Bugün ÇALIŞMA günü\n")
	ms, _, err = SearchContent(context.Background(), root, "calisma", "", false, 0)
	require.NoError(t, err)
	require.Len(t, ms, 1)
	require.Equal(t, "Bugün ÇALIŞMA günü", ms[0].Text)
}
