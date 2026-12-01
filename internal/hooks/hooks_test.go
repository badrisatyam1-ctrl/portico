package hooks

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
)

func TestBailStopsAtFirstDecision(t *testing.T) {
	b := New()
	var calls int
	b.On(Entitle, "a", 10, func(context.Context, any) (any, error) { calls++; return nil, nil })
	b.On(Entitle, "b", 20, func(context.Context, any) (any, error) { calls++; return "deny", nil })
	b.On(Entitle, "c", 30, func(context.Context, any) (any, error) { calls++; return "late", nil })
	v, err := b.Bail(context.Background(), Entitle, nil)
	if err != nil || v != "deny" || calls != 2 {
		t.Fatalf("got %v %v calls=%d", v, err, calls)
	}
}

func TestSerialStopsOnError(t *testing.T) {
	b := New()
	boom := errors.New("over quota")
	ran := 0
	b.On(QuotaReserve, "a", 0, func(context.Context, any) (any, error) { ran++; return nil, boom })
	b.On(QuotaReserve, "b", 1, func(context.Context, any) (any, error) { ran++; return nil, nil })
	if err := b.Serial(context.Background(), QuotaReserve, nil); !errors.Is(err, boom) || ran != 1 {
		t.Fatalf("err=%v ran=%d", err, ran)
	}
}

func TestWaterfallOrderAndDisposer(t *testing.T) {
	b := New()
	b.Wrap(RequestTransform, "outer", 0, func(ctx context.Context, p any, next Next) (any, error) {
		v, err := next(ctx, p.(string)+"o")
		return v.(string) + "O", err
	})
	dispose := b.Wrap(RequestTransform, "inner", 1, func(ctx context.Context, p any, next Next) (any, error) {
		v, err := next(ctx, p.(string)+"i")
		return v.(string) + "I", err
	})
	final := func(_ context.Context, p any) (any, error) { return p.(string) + "|", nil }
	v, _ := b.Waterfall(context.Background(), RequestTransform, "", final)
	if v != "oi|IO" {
		t.Fatalf("got %q", v)
	}
	dispose()
	v, _ = b.Waterfall(context.Background(), RequestTransform, "", final)
	if v != "o|O" {
		t.Fatalf("after dispose got %q", v)
	}
}

func TestEmitRunsInBackground(t *testing.T) {
	b := New()
	var n atomic.Int32
	for i := 0; i < 3; i++ {
		b.On(MeterRecord, "m", i, func(context.Context, any) (any, error) { n.Add(1); return nil, nil })
	}
	b.Emit(context.Background(), MeterRecord, nil)
	b.Wait()
	if n.Load() != 3 {
		t.Fatalf("got %d", n.Load())
	}
}

func TestWrongModePanics(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("expected panic")
		}
	}()
	New().On(RequestTransform, "x", 0, func(context.Context, any) (any, error) { return nil, nil })
}
