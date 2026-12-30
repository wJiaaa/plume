// items.go 定义对话流虚拟列表渲染项 TranscriptItem、行类型枚举与回合/工具组缓存元数据。
package transcript

import (
	"slices"
	"time"

	"plume/internal/core/session"
	"plume/internal/ui/engines/markdown"
)

// TranscriptItemKind 标识对话流虚拟列表中单条渲染行的语义种类。
type TranscriptItemKind int

const (
	// ItemUser 表示用户消息气泡行。
	ItemUser TranscriptItemKind = iota
	// ItemThinking 表示独立思考过程块行。
	ItemThinking
	// ItemToolGroup 表示聚合工具调用组行。
	ItemToolGroup
	// ItemRetry 表示请求波动重试状态行。
	ItemRetry
	// ItemReply 表示助手正文回复行（完整或拆块）。
	ItemReply
	// ItemFooter 为单回合统一回复操作页脚（位于正文/工具、状态胶囊与文件交付卡之后）。
	ItemFooter
	// ItemDelivery 为最末已完成回合的文件交付卡。
	ItemDelivery
	// ItemPlanApproval 表示计划审批卡行。
	ItemPlanApproval
	// ItemTodoCard 表示任务清单卡行。
	ItemTodoCard
	// ItemConversationCard 表示对话交互卡行。
	ItemConversationCard
	// ItemTail 表示运行态或暂停/失败续写尾槽行。
	ItemTail
	// ItemInlineRequest 为主对话消息流底部内联承载当前会话审批/提问/计划/MCP 表单请求的稳定行。
	ItemInlineRequest
	// ItemAgentStatus 为主会话对话流上下文尾部的独立稳定状态行（Key 仅绑定 sessionKey）。
	ItemAgentStatus
	// ItemCompaction 表示上下文压缩状态行。
	ItemCompaction
	// ItemModelSwitch 表示会话内切换模型分隔提示行。
	ItemModelSwitch
	// ItemSlack 为贴底收起时的虚拟垫底行，避免把 List 最小高度撑破视口。
	ItemSlack
	// ItemAnchoredTurn 将新发送后的活跃回合包成单一最小高行，使流式未满屏期间行高恒定、满屏后原生交还 FollowEnd。
	ItemAnchoredTurn
)

// TranscriptItem 描述对话流虚拟列表中的单条渲染行数据快照（支持值判等以避免 ui.List 无效重建）。
type TranscriptItem struct {
	Kind          TranscriptItemKind
	Key           string
	TopGap        float32
	Turn          int
	RoundIdx      int
	Msg           *ChatMessage
	ReplyDoc      *markdown.PreparedDocument
	ReplyChunkIdx int
	IsLastUser    bool
	ShowTimeSep   bool
	GroupKey      string
	GroupMembers  []ToolGroupMember
	IsTurnTail    bool
	IsLastRound   bool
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

// 对话流重算会复制压缩快照，按地址判等会让内容未变的压缩行重新挂载。
func compactionSnapshotsEqual(a, b *session.CompactionRun) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func (a TranscriptItem) equalIdentityAndHead(b TranscriptItem) bool {
	return a.Kind == b.Kind &&
		a.Key == b.Key &&
		a.TopGap == b.TopGap &&
		a.Turn == b.Turn &&
		a.RoundIdx == b.RoundIdx &&
		a.Msg == b.Msg &&
		a.ReplyDoc == b.ReplyDoc &&
		a.ReplyChunkIdx == b.ReplyChunkIdx &&
		a.IsLastUser == b.IsLastUser &&
		a.ShowTimeSep == b.ShowTimeSep &&
		a.GroupKey == b.GroupKey
}

// Equal 按值比较两条对话流渲染项，供 MyGo beta.16+ 的 ui.List/ui.For 直接判等，避免退化为 reflect.DeepEqual。
func (a TranscriptItem) Equal(b TranscriptItem) bool {
	if !a.equalIdentityAndHead(b) {
		return false
	}
	return a.IsTurnTail == b.IsTurnTail &&
		a.IsLastRound == b.IsLastRound &&
		a.TurnStats == b.TurnStats &&
		a.ThinkingLive == b.ThinkingLive &&
		a.HasTail == b.HasTail &&
		a.LastReplyMsg == b.LastReplyMsg &&
		a.SessionActive == b.SessionActive &&
		compactionSnapshotsEqual(a.Compaction, b.Compaction) &&
		a.FromModel == b.FromModel &&
		a.ToModel == b.ToModel &&
		slices.Equal(a.GroupMembers, b.GroupMembers) &&
		slices.Equal(a.TurnMessages, b.TurnMessages)
}

// TranscriptToolGroupMeta 保存剥离后工具组行对应的只读成员快照，供转录列表缓存直接复用。
type TranscriptToolGroupMeta struct {
	Members  []ToolGroupMember
	TailLive bool
}

// TranscriptTailMeta 保存对话流末尾运行/续写尾槽的只读元数据快照。
type TranscriptTailMeta struct {
	TurnMsgs  []*ChatMessage
	LastReply *ChatMessage
	Running   bool
}

// TranscriptRoundCacheEntry 缓存单个已结算历史回合的渲染条目与跨轮衔接状态，避免尾轮工具变更时全量重算。
type TranscriptRoundCacheEntry struct {
	Sig         uint64
	EndTime     time.Time
	EndModel    string
	EmittedRuns []int
	Items       []TranscriptItem
}
