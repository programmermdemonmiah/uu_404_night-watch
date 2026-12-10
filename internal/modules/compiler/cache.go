package compiler

import (
	"sync"

	"nightwatch/internal/model"
)

// CachedRule holds the text-dependent compiled AST parts (excluding rule ID and Priority).
type CachedRule struct {
	When model.Condition
	Then model.Outcome
	Stop bool

	repaired    bool // the answer had a wrong number of brackets
	provisional bool // a late, quick translation: good enough to use once, not to keep
}

// Cache stores compiled rule ASTs keyed by exact rule text across sessions and updates.
type Cache struct {
	mu    sync.RWMutex
	items map[string]CachedRule
}

func NewCache() *Cache {
	return &Cache{
		items: make(map[string]CachedRule),
	}
}

func (c *Cache) Get(text string) (CachedRule, bool) {
	c.mu.RLock()
	v, ok := c.items[text]
	c.mu.RUnlock()
	return v, ok
}

func (c *Cache) Set(text string, val CachedRule) {
	if val.provisional {
		return
	}
	c.mu.Lock()
	c.items[text] = val
	c.mu.Unlock()
}
