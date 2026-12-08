// entry.go 定义 modelmenu 原子业务包的控制器视图壳、最小 Host 契约与对外公开入口。
package modelmenu

import (
	"plume/internal/app/state"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/ui/tokens/theme"
)

// ProjectModelOverride 是模型菜单所需的最小项目级模型配置投影，避免反向依赖 workspace/project。
type ProjectModelOverride struct {
	DefaultModel      string
	Thinking          string
	FavoriteModels    []string
	HasFavoriteModels bool
}

// Host 定义模型选择菜单与切换重发所需的最小跨大域回调契约。
type Host struct {
	NotifyPopoutWindows     func()
	ProjectModelOverrideFor func(cwd string) ProjectModelOverride
	ReloadSessions          func()
	ReplaceSessionSummary   func(updated session.Summary)
	StartTurn               func(view *state.SessionView, text string, images []llm.Content, isContinue bool, model state.ComposerModel, fileRefs ...llm.FileAttachment)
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

func ActiveThinkingEffort(a *state.App, h *Host) llm.ThinkingEffort {
	return (&view{App: a, host: h.orEmpty()}).activeThinkingEffort()
}

func BuildModelMenu(a *state.App, h *Host, p theme.Palette) {
	(&view{App: a, host: h.orEmpty()}).buildModelMenu(p)
}

func BuildModelSwitchConfirmDialog(a *state.App, h *Host, p theme.Palette) {
	(&view{App: a, host: h.orEmpty()}).buildModelSwitchConfirmDialog(p)
}

func BuildModelTrigger(a *state.App, h *Host, p theme.Palette, compact bool) {
	(&view{App: a, host: h.orEmpty()}).buildModelTriggerFor(p, compact, a.ActivePane())
}

// BuildModelTriggerFor 为指定 ChatPane 渲染模型切换触发按钮并绑定对应窗格锚点句柄。
func BuildModelTriggerFor(a *state.App, h *Host, p theme.Palette, compact bool, cp *state.ChatPane) {
	(&view{App: a, host: h.orEmpty()}).buildModelTriggerFor(p, compact, cp)
}

// BuildReadOnlyModelBadgeFor 为子会话插话输入框渲染只读模型与思考档位徽章（不可切换，悬停提示原因）。
func BuildReadOnlyModelBadgeFor(a *state.App, h *Host, p theme.Palette, cp *state.ChatPane, tip string) {
	(&view{App: a, host: h.orEmpty()}).buildReadOnlyModelBadgeFor(p, cp, tip)
}

func ChooseModel(a *state.App, h *Host, index int) {
	(&view{App: a, host: h.orEmpty()}).chooseModel(index)
}

// ChooseModelForPane 为指定 ChatPane 绑定的会话切换模型，仅在命中激活窗格时同步全局 ModelIdx。
func ChooseModelForPane(a *state.App, h *Host, cp *state.ChatPane, index int) {
	(&view{App: a, host: h.orEmpty()}).chooseModelForPane(cp, index)
}

func ChooseThinkingEffortForCurrent(a *state.App, h *Host, nextEffort llm.ThinkingEffort) {
	(&view{App: a, host: h.orEmpty()}).chooseThinkingEffortForCurrent(nextEffort)
}

// ChooseThinkingEffortForPane 为指定 ChatPane 绑定的会话切换思考档位。
func ChooseThinkingEffortForPane(a *state.App, h *Host, cp *state.ChatPane, nextEffort llm.ThinkingEffort) {
	(&view{App: a, host: h.orEmpty()}).chooseThinkingEffortForPane(cp, nextEffort)
}

func ComposerModelTriggerLabel(a *state.App, h *Host) (state.ComposerModel, string) {
	return (&view{App: a, host: h.orEmpty()}).composerModelTriggerLabel()
}

// ComposerModelTriggerLabelFor 返回指定 ChatPane 生效模型及其展示名称。
func ComposerModelTriggerLabelFor(a *state.App, h *Host, cp *state.ChatPane) (state.ComposerModel, string) {
	return (&view{App: a, host: h.orEmpty()}).composerModelTriggerLabelFor(cp)
}

func ConfirmModelSwitchAndResend(a *state.App, h *Host) {
	(&view{App: a, host: h.orEmpty()}).confirmModelSwitchAndResend()
}

func EnsureModelMenuCache(a *state.App) *state.ModelMenuCache {
	return (&view{App: a}).ensureModelMenuCache()
}

func ExecuteModelResend(a *state.App, h *Host, sv *state.SessionView, req *state.PendingModelResend) {
	(&view{App: a, host: h.orEmpty()}).executeModelResend(sv, req)
}

func ModelForSession(a *state.App, h *Host, sessionID string) (state.ComposerModel, bool) {
	return (&view{App: a, host: h.orEmpty()}).modelForSession(sessionID)
}

// ValidateSessionEngineAvailable 校验目标会话已绑定的外部执行引擎是否仍可用，防止卸载后静默偷换默认模型。
func ValidateSessionEngineAvailable(a *state.App, sessionID string) error {
	return (&view{App: a}).validateSessionEngineAvailable(sessionID)
}

// ModelForPane 返回指定 ChatPane 当前生效的模型。
func ModelForPane(a *state.App, h *Host, cp *state.ChatPane) (state.ComposerModel, bool) {
	return (&view{App: a, host: h.orEmpty()}).modelForPane(cp)
}

func SessionDescendants(a *state.App, rootID string) []string {
	return (&view{App: a}).sessionDescendants(rootID)
}

func SyncSessionModelAndEffortOnSwitch(a *state.App, h *Host) {
	(&view{App: a, host: h.orEmpty()}).syncSessionModelAndEffortOnSwitch()
}

func ThinkingEffortForSession(a *state.App, h *Host, sessionID string) llm.ThinkingEffort {
	return (&view{App: a, host: h.orEmpty()}).thinkingEffortForSession(sessionID)
}

// ThinkingEffortForPane 返回指定 ChatPane 当前生效的思考档位。
func ThinkingEffortForPane(a *state.App, h *Host, cp *state.ChatPane) llm.ThinkingEffort {
	return (&view{App: a, host: h.orEmpty()}).thinkingEffortForPane(cp)
}

func ToggleModelStar(a *state.App, id string) {
	(&view{App: a}).toggleModelStar(id)
}
