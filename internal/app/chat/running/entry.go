// entry.go 定义 running 原子业务包的控制器视图壳与对外公开入口。
package running

import (
	"github.com/egoist/mygo/ui"
	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/ui/tokens/theme"
)

type view struct {
	*state.App
}

func BuildRunningIndicator(a *state.App, c *ui.Context, sv *state.SessionView, turnMsgs []*state.ChatMessage, m *state.ChatMessage, p theme.Palette) {
	(&view{App: a}).buildRunningIndicatorFor(c, sv, a.ActivePane(), turnMsgs, m, p)
}

// BuildRunningIndicatorFor 为指定 ChatPane 与会话视图渲染运行状态指示行。
func BuildRunningIndicatorFor(a *state.App, c *ui.Context, sv *state.SessionView, cp *state.ChatPane, turnMsgs []*state.ChatMessage, m *state.ChatMessage, p theme.Palette) {
	(&view{App: a}).buildRunningIndicatorFor(c, sv, cp, turnMsgs, m, p)
}

func BuildThinkingMenu(a *state.App, c *ui.Context, p theme.Palette) {
	(&view{App: a}).buildThinkingMenu(c, p)
}

func BuildThinkingTrigger(a *state.App, c *ui.Context, p theme.Palette, iconOnly bool) {
	(&view{App: a}).buildThinkingTriggerFor(c, p, iconOnly, a.ActivePane())
}

// BuildThinkingTriggerFor 为指定 ChatPane 渲染推理强度触发按钮。
func BuildThinkingTriggerFor(a *state.App, c *ui.Context, p theme.Palette, iconOnly bool, cp *state.ChatPane) {
	(&view{App: a}).buildThinkingTriggerFor(c, p, iconOnly, cp)
}

func BuildWelcome(a *state.App, c *ui.Context, p theme.Palette) {
	(&view{App: a}).buildWelcomeFor(c, p, a.ActivePane(), nil)
}

// BuildWelcomeFor 为指定 ChatPane 渲染空会话欢迎页；buildComposer 非空时用于渲染该窗格的居中输入框。
func BuildWelcomeFor(a *state.App, c *ui.Context, p theme.Palette, cp *state.ChatPane, buildComposer func()) {
	(&view{App: a}).buildWelcomeFor(c, p, cp, buildComposer)
}

func BuildWelcomePeek(a *state.App, c *ui.Context, p theme.Palette) {
	(&view{App: a}).buildWelcomePeekFor(c, p, a.ActivePane())
}

// BuildWelcomePeekFor 为指定 ChatPane 渲染输入框右上沿半身像。
func BuildWelcomePeekFor(a *state.App, c *ui.Context, p theme.Palette, cp *state.ChatPane) {
	(&view{App: a}).buildWelcomePeekFor(c, p, cp)
}

func paneKey(cp *state.ChatPane, c *ui.Context, name string) *ui.Context {
	if cp != nil {
		return cp.Key(c, name)
	}
	return c.Key(name)
}

func paneScopedKey(cp *state.ChatPane, name string) string {
	if cp != nil {
		return cp.ScopedKey(name)
	}
	return name
}

func (a *view) isCompactPane(c *ui.Context, cp *state.ChatPane) bool {
	winW, _ := c.Size()
	if winW > 0 && winW < kit.CompactWindowWidth {
		return true
	}
	if a.Panes.IsSplit() && cp != nil {
		paneW := cp.StageW
		if paneW <= 0 {
			paneW = cp.PaneHandle.Bounds(c).W
		}
		if paneW > 0 && paneW < kit.CompactWindowWidth {
			return true
		}
	}
	return false
}
