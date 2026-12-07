# go-lru-write-recency

Fix the LRU cache in `cache.go`. A successful `Get` and every `Put` make their key the most recently used, including when `Put` updates an existing key. Updating must not evict another key. When inserting into a full cache, evict only the least recently used key. Misses must not change recency; a cache with nonpositive capacity stores nothing. Keep the existing API.
