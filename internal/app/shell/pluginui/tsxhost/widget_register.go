// widget_register.go 统一装配 basic、form、interaction、media 与 embedded 五个 TSX 组件功能子包。
package tsxhost

import (
	"context"
	"time"

	tsx "github.com/egoist/mygo-tsx"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/shell/pluginui/tsxhost/basic"
	"plume/internal/app/shell/pluginui/tsxhost/embedded"
	"plume/internal/app/shell/pluginui/tsxhost/form"
	"plume/internal/app/shell/pluginui/tsxhost/interaction"
	"plume/internal/app/shell/pluginui/tsxhost/media"
	"plume/internal/infra/locales"
)

// RegisterPlumeWidgets 向指定 tsx.App 暴露跨插件高复用 Plume 原生公共组件（无宿主媒体上下文版本）。
func RegisterPlumeWidgets(app *tsx.App) {
	registerPlumeWidgets(app, nil, nil)
}

type widgetHookCtx struct {
	pluginID      string
	surfaceID     string
	ctrl          *Controller
	isClosed      func() bool
	markTrusted   func()
	readLocale    func() string
	readReduced   func() bool
	readVisible   func() bool
	enterOverlay  func()
	leaveOverlay  func()
	enterModal    func()
	leaveModal    func()
	resolveImage  func(pid, ref string, maxSide int) (*ui.Bitmap, bool)
	imageReadyRev func() uint64
	copyText      func(text string)
}

func newWidgetHookCtx(host *Host, rec *surfaceRecord) widgetHookCtx {
	pluginID, surfaceID := "", ""
	var ctrl *Controller
	if rec != nil {
		pluginID = rec.spec.PluginID
		surfaceID = rec.spec.SurfaceID
		if rec.bridge != nil {
			ctrl = rec.bridge.ctrl
		}
	}
	return widgetHookCtx{
		pluginID:    pluginID,
		surfaceID:   surfaceID,
		ctrl:        ctrl,
		isClosed:    func() bool { return rec != nil && rec.closed.Load() },
		markTrusted: func() { rec.markTrustedInput() },
		readLocale: func() string {
			if rec != nil && rec.locale != nil {
				return normalizeLocale(rec.locale.Get())
			}
			return locales.ActiveLocale()
		},
		readReduced: func() bool {
			return rec != nil && rec.reducedMotion != nil && rec.reducedMotion.Get()
		},
		readVisible: func() bool {
			return rec == nil || rec.surfaceVisible == nil || rec.surfaceVisible.Get()
		},
		enterOverlay: func() { rec.enterOverlay(host) },
		leaveOverlay: func() { rec.leaveOverlay(host) },
		enterModal:   func() { rec.enterModal(host) },
		leaveModal:   func() { rec.leaveModal(host) },
		resolveImage: func(pid, ref string, maxSide int) (*ui.Bitmap, bool) {
			return resolveWidgetImageRef(host, ctrl, surfaceOrHostLifeCtx(rec, host), pid, ref, maxSide)
		},
		imageReadyRev: func() uint64 { return combinedImageReadyRev(host, ctrl) },
		copyText:      func(text string) { copyWidgetTextAsync(host, surfaceOrHostLifeCtx(rec, host), pluginID, text) },
	}
}

func resolveWidgetImageRef(host *Host, ctrl *Controller, lifeCtx context.Context, pid, ref string, maxSide int) (*ui.Bitmap, bool) {
	if isAssetImageRef(ref) && ctrl != nil {
		if bmp, ready := ctrl.assetImages.resolve(host, lifeCtx, pid, ref, maxSide); ready && bmp != nil {
			return bmp, true
		}
		if ctrl.assetImages.isDeclaredForPlugin(host, pid, ref) {
			return nil, false
		}
	}
	if host == nil || host.Media.ResolveImageRef == nil {
		return nil, false
	}
	return host.Media.ResolveImageRef(pid, ref, maxSide)
}

func combinedImageReadyRev(host *Host, ctrl *Controller) uint64 {
	var rev uint64
	if host != nil && host.Media.ImageReadyRev != nil {
		rev += host.Media.ImageReadyRev()
	}
	if ctrl != nil {
		rev += ctrl.assetImages.readyRev()
	}
	return rev
}

func copyWidgetTextAsync(host *Host, parentCtx context.Context, pluginID, text string) {
	if host == nil || host.Interaction.CopyText == nil || len(text) > MaxClipboardCopyBytes {
		return
	}
	if parentCtx == nil {
		parentCtx = hostBaseCtx(host)
	}
	copyFn := host.Interaction.CopyText
	go func() {
		ctx, cancel := context.WithTimeout(parentCtx, 2*time.Second)
		defer cancel()
		_ = copyFn(ctx, pluginID, text) // 复制按钮直接反馈成功态，偶发剪贴板竞争不阻断 UI 线程
	}()
}

func resolveBaseCtx(fn func() context.Context) context.Context {
	if fn != nil {
		if ctx := fn(); ctx != nil {
			return ctx
		}
	}
	return context.Background()
}

func hostBaseCtx(host *Host) context.Context {
	if host == nil {
		return context.Background()
	}
	return resolveBaseCtx(host.Lifecycle.BaseCtx)
}

func surfaceOrHostLifeCtx(rec *surfaceRecord, host *Host) context.Context {
	if rec != nil && rec.lifeCtx != nil {
		return rec.lifeCtx
	}
	return hostBaseCtx(host)
}

func registerPlumeWidgets(app *tsx.App, host *Host, rec *surfaceRecord) {
	w := newWidgetHookCtx(host, rec)
	basic.Register(app, buildBasicHooks(host, rec, w))
	form.Register(app, buildFormHooks(host, w))
	interaction.Register(app, interaction.Hooks{
		IsClosed:         w.isClosed,
		SurfaceVisible:   w.readVisible,
		MarkTrustedInput: w.markTrusted,
		EnterOverlay:     w.enterOverlay,
		LeaveOverlay:     w.leaveOverlay,
		EnterModal:       w.enterModal,
		LeaveModal:       w.leaveModal,
		Locale:           w.readLocale,
	})
	media.Register(app, buildMediaHooks(host, rec, w))
	embedded.Register(app, buildEmbeddedHooks(host, rec, w))
}

func buildBasicHooks(host *Host, rec *surfaceRecord, w widgetHookCtx) basic.Hooks {
	out := basic.Hooks{
		MarkTrustedInput: w.markTrusted,
		Locale:           w.readLocale,
		ReducedMotion:    w.readReduced,
		CopyText:         w.copyText,
		OpenLink:         func(dest string) { openMarkdownLink(host, rec, dest) },
	}
	if host != nil {
		if host.Chat.BuildMarkdown != nil {
			out.BuildMarkdown = func(opts basic.MarkdownOptions) bool {
				return host.Chat.BuildMarkdown(w.pluginID, w.surfaceID, opts)
			}
		}
		if host.Interaction.OpenMarkdownImage != nil {
			out.OpenImage = func(url, alt string) {
				_ = rec.consumeTrustedInput()
				host.Interaction.OpenMarkdownImage(url, alt)
			}
		}
		out.BuildBackToBottom = host.Chat.BuildBackToBottom
	}
	return out
}

func buildFormHooks(host *Host, w widgetHookCtx) form.Hooks {
	out := form.Hooks{
		PluginID:         w.pluginID,
		SurfaceID:        w.surfaceID,
		IsClosed:         w.isClosed,
		MarkTrustedInput: w.markTrusted,
		EnterOverlay:     w.enterOverlay,
		LeaveOverlay:     w.leaveOverlay,
		SurfaceVisible:   w.readVisible,
		Locale:           w.readLocale,
		ReducedMotion:    w.readReduced,
		ResolveImageRef:  w.resolveImage,
		ImageReadyRev:    w.imageReadyRev,
	}
	if host != nil {
		out.ModelCatalog = host.Chat.ModelCatalog
	}
	return out
}

func buildMediaHooks(host *Host, rec *surfaceRecord, w widgetHookCtx) media.Hooks {
	out := media.Hooks{
		PluginID:         w.pluginID,
		SurfaceID:        w.surfaceID,
		IsClosed:         w.isClosed,
		MarkTrustedInput: w.markTrusted,
		EnterOverlay:     w.enterOverlay,
		LeaveOverlay:     w.leaveOverlay,
		EnterModal:       w.enterModal,
		LeaveModal:       w.leaveModal,
		Locale:           w.readLocale,
		ReducedMotion:    w.readReduced,
		ResolveImageRef:  w.resolveImage,
		ImageReadyRev:    w.imageReadyRev,
		ImportImage: func(paths []string, deliver func(FileImportResult)) {
			rec.importImage(host, paths, deliver)
		},
		PickPaths: func(opts PathPickOptions, deliver func(PathPickResult)) {
			rec.pickPaths(host, opts, deliver)
		},
		AuthorizeDroppedFiles: func(paths []string, deliver func(PathPickResult)) {
			rec.authorizeDroppedFiles(host, paths, deliver)
		},
		FilterAuthorizedPaths: func(paths []string) []string {
			if w.ctrl == nil {
				return nil
			}
			return w.ctrl.filterAuthorizedPluginPaths(w.pluginID, paths)
		},
	}
	if host != nil {
		out.BuildAttachmentStrip = host.Chat.BuildAttachmentStrip
		out.BuildSentAttachments = host.Chat.BuildSentAttachments
	}
	return out
}

func buildEmbeddedHooks(host *Host, rec *surfaceRecord, w widgetHookCtx) embedded.Hooks {
	out := embedded.Hooks{
		PluginID:         w.pluginID,
		SurfaceID:        w.surfaceID,
		IsClosed:         func() bool { return rec == nil || rec.closed.Load() },
		SurfaceVisible:   w.readVisible,
		MarkTrustedInput: w.markTrusted,
	}
	if host != nil {
		out.BuildChatPane = host.Chat.BuildChatPane
		out.ReleaseChatPane = host.Chat.ReleaseChatPane
		out.BuildRequests = host.Chat.BuildRequests
		out.BuildTurnTools = host.Chat.BuildTurnTools
		out.BuildListRow = host.Interaction.BuildListRow
		out.BuildTerminal = host.Terminal.BuildTerminal
		out.SetTerminalFont = host.Terminal.SetTerminalFont
		out.SetTerminalTheme = host.Terminal.SetTerminalTheme
		out.EditorTheme = host.Interaction.EditorTheme
	}
	return out
}
