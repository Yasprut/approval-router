package cache

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestCoalescingCancellationAndEviction(t *testing.T) {
	c := New[string, int](2, 2)
	var loads atomic.Int32
	entered, release := make(chan struct{}), make(chan struct{})
	load := func(context.Context) (int, int64, error) { loads.Add(1); close(entered); <-release; return 7, 1, nil }
	done := make(chan error, 1)
	go func() { _, err := c.Get(context.Background(), "a", load); done <- err }()
	<-entered
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := c.Get(ctx, "a", load); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			v, err := c.Get(context.Background(), "a", load)
			if err != nil || v != 7 {
				t.Errorf("%d %v", v, err)
			}
		}()
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	wg.Wait()
	if loads.Load() != 1 {
		t.Fatal(loads.Load())
	}
	for _, key := range []string{"b", "c"} {
		c.Get(context.Background(), key, func(context.Context) (int, int64, error) { return 1, 1, nil })
	}
	c.Get(context.Background(), "a", func(context.Context) (int, int64, error) { loads.Add(1); return 8, 1, nil })
	if loads.Load() != 2 || c.weight != 2 || c.order.Len() != 2 {
		t.Fatal("eviction failed")
	}
}
func TestFailedLeaderDoesNotPoisonWaiters(t *testing.T) {
	c := New[string, int](1, 1)
	ctx, cancel := context.WithCancel(context.Background())
	entered := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		_, err := c.Get(ctx, "a", func(ctx context.Context) (int, int64, error) { close(entered); <-ctx.Done(); return 0, 0, ctx.Err() })
		done <- err
	}()
	<-entered
	live, stop := context.WithTimeout(context.Background(), time.Second)
	defer stop()
	cancel()
	v, err := c.Get(live, "a", func(context.Context) (int, int64, error) { return 9, 1, nil })
	if v != 9 || err != nil || !errors.Is(<-done, context.Canceled) {
		t.Fatal(v, err)
	}
}
func TestOversizedValuesNotRetained(t *testing.T) {
	c := New[int, int](2, 10)
	loads := 0
	for i := 0; i < 2; i++ {
		c.Get(context.Background(), 1, func(context.Context) (int, int64, error) { loads++; return 1, 11, nil })
	}
	if loads != 2 || c.weight != 0 {
		t.Fatal("oversized value cached")
	}
}
