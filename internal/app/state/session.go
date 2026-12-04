// session.go 定义会话视图 SessionView、聊天消息 ChatMessage、草稿、重试与转录项视图模型。
package state

import (
	"context"
	"fmt"
	"github.com/egoist/mygo/ui"
	"path/filepath"
	"plume/internal/app/state/anim"
	"plume/internal/core/agent"
	"plume/internal/core/llm"
	"plume/internal/core/providers/magpie"
	"plume/internal/core/session"
	"plume/internal/ui/engines/markdown"
	"strings"
	"time"
)

func (v *SessionView) IsGroupOpen(key string) bool {
	if v == nil || v.GroupExpanded == nil {
		return false
	}
	return v.GroupExpanded[key]
}

func (v *SessionView) SetGroupOpen(key string, open bool) {
	if v == nil {
		return
	}
	if v.GroupExpanded == nil {
		v.GroupExpanded = map[string]bool{}
	}
	v.GroupExpanded[key] = open
}

func (v *SessionView) RecordUnreadIfAway() {
	if v == nil {
		return
	}
	if !v.ListState.AtEnd() && v.ScrollState.MaxY-v.ScrollState.Y > 8 {
		v.UnreadWhileAway++
	}
}

type ChatMessage struct {
	Id          int
	Seq         int
	Mine        bool
	Text        string
	DisplayText string
	// thinking 存模型的思考过程；thinkingOpen 控制展开/折叠，默认收起（对齐旧 Plume ThinkingBlock）。
	Thinking           string
	ThinkingOpen       bool
	ThinkingStartedAt  time.Time
	ThinkingDurationMs int64
	ThinkingScroll     ui.ScrollState
	ThinkingPinned     bool
	// bubbleExpanded 控制超长用户消息（>14 行）折叠展开状态；以下字段缓存测字高度避免每帧重测。
	BubbleExpanded     bool
	BubbleMeasureText  string
	BubbleMeasureWidth float32
	BubbleMeasureSize  float32
	BubbleMeasuredH    float32
	// inlineEditing 与 inlineEditDraft 承载用户气泡原地编辑状态（对齐旧 Plume MessageEditor）。
	InlineEditing    bool
	InlineEditDraft  string
	InlineEditHandle ui.Handle
	InlineEditFocus  bool
	// Images 存用户消息附带的图片块；FileRefs 存本地文件附件来源路径。
	Images   []llm.Content
	FileRefs []llm.FileAttachment
	// ToolCalls 存这一步助手调用的工具和配对结果；ToolImages 存工具结果图片；ToolsExpanded 保留向后兼容。
	ToolCalls     []*ToolCallEntry
	ToolImages    []llm.Content
	ToolsExpanded bool
	// done 为假时回复还在流，用 markdown.Stream 画。
	Done bool
	// pace 是这条回复每个字的放出时间线（对齐旧 Plume stream-pace.ts），换会话、重挂后接着原时间线演。
	Pace *anim.StreamPace
	// streamed 标记回复经历过流式输出；replyRevealedOnce 在末尾完全淡入后置真，
	// 随后长回复自动切为块级虚拟化行，不影响流式释字与追高动效。
	Streamed          bool
	ReplyRevealedOnce bool
	ReplyChunksText   string
	ReplyChunks       *markdown.PreparedDocument
	// stopped、failed 说明回复怎么结束的，画在回复下面。
	Stopped        bool
	Failed         string
	FailedHint     string
	FailedExpanded bool
	// Steered 标记用户消息为运行中步骤边界插话（不切新回合、不进问题导航）。
	Steered bool
	// ModelID 记录产生该助手回复的模型标识，供跨模型切换分隔线展示。
	ModelID string

	// retry 在请求重试等待期间非空，retries 保留本步完整重试留痕（对齐旧 Plume HiccupRow）。
	Retry         *llm.RetryNotice
	RetryExpanded bool
	Retries       []*RetryEntry

	CreatedAt time.Time
	// sentAt 非零时是刚发出的气泡，播一次入场动效；从会话库读出来的没有。
	SentAt time.Time
	// 这一轮的计时，驱动运行行和回复下面的耗时；写入会话库后重启依然保留。
	StartedAt    time.Time
	FirstWordAt  time.Time
	FinishedAt   time.Time
	OutputTokens int
	Usage        *llm.Usage
	CopiedUntil  time.Time

	// runStartedAt 供运行行按视图时钟 c.Now 计本轮耗时（历史与单测可直接预设）。
	RunStartedAt time.Time
	// progressAt 记录本条流式消息最近一次收到文本或思考增量的时间，供文件签 300ms 停等窗使用。
	ProgressAt time.Time
}

func (m *ChatMessage) ReplyPrefix(now time.Time, reduced bool) (int, time.Time) {
	return anim.AdvanceReplyPrefix(&m.Pace, m.Text, m.Done, now, reduced)
}

// turnRunMetrics 追踪整轮对话的运行行状态（跨多步工具调用保持连续，对齐旧 Plume RunningIndicator）。
type TurnRunMetrics struct {
	TurnKey      int
	StartedAt    time.Time
	ProgressStep int
	ProgressLen  int
	ProgressAt   time.Time
	SeenProgress bool
	ProseMsgID   int
	ProseLen     int
	ProseAt      time.Time
	RateSamples  []RateSample
	LiveRate     float64
	Arrivals     []anim.TextArrival
	TraceMsgID   int
	TraceChars   int
}

// draftQuote 是输入框上方挂着的一条对话引用（对齐旧 Plume DraftQuote）。
type DraftQuote struct {
	Id     string
	Text   string
	From   string // "user" | "assistant"
	Handle ui.Handle
}

// retryEntry 记录一次请求波动的完整生命周期（对齐旧 Plume HiccupRow）。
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

// sessionDraft 保存某个会话输入框里未发出的草稿状态，切换会话不丢。
type SessionDraft struct {
	Text        string
	Attachments []PendingAttachment
	Quotes      []DraftQuote
}

// pendingModelResend 保存连接中/重试期间确认切换模型后的原位截断重发载荷，避免误入队列或丢失图片附件。
type PendingModelResend struct {
	MsgID   int
	Seq     int
	Text    string
	Images  []llm.Content
	ModelID string
}

// sessionView 是一个打开过的会话：消息、队列、在不在跑、滚到哪里。
type SessionView struct {
	// id 为空时是还没存进会话库的新对话。
	Id string
	// viewKey 是稳定的界面节点 key，避免新对话 adoptDraft 拿到正式 id 时重建整棵转录树。
	ViewKey    string
	Messages   []*ChatMessage
	Queue      []session.QueueItem
	Loading    bool
	Truncating bool
	// disposed 为真表示该会话视图已被删除或被切项目弃置，禁止在途回调再次重启新轮或复活会话。
	Disposed bool
	// cancel 不为 nil 时有一轮在跑，调用它停下这一轮。
	Cancel context.CancelFunc
	// titleCancel 在删除或弃置会话时取消后台自动标题请求，正常首轮收尾时不取消它。
	TitleCancel context.CancelFunc
	// pendingSendNow 在用户点「现在就发」打断当前轮后立刻接着发出。
	PendingSendNow *session.QueueItem
	// pendingResend 在连接/等重试期间确认切换模型后，等待旧轮收尾并原位截断重发。
	PendingResend *PendingModelResend
	// LastStop 记录本会话最近一轮非正常结束的原因，供转录尾部 ResumeRow 精确呈现。
	LastStop *session.TurnStop
	// CompactionRuns 记录展示在转录流中的压缩状态行；Compacting 防止并发重复压缩或压缩期间启动新轮。
	CompactionRuns []session.CompactionRun
	Compacting     bool
	// ContextEstimate 保存最近一次主请求或压缩后的 7 段上下文 token 估算。
	ContextEstimate *session.ContextEstimate
	// ContextMemExpanded 控制上下文弹层内「记忆与项目指令」文件明细折叠态。
	ContextMemExpanded bool

	ListState   ui.ListState
	ScrollState ui.ScrollState
	// followFlow 跟踪流式长高速率并驱动速率自适应临界阻尼跟底弹簧（对齐 Electron useFollowBottom.ts）。
	FollowFlow TranscriptFollowFlow
	// returning 为真时正在执行点「回到底部」后的 420ms 平滑滑行。
	Returning   bool
	ReturnEndAt time.Time
	ReturnGoal  float32
	// holdUntil 之前转录不跟随底部：读者刚点开、收起了里面的一段，眼前这块留在原处（对齐旧 Plume useFollowBottom HOLD_MS）。
	HoldUntil time.Time
	// slack 是贴底收起时垫在转录末尾的空白：内容变短、下面又没东西往上补时，整页不跟着往下掉。
	// 往上滚、新内容进来都让它缩，回到底部时撤掉（对齐旧 Plume useFollowBottom slackRef）。
	Slack float32
	// unreadWhileAway 记录用户滚离底部后新到的回复片段/消息，用于回到底部按钮右上角提示点。
	UnreadWhileAway int
	// groupExpanded 按工具组/思考块稳定 key 记住开合状态（对齐旧 Plume useTranscriptDisclosure）。
	GroupExpanded map[string]bool
	// 左侧放大镜式问题导航状态（对齐旧 Plume QuestionNav）。
	QnavHovered   int
	QnavCenter    int
	QnavEngaged   bool
	QnavDismissed bool
	QnavKeyboard  bool
	QnavLastCount int
	// 排队条拖拽换位状态。
	QueueDragID     string
	QueueDragFrom   int
	QueueDragTo     int
	QueueDragStartY float32
	QueueDragDeltaY float32
	QueueDragging   bool
	// 最近完成的工具名与完成时间（供运行行在 2s 内延续语境，对齐 TOOL_HOLD_MS）。
	LastToolName       string
	LastToolSummary    string
	LastToolFinishedAt time.Time
	// turnRun 承载当前活跃回合的运行行速率、心电图与静默计时状态。
	TurnRun TurnRunMetrics
	// touchedFiles 记录本会话工具访问过的文件路径，供 Markdown 文件芯片快路径判定。
	TouchedFiles map[string]bool
	// selQuote 跟踪消息流划词「引用到输入框」浮条的指针锚点与显隐状态。
	SelQuote SelectionQuoteState
	// transcriptCache 按轻量签名缓存 buildTranscriptItems 结果，避免每帧全量扫描历史消息与重算回合统计。
	TranscriptCacheValid bool
	TranscriptCacheSig   uint64
	TranscriptCacheCount int
	TranscriptCacheItems []TranscriptItem
}

// uiKey 返回当前 sessionView 在转录列表与滚动条上的稳定 key：
// 同一新对话从草稿落盘拿到正式 id 时保持不变，切换不同 sessionView 时变化。
func (v *SessionView) UiKey() string {
	if v == nil {
		return ""
	}
	if v.ViewKey == "" {
		if v.Id != "" {
			v.ViewKey = v.Id
		} else {
			v.ViewKey = fmt.Sprintf("draft-%p", v)
		}
	}
	return v.ViewKey
}

type RevertConfirmState struct {
	SessionID string
	Seq       int
	Preview   string
	Restore   string
}

// modelFactory 按网关和模型 id 给出一轮用的模型，测试里换成假的。
type ModelFactory func(gateway magpie.Gateway, modelID string) agent.Model

// transcriptFollowFlow 跟踪转录内容长高速率，对齐 Electron useFollowBottom.ts 的自适应刚度公式
// （FLOW_TAU=800ms、CHASE_LAG=36px、TAU_MIN=12ms、TAU_MAX=60ms、BOOST=1400）：
// 慢速逐行输出时给更柔和的长周期（~430ms）把每行台阶连成平缓上移；高速突发输出时自动收紧周期（最低 120ms）不落后。
type TranscriptFollowFlow struct {
	LastMaxY float32
	Amount   float64
	At       time.Time
	Since    time.Time
	Anim     ui.Animation
	// chaseOmega 是正在输出的回复这一帧第一级弹簧的刚度（1/ms，见 buildGrowingReply），chaseAt 是它记下的时刻：
	// 有它时列表跟底弹簧就是第二级，刚度 2·chaseOmega，和 Electron 的两级弹簧一致。
	ChaseOmega float64
	ChaseAt    time.Time
}

type RateSample struct {
	At    time.Time
	Chars int
}

type TranscriptItemKind int

const (
	ItemUser TranscriptItemKind = iota
	ItemThinking
	ItemToolGroup
	ItemRetry
	ItemReply
	// ItemFooter 为收尾句后仍有本轮工作时单独成行的页脚。
	ItemFooter
	// ItemDelivery 为最末已完成回合的文件交付卡。
	ItemDelivery
	ItemPlanApproval
	ItemTail
	ItemCompaction
	ItemModelSwitch
	// ItemSlack 为贴底收起时的虚拟垫底行，避免把 List 最小高度撑破视口。
	ItemSlack
)

// turnFooterStats 汇总一轮对话的墙钟耗时、纯出字耗时、请求数与输出 token（对齐旧 Plume turns.ts TurnStats）。
type TurnFooterStats struct {
	TotalDuration  time.Duration
	ModelDuration  time.Duration
	DecodeDuration time.Duration
	OutputTokens   int
	RequestCount   int
}

type TranscriptItem struct {
	Kind          TranscriptItemKind
	Key           string
	TopGap        float32
	Turn          int
	Msg           *ChatMessage
	ReplyDoc      *markdown.PreparedDocument
	ReplyChunkIdx int
	IsLastUser    bool
	ShowTimeSep   bool
	GroupKey      string
	GroupMembers  []ToolGroupMember
	ShowActions   bool
	IsTurnTail    bool
	TurnStats     *TurnFooterStats
	ThinkingLive  bool
	HasTail       bool           // 将运行行/续写槽直接嵌在当前末尾内容行底部，确保 ui.List.glideToEnd 跟踪本行增长
	TurnMessages  []*ChatMessage // 供末尾状态槽计算运行行与暂停/失败续写状态
	LastReplyMsg  *ChatMessage   // 供末尾状态槽追踪流式进度与失败/停止状态
	SessionActive bool
	Compaction    *session.CompactionRun
	FromModel     string
	ToModel       string
}

type ModelSwitchConfirmState struct {
	SessionID string
	ModelIdx  int
	ModelID   string
	ModelName string
}

// CloseThinkingTimer 在思考阶段结束时固化耗时毫秒数，防止后续阶段继续累加。
func CloseThinkingTimer(msg *ChatMessage) {
	if msg != nil && !msg.ThinkingStartedAt.IsZero() && msg.ThinkingDurationMs == 0 {
		msg.ThinkingDurationMs = max(int64(1), time.Since(msg.ThinkingStartedAt).Milliseconds())
	}
}

// ExtractFileAttachmentRefs 从待发送附件列表中去重提取非图片本地文件元数据，供落盘与环境卡片展示。
func ExtractFileAttachmentRefs(atts []PendingAttachment) []llm.FileAttachment {
	if len(atts) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(atts))
	var refs []llm.FileAttachment
	for _, att := range atts {
		if att.IsImage {
			continue
		}
		p := strings.TrimSpace(att.SourcePath)
		if p == "" {
			continue
		}
		p = filepath.Clean(p)
		if _, dup := seen[p]; dup {
			continue
		}
		seen[p] = struct{}{}
		name := strings.TrimSpace(att.Name)
		if name == "" {
			name = filepath.Base(p)
		}
		refs = append(refs, llm.FileAttachment{
			Name: name, Path: p, Kind: string(att.Kind), MediaType: att.MediaType,
			Truncated: att.Truncated, TotalChars: att.TotalChars, Bodiless: att.Bodiless, ImageOnly: att.ImageOnly,
		})
	}
	return refs
}
