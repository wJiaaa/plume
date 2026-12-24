// memory_constants.go 定义长期记忆系统的空闲窗口/容量上限常量与核心哨兵错误。
package memory

import (
	"errors"
	"time"
)

const (
	// IdleThreshold 为触发后台自动总结所需的项目空闲时长（5 分钟）。
	IdleThreshold = 5 * time.Minute
	// SessionMinAge 为纳入自动总结的已结束会话最小年龄（12 小时前结束）。
	SessionMinAge = 12 * time.Hour
	// SessionMaxAge 为纳入自动总结的已结束会话最大年龄（30 天内结束）。
	SessionMaxAge = 30 * 24 * time.Hour

	// MaxLearnEntryRunes 为单条 learn 教训的最大字符（rune）数。
	MaxLearnEntryRunes = 500
	// MaxLearnEntries 为单个项目 learned.md 允许保存的最大条目数。
	MaxLearnEntries = 100
	// MaxLearnedFileBytes 为 learned.md 的最大字节数（32 KiB）。
	MaxLearnedFileBytes = 32 * 1024
	// MaxMemoryFileBytes 为 MEMORY.md 的最大字节数（32 KiB）。
	MaxMemoryFileBytes = 32 * 1024
	// MaxSummaryInputChars 为单次自动总结喂给模型的脱敏对话文本总预算。
	MaxSummaryInputChars = 48_000
	// LearnSummaryPreviewRunes 为转录里「学习 <前 40 字>」的截断长度。
	LearnSummaryPreviewRunes = 40
	// DefaultInlineThresholdBytes 为小体积记忆直接内联进 S3 的默认字节阈值（2 KiB，可供 E4 实验调优）。
	DefaultInlineThresholdBytes = 2048
	// DefaultThinIndexMaxBytes 为 S3 记忆薄索引的默认最大字节预算（4 KiB）。
	DefaultThinIndexMaxBytes = 4096
)

var (
	// ErrProjectMemoryDisabled 表示项目记忆开关已关闭，拒绝读写项目记忆与执行 learn 工具。
	ErrProjectMemoryDisabled = errors.New("memory: project memory is disabled")
	// ErrProjectRequired 表示该操作必须在已绑定项目的绝对路径下执行。
	ErrProjectRequired = errors.New("memory: project path is required")
	// ErrEmptyEntry 表示待写入的用户记忆或教训内容为空。
	ErrEmptyEntry = errors.New("memory: entry content is empty")
	// ErrEntryTooLong 表示单条教训超出最大长度限制。
	ErrEntryTooLong = errors.New("memory: entry exceeds maximum length")
	// ErrStorageLimitExceeded 表示 learned.md 超出最大条目或字节数上限。
	ErrStorageLimitExceeded = errors.New("memory: learned.md size or entry limit exceeded")
	// ErrConfirmationRequired 表示清空或删除记忆必须显式传入 confirmed=true。
	ErrConfirmationRequired = errors.New("memory: explicit confirmation is required")
	// ErrEntryNotFound 表示待删除或更新的记忆条目不存在。
	ErrEntryNotFound = errors.New("memory: entry not found")
	// ErrSummarizerMissing 表示未注入模型总结器实现。
	ErrSummarizerMissing = errors.New("memory: summarizer is not configured")
	// ErrWriteForbidden 表示当前会话处于隔离态、只读态或角色不具备 readwrite 记忆权限，禁止写入记忆。
	ErrWriteForbidden = errors.New("memory: write forbidden for session or role")
	// ErrOwnershipProtected 表示禁止低所有权写入方（如 learn 或后台自动整理）覆盖或删除用户明示条目。
	ErrOwnershipProtected = errors.New("memory: cannot overwrite or delete protected user-explicit entry")
	// ErrMemoryPaused 表示目标记忆作用域当前处于暂停状态，禁止写入。
	ErrMemoryPaused = errors.New("memory: scope is currently paused")
)
