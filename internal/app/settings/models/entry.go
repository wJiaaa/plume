// entry.go 定义 models 原子业务包的控制器视图壳与对外公开入口。
package models

import (
	"github.com/egoist/mygo/ui"
	"plume/internal/app/state"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

type view struct {
	*state.App
}

func BuildModelsPage(a *state.App, c *ui.Context, p theme.Palette, m locales.Messages) {
	(&view{App: a}).buildModelsPage(c, p, m)
}

func BuildSettingsModelsOverlays(a *state.App, c *ui.Context, p theme.Palette) {
	(&view{App: a}).buildSettingsModelsOverlays(c, p)
}
