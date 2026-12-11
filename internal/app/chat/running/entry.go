// entry.go 定义 running 原子业务包的控制器视图壳、最小 Host 契约与对外公开入口。
package running

import (
	chatmodelmenu "plume/internal/app/chat/modelmenu"
	"plume/internal/app/state"
)

// Host 定义欢迎页、思考档位菜单与运行指示行所需的最小跨大域回调契约。
type Host struct {
	ModelMenu     *chatmodelmenu.Host
	BuildComposer func(centered bool)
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

func BuildRunningIndicator(a *state.App, sv *state.SessionView, turnMsgs []*state.ChatMessage, m *state.ChatMessage) {
	(&view{App: a}).buildRunningIndicatorFor(sv, a.ActivePane(), turnMsgs, m)
}

// BuildRunningIndicatorFor 为指定 ChatPane 与会话视图渲染运行状态指示行。
func BuildRunningIndicatorFor(a *state.App, sv *state.SessionView, cp *state.ChatPane, turnMsgs []*state.ChatMessage, m *state.ChatMessage) {
	(&view{App: a}).buildRunningIndicatorFor(sv, cp, turnMsgs, m)
}

// BuildRunningIndicatorLive 为流式追加回合消息挂载 Retained 响应式运行状态指示行，保持思考球、短语保持与读数缓走连续。
func BuildRunningIndicatorLive(a *state.App, sv *state.SessionView, readTurnMsgs func() []*state.ChatMessage, readMsg func() *state.ChatMessage) {
	(&view{App: a}).buildRunningIndicatorReactive(sv, a.ActivePane(), readTurnMsgs, readMsg, nil)
}

// BuildRunningIndicatorForLive 为指定 ChatPane 挂载 Retained 响应式运行状态指示行。
func BuildRunningIndicatorForLive(a *state.App, sv *state.SessionView, cp *state.ChatPane, readTurnMsgs func() []*state.ChatMessage, readMsg func() *state.ChatMessage) {
	(&view{App: a}).buildRunningIndicatorReactive(sv, cp, readTurnMsgs, readMsg, nil)
}

// BuildRunningIndicatorForLiveWithHandoff 在常规响应式运行指示行之上额外采集等待态快照，
// 供紧随其后顶替同一位置的首段流式正文做无空帧交叉淡出。
func BuildRunningIndicatorForLiveWithHandoff(
	a *state.App,
	sv *state.SessionView,
	cp *state.ChatPane,
	readTurnMsgs func() []*state.ChatMessage,
	readMsg func() *state.ChatMessage,
	handoff *HandoffState,
) {
	(&view{App: a}).buildRunningIndicatorReactive(sv, cp, readTurnMsgs, readMsg, handoff)
}

func BuildThinkingMenu(a *state.App, h *Host) {
	(&view{App: a, host: h.orEmpty()}).buildThinkingMenu()
}

func BuildThinkingTrigger(a *state.App, h *Host, iconOnly bool) {
	(&view{App: a, host: h.orEmpty()}).buildThinkingTriggerFor(iconOnly, a.ActivePane())
}

// BuildThinkingTriggerFor 为指定 ChatPane 渲染推理强度触发按钮。
func BuildThinkingTriggerFor(a *state.App, h *Host, iconOnly bool, cp *state.ChatPane) {
	(&view{App: a, host: h.orEmpty()}).buildThinkingTriggerFor(iconOnly, cp)
}

func BuildWelcome(a *state.App, h *Host) {
	(&view{App: a, host: h.orEmpty()}).buildWelcomeFor(a.ActivePane(), nil)
}

// BuildWelcomeFor 为指定 ChatPane 渲染空会话欢迎页；buildComposer 非空时用于渲染该窗格的居中输入框。
func BuildWelcomeFor(a *state.App, h *Host, cp *state.ChatPane, buildComposer func()) {
	(&view{App: a, host: h.orEmpty()}).buildWelcomeFor(cp, buildComposer)
}

func paneScopedKey(cp *state.ChatPane, name string) string {
	if cp != nil {
		return cp.ScopedKey(name)
	}
	return name
}

// paneSessionMotionScope 返回触发器槽位的会话隔离键：切会话或切空白页项目时跳过翻落动效，同会话手动调整时保留。
func paneSessionMotionScope(a *state.App, cp *state.ChatPane) string {
	var sid string
	if cp != nil {
		sid = cp.SessionID
	} else if a != nil {
		sid = a.ActiveSessionID()
	}
	if sid != "" {
		return sid
	}
	if a != nil {
		return "blank:" + a.Prefs.SelectedProjectID
	}
	return "blank:"
}
