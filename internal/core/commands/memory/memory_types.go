// memory_types.go 定义长期记忆系统的配置开关、用户与项目双源模型、冻结快照、
// 后台自动总结会话接口与回调通知结构。
package memory

import (
	"context"
	"time"
)

// Clock 抽象时间源，测试中可注入可控时钟以瞬时确定性验证 5 分钟空闲与 12h–30d 窗口。
type Clock func() time.Time

// Settings 表示长期记忆系统的 3 个独立开关与可选记忆整理模型配置。
type Settings struct {
	UserEnabled          bool   `json:"userEnabled"`
	ProjectEnabled       bool   `json:"projectEnabled"`
	AutoSummarizeEnabled bool   `json:"autoSummarizeEnabled"` // 对齐旧版：后台总结默认关
	SummarizeModel       string `json:"summarizeModel,omitempty"`
}

// DefaultSettings 返回默认开关状态（用户记忆开、项目记忆开、后台自动总结默认关）。
func DefaultSettings() Settings {
	return Settings{
		UserEnabled:          true,
		ProjectEnabled:       true,
		AutoSummarizeEnabled: false,
	}
}

// UserEntry 表示一条随用户走、在设置页手动添加的全局个人记忆。
type UserEntry struct {
	ID             string `json:"id"`
	Content        string `json:"content"`
	CreatedAt      int64  `json:"createdAt"`
	UpdatedAt      int64  `json:"updatedAt"`
	LastPromptedAt int64  `json:"lastPromptedAt,omitempty"`
}

// LearnedEntry 表示项目 `learned.md` 中由 `learn` 工具或手工记录的一条教训/约定。
type LearnedEntry struct {
	Index          int    `json:"index"`
	Content        string `json:"content"`
	LastPromptedAt int64  `json:"lastPromptedAt,omitempty"`
}

// ProjectMeta 记录单个主仓项目的记忆元数据与每日自动总结记录。
// 三个 Prompted 字段由旧版本写入，现在只读不写；使用时间统一记在 prompted.json。
type ProjectMeta struct {
	CanonicalPath         string           `json:"canonicalPath"`
	LearnedLastPromptedAt int64            `json:"learnedLastPromptedAt,omitempty"`
	LearnedEntryPrompted  map[string]int64 `json:"learnedEntryPrompted,omitempty"`
	SummaryLastPromptedAt int64            `json:"summaryLastPromptedAt,omitempty"`
	LastSummarizedDay     string           `json:"lastSummarizedDay,omitempty"` // YYYY-MM-DD（本地日历日）
	LastSummarizedAt      int64            `json:"lastSummarizedAt,omitempty"`
	SummarizedSessionIDs  []string         `json:"summarizedSessionIds,omitempty"`
}

// ProjectMemory 汇总一个项目（主仓归属）下的双源记忆文件现状，供 UI 查看与管理。
type ProjectMemory struct {
	CanonicalPath         string
	StorageDir            string
	LearnedPath           string
	SummaryPath           string
	LearnedRaw            string
	LearnedEntries        []LearnedEntry
	SummaryRaw            string
	LearnedLastPromptedAt int64
	SummaryLastPromptedAt int64
	LastSummarizedDay     string
	LastSummarizedAt      int64
}

// MemoryFileRef 描述参与本轮系统提示词的单份记忆文件，供上下文用量「记忆文件」查看与点击打开。
type MemoryFileRef struct {
	Kind           string // "user" | "learned" | "summary"
	Path           string
	Chars          int
	LastPromptedAt int64
}

// SessionSnapshot 保存单个会话在首轮冻结的记忆内容与关联文件元数据。
type SessionSnapshot struct {
	SessionID        string
	CanonicalProject string
	FrozenAt         int64
	UserEntries      []UserEntry
	UserFilePath     string
	LearnedRaw       string
	LearnedPath      string
	SummaryRaw       string
	SummaryPath      string
	Files            []MemoryFileRef
}

// IsEmpty 报告冻结快照中是否没有任何生效记忆文本。
func (s SessionSnapshot) IsEmpty() bool {
	return len(s.UserEntries) == 0 && s.LearnedRaw == "" && s.SummaryRaw == ""
}

// TranscriptBlock 表示一条对话消息中的单个内容块（自动总结仅保留纯文本块，严格剔除工具与思考块）。
type TranscriptBlock struct {
	Type string // "text" | "tool_use" | "tool_result" | "thinking" | "image"
	Text string
}

// TranscriptMessage 表示会话历史中的一条消息。
type TranscriptMessage struct {
	Role      string // "user" | "assistant"
	Synthetic bool
	Blocks    []TranscriptBlock
}

// EndedSession 描述一条已结束会话的摘要与正文，供后台自动总结筛选。
type EndedSession struct {
	ID              string
	CWD             string
	SkipAutoSummary bool
	IsRunning       bool
	EndedAt         time.Time
	Messages        []TranscriptMessage

	// LoadMessages 可选：到了要总结时才读对话正文。列会话时不读，因为绝大多数会话根本轮不到总结。
	LoadMessages func(ctx context.Context) ([]TranscriptMessage, error)
}

// SessionSource 抽象读取项目历史已结束会话的只读数据源（壳层接入 session.Store）。
type SessionSource interface {
	ListEndedSessions(ctx context.Context) ([]EndedSession, error)
}

// SummarizeRequest 为调用独立记忆整理模型或默认模型整理项目记忆时的输入负载。
type SummarizeRequest struct {
	CanonicalProject string
	Model            string
	ExistingMemory   string // 现有 MEMORY.md 内容，供增量合并
	LearnedMemory    string // 现有 learned.md 内容，避免重复提炼
	Transcripts      string // 已剔除工具结果并经 redact.Text 全量脱敏的对话材料
	SessionIDs       []string
}

// SummarizeResult 表示模型返回的整理结果。
type SummarizeResult struct {
	Content    string
	Truncated  bool // 输出因 token 上限被截断时必须置 true，引擎将保留旧 MEMORY.md
	Incomplete bool // 请求中断/未完整结束时置 true，引擎将保留旧 MEMORY.md
}

// Summarizer 抽象用于自动总结的纯 Go 模型调用接口（测试中可直接 mock）。
type Summarizer interface {
	Summarize(ctx context.Context, req SummarizeRequest) (SummarizeResult, error)
}

// UpdateNotice 表示后台自动总结真实写入新内容后的通知载荷。
type UpdateNotice struct {
	CanonicalProject string
	SummaryPath      string
	LatestSessionID  string
	SummarizedCount  int
	WrittenAt        time.Time
	Trimmed          bool
}
