// Package rendercache caches rendered math and diagrams across preview rebuilds.
package rendercache

import "sync"

// Cache keeps rendered output by key and clears itself when full.
type Cache struct {
	mu sync.Mutex
	m  map[string]string
}

const cacheLimit = 4096

func (c *Cache) Get(key string) (string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	v, ok := c.m[key]
	return v, ok
}

func (c *Cache) Put(key, value string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.m == nil || len(c.m) >= cacheLimit {
		c.m = map[string]string{}
	}
	c.m[key] = value
}
