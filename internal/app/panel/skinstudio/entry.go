// entry.go 定义 skinstudio 原子业务包的控制器视图壳、最小 Host 契约与对外公开入口。
package skinstudio

import (
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/core/skinstudio"
	"plume/internal/ui/tokens/theme"
)

// Host 定义换肤工坊所需的最小跨大域回调契约。
type Host struct {
	HasModalBackdropOpen func() bool
	NotifyPopoutWindows  func()
	ResolvedDarkTarget   func() bool
	SetThemeSource       func(source mygo.ThemeSource)

	backdrop         *backdropRuntime
	quickCardHovered bool
	dialogTrack      theme.DialogMotionTrack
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

// ActiveSkinOverride 返回当前激活工坊皮肤映射后的主题覆写配置（未启用皮肤时返回 nil）。
func ActiveSkinOverride(a *state.App) *theme.SkinOverride {
	return (&view{App: a}).activeSkinOverride()
}

// ActiveStudioSkin 返回当前激活的工坊皮肤及其启用标志。
func ActiveStudioSkin(a *state.App) (skinstudio.StudioSkin, bool) {
	return (&view{App: a}).activeStudioSkin()
}

// ApplySkinStudioID 切换激活指定 ID 的皮肤（传 nil 撤下皮肤），并同步原生外观与背景缓存。
func ApplySkinStudioID(a *state.App, h *Host, id *string) bool {
	return (&view{App: a, host: h.orEmpty()}).applySkinStudioID(id)
}

// BuildSkinStudioDialogs 渲染换肤工坊的「保存当前外观」「导入作品」与「删除确认」子模态窗。
func BuildSkinStudioDialogs(a *state.App, h *Host, p theme.Palette) {
	(&view{App: a, host: h.orEmpty()}).buildSkinStudioDialogs(p)
}

// BuildSkinStudioOverlay 渲染居中的「换肤工坊」模态弹窗（含原地微缩放淡入淡出与暗幕遮罩）。
func BuildSkinStudioOverlay(a *state.App, h *Host, p theme.Palette) {
	(&view{App: a, host: h.orEmpty()}).buildSkinStudioOverlay(p)
}

// BuildSkinStudioQuickPopover 渲染左侧栏「换肤工坊」按钮悬停时弹出的快捷切换浮层。
func BuildSkinStudioQuickPopover(a *state.App, h *Host, p theme.Palette) {
	(&view{App: a, host: h.orEmpty()}).buildSkinStudioQuickPopover(p)
}

// BindQuickPopoverTrigger 为左侧栏换肤工坊按钮绑定锚点元素与悬停/按压态事件，驱动快捷切换浮层。
func BindQuickPopoverTrigger(a *state.App, btn ui.Element) {
	(&view{App: a}).bindQuickPopoverTrigger(btn)
}

// ChooseSkinStudioSystemTheme 撤下工坊皮肤并切换到指定系统外观（跟随系统/浅色/深色）。
func ChooseSkinStudioSystemTheme(a *state.App, h *Host, source mygo.ThemeSource) {
	(&view{App: a, host: h.orEmpty()}).chooseSkinStudioSystemTheme(source)
}

// EffectiveDarkTarget 返回当前实际生效的深色目标（优先遵循激活的工坊皮肤基底色）。
func EffectiveDarkTarget(a *state.App, h *Host) bool {
	return (&view{App: a, host: h.orEmpty()}).effectiveDarkTarget()
}

// HasSkinStudioDialog 报告换肤工坊主弹窗或任意子弹窗是否处于打开状态。
func HasSkinStudioDialog(a *state.App) bool {
	return (&view{App: a}).hasSkinStudioDialog()
}

// InitSkinStudio 初始化换肤工坊存储并注册磁盘变更回流监听。
func InitSkinStudio(a *state.App, h *Host) {
	(&view{App: a, host: h.orEmpty()}).initSkinStudio()
}

// OpenSkinStudio 打开「换肤工坊」模态弹窗并收起冲突的瞬态浮层与设置弹窗。
func OpenSkinStudio(a *state.App, h *Host) {
	(&view{App: a, host: h.orEmpty()}).openSkinStudio()
}

// ThemeTarget 计算当前生效的 MyGo 1.0 主题目标（供 theme.NewResolver 驱动 Oklab 平滑渐变）。
func ThemeTarget(a *state.App, h *Host) theme.Target {
	return themeTarget(a, h, true)
}

func themeTarget(a *state.App, h *Host, watchPrefs bool) theme.Target {
	v := &view{App: a, host: h.orEmpty()}
	dark := v.resolvedDarkTarget()
	uiFont := ""
	if raw := a.Prefs.UiFontStackFor(v.effectiveDarkTarget()); raw != "" {
		uiFont = state.WithHanFallback(raw)
	}
	reduced := a.ReduceMotion()
	if watchPrefs {
		reduced = a.WatchReduceMotion()
	}
	return theme.Target{
		Dark:     dark,
		Accent:   a.Prefs.ResolvedAccentColorFor(dark),
		Contrast: a.Prefs.ContrastValueFor(dark),
		Base:     a.Prefs.CustomBaseColors(),
		Skin:     v.activeSkinOverride(),
		Reduced:  reduced,
		UIFont:   uiFont,
	}
}

// NewThemeResolver 创建订阅 DomainTheme 信号的窗口级响应式主题解析器。
func NewThemeResolver(a *state.App, h *Host) *theme.Resolver {
	return theme.NewResolver(func() theme.Target {
		_ = a.Signals.Watch(kit.DomainTheme)
		return ThemeTarget(a, h)
	})
}

// ResolvedThemePalette 计算当前稳态主题调色板快照（适用于无过渡场景与静态渲染）。
func ResolvedThemePalette(a *state.App, h *Host) theme.Palette {
	t := themeTarget(a, h, false)
	var p theme.Palette
	if t.Skin != nil {
		skin := *t.Skin
		if skin.Accent.A == 0 {
			skin.Accent = t.Accent
		}
		p = theme.ApplySkin(theme.Compute(skin.Dark, skin.Accent, t.Contrast), skin)
	} else {
		p = theme.ComputeWithColors(t.Dark, t.Accent, t.Contrast, t.Base)
	}
	p.Reduced = t.Reduced
	return p
}

// BuildBackdropLayer 按作用域（"outer" | "new_chat" | "in_chat"）渲染首页背景图与无偏色磨砂层。
func BuildBackdropLayer(a *state.App, h *Host, p theme.Palette, scope string) {
	(&view{App: a, host: h.orEmpty()}).buildBackdropLayer(p, scope)
}

// SyncNativeAppearance 将当前激活皮肤（或无皮肤时的用户主题偏好）同步到宿主原生外观（NSAppearance）。
func SyncNativeAppearance(a *state.App) {
	(&view{App: a}).syncNativeAppearance()
}
