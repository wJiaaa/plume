// settings_reactive.go 定义设置弹窗跨界共享状态 SettingsUIState、外观与窗口减动效绑定（P24 唯一 SetMotion 写口）及同步偏好落盘入口。
package state

import (
	"encoding/json"
	"strings"

	"github.com/egoist/mygo/ui"

	statenav "plume/internal/app/state/interaction/navigation"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/prefs"
	"plume/internal/core/appearance"
	storageprefs "plume/internal/infra/storage/prefs"
	"plume/internal/ui/tokens/theme"
)

// SettingsUIState 封装设置浮层跨业务域共享的开关、激活分组、开机自启态与实时预览草稿状态。
type SettingsUIState struct {
	open              bool
	section           statenav.SettingsSectionID
	openAtLogin       bool
	openAtLoginLoaded bool

	openSig               *ui.Signal[bool]
	sectionSig            *ui.Signal[statenav.SettingsSectionID]
	pluginDetailRev       *ui.Signal[uint64]
	openAtLoginSig        *ui.Signal[bool]
	motionDraft           prefs.MotionDraftSnap
	motionDraftSig        *ui.Signal[prefs.MotionDraftSnap]
	markdownStyleDraft    prefs.MarkdownStyleDraftSnap
	markdownStyleDraftSig *ui.Signal[prefs.MarkdownStyleDraftSnap]
	alwaysAllowRev        *ui.Signal[uint64]
	sideChatModel         string
	sideChatModelSig      *ui.Signal[string]
	memoryModel           string
	memoryModelSig        *ui.Signal[string]
	memoryAutoEnabled     bool
	memoryAutoEnabledSig  *ui.Signal[bool]
}

// IsOpen 返回设置浮层当前打开态（非追踪只读）。
func (s *SettingsUIState) IsOpen() bool {
	return s != nil && s.open
}

// WatchOpen 响应式订阅设置浮层打开态。
func (s *SettingsUIState) WatchOpen() bool {
	if s == nil {
		return false
	}
	return kit.WatchLazySignal(&s.openSig, s.open)
}

// SetOpen 在主线程更新设置浮层打开态并同步原生信号。
func (s *SettingsUIState) SetOpen(open bool) {
	if s != nil {
		kit.SetLazySignal(&s.open, &s.openSig, open)
	}
}

// Section 返回设置弹窗当前激活分组（非追踪只读）。
func (s *SettingsUIState) Section() statenav.SettingsSectionID {
	if s == nil {
		return ""
	}
	return s.section
}

// WatchSection 响应式订阅设置弹窗当前激活分组。
func (s *SettingsUIState) WatchSection() statenav.SettingsSectionID {
	if s == nil {
		return ""
	}
	return kit.WatchLazySignal(&s.sectionSig, s.section)
}

// SetSection 在主线程更新设置弹窗当前激活分组并同步原生信号。
func (s *SettingsUIState) SetSection(sec statenav.SettingsSectionID) {
	if s != nil {
		kit.SetLazySignal(&s.section, &s.sectionSig, sec)
	}
}

// WatchPluginDetailRev 响应式订阅插件设置二级详情面包屑修订号。
func (s *SettingsUIState) WatchPluginDetailRev() uint64 {
	if s == nil {
		return 0
	}
	return kit.EnsureRevSignal(&s.pluginDetailRev).Get()
}

// BumpPluginDetailRev 在主线程递增插件设置二级详情面包屑修订号。
func (s *SettingsUIState) BumpPluginDetailRev() {
	if s != nil {
		kit.BumpRevSignal(&s.pluginDetailRev)
	}
}

// OpenAtLogin 返回开机自启开关缓存的运行时状态（非追踪只读）。
func (s *SettingsUIState) OpenAtLogin() bool {
	return s != nil && s.openAtLogin
}

// OpenAtLoginLoaded 报告本轮会话是否已完成过系统开机自启状态探测。
func (s *SettingsUIState) OpenAtLoginLoaded() bool {
	return s != nil && s.openAtLoginLoaded
}

// SetOpenAtLoginLoaded 更新开机自启状态已探测标记（供重新打开设置页时失效缓存）。
func (s *SettingsUIState) SetOpenAtLoginLoaded(loaded bool) {
	if s != nil {
		s.openAtLoginLoaded = loaded
	}
}

// CacheOpenAtLoginQuiet 仅在构建期惰性探测时静默缓存开机自启状态并置位已加载标记，不触发信号写入以避免 OwnedWrites；
// 调用方须随后经 c.Post 调用 SetOpenAtLogin 对齐响应式信号。
func (s *SettingsUIState) CacheOpenAtLoginQuiet(on bool) {
	if s == nil {
		return
	}
	s.openAtLogin = on
	s.openAtLoginLoaded = true
}

// WatchOpenAtLogin 响应式订阅开机自启开关的原生运行时状态。
func (s *SettingsUIState) WatchOpenAtLogin() bool {
	if s == nil {
		return false
	}
	return kit.WatchLazySignal(&s.openAtLoginSig, s.openAtLogin)
}

// SetOpenAtLogin 在主线程更新开机自启运行时状态并同步原生信号（即使缓存值已由 CacheOpenAtLoginQuiet 预写入，只要信号未对齐仍强制同步）。
func (s *SettingsUIState) SetOpenAtLogin(on bool) {
	if s == nil {
		return
	}
	s.openAtLogin = on
	if s.openAtLoginSig != nil && s.openAtLoginSig.Peek() != on {
		s.openAtLoginSig.Set(on)
	}
}

// WatchMotionDraft 响应式订阅交互动效滑块拖动期间的实时草稿。
func (s *SettingsUIState) WatchMotionDraft() prefs.MotionDraftSnap {
	if s == nil {
		return prefs.MotionDraftSnap{}
	}
	return kit.WatchLazySignal(&s.motionDraftSig, s.motionDraft)
}

// SetMotionDraft 在主线程更新交互动效实时草稿并同步原生信号。
func (s *SettingsUIState) SetMotionDraft(draft prefs.MotionDraftSnap) {
	if s != nil {
		kit.SetLazySignal(&s.motionDraft, &s.motionDraftSig, draft)
	}
}

// WatchMarkdownStyleDraft 响应式订阅阅读排版滑块拖动期间的实时草稿。
func (s *SettingsUIState) WatchMarkdownStyleDraft() prefs.MarkdownStyleDraftSnap {
	if s == nil {
		return prefs.MarkdownStyleDraftSnap{}
	}
	return kit.WatchLazySignal(&s.markdownStyleDraftSig, s.markdownStyleDraft)
}

// SetMarkdownStyleDraft 在主线程更新阅读排版实时草稿并同步原生信号。
func (s *SettingsUIState) SetMarkdownStyleDraft(draft prefs.MarkdownStyleDraftSnap) {
	if s != nil {
		kit.SetLazySignal(&s.markdownStyleDraft, &s.markdownStyleDraftSig, draft)
	}
}

// WatchAlwaysAllowRev 响应式订阅始终允许授权列表变更修订号。
func (s *SettingsUIState) WatchAlwaysAllowRev() uint64 {
	if s == nil {
		return 0
	}
	return kit.EnsureRevSignal(&s.alwaysAllowRev).Get()
}

// BumpAlwaysAllowRev 在主线程递增始终允许授权列表变更修订号。
func (s *SettingsUIState) BumpAlwaysAllowRev() {
	if s != nil {
		kit.BumpRevSignal(&s.alwaysAllowRev)
	}
}

// WatchSideChatModel 响应式订阅侧边聊天默认模型设置。
func (s *SettingsUIState) WatchSideChatModel() string {
	if s == nil {
		return ""
	}
	return kit.WatchLazySignal(&s.sideChatModelSig, s.sideChatModel)
}

// SetSideChatModel 在主线程差量更新侧边聊天默认模型原生信号。
func (s *SettingsUIState) SetSideChatModel(modelID string) {
	if s == nil {
		return
	}
	kit.SetLazySignal(&s.sideChatModel, &s.sideChatModelSig, strings.TrimSpace(modelID))
}

// WatchMemoryModel 响应式订阅长期记忆整理默认模型设置。
func (s *SettingsUIState) WatchMemoryModel() string {
	if s == nil {
		return ""
	}
	return kit.WatchLazySignal(&s.memoryModelSig, s.memoryModel)
}

// WatchMemoryAutoEnabled 响应式订阅长期记忆自动整理开关态。
func (s *SettingsUIState) WatchMemoryAutoEnabled() bool {
	if s == nil {
		return false
	}
	return kit.WatchLazySignal(&s.memoryAutoEnabledSig, s.memoryAutoEnabled)
}

// SetMemorySettings 在主线程差量更新长期记忆整理模型与自动整理开关原生信号。
func (s *SettingsUIState) SetMemorySettings(modelID string, autoEnabled bool) {
	if s == nil {
		return
	}
	kit.SetLazySignal(&s.memoryModel, &s.memoryModelSig, strings.TrimSpace(modelID))
	kit.SetLazySignal(&s.memoryAutoEnabled, &s.memoryAutoEnabledSig, autoEnabled)
}

// SavePreferencesSync 在主线程上同步只读配置快照并将当前偏好原子直写磁盘。
// 用于开场首播前落盘完成标记等容忍进程强退（SIGKILL）的强一致边界，避免后台写队列尚未刷盘导致重播。
func (a *App) SavePreferencesSync() error {
	a.SyncRuntimeConfig()
	body, err := json.MarshalIndent(a.Prefs.Snapshot(), "", "  ")
	if err != nil {
		a.SetErrorText(err.Error())
		return err
	}
	if strings.TrimSpace(a.DataDir) == "" {
		return nil
	}
	if err := storageprefs.WriteRaw(a.DataDir, body); err != nil {
		a.SetErrorText(err.Error())
		return err
	}
	return nil
}

// MotionSettingFor 将三态「减少动态效果」偏好（"system"/"on"/"off"）映射为 MyGo 原生窗口动效策略。
func MotionSettingFor(mode string) ui.MotionSetting {
	switch mode {
	case "on":
		return ui.MotionReduced
	case "off":
		return ui.MotionFull
	default:
		return ui.MotionSystem
	}
}

// BindWindowMotion 将应用三态 ReduceMotion 偏好唯一接入当前窗口的 c.SetMotion，
// 使 c.Preferences().ReduceMotion 成为窗口动画、滚动物理与原生过渡的唯一减动效事实源。
func (a *App) BindWindowMotion(c *ui.Context) {
	if a == nil || c == nil {
		return
	}
	ui.Watch(func() ui.MotionSetting {
		return MotionSettingFor(a.Prefs.ReduceMotionMode())
	}, func(setting, _ ui.MotionSetting) {
		c.SetMotion(setting)
	})
}

// BindWindowAppearance 为主窗口一次性挂载色板、字体、交互动效、阅读排版与指针光标 ThemeKey（响应拖动草稿实时预览）。
func (a *App) BindWindowAppearance(palette ui.Reader[theme.Palette]) {
	a.bindWindowAppearanceInternal(palette, true)
}

// BindPopoutWindowAppearance 为独立会话/面板副窗一次性挂载色板、字体、交互动效、阅读排版与指针光标 ThemeKey（仅响应已提交配置，拖动期零跨窗扰动）。
func (a *App) BindPopoutWindowAppearance(palette ui.Reader[theme.Palette]) {
	a.bindWindowAppearanceInternal(palette, false)
}

func (a *App) bindWindowAppearanceInternal(palette ui.Reader[theme.Palette], acceptDraft bool) {
	if a == nil {
		theme.Bind(palette)
		return
	}
	// 为减少动态效果建立独立布尔 Memo，彻底隔离主题 DarkMix 逐帧渐变信号（直接订阅 c.Preferences().ReduceMotion 唯一真源）。
	reducedMemo := ui.NewMemo(func() bool {
		return a.WatchReduceMotion()
	})
	var readDraft func() prefs.MotionDraftSnap
	var readMDDraft func() prefs.MarkdownStyleDraftSnap
	if acceptDraft {
		readDraft = a.Settings.WatchMotionDraft
		readMDDraft = a.Settings.WatchMarkdownStyleDraft
	}
	readAppearanceView := func() appearance.View {
		_ = a.Appearance.SkinRev()
		_ = a.PluginsSignals().WatchCatalog()
		return a.Appearance.View()
	}
	pointerMemo := ui.NewMemo(func() bool {
		return a.Prefs.UsePointerCursorEnabled()
	})
	theme.Bind(
		palette,
		prefs.MotionThemeDecorator(a.Prefs.MotionSnapshot, readDraft, readAppearanceView, reducedMemo.Get),
		prefs.MarkdownStyleThemeDecorator(a.Prefs.MarkdownStyleSnapshot, readMDDraft, readAppearanceView),
		theme.AttachPointerCursor(pointerMemo),
	)
}

// AppearanceState 保存跨业务域共享的不可变外观视图快照与细粒度外观修订信号（主线程独占，零互斥锁）。
type AppearanceState struct {
	view               appearance.View
	skinRev            *ui.Signal[uint64]
	backdropRev        *ui.Signal[uint64]
	contrastPreviewRev *ui.Signal[uint64]
}

// View 返回当前已提交的不可变外观视图快照（主线程只读）。
func (s *AppearanceState) View() appearance.View {
	if s == nil {
		return appearance.View{}
	}
	return s.view
}

// SetView 在主线程更新当前外观视图快照。
func (s *AppearanceState) SetView(view appearance.View) {
	if s == nil {
		return
	}
	s.view = view
}

// SkinRev 返回当前激活皮肤与静态皮肤注册表的单调修订号并建立响应式订阅。
func (s *AppearanceState) SkinRev() uint64 {
	if s == nil {
		return 0
	}
	return kit.EnsureRevSignal(&s.skinRev).Get()
}

// BumpSkin 在主线程递增皮肤修订号，唤醒订阅皮肤状态的主题解析器与设置页控件。
func (s *AppearanceState) BumpSkin() {
	if s == nil {
		return
	}
	kit.BumpRevSignal(&s.skinRev)
}

// BackdropRev 返回全局/皮肤背景图与磨砂层状态的单调修订号并建立响应式订阅。
func (s *AppearanceState) BackdropRev() uint64 {
	if s == nil {
		return 0
	}
	return kit.EnsureRevSignal(&s.backdropRev).Get()
}

// BumpBackdrop 在主线程递增背景图/磨砂修订号，唤醒背景渲染层刷新。
func (s *AppearanceState) BumpBackdrop() {
	if s == nil {
		return
	}
	kit.BumpRevSignal(&s.backdropRev)
}

// ContrastPreviewRev 返回对比度滑块实时预览的轻量修订号并建立响应式订阅。
func (s *AppearanceState) ContrastPreviewRev() uint64 {
	if s == nil {
		return 0
	}
	return kit.EnsureRevSignal(&s.contrastPreviewRev).Get()
}

// BumpContrastPreview 仅在对比度拖动预览帧递增轻量修订号，避免拖动期间触发整页外观重建。
func (s *AppearanceState) BumpContrastPreview() {
	if s == nil {
		return
	}
	kit.BumpRevSignal(&s.contrastPreviewRev)
}
