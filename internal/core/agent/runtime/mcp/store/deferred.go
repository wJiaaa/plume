// deferred.go 持久化已切入按需工具搜索模式的会话 ID，防止重启或中途服务重连导致工具表翻转作废提示缓存。
package store

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"sync"

	"plume/internal/infra/storage/atomicfile"
)

// DeferredSessions 维护单向进入 MCP 按需搜索（mcp_search + mcp_call）模式的会话集合。
type DeferredSessions struct {
	file  string
	mu    sync.Mutex
	ids   map[string]bool
	added map[string]bool
}

// NewDeferredSessions 从磁盘加载已进入按需模式的会话清单；文件不存在或损坏时安全回落为空集合。
func NewDeferredSessions(file string) *DeferredSessions {
	d := &DeferredSessions{
		file:  file,
		ids:   make(map[string]bool),
		added: make(map[string]bool),
	}
	if file != "" {
		if raw, err := os.ReadFile(file); err == nil {
			var list []string
			if json.Unmarshal(raw, &list) == nil {
				for _, id := range list {
					if id != "" {
						d.ids[id] = true
					}
				}
			}
		}
	}
	return d
}

// Has 判断指定会话是否已锁定为按需搜索模式。
func (d *DeferredSessions) Has(sessionID string) bool {
	if d == nil || sessionID == "" {
		return false
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.ids[sessionID]
}

// Add 将指定会话锁定进入按需搜索模式并持久化。
func (d *DeferredSessions) Add(sessionID string) error {
	if d == nil || sessionID == "" {
		return nil
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.added[sessionID] = true
	if d.ids[sessionID] {
		return nil
	}
	d.ids[sessionID] = true
	return d.saveLocked()
}

// Delete 在会话删除时清除其按需模式记录。
func (d *DeferredSessions) Delete(sessionID string) error {
	if d == nil || sessionID == "" {
		return nil
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	delete(d.added, sessionID)
	if !d.ids[sessionID] {
		return nil
	}
	delete(d.ids, sessionID)
	return d.saveLocked()
}

// KeepOnly 按当前存活会话列表回收孤儿记录（保留本周期内新加入的会话）。
func (d *DeferredSessions) KeepOnly(liveIDs []string) error {
	if d == nil {
		return nil
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	keep := make(map[string]bool, len(liveIDs)+len(d.added))
	for _, id := range liveIDs {
		keep[id] = true
	}
	for id := range d.added {
		keep[id] = true
	}
	changed := false
	for id := range d.ids {
		if !keep[id] {
			delete(d.ids, id)
			changed = true
		}
	}
	if !changed {
		return nil
	}
	return d.saveLocked()
}

func (d *DeferredSessions) saveLocked() error {
	if d.file == "" {
		return nil
	}
	list := make([]string, 0, len(d.ids))
	for id := range d.ids {
		list = append(list, id)
	}
	sort.Strings(list)
	raw, err := json.Marshal(list)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(d.file), 0o700); err != nil {
		return err
	}
	return atomicfile.WritePrivate(d.file, raw)
}
