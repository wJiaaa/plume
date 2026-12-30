// entry.go 定义 dialog 原子业务包的控制器视图壳、最小 Host 契约与对外公开入口。
package dialog

import (
	"context"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/settings/appearance"
	commandsview "plume/internal/app/settings/commands"
	browserset "plume/internal/app/settings/dialog/browser"
	collabset "plume/internal/app/settings/dialog/collab"
	"plume/internal/app/settings/dialog/defaultmodels"
	memset "plume/internal/app/settings/dialog/memory"
	motionview "plume/internal/app/settings/dialog/motion"
	persview "plume/internal/app/settings/dialog/personalization"
	pluginsview "plume/internal/app/settings/dialog/plugins"
	readingview "plume/internal/app/settings/dialog/reading"
	scriptssettings "plume/internal/app/settings/dialog/scripts"
	searchset "plume/internal/app/settings/dialog/searchindex"
	streamview "plume/internal/app/settings/dialog/streaming"
	subagentset "plume/internal/app/settings/dialog/subagents"
	usageset "plume/internal/app/settings/dialog/usage"
	worktreeset "plume/internal/app/settings/dialog/worktree"
	"plume/internal/app/settings/models"
	setproviders "plume/internal/app/settings/providers"
	"plume/internal/app/settings/storage"
	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	statenav "plume/internal/app/state/interaction/navigation"
	"plume/internal/app/state/kit"
	"plume/internal/core/agent"
	"plume/internal/core/agent/prompt"
	"plume/internal/core/commands"
	"plume/internal/core/session"
	wt "plume/internal/core/workspace/gitutil/worktree"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/tokens/theme"
)

// PluginSlotsHost 定义设置页所需的统一插件目录、启停控制、设置主体挂载与左侧动态导航窄回调契约。
type PluginSlotsHost struct {
	Catalog            func(m locales.Messages) []stateplugins.PluginOverview
	SetEnabled         func(pluginID string, enabled bool) error
	SetToolsPinned     func(pluginID string, pinned bool) error
	IsEnabled          func(pluginID string) bool
	HasSettings        func(pluginID string) bool
	IsHTMLSettings     func(pluginID string) bool
	HasChildOverlay    func(pluginID string) bool
	HasModalOverlay    func(pluginID string) bool
	BuildSettings      func(pluginID string)
	SettingsNavEntries func(m locales.Messages) []stateplugins.SettingsNavEntry
}

// Deps 定义设置弹窗主容器与常规/归档/扩展子页所需的跨大域回调与子宿主依赖契约。
type Deps struct {
	Appearance        *appearance.Host
	Models            *models.Host
	Providers         *setproviders.Host
	Storage           *storage.Host
	Plugins           *PluginSlotsHost
	Worktree          *wt.Coordinator
	BrowserSettings   browserset.Host
	SessionsSettings  collabset.SessionsHost
	SpawnSettings     collabset.SpawnSessionHost
	SubagentsSettings subagentset.Host

	ActiveWorktreeSessionIDs      func(ctx context.Context) map[string]bool
	ChangeLocale                  func(tag string)
	CurrentChosenLocale           func() string
	HasBlockingNavModal           func(allowSettings, allowCmdK bool) bool
	HasPluginModalOpen            func() bool
	InvalidateAutocompleteCaches  func()
	IsOpenAtLogin                 func() bool
	IsWorktreeSessionRunning      func(ctx context.Context, sessionID string) bool
	MemorySummarizeDisabledReason func() string
	OnWorktreeMutated             func(sessionID string)
	OpenOnboarding                func()
	OpenSession                   func(sessionID string)
	OpenSessionDeleteConfirm      func(s session.Summary)
	RevealWorktreeRoot            func(sessionID string) error
	SetDefaultPermission          func(mode agent.PermissionMode)
	SetSessionArchived            func(id string, archived bool)
	SetSplitViewEnabled           func(enabled bool)
	ToggleCmdK                    func()
	ToggleOpenAtLogin             func(enabled bool)
}

// Host 承载设置弹窗主容器的外部依赖（Deps）并私有持有长生命周期运行态指针与动效轨，重装配时仅替换 Deps 即可保留状态。
type Host struct {
	Deps

	ui                      *DialogUIState
	scripts                 *scriptssettings.ScriptsSettingsState
	overlayTrack            theme.DialogMotionTrack
	overlayMounted          func() bool
	afterClosed             func()
	prewarmDone             bool
	defaultModels           *defaultmodels.State
	defaultModelsMemPending bool
	personalization         *persview.State
	commands                *commandsview.State
	webSearch               *searchset.WebSearchState
	memory                  *memset.State
	usage                   *usageset.State
	worktree                *worktreeset.State
	browser                 *browserset.State
	subagents               *subagentset.State
	sideChat                *collabset.SideChatState
	pluginsView             *pluginsview.State
	streaming               *streamview.State
	motion                  *motionview.State
	reading                 *readingview.State
	alwaysAllow             *alwaysAllowDialog
}

// AfterClosed 等设置弹窗的退场动画播完、完全移出画面后执行 fn 一次；弹窗本来就不在画面上时立即执行。
// 退场途中又打开设置则放弃这次 fn。
func (h *Host) AfterClosed(fn func()) {
	if h.overlayMounted == nil || !h.overlayMounted() {
		fn()
		return
	}
	h.afterClosed = fn
}

func (h *Host) orEmpty() *Host {
	if h == nil {
		return &Host{}
	}
	return h
}

func (h *Host) defaultModelsState() *defaultmodels.State {
	if h == nil {
		return defaultmodels.NewState()
	}
	if h.defaultModels == nil {
		h.defaultModels = defaultmodels.NewState()
	}
	return h.defaultModels
}

func (h *Host) personalizationState() *persview.State {
	if h == nil {
		return persview.NewState()
	}
	if h.personalization == nil {
		h.personalization = persview.NewState()
	}
	return h.personalization
}

func (h *Host) commandsState() *commandsview.State {
	if h == nil {
		return commandsview.NewState()
	}
	if h.commands == nil {
		h.commands = commandsview.NewState()
	}
	return h.commands
}

func (h *Host) webSearchState() *searchset.WebSearchState {
	if h == nil {
		return searchset.NewWebSearchState()
	}
	if h.webSearch == nil {
		h.webSearch = searchset.NewWebSearchState()
	}
	return h.webSearch
}

func (h *Host) memoryState() *memset.State {
	if h == nil {
		return memset.NewState()
	}
	if h.memory == nil {
		h.memory = memset.NewState()
	}
	return h.memory
}

func (h *Host) usageState() *usageset.State {
	if h == nil {
		return usageset.NewState()
	}
	if h.usage == nil {
		h.usage = usageset.NewState()
	}
	return h.usage
}

func (h *Host) worktreeState() *worktreeset.State {
	if h == nil {
		return worktreeset.NewState()
	}
	if h.worktree == nil {
		h.worktree = worktreeset.NewState()
	}
	return h.worktree
}

func (h *Host) browserState() *browserset.State {
	if h == nil {
		return browserset.NewState()
	}
	if h.browser == nil {
		h.browser = browserset.NewState()
	}
	return h.browser
}

func (h *Host) subagentsState() *subagentset.State {
	if h == nil {
		return subagentset.NewState()
	}
	if h.subagents == nil {
		h.subagents = subagentset.NewState()
	}
	return h.subagents
}

func (h *Host) pluginsState() *pluginsview.State {
	if h == nil {
		return pluginsview.NewState()
	}
	if h.pluginsView == nil {
		h.pluginsView = pluginsview.NewState()
	}
	return h.pluginsView
}

func (h *Host) streamingState() *streamview.State {
	if h == nil {
		return streamview.NewState()
	}
	if h.streaming == nil {
		h.streaming = streamview.NewState()
	}
	return h.streaming
}

func (h *Host) motionState() *motionview.State {
	if h == nil {
		return motionview.NewState()
	}
	if h.motion == nil {
		h.motion = motionview.NewState()
	}
	return h.motion
}

func (h *Host) readingState() *readingview.State {
	if h == nil {
		return readingview.NewState()
	}
	if h.reading == nil {
		h.reading = readingview.NewState()
	}
	return h.reading
}

type view struct {
	app  *state.App
	host *Host
}

func newView(a *state.App, h *Host) *view {
	return &view{app: a, host: h.orEmpty()}
}

func (a *view) uiState() *DialogUIState {
	return a.host.UIState()
}

func (a *view) scriptsState() *scriptssettings.ScriptsSettingsState {
	return a.host.ScriptsState()
}

func (a *view) storageState() *storage.StorageUIState {
	return a.host.storageHost().State()
}

// BuildSettingsOverlay 渲染主设置模态浮层壳与当前分组页。
func BuildSettingsOverlay(a *state.App, h *Host) {
	newView(a, h).buildSettingsOverlay()
}

// HasSettingsChildOverlay 响应式报告设置弹窗上方是否存在未关闭的子浮层或弹窗（含混排设置页非模态 Popover），
// 供 Escape、外侧点击与主窗导航守卫共享。
func HasSettingsChildOverlay(a *state.App, h *Host) bool {
	return newView(a, h).hasSettingsChildOverlayMode(false)
}

// HasSettingsModalOverlay 响应式报告设置弹窗上方是否存在阻塞键盘焦点的二级模态层；
// 扩展插件槽位优先查询 PluginSlotsHost.HasModalOverlay（未注入时回退 HasChildOverlay），
// 避免混排设置页中的非模态 TSX Popover 误遮挡同页 HTML 设置 WebView。
func HasSettingsModalOverlay(a *state.App, h *Host) bool {
	return newView(a, h).hasSettingsChildOverlayMode(true)
}

// OpenCommandsSettings 打开设置弹窗并定位到自定义斜杠命令管理页。
func OpenCommandsSettings(a *state.App, h *Host) {
	newView(a, h).openCommandsSettings()
}

// OpenPluginSettings 打开设置弹窗定位到「插件」页，并直接进入指定插件的二级配置详情页。
func OpenPluginSettings(a *state.App, h *Host, pluginID string) {
	newView(a, h).openPluginSettings(pluginID)
}

// BuildSettingsChildOverlays 按既定挂载顺序统一渲染全部设置子浮层（模型、命令、个性化、脚本与扩展子页）。
func BuildSettingsChildOverlays(a *state.App, h *Host) {
	if h != nil && h.Models != nil {
		models.BuildSettingsModelsOverlays(a, h.Models)
	}
	v := newView(a, h)
	v.buildCommandsSettingsOverlays()
	v.buildPersonalizationSettingsOverlays()
	v.buildScriptsSettingsOverlays()
	v.buildExtSettingsOverlays()
}

// BuildCommandsSettingsOverlays 渲染设置命令页的表单与删除确认子浮层。
func BuildCommandsSettingsOverlays(a *state.App, h *Host) {
	newView(a, h).buildCommandsSettingsOverlays()
}

// HasSettingsCommandsOverlay 报告设置命令页当前是否打开了子浮层。
func HasSettingsCommandsOverlay(a *state.App, h *Host) bool {
	v := newView(a, h)
	return a.Settings.IsOpen() && a.Settings.Section() == statenav.SecCommands && v.commandsState().HasChildOverlay()
}

// BuildPersonalizationSettingsOverlays 渲染设置个性化页的语气下拉、预设编辑与确认子浮层。
func BuildPersonalizationSettingsOverlays(a *state.App, h *Host) {
	newView(a, h).buildPersonalizationSettingsOverlays()
}

// OpenScriptsSettings 打开设置弹窗并定位到「项目脚本」页（可选指定初始项目作用域）。
func OpenScriptsSettings(a *state.App, h *Host, projectID string) {
	newView(a, h).openScriptsSettings(projectID)
}

// OpenPersonalizationSettings 打开设置弹窗并定位到「个性化」页，编辑对所有项目生效的个人规范。
func OpenPersonalizationSettings(a *state.App, h *Host) {
	a.OpenSettings("")
	SwitchSettingsSection(a, h, statenav.SecPersonalization)
}

// SaveGlobalInstructions 供设置页以外的入口保存对所有项目和对话生效的个人规范，与设置页走同一条写入路径。
func SaveGlobalInstructions(a *state.App, h *Host, text string) {
	newView(a, h).saveGlobalInstructions(text)
}

// OpenMemorySettings 打开设置弹窗定位到「记忆」页，并短暂高亮「自动记忆」一行。
func OpenMemorySettings(a *state.App, h *Host) {
	a.OpenSettings("")
	SwitchSettingsSection(a, h, statenav.SecMemory)
	h.memoryState().HighlightAutoMemory()
}

// OpenScriptEditor 打开设置弹窗定位到「项目脚本」页，并直接唤起目标脚本编辑弹窗。
func OpenScriptEditor(a *state.App, h *Host, projectID, scriptID string) {
	newView(a, h).openScriptEditor(projectID, scriptID)
}

// BuildScriptsSettingsOverlays 渲染项目脚本设置页的作用域菜单、480px 编辑弹窗与确认弹窗。
func BuildScriptsSettingsOverlays(a *state.App, h *Host) {
	newView(a, h).buildScriptsSettingsOverlays()
}

// BuildSetupStatusBar 渲染工作树初始化同步屏障期间位于输入框上方的等待状态条。
func BuildSetupStatusBar(a *state.App) {
	newView(a, nil).buildSetupStatusBar()
}

// BuildSettingsExtOverlays 渲染常规页授权管理，以及钩子、网页搜索、索引库、默认模型与记忆设置页的子浮层。
func BuildSettingsExtOverlays(a *state.App, h *Host) {
	newView(a, h).buildExtSettingsOverlays()
}

// RefreshSettingsPersonalization 失效个性化设置页的预设缓存，若页面已挂载则立即重读磁盘。
func RefreshSettingsPersonalization(a *state.App, h *Host) {
	v := newView(a, h)
	st := v.personalizationState()
	store := v.ensurePromptPresetStore()
	var load func() prompt.PresetsView
	if store != nil {
		load = store.View
	}
	st.ReloadPresets(load)
}

// RefreshSettingsCommands 刷新设置命令页当前选定项目与全局目录的命令列表。
func RefreshSettingsCommands(a *state.App, h *Host, force bool) {
	newView(a, h).refreshSettingsCommands(force)
}

// OpenProviderSettings 从空模型目录进入供应商编辑，复用设置页的离页清理和滚动复位。
func OpenProviderSettings(a *state.App, h *Host) {
	a.Settings.SetOpen(true)
	h.providersHost().ModelsState().OpenAddModal()
	SwitchSettingsSection(a, h, statenav.SecModels)
}

// SwitchSettingsSection 切换设置弹窗的当前分组并清理上一分组的临时子浮层。
func SwitchSettingsSection(a *state.App, h *Host, id statenav.SettingsSectionID) {
	newView(a, h).switchSettingsSection(id)
}

// CommandsState 返回绑定在 Host 上的设置命令页状态实例。
func CommandsState(a *state.App, h *Host) *commandsview.State {
	return newView(a, h).commandsState()
}

// PersonalizationState 返回绑定在 Host 上的设置个性化页状态实例。
func PersonalizationState(a *state.App, h *Host) *persview.State {
	return newView(a, h).personalizationState()
}

// CommandsSettingsProjects 返回设置命令页可用的项目目录选项。
func CommandsSettingsProjects(a *state.App) []commandsview.ProjectChoice {
	return newView(a, nil).commandsSettingsProjects()
}

// CommandsSettingsActiveCWD 返回设置命令页当前选中的有效项目绝对路径。
func CommandsSettingsActiveCWD(a *state.App, h *Host) string {
	return newView(a, h).commandsSettingsActiveCWD()
}

// RemoveCommandFromSettings 从设置命令页移出并删除指定磁盘命令。
func RemoveCommandFromSettings(a *state.App, h *Host, cmd commands.DiskCommand, cwd string, m locales.Messages) {
	newView(a, h).removeCommandFromSettings(cmd, cwd, m.Locale())
}

func settingsSectionName(locale string, id statenav.SettingsSectionID) string {
	m := locales.In(locale)
	for _, group := range SettingsNavGroups {
		for _, item := range group.Items {
			if item.ID == id {
				return item.Label(m)
			}
		}
	}
	return ""
}

func (a *view) settingsSectionTitle(locale string, id statenav.SettingsSectionID) string {
	if name := settingsSectionName(locale, id); name != "" {
		return name
	}
	if pluginID, ok := strings.CutPrefix(string(id), externalSettingsSectionPrefix); ok && pluginID != "" {
		if entry, found := a.findExternalSettingsNavEntry(locale, pluginID); found && entry.Title != "" {
			return entry.Title
		}
		return pluginID
	}
	return ""
}

type settingsNavMetrics struct {
	compact bool
	tight   bool
}

func computeSettingsNavMetrics(winW float32) settingsNavMetrics {
	return settingsNavMetrics{
		compact: winW > 0 && winW < kit.CompactWindowWidth,
		tight:   winW > 0 && winW < 960,
	}
}

func settingsDialogBounds(winW, winH float32) (w, h float32) {
	margin := float32(64)
	switch {
	case winW < 520:
		margin = 16
	case winW < 960:
		margin = 24
	}
	w = min(winW-margin, float32(1280))
	if minW := min(winW, float32(360)); w < minW {
		w = minW
	}
	h = min(winH*0.85, float32(872))
	if h < 400 {
		h = max(winH-32, min(winH, float32(320)))
	}
	return w, h
}

type archivedProjectGroup struct {
	key, label string
	sessions   []session.Summary
}

type archivedViewData struct {
	query         string
	allCount      int
	archived      []session.Summary
	groups        []archivedProjectGroup
	forceExpanded bool
}

func (a *view) resolveArchivedData(rawQuery string) archivedViewData {
	st := a.storageState()
	if st.ArchivedProjectFilter != "" && st.ArchivedProjectFilter != archivedLooseGroupKey {
		if pr, _ := a.app.FindProject(st.ArchivedProjectFilter); pr == nil {
			st.ArchivedProjectFilter = ""
		}
	}
	q := strings.ToLower(strings.TrimSpace(rawQuery))
	allCount, archived := a.archivedSessionsCached(q, st.ArchivedProjectFilter)
	return archivedViewData{
		query: q, allCount: allCount, archived: archived,
		groups:        a.buildArchivedGroups(archived),
		forceExpanded: q != "" || st.ArchivedProjectFilter != "" || st.ArchivedSelectMode,
	}
}

func (a *view) archivedSelectedIDs(archived []session.Summary) []string {
	st := a.storageState()
	selectedIDs := make([]string, 0)
	for _, sess := range archived {
		if st.ArchivedSelected[sess.ID] {
			selectedIDs = append(selectedIDs, sess.ID)
		}
	}
	return selectedIDs
}

func (a *view) anyArchivedGroupCollapsed(groups []archivedProjectGroup) bool {
	st := a.storageState()
	for _, g := range groups {
		if !st.ArchivedExpandedGroups[g.key] {
			return true
		}
	}
	return false
}

func (a *view) toggleArchivedSelected(sessionID string) {
	st := a.storageState()
	st.EnsureArchivedMaps()
	if st.ArchivedSelected[sessionID] {
		delete(st.ArchivedSelected, sessionID)
	} else {
		st.ArchivedSelected[sessionID] = true
	}
	st.BumpArchivedRev()
}

type archivedPalette struct {
	r        ui.Reader[theme.Palette]
	inkFaint func() s.Color
	accent   func() s.Color
	lineSoft func() s.Color
	card     s.Attr
}

func newArchivedPalette() archivedPalette {
	r := theme.Reader()
	return archivedPalette{
		r:        r,
		inkFaint: theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint }),
		accent:   theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Accent }),
		lineSoft: theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.LineSoft }),
		card: theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			return s.Of(s.Radius(cur.RCard), s.Background(cur.SettingsCard), s.BorderColor(cur.SettingsCardBorder))
		}),
	}
}

func archivedReactiveBtn(key string, labelFn func() string, onClick func()) {
	action.Button(action.ButtonSpec{
		Key:     key,
		Tone:    action.ToneOutline,
		Size:    action.SizeMD,
		Label:   labelFn,
		OnClick: onClick,
	})
}

func isPluginSettingsSection(sec statenav.SettingsSectionID) bool {
	if strings.HasPrefix(string(sec), externalSettingsSectionPrefix) {
		return true
	}
	switch sec {
	case statenav.SecAgents, statenav.SecPlugins, statenav.SecWorktree, statenav.SecBrowser, statenav.SecUsage:
		return true
	}
	return false
}

func (a *view) hasActivePluginDetail() bool {
	return a.activePluginDetailName("") != ""
}

func (a *view) activePluginDetailName(locale string) string {
	if a.app.Settings.Section() != statenav.SecPlugins {
		return ""
	}
	if selectedID := a.pluginsState().SelectedID(); selectedID != "" {
		for _, item := range a.pluginCatalog(locale) {
			if item.ID == selectedID && item.HasSettings {
				return item.Name
			}
		}
	}
	return ""
}
