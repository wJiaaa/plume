// entry.go 定义 dialog 原子业务包的控制器视图壳、最小 Host 契约与对外公开入口。
package dialog

import (
	"plume/internal/app/settings/appearance"
	commandsview "plume/internal/app/settings/commands"
	"plume/internal/app/settings/models"
	setproviders "plume/internal/app/settings/providers"
	"plume/internal/app/settings/storage"
	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/core/agent"
	"plume/internal/core/commands"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

// Host 定义设置弹窗主容器与常规/归档/扩展子页所需的跨大域回调契约。
type Host struct {
	Appearance *appearance.Host
	Models     *models.Host
	Providers  *setproviders.Host
	Storage    *storage.Host

	ChangeLocale                      func(tag string)
	CurrentChosenLocale               func() string
	HasBlockingNavModal               func(allowSettings, allowCmdK bool) bool
	HasSkinStudioDialog               func() bool
	InvalidateAutocompleteCaches      func()
	IsOpenAtLogin                     func() bool
	MemorySummarizeDisabledReason     func() string
	NotifyPopoutWindows               func()
	OpenFilePreviewAtLine             func(filePath string, line int)
	OpenHookRunsModal                 func(sessionID string)
	OpenOnboarding                    func()
	OpenSession                       func(sessionID string)
	OpenSessionDeleteConfirm          func(s session.Summary)
	RefreshPendingHooks               func(cwd string)
	RequestPermissionModeChange       func(mode agent.PermissionMode)
	SetSessionArchived                func(id string, archived bool)
	SetSideChatDefaultModel           func(modelID string) error
	SideChatDefaultModel              func() (modelID string, enabled bool)
	SyncSessionModelAndEffortOnSwitch func()
	ToggleCmdK                        func()
	ToggleOpenAtLogin                 func(enabled bool)

	overlayTrack theme.DialogMotionTrack
	prewarmDone  bool
}

func (h *Host) orEmpty() *Host {
	if h == nil {
		return &Host{}
	}
	return h
}

type view struct {
	*state.App
	host *Host
}

// BuildSettingsOverlay 渲染主设置模态浮层壳与当前分组页。
func BuildSettingsOverlay(a *state.App, h *Host, p theme.Palette) {
	(&view{App: a, host: h.orEmpty()}).buildSettingsOverlay(p)
}

// HasSettingsChildOverlay 报告设置弹窗上方是否存在未关闭的子浮层或弹窗。
func HasSettingsChildOverlay(a *state.App, h *Host) bool {
	return (&view{App: a, host: h.orEmpty()}).hasSettingsChildOverlay()
}

// OpenCommandsSettings 打开设置弹窗并定位到自定义斜杠命令管理页。
func OpenCommandsSettings(a *state.App) {
	(&view{App: a}).openCommandsSettings()
}

// OpenPluginSettings 打开设置弹窗定位到「插件」页，并直接进入指定插件的二级配置详情页。
func OpenPluginSettings(a *state.App, pluginID string) {
	(&view{App: a}).openPluginSettings(pluginID)
}

// BuildCommandsSettingsOverlays 渲染设置命令页的表单与删除确认子浮层。
func BuildCommandsSettingsOverlays(a *state.App, h *Host, p theme.Palette) {
	(&view{App: a, host: h.orEmpty()}).buildCommandsSettingsOverlays(p)
}

// HasSettingsCommandsOverlay 报告设置命令页当前是否打开了子浮层。
func HasSettingsCommandsOverlay(a *state.App) bool {
	v := &view{App: a}
	return a.Settings.SettingsOpen && a.Settings.SettingsSection == state.SecCommands && v.commandsState().HasChildOverlay()
}

// BuildPersonalizationSettingsOverlays 渲染设置个性化页的语气下拉、预设编辑与确认子浮层。
func BuildPersonalizationSettingsOverlays(a *state.App, p theme.Palette) {
	(&view{App: a}).buildPersonalizationSettingsOverlays(p)
}

// OpenScriptsSettings 打开设置弹窗并定位到「项目脚本」页（可选指定初始项目作用域）。
func OpenScriptsSettings(a *state.App, projectID string) {
	(&view{App: a}).openScriptsSettings(projectID)
}

// OpenScriptEditor 打开设置弹窗定位到「项目脚本」页，并直接唤起目标脚本编辑弹窗。
func OpenScriptEditor(a *state.App, projectID, scriptID string) {
	(&view{App: a}).openScriptEditor(projectID, scriptID)
}

// BuildScriptsSettingsOverlays 渲染项目脚本设置页的作用域菜单、480px 编辑弹窗与确认弹窗。
func BuildScriptsSettingsOverlays(a *state.App, p theme.Palette) {
	(&view{App: a}).buildScriptsSettingsOverlays(p)
}

// BuildSetupStatusBar 渲染工作树初始化同步屏障期间位于输入框上方的等待状态条。
func BuildSetupStatusBar(a *state.App, p theme.Palette) {
	(&view{App: a}).buildSetupStatusBar(p)
}

// BuildSettingsExtOverlays 渲染 Phase 6 钩子、网页搜索、索引库、默认模型、记忆与插件设置页的子浮层。
func BuildSettingsExtOverlays(a *state.App, h *Host, p theme.Palette) {
	(&view{App: a, host: h.orEmpty()}).buildExtSettingsOverlays(p)
}

// RefreshSettingsPersonalization 失效个性化设置页的预设与指令缓存，以便主窗回前台时重读磁盘。
func RefreshSettingsPersonalization(a *state.App) {
	st := (&view{App: a}).personalizationState()
	st.PresetsLoaded = false
	a.Signals.Notify(kit.DomainSettings)
}

// RefreshSettingsCommands 刷新设置命令页当前选定项目与全局目录的命令列表。
func RefreshSettingsCommands(a *state.App, force bool) {
	(&view{App: a}).refreshSettingsCommands(force)
}

// SwitchSettingsSection 切换设置弹窗的当前分组并清理上一分组的临时子浮层。
func SwitchSettingsSection(a *state.App, id state.SettingsSectionID) {
	(&view{App: a}).switchSettingsSection(id)
}

// CommandsState 返回挂接在 state.App 上的设置命令页状态实例。
func CommandsState(a *state.App) *commandsview.State {
	return (&view{App: a}).commandsState()
}

// CommandsSettingsProjects 返回设置命令页可用的项目目录选项。
func CommandsSettingsProjects(a *state.App) []commandsview.ProjectChoice {
	return (&view{App: a}).commandsSettingsProjects()
}

// CommandsSettingsActiveCWD 返回设置命令页当前选中的有效项目绝对路径。
func CommandsSettingsActiveCWD(a *state.App) string {
	return (&view{App: a}).commandsSettingsActiveCWD()
}

// RemoveCommandFromSettings 从设置命令页移出并删除指定磁盘命令。
func RemoveCommandFromSettings(a *state.App, h *Host, cmd commands.DiskCommand, cwd string, m locales.Messages) {
	(&view{App: a, host: h.orEmpty()}).removeCommandFromSettings(cmd, cwd, m)
}
