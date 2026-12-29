// page_keepalive.go 在 UI 主线程零锁管理外部 TSX 独立页（含配套 page_sidebar）的有限保活池、LRU 淘汰与离页空闲回收。
package tsxhost

import (
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
)

const (
	// DefaultMaxKeptPages 是主窗口同时保活的外部 TSX 独立页上限，避免高频切页丢现场的同时限制 TSX 运行时内存。
	DefaultMaxKeptPages = 4
	// DefaultPageIdleTTL 是外部 TSX 独立页切离后的空闲回收时限；超时后卸载表面并通知后端 UnmountUI 以允许 onDemand 回收。
	DefaultPageIdleTTL = 5 * time.Minute
)

type keptPageEntry struct {
	pageID     string
	pluginID   string
	surfaceIDs []string
	lastUsed   uint64
	idleCancel func()
}

// PageKeepAlive 在 UI 主线程维护外部 TSX 独立页保活集合（LRU 上限 + 离页空闲超时），
// 并在显隐切换时驱动对应页面与配套侧栏的 surfaceVisible 信号，将不可见降载与真正销毁解耦。
type PageKeepAlive struct {
	maxPages     int
	idleTTL      time.Duration
	activePageID string
	seq          uint64
	entries      []keptPageEntry
	keptSig      *ui.Signal[[]string]
	onVisible    func(surfaceID string, visible bool)
}

// NewPageKeepAlive 构造主线程独占的外部 TSX 独立页保活控制器。
func NewPageKeepAlive(onVisible func(surfaceID string, visible bool)) *PageKeepAlive {
	return &PageKeepAlive{
		maxPages:  DefaultMaxKeptPages,
		idleTTL:   DefaultPageIdleTTL,
		keptSig:   ui.NewSignalFunc([]string(nil), slices.Equal),
		onVisible: onVisible,
	}
}

// SetLimits 调整保活页上限与离页空闲回收时长（maxPages < 1 时钳制为 1，idleTTL < 0 时置 0 关闭空闲定时器）。
func (k *PageKeepAlive) SetLimits(maxPages int, idleTTL time.Duration) {
	if k == nil {
		return
	}
	if maxPages < 1 {
		maxPages = 1
	}
	if idleTTL < 0 {
		idleTTL = 0
	}
	k.maxPages = maxPages
	k.idleTTL = idleTTL
	if k.evictExcessLRU() {
		k.publish()
	}
}

// KeptPages 返回当前保活池中按插入顺序稳定的页面 ID 列表，供 ui.For 零重建复用页面与侧栏节点。
func (k *PageKeepAlive) KeptPages() []string {
	if k == nil || k.keptSig == nil {
		return nil
	}
	return k.keptSig.Get()
}

// KeptPagesPeek 无订阅读取当前保活池页面 ID 副本，供测试与非响应式快照查询使用。
func (k *PageKeepAlive) KeptPagesPeek() []string {
	if k == nil || k.keptSig == nil {
		return nil
	}
	return slices.Clone(k.keptSig.Peek())
}

// IsSurfaceVisible 报告目标表面在保活池语义下当前是否应处于可见态（未登记于保活池的表面默认可见）。
func (k *PageKeepAlive) IsSurfaceVisible(surfaceID string) bool {
	if k == nil {
		return true
	}
	sid := strings.TrimSpace(surfaceID)
	if sid == "" {
		return true
	}
	for i := range k.entries {
		if slices.Contains(k.entries[i].surfaceIDs, sid) {
			return k.entries[i].pageID == k.activePageID
		}
	}
	return true
}

// SyncActive 切换当前活跃 TSX 独立页（空串表示切离至对话/扩展/非 TSX 页面）：
// 切离页转入隐藏态并启动空闲回收计时，目标页取消计时并恢复可见态，超限时淘汰最久未用的隐藏页。
func (k *PageKeepAlive) SyncActive(pageID, pluginID string, surfaceIDs []string) {
	if k == nil {
		return
	}
	prev := k.activePageID
	next := strings.TrimSpace(pageID)
	cleanSurfs := normalizeSurfaceIDs(next, surfaceIDs)

	if next != "" {
		k.seq++
		if idx := k.indexOf(next); idx >= 0 {
			k.cancelIdleAt(idx)
			k.entries[idx].pluginID = firstNonEmpty(strings.TrimSpace(pluginID), k.entries[idx].pluginID)
			k.entries[idx].surfaceIDs = cleanSurfs
			k.entries[idx].lastUsed = k.seq
		} else {
			k.entries = append(k.entries, keptPageEntry{
				pageID:     next,
				pluginID:   strings.TrimSpace(pluginID),
				surfaceIDs: cleanSurfs,
				lastUsed:   k.seq,
			})
		}
	}
	k.activePageID = next

	if prev != "" && prev != next {
		if idx := k.indexOf(prev); idx >= 0 {
			k.notifyEntryVisible(k.entries[idx], false)
			k.armIdleTimer(idx)
		}
	}
	if next != "" {
		if idx := k.indexOf(next); idx >= 0 {
			k.notifyEntryVisible(k.entries[idx], true)
		}
	}
	k.evictExcessLRU()
	k.publish()
}

// EvictIdle 在离页空闲计时到期后将仍处于隐藏态的页面移出保活池，触发 MyGo 卸载并通知后端 UnmountUI。
func (k *PageKeepAlive) EvictIdle(pageID string) {
	if k == nil {
		return
	}
	pid := strings.TrimSpace(pageID)
	if pid == "" || pid == k.activePageID {
		return
	}
	idx := k.indexOf(pid)
	if idx < 0 {
		return
	}
	k.removeAt(idx)
	k.publish()
}

// DropPlugin 立即取消并移除目标插件的全部保活页（用于插件停用、卸载或热重载清理）。
func (k *PageKeepAlive) DropPlugin(pluginID string) {
	if k == nil {
		return
	}
	pid := strings.TrimSpace(pluginID)
	if pid == "" || len(k.entries) == 0 {
		return
	}
	changed := false
	for i := len(k.entries) - 1; i >= 0; i-- {
		if k.entries[i].pluginID != pid {
			continue
		}
		if k.entries[i].pageID == k.activePageID {
			k.activePageID = ""
		}
		k.removeAt(i)
		changed = true
	}
	if changed {
		k.publish()
	}
}

// Prune 移除不再满足 valid 断言的保活页（用于目录热更新移除页面槽位时同步清理）。
func (k *PageKeepAlive) Prune(valid func(pageID string) bool) {
	if k == nil || valid == nil || len(k.entries) == 0 {
		return
	}
	changed := false
	for i := len(k.entries) - 1; i >= 0; i-- {
		if valid(k.entries[i].pageID) {
			continue
		}
		if k.entries[i].pageID == k.activePageID {
			k.activePageID = ""
		}
		k.removeAt(i)
		changed = true
	}
	if changed {
		k.publish()
	}
}

// Close 取消全部离页空闲定时器并清空保活集合。
func (k *PageKeepAlive) Close() {
	if k == nil {
		return
	}
	for i := range k.entries {
		k.cancelIdleAt(i)
	}
	k.entries = nil
	k.activePageID = ""
	k.publish()
}

func (k *PageKeepAlive) indexOf(pageID string) int {
	for i := range k.entries {
		if k.entries[i].pageID == pageID {
			return i
		}
	}
	return -1
}

func (k *PageKeepAlive) cancelIdleAt(idx int) {
	if idx < 0 || idx >= len(k.entries) {
		return
	}
	if cancel := k.entries[idx].idleCancel; cancel != nil {
		k.entries[idx].idleCancel = nil
		cancel()
	}
}

func (k *PageKeepAlive) armIdleTimer(idx int) {
	if idx < 0 || idx >= len(k.entries) {
		return
	}
	k.cancelIdleAt(idx)
	if k.idleTTL <= 0 {
		return
	}
	uiCtx := ui.Current()
	if uiCtx == nil {
		return
	}
	targetID := k.entries[idx].pageID
	// 复用 MyGo 主线程定时器，到期回调直接在 UI 线程执行，避免后台协程越界修改 UI 状态。
	k.entries[idx].idleCancel = uiCtx.After(k.idleTTL, func() {
		k.EvictIdle(targetID)
	})
}

func (k *PageKeepAlive) removeAt(idx int) {
	k.cancelIdleAt(idx)
	k.entries = slices.Delete(k.entries, idx, idx+1)
}

func (k *PageKeepAlive) evictExcessLRU() bool {
	changed := false
	for len(k.entries) > k.maxPages {
		victim := -1
		var oldest uint64
		for i := range k.entries {
			if k.entries[i].pageID == k.activePageID {
				continue
			}
			if victim < 0 || k.entries[i].lastUsed < oldest {
				victim = i
				oldest = k.entries[i].lastUsed
			}
		}
		if victim < 0 {
			break
		}
		k.removeAt(victim)
		changed = true
	}
	return changed
}

func (k *PageKeepAlive) notifyEntryVisible(ent keptPageEntry, visible bool) {
	if k.onVisible == nil {
		return
	}
	for _, sid := range ent.surfaceIDs {
		k.onVisible(sid, visible)
	}
}

func (k *PageKeepAlive) publish() {
	if k.keptSig == nil {
		return
	}
	if len(k.entries) == 0 {
		k.keptSig.Set(nil)
		return
	}
	ids := make([]string, len(k.entries))
	for i := range k.entries {
		ids[i] = k.entries[i].pageID
	}
	k.keptSig.Set(ids)
}

func normalizeSurfaceIDs(pageID string, raw []string) []string {
	out := make([]string, 0, len(raw)+1)
	if pageID != "" {
		out = append(out, pageID)
	}
	for _, item := range raw {
		sid := strings.TrimSpace(item)
		if sid == "" || slices.Contains(out, sid) {
			continue
		}
		out = append(out, sid)
	}
	return out
}

// BindPageKeepAlive 关联外部 TSX 独立页保活控制器，用于首帧初始可见性同步与插件卸载联动清理。
func (c *Controller) BindPageKeepAlive(ka *PageKeepAlive) {
	if c != nil {
		c.keepAlive = ka
	}
}

// SetSurfaceVisible 更新指定活跃 TSX 表面的页面级可见性信号（如切离保活独立页时置 false，切回时置 true）。
func (c *Controller) SetSurfaceVisible(surfaceID string, visible bool) {
	if c == nil {
		return
	}
	rec, ok := c.surfaces[strings.TrimSpace(surfaceID)]
	if !ok || rec == nil || rec.closed.Load() || rec.surfaceVisible == nil {
		return
	}
	if !visible {
		// 常驻独立页转入隐藏态时自动清零其声明的右侧面板作用域，避免与主对话或其他页面串台。
		rec.clearPanelScope(&c.host, false)
	}
	if rec.surfaceVisible.Peek() != visible {
		rec.surfaceVisible.Set(visible)
	}
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}
