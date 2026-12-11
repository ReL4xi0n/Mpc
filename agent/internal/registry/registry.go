// Package registry is the single tool table shared by the MCP server and the REST API.
package registry

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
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
	if err := checkArgs(spec.InputSchema, args); err != nil {
		return fail(err)
	}
	res, err := safeHandle(ctx, spec, args)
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

// safeHandle runs the handler, converting a panic into an error.
func safeHandle(ctx context.Context, spec ToolSpec, args json.RawMessage) (res any, err error) {
	defer func() {
		if p := recover(); p != nil {
			res, err = nil, fmt.Errorf("internal error: %v", p)
		}
	}()
	return spec.Handler(ctx, args)
}

// checkArgs enforces the tool schema's "required" list and additionalProperties:false.
// Explicit empty values satisfy "required"; tools validate their own semantics.
func checkArgs(schema, args json.RawMessage) error {
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(args, &obj); err != nil {
		return fmt.Errorf("invalid arguments: %v", err)
	}
	if len(schema) == 0 {
		return nil
	}
	var sc struct {
		Properties map[string]json.RawMessage `json:"properties"`
		Required   []string                   `json:"required"`
	}
	if err := json.Unmarshal(schema, &sc); err != nil {
		return nil
	}
	for _, name := range sc.Required {
		if _, ok := obj[name]; !ok {
			return fmt.Errorf("invalid arguments: missing required %q", name)
		}
	}
	var unknown []string
	for k := range obj {
		if _, ok := sc.Properties[k]; !ok {
			unknown = append(unknown, k)
		}
	}
	if len(unknown) > 0 {
		sort.Strings(unknown)
		return fmt.Errorf("invalid arguments: unknown argument %q", unknown[0])
	}
	return nil
}
