package tmdbplugin

import (
	"container/list"
	"sync"
)

// defaultCacheEntries bounds the pure payload cache. Payloads are opaque TMDB
// JSON documents of a few KB; 64 entries keeps the extra memory small while
// covering the repeated read-time mapping of the same media_external rows.
const defaultCacheEntries = 64

type cacheKey struct {
	method string
	sum    [32]byte
}

type cacheEntry struct {
	key   cacheKey
	value any
}

// payloadCache is a small thread-safe LRU cache keyed by method and payload
// digest.
type payloadCache struct {
	mu       sync.Mutex
	capacity int
	entries  map[cacheKey]*list.Element
	order    *list.List
}

func newPayloadCache(capacity int) *payloadCache {
	if capacity <= 0 {
		capacity = defaultCacheEntries
	}
	return &payloadCache{
		capacity: capacity,
		entries:  make(map[cacheKey]*list.Element, capacity),
		order:    list.New(),
	}
}

func (c *payloadCache) get(key cacheKey) (any, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	el, ok := c.entries[key]
	if !ok {
		return nil, false
	}
	c.order.MoveToFront(el)
	return el.Value.(*cacheEntry).value, true
}

func (c *payloadCache) put(key cacheKey, value any) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if el, ok := c.entries[key]; ok {
		el.Value.(*cacheEntry).value = value
		c.order.MoveToFront(el)
		return
	}
	el := c.order.PushFront(&cacheEntry{key: key, value: value})
	c.entries[key] = el
	for c.order.Len() > c.capacity {
		oldest := c.order.Back()
		if oldest == nil {
			break
		}
		entry := oldest.Value.(*cacheEntry)
		delete(c.entries, entry.key)
		c.order.Remove(oldest)
	}
}

func (c *payloadCache) len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.order.Len()
}
