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
	Name     string    `json:"name"`
	Type     string    `json:"type"` // "file" | "dir" | "symlink"
	Size     int64     `json:"size"`
	Modified time.Time `json:"modified"`
}

type ReadResult struct {
	Content    string `json:"content"`
	Encoding   string `json:"encoding"` // "utf-8" | "base64"
	TotalLines int    `json:"total_lines"`
	Truncated  bool   `json:"truncated"`
}

type Info struct {
	Path     string    `json:"path"`
	Type     string    `json:"type"`
	Size     int64     `json:"size"`
	Modified time.Time `json:"modified"`
	Created  time.Time `json:"created"`
	ReadOnly bool      `json:"read_only"`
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
	path, err := ExpandPath(path)
	if err != nil {
		return nil, err
	}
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
	path, err := ExpandPath(path)
	if err != nil {
		return Info{}, err
	}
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
	path, err := ExpandPath(path)
	if err != nil {
		return ReadResult{}, err
	}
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

// nextLine reads one line including its '\n', keeping at most keep bytes of
// it, while validating the whole line as UTF-8 in streaming fashion. ok is
// false once the input is exhausted.
func nextLine(br *bufio.Reader, keep int) (line []byte, ok, invalid bool, err error) {
	var carry []byte // incomplete rune at the end of the previous chunk
	for {
		chunk, e := br.ReadSlice('\n')
		if len(chunk) > 0 {
			ok = true
			if room := keep - len(line); room > 0 {
				c := chunk
				if len(c) > room {
					c = c[:room]
				}
				line = append(line, c...)
			}
			if !invalid {
				data := chunk
				if len(carry) > 0 {
					data = append(carry, chunk...)
					carry = nil
				}
				for i := 1; i < utf8.UTFMax && i <= len(data); i++ {
					if utf8.RuneStart(data[len(data)-i]) {
						if !utf8.FullRune(data[len(data)-i:]) {
							carry = append([]byte(nil), data[len(data)-i:]...)
							data = data[:len(data)-i]
						}
						break
					}
				}
				if !utf8.Valid(data) {
					invalid = true
				}
			}
		}
		if e == bufio.ErrBufferFull {
			continue
		}
		if len(carry) > 0 {
			invalid = true
		}
		if e == io.EOF {
			e = nil
		}
		return line, ok, invalid, e
	}
}

// readText streams lines; binary is true if invalid UTF-8 shows up anywhere
// in the file (the encoding decision never depends on offset/limit).
func readText(br *bufio.Reader, offset, limit int) (res ReadResult, binary bool, err error) {
	if offset < 1 {
		offset = 1
	}
	res.Encoding = "utf-8"
	var out []byte
	taken := 0
	done := false
	for {
		keep := 0
		if !done && res.TotalLines+1 >= offset {
			keep = MaxTextRead - len(out) + 1
		}
		line, ok, invalid, e := nextLine(br, keep)
		if e != nil {
			return res, false, e
		}
		if !ok {
			break
		}
		if invalid {
			return res, true, nil
		}
		res.TotalLines++
		if keep == 0 {
			continue
		}
		if room := keep - 1; len(line) > room {
			n := room
			for n > 0 && !utf8.RuneStart(line[n]) {
				n--
			}
			line = line[:n]
			res.Truncated = true
			done = true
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
