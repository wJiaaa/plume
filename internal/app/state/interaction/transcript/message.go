// message.go 定义对话消息 ChatMessage、请求重试留痕、回合运行/页脚统计及长回复分块缓存入口。
package transcript

import (
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"

	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/ui/engines/markdown"
	"plume/internal/ui/engines/nativeui"
)

const (
	// ReplyChunkMinBytes 控制长回复进入块级虚拟化的最小字节阈值。
	ReplyChunkMinBytes = 2500
	// ReplyChunkMinBlocks 控制长回复进入块级虚拟化的最小 Markdown 顶层块数阈值。
	ReplyChunkMinBlocks = 8
	// ReplyChunkTargetWeight 控制长回复拆分每块的目标权重。
	ReplyChunkTargetWeight = 2
)

// ChatMessage 表示对话流中的单条人类消息或助手回复步骤，聚合正文、思考过程、工具调用、流式信号与播尾状态（主线程独占）。
type ChatMessage struct {
	Id          int
	Seq         int
	Mine        bool
	Text        string
	DisplayText string
	// Thinking 存模型的思考过程；ThinkingOpen 控制展开/折叠，默认收起。
	Thinking           string
	ThinkingOpen       bool
	ThinkingStartedAt  time.Time
	ThinkingDurationMs int64
	ThinkingScroll     *ui.ScrollState
	ThinkingPinned     bool
	// BubbleExpanded 控制超长用户消息（>14 行）折叠展开状态；以下字段缓存测字高度避免每帧重测。
	BubbleExpanded     bool
	BubbleMeasureText  string
	BubbleMeasureWidth float32
	BubbleMeasureSize  float32
	BubbleMeasuredH    float32
	// InlineEditing 与 InlineEditDraft 承载用户气泡原地编辑状态。
	InlineEditing    bool
	InlineEditDraft  string
	InlineEditHandle ui.Element
	InlineEditFocus  bool
	// Images 存用户消息附带的图片块；FileRefs 存本地文件附件来源路径。
	Images   []llm.Content
	FileRefs []llm.FileAttachment
	// ToolCalls 存这一步助手调用的工具和配对结果；ToolImages 存工具结果图片。
	ToolCalls  []*ToolCallEntry
	ToolImages []llm.Content
	// FileChanges 存本轮外部执行引擎观测到的回合级文件变更快照，独立于 ToolCalls。
	FileChanges *llm.FileChangeRef
	// Done 为假时回复还在流，用 markdown.Stream 画；Stream 承载单条消息的高频流式信号。
	Done      bool
	Stream    *StreamSignals
	streamBuf *chatMessageStreamBuf
	// Pace 是这条回复每个字的放出时间线，换会话、重挂后接着原时间线演。
	Pace       *anim.StreamPace
	RevealGate ReplyRevealGate
	// Streamed 标记流式输出；ReplyRevealedOnce 淡入完成后切为块级虚拟化行。
	Streamed          bool
	RevealedPrefix    int
	ReplyRevealedOnce bool
	ReplyChunksText   string
	ReplyChunks       *markdown.PreparedDocument
	// UIBlocks 缓存已写完正文里的界面内容及其检查结果，UIBlocksText 为检查时的正文。
	UIBlocks     []nativeui.MarkdownBlock
	UIBlocksText string
	// Stopped、Failed 说明回复怎么结束的，画在回复下面。
	Stopped        bool
	Failed         string
	FailedHint     string
	FailedExpanded bool
	// Steered 标记运行中步骤边界插话；PersistError 标记引擎已受理但本地落盘失败；ClientID 保存原队列项 ID。
	Steered      bool
	PersistError string
	ClientID     string
	ProviderID   string
	ModelID      string
	// Retry 在请求重试等待期间非空，Retries 保留本步完整重试留痕。
	Retry         *llm.RetryNotice
	RetryExpanded bool
	Retries       []*RetryEntry
	CreatedAt     time.Time
	// SentAt 非零时是刚发出的气泡，播一次入场动效；从会话库读出来的没有。
	SentAt time.Time
	// 这一轮的计时，驱动运行行和回复下面的耗时；写入会话库后重启依然保留。
	StartedAt    time.Time
	FirstWordAt  time.Time
	FinishedAt   time.Time
	OutputTokens int
	Usage        *llm.Usage
	CopiedUntil  time.Time

	// RunStartedAt 供运行行按视图时钟 c.Now 计本轮耗时（历史与单测可直接预设）。
	RunStartedAt time.Time
	// ProgressAt 记录本条流式消息最近一次收到文本或思考增量的时间，供文件签 300ms 停等窗使用。
	ProgressAt time.Time
	// M2 协作扩展元数据（普通人类/助手消息均保持零值）。
	Origin          string
	FromPlugin      string
	AnsweredBy      string
	Delivery        *session.RecordDeliveryMeta
	Peer            *session.RecordPeerMeta
	InteractionCard *session.RecordInteractionCard
	OutcomeReply    *session.RecordOutcomeReply
}

// RetryEntry 记录一次请求波动重试的完整生命周期。
type RetryEntry struct {
	Outcome  string // "waiting" | "recovered" | "stopped" | "gave_up"
	Attempt  int
	MaxTries int
	Reason   string
	Detail   string
	Hint     string // "check-key" | "check-model" | ""
	Repeated int
	Deadline time.Time
	Expanded bool
}

// RateSample 记录运行行滑动速率窗口中的单次字符增量采样点。
type RateSample struct {
	At    time.Time
	Chars int
}

// TurnFooterStats 汇总一轮对话的墙钟耗时、模型耗时、纯出字耗时、Token 分布、缓存命中、请求数与估算费用。
type TurnFooterStats struct {
	TotalDuration    time.Duration
	ModelDuration    time.Duration
	DecodeDuration   time.Duration
	InputTokens      int
	OutputTokens     int
	CacheReadTokens  int
	CacheWriteTokens int
	TotalTokens      int
	RequestCount     int
	CostUSD          float64
	HasCost          bool
}

// TurnRunMetrics 追踪整轮对话的运行行状态（跨多步工具调用保持连续）。
// HumanWaitStart/HumanWaitTotal 用于在等待审批、ask_user 提问或计划确认期间暂停秒表，避免把人工等待耗时算入后续命令执行时长。
type TurnRunMetrics struct {
	TurnKey        int
	StartedAt      time.Time
	HumanWaitStart time.Time
	HumanWaitTotal time.Duration
	ProgressStep   int
	ProgressLen    int
	ProgressAt     time.Time
	SeenProgress   bool
	ProseMsgID     int
	ProseLen       int
	ProseAt        time.Time
	RateSamples    []RateSample
	LiveRate       float64
	Arrivals       []anim.TextArrival
	TraceMsgID     int
	TraceChars     int
}

// BeginHumanWait 标记本轮进入等待人工确认/回答状态（幂等，保留首次进入时刻）。
func (m *TurnRunMetrics) BeginHumanWait(now time.Time) {
	if m == nil || now.IsZero() || !m.HumanWaitStart.IsZero() {
		return
	}
	m.HumanWaitStart = now
}

// EndHumanWait 结算本段人工等待耗时并重置静默基准，防止恢复执行首帧误报静默超时。
func (m *TurnRunMetrics) EndHumanWait(now time.Time) {
	if m == nil || m.HumanWaitStart.IsZero() {
		return
	}
	if !now.IsZero() {
		if d := now.Sub(m.HumanWaitStart); d > 0 {
			m.HumanWaitTotal += d
		}
		m.ProgressAt = now
		m.ProseAt = now
	}
	m.HumanWaitStart = time.Time{}
}

// ActiveElapsed 返回扣除全部人工等待时长后的本轮净运行耗时。
func (m *TurnRunMetrics) ActiveElapsed(turnStart, now time.Time) time.Duration {
	if turnStart.IsZero() {
		return 0
	}
	total := now.Sub(turnStart)
	if m != nil {
		total -= m.HumanWaitTotal
		if !m.HumanWaitStart.IsZero() && now.After(m.HumanWaitStart) {
			total -= now.Sub(m.HumanWaitStart)
		}
	}
	return max(total, 0)
}

// CloseThinkingTimer 在思考阶段结束时固化耗时毫秒数，防止后续阶段继续累加。
func CloseThinkingTimer(msg *ChatMessage) {
	if msg != nil && !msg.ThinkingStartedAt.IsZero() && msg.ThinkingDurationMs == 0 {
		msg.ThinkingDurationMs = max(int64(1), time.Since(msg.ThinkingStartedAt).Milliseconds())
	}
}

// SpokenText 返回供用户气泡展示、复制、编辑与导航的正文；用户消息优先 DisplayText 并兜底剥离附件块。
func (m *ChatMessage) SpokenText() string {
	if m == nil {
		return ""
	}
	if !m.Mine {
		return m.Text
	}
	return kit.UserSpokenText(m.Text, m.DisplayText)
}

// ReplyChunkReady 判断一条回复是否可以安全走块级虚拟化：
// 历史消息加载即完成（Streamed=false）立刻可拆；本轮流式回复须等收尾淡入全部结束后才切换。
func (m *ChatMessage) ReplyChunkReady() bool {
	if m == nil || !m.Done || m.Pace != nil {
		return false
	}
	return !m.Streamed || m.ReplyRevealedOnce
}

// SettledReplyDoc 返回或惰性构建缓存的 PreparedDocument；不足切分阈值时返回 nil。
func (m *ChatMessage) SettledReplyDoc() *markdown.PreparedDocument {
	if m == nil {
		return nil
	}
	return m.SettledReplyDocFor(m.Text)
}

// SettledReplyDocFor 针对指定展示文本（如已剥离 :followup 后的正文）返回或惰性构建缓存的 PreparedDocument。
func (m *ChatMessage) SettledReplyDocFor(src string) *markdown.PreparedDocument {
	if !m.ReplyChunkReady() || len(src) < ReplyChunkMinBytes {
		return nil
	}
	if m.ReplyChunks == nil || m.ReplyChunksText != src {
		m.ReplyChunks = markdown.PrepareDocument(
			src,
			parser.Default|parser.ExtDollarMath,
			ReplyChunkMinBytes,
			ReplyChunkMinBlocks,
			ReplyChunkTargetWeight,
		)
		m.ReplyChunksText = src
	}
	if m.ReplyChunks.ChunkCount() <= 1 {
		return nil
	}
	return m.ReplyChunks
}

// EnsureStream 惰性初始化并返回本消息的流式热路径信号组。
func (m *ChatMessage) EnsureStream() *StreamSignals {
	if m == nil {
		return nil
	}
	if m.Stream == nil {
		m.Stream = NewStreamSignals(m.Text, m.Thinking, m.Done)
	}
	return m.Stream
}

// SyncStream 将消息当前文本、思考与完成态推送到已挂载的流式信号（无挂载时零分配无开销）。
func (m *ChatMessage) SyncStream(bumpProgress bool) {
	if m != nil && m.Stream != nil {
		m.Stream.syncWithNonSpace(m.Text, m.HasNonSpaceText(), m.Thinking, m.Done, bumpProgress)
	}
}
