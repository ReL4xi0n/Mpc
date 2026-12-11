package tools

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// injectable for tests
var (
	renameFn    = os.Rename
	removeAllFn = os.RemoveAll
)

var errDestExists = errors.New("destination exists")

// WriteFile writes content (encoding "utf-8" or "base64"), creating parent
// directories, and returns the number of bytes written.
func WriteFile(path, content, encoding string) (int64, error) {
	p, err := ExpandPath(path)
	if err != nil {
		return 0, err
	}
	var data []byte
	switch encoding {
	case "", "utf-8":
		data = []byte(content)
	case "base64":
		data, err = base64.StdEncoding.DecodeString(content)
		if err != nil {
			return 0, fmt.Errorf("invalid base64 content: %w", err)
		}
	default:
		return 0, fmt.Errorf("unsupported encoding %q (use utf-8 or base64)", encoding)
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return 0, err
	}
	if err := os.WriteFile(p, data, 0o644); err != nil {
		return 0, err
	}
	return int64(len(data)), nil
}

// EditFile replaces oldText by newText and returns the replacement count.
func EditFile(path, oldText, newText string, replaceAll bool) (int, error) {
	p, err := ExpandPath(path)
	if err != nil {
		return 0, err
	}
	if oldText == "" {
		return 0, errors.New("old_text must not be empty")
	}
	data, err := os.ReadFile(p)
	if err != nil {
		return 0, err
	}
	old := []byte(oldText)
	n := bytes.Count(data, old)
	if n == 0 {
		return 0, errors.New("old_text not found")
	}
	if n > 1 && !replaceAll {
		return 0, fmt.Errorf("old_text occurs %d times; pass replace_all", n)
	}
	mode := os.FileMode(0o644)
	if fi, err := os.Stat(p); err == nil {
		mode = fi.Mode().Perm()
	}
	out := bytes.Replace(data, old, []byte(newText), -1)
	if err := os.WriteFile(p, out, mode); err != nil {
		return 0, err
	}
	return n, nil
}

// CreateDir creates a directory and any missing parents.
func CreateDir(path string) error {
	p, err := ExpandPath(path)
	if err != nil {
		return err
	}
	return os.MkdirAll(p, 0o755)
}

// protected reports whether p is a drive root or the user's home folder.
func protected(p string) error {
	if filepath.Dir(p) == p {
		return errGuard
	}
	if home, err := os.UserHomeDir(); err == nil && strings.EqualFold(filepath.Clean(home), p) {
		return errGuard
	}
	return nil
}

func inside(parent, child string) bool {
	rel, err := filepath.Rel(parent, child)
	return err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// checkTransfer validates a move/copy before any filesystem access.
func checkTransfer(s, d string, isMove bool) error {
	if strings.EqualFold(s, d) {
		return errors.New("source and destination are the same")
	}
	if err := protected(d); err != nil {
		return err
	}
	if isMove {
		if err := protected(s); err != nil {
			return err
		}
	}
	if inside(s, d) {
		return errors.New("cannot move or copy a directory into itself")
	}
	if inside(d, s) {
		return errors.New("destination is an ancestor of the source")
	}
	return nil
}

// withReplace runs op to create d. An existing d is renamed aside first and
// restored if op fails, so a failed overwrite never loses the old destination.
func withReplace(d string, overwrite bool, op func() error) error {
	backup := ""
	if _, err := os.Lstat(d); err == nil {
		if !overwrite {
			return errDestExists
		}
		backup = fmt.Sprintf("%s.mpc-old-%d", d, time.Now().UnixNano())
		if err := os.Rename(d, backup); err != nil {
			return err
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	err := os.MkdirAll(filepath.Dir(d), 0o755)
	if err == nil {
		err = op()
	}
	if err != nil {
		_ = os.RemoveAll(d)
		if backup != "" {
			_ = os.Rename(backup, d)
		}
		return err
	}
	if backup != "" {
		_ = os.RemoveAll(backup)
	}
	return nil
}

// Move renames src to dst, falling back to copy+delete only across volumes.
func Move(src, dst string, overwrite bool) error {
	s, d, err := expandTwo(src, dst)
	if err != nil {
		return err
	}
	if err := checkTransfer(s, d, true); err != nil {
		return err
	}
	if _, err := os.Lstat(s); err != nil {
		return err
	}
	crossed := false
	err = withReplace(d, overwrite, func() error {
		err := renameFn(s, d)
		if err == nil || !isCrossDevice(err) {
			return err
		}
		crossed = true
		return copyTree(s, d)
	})
	if err != nil {
		return err
	}
	if crossed {
		// the copy is committed; a failure here must never roll back d
		return removeAllFn(s)
	}
	return nil
}

// Copy copies a file or, recursively, a directory.
func Copy(src, dst string, overwrite bool) error {
	s, d, err := expandTwo(src, dst)
	if err != nil {
		return err
	}
	if err := checkTransfer(s, d, false); err != nil {
		return err
	}
	if _, err := os.Lstat(s); err != nil {
		return err
	}
	return withReplace(d, overwrite, func() error { return copyTree(s, d) })
}

func expandTwo(a, b string) (string, string, error) {
	x, err := ExpandPath(a)
	if err != nil {
		return "", "", err
	}
	y, err := ExpandPath(b)
	if err != nil {
		return "", "", err
	}
	return x, y, nil
}

func copyTree(src, dst string) error {
	fi, err := os.Lstat(src)
	if err != nil {
		return err
	}
	switch {
	case fi.Mode()&os.ModeSymlink != 0:
		target, err := os.Readlink(src)
		if err != nil {
			return err
		}
		return os.Symlink(target, dst)
	case fi.IsDir():
		if err := os.MkdirAll(dst, fi.Mode().Perm()|0o700); err != nil {
			return err
		}
		des, err := os.ReadDir(src)
		if err != nil {
			return err
		}
		for _, de := range des {
			if err := copyTree(filepath.Join(src, de.Name()), filepath.Join(dst, de.Name())); err != nil {
				return err
			}
		}
		return nil
	default:
		return copyFile(src, dst, fi.Mode().Perm())
	}
}

func copyFile(src, dst string, mode os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// Delete removes a file or directory. It always refuses a drive root or the
// user's home folder; the guard runs before any filesystem operation.
func Delete(path string, recursive bool) error {
	p, err := ExpandPath(path)
	if err != nil {
		return err
	}
	if err := protected(p); err != nil {
		return err
	}
	fi, err := os.Lstat(p)
	if err != nil {
		return err
	}
	if fi.IsDir() {
		if !recursive {
			des, err := os.ReadDir(p)
			if err != nil {
				return err
			}
			if len(des) > 0 {
				return errors.New("directory not empty; pass recursive")
			}
		}
		return os.RemoveAll(p)
	}
	return os.Remove(p)
}

var errGuard = errors.New("refusing to delete a drive root or the home folder")
