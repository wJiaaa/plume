// app_runtime.go 负责插件面渲染桥接、Toast、主题/毛玻璃外观控制、网关与当前模型切换。
package app

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"plume/internal/magpie"
)

func (a *app) buildPluginSurfaces(c *ui.Context, p palette) {
	if a.pluginSurfaces == nil || !a.pluginSurfaces.HasSurfaces() {
		return
	}
	a.pluginSurfaces.BuildDock(c, p.core)
}

func (a *app) pushToast(t ui.Toast) {
	for _, sw := range a.sessionWindows {
		if sw != nil && !sw.closing && sw.win != nil && sw.win.IsFocused() {
			sw.pendingToasts = append(sw.pendingToasts, t)
			sw.win.Update(func() {})
			return
		}
	}
	for _, pw := range a.panelWindows {
		if pw != nil && !pw.closing && pw.win != nil && pw.win.IsFocused() {
			pw.pendingToasts = append(pw.pendingToasts, t)
			pw.win.Update(func() {})
			return
		}
	}
	a.enqueueToast(t)
}

func (a *app) reduceMotion(c *ui.Context) bool {
	switch a.prefs.reduceMotionMode() {
	case "on":
		return true
	case "off":
		return false
	default:
		return c.Preferences().ReduceMotion
	}
}

func (a *app) chatMaxWidth() float32 {
	if a.prefs.WideChat {
		return contentWideMaxWidth
	}
	return contentMaxWidth
}

func (a *app) anyRunning() bool {
	if a.draft != nil && a.draft.cancel != nil {
		return true
	}
	for _, view := range a.views {
		if view != nil && view.cancel != nil {
			return true
		}
	}
	return false
}

func (a *app) syncKeepAwake() {
	want := a.prefs.keepAwakeEnabled() && a.anyRunning()
	if want == a.keepAwakeActive {
		return
	}
	a.keepAwakeActive = want
	if a.setKeepAwake != nil {
		a.setKeepAwake(want)
	}
}

func (a *app) hasAnyOverlayOpen() bool {
	return a.hasModalBackdropOpen() || a.hasSessionOverlay() || a.projectMenu != nil ||
		a.sessionList.projectSortMenuOpen || a.projectPickerOpen || a.branchMenuOpen || a.permMenuOpen || a.modelMenuOpen ||
		a.notifyMenuOpen || a.contextMenuOpen || a.thinkingMenuOpen || a.panelAddMenuOpen ||
		a.quotePreviewID != "" || a.ac.open || a.envCard.HasOpenMenu()
}

func (a *app) closeTransientPopovers() {
	a.dismissSidebarHoverCard()
	a.closeSessionMenu()
	a.projectMenu = nil
	a.sessionList.projectSortMenuOpen = false
	a.projectPickerOpen = false
	a.branchMenuOpen = false
	a.permMenuOpen = false
	a.modelMenuOpen = false
	a.notifyMenuOpen = false
	a.contextMenuOpen = false
	a.thinkingMenuOpen = false
	a.thinkingHelpOpen = false
	a.panelAddMenuOpen = false
	a.panelAddMenuIdx = -1
	a.quotePreviewID = ""
	a.fileCandidatesMenu = nil
	a.ac.open = false
	a.envCard.CloseMenus()
	if v := a.currentView(); v != nil {
		v.selQuote.dismiss()
	}
}

// setGateway 换上 Magpie 写进来的网关，挑出输入框用的模型：
// Magpie 接入切换模型前先记住并持久化原非 Magpie 默认模型；断开时保留上次 MagpieDefault 记忆并优先恢复 PreMagpieModel。
func (a *app) setGateway(gateway magpie.Gateway) {
	wasMagpieModel := strings.HasPrefix(a.prefs.Model, "magpie/")
	a.gateway = gateway
	if gateway.Connected && gateway.IsEnabled() && gateway.DefaultModel != "" && gateway.DefaultModel != a.prefs.MagpieDefault {
		if prev := parseModelRefString(a.prefs.Model); prev.ProviderID != "" && prev.ProviderID != magpieVirtualProviderID {
			a.magpieFallback.RememberBeforeMagpie(prev)
			a.prefs.PreMagpieModel = prev.ProviderID + "/" + prev.ModelID
		}
		a.prefs.MagpieDefault = gateway.DefaultModel
		a.prefs.Model = "magpie/" + gateway.DefaultModel
		a.savePreferences()
	}
	if !gateway.Connected {
		a.rebuildModels()
		if wasMagpieModel {
			a.restorePreMagpieModel()
		}
		a.syncSessionModelAndEffortOnSwitch()
		return
	}
	a.rebuildModels()
	a.syncSessionModelAndEffortOnSwitch()
}

// resolvedDarkTarget 返回本帧目标明暗：显式固定为浅色/深色时当帧零等待生效（不等 macOS AppKit 异步 KVO 回调），
// 跟随系统时读取原生窗口主题 c.Theme().Dark。
func (a *app) resolvedDarkTarget(c *ui.Context) bool {
	switch mygo.ThemeSource(a.prefs.Theme) {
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
	a.prefs.Theme = string(source)
	if a.applyThemeSource != nil {
		a.applyThemeSource(source)
	}
	a.savePreferences()
	a.notifyPopoutWindows()
}

// setWindowVibrancy 切换窗口毛玻璃并落盘偏好；底层窗口经 setVibrancy 钩子同步系统材质。
func (a *app) setWindowVibrancy(on bool) {
	if a.prefs.Vibrancy != nil && *a.prefs.Vibrancy == on {
		return
	}
	v := on
	a.prefs.Vibrancy = &v
	a.savePreferences()
	if a.setVibrancy != nil {
		a.setVibrancy(on)
	}
}

// setFontSmoothingPreference 切换 macOS 字体平滑偏好、同步应用域 NSUserDefaults 并提示重启生效。
func (a *app) setFontSmoothingPreference(on bool, restartToast string) {
	if a.prefs.fontSmoothingEnabled() == on {
		return
	}
	v := on
	a.prefs.FontSmoothing = &v
	a.savePreferences()
	if a.setFontSmoothing != nil {
		a.setFontSmoothing(on)
	}
	if restartToast != "" {
		a.pushToast(ui.Toast{Title: restartToast})
	}
}

// activeModel 是下一轮用的模型；没有已启用的供应商或网关模型时 ok 为假。
func (a *app) activeModel() (model composerModel, ok bool) {
	if len(a.models) == 0 {
		return composerModel{}, false
	}
	return a.currentComposerModel(a.modelIdx), true
}

// formatWindow 对齐旧 Plume 的 formatWindow：400K、1M。
func formatWindow(tokens int) string {
	switch {
	case tokens <= 0:
		return ""
	case tokens >= 1_000_000 && tokens%100_000 == 0:
		return fmt.Sprintf("%gM", float64(tokens)/1_000_000)
	case tokens >= 1_000_000:
		return fmt.Sprintf("%.1fM", float64(tokens)/1_000_000)
	}
	return fmt.Sprintf("%dK", tokens/1000)
}
