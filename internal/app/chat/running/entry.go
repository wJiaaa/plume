// entry.go 定义 running 原子业务包的控制器视图壳、最小 Host 契约与对外公开入口。
package running

import (
	"context"

	"plume/internal/app/state"
)

// Host 定义欢迎页与运行指示行所需的最小跨大域回调契约。
type Host struct {
	BuildComposer      func(centered bool)
	HasWelcomeLine     func() bool
	CurrentWelcomeLine func(locale string) (string, bool)
	RefreshWelcomeLine func(ctx context.Context, locale string)
}

func (h *Host) orEmpty() *Host {
	if h == nil {
		return &Host{}
	}
	return h
}

type view struct {
	app  *state.App
	host *Host
}

func newView(a *state.App, h *Host) *view {
	return &view{app: a, host: h.orEmpty()}
}

// BuildRunningIndicatorFor 为指定 ChatPane 与会话视图渲染运行状态指示行。
func BuildRunningIndicatorFor(a *state.App, sv *state.SessionView, cp *state.ChatPane, turnMsgs []*state.ChatMessage, m *state.ChatMessage) {
	newView(a, nil).buildRunningIndicatorFor(sv, cp, turnMsgs, m)
}

// BuildRunningIndicatorForLive 为指定 ChatPane 挂载 Retained 响应式运行状态指示行。
func BuildRunningIndicatorForLive(a *state.App, sv *state.SessionView, cp *state.ChatPane, readTurnMsgs func() []*state.ChatMessage, readMsg func() *state.ChatMessage) {
	newView(a, nil).buildRunningIndicatorReactive(sv, cp, readTurnMsgs, readMsg, nil)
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
	newView(a, nil).buildRunningIndicatorReactive(sv, cp, readTurnMsgs, readMsg, handoff)
}

func BuildWelcome(a *state.App, h *Host) {
	newView(a, h).buildWelcomeFor(a.ActivePane(), nil)
}

// BuildWelcomeFor 为指定 ChatPane 渲染空会话欢迎页；buildComposer 非空时用于渲染该窗格的居中输入框。
func BuildWelcomeFor(a *state.App, h *Host, cp *state.ChatPane, buildComposer func()) {
	newView(a, h).buildWelcomeFor(cp, buildComposer)
}

func paneScopedKey(cp *state.ChatPane, name string) string {
	if cp != nil {
		return cp.ScopedKey(name)
	}
	return name
}
