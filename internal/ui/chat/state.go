package chat

import (
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"plume/internal/ui/design"
)

// Message 是对话里画出来的一条消息。
type Message struct {
	ID   int
	Mine bool
	Text string
	// Done 为假时回复还在流，用 markdown.Stream 画。
	Done bool
	// Stopped、Failed 说明回复怎么结束的，画在回复下面。
	Stopped bool
	Failed  string

	CreatedAt time.Time
	// SentAt 非零时是刚发出的气泡，播一次入场动效；从会话库读出来的没有。
	SentAt time.Time
	// 这一轮的计时，驱动运行行和回复下面的耗时；从会话库读出来的回复没有。
	StartedAt    time.Time
	FirstWordAt  time.Time
	FinishedAt   time.Time
	OutputTokens int

	copiedUntil time.Time

	// 运行行在流式期间的进展、滑动窗口采样和到达记录（按视图时钟 c.Now 记）。
	runStartedAt time.Time
	progressLen  int
	progressAt   time.Time
	rateSamples  []rateSample
	liveRate     float64
	arrivals     []textArrival
	traceChars   int
}

// SessionState 保管单个打开会话的展示与滚动交互态，草稿转正式会话时原对象直接沿用。
type SessionState struct {
	// ID 为空时是还没存进会话库的新对话。
	ID          string
	Messages    []*Message
	Loading     bool
	ListState   ui.ListState
	ScrollState ui.ScrollState

	// returning 为真时正在执行点「回到底部」后的 420ms 平滑滑行。
	returning   bool
	returnEndAt time.Time
	returnGoal  float32
}

// State 保管聊天面板跨会话持久状态（输入草稿、焦点句柄、欢迎页重播计数、Markdown 主题缓存与复制态）。
type State struct {
	Input       string
	inputHandle ui.Handle
	// WelcomeShown 每回到一次新对话加一，欢迎页按它换 key，好重播入场。
	WelcomeShown     int
	ComposerArriveAt time.Time

	md             markdown.Options
	mdTheme        *markdown.Theme
	mdThemePalette design.Palette
	codeCopiedAt   map[string]time.Time
}

// FocusInput 将键盘焦点还给消息输入框（例如从输入框打开的模型菜单关闭后）。
func (s *State) FocusInput(window ...*ui.Context) {
	s.inputHandle.Focus(window...)
}

// PaneProps 汇总绘制对话面板所需的数据、模型触发器渲染槽与动作回调。
type PaneProps struct {
	Session         *SessionState
	Running         bool
	HasModel        bool
	CanSend         bool
	ErrorText       string
	BrandLogo       ui.ImageSource
	ModelTrigger    func(c *ui.Context, p design.Palette)
	OnDismissError  func()
	OnSend          func(text string)
	OnStop          func()
	OnConnectMagpie func()
}
