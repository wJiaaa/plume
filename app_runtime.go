// 应用构造器 newApp 与全局运行时协调（网关/模型切换、主题与毛玻璃、Toast、防休眠与浮层清理）。
package main

import (
	"fmt"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/ui"

	"plume/internal/agent"
	"plume/internal/magpie"
	"plume/internal/project"
	"plume/internal/session"
	"plume/internal/tools"
	"plume/internal/ui/pluginsurface"
)

// newApp 给出停在新对话上的 app，并开始按顺序写偏好。store 为 nil 时只能看不能用，原因在 errorText。
func newApp(dataDir string, store *session.Store, prefs preferences, update func(fn func())) *app {
	prefs.SidebarWidth = normalizeSidebarWidth(prefs.SidebarWidth)
	prefs.PanelWidth = normalizePanelWidth(prefs.PanelWidth)
	a := &app{
		dataDir:            dataDir,
		store:              store,
		newModel:           anthropicModel,
		newTerminal:        terminal.New,
		updater:            mygoUpdaterAdapter{},
		newPopoutWindow:    defaultPopoutWindowFactory,
		openFileDialog:     mygo.Dialog.Open,
		openDirDialog:      mygo.Dialog.Open,
		saveFileDialog:     mygo.Dialog.Save,
		readClipboardImage: mygo.Clipboard.ReadImage,
		applyThemeSource:   mygo.Theme.SetSource,
		update:             update,
		preferenceWrites:   make(chan []byte, 16),
		projectWrites:      make(chan []project.Project, 16),
		prefs:              prefs,
		views:              map[string]*sessionView{},
		drafts:             map[string]sessionDraft{},
		sessionPanels:      map[string]*sessionPanelState{},
		sessionWindows:     map[string]*sessionPopoutWindow{},
		history:            []string{""},
		sidebarOpen:        true,
		sessionList:        newSessionListState(),
		settingsSection:    secAppearance,
		modelMenuPick:      railPickAll,
		modelMenuLastPtr:   ui.Point{X: -1, Y: -1},
		inputHistoryCursor: -1,
		archivedSelected:   map[string]bool{},
		ac:                 composerAutocompleteState{pendingCursor: -1},
		pluginSurfaces:     pluginsurface.NewState(nil),
	}
	if store != nil {
		reg := agent.NewRegistry()
		tools.RegisterBuiltins(reg)
		a.agent = agent.NewWithRegistry(store, reg)
	}
	go a.writePreferencesInOrder()
	go a.writeProjectsInOrder()
	return a
}

func (a *app) buildPluginSurfaces(c *ui.Context, p palette) {
	if a.pluginSurfaces == nil || !a.pluginSurfaces.HasSurfaces() {
		return
	}
	a.pluginSurfaces.BuildDock(c, p.core)
}

func (a *app) pushToast(t ui.Toast) {
	a.pendingToasts = append(a.pendingToasts, t)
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
	return a.settingsOpen || a.hasSessionOverlay() || a.hasProjectDialog() || a.projectMenu != nil ||
		a.sessionList.projectSortMenuOpen || a.projectPickerOpen || a.branchMenuOpen || a.permMenuOpen || a.fullAccessConfirm || a.modelMenuOpen || a.cmdKOpen ||
		a.notifyMenuOpen || a.contextMenuOpen || a.thinkingMenuOpen || a.panelAddMenuOpen || a.revertConfirm != nil || a.retryConfirm ||
		a.lightbox != nil || a.quotePreviewID != "" || a.ac.open
}

func (a *app) closeTransientPopovers() {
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
	a.ac.open = false
	if v := a.currentView(); v != nil {
		v.selQuote.dismiss()
	}
}

// setGateway 换上 Magpie 写进来的网关，挑出输入框用的模型：Magpie 在 Agent 页换了模型就跟着换，否则留着人选的。
func (a *app) setGateway(gateway magpie.Gateway) {
	a.gateway = gateway
	a.models = nil
	if gateway.Connected {
		for _, model := range gateway.Models {
			a.models = append(a.models, composerModel{
				id:            "magpie/" + model.ID,
				modelID:       model.ID,
				name:          model.Name,
				provider:      "Magpie",
				window:        formatWindow(model.Context),
				contextTokens: model.Context,
			})
		}
	}
	if gateway.DefaultModel != "" && gateway.DefaultModel != a.prefs.MagpieDefault {
		a.prefs.MagpieDefault = gateway.DefaultModel
		a.prefs.Model = "magpie/" + gateway.DefaultModel
		a.savePreferences()
	}
	a.modelIdx = a.modelIndexByID(a.prefs.Model)
	if a.modelIdx < 0 {
		a.modelIdx = a.modelIndexByID("magpie/" + gateway.DefaultModel)
	}
	if a.modelIdx < 0 {
		a.modelIdx = 0
	}
}

// chooseModel 是人在模型菜单里选了一个。
func (a *app) chooseModel(index int) {
	a.modelIdx = index
	a.prefs.Model = a.models[index].id
	a.savePreferences()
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

// activeModel 是下一轮用的模型；没接上 Magpie 或网关里没有模型时 ok 为假。
func (a *app) activeModel() (model composerModel, ok bool) {
	if !a.gateway.Connected || len(a.models) == 0 {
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
