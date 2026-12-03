// entry.go 定义 overlays 原子业务包的控制器视图壳与对外公开入口。
package overlays

import (
	"github.com/egoist/mygo/ui"
	"plume/internal/app/state"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

type view struct {
	*state.App
}

func BuildGlobalOverlays(a *state.App, c *ui.Context, p theme.Palette, drawerTop float32) {
	(&view{App: a}).buildGlobalOverlays(c, p, drawerTop)
}

func BuildToastViewportAt(a *state.App, c *ui.Context, p theme.Palette, topPad float32) {
	(&view{App: a}).buildToastViewportAt(c, p, topPad)
}

func CmdKEntries(a *state.App, m locales.Messages, query string) []CmdKEntry {
	return (&view{App: a}).cmdKEntries(m, query)
}

func NotificationEntries(a *state.App, m locales.Messages, p theme.Palette) []NotificationEntry {
	return (&view{App: a}).notificationEntries(m, p)
}

func OpenSingleMarkdownImageLightbox(a *state.App, root, path, title string) {
	(&view{App: a}).openSingleMarkdownImageLightbox(root, path, title)
}

func ToggleCmdK(a *state.App, c *ui.Context) {
	(&view{App: a}).toggleCmdK(c)
}

func UnreadNotificationCount(a *state.App) int {
	return (&view{App: a}).unreadNotificationCount()
}
