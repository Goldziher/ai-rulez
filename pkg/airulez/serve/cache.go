package serve

import (
	"container/list"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"sync"

	"github.com/samber/oops"
)

// cache is a bounded LRU of operation results by content key. Values are shared
// between requests and must be treated as read-only.
type cache struct {
	mu      sync.Mutex
	max     int
	order   *list.List
	entries map[string]*list.Element
	hits    uint64
	misses  uint64
}

type cacheEntry struct {
	key   string
	value any
}

// entryOf is the entry an element of the cache's list holds; the list holds
// nothing else.
func entryOf(el *list.Element) *cacheEntry {
	if e, ok := el.Value.(*cacheEntry); ok {
		return e
	}
	return &cacheEntry{}
}

// typed is v as a T, for a value the cache holds under a key that only ever
// stores a T.
func typed[T any](v any) (T, bool) {
	t, ok := v.(T)
	return t, ok
}

func newCache(maxEntries int) *cache {
	return &cache{max: maxEntries, order: list.New(), entries: map[string]*list.Element{}}
}

// get returns the value of key and marks it recently used.
func (c *cache) get(key string) (any, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	el, ok := c.entries[key]
	if !ok {
		c.misses++
		return nil, false
	}
	c.hits++
	c.order.MoveToFront(el)
	return entryOf(el).value, true
}

// peek is get without counting a hit or a miss, for bookkeeping entries.
func (c *cache) peek(key string) (any, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	el, ok := c.entries[key]
	if !ok {
		return nil, false
	}
	c.order.MoveToFront(el)
	return entryOf(el).value, true
}

// put stores value under key and evicts the least recently used entries beyond
// the bound. A bound of zero disables caching.
func (c *cache) put(key string, value any) {
	if c.max <= 0 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if el, ok := c.entries[key]; ok {
		entryOf(el).value = value
		c.order.MoveToFront(el)
		return
	}
	c.entries[key] = c.order.PushFront(&cacheEntry{key: key, value: value})
	for c.order.Len() > c.max {
		last := c.order.Back()
		c.order.Remove(last)
		delete(c.entries, entryOf(last).key)
	}
}

// CacheStats is the state of the result cache, as health reports it.
type CacheStats struct {
	Entries int    `json:"entries"`
	Max     int    `json:"max"`
	Hits    uint64 `json:"hits"`
	Misses  uint64 `json:"misses"`
}

func (c *cache) stats() CacheStats {
	c.mu.Lock()
	defer c.mu.Unlock()
	return CacheStats{Entries: c.order.Len(), Max: c.max, Hits: c.hits, Misses: c.misses}
}

// cacheKey is the content key of an operation: the service version, the
// operation, the workspace fingerprint and the options that change its result.
// json.Marshal sorts map keys, so equal options give equal keys.
func cacheKey(version, op, fingerprint string, options any) (string, error) {
	opts, err := json.Marshal(options)
	if err != nil {
		return "", oops.Wrapf(err, "encode the cache options")
	}
	var buf []byte
	for _, part := range [][]byte{[]byte(version), []byte(op), []byte(fingerprint), opts} {
		buf = append(append(buf, part...), 0)
	}
	sum := sha256.Sum256(buf)
	return hex.EncodeToString(sum[:]), nil
}
