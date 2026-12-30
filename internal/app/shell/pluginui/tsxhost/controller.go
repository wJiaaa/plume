// controller.go 在主 UI 线程零锁管理外部 TSX 表面实例缓存、PlumeHost 异步 ui.rpc 桥接、主题同步与卸载回收。
package tsxhost

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"sync/atomic"
	"time"

	tsx "github.com/egoist/mygo-tsx"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/uischema"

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
	reducedMotion        *ui.Signal[bool]
	sessionID            *ui.Signal[string]
	themeTokens          *ui.Signal[ThemeTokens]
	windowActive         *ui.Signal[bool]
	windowHidden         *ui.Signal[bool]
	surfaceVisible       *ui.Signal[bool]
	surfaceWidth         *ui.Signal[float64]
	surfaceHeight        *ui.Signal[float64]
	fontSize             *ui.Signal[float64]
	permissionMode       *ui.Signal[string]
	mountFailed          *ui.Signal[bool]
	uiCtx                *ui.Context
	bridge               *pluginHostBridge
	createdSeq           uint64
	initialSeqUsed       atomic.Bool
	hasPanelScope        atomic.Bool
	panelScopeSeq        atomic.Uint64
	latestMountSeq       atomic.Uint64
	lastStoppedGen       atomic.Uint64
	unboundedResetEpoch  atomic.Uint64
	lifeCtx              context.Context
	lifeCancel           context.CancelFunc
	sessionIDAtomic      atomic.Pointer[string]
	windowIDAtomic       atomic.Pointer[string]
	popoutAtomic         atomic.Bool
	contextRaw           atomic.Pointer[[]byte]
	lastToolCardRaw      atomic.Pointer[[]byte]
	pendingMounted       atomic.Pointer[map[string]any]
	pendingToolCardRaw   atomic.Pointer[[]byte]
	pendingSessionDelRaw atomic.Pointer[[]byte]
	initialStateRaw      atomic.Pointer[[]byte]
	identity             atomic.Pointer[mountedIdentity]
	mounting             atomic.Pointer[mountFlight]
	modalStyle           atomic.Pointer[ModalStyle]
	lastTrustedInputNano atomic.Int64
	renderToken          atomic.Uint64
	openOverlays         atomic.Int32
	openModals           atomic.Int32
	viewMounted          atomic.Bool
	closed               atomic.Bool
}

func (rec *surfaceRecord) currentMountSeq() uint64 {
	if rec == nil {
		return 0
	}
	if id := rec.identity.Load(); id != nil && id.mountSeq > 0 {
		return id.mountSeq
	}
	if seq := rec.latestMountSeq.Load(); seq > 0 {
		return seq
	}
	return rec.createdSeq
}

func (rec *surfaceRecord) currentSessionID() string {
	if rec == nil {
		return ""
	}
	if ptr := rec.sessionIDAtomic.Load(); ptr != nil {
		return *ptr
	}
	return strings.TrimSpace(rec.spec.SessionID)
}

func (rec *surfaceRecord) storeSessionID(sid string) {
	if rec == nil {
		return
	}
	clean := strings.TrimSpace(sid)
	rec.sessionIDAtomic.Store(&clean)
}

func (rec *surfaceRecord) currentContextRaw() []byte {
	if rec == nil {
		return nil
	}
	if ptr := rec.contextRaw.Load(); ptr != nil {
		return *ptr
	}
	return nil
}

func (rec *surfaceRecord) storeContextRaw(raw json.RawMessage) {
	if rec == nil {
		return
	}
	cp := bytes.Clone(bytes.TrimSpace(raw))
	rec.contextRaw.Store(&cp)
}

func (rec *surfaceRecord) currentInitialStateRaw() []byte {
	if rec == nil {
		return nil
	}
	if ptr := rec.initialStateRaw.Load(); ptr != nil {
		return *ptr
	}
	return nil
}

// pluginHostBridge 通过 app.BindAs("PlumeHost", ...) 暴露给外部 TSX 插件调用宿主能力与后端 ui.rpc。
type pluginHostBridge struct {
	host *Host
	ctrl *Controller
	rec  *surfaceRecord
}

// Info 返回当前挂载表面的只读元信息（插件 ID、槽位、语言、代际、当前会话与初始上下文）。
func (b *pluginHostBridge) Info() SurfaceInfo {
	if b == nil || b.rec == nil {
		return SurfaceInfo{Locale: "zh-Hans"}
	}
	loc := "zh-Hans"
	if b.rec.locale != nil {
		loc = normalizeLocale(b.rec.locale.Peek())
	} else if b.host != nil && b.host.Lifecycle.Locale != nil {
		loc = normalizeLocale(b.host.Lifecycle.Locale())
	}
	return SurfaceInfo{
		PluginID:   b.rec.spec.PluginID,
		SurfaceID:  b.rec.spec.SurfaceID,
		SlotID:     b.rec.spec.SlotID,
		Slot:       string(b.rec.spec.UISlot),
		Locale:     loc,
		Generation: b.rec.spec.Generation,
		SessionID:  b.rec.currentSessionID(),
		Context:    decodeJSONAny(b.rec.currentContextRaw()),
	}
}

// Notify 通过宿主统一轻提示通道向用户展示简短操作反馈。
func (b *pluginHostBridge) Notify(message, tone string) {
	msg := strings.TrimSpace(message)
	if msg == "" || b.host == nil || b.host.Lifecycle.Notify == nil {
		return
	}
	b.host.Lifecycle.Notify(b.rec.spec.PluginID, msg, strings.TrimSpace(tone))
}

// Controller 仅在主 UI 线程读写，零互斥锁管理所有外部 TSX 视图表面的挂载缓存与清理；
// liveSurfaces 以写时复制不可变快照暴露给后台事件推送与代际重置路径安全只读访问。
type Controller struct {
	host            Host
	baseCtx         context.Context
	baseCancel      context.CancelFunc
	surfaces        map[string]*surfaceRecord
	liveSurfaces    atomic.Pointer[map[string]*surfaceRecord]
	viewCache       atomic.Pointer[map[tsxViewCacheKey][]byte]
	authorizedPaths atomic.Pointer[map[string]map[string]struct{}]
	keepAlive       *PageKeepAlive
	assetImages     pluginAssetImageStore
	localStore      pluginLocalStore
}

// New 构造主线程独占的 TSX 视图宿主控制器。
func New(host Host) *Controller {
	baseCtx, baseCancel := context.WithCancel(resolveBaseCtx(host.Lifecycle.BaseCtx))
	ctrl := &Controller{
		host:       host,
		baseCtx:    baseCtx,
		baseCancel: baseCancel,
		surfaces:   make(map[string]*surfaceRecord),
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

// Render 挂载并渲染单个外部插件的 presentation="tsx" 视图；资产缺失或加载异常时安全降级为空态反馈。
func (c *Controller) Render(spec MountSpec, fillHeight bool) {
	if c == nil {
		return
	}
	rec, err := c.ensureSurface(spec)
	if err != nil {
		if c.host.Lifecycle.OnError != nil {
			c.host.Lifecycle.OnError(spec.PluginID, err)
		}
		if spec.UISlot != uischema.SlotPageHeader {
			renderFallbackCard(spec, err.Error(), fillHeight)
		}
		return
	}

	if spec.UISlot == uischema.SlotPage || spec.UISlot == uischema.SlotPageSidebar || spec.UISlot == uischema.SlotPageHeader || spec.UISlot == uischema.SlotSettings {
		token := rec.renderToken.Add(1)
		sid := rec.key.surfaceID
		ui.OnCleanup(func() {
			c.unmountSurfaceIfToken(sid, token, "view_unmounted")
		})
	}

	container := buildTSXSurfaceContainer(spec, rec, fillHeight)
	syncSurfaceAmbientSignals(c, rec, container)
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
	rec.markViewMounted()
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

// UnmountMatching 关闭并清理所有满足匹配条件的活跃 TSX 实例。
func (c *Controller) UnmountMatching(match func(MountSpec) bool, reason string) {
	if c == nil || match == nil {
		return
	}
	removed := make([]*surfaceRecord, 0, 2)
	for sid, rec := range c.surfaces {
		if !match(rec.spec) {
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

// UnmountPlugin 关闭并清理属于目标插件的全部 TSX 实例，并清空其视图快照缓存、路径白名单、静态图缓存与本地状态总线。
func (c *Controller) UnmountPlugin(pluginID, reason string) {
	pid := strings.TrimSpace(pluginID)
	if c != nil && c.keepAlive != nil {
		c.keepAlive.DropPlugin(pid)
	}
	c.clearViewCachePlugin(pid)
	c.clearAuthorizedPluginPaths(pid)
	c.assetImages.clearPlugin(pid)
	c.localStore.clearPlugin(pid)
	c.UnmountMatching(func(spec MountSpec) bool {
		return spec.PluginID == pid
	}, reason)
}

// UnmountPluginBefore 仅关闭并清理序号 <= maxMountSeq 的目标插件旧 TSX 实例，
// 防止异步停用回调误杀随后重启用产生的新挂载；若目标插件已无存活 TSX 实例则返回 true。
func (c *Controller) UnmountPluginBefore(pluginID string, maxMountSeq uint64, reason string) bool {
	if c == nil {
		return true
	}
	pid := strings.TrimSpace(pluginID)
	if pid == "" {
		return true
	}
	clearedAll := true
	removed := make([]*surfaceRecord, 0, 2)
	for sid, rec := range c.surfaces {
		if rec == nil || rec.spec.PluginID != pid {
			continue
		}
		if rec.currentMountSeq() > maxMountSeq {
			clearedAll = false
			continue
		}
		delete(c.surfaces, sid)
		removed = append(removed, rec)
	}
	if len(removed) > 0 {
		c.publishLiveSnapshot()
		for _, rec := range removed {
			c.closeRecord(rec, reason)
		}
	}
	if clearedAll {
		if c.keepAlive != nil {
			c.keepAlive.DropPlugin(pid)
		}
		c.clearViewCachePlugin(pid)
		c.clearAuthorizedPluginPaths(pid)
		c.assetImages.clearPlugin(pid)
		c.localStore.clearPlugin(pid)
	}
	return clearedAll
}

// SurfaceIdentity 无锁查询指定表面 ID 对应的活跃 TSX 实例身份（供面板关闭守卫与手势核验复用）。
func (c *Controller) SurfaceIdentity(surfaceID string) (pluginID, instanceGen string, mountSeq uint64, slotKind pluginapi.UISlotKind, ok bool) {
	if c == nil {
		return "", "", 0, "", false
	}
	snap := c.liveSurfaces.Load()
	if snap == nil {
		return "", "", 0, "", false
	}
	rec, found := (*snap)[strings.TrimSpace(surfaceID)]
	if !found || rec == nil || rec.closed.Load() {
		return "", "", 0, "", false
	}
	instGen := ""
	seq := rec.currentMountSeq()
	if id := rec.identity.Load(); id != nil {
		instGen = id.instanceGen
		if id.mountSeq > 0 {
			seq = id.mountSeq
		}
	}
	return rec.spec.PluginID, instGen, seq, rec.spec.SlotKind, true
}

// WaitSurfaceIdentity 等待目标 TSX 表面完成首次 MountUI 挂载提交并返回真实 (instanceGen, mountSeq)。
func (c *Controller) WaitSurfaceIdentity(ctx context.Context, pluginID, surfaceID string) (instanceGen string, mountSeq uint64, ok bool, err error) {
	if c == nil {
		return "", 0, false, nil
	}
	snap := c.liveSurfaces.Load()
	if snap == nil {
		return "", 0, false, nil
	}
	rec, found := (*snap)[strings.TrimSpace(surfaceID)]
	if !found || rec == nil || rec.closed.Load() {
		return "", 0, false, nil
	}
	if pid := strings.TrimSpace(pluginID); pid != "" && rec.spec.PluginID != pid {
		return "", 0, false, nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	id, mErr := rec.bridge.ensureMounted(ctx)
	if mErr != nil {
		return "", 0, true, mErr
	}
	if id == nil {
		return "", 0, true, errors.New("tsx surface identity unavailable")
	}
	return id.instanceGen, id.mountSeq, true, nil
}

// Close 关闭全部活跃 TSX 实例并清空表面表与视图快照缓存。
func (c *Controller) Close() {
	if c == nil {
		return
	}
	if c.keepAlive != nil {
		c.keepAlive.Close()
	}
	c.viewCache.Store(nil)
	c.authorizedPaths.Store(nil)
	c.assetImages.clearAll()
	c.localStore.clearAll()
	removed := make([]*surfaceRecord, 0, len(c.surfaces))
	for sid, rec := range c.surfaces {
		delete(c.surfaces, sid)
		removed = append(removed, rec)
	}
	c.publishLiveSnapshot()
	for _, rec := range removed {
		c.closeRecord(rec, "host_closed")
	}
	if c.baseCancel != nil {
		c.baseCancel()
	}
}

func (c *Controller) ensureSurface(spec MountSpec) (*surfaceRecord, error) {
	if os.Getenv("MYGO_TSX_BYTECODE") != "" {
		return nil, errors.New("external tsx plugins are blocked while MYGO_TSX_BYTECODE is set")
	}
	if c.host.Lifecycle.StagedUIAssets == nil {
		return nil, errors.New("staged uiAssets resolver unavailable")
	}
	stagedDir, stagedGen, assets, ok := c.host.Lifecycle.StagedUIAssets(spec.PluginID)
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
			c.syncReusedSurfaceContext(cur, spec)
			return cur, nil
		}
		delete(c.surfaces, key.surfaceID)
		c.publishLiveSnapshot()
		c.closeRecord(cur, "generation_replaced")
	}
	if len(c.surfaces) >= MaxActiveTSXSurfaces {
		return nil, errors.New("active tsx surface limit reached")
	}

	memFS, relEntry, err := buildStagedTSXFS(stagedDir, assets, spec.Entry)
	if err != nil {
		return nil, err
	}
	var initialPal theme.Palette
	if r := theme.Reader(); r != nil {
		initialPal = r.Peek()
	}
	darkInitial := initialPal.DarkMix >= 0.5
	darkSig := ui.NewSignal(darkInitial)
	reducedInitial := initialPal.Reduced
	reducedSig := ui.NewSignal(reducedInitial)
	themeSig := ui.NewSignal(themeTokensFromPalette(initialPal))
	localeInitial := "zh-Hans"
	if c.host.Lifecycle.Locale != nil {
		localeInitial = normalizeLocale(ui.Untrack(c.host.Lifecycle.Locale))
	}
	localeSig := ui.NewSignal(localeInitial)
	pointerInitial := ui.Untrack(func() bool {
		return theme.ControlCursor()() == s.CursorPointer
	})
	pointerSig := ui.NewSignal(pointerInitial)
	cleanSID := strings.TrimSpace(spec.SessionID)
	sessionSig := ui.NewSignal(cleanSID)
	winActiveInitial := true
	winHiddenInitial := false
	uiCtx := ui.Current()
	if rActive := uiCtx.WindowActive(); rActive != nil {
		winActiveInitial = rActive.Peek()
	}
	if rHidden := uiCtx.WindowHidden(); rHidden != nil {
		winHiddenInitial = rHidden.Peek()
	}
	winActiveSig := ui.NewSignal(winActiveInitial)
	winHiddenSig := ui.NewSignal(winHiddenInitial)
	surfVisibleInitial := c.keepAlive == nil || c.keepAlive.IsSurfaceVisible(key.surfaceID)
	surfVisibleSig := ui.NewSignal(surfVisibleInitial)
	surfWidthSig := ui.NewSignal(initialWidthForSpec(spec.Width))
	surfHeightSig := ui.NewSignal(0.0)
	fontSizeSig, permModeSig := initExtraAmbientSignals(&c.host)

	var createdSeq uint64 = 1
	if c.host.Lifecycle.AllocateMountSeq != nil {
		if s := c.host.Lifecycle.AllocateMountSeq(); s > 0 {
			createdSeq = s
		}
	}
	parentCtx := c.baseCtx
	if parentCtx == nil {
		parentCtx = resolveBaseCtx(c.host.Lifecycle.BaseCtx)
	}
	lifeCtx, lifeCancel := context.WithCancel(parentCtx)

	var rec *surfaceRecord
	app := tsx.New(tsx.Options{
		FS:          memFS,
		Entry:       relEntry,
		MemoryLimit: DefaultMemoryLimitBytes,
		OnConsole:   makeSafeConsoleHandler(spec.PluginID, c.host.Lifecycle.OnConsole),
		OnError: func(runErr error) {
			if spec.UISlot == uischema.SlotPageHeader && rec != nil {
				rec.setMountFailed(true)
			}
			if c.host.Lifecycle.OnError != nil {
				c.host.Lifecycle.OnError(spec.PluginID, runErr)
			}
		},
	})
	rec = &surfaceRecord{
		key:            key,
		spec:           spec,
		app:            app,
		darkMode:       darkSig,
		locale:         localeSig,
		pointerCursor:  pointerSig,
		reducedMotion:  reducedSig,
		sessionID:      sessionSig,
		themeTokens:    themeSig,
		windowActive:   winActiveSig,
		windowHidden:   winHiddenSig,
		surfaceVisible: surfVisibleSig,
		surfaceWidth:   surfWidthSig,
		surfaceHeight:  surfHeightSig,
		fontSize:       fontSizeSig,
		permissionMode: permModeSig,
		mountFailed:    ui.NewSignal(false),
		uiCtx:          uiCtx,
		createdSeq:     createdSeq,
		lifeCtx:        lifeCtx,
		lifeCancel:     lifeCancel,
	}
	rec.latestMountSeq.Store(createdSeq)
	rec.storeSessionID(cleanSID)
	rec.storeWindowOwnership(spec.WindowID, spec.Popout)
	rec.storeContextRaw(spec.InitialContext)
	rec.initToolCardSnapshot(spec.InitialContext)
	if cachedInit := c.loadViewCache(key.pluginID, key.generation, initStateCachePrefix+key.surfaceID); len(cachedInit) > 0 {
		rec.initialStateRaw.Store(&cachedInit)
	}
	rec.bridge = &pluginHostBridge{host: &c.host, ctrl: c, rec: rec}

	app.BindAs("PlumeHost", rec.bridge)
	bindSurfaceSignals(app, rec)
	registerPlumeWidgets(app, &c.host, rec)
	rec.viewFn = app.ViewFunc(relEntry)

	c.surfaces[key.surfaceID] = rec
	c.publishLiveSnapshot()
	if c.host.Lifecycle.MountUI != nil {
		// 主动在受控生命周期上下文内触发后台 MountUI，确保无先行 RPC 的被动 TSX 表面也能接收后端 ui.publish 推送。
		go rec.bridge.eagerMount()
	}
	return rec, nil
}

func (c *Controller) closeRecord(rec *surfaceRecord, reason string) {
	if rec == nil || !rec.closed.CompareAndSwap(false, true) {
		return
	}
	if rec.lifeCancel != nil {
		rec.lifeCancel()
	}
	rec.clearPanelScope(&c.host, reason == "view_unmounted")
	if rec.openModals.Swap(0) > 0 && c.host.Lifecycle.SetSurfaceModalOpen != nil {
		c.host.Lifecycle.SetSurfaceModalOpen(rec.spec.SurfaceID, false)
	}
	if rec.openOverlays.Swap(0) > 0 && c.host.Lifecycle.SetSurfaceOverlayOpen != nil {
		c.host.Lifecycle.SetSurfaceOverlayOpen(rec.spec.SurfaceID, false)
	}
	if c.host.Lifecycle.ClearSurfaceGestures != nil {
		c.host.Lifecycle.ClearSurfaceGestures(rec.spec.SurfaceID)
	}
	if c.host.Chat.ReleaseChatSurface != nil {
		c.host.Chat.ReleaseChatSurface(rec.spec.PluginID, rec.spec.SurfaceID)
	}
	if rec.app != nil {
		rec.app.Close()
	}
	id := rec.identity.Load()
	if id == nil || c.host.Lifecycle.UnmountUI == nil {
		return
	}
	unmountFn := c.host.Lifecycle.UnmountUI
	pluginID := rec.spec.PluginID
	instGen := id.instanceGen
	body := pluginapi.UIUnmountBody{
		SurfaceID: rec.spec.SurfaceID,
		Reason:    strings.TrimSpace(reason),
		MountSeq:  id.mountSeq,
	}
	parentCtx := resolveBaseCtx(c.host.Lifecycle.BaseCtx)
	go func() {
		// UnmountUI 通知后端释放槽位状态，超时受宿主生命周期约束，不阻塞 UI 主线程卸载。
		ctx, cancel := context.WithTimeout(parentCtx, 3*time.Second)
		defer cancel()
		_ = unmountFn(ctx, pluginID, instGen, body) // 清理路径尽力通知后端，进程已退出时可安全忽略
	}()
}
