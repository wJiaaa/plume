// avatar_cache.go 实现头像字节缓存的 256 项有界 LRU 淘汰与并发 singleflight 去重，防止内存无界增长与重复抓取。
package pullrequests

import (
	"container/list"
	"context"
	"sync"
)

const defaultMaxAvatarCacheEntries = 256

type avatarLRUEntry struct {
	key    string
	data   []byte
	failed bool
}

type avatarInflightCall struct {
	done chan struct{}
	data []byte
	ok   bool
}

type avatarCache struct {
	mu       sync.Mutex
	maxItems int
	ll       *list.List
	entries  map[string]*list.Element
	inflight map[string]*avatarInflightCall
}

func newAvatarCache(maxItems int) *avatarCache {
	if maxItems <= 0 {
		maxItems = defaultMaxAvatarCacheEntries
	}
	return &avatarCache{
		maxItems: maxItems,
		ll:       list.New(),
		entries:  make(map[string]*list.Element),
		inflight: make(map[string]*avatarInflightCall),
	}
}

func (c *avatarCache) getOrFetch(ctx context.Context, key string, fetch func(context.Context) ([]byte, error)) ([]byte, bool) {
	c.mu.Lock()
	if elem, ok := c.entries[key]; ok {
		c.ll.MoveToFront(elem)
		ent := elem.Value.(*avatarLRUEntry)
		data, failed := ent.data, ent.failed
		c.mu.Unlock()
		if failed {
			return nil, false
		}
		return data, true
	}
	if call, waiting := c.inflight[key]; waiting {
		c.mu.Unlock()
		if ctx == nil {
			<-call.done
			return call.data, call.ok
		}
		select {
		case <-call.done:
			return call.data, call.ok
		case <-ctx.Done():
			return nil, false
		}
	}
	call := &avatarInflightCall{done: make(chan struct{})}
	c.inflight[key] = call
	c.mu.Unlock()

	data, err := fetch(ctx)
	ok := err == nil && len(data) > 0
	if !ok {
		data = nil
	}

	c.mu.Lock()
	call.data = data
	call.ok = ok
	delete(c.inflight, key)
	// 若因当前调用方 ctx 取消而失败，不写入负缓存，避免污染后续正常请求。
	if ok || ctx == nil || ctx.Err() == nil {
		c.putLocked(key, data, !ok)
	}
	close(call.done)
	c.mu.Unlock()
	return data, ok
}

func (c *avatarCache) putLocked(key string, data []byte, failed bool) {
	if elem, exists := c.entries[key]; exists {
		c.ll.MoveToFront(elem)
		ent := elem.Value.(*avatarLRUEntry)
		ent.data = data
		ent.failed = failed
		return
	}
	elem := c.ll.PushFront(&avatarLRUEntry{key: key, data: data, failed: failed})
	c.entries[key] = elem
	for c.ll.Len() > c.maxItems {
		tail := c.ll.Back()
		if tail == nil {
			break
		}
		c.ll.Remove(tail)
		ent := tail.Value.(*avatarLRUEntry)
		delete(c.entries, ent.key)
	}
}

func (c *avatarCache) len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.entries)
}
