package tools

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"io"
	"os"
	"sort"
	"time"
	"unicode/utf8"
)

const (
	MaxTextRead   = 2 << 20
	MaxBinaryRead = 5 << 20
	sniffSize     = 8 << 10
)

type Entry struct {
	Name     string
	Type     string // "file" | "dir" | "symlink"
	Size     int64
	Modified time.Time
}

type ReadResult struct {
	Content    string
	Encoding   string // "utf-8" | "base64"
	TotalLines int
	Truncated  bool
}

type Info struct {
	Path     string
	Type     string
	Size     int64
	Modified time.Time
	Created  time.Time
	ReadOnly bool
}

func typeOf(m os.FileMode) string {
	switch {
	case m&os.ModeSymlink != 0:
		return "symlink"
	case m.IsDir():
		return "dir"
	default:
		return "file"
	}
}

// ListDir lists a directory: directories first, then by name.
func ListDir(path string) ([]Entry, error) {
	des, err := os.ReadDir(path)
	if err != nil {
		return nil, err
	}
	out := make([]Entry, 0, len(des))
	for _, de := range des {
		e := Entry{Name: de.Name(), Type: typeOf(de.Type())}
		if fi, err := de.Info(); err == nil {
			e.Size = fi.Size()
			e.Modified = fi.ModTime()
		}
		out = append(out, e)
	}
	sort.SliceStable(out, func(i, j int) bool {
		di, dj := out[i].Type == "dir", out[j].Type == "dir"
		if di != dj {
			return di
		}
		return out[i].Name < out[j].Name
	})
	return out, nil
}

// FileInfo describes a file without following a final symlink.
func FileInfo(path string) (Info, error) {
	fi, err := os.Lstat(path)
	if err != nil {
		return Info{}, err
	}
	return Info{
		Path:     path,
		Type:     typeOf(fi.Mode()),
		Size:     fi.Size(),
		Modified: fi.ModTime(),
		Created:  createdTime(fi),
		ReadOnly: fi.Mode().Perm()&0o200 == 0,
	}, nil
}

// looksBinary reports a NUL byte or invalid UTF-8 in a sniffed prefix.
func looksBinary(b []byte, atEOF bool) bool {
	if bytes.IndexByte(b, 0) >= 0 {
		return true
	}
	if !atEOF {
		// the prefix may end in the middle of a multi-byte rune
		for i := 0; i < utf8.UTFMax-1 && len(b) > 0 && !utf8.Valid(b); i++ {
			b = b[:len(b)-1]
		}
	}
	return !utf8.Valid(b)
}

// ReadFile reads a file. Text is returned in lines [offset, offset+limit)
// (offset 1-based, limit 0 = to the end) capped at MaxTextRead; binary files
// are returned base64-encoded capped at MaxBinaryRead.
func ReadFile(path string, offset, limit int) (ReadResult, error) {
	f, err := os.Open(path)
	if err != nil {
		return ReadResult{}, err
	}
	defer f.Close()
	if fi, err := f.Stat(); err == nil && fi.IsDir() {
		return ReadResult{}, &os.PathError{Op: "read", Path: path, Err: os.ErrInvalid}
	}
	br := bufio.NewReaderSize(f, 64<<10)
	head, err := br.Peek(sniffSize)
	if err != nil && err != io.EOF && err != bufio.ErrBufferFull {
		return ReadResult{}, err
	}
	if looksBinary(head, len(head) < sniffSize) {
		return readBinary(br)
	}
	res, binary, err := readText(br, offset, limit)
	if err != nil {
		return ReadResult{}, err
	}
	if binary {
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			return ReadResult{}, err
		}
		return readBinary(bufio.NewReader(f))
	}
	return res, nil
}

func readBinary(r io.Reader) (ReadResult, error) {
	data, err := io.ReadAll(io.LimitReader(r, MaxBinaryRead+1))
	if err != nil {
		return ReadResult{}, err
	}
	trunc := len(data) > MaxBinaryRead
	if trunc {
		data = data[:MaxBinaryRead]
	}
	return ReadResult{Content: base64.StdEncoding.EncodeToString(data), Encoding: "base64", Truncated: trunc}, nil
}

// nextLine returns one line including its '\n', keeping at most keep bytes
// of it. ok is false once the input is exhausted.
func nextLine(br *bufio.Reader, keep int) (line []byte, ok bool, err error) {
	for {
		chunk, e := br.ReadSlice('\n')
		if len(chunk) > 0 {
			ok = true
			if room := keep - len(line); room > 0 {
				if len(chunk) > room {
					chunk = chunk[:room]
				}
				line = append(line, chunk...)
			}
		}
		if e == bufio.ErrBufferFull {
			continue
		}
		if e == io.EOF {
			e = nil
		}
		return line, ok, e
	}
}

// readText streams lines; binary is true if invalid UTF-8 shows up later in the file.
func readText(br *bufio.Reader, offset, limit int) (res ReadResult, binary bool, err error) {
	if offset < 1 {
		offset = 1
	}
	res.Encoding = "utf-8"
	var out []byte
	taken := 0
	done := false
	for {
		line, ok, e := nextLine(br, MaxTextRead+utf8.UTFMax)
		if e != nil {
			return res, false, e
		}
		if !ok {
			break
		}
		res.TotalLines++
		if done || res.TotalLines < offset {
			continue
		}
		if room := MaxTextRead - len(out); len(line) > room {
			line = line[:room]
			for len(line) > 0 && !utf8.Valid(line) {
				line = line[:len(line)-1]
			}
			res.Truncated = true
			done = true
		}
		if !utf8.Valid(line) {
			return res, true, nil
		}
		out = append(out, line...)
		taken++
		if limit > 0 && taken >= limit {
			done = true
		}
	}
	res.Content = string(out)
	return res, false, nil
}
