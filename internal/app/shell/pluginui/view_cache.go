// view_cache.go 管理内置原生视图快照缓存（SWR）、声明式底槽/模态编排桥接、
// 外部 TSX 宿主委派与卡片类视图槽位的统一呈现分发（declarative -> tsx -> html）。
package pluginui

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/egoist/mygo"
	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/uischema"

	"plume/internal/app/shell/pluginui/nativeslots"
	"plume/internal/app/shell/pluginui/tsxhost"
	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	pluginruntime "plume/internal/plugin/runtime"
	"plume/internal/ui/engines/pluginsurface"
)

type viewCacheKey struct {
	pluginID   string
	generation string
	windowID   string
	slotKey    string
}

func (m *Manager) bindViewCache(pluginID, generation, windowID string) *pluginsurface.ViewCache {
	pid := strings.TrimSpace(pluginID)
	if m == nil || m.st == nil || pid == "" {
		return nil
	}
	gen := firstNonEmptyStr(generation, "gen0")
	win := firstNonEmptyStr(windowID, "main")
	return &pluginsurface.ViewCache{
		Load: func(slotKey string) (any, bool) {
			sk := strings.TrimSpace(slotKey)
			if sk == "" {
				return nil, false
			}
			m.mu.RLock()
			defer m.mu.RUnlock()
			if m.st == nil || m.st.closed || m.st.viewCache == nil {
				return nil, false
			}
			v, ok := m.st.viewCache[viewCacheKey{
				pluginID:   pid,
				generation: gen,
				windowID:   win,
				slotKey:    sk,
			}]
			return v, ok
		},
		Save: func(slotKey string, value any) {
			sk := strings.TrimSpace(slotKey)
			if sk == "" {
				return
			}
			m.mu.Lock()
			defer m.mu.Unlock()
			if m.st == nil || m.st.closed {
				return
			}
			ck := viewCacheKey{
				pluginID:   pid,
				generation: gen,
				windowID:   win,
				slotKey:    sk,
			}
			if value == nil {
				delete(m.st.viewCache, ck)
				return
			}
			if m.st.viewCache == nil {
				m.st.viewCache = map[viewCacheKey]any{}
			}
			m.st.viewCache[ck] = value
		},
	}
}

func clearPluginViewCacheLocked(st *managerState, pluginID string) {
	if st == nil || len(st.viewCache) == 0 {
		return
	}
	for k := range st.viewCache {
		if k.pluginID == pluginID {
			delete(st.viewCache, k)
		}
	}
}

// TSXMediaHooks 封装 shell 层向外部 TSX 视图注入的受控图片缩略图与异步选图/拖放导入回调（零反向依赖）。
type TSXMediaHooks = tsxhost.MediaBridge

func (m *Manager) updateTSXHooks(mutate func(cur *tsxManagerHooks)) {
	if m == nil {
		return
	}
	var next tsxManagerHooks
	if cur := m.tsxHooks.Load(); cur != nil {
		next = *cur
	}
	mutate(&next)
	if next.publish == nil && next.unmountCard == nil && next.identity == nil && next.waitIdentity == nil {
		m.tsxHooks.Store(nil)
		return
	}
	m.tsxHooks.Store(&next)
}

// SetTSXPublishDispatcher 绑定或解绑外部 TSX 表面事件推送分发器（供 ui.publish 后台协程零锁转发）。
func (m *Manager) SetTSXPublishDispatcher(fn func(pluginID, instanceGen string, body pluginapi.UIPublishBody) bool) {
	m.updateTSXHooks(func(cur *tsxManagerHooks) {
		cur.publish = fn
	})
}

// SetTSXCardUnmount 绑定或解绑对话流 TSX 卡片离屏卸载回调（供 MarkCardVisible(false) 在 UI 主线程同步回收）。
func (m *Manager) SetTSXCardUnmount(fn func(surfaceID, reason string)) {
	m.updateTSXHooks(func(cur *tsxManagerHooks) {
		cur.unmountCard = fn
	})
}

func (m *Manager) setTSXControllerHooks(ctrl *tsxhost.Controller) {
	if m == nil {
		return
	}
	if ctrl == nil {
		m.tsxHooks.Store(nil)
		return
	}
	m.tsxHooks.Store(&tsxManagerHooks{
		publish:      ctrl.DispatchPublishEvent,
		unmountCard:  ctrl.UnmountSurface,
		identity:     ctrl.SurfaceIdentity,
		waitIdentity: ctrl.WaitSurfaceIdentity,
	})
}

// DispatchTSXPublishEvent 将校验后的插件 ui.publish 事件零锁分发至匹配的活跃外部 TSX 表面。
func (m *Manager) DispatchTSXPublishEvent(pluginID, instanceGen string, body pluginapi.UIPublishBody) bool {
	if m == nil {
		return false
	}
	h := m.tsxHooks.Load()
	if h == nil || h.publish == nil {
		return false
	}
	return h.publish(pluginID, instanceGen, body)
}

func (m *Manager) dispatchTSXCardUnmount(surfaceID, reason string) {
	if m == nil {
		return
	}
	if h := m.tsxHooks.Load(); h != nil && h.unmountCard != nil {
		h.unmountCard(surfaceID, reason)
	}
}

func (m *Manager) activeTSXSurfaceIdentity(surfaceID string) (pluginID, instanceGen string, mountSeq uint64, slotKind pluginapi.UISlotKind, ok bool) {
	if m == nil {
		return "", "", 0, "", false
	}
	h := m.tsxHooks.Load()
	if h == nil || h.identity == nil {
		return "", "", 0, "", false
	}
	return h.identity(surfaceID)
}

func (m *Manager) waitTSXSurfaceIdentity(ctx context.Context, pluginID, surfaceID string) (instanceGen string, mountSeq uint64, ok bool, err error) {
	if m == nil {
		return "", 0, false, nil
	}
	h := m.tsxHooks.Load()
	if h == nil || h.waitIdentity == nil {
		return "", 0, false, nil
	}
	return h.waitIdentity(ctx, pluginID, surfaceID)
}

// BindTSXMedia 注入或清理外部 TSX 视图使用的受控缩略图查询与异步图片导入桥接回调。
func (a *ExternalUIAdapter) BindTSXMedia(hooks TSXMediaHooks) {
	if a == nil {
		return
	}
	a.tsxMedia = hooks
}

// OnPluginInstanceStopped 在插件子进程退出或空闲回收后通知 TSX 宿主清空已失效实例代际的挂载缓存。
func (a *ExternalUIAdapter) OnPluginInstanceStopped(pluginID string, stoppedGen uint64) {
	if a != nil && a.tsxHost != nil {
		a.tsxHost.ResetInstance(pluginID, stoppedGen)
	}
}

// CloseTSXHost 解绑 TSX 事件推送分发器并关闭全部活跃外部 TSX 实例（供反注册与退出清理调用）。
func (a *ExternalUIAdapter) CloseTSXHost() {
	if a == nil {
		return
	}
	if a.cfg.Manager != nil {
		a.cfg.Manager.setTSXControllerHooks(nil)
	}
	if a.tsxHost != nil {
		a.tsxHost.Close()
		a.tsxHost = nil
	}
}

// IsAnyPluginSurfaceAlive 核验指定插件表面是否仍属于任一活跃声明式轻槽位或未关闭的外部 TSX 表面。
func (a *ExternalUIAdapter) IsAnyPluginSurfaceAlive(owner, generation, surfaceID string) bool {
	if a == nil {
		return false
	}
	if a.IsNativeSlotSurfaceAlive(owner, generation, surfaceID) {
		return true
	}
	return a.tsxHost != nil && a.tsxHost.IsSurfaceOpen(owner, generation, surfaceID)
}

// NativeSlotsHooks 定义壳层向 ExternalUIAdapter 注入的最小模态协同与遮挡检测回调。
type NativeSlotsHooks struct {
	IsGenerationAlive      func(pluginID, generation string) bool
	IsPopoverBlocked       func() bool
	WatchOverlayVersion    func() uint64
	CloseTransientPopovers func()
	PrepareOpenModal       func()
	ReduceMotion           func() bool
	OnStateChanged         func()
}

// BindNativeSlots 初始化声明式侧栏底槽与居中原生模态窗编排器（主 UI 线程零锁，由 pluginui 单向注入窄回调）。
func (a *ExternalUIAdapter) BindNativeSlots(hooks NativeSlotsHooks) {
	if a == nil {
		return
	}
	a.nativeSlots = nativeslots.New(nativeslots.Host{
		Surfaces:       a.cfg.Surfaces,
		CatalogVersion: a.SlotSnapshotVersion,
		FooterSlots: func() []nativeslots.FooterSlotItem {
			raw := a.FooterSlotEntries()
			out := make([]nativeslots.FooterSlotItem, 0, len(raw))
			for _, e := range raw {
				out = append(out, nativeslots.FooterSlotItem{
					PluginID:    e.PluginID,
					DisplayName: e.DisplayName,
					Generation:  e.Generation,
					SlotID:      e.Slot.ID,
					Title:       e.Slot.Title,
					Icon:        e.Slot.Icon,
					ModalSlotID: e.Slot.ModalSlotID,
					Order:       e.Slot.Order,
				})
			}
			return out
		},
		ModalSlots: func() []nativeslots.ModalSlotItem {
			raw := a.ModalSlotEntries()
			out := make([]nativeslots.ModalSlotItem, 0, len(raw))
			for _, e := range raw {
				out = append(out, nativeslots.ModalSlotItem{
					PluginID:     e.PluginID,
					Origin:       e.Origin,
					DisplayName:  e.DisplayName,
					Generation:   e.Generation,
					SlotID:       e.Slot.ID,
					Title:        e.Slot.Title,
					Icon:         e.Slot.Icon,
					Presentation: e.Slot.Presentation,
					Entry:        e.Slot.Entry,
					Order:        e.Slot.Order,
				})
			}
			return out
		},
		MountSlot: func(pluginID, generation, slotID, surfaceID string, kind pluginapi.UISlotKind) {
			a.EnsureDeclarativeSlotMounted(pluginID, generation, slotID, surfaceID, kind)
		},
		UnmountSlot: func(pluginID, surfaceID, reason string) {
			a.UnmountDeclarativeSlot(pluginID, surfaceID, reason)
		},
		IsGenerationAlive:      hooks.IsGenerationAlive,
		IsPopoverBlocked:       hooks.IsPopoverBlocked,
		WatchOverlayVersion:    hooks.WatchOverlayVersion,
		CloseTransientPopovers: hooks.CloseTransientPopovers,
		PrepareOpenModal:       hooks.PrepareOpenModal,
		ReduceMotion:           hooks.ReduceMotion,
		OnStateChanged:         hooks.OnStateChanged,
		RenderTSXModal: func(item nativeslots.ModalSlotItem) {
			ctrl := a.ensureTSXHost()
			if ctrl == nil {
				return
			}
			ctrl.Render(tsxhost.MountSpec{
				PluginID:    item.PluginID,
				DisplayName: item.DisplayName,
				Origin:      item.Origin,
				Generation:  item.Generation,
				SurfaceID:   item.SurfaceID(),
				SlotID:      item.SlotID,
				SlotKind:    pluginapi.UISlotModal,
				UISlot:      uischema.SlotModal,
				Entry:       item.Entry,
				Title:       firstNonEmptyStr(item.Title, item.DisplayName, item.PluginID),
				Icon:        item.Icon,
				SessionID:   firstNonEmptyStr(item.SessionID, a.cfg.Manager.CurrentSessionID()),
			}, true)
		},
		UnmountTSXModal: func(surfaceID, reason string) {
			a.cleanupTSXSurface(surfaceID, reason)
		},
		TSXModalStyle: func(surfaceID string) (maxW, maxH float32, backdropStyle string, ok bool) {
			if a.tsxHost == nil {
				return 0, 0, "", false
			}
			ms, found := a.tsxHost.ModalStyle(surfaceID)
			if !found {
				return 0, 0, "", false
			}
			return ms.MaxWidth, ms.MaxHeight, ms.BackdropStyle, true
		},
	})
}

// BuildFooterPluginButtons 在侧栏底栏右侧渲染最多 4 个已启用插件的静态底槽图标按钮。
func (a *ExternalUIAdapter) BuildFooterPluginButtons(keyPrefix string) {
	if a != nil && a.nativeSlots != nil {
		a.nativeSlots.BuildFooterButtons(keyPrefix)
	}
}

// BuildNativeSlotOverlays 在主窗口全局浮层中挂载侧栏底槽悬停浮层与两层居中原生模态窗。
func (a *ExternalUIAdapter) BuildNativeSlotOverlays() {
	if a != nil && a.nativeSlots != nil {
		a.nativeSlots.BuildFooterPopover()
		a.nativeSlots.BuildModalOverlay()
	}
}

// OpenNativeModal 打开目标插件声明的原生模态窗，未找到对应已启用槽位时返回 false。
func (a *ExternalUIAdapter) OpenNativeModal(pluginID, slotID string) bool {
	return a.OpenNativeModalForSession(pluginID, slotID, "")
}

// CloseNativeModal 立即关闭匹配的原生模态窗并异步清理草稿与底层挂载。
func (a *ExternalUIAdapter) CloseNativeModal(pluginID, slotID string) {
	if a != nil && a.nativeSlots != nil {
		a.nativeSlots.CloseModal(pluginID, slotID)
	}
}

// HasNativeModalOpen 报告当前是否有声明式插件原生模态窗处于打开态。
func (a *ExternalUIAdapter) HasNativeModalOpen() bool {
	return a != nil && a.nativeSlots != nil && a.nativeSlots.HasModalOpen()
}

// HasFooterPopoverOpen 报告当前是否有声明式侧栏底槽悬停浮层处于打开态。
func (a *ExternalUIAdapter) HasFooterPopoverOpen() bool {
	return a != nil && a.nativeSlots != nil && a.nativeSlots.HasPopoverOpen()
}

// DismissFooterPopover 立即关闭当前活跃的声明式侧栏底槽悬停浮层。
func (a *ExternalUIAdapter) DismissFooterPopover() {
	if a != nil && a.nativeSlots != nil {
		a.nativeSlots.DismissPopover()
	}
}

// IsNativeSlotSurfaceAlive 核验指定声明式轻槽位表面是否仍在活跃打开态且代际存活。
func (a *ExternalUIAdapter) IsNativeSlotSurfaceAlive(owner, generation, surfaceID string) bool {
	return a != nil && a.nativeSlots != nil && a.nativeSlots.IsSurfaceAlive(owner, generation, surfaceID)
}

// ReconcileNativeSlots 在目录更新后对账活跃底槽浮层与模态窗，立即释放失效或停用插件的覆盖层。
func (a *ExternalUIAdapter) ReconcileNativeSlots() {
	if a != nil && a.nativeSlots != nil {
		a.nativeSlots.ReconcileCatalog()
	}
}

func (a *ExternalUIAdapter) onNativePluginDisabled(pluginID string) {
	if a != nil && a.nativeSlots != nil {
		a.nativeSlots.OnPluginDisabled(pluginID)
	}
}

// BindNativeSlotsForApp 将外部声明式侧栏底槽与居中原生模态窗编排器接入主窗口状态、运行时代际与遮挡守卫。
func (a *ExternalUIAdapter) BindNativeSlotsForApp(
	appState *state.App,
	pluginRT *pluginruntime.Runtime,
	hasModalBackdrop func() bool,
) {
	if a == nil || appState == nil {
		return
	}
	a.BindNativeSlots(NativeSlotsHooks{
		IsGenerationAlive: func(pluginID, generation string) bool {
			if pluginRT == nil || !pluginRT.IsPluginEnabled(pluginID) {
				return false
			}
			if strings.TrimSpace(generation) == "" {
				return true
			}
			for _, e := range pluginRT.CatalogSnapshot() {
				if e.ID == pluginID {
					return e.Status == "enabled" && (e.Generation == "" || e.Generation == generation)
				}
			}
			return false
		},
		IsPopoverBlocked: func() bool {
			if hasModalBackdrop != nil && hasModalBackdrop() {
				return true
			}
			if appState.Host.IsPanelAddMenuOpen != nil && appState.Host.IsPanelAddMenuOpen() {
				return true
			}
			if appState.Host.IsWindowFocused != nil && !appState.Host.IsWindowFocused() {
				return true
			}
			win := appState.MainWindow()
			return appState.Settings.SettingsOpen ||
				(win != nil && (win.CmdK.Open || win.Lightbox.Active != nil || win.NotifyOpen || win.HasAnyPanePopoverOpen())) ||
				appState.SessionList.Menu != nil ||
				appState.Workspace.ProjectMenu != nil ||
				appState.SessionList.ProjectSortMenuOpen ||
				appState.SessionList.Shortcuts.HasOverlay()
		},
		WatchOverlayVersion: func() uint64 {
			return appState.Signals.Watch(kit.DomainOverlays) +
				appState.Signals.Watch(kit.DomainPlugins) +
				appState.Signals.Watch(kit.DomainSettings)
		},
		CloseTransientPopovers: func() {
			if win := appState.MainWindow(); win != nil {
				win.CloseTransientPopovers()
			}
		},
		PrepareOpenModal: func() {
			win := appState.MainWindow()
			if win != nil {
				win.CloseTransientPopovers()
				if win.CmdK.Open {
					win.CmdK.Open = false
					win.SyncCmdKSignals()
				}
			}
			if appState.Host.ClosePanelAddMenu != nil {
				appState.Host.ClosePanelAddMenu()
			}
			if appState.Settings.SettingsOpen {
				appState.CloseSettings()
			}
			if win != nil && win.LastWinW > 0 && win.LastWinW < kit.CompactWindowWidth && appState.SidebarOpen {
				appState.SidebarOpen = false
			}
			appState.Signals.Notify(kit.DomainOverlays, kit.DomainSettings, kit.DomainLayout)
		},
		ReduceMotion: appState.ReduceMotion,
		OnStateChanged: func() {
			appState.Signals.Notify(kit.DomainOverlays, kit.DomainPlugins)
		},
	})
}

func (a *ExternalUIAdapter) ensureTSXHost() *tsxhost.Controller {
	if a == nil {
		return nil
	}
	if a.tsxHost != nil {
		return a.tsxHost
	}
	mgr := a.cfg.Manager
	deps := tsxhost.AdapterDeps{
		CloseModal:     a.CloseNativeModal,
		Locale:         locales.ActiveLocale,
		UnavailableErr: ErrManagerClosed,
		Media:          func() tsxhost.MediaBridge { return a.tsxMedia },
		Interaction:    func() tsxhost.InteractionBridge { return a.tsxInteraction },
		ChatPane:       func() tsxhost.ChatPaneBridge { return a.tsxChatPane },
		Terminal:       func() tsxhost.TerminalBridge { return a.tsxTerminal },
		OnModalStyleChanged: func(_ string) {
			if a.nativeSlots != nil {
				a.nativeSlots.RefreshModalStyle()
			}
		},
	}
	if mgr != nil {
		deps.StagedUIAssets = func(pluginID string) (string, string, []pluginapi.AssetDigest, bool) {
			if mgr.cfg.Runtime == nil {
				return "", "", nil, false
			}
			return mgr.cfg.Runtime.StagedUIAssets(pluginID)
		}
		deps.AllocateMountSeq = func() uint64 { return mgr.mountSeqAtomic.Add(1) }
		deps.MountUI = func(ctx context.Context, pluginID string, req pluginapi.UIMountRequest) (json.RawMessage, string, error) {
			if mgr.cfg.Runtime == nil {
				return nil, "", ErrManagerClosed
			}
			return mgr.cfg.Runtime.MountUI(ctx, pluginID, req)
		}
		deps.UnmountUI = func(ctx context.Context, pluginID, instanceGeneration string, body pluginapi.UIUnmountBody) error {
			if mgr.cfg.Runtime == nil {
				return nil
			}
			return mgr.cfg.Runtime.UnmountUI(ctx, pluginID, instanceGeneration, body)
		}
		deps.InvokeUIRPC = func(ctx context.Context, pluginID, instanceGeneration string, mountSeq uint64, req pluginapi.UIRPCRequest) (pluginapi.UIRPCResponse, error) {
			if mgr.cfg.Runtime == nil {
				return pluginapi.UIRPCResponse{}, ErrManagerClosed
			}
			return mgr.cfg.Runtime.InvokeUIRPC(ctx, pluginID, instanceGeneration, mountSeq, req)
		}
		deps.IssueGesture = mgr.IssueDeclarativeGesture
		deps.IssueTSXGesture = mgr.IssueTSXGesture
		deps.ClearSurfaceGestures = mgr.ClearSurfaceGestures
		deps.SetSurfaceOverlayOpen = mgr.SetSurfaceOverlayOpen
		deps.ResolveRequest = mgr.ResolveTSXRequest
		deps.OpenLink = func(rawURL, sessionID string, forceExternal bool) (bool, error) {
			if forceExternal || !a.HasLinkOpener() {
				return false, nil
			}
			return a.OpenLink(rawURL, sessionID, false)
		}
		deps.HostAction = mgr.cfg.HostActionFn
		deps.OnErrorToast = mgr.cfg.OnErrorToast
		deps.OnConsole = mgr.cfg.OnTSXConsole
		deps.OnError = mgr.reportError
	}
	a.tsxHost = tsxhost.NewControllerFromAdapter(deps)
	if mgr != nil {
		mgr.setTSXControllerHooks(a.tsxHost)
	}
	return a.tsxHost
}

type externalSlotMountReq struct {
	entry     ExternalSlotEntry
	surfaceID string
	uiSlot    uischema.SlotKind
	sessionID string
	docPath   string
	popout    bool
	windowID  string
	newWV     func(mygo.WebViewOptions) *mygo.WebView
	initCtx   json.RawMessage
	width     float32
	height    float32
	fallbackH float32
	fallback  func()
}

// mountExternalCardSlot 按统一呈现契约分发卡片/查看器槽位（declarative -> tsx -> html），
// 对不支持 TSX 的槽位（如 document_viewer）与未注册原生视图的 builtin 槽位直接走安全回退，绝不误落至 WebView HTML。
func (a *ExternalUIAdapter) mountExternalCardSlot(req externalSlotMountReq) bool {
	if a.mountDeclarativeLargeSlot(req.entry, req.surfaceID, req.uiSlot, req.sessionID, req.initCtx, req.fallback) {
		return true
	}
	if a.mountTSXSlot(req.entry, req.surfaceID, req.uiSlot, req.sessionID, req.initCtx, false) {
		return true
	}
	if req.entry.Slot.Presentation == pluginapi.PresentationTSX || strings.TrimSpace(req.entry.Origin) == "builtin" {
		if req.fallback != nil {
			req.fallback()
		}
		return false
	}
	return a.mountExtraHTML(
		req.entry, req.surfaceID, req.uiSlot, req.sessionID, req.docPath,
		req.popout, req.windowID, req.newWV, req.initCtx, req.width, req.height, req.fallbackH, req.fallback,
	)
}

func (a *ExternalUIAdapter) mountTSXSlot(
	e ExternalSlotEntry,
	sid string,
	uiSlot uischema.SlotKind,
	sessionID string,
	initCtx json.RawMessage,
	fillHeight bool,
) bool {
	if e.Slot.Presentation != pluginapi.PresentationTSX || !pluginapi.SupportsUISlotPresentation(e.Slot.Kind, pluginapi.PresentationTSX) {
		return false
	}
	ctrl := a.ensureTSXHost()
	if ctrl == nil {
		return true
	}
	ctrl.Render(tsxhost.MountSpec{
		PluginID:       e.PluginID,
		DisplayName:    e.DisplayName,
		Origin:         e.Origin,
		Generation:     e.Generation,
		SurfaceID:      sid,
		SlotID:         e.Slot.ID,
		SlotKind:       e.Slot.Kind,
		UISlot:         uiSlot,
		Entry:          e.Slot.Entry,
		Title:          firstNonEmptyStr(e.Slot.Title, e.DisplayName, e.PluginID),
		Icon:           e.Slot.Icon,
		SessionID:      sessionID,
		InitialContext: initCtx,
	}, fillHeight)
	return true
}

func (a *ExternalUIAdapter) cleanupTSXPlugin(pluginID, reason string) {
	if a != nil && a.tsxHost != nil {
		a.tsxHost.UnmountPlugin(pluginID, reason)
	}
}

func (a *ExternalUIAdapter) cleanupTSXPluginBefore(pluginID string, maxMountSeq uint64, reason string) bool {
	if a == nil || a.tsxHost == nil {
		return true
	}
	return a.tsxHost.UnmountPluginBefore(pluginID, maxMountSeq, reason)
}

func (a *ExternalUIAdapter) cleanupTSXSurface(surfaceID, reason string) {
	if a != nil && a.tsxHost != nil {
		a.tsxHost.UnmountSurface(surfaceID, reason)
	}
}

func (a *ExternalUIAdapter) cleanupTSXRequestCard(suffix string) {
	if a == nil || a.tsxHost == nil || suffix == "" {
		return
	}
	a.tsxHost.UnmountMatching(func(spec tsxhost.MountSpec) bool {
		return spec.SlotKind == pluginapi.UISlotRequestCard && strings.HasSuffix(spec.SurfaceID, suffix)
	}, "request_settled")
}

// WriteTSXPluginTypeDefs 导出当前 TSX 宿主的完整 TypeScript 声明文件至 path（供命令行与开发工具链调用）。
func WriteTSXPluginTypeDefs(path string) error {
	return tsxhost.WritePluginTypeDefs(path)
}

// GenerateTSXPluginTypeDefs 生成当前 TSX 宿主的完整 TypeScript 声明文本（供 stdout 输出与校验使用）。
func GenerateTSXPluginTypeDefs() (string, error) {
	return tsxhost.GeneratePluginTypeDefs()
}
