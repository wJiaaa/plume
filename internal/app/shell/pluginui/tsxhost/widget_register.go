// widget_register.go 统一装配 basic、form、interaction、media 与 embedded 五个 TSX 组件功能子包。
package tsxhost

import (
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

func registerPlumeWidgets(app *tsx.App, host *Host, rec *surfaceRecord) {
	markTrusted := func() {
		rec.markTrustedInput()
	}
	pluginID, surfaceID := "", ""
	var ctrl *Controller
	if rec != nil {
		pluginID = rec.spec.PluginID
		surfaceID = rec.spec.SurfaceID
		if rec.bridge != nil {
			ctrl = rec.bridge.ctrl
		}
	}
	surfaceVisible := func() bool {
		if rec == nil || rec.surfaceVisible == nil {
			return true
		}
		return rec.surfaceVisible.Get()
	}
	localeFn := func() string {
		if rec != nil && rec.locale != nil {
			return normalizeLocale(rec.locale.Get())
		}
		return locales.ActiveLocale()
	}
	reducedFn := func() bool {
		return rec != nil && rec.reducedMotion != nil && rec.reducedMotion.Get()
	}

	basicHooks := basic.Hooks{
		MarkTrustedInput: markTrusted,
		Locale:           localeFn,
		OpenLink: func(dest string) {
			openMarkdownLink(host, rec, dest)
		},
		PushVirtualRow: func(info basic.VirtualRowInfo, mount func()) {
			rec.pushVirtualRow(info, mount)
		},
	}
	if host != nil {
		if host.BuildMarkdown != nil {
			basicHooks.BuildMarkdown = func(opts basic.MarkdownOptions) bool {
				return host.BuildMarkdown(pluginID, surfaceID, opts)
			}
		}
		if host.OpenMarkdownImage != nil {
			basicHooks.OpenImage = func(url, alt string) {
				_ = rec.consumeTrustedInput()
				host.OpenMarkdownImage(url, alt)
			}
		}
		basicHooks.BuildBackToBottom = host.BuildBackToBottom
	}
	basic.Register(app, basicHooks)

	formHooks := form.Hooks{
		MarkTrustedInput: markTrusted,
		EnterOverlay:     func() { rec.enterOverlay(host) },
		LeaveOverlay:     func() { rec.leaveOverlay(host) },
		SurfaceVisible:   surfaceVisible,
		Locale:           localeFn,
		ReducedMotion:    reducedFn,
	}
	if host != nil {
		formHooks.ModelCatalog = host.ModelCatalog
	}
	form.Register(app, formHooks)

	interaction.Register(app, interaction.Hooks{
		IsClosed: func() bool {
			return rec != nil && rec.closed.Load()
		},
		SurfaceVisible:   surfaceVisible,
		MarkTrustedInput: markTrusted,
		EnterOverlay:     func() { rec.enterOverlay(host) },
		LeaveOverlay:     func() { rec.leaveOverlay(host) },
		EnterModal:       func() { rec.enterModal(host) },
		LeaveModal:       func() { rec.leaveModal(host) },
		Locale:           localeFn,
	})

	mediaHooks := media.Hooks{
		PluginID:  pluginID,
		SurfaceID: surfaceID,
		IsClosed: func() bool {
			return rec != nil && rec.closed.Load()
		},
		MarkTrustedInput: markTrusted,
		EnterOverlay:     func() { rec.enterOverlay(host) },
		LeaveOverlay:     func() { rec.leaveOverlay(host) },
		EnterModal:       func() { rec.enterModal(host) },
		LeaveModal:       func() { rec.leaveModal(host) },
		Locale:           localeFn,
		ReducedMotion:    reducedFn,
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
			if ctrl == nil {
				return nil
			}
			return ctrl.filterAuthorizedPluginPaths(pluginID, paths)
		},
	}
	if host != nil {
		mediaHooks.ResolveImageRef = func(pid, ref string, maxSide int) (*ui.Bitmap, bool) {
			if host.ResolveImageRef == nil {
				return nil, false
			}
			return host.ResolveImageRef(pid, ref, maxSide)
		}
		mediaHooks.ImageReadyRev = host.ImageReadyRev
		mediaHooks.BuildAttachmentStrip = host.BuildAttachmentStrip
		mediaHooks.BuildSentAttachments = host.BuildSentAttachments
	}
	media.Register(app, mediaHooks)

	embHooks := embedded.Hooks{
		PluginID:       pluginID,
		SurfaceID:      surfaceID,
		IsClosed:       func() bool { return rec == nil || rec.closed.Load() },
		SurfaceVisible: surfaceVisible,
	}
	if host != nil {
		embHooks.BuildChatPane = host.BuildChatPane
		embHooks.ReleaseChatPane = host.ReleaseChatPane
		embHooks.BuildRequests = host.BuildRequests
		embHooks.BuildTurnTools = host.BuildTurnTools
		embHooks.BuildTerminal = host.BuildTerminal
		embHooks.SetTerminalFont = host.SetTerminalFont
		embHooks.SetTerminalTheme = host.SetTerminalTheme
		embHooks.EditorTheme = host.EditorTheme
	}
	embedded.Register(app, embHooks)
}
