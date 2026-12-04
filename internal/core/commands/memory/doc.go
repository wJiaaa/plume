// Package memory 实现 Plume Phase 6（P6-05）用户与项目双源长期记忆系统：
//   - 用户全局记忆与按主仓路径归属（自动识别 Git worktree 归属主仓）的项目双源记忆（learned.md + MEMORY.md）；
//   - 3 个独立开关（用户记忆 / 项目记忆 / 空闲自动总结），关闭项目记忆时隐藏 learn 工具；
//   - 会话级记忆快照冻结、最后进入提示词时间追踪与带确认保护的删除/清空；
//   - `learn` 工具核心引擎（防重追加/更新、密钥与路径脱敏、体积约束、仅真实变更返回提示）；
//   - 空闲 5 分钟自动脱敏总结引擎（12h–30d 窗口、每日每项目最多 1 次、剔除工具结果并经 redact.Text 脱敏、
//     截断/超长保留旧记忆策略与可注入 Clock / Summarizer 接口）。
//
// 本包属于 L1 核心领域包：零 GUI 依赖、零 cgo。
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
)
