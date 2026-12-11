package tools

import (
	"bufio"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

const (
	defaultSearchMax  = 200
	maxSearchFileSize = 5 << 20
	maxMatchText      = 300
	maxSearchLine     = 1 << 20
)

// Match is one matching line of a content search.
type Match struct {
	Path string `json:"path"`
	Line int    `json:"line"`
	Text string `json:"text"`
}

// walkSearch walks root, skipping unreadable entries silently. Only a failure
// on root itself and context cancellation are reported.
func walkSearch(ctx context.Context, root string, fn func(path string, d fs.DirEntry) (stop bool, err error)) error {
	root, err := ExpandPath(root)
	if err != nil {
		return err
	}
	return filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if cerr := ctx.Err(); cerr != nil {
			return cerr
		}
		if err != nil {
			if path == root {
				return err
			}
			if d != nil && d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		stop, err := fn(path, d)
		if err != nil {
			return err
		}
		if stop {
			return fs.SkipAll
		}
		return nil
	})
}

// SearchFiles finds files and directories whose base name matches the glob
// pattern (filepath.Match syntax, case-insensitive with Turkish I/İ/ı/i folding).
func SearchFiles(ctx context.Context, root, pattern string, maxResults int) ([]string, bool, error) {
	if maxResults <= 0 {
		maxResults = defaultSearchMax
	}
	pat := foldCase(pattern)
	if _, err := filepath.Match(pat, ""); err != nil {
		return nil, false, err
	}
	out := []string{}
	truncated := false
	err := walkSearch(ctx, root, func(path string, d fs.DirEntry) (bool, error) {
		if ok, _ := filepath.Match(pat, foldCase(d.Name())); !ok {
			return false, nil
		}
		if len(out) >= maxResults {
			truncated = true
			return true, nil
		}
		out = append(out, path)
		return false, nil
	})
	if errors.Is(err, context.DeadlineExceeded) {
		return out, true, nil // deadline: partial results
	}
	if err != nil {
		return nil, false, err
	}
	return out, truncated, nil
}

// SearchContent finds lines containing query in text files under root.
// nameGlob (optional) filters by base name, case-insensitively (as SearchFiles). Binary files
// and files over 5 MiB are skipped.
func SearchContent(ctx context.Context, root, query, nameGlob string, caseSensitive bool, maxResults int) ([]Match, bool, error) {
	if maxResults <= 0 {
		maxResults = defaultSearchMax
	}
	glob := foldCase(nameGlob)
	if glob != "" {
		if _, err := filepath.Match(glob, ""); err != nil {
			return nil, false, err
		}
	}
	needle := query
	if !caseSensitive {
		needle = foldCase(query)
	}
	out := []Match{}
	truncated := false
	err := walkSearch(ctx, root, func(path string, d fs.DirEntry) (bool, error) {
		if !d.Type().IsRegular() {
			return false, nil
		}
		if glob != "" {
			if ok, _ := filepath.Match(glob, foldCase(d.Name())); !ok {
				return false, nil
			}
		}
		return searchFile(ctx, path, needle, caseSensitive, maxResults, &out, &truncated)
	})
	if errors.Is(err, context.DeadlineExceeded) {
		return out, true, nil // deadline: partial results
	}
	if err != nil {
		return nil, false, err
	}
	return out, truncated, nil
}

func searchFile(ctx context.Context, path, needle string, caseSensitive bool, max int, out *[]Match, truncated *bool) (bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return false, nil
	}
	defer f.Close()
	if fi, err := f.Stat(); err != nil || fi.Size() > maxSearchFileSize {
		return false, nil
	}
	br := bufio.NewReaderSize(f, 64<<10)
	head, err := br.Peek(sniffSize)
	if err != nil && err != io.EOF && err != bufio.ErrBufferFull {
		return false, nil
	}
	if looksBinary(head, len(head) < sniffSize) {
		return false, nil
	}
	sc := bufio.NewScanner(br)
	sc.Buffer(make([]byte, 0, 64<<10), maxSearchLine)
	for n := 1; sc.Scan(); n++ {
		if n%1024 == 0 {
			if err := ctx.Err(); err != nil {
				return false, err
			}
		}
		line := sc.Text()
		hay := line
		if !caseSensitive {
			hay = foldCase(line)
		}
		if !strings.Contains(hay, needle) {
			continue
		}
		if len(*out) >= max {
			*truncated = true
			return true, nil
		}
		*out = append(*out, Match{Path: path, Line: n, Text: trimText(line)})
	}
	return false, nil // read errors / over-long lines: skip the rest of this file
}

var turkishFold = strings.NewReplacer(
	"\u0131", "i", "i\u0307", "i",
	"ç", "c", "ğ", "g", "ö", "o", "ş", "s", "ü", "u",
)

// foldCase lowercases s and additionally folds Turkish dotless i (ı) and
// dotted capital İ (lowered by Go to i + U+0307) to plain i, so that "I"/"İ"/"ı"/"i"
// all match each other in case-insensitive search ("ÇALIŞMA" finds "çalışma"). The
// other Turkish letters fold to their ASCII base (ç→c, ğ→g, ö→o, ş→s, ü→u), so a
// query typed without Turkish characters still matches ("ISIK" finds "ışık").
func foldCase(s string) string {
	return turkishFold.Replace(strings.ToLower(s))
}

func trimText(s string) string {
	if len(s) <= maxMatchText {
		return s
	}
	n := 0
	for i := range s {
		if n == maxMatchText {
			return s[:i]
		}
		n++
	}
	return s
}
