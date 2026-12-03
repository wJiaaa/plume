// entry.go 定义 dialog 原子业务包的控制器视图壳与对外公开入口。
package dialog

import (
	"github.com/egoist/mygo/ui"
	"plume/internal/app/state"
	"plume/internal/ui/tokens/theme"
)

type view struct {
	*state.App
}

func BuildSettingsOverlay(a *state.App, c *ui.Context, p theme.Palette) {
	(&view{App: a}).buildSettingsOverlay(c, p)
}

func HasSettingsChildOverlay(a *state.App) bool {
	return (&view{App: a}).hasSettingsChildOverlay()
}
