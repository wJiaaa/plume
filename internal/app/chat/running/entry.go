// entry.go 定义 running 原子业务包的控制器视图壳、最小 Host 契约与对外公开入口。
package running

import (
	"context"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	statetranscript "plume/internal/app/state/interaction/transcript"
	"plume/internal/app/state/kit/pane"
	"plume/internal/ui/engines/backdrop"
)

// Host 定义欢迎页与运行指示行所需的最小跨大域回调契约。
type Host struct {
	HasWelcomeLine     func() bool
	CurrentWelcomeLine func(locale string) (string, bool)
	RefreshWelcomeLine func(ctx context.Context, locale string)
	// HomeBackdrop 响应式返回插件声明的首页背景，没有时为空。
	HomeBackdrop func() *backdrop.Scene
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
func BuildRunningIndicatorFor(a *state.App, sv *state.SessionView, cp *pane.ChatPane, turnMsgs []*statetranscript.ChatMessage, m *statetranscript.ChatMessage) {
	newView(a, nil).buildRunningIndicatorFor(sv, cp, turnMsgs, m)
}

// BuildRunningIndicatorForLive 为指定 ChatPane 挂载 Retained 响应式运行状态指示行。
func BuildRunningIndicatorForLive(
	a *state.App,
	sv *state.SessionView,
	cp *pane.ChatPane,
	readTurnMsgs func() []*statetranscript.ChatMessage,
	readMsg func() *statetranscript.ChatMessage,
) {
	newView(a, nil).buildRunningIndicatorReactive(sv, cp, readTurnMsgs, readMsg, nil)
}

// BuildRunningIndicatorForLiveWithHandoff 在常规响应式运行指示行之上额外采集等待态快照，
// 供紧随其后顶替同一位置的首段流式正文做无空帧交叉淡出。
func BuildRunningIndicatorForLiveWithHandoff(
	a *state.App,
	sv *state.SessionView,
	cp *pane.ChatPane,
	readTurnMsgs func() []*statetranscript.ChatMessage,
	readMsg func() *statetranscript.ChatMessage,
	handoff *HandoffState,
) {
	newView(a, nil).buildRunningIndicatorReactive(sv, cp, readTurnMsgs, readMsg, handoff)
}

// PersistentStageOptions 配置窗格唯一常驻输入框在欢迎页居中滚动与对话态底部停靠之间无缝切换所需的响应式输入。
type PersistentStageOptions struct {
	Centered  *ui.Memo[bool]
	DockWidth *ui.Memo[float32]
	StageSize ui.Reader[ui.Size]
}

// BuildPersistentComposerStage 为 ChatPane 挂载唯一常驻输入框舞台：
// 欢迎页态同帧 Flex 9:11 光学居中并启用滚动与 Overlay 滚动条；对话态收缩贴底、取消裁剪并开启 PassThrough，全程不重建输入框。
func BuildPersistentComposerStage(a *state.App, h *Host, cp *pane.ChatPane, opts PersistentStageOptions, buildComposer func()) {
	newView(a, h).buildPersistentComposerStage(cp, opts, buildComposer)
}

func paneScopedKey(cp *pane.ChatPane, name string) string {
	if cp != nil {
		return cp.ScopedKey(name)
	}
	return name
}
