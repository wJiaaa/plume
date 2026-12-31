// surface_skeleton.go 为隔离 HTML 插件视图提供冷启动骨架屏覆盖层、挂载失败回退空态、
// 原生轻槽位首推宽限与展示缓存读取，骨架屏绘制于 ui.WebView 的 scene.OpHole 之后并在就绪后 180ms 淡出卸载严格 0fps 停钟。
package htmlhost

import (
	"context"
	"strings"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/uischema"

	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const (
	surfaceSkeletonFadeDur      = 180 * time.Millisecond
	surfaceReadyFallbackDelay   = 900 * time.Millisecond
	surfaceReadyHardTimeout     = 2500 * time.Millisecond
	nativeSlotReadyGrace        = 1500 * time.Millisecond
	welcomeLineAutoUnmountDelay = 250 * time.Millisecond
)

// IsSurfaceReady 报告指定隔离 HTML 视图是否已完成首帧就绪上报（就绪前由原生统一骨架屏覆盖防白框）。
func (m *Manager) IsSurfaceReady(surfaceID string) bool {
	if surfaceID = strings.TrimSpace(surfaceID); m == nil || m.st == nil || surfaceID == "" {
		return false
	}
	m.mu.RLock()
	inst := m.st.instances[surfaceID]
	ready := inst != nil && inst.ready
	m.mu.RUnlock()
	return ready
}

// MarkSurfaceReady 标记指定隔离 HTML 视图已完成首帧绘制，解锁后通知 Retained 视图撤除原生骨架遮罩。
func (m *Manager) MarkSurfaceReady(surfaceID string) {
	m.markSurfaceReadyForSeq(surfaceID, 0)
}

func (m *Manager) markSurfaceReadyForSeq(surfaceID string, mountSeq uint64) {
	if surfaceID = strings.TrimSpace(surfaceID); m == nil || m.st == nil || surfaceID == "" {
		return
	}
	changed := false
	m.mu.Lock()
	if !m.st.closed {
		if inst := m.st.instances[surfaceID]; inst != nil && !inst.ready && (mountSeq == 0 || inst.mountSeq == mountSeq) {
			inst.ready = true
			changed = true
		}
	}
	m.mu.Unlock()
	if changed {
		m.invalidate()
	}
}

// attachSurfaceReadyGuard 为真实 WebView 挂载安全兜底阀：若页面脚本异常或未主动调用 window.plume.ready()，
// 在加载完成后的短兜底延迟或硬超时到期后自动放行，严防永久停留在原生骨架屏；所有监听与计时器严格随 mountCtx 回收。
func (m *Manager) attachSurfaceReadyGuard(mountCtx context.Context, wv *mygo.WebView, surfaceID string, mountSeq uint64) {
	if wv == nil || mountCtx == nil {
		return
	}
	pg := wv.Page()
	if pg == nil {
		return
	}
	var offFinish, offFail atomic.Pointer[func()]
	cleanup := func() {
		if fn := offFinish.Swap(nil); fn != nil && *fn != nil {
			(*fn)()
		}
		if fn := offFail.Swap(nil); fn != nil && *fn != nil {
			(*fn)()
		}
	}
	scheduleFallback := func(delay time.Duration) {
		if delay <= 0 {
			m.markSurfaceReadyForSeq(surfaceID, mountSeq)
			return
		}
		go func() {
			timer := time.NewTimer(delay)
			defer timer.Stop()
			select {
			case <-mountCtx.Done():
			case <-timer.C:
				m.markSurfaceReadyForSeq(surfaceID, mountSeq)
			}
		}()
	}
	finishUnsub := pg.OnDidFinishLoad(func() {
		cleanup()
		scheduleFallback(surfaceReadyFallbackDelay)
	})
	offFinish.Store(&finishUnsub)
	failUnsub := pg.OnDidFailLoad(func(*mygo.LoadError) {
		cleanup()
		m.markSurfaceReadyForSeq(surfaceID, mountSeq)
	})
	offFail.Store(&failUnsub)
	go func() {
		timer := time.NewTimer(surfaceReadyHardTimeout)
		defer timer.Stop()
		select {
		case <-mountCtx.Done():
			cleanup()
		case <-timer.C:
			cleanup()
			m.markSurfaceReadyForSeq(surfaceID, mountSeq)
		}
	}()
}

// RenderSurfaceLoadingOverlay 在 WebView 未就绪时叠加原生骨架屏，并在 IsSurfaceReady 置位后
// 执行 180ms EaseOutCubic 平滑交叉淡出（减弱动效下零帧瞬切），淡出结束彻底卸载确保稳态 0fps。
func RenderSurfaceLoadingOverlay(
	r ui.Reader[theme.Palette],
	mgr *Manager,
	ver *ui.Signal[uint64],
	desc SurfaceDescriptor,
) {
	initialReady := mgr.IsSurfaceReady(desc.SurfaceID)
	mounted := ui.NewSignal(!initialReady)
	fadeAlpha := ui.NewSignal(float32(1))
	reducedFn := theme.ReducedOf(r)

	fading := false
	var elapsed time.Duration
	loop := ui.OnFrame(func(f ui.Frame) bool {
		if !fading {
			return false
		}
		if ui.Untrack(reducedFn) {
			fading = false
			fadeAlpha.Set(0)
			mounted.Set(false)
			return false
		}
		if f.Delta > 0 {
			elapsed += f.Delta
		}
		t := float32(elapsed.Seconds() / surfaceSkeletonFadeDur.Seconds())
		inv := max(float32(0), 1-t)
		alpha := inv * inv * inv
		if t >= 1 || alpha <= 0.015 {
			fading = false
			fadeAlpha.Set(0)
			mounted.Set(false)
			return false
		}
		// EaseOutCubic：前段轻快掀开，尾段低于 1.5% 立刻吸附归零并卸载停钟，杜绝残留极微 alpha。
		fadeAlpha.Set(alpha)
		return true
	})
	loop.Stop()

	prevReady := initialReady
	firstWatch := true
	ui.Watch(ver.Get, func(_, _ uint64) {
		if firstWatch {
			firstWatch = false
			return
		}
		nowReady := mgr.IsSurfaceReady(desc.SurfaceID)
		if nowReady == prevReady {
			return
		}
		prevReady = nowReady
		if !nowReady {
			fading = false
			elapsed = 0
			loop.Stop()
			fadeAlpha.Set(1)
			mounted.Set(true)
			return
		}
		if !mounted.Peek() {
			return
		}
		if ui.Untrack(reducedFn) {
			fading = false
			loop.Stop()
			fadeAlpha.Set(0)
			mounted.Set(false)
			return
		}
		fading = true
		elapsed = 0
		loop.Start()
	})
	ui.OnCleanup(func() {
		fading = false
		loop.Stop()
	})

	ui.Show(mounted.Get, func() {
		renderSurfaceLoadingSkeletonWithOpacity(r, desc, fadeAlpha)
	})
}

func renderSurfaceLoadingSkeleton(r ui.Reader[theme.Palette], desc SurfaceDescriptor) {
	renderSurfaceLoadingSkeletonWithOpacity(r, desc, nil)
}

func renderSurfaceLoadingSkeletonWithOpacity(
	r ui.Reader[theme.Palette],
	desc SurfaceDescriptor,
	fadeAlpha *ui.Signal[float32],
) {
	keyPrefix := "ext-wv-sk-" + desc.SurfaceID
	attrs := []s.Attr{
		s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Bottom(0),
		s.Width(s.Fill), s.Height(s.Fill), s.Overflow(s.Clip),
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			bg := cur.Shell
			if desc.Slot == uischema.SlotSettings {
				bg = settingsCanvasColor(cur)
			}
			return s.Background(bg)
		}),
	}
	if fadeAlpha != nil {
		attrs = append(attrs, s.Dynamic(func() s.Attr {
			return s.Opacity(fadeAlpha.Get())
		}))
	}
	ui.Column().Key(keyPrefix).Role(ui.RoleStatus).Style(attrs...).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Padding(theme.Space4, 0), s.Gap(theme.Space12)).Children(func() {
			feedback.SkeletonCard(keyPrefix+"-c1", 3)
			feedback.SkeletonCard(keyPrefix+"-c2", 2)
		})
	})
}

func (m *Manager) nativeSlotGrace() time.Duration {
	if m != nil && m.nativeSlotGraceDur > 0 {
		return m.nativeSlotGraceDur
	}
	return nativeSlotReadyGrace
}

// scheduleNativeSlotGrace 在 native_settings MountUI 成功后启动受 lifeCtx 绑定的首推宽限计时器，
// 防止插件返回成功但从未推送文档时界面永久滞留骨架屏。
func (m *Manager) scheduleNativeSlotGrace(surfaceID string, mountSeq uint64) {
	if m == nil || m.lifeCtx == nil || surfaceID == "" || mountSeq == 0 {
		return
	}
	dur := m.nativeSlotGrace()
	go func() {
		timer := time.NewTimer(dur)
		defer timer.Stop()
		select {
		case <-m.lifeCtx.Done():
			return
		case <-timer.C:
			m.expireNativeSlotGrace(surfaceID, mountSeq)
		}
	}()
}

func (m *Manager) expireNativeSlotGrace(surfaceID string, mountSeq uint64) {
	if m == nil || m.st == nil {
		return
	}
	expired := false
	m.mu.Lock()
	if !m.st.closed {
		if cur, ok := m.st.nativeMounts[surfaceID]; ok && cur.mountSeq == mountSeq && !cur.pending && !cur.graceExpired {
			cur.graceExpired = true
			m.st.nativeMounts[surfaceID] = cur
			expired = true
		}
	}
	m.mu.Unlock()
	if expired && m.lifeCtx.Err() == nil {
		m.invalidate()
	}
}

// IsNativeSlotLoading 报告指定原生轻槽位是否仍在等待首次 MountUI 返回或首推文档宽限期内。
// 一旦挂载失败进入退避、被撤销，或宽限到期仍无文档，返回 false 以立即撤除加载骨架。
func (m *Manager) IsNativeSlotLoading(surfaceID, generation string) bool {
	surfaceID = strings.TrimSpace(surfaceID)
	if m == nil || m.st == nil || surfaceID == "" {
		return false
	}
	genKey := FirstNonEmptyStr(generation, "gen0")
	m.mu.RLock()
	if m.st.closed {
		m.mu.RUnlock()
		return false
	}
	rec, ok := m.st.nativeMounts[surfaceID]
	m.mu.RUnlock()
	return ok && rec.genKey == genKey && (rec.pending || !rec.graceExpired)
}

// IsNativeSlotUsable 报告指定声明式原生轻槽位当前是否仍可加载或已就绪；
// 当同代际 MountUI 已失败进入退避，或挂载成功且首推宽限期已过仍无文档时返回 false，供详情页隐藏不可用配置区。
func (m *Manager) IsNativeSlotUsable(surfaceID, generation string) bool {
	surfaceID = strings.TrimSpace(surfaceID)
	if m == nil || m.st == nil || surfaceID == "" {
		return true
	}
	genKey := FirstNonEmptyStr(generation, "gen0")
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.st.closed {
		return false
	}
	if rec, ok := m.st.nativeMounts[surfaceID]; ok && rec.genKey == genKey {
		return rec.pending || !rec.graceExpired
	}
	if fb, ok := m.st.mountBackoffs[surfaceID]; ok && fb.genKey == genKey && fb.failures > 0 {
		return false
	}
	return true
}

type cachedSlotReader interface {
	CachedComposerItem(pluginID, slotID, generation string) (uischema.Document, string, bool)
	CachedWelcomeLine(pluginID, slotID, generation, locale string) (uischema.Document, bool)
}

// CachedComposerItem 查询同安装代际下的持久化 composer_item 展示缓存。
func (m *Manager) CachedComposerItem(pluginID, slotID, generation string) (uischema.Document, string, bool) {
	if m == nil || m.cfg.Runtime == nil {
		return uischema.Document{}, "", false
	}
	reader, ok := m.cfg.Runtime.(cachedSlotReader)
	if !ok || reader == nil {
		return uischema.Document{}, "", false
	}
	return reader.CachedComposerItem(pluginID, slotID, generation)
}

// CachedWelcomeLine 查询同安装代际、同语言且当日有效的持久化 welcome_line 展示缓存。
func (m *Manager) CachedWelcomeLine(pluginID, slotID, generation, locale string) (uischema.Document, bool) {
	if m == nil || m.cfg.Runtime == nil {
		return uischema.Document{}, false
	}
	reader, ok := m.cfg.Runtime.(cachedSlotReader)
	if !ok || reader == nil {
		return uischema.Document{}, false
	}
	return reader.CachedWelcomeLine(pluginID, slotID, generation, locale)
}

func (m *Manager) scheduleWelcomeLineUnmount(pluginID, instanceGen, surfaceID string, mountSeq uint64) {
	if m == nil || m.cfg.Runtime == nil || pluginID == "" || instanceGen == "" || surfaceID == "" {
		return
	}
	go func() {
		timer := time.NewTimer(welcomeLineAutoUnmountDelay)
		defer timer.Stop()
		select {
		case <-m.lifeCtx.Done():
			return
		case <-timer.C:
		}
		m.mu.RLock()
		stillSame := !m.st.closed && m.st.nativeMounts[surfaceID].mountSeq == mountSeq
		m.mu.RUnlock()
		if !stillSame {
			return
		}
		uCtx, cancel := context.WithTimeout(m.lifeCtx, unmountRPCTimeout)
		defer cancel()
		// 卸载通知仅用于归还宿主挂载计数以允许 onDemand 插件正常空闲退出，插件已停止时错误无害。
		_ = m.cfg.Runtime.UnmountUI(uCtx, pluginID, instanceGen, pluginapi.UIUnmountBody{
			SurfaceID: surfaceID,
			MountSeq:  mountSeq,
			Reason:    "welcome_line_cached",
		})
	}()
}

// RenderHTMLSurfaceFallback 在隔离 HTML WebView 不可用或恢复挂载失败时渲染调用方自定义回退或标准空态占位卡片。
func RenderHTMLSurfaceFallback(
	r ui.Reader[theme.Palette],
	desc SurfaceDescriptor,
	title string,
	heightAttr s.Attr,
	err error,
	fallback func(),
) {
	if fallback != nil {
		fallback()
		return
	}
	subtitle := locales.ExtSurfaceIsolatedReady
	if err != nil {
		errText := err.Error()
		subtitle = func() string { return errText }
	}
	ui.Column().Key("ext-wv-fb-"+desc.SurfaceID).Style(
		s.Width(s.Fill), heightAttr, s.BorderWidth(1), s.Overflow(s.Clip),
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			return s.Of(s.Background(cur.Card), s.BorderColor(cur.LineSoft), s.Radius(cur.RCard))
		}),
	).Children(func() {
		feedback.EmptyState(feedback.EmptySpec{
			Key:      "ext-wv-empty-" + desc.SurfaceID,
			Icon:     icons.ByName(desc.Icon),
			Title:    func() string { return title },
			Subtitle: subtitle,
		})
	})
}
