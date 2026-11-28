// Package cache holds bounded immutable values. Eviction drops only the cache
// reference; callers already using a value may finish with it.
package cache

import (
	"container/list"
	"context"
	"sync"
)

type entry[K comparable, V any] struct {
	key    K
	value  V
	weight int64
}
type flight struct{ done chan struct{} }
type Cache[K comparable, V any] struct {
	mu                sync.Mutex
	maxEntries        int
	maxWeight, weight int64
	values            map[K]*list.Element
	order             *list.List
	loading           map[K]*flight
}

func New[K comparable, V any](entries int, weight int64) *Cache[K, V] {
	if entries < 1 || weight < 1 {
		panic("cache limits must be positive")
	}
	return &Cache[K, V]{maxEntries: entries, maxWeight: weight, values: map[K]*list.Element{}, order: list.New(), loading: map[K]*flight{}}
}

// Lookup is a non-loading lookup for sources that need a cheap current-revision
// query before deciding whether a repeatable-read load is necessary.
func (c *Cache[K, V]) Lookup(ctx context.Context, key K) (V, bool, error) {
	var zero V
	if err := ctx.Err(); err != nil {
		return zero, false, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	node, ok := c.values[key]
	if !ok {
		return zero, false, nil
	}
	c.order.MoveToFront(node)
	return node.Value.(entry[K, V]).value, true, nil
}

// Get coalesces concurrent misses, but never makes one caller wait beyond its
// own context. Failed or oversized loads are not retained. A cancelled loader
// releases waiters so a live caller can retry loading with its own context.
func (c *Cache[K, V]) Get(ctx context.Context, key K, load func(context.Context) (V, int64, error)) (V, error) {
	var zero V
	for {
		if err := ctx.Err(); err != nil {
			return zero, err
		}
		c.mu.Lock()
		if node, ok := c.values[key]; ok {
			c.order.MoveToFront(node)
			v := node.Value.(entry[K, V]).value
			c.mu.Unlock()
			return v, nil
		}
		if f, ok := c.loading[key]; ok {
			c.mu.Unlock()
			select {
			case <-ctx.Done():
				return zero, ctx.Err()
			case <-f.done:
				continue
			}
		}
		f := &flight{done: make(chan struct{})}
		c.loading[key] = f
		c.mu.Unlock()
		v, w, err := load(ctx)
		if err == nil {
			err = ctx.Err()
		}
		c.mu.Lock()
		if err == nil && w > 0 && w <= c.maxWeight {
			node := c.order.PushFront(entry[K, V]{key, v, w})
			c.values[key] = node
			c.weight += w
			for c.order.Len() > c.maxEntries || c.weight > c.maxWeight {
				old := c.order.Back()
				e := old.Value.(entry[K, V])
				delete(c.values, e.key)
				c.weight -= e.weight
				c.order.Remove(old)
			}
		}
		delete(c.loading, key)
		close(f.done)
		c.mu.Unlock()
		if err != nil {
			return zero, err
		}
		return v, nil
	}
}
