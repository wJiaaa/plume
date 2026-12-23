// widget_register.go 统一装配 basic、form、interaction、media 与 embedded 五个 TSX 组件功能子包，
// 并对外重导出聊天窗格命名空间校验与终端配色叠加等稳定工具入口。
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
	"plume/internal/ui/tokens/theme"
)

// RegisterPlumeWidgets 向指定 tsx.App 暴露跨插件高复用 Plume 原生公共组件（无宿主媒体上下文版本）。
func RegisterPlumeWidgets(app *tsx.App) {
	registerPlumeWidgets(app, nil, nil)
}

// NormalizeChatPaneScopeKey 校验并规范化插件内聊天窗格命名空间键，仅允许 [a-z0-9_-] 且最长 32 字节。
func NormalizeChatPaneScopeKey(raw string) (string, error) {
	return embedded.NormalizeChatPaneScopeKey(raw)
}

// ApplyTerminalThemeJSON 将可选 JSON 终端配色叠加到宿主默认终端色板；空串、超长或非法 JSON 时原样返回基线色板。
func ApplyTerminalThemeJSON(base theme.TerminalColors, raw string) theme.TerminalColors {
	return embedded.ApplyTerminalThemeJSON(base, raw)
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
		embHooks.BuildTerminal = host.BuildTerminal
		embHooks.SetTerminalFont = host.SetTerminalFont
		embHooks.SetTerminalTheme = host.SetTerminalTheme
		embHooks.EditorTheme = host.EditorTheme
	}
	embedded.Register(app, embHooks)
}
