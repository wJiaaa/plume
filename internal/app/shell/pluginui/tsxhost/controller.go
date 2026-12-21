// controller.go 在主 UI 线程零锁管理外部 TSX 表面实例缓存、PlumeHost 异步 ui.rpc 桥接、主题同步与卸载回收。
package tsxhost

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"time"

	tsx "github.com/egoist/mygo-tsx"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/uischema"

	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

type surfaceCacheKey struct {
	surfaceID  string
	pluginID   string
	generation string
	entry      string
}

type mountedIdentity struct {
	instanceGen string
	mountSeq    uint64
}

type surfaceRecord struct {
	key                  surfaceCacheKey
	spec                 MountSpec
	app                  *tsx.App
	viewFn               func()
	darkMode             *ui.Signal[bool]
	locale               *ui.Signal[string]
	pointerCursor        *ui.Signal[bool]
	bridge               *pluginHostBridge
	identity             atomic.Pointer[mountedIdentity]
	mounting             atomic.Pointer[mountFlight]
	modalStyle           atomic.Pointer[ModalStyle]
	lastTrustedInputNano atomic.Int64
	renderToken          atomic.Uint64
	closed               atomic.Bool
}

// pluginHostBridge 通过 app.BindAs("PlumeHost", ...) 暴露给外部 TSX 插件调用宿主能力与后端 ui.rpc。
type pluginHostBridge struct {
	host *Host
	rec  *surfaceRecord
}

// Info 返回当前挂载表面的只读元信息（插件 ID、槽位、语言与代际）。
func (b *pluginHostBridge) Info() SurfaceInfo {
	loc := "zh-Hans"
	if b.rec != nil && b.rec.locale != nil {
		loc = normalizeLocale(b.rec.locale.Peek())
	} else if b.host != nil && b.host.Locale != nil {
		loc = normalizeLocale(b.host.Locale())
	}
	return SurfaceInfo{
		PluginID:   b.rec.spec.PluginID,
		SurfaceID:  b.rec.spec.SurfaceID,
		SlotID:     b.rec.spec.SlotID,
		Slot:       string(b.rec.spec.UISlot),
		Locale:     loc,
		Generation: b.rec.spec.Generation,
	}
}

// Notify 通过宿主统一轻提示通道向用户展示简短操作反馈。
func (b *pluginHostBridge) Notify(message, tone string) {
	msg := strings.TrimSpace(message)
	if msg == "" || b.host == nil || b.host.Notify == nil {
		return
	}
	b.host.Notify(b.rec.spec.PluginID, msg, strings.TrimSpace(tone))
}

// Controller 仅在主 UI 线程读写，零互斥锁管理所有外部 TSX 视图表面的挂载缓存与清理；
// liveSurfaces 以写时复制不可变快照暴露给后台事件推送与代际重置路径安全只读访问。
type Controller struct {
	host         Host
	surfaces     map[string]*surfaceRecord
	liveSurfaces atomic.Pointer[map[string]*surfaceRecord]
}

// New 构造主线程独占的 TSX 视图宿主控制器。
func New(host Host) *Controller {
	ctrl := &Controller{
		host:     host,
		surfaces: make(map[string]*surfaceRecord),
	}
	ctrl.publishLiveSnapshot()
	return ctrl
}

func (c *Controller) publishLiveSnapshot() {
	snap := make(map[string]*surfaceRecord, len(c.surfaces))
	for k, v := range c.surfaces {
		snap[k] = v
	}
	c.liveSurfaces.Store(&snap)
}

// Render 挂载并渲染单个外部插件的 presentation="tsx" 视图；来源受限或资产缺失时安全降级为空态反馈。
func (c *Controller) Render(spec MountSpec, fillHeight bool) {
	if c == nil {
		return
	}
	if !IsAllowedOrigin(spec.Origin) {
		renderFallbackCard(spec, ErrOriginBlocked.Error(), fillHeight)
		return
	}
	rec, err := c.ensureSurface(spec)
	if err != nil {
		if c.host.OnError != nil {
			c.host.OnError(spec.PluginID, err)
		}
		renderFallbackCard(spec, err.Error(), fillHeight)
		return
	}

	// 将当前窗口 Plume 主题明暗态与活跃语言同步至 TSX 共享信号，确保自绘部件与文案零重建跟随换肤/切换语言。
	r := theme.Reader()
	ui.Watch(func() bool {
		return r.Get().DarkMix >= 0.5
	}, func(nextDark, _ bool) {
		if rec.darkMode.Peek() != nextDark {
			rec.darkMode.Set(nextDark)
		}
	})
	if c.host.Locale != nil {
		ui.Watch(c.host.Locale, func(nextLoc, _ string) {
			norm := normalizeLocale(nextLoc)
			if rec.locale.Peek() != norm {
				rec.locale.Set(norm)
			}
		})
	}
	ctrlCursor := theme.ControlCursor()
	ui.Watch(func() bool {
		return ctrlCursor() == s.CursorPointer
	}, func(nextPtr, _ bool) {
		if rec.pointerCursor.Peek() != nextPtr {
			rec.pointerCursor.Set(nextPtr)
		}
	})
	if spec.UISlot == uischema.SlotPage || spec.UISlot == uischema.SlotSettings {
		token := rec.renderToken.Add(1)
		sid := rec.key.surfaceID
		ui.OnCleanup(func() {
			c.unmountSurfaceIfToken(sid, token, "view_unmounted")
		})
	}

	containerStyle := []s.Attr{s.Width(s.Fill)}
	if fillHeight {
		containerStyle = append(containerStyle, s.Grow(1), s.MinHeight(0), s.Overflow(s.Clip))
	}
	container := ui.Column().Key("ext-tsx-" + rec.key.surfaceID + "-" + rec.key.generation).Style(containerStyle...)
	// 捕获阶段观测容器及子树内全部真实点击与按键事件（先于子元素 onClick 触发，不截留事件、不响应悬停），用于受信任手势窗口鉴权。
	container.OnPressInside(func() {
		rec.markTrustedInput()
	})
	container.ObserveInput(func(ev ui.InputEvent) {
		switch ev.Kind {
		case ui.InputPointerDown, ui.InputPointerUp, ui.InputKeyDown, ui.InputKeyUp:
			rec.markTrustedInput()
		}
	})
	container.Children(func() {
		// 用 Untrack 隔离外层动态容器（如面板/设置页切换）对 TSX 内部挂载信号的意外订阅。
		ui.Untrack(func() int {
			rec.viewFn()
			return 0
		})
	})
}

func (c *Controller) unmountSurfaceIfToken(surfaceID string, token uint64, reason string) {
	if c == nil {
		return
	}
	rec, ok := c.surfaces[strings.TrimSpace(surfaceID)]
	if !ok || rec == nil || rec.renderToken.Load() != token {
		return
	}
	c.UnmountSurface(surfaceID, reason)
}

// UnmountSurface 关闭并清理指定表面 ID 的 TSX 实例，并异步通知插件后端执行 UnmountUI。
func (c *Controller) UnmountSurface(surfaceID, reason string) {
	if c == nil {
		return
	}
	sid := strings.TrimSpace(surfaceID)
	rec, ok := c.surfaces[sid]
	if !ok {
		return
	}
	delete(c.surfaces, sid)
	c.publishLiveSnapshot()
	c.closeRecord(rec, reason)
}

// UnmountPlugin 关闭并清理属于目标插件的全部 TSX 实例。
func (c *Controller) UnmountPlugin(pluginID, reason string) {
	if c == nil {
		return
	}
	pid := strings.TrimSpace(pluginID)
	removed := make([]*surfaceRecord, 0, 2)
	for sid, rec := range c.surfaces {
		if rec.spec.PluginID != pid {
			continue
		}
		delete(c.surfaces, sid)
		removed = append(removed, rec)
	}
	if len(removed) == 0 {
		return
	}
	c.publishLiveSnapshot()
	for _, rec := range removed {
		c.closeRecord(rec, reason)
	}
}

// Close 关闭全部活跃 TSX 实例并清空表面表。
func (c *Controller) Close() {
	if c == nil {
		return
	}
	removed := make([]*surfaceRecord, 0, len(c.surfaces))
	for sid, rec := range c.surfaces {
		delete(c.surfaces, sid)
		removed = append(removed, rec)
	}
	c.publishLiveSnapshot()
	for _, rec := range removed {
		c.closeRecord(rec, "host_closed")
	}
}

func (c *Controller) ensureSurface(spec MountSpec) (*surfaceRecord, error) {
	if c.host.StagedUIAssets == nil {
		return nil, errors.New("staged uiAssets resolver unavailable")
	}
	stagedDir, stagedGen, assets, ok := c.host.StagedUIAssets(spec.PluginID)
	if !ok || strings.TrimSpace(stagedDir) == "" {
		return nil, errors.New("staged uiAssets not ready for plugin")
	}
	gen := strings.TrimSpace(stagedGen)
	if gen == "" {
		gen = strings.TrimSpace(spec.Generation)
	}
	spec.Generation = gen
	key := surfaceCacheKey{
		surfaceID:  strings.TrimSpace(spec.SurfaceID),
		pluginID:   strings.TrimSpace(spec.PluginID),
		generation: gen,
		entry:      strings.TrimSpace(spec.Entry),
	}
	if cur, exists := c.surfaces[key.surfaceID]; exists {
		if cur.key == key && !cur.closed.Load() {
			return cur, nil
		}
		delete(c.surfaces, key.surfaceID)
		c.publishLiveSnapshot()
		c.closeRecord(cur, "generation_replaced")
	}

	memFS, relEntry, err := buildStagedTSXFS(stagedDir, assets, spec.Entry)
	if err != nil {
		return nil, err
	}
	darkInitial := false
	if r := theme.Reader(); r != nil {
		darkInitial = r.Peek().DarkMix >= 0.5
	}
	darkSig := ui.NewSignal(darkInitial)
	localeInitial := "zh-Hans"
	if c.host.Locale != nil {
		localeInitial = normalizeLocale(ui.Untrack(c.host.Locale))
	}
	localeSig := ui.NewSignal(localeInitial)
	pointerInitial := ui.Untrack(func() bool {
		return theme.ControlCursor()() == s.CursorPointer
	})
	pointerSig := ui.NewSignal(pointerInitial)

	app := tsx.New(tsx.Options{
		FS:          memFS,
		Entry:       relEntry,
		MemoryLimit: DefaultMemoryLimitBytes,
		OnError: func(runErr error) {
			if c.host.OnError != nil {
				c.host.OnError(spec.PluginID, runErr)
			}
		},
	})
	rec := &surfaceRecord{
		key:           key,
		spec:          spec,
		app:           app,
		darkMode:      darkSig,
		locale:        localeSig,
		pointerCursor: pointerSig,
	}
	rec.bridge = &pluginHostBridge{host: &c.host, rec: rec}

	app.BindAs("PlumeHost", rec.bridge)
	tsx.BindSignal(app, "darkMode", darkSig)
	tsx.BindSignal(app, "locale", localeSig)
	tsx.BindSignal(app, "pointerCursor", pointerSig)
	registerPlumeWidgets(app, &c.host, rec)
	rec.viewFn = app.ViewFunc(relEntry)

	c.surfaces[key.surfaceID] = rec
	c.publishLiveSnapshot()
	return rec, nil
}

func (c *Controller) closeRecord(rec *surfaceRecord, reason string) {
	if rec == nil || !rec.closed.CompareAndSwap(false, true) {
		return
	}
	if rec.app != nil {
		rec.app.Close()
	}
	id := rec.identity.Load()
	if id == nil || c.host.UnmountUI == nil {
		return
	}
	unmountFn := c.host.UnmountUI
	pluginID := rec.spec.PluginID
	instGen := id.instanceGen
	body := pluginapi.UIUnmountBody{
		SurfaceID: rec.spec.SurfaceID,
		Reason:    strings.TrimSpace(reason),
		MountSeq:  id.mountSeq,
	}
	go func() {
		// UnmountUI 通知后端释放槽位状态，超时受控，不阻塞 UI 主线程卸载。
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = unmountFn(ctx, pluginID, instGen, body) // 清理路径尽力通知后端，进程已退出时可安全忽略
	}()
}

func renderFallbackCard(spec MountSpec, detail string, fillHeight bool) {
	r := theme.Reader()
	title := strings.TrimSpace(spec.Title)
	if title == "" {
		title = strings.TrimSpace(spec.DisplayName)
	}
	if title == "" {
		title = strings.TrimSpace(spec.PluginID)
	}
	heightAttr := s.MinHeight(180)
	if fillHeight {
		heightAttr = s.Grow(1)
	}
	ui.Column().Key("ext-tsx-fb-"+spec.SurfaceID).Style(
		s.Width(s.Fill), heightAttr, s.BorderWidth(1), s.Overflow(s.Clip),
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			return s.Of(s.Background(cur.Card), s.BorderColor(cur.LineSoft), s.Radius(cur.RCard))
		}),
	).Children(func() {
		feedback.EmptyState(feedback.EmptySpec{
			Key:      "ext-tsx-empty-" + spec.SurfaceID,
			Icon:     icons.ByName(spec.Icon),
			Title:    func() string { return title },
			Subtitle: func() string { return detail },
		})
	})
}
