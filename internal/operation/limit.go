// Package operation bounds concurrent work without unbounded admission queues.
package operation

import (
	"context"
	"errors"
	"sync/atomic"
)

var ErrOverloaded = errors.New("concurrent operation limit reached")
var ErrStopping = errors.New("service is stopping")

type Limit struct {
	slots   chan struct{}
	active  atomic.Int64
	waiting atomic.Int64
}

func NewLimit(capacity int) *Limit {
	if capacity < 1 {
		panic("operation capacity must be positive")
	}
	return &Limit{slots: make(chan struct{}, capacity)}
}

// TryAcquire rejects excess incoming work immediately, without queuing it.
func (l *Limit) TryAcquire(ctx context.Context) (func(), error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	select {
	case l.slots <- struct{}{}:
		l.active.Add(1)
		return l.release, nil
	default:
		return nil, ErrOverloaded
	}
}

// Acquire is for dependency calls from already admitted operations. The number
// of callers is bounded by ingress limits, and waiting uses the same deadline.
func (l *Limit) Acquire(ctx context.Context) (func(), error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	l.waiting.Add(1)
	defer l.waiting.Add(-1)
	select {
	case l.slots <- struct{}{}:
		if err := ctx.Err(); err != nil {
			<-l.slots
			return nil, err
		}
		l.active.Add(1)
		return l.release, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (l *Limit) release()       { l.active.Add(-1); <-l.slots }
func (l *Limit) Active() int64  { return l.active.Load() }
func (l *Limit) Waiting() int64 { return l.waiting.Load() }

type Lifecycle struct{ stopping atomic.Bool }

func (s *Lifecycle) Stop() { s.stopping.Store(true) }
func (s *Lifecycle) Check() error {
	if s.stopping.Load() {
		return ErrStopping
	}
	return nil
}
