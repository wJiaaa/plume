// context_inventory.go 定义上下文窗口用量明细与实际请求上下文清单的 UI 层只读诊断投影结构。
package diagnostics

import (
	"plume/internal/core/agent"
	"plume/internal/core/session"
)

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

// ContextManifestSegment 描述实际发往模型的单个上下文语义段及其估算 Token 占用。
type ContextManifestSegment struct {
	ID         string
	Layer      string
	Category   string
	Origin     string
	TrustLevel string
	Tokens     int
	Chars      int
	Trimmed    bool
}

// ContextManifestInfo 是「实际请求上下文清单」在主线程 UI 层的只读投影，隔离 overlays 与 core/agent 依赖。
type ContextManifestInfo struct {
	SessionID             string
	TurnID                string
	StepIndex             int
	Epoch                 uint64
	PersonaPresetID       string
	PersonaCustom         bool
	RoleID                string
	RoleOrigin            string
	RolePluginID          string
	PersonaPolicy         string
	MemoryAccess          string
	ControlKind           string
	EffectiveReadOnly     bool
	ReadOnlyReasons       []string
	IsolatedContext       bool
	Segments              []ContextManifestSegment
	DirectToolCount       int
	DeferredToolCount     int
	TrimmedSegmentIDs     []string
	LastRebuildCause      session.CacheAttributionCause
	LastDivergedSegmentID string
	LastDivergedCategory  session.SegmentCategory
	LastCacheMetricsAvail bool
	UpdatedAt             int64
}

// ContextManifestFromAgent 将核心层只读上下文清单快照转换为 UI 投影结构。
func ContextManifestFromAgent(snap agent.ContextManifestSnapshot) ContextManifestInfo {
	segs := make([]ContextManifestSegment, len(snap.Segments))
	for i, seg := range snap.Segments {
		segs[i] = ContextManifestSegment{
			ID:         seg.ID,
			Layer:      seg.Layer,
			Category:   seg.Category,
			Origin:     seg.Origin,
			TrustLevel: seg.TrustLevel,
			Tokens:     seg.Tokens,
			Chars:      seg.Chars,
			Trimmed:    seg.Trimmed,
		}
	}
	return ContextManifestInfo{
		SessionID:             snap.SessionID,
		TurnID:                snap.TurnID,
		StepIndex:             snap.StepIndex,
		Epoch:                 snap.Epoch,
		PersonaPresetID:       snap.PersonaPresetID,
		PersonaCustom:         snap.PersonaCustom,
		RoleID:                snap.RoleID,
		RoleOrigin:            snap.RoleOrigin,
		RolePluginID:          snap.RolePluginID,
		PersonaPolicy:         snap.PersonaPolicy,
		MemoryAccess:          snap.MemoryAccess,
		ControlKind:           string(snap.ControlKind),
		EffectiveReadOnly:     snap.EffectiveReadOnly,
		ReadOnlyReasons:       append([]string(nil), snap.ReadOnlyReasons...),
		IsolatedContext:       snap.IsolatedContext,
		Segments:              segs,
		DirectToolCount:       snap.DirectToolCount,
		DeferredToolCount:     snap.DeferredToolCount,
		TrimmedSegmentIDs:     append([]string(nil), snap.TrimmedSegmentIDs...),
		LastRebuildCause:      snap.LastRebuildCause,
		LastDivergedSegmentID: snap.LastDivergedSegmentID,
		LastDivergedCategory:  snap.LastDivergedCategory,
		LastCacheMetricsAvail: snap.LastCacheMetricsAvail,
		UpdatedAt:             snap.UpdatedAt,
	}
}
