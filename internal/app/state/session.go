// session.go 定义会话视图 SessionView、聊天消息 ChatMessage、草稿、重试与转录项视图模型。
package state

import (
	"context"
	"fmt"
	"github.com/egoist/mygo/ui"
	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/core/agent"
	"plume/internal/core/llm"
	"plume/internal/core/providers/magpie"
	"plume/internal/core/session"
	"plume/internal/ui/engines/markdown"
	"slices"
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
	v.TranscriptViewport.RecordUnreadIfAway()
}

// TranscriptViewport 封装单视口列表滚动、跟底弹簧、问题导航与划词引用态，供主窗与独立窗隔离滚动。
type TranscriptViewport struct {
	ListEl             *ui.ListElement[TranscriptItem, string]
	ScrollState        *ui.ScrollState
	FollowFlow         TranscriptFollowFlow
	Returning          bool
	ReturnEndAt        time.Time
	ReturnGoal         float32
	HoldUntil          time.Time
	Slack              float32
	UnreadWhileAway    int
	QnavHovered        int
	QnavCenter         int
	QnavEngaged        bool
	QnavDismissed      bool
	QnavKeyboard       bool
	QnavLastCount      int
	SelQuote           SelectionQuoteState
	Window             kit.TranscriptWindow
	WindowTotalTurns   int
	WindowLeftBottom   bool
	PendingJumpMsgID   int
	PendingAnchorKey   string
	PendingScrollToEnd bool
	LastFadeViewH      float32
	WindowCacheValid   bool
	WindowCacheSig     uint64
	WindowCacheCount   int
	WindowCacheStart   int
	WindowCacheEnd     int
	WindowCacheTotal   int
	WindowCacheItems   []TranscriptItem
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
	ThinkingScroll     *ui.ScrollState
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
	InlineEditHandle ui.Element
	InlineEditFocus  bool
	// Images 存用户消息附带的图片块；FileRefs 存本地文件附件来源路径。
	Images   []llm.Content
	FileRefs []llm.FileAttachment
	// ToolCalls 存这一步助手调用的工具和配对结果；ToolImages 存工具结果图片；ToolsExpanded 保留向后兼容。
	ToolCalls     []*ToolCallEntry
	ToolImages    []llm.Content
	ToolsExpanded bool
	// FileChanges 存本轮外部执行引擎观测到的回合级文件变更快照，独立于 ToolCalls。
	FileChanges *llm.FileChangeRef
	// done 为假时回复还在流，用 markdown.Stream 画；Stream 承载单条消息的高频流式信号。
	Done   bool
	Stream *kit.StreamSignals
	// pace 是这条回复每个字的放出时间线（对齐旧 Plume stream-pace.ts），换会话、重挂后接着原时间线演。
	Pace *anim.StreamPace
	// streamed 标记回复经历过流式输出；replyRevealedOnce 在末尾完全淡入后置真，
	// 随后长回复自动切为块级虚拟化行，不影响流式释字与追高动效。
	Streamed          bool
	RevealedPrefix    int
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
	// Feedback 记录用户对助手回答的轻量反馈（0=无，1=赞，-1=踩）。
	Feedback int

	// runStartedAt 供运行行按视图时钟 c.Now 计本轮耗时（历史与单测可直接预设）。
	RunStartedAt time.Time
	// progressAt 记录本条流式消息最近一次收到文本或思考增量的时间，供文件签 300ms 停等窗使用。
	ProgressAt time.Time
	// M2 协作扩展元数据（普通人类/助手消息均保持零值）。
	Origin     string
	FromPlugin string
	AnsweredBy string
	Delivery   *session.RecordDeliveryMeta
	Peer       *session.RecordPeerMeta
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

// SessionDraft 保存某个会话输入框里未发出的草稿状态，切换会话不丢。
type SessionDraft struct {
	Text        string
	Attachments []PendingAttachment
	Quotes      []DraftQuote
}

func (draft SessionDraft) clone() SessionDraft {
	draft.Attachments = slices.Clone(draft.Attachments)
	draft.Quotes = slices.Clone(draft.Quotes)
	return draft
}

// SelectDraftProject 切换新对话项目；留在空白页时先按旧项目保存，再按新项目恢复。
func (a *App) SelectDraftProject(projectID string) {
	if a.Prefs.SelectedProjectID == projectID {
		return
	}
	if a.CurrentID != "" {
		a.Prefs.SelectedProjectID = projectID
		return
	}
	active := a.ActivePane()
	a.SavePaneDraft(active)
	a.Prefs.SelectedProjectID = projectID
	active.BumpSessionEpoch()
	a.RestorePaneDraft(active)
	a.Signals.Notify(kit.DomainComposer, kit.DomainSidebar, kit.DomainChat)
}

// DraftTarget 固定草稿所属的会话或项目空白页，异步回调不再依赖当前选择。
type DraftTarget struct {
	SessionID string
	projectID string
}

// DraftTarget 将空会话 ID 绑定到当前项目，非空 ID 与项目无关。
func (a *App) DraftTarget(sessionID string) DraftTarget {
	if sessionID == "" {
		return DraftTarget{projectID: a.Prefs.SelectedProjectID}
	}
	return DraftTarget{SessionID: sessionID}
}

// SaveSessionDraft 保存指定会话或当前项目空白页的快照。
func (a *App) SaveSessionDraft(sessionID string, draft SessionDraft) {
	a.SaveDraft(a.DraftTarget(sessionID), draft)
}

// SaveDraft 保存已定位目标的独立快照，空草稿释放对应的存储槽。
func (a *App) SaveDraft(target DraftTarget, draft SessionDraft) {
	if draft.Text == "" && len(draft.Attachments) == 0 && len(draft.Quotes) == 0 {
		delete(a.drafts, target)
		return
	}
	if a.drafts == nil {
		a.drafts = make(map[DraftTarget]SessionDraft)
	}
	a.drafts[target] = draft.clone()
}

// SavedSessionDraft 返回上次保存的草稿，供窗格重新绑定时恢复。
func (a *App) SavedSessionDraft(sessionID string) SessionDraft {
	return a.SavedDraft(a.DraftTarget(sessionID))
}

// SavedDraft 返回已定位目标的独立快照。
func (a *App) SavedDraft(target DraftTarget) SessionDraft {
	return a.drafts[target].clone()
}

// SavedDraftCount 返回已保存的草稿数，供侧栏缓存使用。
func (a *App) SavedDraftCount() int {
	return len(a.drafts)
}

// SavePaneDraft 在窗格重新绑定前保存正在编辑的内容。
func (a *App) SavePaneDraft(target *ChatPane) {
	composer := target.EnsureComposer()
	a.SaveSessionDraft(target.SessionID, SessionDraft{Text: composer.Input, Attachments: composer.Attachments, Quotes: composer.Quotes})
}

// RestorePaneDraft 恢复窗格绑定的会话，丢弃上一会话尚未消费的编辑器指令。
func (a *App) RestorePaneDraft(target *ChatPane) {
	draft := a.SavedSessionDraft(target.SessionID)
	composer := target.EnsureComposer()
	composer.InputHistoryCursor = -1
	composer.InputHistoryBackup = ""
	composer.QuotePreviewID = ""
	composer.AttachmentChips.Reset()
	composer.QuoteChips.Reset()
	composer.PendingDraft = ""
	composer.PendingDraftSet = false
	composer.PendingDraftFromPopout = false
	composer.PendingDraftFromMain = false
	composer.PendingFocusEnd = false
	composer.Input = draft.Text
	composer.Attachments = draft.Attachments
	composer.Quotes = draft.Quotes
}

// MainDraftPane 定位主窗口内的编辑窗格；空白页仅匹配当前空白窗格。
func (a *App) MainDraftPane(sessionID string) *ChatPane {
	if active := a.ActivePane(); active.SessionID == sessionID {
		return active
	}
	if sessionID == "" {
		return nil
	}
	if target := a.Composer.Panes.PaneForSession(sessionID); target != nil {
		return target
	}
	for _, child := range a.Composer.VisibleChildPanes {
		if child != nil && child.SessionID == sessionID {
			return child
		}
	}
	return nil
}

// DraftPane 让读取与追加使用同一编辑源，主窗不可见时才取独立窗。
func (a *App) DraftPane(target DraftTarget) *ChatPane {
	if target != a.DraftTarget(target.SessionID) {
		return nil
	}
	if main := a.MainDraftPane(target.SessionID); main != nil {
		return main
	}
	if window := a.Panels.SessionWindows[target.SessionID]; window != nil && !window.Closing {
		return window.EnsurePane()
	}
	return nil
}

// SnapshotSessionDraft 优先读取正在编辑的窗格，否则读取已保存的快照。
func (a *App) SnapshotSessionDraft(sessionID string) SessionDraft {
	target := a.DraftTarget(sessionID)
	editor := a.DraftPane(target)
	if editor == nil {
		return a.SavedDraft(target)
	}
	composer := editor.EnsureComposer()
	return SessionDraft{Text: composer.Input, Attachments: composer.Attachments, Quotes: composer.Quotes}.clone()
}

// UpdateSessionDraft 提交定向写入，同步快照、主窗和独立窗后再通知，不切换焦点。
func (a *App) UpdateSessionDraft(sessionID string, draft SessionDraft) {
	a.SaveSessionDraft(sessionID, draft)
	if target := a.MainDraftPane(sessionID); target != nil {
		composer := target.EnsureComposer()
		composer.Input = draft.Text
		composer.PendingDraft = draft.Text
		composer.PendingDraftSet = true
		composer.PendingDraftFromPopout = false
		composer.PendingFocusEnd = true
		composer.Attachments = slices.Clone(draft.Attachments)
		composer.Quotes = slices.Clone(draft.Quotes)
	}
	a.Panels.SessionWindows[sessionID].SyncDraft(draft)
	a.Signals.Notify(kit.DomainComposer, kit.DomainSidebar)
}

// VisitDraftMediaPaths 在主线程收集所有草稿持有的媒体，避免后台回收仍在编辑的原图。
func (a *App) VisitDraftMediaPaths(visit func(string)) {
	collect := func(attachments []PendingAttachment) {
		for _, attachment := range attachments {
			if attachment.MediaPath != "" {
				visit(attachment.MediaPath)
			}
		}
	}
	for _, draft := range a.drafts {
		collect(draft.Attachments)
	}
	for _, target := range a.VisiblePanes() {
		collect(target.EnsureComposer().Attachments)
	}
	for _, child := range a.Composer.VisibleChildPanes {
		if child != nil {
			collect(child.EnsureComposer().Attachments)
		}
	}
	for _, window := range a.Panels.SessionWindows {
		if window != nil && !window.Closing && window.Pane != nil {
			collect(window.Pane.EnsureComposer().Attachments)
		}
	}
}

// DraftQuotesEqual 按顺序比较两份草稿引用切片的语义内容（Id、Text、From）是否完全一致。
// 仅比较草稿持久化与跨窗同步关心的业务字段，刻意忽略运行期 UI 句柄 Handle 与待插入标记 PendingInsert；
// nil 切片与长度为 0 的空切片均表示无引用，视为相等。
func DraftQuotesEqual(a, b []DraftQuote) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].Id != b[i].Id || a[i].Text != b[i].Text || a[i].From != b[i].From {
			return false
		}
	}
	return true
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
	CompactionRuns     []session.CompactionRun
	Compacting         bool
	ContextEstimate    *session.ContextEstimate
	ContextMemExpanded bool

	TranscriptViewport
	GroupExpanded      map[string]bool
	QueueDragID        string
	QueueDragFrom      int
	QueueDragTo        int
	QueueDragStartY    float32
	QueueDragDeltaY    float32
	QueueDragging      bool
	ActiveToolStep     string
	LastToolName       string
	LastToolSummary    string
	LastToolFinishedAt time.Time
	TurnRun            TurnRunMetrics
	PermOverride       agent.PermissionMode
	TouchedFiles       map[string]bool
	// transcriptCache / RoundWeights 按轻量签名缓存虚拟列表与回合权重，避免每帧全量扫描。
	TranscriptCacheValid bool
	TranscriptCacheSig   uint64
	TranscriptCacheCount int
	TranscriptCacheItems []TranscriptItem
	RoundWeights         struct {
		Valid  bool
		Sig    uint64
		Count  int
		Values []int
	}
	NativeUI     SessionNativeUIStates
	TurnVersions map[int]*TurnVersionHistory
}

// TurnVersionHistory 保存单回合通过重新生成产生的多版本助手回复快照与当前激活版本下标。
type TurnVersionHistory struct {
	Versions [][]*ChatMessage
	Active   int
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
	ItemTodoCard
	ItemConversationCard
	ItemTail
	// ItemAgentStatus 为主会话对话流上下文尾部的独立稳定状态行（Key 仅绑定 sessionKey）。
	ItemAgentStatus
	ItemCompaction
	ItemModelSwitch
	// ItemSlack 为贴底收起时的虚拟垫底行，避免把 List 最小高度撑破视口。
	ItemSlack
	ItemShowEarlier
	ItemShowLater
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
	Kind              TranscriptItemKind
	Key               string
	TopGap            float32
	Turn              int
	RoundIdx          int
	WindowHiddenCount int
	WindowStepCount   int
	Msg               *ChatMessage
	ReplyDoc          *markdown.PreparedDocument
	ReplyChunkIdx     int
	IsLastUser        bool
	ShowTimeSep       bool
	GroupKey          string
	GroupMembers      []ToolGroupMember
	ShowActions       bool
	IsTurnTail        bool
	IsLastRound       bool
	UserSeq           int
	TurnStats         *TurnFooterStats
	ThinkingLive      bool
	HasTail           bool           // 将运行行/续写槽直接嵌在当前末尾内容行底部，确保 ui.List.glideToEnd 跟踪本行增长
	TurnMessages      []*ChatMessage // 供末尾状态槽计算运行行与暂停/失败续写状态
	LastReplyMsg      *ChatMessage   // 供末尾状态槽追踪流式进度与失败/停止状态
	SessionActive     bool
	Compaction        *session.CompactionRun
	FromModel         string
	ToModel           string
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
