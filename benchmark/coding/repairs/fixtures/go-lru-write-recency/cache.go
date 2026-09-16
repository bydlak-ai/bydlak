package fixture

import "container/list"

type entry struct {
	key   string
	value int
}

type Cache struct {
	capacity int
	order    *list.List
	entries  map[string]*list.Element
}

func NewCache(capacity int) *Cache {
	return &Cache{capacity: capacity, order: list.New(), entries: make(map[string]*list.Element)}
}

func (c *Cache) Get(key string) (int, bool) {
	e, ok := c.entries[key]
	if !ok {
		return 0, false
	}
	c.order.MoveToFront(e)
	return e.Value.(entry).value, true
}

func (c *Cache) Put(key string, value int) {
	if c.capacity <= 0 {
		return
	}
	if e, ok := c.entries[key]; ok {
		e.Value = entry{key, value}
		return
	}
	if c.order.Len() == c.capacity {
		oldest := c.order.Back()
		delete(c.entries, oldest.Value.(entry).key)
		c.order.Remove(oldest)
	}
	c.entries[key] = c.order.PushFront(entry{key, value})
}
