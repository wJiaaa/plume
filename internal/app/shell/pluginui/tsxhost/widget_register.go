// widget_register.go 统一装配 basic、form、interaction、media 与 embedded 五个 TSX 组件功能子包。
package tsxhost

import (
	"strings"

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
	if rec != nil {
		pluginID = rec.spec.PluginID
		surfaceID = rec.spec.SurfaceID
	}

	basic.Register(app, basic.Hooks{
		MarkTrustedInput: markTrusted,
		OpenLink: func(dest string) {
			openMarkdownLink(host, rec, dest)
		},
	})
	form.Register(app, form.Hooks{
		MarkTrustedInput: markTrusted,
		EnterOverlay: func() {
			rec.enterOverlay(host)
		},
		LeaveOverlay: func() {
			rec.leaveOverlay(host)
		},
	})
	interaction.Register(app, interaction.Hooks{
		IsClosed: func() bool {
			return rec != nil && rec.closed.Load()
		},
		MarkTrustedInput: markTrusted,
		EnterOverlay: func() {
			rec.enterOverlay(host)
		},
		LeaveOverlay: func() {
			rec.leaveOverlay(host)
		},
		EnterModal: func() {
			rec.enterModal(host)
		},
		LeaveModal: func() {
			rec.leaveModal(host)
		},
		Locale: func() string {
			if rec != nil && rec.locale != nil {
				return normalizeLocale(rec.locale.Get())
			}
			return locales.ActiveLocale()
		},
	})

	mediaHooks := media.Hooks{
		PluginID: pluginID,
		IsClosed: func() bool {
			return rec != nil && rec.closed.Load()
		},
		MarkTrustedInput: markTrusted,
		EnterOverlay: func() {
			rec.enterOverlay(host)
		},
		LeaveOverlay: func() {
			rec.leaveOverlay(host)
		},
		EnterModal: func() {
			rec.enterModal(host)
		},
		LeaveModal: func() {
			rec.leaveModal(host)
		},
		Locale: func() string {
			if rec != nil && rec.locale != nil {
				return normalizeLocale(rec.locale.Get())
			}
			return locales.ActiveLocale()
		},
		ReducedMotion: func() bool {
			return rec != nil && rec.reducedMotion != nil && rec.reducedMotion.Get()
		},
		ImportImage: func(paths []string, deliver func(FileImportResult)) {
			rec.importImage(host, paths, deliver)
		},
		PickPaths: func(opts PathPickOptions, deliver func(PathPickResult)) {
			rec.pickPaths(host, opts, deliver)
		},
		AuthorizeDroppedFiles: func(paths []string, deliver func(PathPickResult)) {
			rec.authorizeDroppedFiles(host, paths, deliver)
		},
	}
	if host != nil {
		mediaHooks.ResolveImageRef = func(pid, ref string, maxSide int) (*ui.Bitmap, bool) {
			if rec != nil && strings.HasPrefix(ref, "ui/") {
				return rec.images.bitmap(ref)
			}
			if host.ResolveImageRef == nil {
				return nil, false
			}
			return host.ResolveImageRef(pid, ref, maxSide)
		}
		mediaHooks.ImageReadyRev = host.ImageReadyRev
	}
	media.Register(app, mediaHooks)

	embHooks := embedded.Hooks{
		PluginID:  pluginID,
		SurfaceID: surfaceID,
		IsClosed: func() bool {
			return rec == nil || rec.closed.Load()
		},
		SurfaceVisible: func() bool {
			if rec == nil || rec.surfaceVisible == nil {
				return true
			}
			return rec.surfaceVisible.Get()
		},
	}
	if host != nil {
		embHooks.BuildChatPane = host.BuildChatPane
		embHooks.ReleaseChatPane = host.ReleaseChatPane
		embHooks.NewModelSelect = host.NewModelSelect
		embHooks.BuildSessionRequests = host.BuildSessionRequests
		embHooks.DeclarePanelScope = host.DeclarePanelScope
		embHooks.EnterOverlay = func() { rec.enterOverlay(host) }
		embHooks.LeaveOverlay = func() { rec.leaveOverlay(host) }
		embHooks.BuildTerminal = host.BuildTerminal
		embHooks.SetTerminalFont = host.SetTerminalFont
		embHooks.SetTerminalTheme = host.SetTerminalTheme
		embHooks.EditorTheme = host.EditorTheme
	}
	embedded.Register(app, embHooks)
}
