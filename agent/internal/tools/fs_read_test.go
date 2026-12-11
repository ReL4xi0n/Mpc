package tools

import (
	"encoding/base64"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestReadFileTurkishAndRange(t *testing.T) {
	p := filepath.Join(t.TempDir(), "ığüşöç dosya.txt")
	require.NoError(t, os.WriteFile(p, []byte("satır 1\nsatır 2\nsatır 3\nsatır 4\nsatır 5\n"), 0o644))
	r, err := ReadFile(p, 2, 2)
	require.NoError(t, err)
	require.Equal(t, "satır 2\nsatır 3\n", r.Content)
	require.Equal(t, 5, r.TotalLines)
	require.Equal(t, "utf-8", r.Encoding)
	require.False(t, r.Truncated)
}

func TestReadFileBinaryIsBase64(t *testing.T) {
	p := filepath.Join(t.TempDir(), "b.bin")
	data := []byte{0, 1, 2, 255}
	require.NoError(t, os.WriteFile(p, data, 0o644))
	r, err := ReadFile(p, 0, 0)
	require.NoError(t, err)
	require.Equal(t, "base64", r.Encoding)
	require.Equal(t, base64.StdEncoding.EncodeToString(data), r.Content)
}

func TestReadFileInvalidUTF8LateIsBase64(t *testing.T) {
	p := filepath.Join(t.TempDir(), "late.txt")
	data := append([]byte(strings.Repeat("a\n", 10000)), 0xff, 0xfe, '\n')
	require.NoError(t, os.WriteFile(p, data, 0o644))
	r, err := ReadFile(p, 0, 0)
	require.NoError(t, err)
	require.Equal(t, "base64", r.Encoding)
	require.Equal(t, base64.StdEncoding.EncodeToString(data), r.Content)
}

func TestReadFileTruncatesLargeText(t *testing.T) {
	p := filepath.Join(t.TempDir(), "big.txt")
	require.NoError(t, os.WriteFile(p, []byte(strings.Repeat("a\n", 3<<19)), 0o644)) // 3 MiB
	r, err := ReadFile(p, 0, 0)
	require.NoError(t, err)
	require.LessOrEqual(t, len(r.Content), MaxTextRead)
	require.True(t, r.Truncated)
	require.Equal(t, 3<<19, r.TotalLines)
}

func TestReadFileTruncatesLargeBinary(t *testing.T) {
	p := filepath.Join(t.TempDir(), "big.bin")
	require.NoError(t, os.WriteFile(p, make([]byte, MaxBinaryRead+10), 0o644))
	r, err := ReadFile(p, 0, 0)
	require.NoError(t, err)
	require.Equal(t, "base64", r.Encoding)
	require.True(t, r.Truncated)
	raw, err := base64.StdEncoding.DecodeString(r.Content)
	require.NoError(t, err)
	require.Len(t, raw, MaxBinaryRead)
}

func TestListDirOrder(t *testing.T) {
	d := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(d, "b.txt"), []byte("x"), 0o644))
	require.NoError(t, os.Mkdir(filepath.Join(d, "a"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(d, "c.txt"), []byte("xyz"), 0o644))
	es, err := ListDir(d)
	require.NoError(t, err)
	var names []string
	for _, e := range es {
		names = append(names, e.Name)
	}
	require.Equal(t, []string{"a", "b.txt", "c.txt"}, names)
	require.Equal(t, "dir", es[0].Type)
	require.Equal(t, "file", es[2].Type)
	require.EqualValues(t, 3, es[2].Size)
}

func TestFileInfo(t *testing.T) {
	p := filepath.Join(t.TempDir(), "f.txt")
	require.NoError(t, os.WriteFile(p, []byte("hello"), 0o644))
	i, err := FileInfo(p)
	require.NoError(t, err)
	require.Equal(t, "file", i.Type)
	require.EqualValues(t, 5, i.Size)
	require.Equal(t, p, i.Path)
	require.False(t, i.Created.IsZero())
}

func TestFileInfoMissing(t *testing.T) {
	_, err := FileInfo(filepath.Join(t.TempDir(), "nope"))
	require.True(t, errors.Is(err, fs.ErrNotExist))
}

func TestReadFileLongLineInvalidByteIsBase64Fast(t *testing.T) {
	p := filepath.Join(t.TempDir(), "long.txt")
	data := []byte(strings.Repeat("a", 3<<20))
	data[1<<20] = 0xe9 // stray Latin-1 byte
	require.NoError(t, os.WriteFile(p, data, 0o644))
	start := time.Now()
	r, err := ReadFile(p, 0, 0)
	require.NoError(t, err)
	require.Less(t, time.Since(start), 3*time.Second)
	require.Equal(t, "base64", r.Encoding)
	require.False(t, r.Truncated)
}

func TestReadFileEncodingIndependentOfRange(t *testing.T) {
	p := filepath.Join(t.TempDir(), "mixed.txt")
	data := []byte("l1\nl2\nl3\nl4\nbad \xff\nl6\n")
	require.NoError(t, os.WriteFile(p, data, 0o644))
	for _, rg := range [][2]int{{0, 0}, {1, 2}, {6, 1}} {
		r, err := ReadFile(p, rg[0], rg[1])
		require.NoError(t, err)
		require.Equal(t, "base64", r.Encoding, "range %v", rg)
	}
}
