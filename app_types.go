// 桌面端核心视图状态模型：chatMessage、sessionView、draftQuote、retryEntry 与看图器状态。
package main

import (
	"context"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/agent"
	"plume/internal/llm"
	"plume/internal/magpie"
	"plume/internal/session"
)

// chatMessage 是对话里画出来的一条消息。
type chatMessage struct {
	id   int
	seq  int
	mine bool
	text string
	// thinking 存模型的思考过程；thinkingOpen 控制展开/折叠，默认收起（对齐旧 Plume ThinkingBlock）。
	thinking           string
	thinkingOpen       bool
	thinkingStartedAt  time.Time
	thinkingDurationMs int64
	thinkingScroll     ui.ScrollState
	thinkingPinned     bool
	// bubbleExpanded 控制超长用户消息（>14 行）折叠展开状态。
	bubbleExpanded bool
	// inlineEditing 与 inlineEditDraft 承载用户气泡原地编辑状态（对齐旧 Plume MessageEditor）。
	inlineEditing    bool
	inlineEditDraft  string
	inlineEditHandle ui.Handle
	inlineEditFocus  bool
	// images 存用户消息附带的图片块。
	images []llm.Content
	// toolCalls 存这一步助手调用的工具和配对结果；toolsExpanded 保留向后兼容。
	toolCalls     []*toolCallEntry
	toolsExpanded bool
	// done 为假时回复还在流，用 markdown.Stream 画。
	done bool
	// pace 是这条回复每个字的放出时间线（对齐旧 Plume stream-pace.ts），换会话、重挂后接着原时间线演。
	pace *streamPace
	// stopped、failed 说明回复怎么结束的，画在回复下面。
	stopped        bool
	failed         string
	failedHint     string
	failedExpanded bool

	// retry 在请求重试等待期间非空，retries 保留本步完整重试留痕（对齐旧 Plume HiccupRow）。
	retry         *llm.RetryNotice
	retryExpanded bool
	retries       []*retryEntry

	createdAt time.Time
	// sentAt 非零时是刚发出的气泡，播一次入场动效；从会话库读出来的没有。
	sentAt time.Time
	// 这一轮的计时，驱动运行行和回复下面的耗时；写入会话库后重启依然保留。
	startedAt    time.Time
	firstWordAt  time.Time
	finishedAt   time.Time
	outputTokens int
	usage        *llm.Usage
	copiedUntil  time.Time

	// 运行行在流式期间的进展、滑动窗口采样和到达记录（按视图时钟 c.Now 记）。
	runStartedAt time.Time
	progressLen  int
	progressAt   time.Time
	rateSamples  []rateSample
	liveRate     float64
	arrivals     []textArrival
	traceChars   int
}

// draftQuote 是输入框上方挂着的一条对话引用（对齐旧 Plume DraftQuote）。
type draftQuote struct {
	id     string
	text   string
	from   string // "user" | "assistant"
	handle ui.Handle
}

// retryEntry 记录一次请求波动的完整生命周期（对齐旧 Plume HiccupRow）。
type retryEntry struct {
	outcome  string // "waiting" | "recovered" | "stopped" | "gave_up"
	attempt  int
	maxTries int
	reason   string
	detail   string
	hint     string // "check-key" | "check-model" | ""
	repeated int
	deadline time.Time
	expanded bool
}

// lightboxImage 是全屏看图器中的一张图片。
type lightboxImage struct {
	title string
	path  string
}

type imageLightboxState struct {
	images      []lightboxImage
	index       int
	scale       float32
	offsetX     float32
	offsetY     float32
	copiedUntil time.Time
}

// sessionDraft 保存某个会话输入框里未发出的草稿状态，切换会话不丢。
type sessionDraft struct {
	text        string
	attachments []pendingAttachment
	quotes      []draftQuote
}

// sessionView 是一个打开过的会话：消息、队列、在不在跑、滚到哪里。
type sessionView struct {
	// id 为空时是还没存进会话库的新对话。
	id       string
	messages []*chatMessage
	queue    []session.QueueItem
	loading  bool
	// cancel 不为 nil 时有一轮在跑，调用它停下这一轮。
	cancel context.CancelFunc
	// pendingSendNow 在用户点「现在就发」打断当前轮后立刻接着发出。
	pendingSendNow *session.QueueItem

	listState   ui.ListState
	scrollState ui.ScrollState
	// returning 为真时正在执行点「回到底部」后的 420ms 平滑滑行。
	returning   bool
	returnEndAt time.Time
	returnGoal  float32
	// holdUntil 之前转录不跟随底部：读者刚点开、收起了里面的一段，眼前这块留在原处（对齐旧 Plume useFollowBottom HOLD_MS）。
	holdUntil time.Time
	// slack 是贴底收起时垫在转录末尾的空白：内容变短、下面又没东西往上补时，整页不跟着往下掉。
	// 往上滚、新内容进来都让它缩，回到底部时撤掉（对齐旧 Plume useFollowBottom slackRef）。
	slack float32
	// unreadWhileAway 记录用户滚离底部后新到的回复片段/消息，用于回到底部按钮右上角提示点。
	unreadWhileAway int
	// groupExpanded 按工具组/思考块稳定 key 记住开合状态（对齐旧 Plume useTranscriptDisclosure）。
	groupExpanded map[string]bool
	// 左侧放大镜式问题导航状态（对齐旧 Plume QuestionNav）。
	qnavHovered   int
	qnavCenter    int
	qnavEngaged   bool
	qnavDismissed bool
	qnavLastCount int
	// 排队条拖拽换位状态。
	queueDragID     string
	queueDragFrom   int
	queueDragTo     int
	queueDragStartY float32
	queueDragDeltaY float32
	queueDragging   bool
	// 最近完成的工具名与完成时间（供运行行在 2s 内延续语境，对齐 TOOL_HOLD_MS）。
	lastToolName       string
	lastToolSummary    string
	lastToolFinishedAt time.Time
	// touchedFiles 记录本会话工具访问过的文件路径，供 Markdown 文件芯片快路径判定。
	touchedFiles map[string]bool
	// selQuote 跟踪消息流划词「引用到输入框」浮条的指针锚点与显隐状态。
	selQuote selectionQuoteState
}

type revertConfirmState struct {
	sessionID string
	seq       int
	preview   string
	restore   string
}

// modelFactory 按网关和模型 id 给出一轮用的模型，测试里换成假的。
type modelFactory func(gateway magpie.Gateway, modelID string) agent.Model

func anthropicModel(gateway magpie.Gateway, modelID string) agent.Model {
	// Magpie 的网关替 Chat Completions、Responses、Anthropic Messages 都做翻译，哪个模型都能走 Messages 协议。
	return llm.NewAnthropic(llm.AnthropicConfig{BaseURL: gateway.BaseURL, APIKey: gateway.APIKey, Model: modelID})
}
