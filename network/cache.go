package network

import (
	"container/list"
	"strings"
	"sync"
	"time"
)

type cacheItem struct {
	key       string
	endpoint  string // 原始端点路径，invalidatePrefix 按集合名匹配用（缓存键含 method/body 无法直接解析）
	body      []byte
	timestamp time.Time
}

type lruCache struct {
	capacity  int
	maxBytes  int64
	totalSize int64
	items     map[string]*list.Element
	evictList *list.List
	mu        sync.Mutex
	ttl       time.Duration
}

func newLRUCache(capacity int, maxBytes int64, ttl time.Duration) *lruCache {
	return &lruCache{
		capacity:  capacity,
		maxBytes:  maxBytes,
		items:     make(map[string]*list.Element),
		evictList: list.New(),
		ttl:       ttl,
	}
}

func (c *lruCache) get(key string) ([]byte, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if elem, exists := c.items[key]; exists {
		item := elem.Value.(*cacheItem)
		if time.Since(item.timestamp) > c.ttl {
			c.evictList.Remove(elem)
			delete(c.items, key)
			return nil, false
		}
		c.evictList.MoveToFront(elem)
		return item.body, true
	}
	return nil, false
}

func (c *lruCache) put(key, endpoint string, body []byte) {
	c.mu.Lock()
	defer c.mu.Unlock()

	// Drop any existing entry for key first so an uncacheable replacement cannot
	// leave stale data under the same key.
	if elem, exists := c.items[key]; exists {
		old := elem.Value.(*cacheItem)
		c.evictList.Remove(elem)
		delete(c.items, key)
		c.totalSize -= int64(len(old.body))
	}

	// A single entry that alone exceeds the total budget must never be inserted:
	// evicting other entries can only shrink totalSize by their own bytes, and
	// after draining the cache the new entry would still make totalSize > maxBytes.
	// Skipping it keeps the cache within its configured bound and lets the caller
	// refetch the response next time.
	if c.maxBytes > 0 && int64(len(body)) > c.maxBytes {
		return
	}

	// Evict by entry count and by total resident bytes so large bank payloads
	// cannot grow the cache without bound. Because put refuses entries larger
	// than maxBytes, evicting everything always makes room for the new entry.
	for c.evictList.Len() > 0 &&
		((c.capacity > 0 && c.evictList.Len() >= c.capacity) ||
			(c.maxBytes > 0 && c.totalSize+int64(len(body)) > c.maxBytes)) {
		oldest := c.evictList.Back()
		if oldest == nil {
			break
		}
		c.evictList.Remove(oldest)
		item := oldest.Value.(*cacheItem)
		delete(c.items, item.key)
		c.totalSize -= int64(len(item.body))
	}

	item := &cacheItem{key: key, endpoint: endpoint, body: body, timestamp: time.Now()}
	elem := c.evictList.PushFront(item)
	c.items[key] = elem
	c.totalSize += int64(len(body))
}

// invalidatePrefix evicts every cached entry whose endpoint belongs to the same
// collection as endpoint (e.g. mutating /users/5 drops all cached /users lists).
// Used instead of clearing the whole cache so unrelated entries survive writes.
func (c *lruCache) invalidatePrefix(endpoint string) {
	prefix := collectionOf(endpoint)
	if prefix == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for key, elem := range c.items {
		item := elem.Value.(*cacheItem)
		if collectionOf(item.endpoint) == prefix {
			c.evictList.Remove(elem)
			delete(c.items, key)
			c.totalSize -= int64(len(item.body))
		}
	}
}

func (c *lruCache) clear() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.items = make(map[string]*list.Element)
	c.evictList.Init()
	c.totalSize = 0
}

// collectionOf extracts the leading collection segment of an endpoint, e.g.
// "/users/5?x=1" -> "users", "/banks/owner" -> "banks". Query strings are ignored.
func collectionOf(endpoint string) string {
	path := endpoint
	if i := strings.IndexAny(path, "?#"); i >= 0 {
		path = path[:i]
	}
	path = strings.TrimPrefix(path, "/")
	if i := strings.Index(path, "/"); i >= 0 {
		return path[:i]
	}
	return path
}
