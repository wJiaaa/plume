// entry.go 定义 running 原子业务包的控制器视图壳、最小 Host 契约与对外公开入口。
package running

import (
	"github.com/egoist/mygo/ui"
	chatmodelmenu "plume/internal/app/chat/modelmenu"
	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/ui/tokens/theme"
)

// Host 定义欢迎页、思考档位菜单与运行指示行所需的最小跨大域回调契约。
type Host struct {
	ModelMenu     *chatmodelmenu.Host
	BuildComposer func(c *ui.Context, p theme.Palette, centered bool)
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

func BuildRunningIndicator(a *state.App, c *ui.Context, sv *state.SessionView, turnMsgs []*state.ChatMessage, m *state.ChatMessage, p theme.Palette) {
	(&view{App: a}).buildRunningIndicatorFor(c, sv, a.ActivePane(), turnMsgs, m, p)
}

// BuildRunningIndicatorFor 为指定 ChatPane 与会话视图渲染运行状态指示行。
func BuildRunningIndicatorFor(a *state.App, c *ui.Context, sv *state.SessionView, cp *state.ChatPane, turnMsgs []*state.ChatMessage, m *state.ChatMessage, p theme.Palette) {
	(&view{App: a}).buildRunningIndicatorFor(c, sv, cp, turnMsgs, m, p)
}

func BuildThinkingMenu(a *state.App, h *Host, c *ui.Context, p theme.Palette) {
	(&view{App: a, host: h.orEmpty()}).buildThinkingMenu(c, p)
}

func BuildThinkingTrigger(a *state.App, h *Host, c *ui.Context, p theme.Palette, iconOnly bool) {
	(&view{App: a, host: h.orEmpty()}).buildThinkingTriggerFor(c, p, iconOnly, a.ActivePane())
}

// BuildThinkingTriggerFor 为指定 ChatPane 渲染推理强度触发按钮。
func BuildThinkingTriggerFor(a *state.App, h *Host, c *ui.Context, p theme.Palette, iconOnly bool, cp *state.ChatPane) {
	(&view{App: a, host: h.orEmpty()}).buildThinkingTriggerFor(c, p, iconOnly, cp)
}

func BuildWelcome(a *state.App, h *Host, c *ui.Context, p theme.Palette) {
	(&view{App: a, host: h.orEmpty()}).buildWelcomeFor(c, p, a.ActivePane(), nil)
}

// BuildWelcomeFor 为指定 ChatPane 渲染空会话欢迎页；buildComposer 非空时用于渲染该窗格的居中输入框。
func BuildWelcomeFor(a *state.App, h *Host, c *ui.Context, p theme.Palette, cp *state.ChatPane, buildComposer func()) {
	(&view{App: a, host: h.orEmpty()}).buildWelcomeFor(c, p, cp, buildComposer)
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
	if a.Composer.Panes.IsSplit() && cp != nil {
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
