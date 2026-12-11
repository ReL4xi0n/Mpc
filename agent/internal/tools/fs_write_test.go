package tools

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestWriteFileCreatesParents(t *testing.T) {
	p := filepath.Join(t.TempDir(), "a", "b", "f.txt")
	n, err := WriteFile(p, "héllo", "")
	require.NoError(t, err)
	require.Equal(t, int64(len("héllo")), n)
	b, err := os.ReadFile(p)
	require.NoError(t, err)
	require.Equal(t, "héllo", string(b))
}

func TestWriteFileBase64(t *testing.T) {
	p := filepath.Join(t.TempDir(), "f.bin")
	n, err := WriteFile(p, base64.StdEncoding.EncodeToString([]byte{0, 1, 2, 255}), "base64")
	require.NoError(t, err)
	require.Equal(t, int64(4), n)
	b, _ := os.ReadFile(p)
	require.Equal(t, []byte{0, 1, 2, 255}, b)
	_, err = WriteFile(p, "!!!", "base64")
	require.Error(t, err)
	_, err = WriteFile(p, "x", "latin1")
	require.Error(t, err)
}

func TestEditFileSingleMultiMissing(t *testing.T) {
	p := filepath.Join(t.TempDir(), "f.txt")
	require.NoError(t, os.WriteFile(p, []byte("a b a c"), 0o644))

	_, err := EditFile(p, "zzz", "y", false)
	require.EqualError(t, err, "old_text not found")

	_, err = EditFile(p, "a", "y", false)
	require.EqualError(t, err, "old_text occurs 2 times; pass replace_all")

	n, err := EditFile(p, "b", "B", false)
	require.NoError(t, err)
	require.Equal(t, 1, n)

	n, err = EditFile(p, "a", "x", true)
	require.NoError(t, err)
	require.Equal(t, 2, n)
	b, _ := os.ReadFile(p)
	require.Equal(t, "x B x c", string(b))
}

func TestMoveCopyNoOverwrite(t *testing.T) {
	d := t.TempDir()
	src, dst := filepath.Join(d, "s.txt"), filepath.Join(d, "d.txt")
	require.NoError(t, os.WriteFile(src, []byte("S"), 0o644))
	require.NoError(t, os.WriteFile(dst, []byte("D"), 0o644))

	require.EqualError(t, Copy(src, dst, false), "destination exists")
	require.EqualError(t, Move(src, dst, false), "destination exists")
	require.NoError(t, Copy(src, dst, true))
	b, _ := os.ReadFile(dst)
	require.Equal(t, "S", string(b))

	dst2 := filepath.Join(d, "sub", "m.txt")
	require.NoError(t, Move(src, dst2, false))
	_, err := os.Stat(src)
	require.True(t, os.IsNotExist(err))
	b, _ = os.ReadFile(dst2)
	require.Equal(t, "S", string(b))
}

func TestCopyDirRecursive(t *testing.T) {
	d := t.TempDir()
	src := filepath.Join(d, "src")
	require.NoError(t, os.MkdirAll(filepath.Join(src, "x", "y"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(src, "x", "y", "f.txt"), []byte("F"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(src, "r.txt"), []byte("R"), 0o644))
	dst := filepath.Join(d, "dst")
	require.NoError(t, Copy(src, dst, false))
	b, err := os.ReadFile(filepath.Join(dst, "x", "y", "f.txt"))
	require.NoError(t, err)
	require.Equal(t, "F", string(b))
	b, _ = os.ReadFile(filepath.Join(dst, "r.txt"))
	require.Equal(t, "R", string(b))
}

func TestCreateDir(t *testing.T) {
	p := filepath.Join(t.TempDir(), "a", "b")
	require.NoError(t, CreateDir(p))
	fi, err := os.Stat(p)
	require.NoError(t, err)
	require.True(t, fi.IsDir())
}

func TestDeleteGuards(t *testing.T) {
	home, err := os.UserHomeDir()
	require.NoError(t, err)
	const msg = "refusing to delete a drive root or the home folder"
	require.EqualError(t, Delete(filepath.VolumeName(home)+"\\", true), msg)
	require.EqualError(t, Delete(home, true), msg)
	require.EqualError(t, Delete(home, false), msg)

	d := t.TempDir()
	sub := filepath.Join(d, "full")
	require.NoError(t, os.MkdirAll(sub, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(sub, "f"), nil, 0o644))
	require.EqualError(t, Delete(sub, false), "directory not empty; pass recursive")
	require.NoError(t, Delete(sub, true))
	_, err = os.Stat(sub)
	require.True(t, os.IsNotExist(err))
}
