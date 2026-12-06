// entry.go 定义 skinstudio 原子业务包的控制器视图壳、最小 Host 契约与对外公开入口。
package skinstudio

import (
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"plume/internal/app/state"
	"plume/internal/core/skinstudio"
	"plume/internal/ui/tokens/theme"
)

// Host 定义换肤工坊所需的最小跨大域回调契约。
type Host struct {
	HasModalBackdropOpen func() bool
	NotifyPopoutWindows  func()
	ResolvedDarkTarget   func(c *ui.Context) bool
	SetThemeSource       func(source mygo.ThemeSource)

	backdrop *backdropRuntime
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

func ActiveSkinOverride(a *state.App) *theme.SkinOverride {
	return (&view{App: a}).activeSkinOverride()
}

func ActiveStudioSkin(a *state.App) (skinstudio.StudioSkin, bool) {
	return (&view{App: a}).activeStudioSkin()
}

func ApplySkinStudioID(a *state.App, h *Host, id *string) bool {
	return (&view{App: a, host: h.orEmpty()}).applySkinStudioID(id)
}

func BuildSkinStudioDialogs(a *state.App, h *Host, c *ui.Context, p theme.Palette) {
	(&view{App: a, host: h.orEmpty()}).buildSkinStudioDialogs(c, p)
}

// BuildSkinStudioOverlay 渲染居中的「换肤工坊」模态弹窗（含原地微缩放淡入淡出与暗幕遮罩）。
func BuildSkinStudioOverlay(a *state.App, h *Host, c *ui.Context, p theme.Palette) {
	(&view{App: a, host: h.orEmpty()}).buildSkinStudioOverlay(c, p)
}

// BuildSkinStudioQuickPopover 渲染左侧栏「换肤工坊」按钮悬停时弹出的快捷切换浮层。
func BuildSkinStudioQuickPopover(a *state.App, h *Host, c *ui.Context, p theme.Palette) {
	(&view{App: a, host: h.orEmpty()}).buildSkinStudioQuickPopover(c, p)
}

func ChooseSkinStudioSystemTheme(a *state.App, h *Host, source mygo.ThemeSource) {
	(&view{App: a, host: h.orEmpty()}).chooseSkinStudioSystemTheme(source)
}

func EffectiveDarkTarget(a *state.App, h *Host, c *ui.Context) bool {
	return (&view{App: a, host: h.orEmpty()}).effectiveDarkTarget(c)
}

func HasSkinStudioDialog(a *state.App) bool {
	return (&view{App: a}).hasSkinStudioDialog()
}

func InitSkinStudio(a *state.App, h *Host) {
	(&view{App: a, host: h.orEmpty()}).initSkinStudio()
}

// OpenSkinStudio 打开「换肤工坊」模态弹窗并收起冲突的瞬态浮层与设置弹窗。
func OpenSkinStudio(a *state.App, h *Host, c *ui.Context) {
	(&view{App: a, host: h.orEmpty()}).openSkinStudio(c)
}

func ResolvedThemePalette(a *state.App, h *Host, c *ui.Context) theme.Palette {
	return (&view{App: a, host: h.orEmpty()}).resolvedThemePalette(c)
}

// BuildBackdropLayer 按作用域（"outer" | "new_chat" | "in_chat"）渲染首页背景图与无偏色磨砂层。
func BuildBackdropLayer(a *state.App, h *Host, c *ui.Context, p theme.Palette, scope string) {
	(&view{App: a, host: h.orEmpty()}).buildBackdropLayer(c, p, scope)
}

// SyncNativeAppearance 将当前激活皮肤（或无皮肤时的用户主题偏好）同步到宿主原生外观（NSAppearance）。
func SyncNativeAppearance(a *state.App) {
	(&view{App: a}).syncNativeAppearance()
}
