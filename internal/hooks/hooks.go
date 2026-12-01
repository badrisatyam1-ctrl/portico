// Package hooks is Portico's in-process extension bus. Every event has a
// dispatch mode that is part of its contract, and every registration returns
// a disposer so a plugin can be removed without a restart.
package hooks

import (
	"context"
	"sort"
	"sync"
)

// Mode is how listeners of an event are called.
type Mode int

const (
	// Emit calls every listener asynchronously; nothing is returned.
	Emit Mode = iota
	// Serial calls listeners in order and waits for each.
	Serial
	// Bail calls listeners in order until one returns a non-nil decision.
	Bail
	// Waterfall wraps listeners around each other like middleware.
	Waterfall
)

func (m Mode) String() string {
	return [...]string{"emit", "serial", "bail", "waterfall"}[m]
}

// Event names used by the gateway. Modes are fixed in Modes below.
const (
	Authenticate      = "request/authenticate"
	Entitle           = "capability/entitle"
	QuotaReserve      = "quota/reserve"
	RequestTransform  = "request/transform"
	VendorSelect      = "vendor/select"
	ResponseTransform = "response/transform"
	MeterRecord       = "meter/record"
)

// Modes is the public contract: which mode each event is dispatched in.
var Modes = map[string]Mode{
	Authenticate:      Bail,
	Entitle:           Bail,
	QuotaReserve:      Serial,
	RequestTransform:  Waterfall,
	VendorSelect:      Serial,
	ResponseTransform: Waterfall,
	MeterRecord:       Emit,
}

// Listener handles an event. For Bail it returns a decision (nil = pass).
// For Serial it may return an error to stop. For Emit the result is ignored.
type Listener func(ctx context.Context, payload any) (any, error)

// Next calls the rest of a waterfall chain.
type Next func(ctx context.Context, payload any) (any, error)

// Wrapper is a waterfall listener.
type Wrapper func(ctx context.Context, payload any, next Next) (any, error)

type entry struct {
	id       int
	owner    string
	priority int
	fn       Listener
	wrap     Wrapper
}

// Bus holds listeners by event.
type Bus struct {
	mu     sync.RWMutex
	next   int
	events map[string][]entry
	wg     sync.WaitGroup
}

// New returns an empty bus.
func New() *Bus { return &Bus{events: map[string][]entry{}} }

// Disposer removes a registration.
type Disposer func()

func (b *Bus) add(event string, e entry) Disposer {
	b.mu.Lock()
	b.next++
	e.id = b.next
	list := append(b.events[event], e)
	sort.SliceStable(list, func(i, j int) bool { return list[i].priority < list[j].priority })
	b.events[event] = list
	b.mu.Unlock()
	return func() {
		b.mu.Lock()
		defer b.mu.Unlock()
		cur := b.events[event]
		for i, x := range cur {
			if x.id == e.id {
				b.events[event] = append(cur[:i:i], cur[i+1:]...)
				return
			}
		}
	}
}

// On registers a listener for an Emit, Serial or Bail event. Lower priority runs first.
func (b *Bus) On(event, owner string, priority int, fn Listener) Disposer {
	if Modes[event] == Waterfall {
		panic("hooks: use Wrap for waterfall event " + event)
	}
	return b.add(event, entry{owner: owner, priority: priority, fn: fn})
}

// Wrap registers a waterfall listener.
func (b *Bus) Wrap(event, owner string, priority int, fn Wrapper) Disposer {
	if Modes[event] != Waterfall {
		panic("hooks: Wrap on non-waterfall event " + event)
	}
	return b.add(event, entry{owner: owner, priority: priority, wrap: fn})
}

func (b *Bus) list(event string) []entry {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return append([]entry(nil), b.events[event]...)
}

// Emit dispatches an Emit event; listeners run in the background.
func (b *Bus) Emit(ctx context.Context, event string, payload any) {
	for _, e := range b.list(event) {
		b.wg.Add(1)
		go func(fn Listener) {
			defer b.wg.Done()
			_, _ = fn(context.WithoutCancel(ctx), payload)
		}(e.fn)
	}
}

// Wait blocks until background Emit listeners finish (used in tests and shutdown).
func (b *Bus) Wait() { b.wg.Wait() }

// Serial dispatches in order; the first error stops and is returned.
func (b *Bus) Serial(ctx context.Context, event string, payload any) error {
	for _, e := range b.list(event) {
		if _, err := e.fn(ctx, payload); err != nil {
			return err
		}
	}
	return nil
}

// Bail dispatches in order until a listener returns a non-nil decision.
func (b *Bus) Bail(ctx context.Context, event string, payload any) (any, error) {
	for _, e := range b.list(event) {
		v, err := e.fn(ctx, payload)
		if err != nil || v != nil {
			return v, err
		}
	}
	return nil, nil
}

// Waterfall runs wrappers around final.
func (b *Bus) Waterfall(ctx context.Context, event string, payload any, final Next) (any, error) {
	list := b.list(event)
	var call func(i int) Next
	call = func(i int) Next {
		if i == len(list) {
			return final
		}
		return func(ctx context.Context, p any) (any, error) {
			return list[i].wrap(ctx, p, call(i+1))
		}
	}
	return call(0)(ctx, payload)
}

// Registered lists events with the owners registered on them, for introspection.
func (b *Bus) Registered() map[string][]string {
	b.mu.RLock()
	defer b.mu.RUnlock()
	out := map[string][]string{}
	for ev, list := range b.events {
		for _, e := range list {
			out[ev] = append(out[ev], e.owner)
		}
	}
	return out
}
