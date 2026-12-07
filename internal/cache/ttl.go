package cache

import (
	"sync"
	"time"

	"golang.org/x/sync/singleflight"
)

type entry[T any] struct {
	value     T
	expiresAt time.Time
}

// TTLCache is a thread-safe in-memory TTL cache with singleflight request coalescing.
type TTLCache[T any] struct {
	mu    sync.RWMutex
	items map[string]entry[T]
	sf    singleflight.Group
	now   func() time.Time
}

// NewTTLCache creates an empty TTLCache.
func NewTTLCache[T any]() *TTLCache[T] {
	return &TTLCache[T]{
		items: make(map[string]entry[T]),
		now:   time.Now,
	}
}

// Get retrieves a non-expired value from cache. Expired entries are lazily evicted.
func (c *TTLCache[T]) Get(key string) (T, bool) {
	now := c.now()
	c.mu.RLock()
	item, ok := c.items[key]
	c.mu.RUnlock()

	if !ok {
		var zero T
		return zero, false
	}
	if now.After(item.expiresAt) {
		c.mu.Lock()
		if cur, exists := c.items[key]; exists && now.After(cur.expiresAt) {
			delete(c.items, key)
		}
		c.mu.Unlock()
		var zero T
		return zero, false
	}
	return item.value, true
}

// Set stores a value in cache for the given TTL.
func (c *TTLCache[T]) Set(key string, value T, ttl time.Duration) {
	if ttl <= 0 {
		return
	}
	c.mu.Lock()
	c.items[key] = entry[T]{
		value:     value,
		expiresAt: c.now().Add(ttl),
	}
	c.mu.Unlock()
}

// Cleanup removes all expired entries from the cache.
func (c *TTLCache[T]) Cleanup() {
	now := c.now()
	c.mu.Lock()
	for k, item := range c.items {
		if now.After(item.expiresAt) {
			delete(c.items, k)
		}
	}
	c.mu.Unlock()
}

// GetOrLoad returns a cached value if valid; otherwise executes loader via singleflight
// so concurrent callers share a single upstream request, then caches the result for ttl.
// The second return value indicates whether the result was served from cache.
func (c *TTLCache[T]) GetOrLoad(key string, ttl time.Duration, loader func() (T, error)) (T, bool, error) {
	if val, ok := c.Get(key); ok {
		return val, true, nil
	}

	v, err, _ := c.sf.Do(key, func() (any, error) {
		// Double-check cache in case another goroutine populated it just before entering singleflight.
		if val, ok := c.Get(key); ok {
			return val, nil
		}
		loaded, loadErr := loader()
		if loadErr != nil {
			return nil, loadErr
		}
		c.Set(key, loaded, ttl)
		return loaded, nil
	})
	if err != nil {
		var zero T
		return zero, false, err
	}
	return v.(T), false, nil
}
