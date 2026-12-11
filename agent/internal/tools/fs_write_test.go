package tools

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"syscall"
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
	home := fakeHome(t)
	require.EqualError(t, Delete(`Q:\`, true), guardMsg)
	require.EqualError(t, Delete(home, true), guardMsg)
	require.EqualError(t, Delete(home, false), guardMsg)
	var err error
	d := t.TempDir()
	sub := filepath.Join(d, "full")
	require.NoError(t, os.MkdirAll(sub, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(sub, "f"), nil, 0o644))
	require.EqualError(t, Delete(sub, false), "directory not empty; pass recursive")
	require.NoError(t, Delete(sub, true))
	_, err = os.Stat(sub)
	require.True(t, os.IsNotExist(err))
}

// fakeHome points USERPROFILE/HOME at a temp dir so guard tests can never
// touch the real home folder.
func fakeHome(t *testing.T) string {
	h := t.TempDir()
	t.Setenv("USERPROFILE", h)
	t.Setenv("HOME", h)
	got, err := os.UserHomeDir()
	require.NoError(t, err)
	require.Equal(t, h, got)
	return h
}

const guardMsg = "refusing to delete a drive root or the home folder"

func TestTransferGuards(t *testing.T) {
	home := fakeHome(t)
	d := t.TempDir()
	f := filepath.Join(d, "f.txt")
	require.NoError(t, os.WriteFile(f, []byte("x"), 0o644))
	for _, dst := range []string{home, `Q:\`} {
		require.EqualError(t, Move(f, dst, true), guardMsg)
		require.EqualError(t, Copy(f, dst, true), guardMsg)
	}
	// moving the home folder itself or a drive root away is refused
	require.EqualError(t, Move(home, filepath.Join(d, "h2"), true), guardMsg)
	require.EqualError(t, Move(`Q:\`, filepath.Join(d, "q"), false), guardMsg)
	_, err := os.Stat(home)
	require.NoError(t, err)
	_, err = os.Stat(f)
	require.NoError(t, err)
}

func TestMoveDstAncestorOfSrc(t *testing.T) {
	d := t.TempDir()
	sub := filepath.Join(d, "a")
	require.NoError(t, os.MkdirAll(sub, 0o755))
	f := filepath.Join(sub, "f.txt")
	require.NoError(t, os.WriteFile(f, []byte("x"), 0o644))
	require.Error(t, Move(f, sub, true))
	require.Error(t, Copy(f, sub, true))
	require.Error(t, Move(sub, filepath.Join(sub, "in"), true))
	b, err := os.ReadFile(f)
	require.NoError(t, err)
	require.Equal(t, "x", string(b))
}

func TestWithReplaceRestoresOnFailure(t *testing.T) {
	d := filepath.Join(t.TempDir(), "dst")
	require.NoError(t, os.MkdirAll(d, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(d, "old.txt"), []byte("old"), 0o644))
	err := withReplace(d, true, func() error {
		require.NoError(t, os.MkdirAll(d, 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(d, "partial"), nil, 0o644))
		return os.ErrPermission
	})
	require.ErrorIs(t, err, os.ErrPermission)
	b, err := os.ReadFile(filepath.Join(d, "old.txt"))
	require.NoError(t, err)
	require.Equal(t, "old", string(b))
	_, err = os.Stat(filepath.Join(d, "partial"))
	require.True(t, os.IsNotExist(err))
	des, _ := os.ReadDir(filepath.Dir(d))
	require.Len(t, des, 1) // no backup left behind
}

func TestCopyOverwriteFailureKeepsOldDest(t *testing.T) {
	d := t.TempDir()
	dst := filepath.Join(d, "dst.txt")
	require.NoError(t, os.WriteFile(dst, []byte("old"), 0o644))
	// source is a dir whose child is a dangling-unreadable entry: use a missing source
	require.Error(t, Copy(filepath.Join(d, "missing"), dst, true))
	b, _ := os.ReadFile(dst)
	require.Equal(t, "old", string(b))
}

func TestMoveRenameFailureNotCrossDevice(t *testing.T) {
	require.False(t, isCrossDevice(os.ErrPermission))
	require.False(t, isCrossDevice(&os.LinkError{Op: "rename", Err: syscall.Errno(5)}))
	require.True(t, isCrossDevice(&os.LinkError{Op: "rename", Err: crossDevErrno}))
}

func TestMoveCrossDeviceSourceDeleteFailureKeepsDest(t *testing.T) {
	oldRename, oldRemove := renameFn, removeAllFn
	t.Cleanup(func() { renameFn, removeAllFn = oldRename, oldRemove })
	renameFn = func(a, b string) error {
		return &os.LinkError{Op: "rename", Old: a, New: b, Err: crossDevErrno}
	}
	removeAllFn = func(string) error { return os.ErrPermission }

	d := t.TempDir()
	src, dst := filepath.Join(d, "src"), filepath.Join(d, "dst")
	require.NoError(t, os.MkdirAll(src, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(src, "f"), []byte("new"), 0o644))
	require.NoError(t, os.MkdirAll(dst, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dst, "old"), []byte("old"), 0o644))

	require.ErrorIs(t, Move(src, dst, true), os.ErrPermission)
	b, err := os.ReadFile(filepath.Join(dst, "f"))
	require.NoError(t, err)
	require.Equal(t, "new", string(b))
	_, err = os.Stat(filepath.Join(dst, "old"))
	require.True(t, os.IsNotExist(err))
	_, err = os.Stat(filepath.Join(src, "f"))
	require.NoError(t, err)
}
