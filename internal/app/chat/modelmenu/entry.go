// entry.go 定义 modelmenu 原子业务包的控制器视图壳与对外公开入口。
package modelmenu

import (
	"github.com/egoist/mygo/ui"
	"plume/internal/app/state"
	"plume/internal/core/llm"
	"plume/internal/ui/tokens/theme"
)

type view struct {
	*state.App
}

func ActiveThinkingEffort(a *state.App) llm.ThinkingEffort {
	return (&view{App: a}).activeThinkingEffort()
}

func BuildModelMenu(a *state.App, c *ui.Context, p theme.Palette) {
	(&view{App: a}).buildModelMenu(c, p)
}

func BuildModelSwitchConfirmDialog(a *state.App, c *ui.Context, p theme.Palette) {
	(&view{App: a}).buildModelSwitchConfirmDialog(c, p)
}

func BuildModelTrigger(a *state.App, c *ui.Context, p theme.Palette, compact bool) {
	(&view{App: a}).buildModelTriggerFor(c, p, compact, a.ActivePane())
}

// BuildModelTriggerFor 为指定 ChatPane 渲染模型切换触发按钮并绑定对应窗格锚点句柄。
func BuildModelTriggerFor(a *state.App, c *ui.Context, p theme.Palette, compact bool, cp *state.ChatPane) {
	(&view{App: a}).buildModelTriggerFor(c, p, compact, cp)
}

func ChooseModel(a *state.App, index int) {
	(&view{App: a}).chooseModel(index)
}

func ChooseThinkingEffortForCurrent(a *state.App, nextEffort llm.ThinkingEffort) {
	(&view{App: a}).chooseThinkingEffortForCurrent(nextEffort)
}

func ComposerModelTriggerLabel(a *state.App) (state.ComposerModel, string) {
	return (&view{App: a}).composerModelTriggerLabel()
}

func ConfirmModelSwitchAndResend(a *state.App) {
	(&view{App: a}).confirmModelSwitchAndResend()
}

func EnsureModelMenuCache(a *state.App) *state.ModelMenuCache {
	return (&view{App: a}).ensureModelMenuCache()
}

func ExecuteModelResend(a *state.App, sv *state.SessionView, req *state.PendingModelResend) {
	(&view{App: a}).executeModelResend(sv, req)
}

func ModelForSession(a *state.App, sessionID string) (state.ComposerModel, bool) {
	return (&view{App: a}).modelForSession(sessionID)
}

func SessionDescendants(a *state.App, rootID string) []string {
	return (&view{App: a}).sessionDescendants(rootID)
}

func SyncSessionModelAndEffortOnSwitch(a *state.App) {
	(&view{App: a}).syncSessionModelAndEffortOnSwitch()
}

func ThinkingEffortForSession(a *state.App, sessionID string) llm.ThinkingEffort {
	return (&view{App: a}).thinkingEffortForSession(sessionID)
}

func ToggleModelStar(a *state.App, id string) {
	(&view{App: a}).toggleModelStar(id)
}
