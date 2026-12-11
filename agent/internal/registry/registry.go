// Package registry is the single tool table shared by the MCP server and the REST API.
package registry

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"mpc/internal/activity"
)

var (
	ErrUnknownTool = errors.New("unknown tool")
	ErrPaused      = errors.New("Mpc is paused by the PC owner")
)

const maxTarget = 200

type ToolSpec struct {
	Name        string
	Description string
	InputSchema json.RawMessage
	Handler     func(ctx context.Context, args json.RawMessage) (any, error)
	// Target returns a short subject for the activity log (never file content). May be nil.
	Target func(args json.RawMessage) string
}

type Registry struct {
	log    *activity.Log
	mu     sync.RWMutex
	tools  map[string]ToolSpec
	order  []string
	paused atomic.Bool
}

func New(log *activity.Log) *Registry {
	return &Registry{log: log, tools: map[string]ToolSpec{}}
}

func (r *Registry) Add(s ToolSpec) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.tools[s.Name]; !ok {
		r.order = append(r.order, s.Name)
	}
	r.tools[s.Name] = s
}

func (r *Registry) List() []ToolSpec {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]ToolSpec, 0, len(r.order))
	for _, n := range r.order {
		out = append(out, r.tools[n])
	}
	return out
}

func (r *Registry) SetPaused(p bool) { r.paused.Store(p) }
func (r *Registry) Paused() bool     { return r.paused.Load() }

type viaKey struct{}

// WithVia tags ctx with the transport ("mcp" | "rest") for activity logging.
func WithVia(ctx context.Context, via string) context.Context {
	return context.WithValue(ctx, viaKey{}, via)
}

func viaOf(ctx context.Context) string {
	v, _ := ctx.Value(viaKey{}).(string)
	return v
}

func truncate(s string) string {
	rs := []rune(s)
	if len(rs) > maxTarget {
		return string(rs[:maxTarget])
	}
	return s
}

func (r *Registry) record(e activity.Entry) {
	if r.log != nil {
		r.log.Record(e)
	}
}

// Call runs a tool and records it in the activity log.
func (r *Registry) Call(ctx context.Context, name string, args json.RawMessage) (any, error) {
	start := time.Now()
	via := viaOf(ctx)
	r.mu.RLock()
	spec, ok := r.tools[name]
	r.mu.RUnlock()
	target := ""
	if ok && spec.Target != nil {
		target = truncate(safeTarget(spec.Target, args))
	}
	fail := func(err error) (any, error) {
		r.record(activity.Entry{Time: start, Tool: name, Target: target, Via: via, Error: err.Error(), DurationMs: time.Since(start).Milliseconds()})
		return nil, err
	}
	if !ok {
		return fail(fmt.Errorf("%w: %s", ErrUnknownTool, name))
	}
	if r.Paused() {
		return fail(ErrPaused)
	}
	if len(args) == 0 {
		args = json.RawMessage(`{}`)
	}
	if !json.Valid(args) {
		return fail(errors.New("invalid arguments: not valid JSON"))
	}
	res, err := spec.Handler(ctx, args)
	if err != nil {
		return fail(err)
	}
	r.record(activity.Entry{Time: start, Tool: name, Target: target, Via: via, OK: true, DurationMs: time.Since(start).Milliseconds()})
	return res, nil
}

func safeTarget(f func(json.RawMessage) string, args json.RawMessage) (s string) {
	defer func() {
		if recover() != nil {
			s = ""
		}
	}()
	return f(args)
}
