// hostcalls.go 让插件对宿主能力的调用经得起群聊的突发：自己那份 KV 文档读过就记在内存里，
// 宿主回「调用太频繁」时由 pluginsdk.RetryQuota 按它说的时间等一等再试。宿主给每个插件每秒 60 次能力调用，
// 群里几位成员同时回复时，调度和各个界面都在读记录，不缓存的话一轮就会超限，回复直接失败。
package bots

import (
	"context"
	"encoding/json"
	"sync"

	"github.com/wJiaaa/plume/pkg/pluginsdk"
)

// kvCache 记着每个键最近一次读到或写入的内容，「宿主里没有这个键」也记。
// 插件是这份数据唯一的写入者，写入成功时同步更新缓存，所以缓存始终和宿主一致；
// 读写都在锁内完成，不会出现旧的读结果覆盖新写入的情况。
type kvCache struct {
	mu      sync.Mutex
	entries map[string]kvEntry
}

type kvEntry struct {
	raw   json.RawMessage
	found bool
}

// get 先查缓存，没有再向宿主读并记下；读失败不记。返回的内容只读，调用方不得修改。
func (c *kvCache) get(ctx context.Context, host *pluginsdk.Host, key string) (json.RawMessage, bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if e, ok := c.entries[key]; ok {
		return e.raw, e.found, nil
	}
	var (
		raw   json.RawMessage
		found bool
	)
	err := pluginsdk.RetryQuota(ctx, func() (err error) {
		raw, found, err = host.Store().Get(ctx, key)
		return err
	})
	if err != nil {
		return nil, false, err
	}
	c.put(key, raw, found)
	return raw, found, nil
}

// set 写入宿主，成功后更新缓存；失败时丢掉这个键的缓存，下次重新读。
func (c *kvCache) set(ctx context.Context, host *pluginsdk.Host, key string, value any) error {
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := pluginsdk.RetryQuota(ctx, func() error { return host.Store().Set(ctx, key, json.RawMessage(raw)) }); err != nil {
		delete(c.entries, key)
		return err
	}
	c.put(key, raw, true)
	return nil
}

func (c *kvCache) delete(ctx context.Context, host *pluginsdk.Host, key string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := pluginsdk.RetryQuota(ctx, func() error { return host.Store().Delete(ctx, key) }); err != nil {
		delete(c.entries, key)
		return err
	}
	c.put(key, nil, false)
	return nil
}

func (c *kvCache) put(key string, raw json.RawMessage, found bool) {
	if c.entries == nil {
		c.entries = map[string]kvEntry{}
	}
	c.entries[key] = kvEntry{raw: raw, found: found}
}
