// Package webbridge 封装主壳层原生浏览器与交互网页预览的运行期宿主 Bridge，
// 独占 deskweb.Service、panelctrl.Controller、webtools.Toolkit、外部协议后端与设置修订信号（零互斥锁）。
// bridge.go 定义精简 Deps、Bridge 结构体、服务懒建/关闭/Store 监听、搜索同步、斜杠命令与生命周期入口。
package webbridge

import (
	"context"
	"errors"
	"os"
	"strings"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	chattools "plume/internal/app/chat/tools"
	deskweb "plume/internal/app/desktop/bridge/web"
	"plume/internal/app/desktop/bridge/web/chromesync"
	webpage "plume/internal/app/desktop/bridge/web/page"
	panelctrl "plume/internal/app/desktop/bridge/web/panelctrl"
	webprev "plume/internal/app/desktop/bridge/web/preview"
	webtools "plume/internal/app/desktop/bridge/web/tools"
	panelbrowser "plume/internal/app/panel/browser"
	panelframe "plume/internal/app/panel/frame"
	panelwebpreview "plume/internal/app/panel/webpreview"
	"plume/internal/app/shell/pluginops/capabilities"
	"plume/internal/app/shell/sessionctl"
	"plume/internal/app/shell/turnctl"
	"plume/internal/app/shell/turnhost"
	"plume/internal/app/state"
	statenav "plume/internal/app/state/interaction/navigation"
	"plume/internal/app/state/kit/browserdata"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/agent"
	"plume/internal/core/commands"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
)

const sessionQueryTimeout = 2 * time.Second

var (
	errClipboardImageWriterMissing = errors.New("web: clipboard image writer unavailable")
	errClipboardImageEmpty         = errors.New("web: empty clipboard image")
)

// Deps 定义构造 webbridge.Bridge 所需的最小具体依赖与窄回调（12 字段，零巨型抽象壳）。
type Deps struct {
	App                *state.App
	PanelCtrl          func() *panelframe.Controller
	Sessions           *sessionctl.Controller
	Turns              *turnctl.Controller
	ChatTools          *chattools.Host
	LifeCtx            func() context.Context
	MainWindow         func() *mygo.Window
	Closing            func() bool
	HasWindowFocused   func() bool
	WatchModalBackdrop func() bool
	PopoutPanelTab     func(tabID int)
	OpenExternalURL    func(rawURL, sessionID string, forceExternal bool) error
}

// Bridge 接管原 shell.app 上的 6 个原生 Web 私有字段与全生命周期编排（零互斥锁）。
type Bridge struct {
	deps           Deps
	svc            atomic.Pointer[deskweb.Service]
	panelCtrl      *panelctrl.Controller
	tools          *webtools.Toolkit
	external       *externalBackend
	settingsRev    *ui.Signal[uint64]
	detachStore    atomic.Pointer[func()]
	browserHostRef *panelbrowser.Host
	previewHostRef *panelwebpreview.Host
}

// New 构造 Bridge 并初始化设置修订信号与外部插件后端适配器。
func New(deps Deps) *Bridge {
	b := &Bridge{
		deps:        deps,
		settingsRev: ui.NewSignal(uint64(0)),
	}
	b.external = &externalBackend{bridge: b}
	return b
}

// PanelCtrl 返回原生浏览器与网页预览面板控制器。
func (b *Bridge) PanelCtrl() *panelctrl.Controller {
	if b == nil {
		return nil
	}
	return b.panelCtrl
}

// Tools 返回原生浏览器与网页预览工具集。
func (b *Bridge) Tools() *webtools.Toolkit {
	if b == nil {
		return nil
	}
	return b.tools
}

// Service 返回当前已创建的 *deskweb.Service（只读，不隐式创建）。
func (b *Bridge) Service() *deskweb.Service {
	if b == nil {
		return nil
	}
	return b.svc.Load()
}

// ExternalOps 返回实现 capabilities.ExternalWebOps 的外部插件 Web 后端适配器。
func (b *Bridge) ExternalOps() capabilities.ExternalWebOps {
	if b == nil {
		return nil
	}
	return b.external
}

// activeSessionID 无锁读取当前活跃会话 ID，供主线程 UI 与后台 RunPageAction/协议协程共同安全访问。
func (b *Bridge) activeSessionID() string {
	if b == nil || b.deps.App == nil {
		return ""
	}
	if rt := b.deps.App.RT; rt != nil {
		return rt.CurrentSessionID()
	}
	return b.deps.App.ActiveSessionID()
}

// WireRuntime 在面板框架控制器就绪后创建 panelctrl.Controller 与 webtools.Toolkit，并同步模块开关。
func (b *Bridge) WireRuntime() {
	if b == nil || b.deps.App == nil {
		return
	}
	app := b.deps.App
	b.panelCtrl = panelctrl.New(panelctrl.Deps{
		EnsureService:         b.EnsureService,
		OnSearchEngineChanged: b.SyncSearchRunner,
		PanelCtrl:             b.frameCtrl(),
		SessionStore:          app.RT.Data.Store,
		LifeCtx:               b.lifeCtx,
		MainWindow:            b.deps.MainWindow,
		Spawn:                 app.RT.Spawn,
		PostUI:                app.RT.PostUI,
		CallUI:                app.RT.CallUI,
		ActiveSessionID:       b.activeSessionID,
		ResolveSessionCWD: func(sid string) string {
			return b.resolveSessionCWDSafe(b.lifeCtx(), sid)
		},
		IsSessionReadOnly:  b.IsSessionReadOnly,
		SendSessionMessage: b.sendSessionMessage,
		WriteClipboardPNG:  b.WriteClipboardPNG,
		HasWindowFocused:   b.hasWindowFocused,
		ModalBackdrop: func(popout bool) ui.Reader[bool] {
			if popout || b.deps.WatchModalBackdrop == nil {
				return ui.NewSignal(false)
			}
			return ui.NewMemo(b.deps.WatchModalBackdrop)
		},
		NotifyPanelMeta: func() { app.PanelSignals().BumpTabMeta() },
		OpenBrowserTab: func(scope statewf.PanelOwnerKey, background bool) (statewf.PanelTabRef, bool) {
			return b.frameCtrl().Open(panelframe.OpenRequest{
				Kind:       statewf.PanelBrowser,
				Scope:      scope,
				Title:      locales.In("").BrowserPanelTitle(),
				Icon:       icons.Compass,
				Multiple:   true,
				OpenPanel:  !background,
				Background: background,
			})
		},
		FocusBrowserTab:   func(tabID int) bool { return b.frameCtrl().RevealOrFocusTab(tabID) },
		PopoutPanelTab:    b.deps.PopoutPanelTab,
		OpenBackgroundTab: b.openBackgroundTab,
		OnNewBlankTab: func(poolSID, surfID string) {
			if b.deps.App == nil || b.panelCtrl == nil {
				return
			}
			if tabID := panelctrl.ParseBrowserTabID(surfID); tabID > 0 {
				b.onNewBlankTab(tabID)
				return
			}
			if tabID := panelctrl.ParseBrowserTabID(b.panelCtrl.ResolvePrimarySurfaceID(poolSID)); tabID > 0 {
				b.onNewBlankTab(tabID)
			}
		},
	})
	homeDir, _ := os.UserHomeDir()
	b.tools = webtools.New(webtools.Options{
		DataDir:          app.DataDir,
		HomeDir:          homeDir,
		BrowserLease:     b.panelCtrl.BrowserLease,
		PreviewLease:     b.panelCtrl.PreviewLease,
		BrowserEnabled:   b.panelCtrl.BrowserEnabled,
		PreviewEnabled:   b.panelCtrl.PreviewEnabled,
		ResolveSurfaceID: b.panelCtrl.ResolvePrimarySurfaceID,
		ResolveSessionCWD: func(sid string) string {
			return b.resolveSessionCWDSafe(b.lifeCtx(), sid)
		},
		OnStopInspectForAgent: b.panelCtrl.StopInspectForAgent,
		OnRevealBrowserPanel:  func(sid string) { app.RT.PostUI(func() { b.panelCtrl.RevealBrowserPanelPolite(sid) }) },
		OnToggleDevTools:      func(sid string) { b.panelCtrl.ToggleDevTools(sid, "") },
		OnStartNewBlankTab: func(sid string) {
			app.RT.PostUI(func() {
				b.panelCtrl.OpenBrowserPanel(sid)
				if tabID := panelctrl.ParseBrowserTabID(b.panelCtrl.ResolvePrimarySurfaceID(sid)); tabID > 0 {
					b.onNewBlankTab(tabID)
				}
			})
		},
		OnOpenBrowserSettings: func() { app.RT.PostUI(func() { app.OpenSettings(statenav.SecBrowser) }) },
		OnBrowserMutated:      func(sid, tabID string) { b.panelCtrl.NotifyBrowserPageMeta(sid, tabID) },
		OnPreviewMutated:      func(_, _ string) { b.panelCtrl.NotifyPreview() },
		OnPendingChanged:      func(_ string) { b.panelCtrl.NotifyLocal() },
	})
	browserOn := app.Prefs.PluginEnabled(panelbrowser.PluginID, true)
	previewOn := app.Prefs.PluginEnabled(panelwebpreview.PluginID, true)
	b.panelCtrl.SetBrowserEnabled(browserOn)
	b.panelCtrl.SetPreviewEnabled(previewOn)
	b.tools.SetBrowserEnabled(browserOn)
	b.tools.SetPreviewEnabled(previewOn)
}

// EnsureService 返回或懒创建默认驱动的 *deskweb.Service。
func (b *Bridge) EnsureService() *deskweb.Service {
	return b.EnsureServiceWithDriver(nil)
}

func (b *Bridge) defaultMainWindowWebViewFactory() webpage.WebViewFactory {
	if b == nil || b.deps.MainWindow == nil {
		return nil
	}
	// 因为冷启动外链、Agent browser_open 与后台搜索可能早于面板 SyncSurfaceMount 建页，所以始终绑定主窗默认 WebView 工厂。
	return func(opts mygo.WebViewOptions) (*mygo.WebView, error) {
		win := b.deps.MainWindow()
		if win == nil {
			return nil, webpage.ErrDriverUnavailable
		}
		wv, err := win.NewWebView(opts)
		if err == nil && wv == nil {
			return nil, webpage.ErrDriverUnavailable
		}
		return wv, err
	}
}

// EnsureServiceWithDriver 使用指定页面驱动（nil 表示默认驱动）懒创建并原子发布 *deskweb.Service。
func (b *Bridge) EnsureServiceWithDriver(drv deskweb.PageDriver) *deskweb.Service {
	if b == nil || b.isClosing() || b.deps.App == nil {
		return nil
	}
	if svc := b.svc.Load(); svc != nil {
		return svc
	}
	app := b.deps.App
	svc := deskweb.NewService(deskweb.ServiceOptions{
		DataDir:             app.DataDir,
		LifeCtx:             b.lifeCtx,
		MainWindow:          b.deps.MainWindow,
		DefaultNewWebView:   b.defaultMainWindowWebViewFactory(),
		PageDriver:          drv,
		HasAnyWindowFocused: b.hasWindowFocused,
		ResolveSessionCWD: func(sid string) string {
			return b.resolveSessionCWDSafe(b.lifeCtx(), sid)
		},
		ActiveSessionID:     b.activeSessionID,
		IsSessionReadOnly:   b.IsSessionReadOnly,
		SendSessionMessage:  b.sendSessionMessage,
		OpenExternalURL:     b.deps.OpenExternalURL,
		WriteClipboardImage: b.WriteClipboardPNG,
		CallUI:              app.RT.CallUI,
		PostUI:              app.RT.PostUI,
		OnPreviewChange: func(_, _ string) {
			if b.panelCtrl != nil {
				b.panelCtrl.NotifyPreview()
			}
		},
		OnPreviewPublished: func(_ webprev.PreviewSnapshot) {
			if b.panelCtrl != nil {
				b.panelCtrl.NotifyPreview()
			}
		},
		OnPreviewPage: func(_, snapshotID string, ev webprev.PreviewPageEvent) {
			if b.panelCtrl != nil {
				b.panelCtrl.NotifyPreviewPage(snapshotID, ev)
			}
		},
		PreviewTheme: func() deskweb.PageTheme {
			if b.panelCtrl == nil {
				return deskweb.DefaultPageTheme()
			}
			return b.panelCtrl.PageTheme()
		},
		NewCheckWebView: func(opts mygo.WebViewOptions, width, height int) (deskweb.CheckWindow, error) {
			if b.panelCtrl == nil {
				return deskweb.CheckWindow{}, webpage.ErrDriverUnavailable
			}
			return b.panelCtrl.NewCheckWindow(opts, width, height)
		},
		OnBrowserChange: func() {
			if b.panelCtrl != nil {
				b.panelCtrl.NotifyBrowserPageMeta("", "")
			}
		},
		OnBrowserPageMeta: func(sid, tabID string) {
			if b.panelCtrl != nil {
				b.panelCtrl.NotifyBrowserPageMeta(sid, tabID)
			}
		},
		OnBrowserPopupLogin: func(_, _ string, _ deskweb.PopupLoginResult) {
			if b.panelCtrl != nil {
				b.panelCtrl.NotifyLocal()
			}
		},
		OnOpenVerificationTab: func(sid string, target webpage.ResolvedTarget) {
			if b.panelCtrl != nil {
				b.panelCtrl.OpenVerificationTab(sid, target)
			}
		},
		OnChromeSyncStatus: func(_ chromesync.ChromeSyncStatus) { b.BumpSettingsRev() },
	})
	if !b.svc.CompareAndSwap(nil, svc) {
		svc.Close()
		return b.svc.Load()
	}
	if b.isClosing() {
		if swapped := b.svc.Swap(nil); swapped != nil {
			swapped.Close()
		}
		return nil
	}
	svc.BrowserManager().SetSessionPoolResolver(func(sid string) (string, deskweb.AgentActor) {
		return panelctrl.ResolveBrowserWorkspacePool(app.RT.Data.Store, sid)
	})
	svc.BrowserSettings().SetOnChange(func(_ browserdata.BrowserSettings) {
		if b.panelCtrl != nil {
			b.panelCtrl.NotifyLocal()
		}
		b.BumpSettingsRev()
	})
	if b.panelCtrl != nil {
		b.panelCtrl.BindService(svc)
	}
	if b.tools != nil {
		b.tools.BindService(svc)
	}
	deskweb.BindActiveService(svc)
	b.SyncSearchRunner()
	if reconcile := svc.ReconcileChromeSyncOnStartup(); reconcile != nil && app.RT != nil {
		app.RT.Spawn(func() { _ = reconcile(b.lifeCtx()) })
	}
	return svc
}

// AttachStore 订阅会话删除事件并同步搜索执行器，返回幂等解绑函数。
func (b *Bridge) AttachStore(store *session.Store) func() {
	if b == nil {
		return func() {}
	}
	if prev := b.detachStore.Swap(nil); prev != nil && *prev != nil {
		(*prev)()
	}
	b.SyncSearchRunner()
	if store == nil {
		return func() {}
	}
	var unsubbed atomic.Bool
	rawUnsub := store.OnDeleted(func(sessionID string) { b.OnSessionDeleted(sessionID) })
	unsubOnce := func() {
		if unsubbed.CompareAndSwap(false, true) && rawUnsub != nil {
			rawUnsub()
		}
	}
	var detachFn func()
	detachFn = func() {
		b.detachStore.CompareAndSwap(&detachFn, nil)
		unsubOnce()
	}
	b.detachStore.Store(&detachFn)
	return detachFn
}

// Close 幂等解绑 Store、摘除搜索后端并关闭面板控制器与底层 *deskweb.Service。
func (b *Bridge) Close() {
	if b == nil {
		return
	}
	if prev := b.detachStore.Swap(nil); prev != nil && *prev != nil {
		(*prev)()
	}
	app := b.deps.App
	if app != nil && app.RT != nil && app.RT.Ext != nil && app.RT.Ext.ExtBundle != nil {
		if app.RT.Ext.ExtBundle.SearchEngine != nil {
			app.RT.Ext.ExtBundle.SearchEngine.SetBrowserBackend(nil)
		}
		if app.RT.Ext.ExtBundle.Fetcher != nil {
			app.RT.Ext.ExtBundle.Fetcher.SetBrowserRenderer(nil)
		}
	}
	if b.panelCtrl != nil {
		b.panelCtrl.Close()
	}
	if svc := b.svc.Swap(nil); svc != nil {
		svc.Close()
	}
}

// FreezeTabsPersistence 在关停前刷盘并停止浏览器标签持久化任务。
func (b *Bridge) FreezeTabsPersistence() {
	if svc := b.Service(); svc != nil && svc.BrowserManager() != nil {
		svc.BrowserManager().FlushAndStopTabsPersistence()
	}
}

// SyncSearchRunner 根据浏览器模块启用态与服务实例同步外置搜索/抓取后端。
func (b *Bridge) SyncSearchRunner() {
	if b == nil || b.deps.App == nil || b.deps.App.RT == nil || b.deps.App.RT.Ext == nil || b.deps.App.RT.Ext.ExtBundle == nil {
		return
	}
	bundle := b.deps.App.RT.Ext.ExtBundle
	enabled := b.panelCtrl != nil && b.panelCtrl.BrowserEnabled()
	svc := b.svc.Load()
	if svc == nil || !enabled {
		if bundle.SearchEngine != nil {
			bundle.SearchEngine.SetBrowserBackend(nil)
		}
		if bundle.Fetcher != nil {
			bundle.Fetcher.SetBrowserRenderer(nil)
		}
		if svc != nil {
			svc.SearchRunner().SetEnabled(false)
		}
		return
	}
	runner := svc.SearchRunner()
	runner.SetEnabled(true)
	if bundle.SearchEngine != nil {
		bundle.SearchEngine.SetBrowserBackend(runner)
	}
	if bundle.Fetcher != nil {
		bundle.Fetcher.SetBrowserRenderer(runner)
	}
}

// NewPromptHook 构造原生浏览器技能与网页预览上下文提示词注入钩子。
func (b *Bridge) NewPromptHook() agent.Hook {
	return turnctl.NewNativeWebPromptHook(
		func() (string, string) {
			if b == nil || b.tools == nil {
				return "", ""
			}
			var browserSkill, previewGuide string
			if b.tools.BrowserEnabled() {
				browserSkill = webtools.BrowserSkillMarkdown()
			}
			if b.tools.PreviewEnabled() {
				previewGuide = webtools.PreviewGuideText()
			}
			return browserSkill, previewGuide
		},
		func(sessionID string) string {
			if b == nil || b.tools == nil || !b.tools.PreviewEnabled() {
				return ""
			}
			tid := ""
			if b.deps.Turns != nil {
				tid = b.deps.Turns.ActiveTurnID(sessionID)
			}
			return b.tools.DrainPreviewContextForTurn(sessionID, tid)
		},
	)
}

// OnTurnStarted 通知面板控制器与工具集指定会话已开始新回合。
func (b *Bridge) OnTurnStarted(sid string) {
	if b == nil {
		return
	}
	if b.panelCtrl != nil {
		b.panelCtrl.OnTurnStarted(sid)
	}
	if b.tools != nil {
		b.tools.OnTurnStarted(sid)
	}
}

// OnTurnFinished 通知面板控制器与工具集指定会话回合已结束。
func (b *Bridge) OnTurnFinished(sid string) {
	if b == nil {
		return
	}
	if b.panelCtrl != nil {
		b.panelCtrl.OnTurnFinished(sid)
	}
	if b.tools != nil {
		b.tools.OnTurnFinished(sid)
	}
}

// OnSessionDeleted 清理被删除会话关联的浏览器与预览运行态。
func (b *Bridge) OnSessionDeleted(sid string) {
	if b == nil {
		return
	}
	if b.panelCtrl != nil {
		b.panelCtrl.OnSessionDeleted(sid)
	}
	if b.tools != nil {
		b.tools.OnSessionDeleted(sid)
	}
}

// AdoptDraftPanel 在草稿转正为正式会话时迁移浏览器面板绑定。
func (b *Bridge) AdoptDraftPanel(newSID string) {
	if b != nil && b.panelCtrl != nil {
		b.panelCtrl.AdoptDraft(newSID)
	}
}

// SnapshotBrowserPanelContext 采样当前会话的浏览器标签上下文摘要供回合注入。
func (b *Bridge) SnapshotBrowserPanelContext(sessionID string) []turnhost.BrowserPanelTabSnapshot {
	if b == nil || b.panelCtrl == nil || !b.panelCtrl.BrowserEnabled() {
		return nil
	}
	raw := b.panelCtrl.SnapshotBrowserPanelContext(sessionID)
	out := make([]turnhost.BrowserPanelTabSnapshot, len(raw))
	for i, t := range raw {
		out[i] = turnhost.BrowserPanelTabSnapshot(t)
	}
	return out
}

// WatchSettingsRev 订阅浏览器设置修订信号。
func (b *Bridge) WatchSettingsRev() uint64 {
	if b == nil || b.settingsRev == nil {
		return 0
	}
	return b.settingsRev.Get()
}

// BumpSettingsRev 在主线程递增浏览器设置修订信号。
func (b *Bridge) BumpSettingsRev() {
	if b == nil || b.settingsRev == nil || b.deps.App == nil || b.deps.App.RT == nil {
		return
	}
	b.deps.App.RT.PostUI(func() {
		if b.settingsRev != nil {
			b.settingsRev.Set(b.settingsRev.Peek() + 1)
		}
	})
}

func (b *Bridge) frameCtrl() *panelframe.Controller {
	if b == nil || b.deps.PanelCtrl == nil {
		return nil
	}
	return b.deps.PanelCtrl()
}

func (b *Bridge) lifeCtx() context.Context {
	if b != nil && b.deps.LifeCtx != nil {
		if ctx := b.deps.LifeCtx(); ctx != nil {
			return ctx
		}
	}
	return context.Background()
}

func (b *Bridge) isClosing() bool {
	return b != nil && b.deps.Closing != nil && b.deps.Closing()
}

func (b *Bridge) hasWindowFocused() bool {
	return b != nil && b.deps.HasWindowFocused != nil && b.deps.HasWindowFocused()
}

func (b *Bridge) openBackgroundTab(kind statewf.PanelTabKind, title string, icon *ui.SVG, scope statewf.PanelOwnerKey) {
	if fc := b.frameCtrl(); fc != nil {
		_, _ = fc.Open(panelframe.OpenRequest{Kind: kind, Title: title, Icon: icon, Background: true, Scope: scope})
	}
}

func (b *Bridge) resolveSessionCWDSafe(ctx context.Context, sid string) string {
	if b == nil || b.deps.App == nil || b.deps.App.RT == nil || b.deps.App.RT.Data == nil || b.deps.App.RT.Data.Store == nil {
		return ""
	}
	target := strings.TrimSpace(sid)
	if target == "" {
		return ""
	}
	if ctx == nil {
		ctx = b.lifeCtx()
	}
	qctx, cancel := context.WithTimeout(ctx, sessionQueryTimeout)
	defer cancel()
	sum, err := b.deps.App.RT.Data.Store.Get(qctx, target)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(sum.CWD)
}

// IsSessionReadOnly 线程安全地经 SQLite 与 Agent 实时计划态判定会话是否只读；缺依赖、不存在或查库出错时严格 fail-closed 返回 true。
func (b *Bridge) IsSessionReadOnly(sessionID string) bool {
	if b == nil || b.deps.App == nil || b.deps.App.RT == nil || b.deps.App.RT.Data == nil || b.deps.App.RT.Data.Store == nil || b.deps.App.RT.Agent == nil {
		return true
	}
	target := strings.TrimSpace(sessionID)
	if target == "" {
		return true
	}
	qctx, cancel := context.WithTimeout(b.lifeCtx(), sessionQueryTimeout)
	defer cancel()
	store := b.deps.App.RT.Data.Store
	sum, err := store.Get(qctx, target)
	if err != nil || strings.TrimSpace(sum.ID) == "" || sum.Archived || sum.IsChild() {
		return true
	}
	ctxRec, err := store.Context(qctx, target)
	if err != nil || ctxRec.PlanMode {
		return true
	}
	return b.deps.App.RT.Agent.IsEffectivePlanReadOnly(qctx, target)
}

// WriteClipboardPNG 将非空 PNG 字节写入宿主剪贴板。
func (b *Bridge) WriteClipboardPNG(pngBytes []byte) error {
	if b == nil || b.deps.App == nil || b.deps.App.Host.WriteClipboardImage == nil {
		return errClipboardImageWriterMissing
	}
	if len(pngBytes) == 0 {
		return errClipboardImageEmpty
	}
	return b.deps.App.Host.WriteClipboardImage(pngBytes)
}

func (b *Bridge) sendSessionMessage(_ context.Context, sessionID, text string) error {
	if b == nil || b.deps.Turns == nil {
		return panelctrl.ErrServiceClosed
	}
	_, err := b.deps.Turns.SendToSession(sessionID, text, commands.DeliveryDefault)
	return err
}
