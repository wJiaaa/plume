// context_inventory.go 定义上下文窗口用量明细的 UI 层只读诊断投影结构。
package diagnostics

import "plume/internal/core/session"

// ContextSegment 表示上下文窗口统计条中的单个分段及其 token 计数。
type ContextSegment struct {
	Key    string
	Tokens int
}

// ContextUsageInfo 描述当前会话最近一次回复的上下文窗口占比、各项 Token 读数与多色分段明细。
type ContextUsageInfo struct {
	UsedTokens      int
	WindowTotal     int
	Ratio           float64
	Measured        bool
	CompactionCount int
	Input           int
	Output          int
	CacheRead       int
	CacheWrite      int
	Segments        []ContextSegment
	MemoryFiles     []session.MemoryFileToken
}
