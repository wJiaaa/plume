// entry.go 定义 running 原子业务包的控制器视图壳与对外公开入口。
package running

import (
	"github.com/egoist/mygo/ui"
	"plume/internal/app/state"
	"plume/internal/ui/tokens/theme"
)

type view struct {
	*state.App
}

func BuildRunningIndicator(a *state.App, c *ui.Context, sv *state.SessionView, turnMsgs []*state.ChatMessage, m *state.ChatMessage, p theme.Palette) {
	(&view{App: a}).buildRunningIndicator(c, sv, turnMsgs, m, p)
}

func BuildThinkingMenu(a *state.App, c *ui.Context, p theme.Palette) {
	(&view{App: a}).buildThinkingMenu(c, p)
}

func BuildThinkingTrigger(a *state.App, c *ui.Context, p theme.Palette, iconOnly bool) {
	(&view{App: a}).buildThinkingTrigger(c, p, iconOnly)
}

func BuildWelcome(a *state.App, c *ui.Context, p theme.Palette) {
	(&view{App: a}).buildWelcome(c, p)
}

func BuildWelcomePeek(a *state.App, c *ui.Context, p theme.Palette) {
	(&view{App: a}).buildWelcomePeek(c, p)
}
