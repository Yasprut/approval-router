package operation

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestAdmissionDoesNotQueueAndDependencyWaitIsCancelled(t *testing.T) {
	l := NewLimit(1)
	release, err := l.TryAcquire(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := l.TryAcquire(context.Background()); !errors.Is(err, ErrOverloaded) {
		t.Fatalf("excess admitted: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if _, err := l.Acquire(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("wait did not stop: %v", err)
	}
	if l.Waiting() != 0 || l.Active() != 1 {
		t.Fatal("cancelled waiter retained a slot")
	}
	release()
	release, err = l.TryAcquire(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	release()
	if l.Active() != 0 {
		t.Fatal("slot leaked")
	}
}
