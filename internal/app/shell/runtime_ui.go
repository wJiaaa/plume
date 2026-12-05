// runtime_ui.go 负责插件面渲染桥接、浮层态判断、主窗焦点刷新、主题/毛玻璃外观控制与 Magpie 网关切换。
package shell

import (
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	chatmodelmenu "plume/internal/app/chat/modelmenu"
	deskbridge "plume/internal/app/desktop/bridge"
	deskwin "plume/internal/app/desktop/windows"
	panelframe "plume/internal/app/panel/frame"
	panelpreview "plume/internal/app/panel/preview"
	setdialog "plume/internal/app/settings/dialog"
	setproviders "plume/internal/app/settings/providers"
	sidebarproj "plume/internal/app/sidebar/projects"
	"plume/internal/app/state"
	"plume/internal/core/providers/magpie"
	"plume/internal/ui/tokens/theme"
)

func (a *app) buildPluginSurfaces(c *ui.Context, p theme.Palette) {
	if a.PluginSurfaces == nil || !a.PluginSurfaces.HasSurfaces() {
		return
	}
	a.PluginSurfaces.BuildDock(c, p)
}

func (a *app) hasAnyOverlayOpen() bool {
	return deskbridge.HasModalBackdropOpen(&a.App, &a.desktop.bridge) || a.HasSessionOverlay() || a.Workspace.ProjectMenu != nil ||
		a.SessionList.ProjectSortMenuOpen || a.Workspace.ProjectPickerOpen || a.Workspace.BranchMenuOpen || a.Overlays.PermMenuOpen || a.Overlays.ModelMenuOpen ||
		a.Overlays.NotifyMenuOpen || a.Overlays.ContextMenuOpen || a.Overlays.ThinkingMenuOpen || a.Panels.PanelAddMenuOpen ||
		a.Composer.QuotePreviewID != "" || a.Composer.Ac.Open || a.Overlays.EnvCard.HasOpenMenu() || a.Overlays.EnvCard.OverlayOpen || a.AgentRuntime.Workflow.HasOpenPopover() ||
		a.HasOpenPreviewTreePopover() || a.AgentRuntime.EnvRuntime.ScriptsMenuOpen ||
		panelframe.HasDiagnosticsPopoverOpen(&a.App) ||
		panelframe.HasDiagnosticsModalOpen(&a.App)
}

// onMainWindowFocused 在主窗口重获焦点时失效外部命令缓存、刷新当前项目配置，并在命令/常规设置页打开时立即重扫磁盘。
func (a *app) onMainWindowFocused() {
	a.Composer.Ac.ExtCacheAt = time.Time{}
	a.Composer.Ac.CachedItemsValid = false
	if cwd := a.CurrentSessionCWD(); cwd != "" {
		sidebarproj.RefreshProjectConfigFor(&a.App, &a.sidebar.projects, cwd)
	}
	if a.Settings.SettingsOpen && a.Settings.SettingsSection == state.SecCommands {
		setdialog.RefreshSettingsCommands(&a.App, true)
	}
	if a.Settings.SettingsOpen && a.Settings.SettingsSection == state.SecGeneral {
		a.Settings.ProjectLayers.Loaded = false
	}
	if a.Settings.SettingsOpen && a.Settings.SettingsSection == state.SecPersonalization {
		setdialog.RefreshSettingsPersonalization(&a.App)
	}
	for _, tab := range a.Panels.PanelTabs {
		if tab != nil && tab.Kind == state.PanelPreview && tab.Preview != nil {
			panelpreview.RefreshPreviewIfChanged(&a.App, &a.panels.preview, tab.Preview)
		}
	}
	for _, pw := range a.Panels.PanelWindows {
		if pw != nil && pw.Tab != nil && pw.Tab.Kind == state.PanelPreview && pw.Tab.Preview != nil {
			panelpreview.RefreshPreviewIfChanged(&a.App, &a.panels.preview, pw.Tab.Preview)
		}
	}
}

// setGateway 换上 Magpie 写进来的网关，挑出输入框用的模型：
// Magpie 接入切换模型前先记住并持久化原非 Magpie 默认模型；断开时保留上次 MagpieDefault 记忆并优先恢复 PreMagpieModel。
func (a *app) setGateway(gateway magpie.Gateway) {
	wasMagpieModel := strings.HasPrefix(a.Prefs.Model, "magpie/")
	a.Gateway = gateway
	if gateway.Connected && gateway.IsEnabled() && gateway.DefaultModel != "" && gateway.DefaultModel != a.Prefs.MagpieDefault {
		if prev := setproviders.ParseModelRefString(a.Prefs.Model); prev.ProviderID != "" && prev.ProviderID != state.MagpieVirtualProviderID {
			a.MagpieFallback.RememberBeforeMagpie(prev)
			a.Prefs.PreMagpieModel = prev.ProviderID + "/" + prev.ModelID
		}
		a.Prefs.MagpieDefault = gateway.DefaultModel
		a.Prefs.Model = "magpie/" + gateway.DefaultModel
		a.SavePreferences()
	}
	if !gateway.Connected {
		setproviders.RebuildModels(&a.App, &a.settings.providers)
		if wasMagpieModel {
			setproviders.RestorePreMagpieModel(&a.App, &a.settings.providers)
		}
		chatmodelmenu.SyncSessionModelAndEffortOnSwitch(&a.App, &a.chat.modelmenu)
		return
	}
	setproviders.RebuildModels(&a.App, &a.settings.providers)
	chatmodelmenu.SyncSessionModelAndEffortOnSwitch(&a.App, &a.chat.modelmenu)
}

// resolvedDarkTarget 返回本帧目标明暗：显式固定为浅色/深色时当帧零等待生效（不等 macOS AppKit 异步 KVO 回调），
// 跟随系统时读取原生窗口主题 c.Theme().Dark。
func (a *app) resolvedDarkTarget(c *ui.Context) bool {
	switch mygo.ThemeSource(a.Prefs.Theme) {
	case mygo.ThemeDark:
		return true
	case mygo.ThemeLight:
		return false
	default:
		return c.Theme().Dark
	}
}

// setThemeSource 统一所有明暗主题切换入口：写入偏好、通知原生外观并同步刷新所有独立弹出窗口。
func (a *app) setThemeSource(source mygo.ThemeSource) {
	a.Prefs.Theme = string(source)
	if a.Host.ApplyThemeSource != nil {
		a.Host.ApplyThemeSource(source)
	}
	a.SavePreferences()
	deskwin.NotifyPopoutWindows(&a.App)
}

// setWindowVibrancy 切换窗口毛玻璃并落盘偏好；底层窗口经 setVibrancy 钩子同步系统材质。
func (a *app) setWindowVibrancy(on bool) {
	if a.Prefs.Vibrancy != nil && *a.Prefs.Vibrancy == on {
		return
	}
	v := on
	a.Prefs.Vibrancy = &v
	a.SavePreferences()
	if a.Host.SetVibrancy != nil {
		a.Host.SetVibrancy(on)
	}
}

// setFontSmoothingPreference 切换 macOS 字体平滑偏好、同步应用域 NSUserDefaults 并提示重启生效。
func (a *app) setFontSmoothingPreference(on bool, restartToast string) {
	if a.Prefs.FontSmoothingEnabled() == on {
		return
	}
	v := on
	a.Prefs.FontSmoothing = &v
	a.SavePreferences()
	if a.Host.SetFontSmoothing != nil {
		a.Host.SetFontSmoothing(on)
	}
	if restartToast != "" {
		a.PushToast(ui.Toast{Title: restartToast})
	}
}
