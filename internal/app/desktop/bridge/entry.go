// entry.go 定义 bridge 原子业务包的控制器视图壳与对外公开入口。
package bridge

import (
	"github.com/egoist/mygo/ui"
	"plume/internal/app/state"
	"plume/internal/ui/tokens/theme"
)

type view struct {
	*state.App
}

func BuildWindowsCaptionButtons(a *state.App, c *ui.Context, p theme.Palette, h float32) {
	(&view{App: a}).buildWindowsCaptionButtons(c, p, h)
}

func BuildWindowsCaptionButtonsFor(a *state.App, c *ui.Context, p theme.Palette, h float32, keyPrefix string, dimmed bool, onMin, onMax, onClose func()) {
	(&view{App: a}).buildWindowsCaptionButtonsFor(c, p, h, keyPrefix, dimmed, onMin, onMax, onClose)
}

func ChangeLocale(a *state.App, tag string) {
	(&view{App: a}).changeLocale(tag)
}

func CurrentChosenLocale(a *state.App) string {
	return (&view{App: a}).currentChosenLocale()
}

func DispatchFileDrop(a *state.App, paths []string, x, y float32) {
	(&view{App: a}).dispatchFileDrop(paths, x, y)
}

// ResolveFileDropPane 返回拖放坐标 (x, y) 命中的可见聊天窗格；未命中时回落当前激活窗格。
func ResolveFileDropPane(a *state.App, x, y float32) *state.ChatPane {
	return (&view{App: a}).resolveFileDropPane(x, y)
}

func HasBlockingNavModal(a *state.App, allowSettings, allowCmdK bool) bool {
	return (&view{App: a}).hasBlockingNavModal(allowSettings, allowCmdK)
}

func HasModalBackdropOpen(a *state.App) bool {
	return (&view{App: a}).hasModalBackdropOpen()
}

func ToggleSidebarClean(a *state.App) {
	(&view{App: a}).toggleSidebarClean()
}
