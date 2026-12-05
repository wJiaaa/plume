// entry.go 定义 skinstudio 原子业务包的控制器视图壳与对外公开入口。
package skinstudio

import (
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"plume/internal/app/state"
	"plume/internal/core/skinstudio"
	"plume/internal/ui/tokens/theme"
)

type view struct {
	*state.App
}

func ActiveSkinOverride(a *state.App) *theme.SkinOverride {
	return (&view{App: a}).activeSkinOverride()
}

func ActiveStudioSkin(a *state.App) (skinstudio.StudioSkin, bool) {
	return (&view{App: a}).activeStudioSkin()
}

func ApplySkinStudioID(a *state.App, id *string) bool {
	return (&view{App: a}).applySkinStudioID(id)
}

func BuildSkinStudioDialogs(a *state.App, c *ui.Context, p theme.Palette) {
	(&view{App: a}).buildSkinStudioDialogs(c, p)
}

func BuildSkinStudioPane(a *state.App, c *ui.Context, arg0 *state.PanelTab, p theme.Palette) {
	(&view{App: a}).buildSkinStudioPane(c, arg0, p)
}

func ChooseSkinStudioSystemTheme(a *state.App, source mygo.ThemeSource) {
	(&view{App: a}).chooseSkinStudioSystemTheme(source)
}

func EffectiveDarkTarget(a *state.App, c *ui.Context) bool {
	return (&view{App: a}).effectiveDarkTarget(c)
}

func HasSkinStudioDialog(a *state.App) bool {
	return (&view{App: a}).hasSkinStudioDialog()
}

func InitSkinStudio(a *state.App) {
	(&view{App: a}).initSkinStudio()
}

func OpenSkinStudioPanel(a *state.App, c *ui.Context) {
	(&view{App: a}).openSkinStudioPanel(c)
}

func ResolvedThemePalette(a *state.App, c *ui.Context) theme.Palette {
	return (&view{App: a}).resolvedThemePalette(c)
}

// BuildBackdropLayer 按作用域（"outer" | "new_chat" | "in_chat"）渲染首页背景图与无偏色磨砂层。
func BuildBackdropLayer(a *state.App, c *ui.Context, p theme.Palette, scope string) {
	(&view{App: a}).buildBackdropLayer(c, p, scope)
}

// SyncNativeAppearance 将当前激活皮肤（或无皮肤时的用户主题偏好）同步到宿主原生外观（NSAppearance）。
func SyncNativeAppearance(a *state.App) {
	(&view{App: a}).syncNativeAppearance()
}
