// view_cache.go 管理声明式底槽/模态编排桥接、外部 TSX 宿主委派与卡片类视图槽位的统一呈现分发（tsx -> html）。
package pluginui

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/i18n"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/uischema"

	"plume/internal/app/shell/pluginui/htmlhost"
	"plume/internal/app/shell/pluginui/nativeslots"
	"plume/internal/app/shell/pluginui/tsxhost"
	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	pluginruntime "plume/internal/plugin/runtime"
)

// TSXMediaHooks 封装 shell 层向外部 TSX 视图注入的受控图片缩略图与异步选图/拖放导入回调（零反向依赖）。
type TSXMediaHooks = tsxhost.MediaBridge

// TSXMediaAnnotateResult 透传外部 TSX 视图受控媒体批注结果，避免上层组合根跨层直引 tsxhost 子包。
type TSXMediaAnnotateResult = tsxhost.MediaAnnotateResult

func (a *ExternalUIAdapter) ensureTSXHost() *tsxhost.Controller {
	if a == nil {
		return nil
	}
	if ctrl := a.tsxHost.Load(); ctrl != nil {
		return ctrl
	}
	mgr := a.cfg.Manager
	deps := tsxhost.AdapterDeps{
		BaseCtx:        a.cfg.BaseCtx,
		CloseModal:     a.CloseNativeModal,
		Locale:         locales.ActiveLocale,
		UnavailableErr: htmlhost.ErrManagerClosed,
		Media:          func() tsxhost.MediaBridge { return a.tsxMedia },
		Interaction:    func() tsxhost.InteractionBridge { return a.tsxInteraction },
		ChatPane:       func() tsxhost.ChatPaneBridge { return a.tsxChatPane },
		Terminal:       func() tsxhost.TerminalBridge { return a.tsxTerminal },
		EditorTheme:    a.cfg.EditorTheme,
		OnModalStyleChanged: func(_ string) {
			if a.nativeSlots != nil {
				a.nativeSlots.RefreshModalStyle()
			}
		},
	}
	if mgr != nil {
		bindManagerToTSXDeps(&deps, mgr, a)
	}
	ctrl := tsxhost.NewControllerFromAdapter(deps)
	ctrl.BindPageKeepAlive(a.tsxKeepAlive)
	// 因为后台停止回调并发调用 OnPluginInstanceStopped，所以须在控制器构造与保活绑定完成后原子发布。
	a.tsxHost.Store(ctrl)
	if mgr != nil {
		mgr.SetTSXHooks(&htmlhost.TSXHooks{
			Publish:           ctrl.DispatchPublishEvent,
			UnmountCard:       ctrl.UnmountSurface,
			Identity:          ctrl.SurfaceIdentity,
			WaitIdentity:      ctrl.WaitSurfaceIdentity,
			WindowOwner:       ctrl.SurfaceWindowOwnership,
			DispatchHostEvent: ctrl.DispatchHostEvent,
			UpdateToolCard:    ctrl.UpdateToolCardContext,
		})
	}
	return ctrl
}

func bindManagerToTSXDeps(deps *tsxhost.AdapterDeps, mgr *htmlhost.Manager, a *ExternalUIAdapter) {
	cfg := mgr.Config()
	deps.StagedUIAssets = func(pluginID string) (string, string, []pluginapi.AssetDigest, bool) {
		if cfg.Runtime == nil {
			return "", "", nil, false
		}
		return cfg.Runtime.StagedUIAssets(pluginID)
	}
	deps.AllocateMountSeq = mgr.AllocateMountSeq
	deps.MountUI = func(ctx context.Context, pluginID string, req pluginapi.UIMountRequest) (json.RawMessage, string, error) {
		if cfg.Runtime == nil {
			return nil, "", htmlhost.ErrManagerClosed
		}
		return cfg.Runtime.MountUI(ctx, pluginID, req)
	}
	deps.UnmountUI = func(ctx context.Context, pluginID, instanceGeneration string, body pluginapi.UIUnmountBody) error {
		if cfg.Runtime == nil {
			return nil
		}
		return cfg.Runtime.UnmountUI(ctx, pluginID, instanceGeneration, body)
	}
	deps.InvokeUIRPC = func(ctx context.Context, pluginID, instanceGeneration string, mountSeq uint64, req pluginapi.UIRPCRequest) (pluginapi.UIRPCResponse, error) {
		if cfg.Runtime == nil {
			return pluginapi.UIRPCResponse{}, htmlhost.ErrManagerClosed
		}
		return cfg.Runtime.InvokeUIRPC(ctx, pluginID, instanceGeneration, mountSeq, req)
	}
	deps.IssueGesture = mgr.IssueDeclarativeGesture
	deps.IssueTSXGesture = mgr.IssueTSXGesture
	deps.ClearSurfaceGestures = mgr.ClearSurfaceGestures
	deps.SetSurfaceOverlayOpen = mgr.SetSurfaceOverlayOpen
	deps.SetSurfaceModalOpen = func(surfaceID string, open bool) {
		mgr.SetSurfaceModalOpen(surfaceID, open)
		a.bumpModalRev()
	}
	deps.ResolveRequest = mgr.ResolveTSXRequest
	deps.OpenLink = func(rawURL, sessionID string, forceExternal bool) (bool, error) {
		if forceExternal || !a.HasLinkOpener() {
			return false, nil
		}
		return a.OpenLink(rawURL, sessionID, false)
	}
	deps.OpenExternal = cfg.OpenExternalFn
	deps.HostAction = cfg.HostActionFn
	deps.OnErrorToast = cfg.OnErrorToast
	deps.OnConsole = cfg.OnTSXConsole
	deps.OnError = mgr.ReportError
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
	if a == nil {
		return
	}
	if ctrl := a.tsxHost.Load(); ctrl != nil {
		ctrl.ResetInstance(pluginID, stoppedGen)
	}
}

// CloseTSXHost 解绑 TSX 事件推送分发器并关闭全部活跃外部 TSX 实例（供反注册与退出清理调用）。
func (a *ExternalUIAdapter) CloseTSXHost() {
	if a == nil {
		return
	}
	if a.cfg.Manager != nil {
		a.cfg.Manager.SetTSXHooks(nil)
	}
	ctrl := a.tsxHost.Swap(nil)
	if ctrl != nil {
		ctrl.Close()
		a.bumpModalRev()
	} else if a.tsxKeepAlive != nil {
		a.tsxKeepAlive.Close()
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
	ctrl := a.tsxHost.Load()
	return ctrl != nil && ctrl.IsSurfaceOpen(owner, generation, surfaceID)
}

// NativeSlotsHooks 定义壳层向 ExternalUIAdapter 注入的最小目录订阅、模态协同与遮挡检测回调。
type NativeSlotsHooks struct {
	WatchCatalog           func() uint64
	IsGenerationAlive      func(pluginID, generation string) bool
	IsPopoverBlocked       func() bool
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
		CatalogVersion: hooks.WatchCatalog,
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
		CloseTransientPopovers: hooks.CloseTransientPopovers,
		PrepareOpenModal:       hooks.PrepareOpenModal,
		ReduceMotion:           hooks.ReduceMotion,
		OnStateChanged: func() {
			a.bumpModalRev()
			if hooks.OnStateChanged != nil {
				hooks.OnStateChanged()
			}
		},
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
				Title:       htmlhost.FirstNonEmptyStr(item.Title, item.DisplayName, item.PluginID),
				Icon:        item.Icon,
				SessionID:   htmlhost.FirstNonEmptyStr(item.SessionID, a.cfg.Manager.CurrentSessionID()),
			}, true)
		},
		UnmountTSXModal: func(surfaceID, reason string) {
			a.cleanupTSXSurface(surfaceID, reason)
		},
		TSXModalStyle: func(surfaceID string) (maxW, maxH float32, backdropStyle string, ok bool) {
			ctrl := a.tsxHost.Load()
			if ctrl == nil {
				return 0, 0, "", false
			}
			ms, found := ctrl.ModalStyle(surfaceID)
			if !found {
				return 0, 0, "", false
			}
			return ms.MaxWidth, ms.MaxHeight, ms.BackdropStyle, true
		},
		HasTSXOverlay: a.hasSurfaceOverlay,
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
		WatchCatalog: appState.PluginsSignals().WatchCatalog,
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
			if appState.Host.IsWindowFocused != nil && !appState.Host.IsWindowFocused() {
				return true
			}
			win := appState.MainWindow()
			if appState.Settings.WatchOpen() {
				return true
			}
			if win != nil && (win.CmdK.WatchOpen() || win.Lightbox.WatchOpen() || win.WatchNotifyOpen() || win.WatchAnyPanePopoverOpen()) {
				return true
			}
			sb := appState.SidebarSignals()
			if _ = sb.WatchMenus(); appState.SessionList.Menu != nil || appState.Workspace.ProjectMenu != nil || appState.SessionList.ProjectSortMenuOpen {
				return true
			}
			_ = sb.WatchShortcuts()
			return appState.SessionList.Shortcuts.HasOverlay()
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
				win.CmdK.Close()
			}
			if appState.Host.ClosePanelAddMenu != nil {
				appState.Host.ClosePanelAddMenu()
			}
			if appState.Settings.IsOpen() {
				appState.CloseSettings()
			}
			if win != nil && win.LastWinW > 0 && win.LastWinW < kit.CompactWindowWidth && appState.SidebarOpen {
				appState.SetSidebarOpen(false)
			}
			appState.PluginsSignals().BumpUIMount()
		},
		ReduceMotion: appState.ReduceMotion,
		OnStateChanged: func() {
			appState.PluginsSignals().BumpUIMount()
		},
	})
}

type externalSlotMountReq struct {
	entry      ExternalSlotEntry
	surfaceID  string
	uiSlot     uischema.SlotKind
	sessionID  string
	docPath    string
	popout     bool
	windowID   string
	newWV      func(mygo.WebViewOptions) *mygo.WebView
	initCtx    json.RawMessage
	width      float32
	height     float32
	fallbackH  float32
	fallback   func()
	trackBlock func(rect func() ui.Rect) func()
}

// mountExternalCardSlot 按统一呈现契约分发卡片/查看器槽位（tsx -> html），
// 对不支持 TSX 的槽位（如 document_viewer）或缺少入口资源的声明直接走安全回退，绝不误落至 WebView HTML。
func (a *ExternalUIAdapter) mountExternalCardSlot(req externalSlotMountReq) bool {
	mount := func() bool {
		if a.mountTSXSlotWithWidth(req.entry, req.surfaceID, req.uiSlot, req.sessionID, req.windowID, req.popout, req.initCtx, req.width, false) {
			return true
		}
		if req.entry.Slot.Presentation == pluginapi.PresentationTSX || strings.TrimSpace(req.entry.Slot.Entry) == "" {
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
	if req.trackBlock == nil {
		return mount()
	}
	var ok bool
	wrap := ui.Column().Key("ext-card-track-"+req.surfaceID).Style(s.Width(s.Fill), s.MinWidth(0))
	wrap.Children(func() { ok = mount() })
	if ok {
		ui.OnCleanup(req.trackBlock(func() ui.Rect {
			if !wrap.Valid() {
				return ui.Rect{}
			}
			return wrap.Bounds()
		}))
	}
	return ok
}

func (a *ExternalUIAdapter) mountTSXSlot(
	e ExternalSlotEntry,
	sid string,
	uiSlot uischema.SlotKind,
	sessionID string,
	windowID string,
	popout bool,
	initCtx json.RawMessage,
	fillHeight bool,
) bool {
	return a.mountTSXSlotWithWidth(e, sid, uiSlot, sessionID, windowID, popout, initCtx, 0, fillHeight)
}

func (a *ExternalUIAdapter) mountTSXSlotWithWidth(
	e ExternalSlotEntry,
	sid string,
	uiSlot uischema.SlotKind,
	sessionID string,
	windowID string,
	popout bool,
	initCtx json.RawMessage,
	width float32,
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
		PageID:         pageIDForTSXSlot(e, sid),
		SlotKind:       e.Slot.Kind,
		UISlot:         uiSlot,
		Entry:          e.Slot.Entry,
		Title:          htmlhost.FirstNonEmptyStr(e.Slot.Title, e.DisplayName, e.PluginID),
		Icon:           e.Slot.Icon,
		SessionID:      sessionID,
		WindowID:       windowID,
		Popout:         popout,
		Width:          width,
		InitialContext: initCtx,
	}, fillHeight)
	return true
}

func (a *ExternalUIAdapter) cleanupTSXSurface(surfaceID, reason string) {
	if a == nil {
		return
	}
	if ctrl := a.tsxHost.Load(); ctrl != nil {
		ctrl.UnmountSurface(surfaceID, reason)
	}
}

func (a *ExternalUIAdapter) cleanupTSXRequestCard(suffix string) {
	if a == nil || suffix == "" {
		return
	}
	ctrl := a.tsxHost.Load()
	if ctrl == nil {
		return
	}
	ctrl.UnmountMatching(func(spec tsxhost.MountSpec) bool {
		return spec.SlotKind == pluginapi.UISlotRequestCard && strings.HasSuffix(spec.SurfaceID, suffix)
	}, "request_settled")
}

func (a *ExternalUIAdapter) buildComposerItemsWithFallback(sessionID string) bool {
	if a == nil {
		return false
	}
	hasLive := a.BuildNativeSlotForSession(uischema.SlotComposerItem, sessionID)
	hasStatic := nativeslots.BuildStaticComposerButtons(func() []nativeslots.StaticComposerButton {
		if a.cfg.Surfaces != nil {
			_ = a.cfg.Surfaces.Rev()
		}
		if a.cfg.CatalogVersionFn != nil {
			_ = a.cfg.CatalogVersionFn()
		}
		loc := pluginapi.NormalizeLocale(i18n.Locale())
		slots := a.slotsByKind(pluginapi.UISlotComposerItem, "")
		if len(slots) == 0 {
			return nil
		}
		liveOwned := make(map[string]struct{})
		for _, surf := range a.nativeSurfacesBySlot(uischema.SlotComposerItem, "") {
			if surf.SessionID != "" && surf.SessionID != sessionID {
				continue
			}
			liveOwned[surf.Owner+"\x00"+surf.Document.ID] = struct{}{}
		}
		var out []nativeslots.StaticComposerButton
		for _, e := range slots {
			if strings.TrimSpace(e.Slot.Icon) == "" {
				continue
			}
			if _, has := liveOwned[e.PluginID+"\x00"+e.Slot.ID]; has {
				continue
			}
			iconName := strings.TrimSpace(e.Slot.Icon)
			tip := htmlhost.FirstNonEmptyStr(e.Slot.Text(loc).Title, e.DisplayName, e.Slot.ID)
			if a.cfg.Manager != nil {
				if cached, cachedLoc, ok := a.cfg.Manager.CachedComposerItem(e.PluginID, e.Slot.ID, e.Generation); ok {
					if cached.Disabled {
						continue
					}
					if ic := strings.TrimSpace(cached.Icon); ic != "" {
						iconName = ic
					}
					if tt := strings.TrimSpace(cached.Tooltip); tt != "" && pluginapi.NormalizeLocale(cachedLoc) == loc {
						tip = tt
					}
				}
			}
			out = append(out, nativeslots.StaticComposerButton{
				Key:        externalSlotKey(e.PluginID, e.Slot.ID),
				PluginID:   e.PluginID,
				SlotID:     e.Slot.ID,
				Generation: e.Generation,
				Icon:       iconName,
				Tooltip:    tip,
			})
		}
		return out
	}, func(btn nativeslots.StaticComposerButton) {
		if e, ok := a.findSlot(pluginapi.UISlotComposerItem, btn.Key); ok {
			a.fireAction(e, "click", sessionID, nil)
		}
	})
	return hasLive || hasStatic
}
