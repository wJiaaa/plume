// inspect_poller.go 实现原生浏览器元素检视轮询表（规范 poolSID 键 sync.Map，彻底消除 poolSID vs sid 失配）、
// 单调 CAS 替换与迟到退出指针精确摘除，捕获结果直写控制器并通知原生视图，零 RPC 胶水与零互斥锁。
package panelctrl

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	deskweb "plume/internal/app/desktop/bridge/web"
)

const inspectPopTimeout = 2 * time.Second

type inspectPollerEntry struct {
	instanceGen uint64
	surfaceID   string
	mountSeq    uint64
	tabID       string
	cancel      context.CancelFunc
	done        chan struct{}
}

// InspectPollerMeta 描述单会话池元素检视轮询的实例代际、表面标识、挂载序号与取消函数。
type InspectPollerMeta struct {
	InstanceGen uint64
	SurfaceID   string
	MountSeq    uint64
	TabID       string
	Cancel      func()
}

func inspectEntryMeta(raw any) (InspectPollerMeta, bool) {
	e, ok := raw.(*inspectPollerEntry)
	if !ok || e == nil {
		return InspectPollerMeta{}, false
	}
	return InspectPollerMeta{
		InstanceGen: e.instanceGen,
		SurfaceID:   e.surfaceID,
		MountSeq:    e.mountSeq,
		TabID:       e.tabID,
		Cancel:      e.cancel,
	}, true
}

func abortInspectEntry(entry *inspectPollerEntry) bool {
	if entry == nil {
		return false
	}
	if entry.cancel != nil {
		entry.cancel()
	}
	if entry.done != nil {
		close(entry.done)
	}
	return false
}

// IsInspectActive 报告指定会话池当前是否处于元素检视模式。
func (c *Controller) IsInspectActive(sessionID string) bool {
	if c == nil {
		return false
	}
	v, ok := c.inspectActive.Load(c.resolvePoolSID(sessionID))
	active, _ := v.(bool)
	return ok && active
}

// InspectCapture 返回指定会话池最近一次元素检视捕获结果的副本。
func (c *Controller) InspectCapture(sessionID string) *deskweb.InspectCapture {
	if c == nil {
		return nil
	}
	raw, ok := c.inspectCaptures.Load(c.resolvePoolSID(sessionID))
	if !ok {
		return nil
	}
	capData, ok := raw.(*deskweb.InspectCapture)
	if !ok || capData == nil {
		return nil
	}
	return cloneInspectCapture(capData)
}

// ClearInspectCapture 清除指定会话池已保存的元素检视捕获卡片并刷新局部视图。
func (c *Controller) ClearInspectCapture(sessionID string) {
	if c == nil {
		return
	}
	c.inspectCaptures.Delete(c.resolvePoolSID(sessionID))
	c.NotifyLocal()
}

// InspectPollerSnapshot 返回指定会话池当前活跃检视轮询的只读元信息与退出信号通道。
func (c *Controller) InspectPollerSnapshot(sessionID string) (InspectPollerMeta, <-chan struct{}, bool) {
	if c == nil {
		return InspectPollerMeta{}, nil, false
	}
	raw, ok := c.inspectCancels.Load(c.resolvePoolSID(sessionID))
	if !ok {
		return InspectPollerMeta{}, nil, false
	}
	e, ok := raw.(*inspectPollerEntry)
	if !ok || e == nil {
		return InspectPollerMeta{}, nil, false
	}
	meta, _ := inspectEntryMeta(e)
	return meta, e.done, true
}

// StartInspect 开启指定标签页的元素检视模式并启动单调 CAS 受控轮询协程（以规范 poolSID 为唯一键）。
func (c *Controller) StartInspect(sessionID, surfaceID, tabID string, mountSeq uint64) bool {
	if c == nil || c.closing.Load() || !c.BrowserEnabled() {
		return false
	}
	svc := c.Service()
	if svc == nil || svc.BrowserManager() == nil {
		return false
	}
	poolSID := c.resolvePoolSID(sessionID)
	lease := c.BrowserLease()
	targetSurf := c.resolveSurfaceID(poolSID, surfaceID)
	curSeq := svc.CurrentSurfaceMountSeq(lease, targetSurf)
	initSeq := cmp.Or(mountSeq, curSeq)
	if mountSeq > 0 && curSeq > 0 && curSeq != mountSeq {
		return false
	}
	mgr := svc.BrowserManager()
	ctrlHandle, resolvedTab := mgr.ResolveControlHandle(poolSID, tabID)
	if ctrlHandle == nil {
		return false
	}
	if im, ok := ctrlHandle.(interface{ SetInspectMode(bool) }); ok && im != nil {
		c.runUI(func() { im.SetInspectMode(true) })
	}

	baseCtx := context.Background()
	if c.deps.LifeCtx != nil {
		if lc := c.deps.LifeCtx(); lc != nil {
			baseCtx = lc
		}
	}
	ctx, cancel := context.WithCancel(baseCtx)
	entry := &inspectPollerEntry{
		instanceGen: lease.InstanceGen,
		surfaceID:   targetSurf,
		mountSeq:    initSeq,
		tabID:       strings.TrimSpace(cmp.Or(resolvedTab, tabID)),
		cancel:      cancel,
		done:        make(chan struct{}),
	}
	if !CompareAndInstallInspectPoller(&c.inspectCancels, poolSID, entry, inspectEntryMeta) {
		return abortInspectEntry(entry)
	}
	c.inspectActive.Store(poolSID, true)
	c.NotifyLocal()

	c.spawnInspectLoop(ctx, cancel, entry, lease, poolSID, targetSurf, initSeq, entry.tabID)
	return true
}

func (c *Controller) spawnInspectLoop(
	ctx context.Context,
	cancel context.CancelFunc,
	entry *inspectPollerEntry,
	lease deskweb.Lease,
	poolSID, targetSurf string,
	initSeq uint64,
	tabID string,
) {
	pollOnce := func() bool {
		svc := c.Service()
		if svc == nil || c.closing.Load() || !c.BrowserEnabled() || svc.IsLeaseRevoked(lease) {
			return true
		}
		if hostSeq := svc.CurrentSurfaceMountSeq(lease, targetSurf); initSeq > 0 && hostSeq > 0 && hostSeq != initSeq {
			return true
		}
		mgr := svc.BrowserManager()
		if mgr == nil || len(mgr.ListTabs(poolSID)) == 0 {
			return true
		}
		if tabID != "" {
			if _, exists := mgr.TabInfoByID(poolSID, tabID); !exists {
				return true
			}
		}
		ctrlHandle, resolvedTab := mgr.ResolveControlHandle(poolSID, tabID)
		if ctrlHandle == nil {
			return false
		}
		ip, ok := ctrlHandle.(interface {
			PopInspectCapture(context.Context) (*deskweb.InspectCapture, bool)
		})
		if !ok || ip == nil {
			return true
		}
		popCtx, popCancel := context.WithTimeout(ctx, inspectPopTimeout)
		capData, got := ip.PopInspectCapture(popCtx)
		popCancel()
		if !got || capData == nil || strings.TrimSpace(capData.Selector) == "" {
			return false
		}
		c.commitInspectCapture(ctrlHandle, poolSID, resolvedTab, capData)
		return true
	}

	run := func() {
		defer func() {
			cancel()
			// 因为新检视任务可能已替换当前 poolSID 槽位，所以仅在指针精确匹配时才删除并清除活跃标记。
			if c.inspectCancels.CompareAndDelete(poolSID, entry) {
				c.inspectActive.Delete(poolSID)
				c.NotifyLocal()
			}
			close(entry.done)
		}()
		if pollOnce() {
			return
		}
		ticker := time.NewTicker(60 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if pollOnce() {
					return
				}
			}
		}
	}
	if c.deps.Spawn != nil {
		c.deps.Spawn(run)
		return
	}
	go run()
}

func (c *Controller) commitInspectCapture(
	ctrlHandle deskweb.BrowserPageHandle,
	poolSID, tabID string,
	capData *deskweb.InspectCapture,
) {
	cp := cloneInspectCapture(capData)
	c.inspectCaptures.Store(poolSID, cp)
	c.inspectActive.Delete(poolSID)
	if im, ok := ctrlHandle.(interface{ SetInspectMode(bool) }); ok && im != nil {
		c.runUI(func() { im.SetInspectMode(false) })
	}
	if c.deps.OnInspectCaptured != nil {
		c.deps.OnInspectCaptured(poolSID, tabID, cloneInspectCapture(cp))
	}
	c.NotifyLocal()
}

// StopInspect 关闭指定会话池的元素检视模式、取消后台轮询并关闭页面检视高亮。
func (c *Controller) StopInspect(sessionID, tabID string) {
	if c == nil {
		return
	}
	poolSID := c.resolvePoolSID(sessionID)
	c.CancelInspectPoller(poolSID)
	if svc := c.Service(); svc != nil && svc.BrowserManager() != nil {
		if ctrlHandle, _ := svc.BrowserManager().ResolveControlHandle(poolSID, tabID); ctrlHandle != nil {
			if im, ok := ctrlHandle.(interface{ SetInspectMode(bool) }); ok && im != nil {
				c.runUI(func() { im.SetInspectMode(false) })
			}
		}
	}
	c.NotifyLocal()
}

// StopInspectForAgent 在 Agent 接管浏览器前按规范 poolSID 停止检视轮询并退出检视态。
func (c *Controller) StopInspectForAgent(sessionID string) {
	c.StopInspect(sessionID, "")
}

// CancelInspectPoller 按规范 poolSID 摘除并取消活跃元素检视轮询。
func (c *Controller) CancelInspectPoller(sessionID string) {
	if c == nil {
		return
	}
	poolSID := c.resolvePoolSID(sessionID)
	c.cancelInspectKey(poolSID)
	if raw := strings.TrimSpace(sessionID); raw != "" && raw != poolSID {
		c.cancelInspectKey(raw)
	}
}

func (c *Controller) cancelInspectKey(key string) {
	c.inspectActive.Delete(key)
	if prev, loaded := c.inspectCancels.LoadAndDelete(key); loaded {
		if cur, ok := inspectEntryMeta(prev); ok && cur.Cancel != nil {
			cur.Cancel()
		}
	}
}

// CancelInspectPollerIfMatching 仅当当前登记的轮询代际与挂载序号不晚于取消事件来源时才执行取消。
func (c *Controller) CancelInspectPollerIfMatching(sessionID string, instanceGen, mountSeq uint64) {
	if c == nil {
		return
	}
	poolSID := c.resolvePoolSID(sessionID)
	if CancelInspectPollerIfMatching(&c.inspectCancels, poolSID, instanceGen, mountSeq, inspectEntryMeta) {
		c.inspectActive.Delete(poolSID)
		c.NotifyLocal()
	}
}

// CancelInspectPollersBySurface 取消指定表面标识列表上的全部检视轮询。
func (c *Controller) CancelInspectPollersBySurface(surfaceIDs ...string) {
	if c == nil || len(surfaceIDs) == 0 {
		return
	}
	c.inspectCancels.Range(func(k, v any) bool {
		if cur, ok := inspectEntryMeta(v); ok && slices.Contains(surfaceIDs, cur.SurfaceID) {
			if c.inspectCancels.CompareAndDelete(k, v) {
				c.inspectActive.Delete(k)
				if cur.Cancel != nil {
					cur.Cancel()
				}
			}
		}
		return true
	})
}

// CancelAllInspectPollers 取消当前控制器内所有活跃元素检视轮询。
func (c *Controller) CancelAllInspectPollers() {
	if c == nil {
		return
	}
	c.inspectCancels.Range(func(k, v any) bool {
		if c.inspectCancels.CompareAndDelete(k, v) {
			c.inspectActive.Delete(k)
			if cur, ok := inspectEntryMeta(v); ok && cur.Cancel != nil {
				cur.Cancel()
			}
		}
		return true
	})
}

// CompareAndInstallInspectPoller 以单调 CAS 安装新检视轮询，拒绝低代际或低 MountSeq 覆盖已安装的更新任务。
func CompareAndInstallInspectPoller(
	m *sync.Map,
	key string,
	entry any,
	meta func(any) (InspectPollerMeta, bool),
) bool {
	cand, ok := meta(entry)
	if m == nil || !ok {
		return false
	}
	for {
		existing, loaded := m.LoadOrStore(key, entry)
		if !loaded {
			return true
		}
		cur, okCur := meta(existing)
		if okCur && (cur.InstanceGen > cand.InstanceGen ||
			(cur.InstanceGen == cand.InstanceGen && cur.MountSeq > cand.MountSeq)) {
			return false
		}
		if m.CompareAndSwap(key, existing, entry) {
			if okCur && cur.Cancel != nil {
				cur.Cancel()
			}
			return true
		}
	}
}

// CancelInspectPollerIfMatching 仅当槽位轮询不晚于来源代际与 MountSeq 时才取消，防止旧事件误杀新轮询。
func CancelInspectPollerIfMatching(
	m *sync.Map,
	key string,
	instanceGen, mountSeq uint64,
	meta func(any) (InspectPollerMeta, bool),
) bool {
	if m == nil || key == "" {
		return false
	}
	existing, ok := m.Load(key)
	if !ok {
		return false
	}
	cur, okCur := meta(existing)
	if !okCur {
		return false
	}
	if instanceGen > 0 && cur.InstanceGen > instanceGen {
		return false
	}
	if instanceGen > 0 && cur.InstanceGen == instanceGen && mountSeq > 0 && cur.MountSeq > mountSeq {
		return false
	}
	if m.CompareAndDelete(key, existing) {
		if cur.Cancel != nil {
			cur.Cancel()
		}
		return true
	}
	return false
}

// FormatInspectPrompt 将元素检视捕获结果格式化为面向对话草稿的紧凑 Markdown 上下文块。
func FormatInspectPrompt(capData *deskweb.InspectCapture) string {
	if capData == nil {
		return ""
	}
	var b strings.Builder
	b.WriteString("Selected element from the built-in browser:\n")
	if u := strings.TrimSpace(capData.URL); u != "" {
		fmt.Fprintf(&b, "- URL: %s\n", u)
	}
	if title := strings.TrimSpace(capData.Title); title != "" {
		fmt.Fprintf(&b, "- Title: %s\n", title)
	}
	if sel := strings.TrimSpace(capData.Selector); sel != "" {
		fmt.Fprintf(&b, "- Selector: `%s`\n", sel)
	}
	if tag := strings.TrimSpace(capData.Tag); tag != "" {
		fmt.Fprintf(&b, "- Tag: `<%s>`\n", tag)
	}
	if txt := strings.TrimSpace(capData.Text); txt != "" {
		fmt.Fprintf(&b, "- Text: %s\n", singleLineClamp(txt, 240))
	}
	if len(capData.Styles) > 0 {
		keys := make([]string, 0, len(capData.Styles))
		for k := range capData.Styles {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		var pairs []string
		for _, k := range keys {
			if v := strings.TrimSpace(capData.Styles[k]); v != "" {
				pairs = append(pairs, fmt.Sprintf("%s: %s", k, v))
			}
		}
		if len(pairs) > 0 {
			fmt.Fprintf(&b, "- Computed styles: `%s`\n", strings.Join(pairs, "; "))
		}
	}
	if html := strings.TrimSpace(capData.OuterHTML); html != "" {
		fmt.Fprintf(&b, "\n```html\n%s\n```\n", html)
	}
	return b.String()
}

func cloneInspectCapture(src *deskweb.InspectCapture) *deskweb.InspectCapture {
	if src == nil {
		return nil
	}
	cp := *src
	if len(src.Styles) > 0 {
		cp.Styles = make(map[string]string, len(src.Styles))
		for k, v := range src.Styles {
			cp.Styles[k] = v
		}
	}
	return &cp
}

func singleLineClamp(s string, maxRunes int) string {
	var b strings.Builder
	prevSpace := true
	for _, r := range s {
		if r < 0x20 || r == 0x7f || r == ' ' || r == '\t' {
			if !prevSpace {
				b.WriteByte(' ')
				prevSpace = true
			}
			continue
		}
		b.WriteRune(r)
		prevSpace = false
	}
	out := strings.TrimSpace(b.String())
	if maxRunes <= 0 || utf8.RuneCountInString(out) <= maxRunes {
		return out
	}
	return string([]rune(out)[:maxRunes])
}
