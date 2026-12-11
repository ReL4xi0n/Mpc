// Package activity records tool calls to a daily JSONL file and an in-memory ring.
package activity

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"time"
)

const ringSize = 500

// Entry is one tool call. Target is a short subject (path, command prefix); never file content.
type Entry struct {
	Time       time.Time `json:"time"`
	Tool       string    `json:"tool"`
	Target     string    `json:"target"`
	Via        string    `json:"via"`
	OK         bool      `json:"ok"`
	Error      string    `json:"error,omitempty"`
	DurationMs int64     `json:"duration_ms"`
}

type Log struct {
	dir  string
	mu   sync.Mutex
	ring []Entry
	subs map[int]chan Entry
	next int
}

// Open creates dir if missing and returns a Log appending to dir/activity-YYYY-MM-DD.jsonl.
func Open(dir string) (*Log, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	return &Log{dir: dir, subs: map[int]chan Entry{}}, nil
}

// Record stores e (filling Time if zero), appends it to the day file and notifies subscribers.
func (l *Log) Record(e Entry) {
	if e.Time.IsZero() {
		e.Time = time.Now()
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.ring = append(l.ring, e)
	if len(l.ring) > ringSize {
		l.ring = append([]Entry(nil), l.ring[len(l.ring)-ringSize:]...)
	}
	if b, err := json.Marshal(e); err == nil {
		name := filepath.Join(l.dir, "activity-"+e.Time.Format("2006-01-02")+".jsonl")
		if f, err := os.OpenFile(name, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644); err == nil {
			_, _ = f.Write(append(b, '\n'))
			_ = f.Close()
		}
	}
	for _, ch := range l.subs {
		select {
		case ch <- e:
		default: // slow subscriber: drop
		}
	}
}

// Recent returns up to the last n entries, oldest first.
func (l *Log) Recent(n int) []Entry {
	l.mu.Lock()
	defer l.mu.Unlock()
	if n < 0 || n > len(l.ring) {
		n = len(l.ring)
	}
	return append([]Entry(nil), l.ring[len(l.ring)-n:]...)
}

// Subscribe returns a channel of new entries and a cancel func that closes it.
func (l *Log) Subscribe() (<-chan Entry, func()) {
	l.mu.Lock()
	defer l.mu.Unlock()
	id := l.next
	l.next++
	ch := make(chan Entry, 64)
	l.subs[id] = ch
	var once sync.Once
	return ch, func() {
		once.Do(func() {
			l.mu.Lock()
			defer l.mu.Unlock()
			delete(l.subs, id)
			close(ch)
		})
	}
}
