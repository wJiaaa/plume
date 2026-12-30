// context_manifest.go 定义「实际请求上下文清单」只读快照（ContextManifestSnapshot）、
// 已受理主对话前缀快照（AcceptedPrefixSnapshot）及对应构造与深拷贝辅助。
package agent

import (
	"slices"
	"strings"
	"time"

	"plume/internal/core/agent/compaction"
	"plume/internal/core/agent/prompt"
	"plume/internal/core/llm"
	"plume/internal/core/session"
)

// ContextManifestSegment 描述实际发往模型的单个语义段及其估算 Token/字符占用。
type ContextManifestSegment struct {
	ID         string `json:"id"`
	Layer      string `json:"layer"`
	Category   string `json:"category,omitempty"`
	Origin     string `json:"origin,omitempty"`
	TrustLevel string `json:"trustLevel,omitempty"`
	Tokens     int    `json:"tokens"`
	Chars      int    `json:"chars"`
	Trimmed    bool   `json:"trimmed,omitempty"`
}

// ContextManifestSnapshot 汇总指定会话最近一次实际编译请求的完整透明上下文清单，供前端环境与上下文弹层展示。
type ContextManifestSnapshot struct {
	SessionID             string                        `json:"sessionId"`
	TurnID                string                        `json:"turnId,omitempty"`
	StepIndex             int                           `json:"stepIndex,omitempty"`
	Epoch                 uint64                        `json:"epoch,omitempty"`
	PersonaPresetID       string                        `json:"personaPresetId,omitempty"`
	PersonaCustom         bool                          `json:"personaCustom,omitempty"`
	RoleID                string                        `json:"roleId,omitempty"`
	RoleOrigin            string                        `json:"roleOrigin,omitempty"`
	RolePluginID          string                        `json:"rolePluginId,omitempty"`
	PersonaPolicy         string                        `json:"personaPolicy,omitempty"`
	MemoryAccess          string                        `json:"memoryAccess,omitempty"`
	ControlKind           ControlKind                   `json:"controlKind,omitempty"`
	EffectiveReadOnly     bool                          `json:"effectiveReadOnly,omitempty"`
	ReadOnlyReasons       []string                      `json:"readOnlyReasons,omitempty"`
	IsolatedContext       bool                          `json:"isolatedContext,omitempty"`
	PromptRewriters       []string                      `json:"promptRewriters,omitempty"`
	Segments              []ContextManifestSegment      `json:"segments,omitempty"`
	DirectToolCount       int                           `json:"directToolCount"`
	DeferredToolCount     int                           `json:"deferredToolCount"`
	TrimmedSegmentIDs     []string                      `json:"trimmedSegmentIds,omitempty"`
	LastRebuildCause      session.CacheAttributionCause `json:"lastRebuildCause,omitempty"`
	LastDivergedSegmentID string                        `json:"lastDivergedSegmentId,omitempty"`
	LastDivergedCategory  session.SegmentCategory       `json:"lastDivergedCategory,omitempty"`
	LastCacheMetricsAvail bool                          `json:"lastCacheMetricsAvailable,omitempty"`
	UpdatedAt             int64                         `json:"updatedAt,omitempty"`
}

// BuildContextManifest 从单步权威 ExecutionState、ContextPlan、延迟工具数与最近缓存归因组装只读上下文清单快照。
func BuildContextManifest(
	state ExecutionState,
	plan prompt.ContextPlan,
	directToolCount int,
	deferredToolCount int,
	lastAttr *session.TraceCacheAttribution,
	now time.Time,
) ContextManifestSnapshot {
	if now.IsZero() {
		now = time.Now()
	}
	trimmedSet := make(map[string]bool, len(plan.TrimmedIDs))
	for _, id := range plan.TrimmedIDs {
		trimmedSet[id] = true
	}

	segs := make([]ContextManifestSegment, 0, len(plan.PrefixSegments)+len(plan.EventSegments)+1)
	var rewriters []string
	seenRewriter := make(map[string]struct{})
	for _, seg := range plan.PrefixSegments {
		text := seg.RenderedText
		if text == "" {
			text = seg.RawText
		}
		if strings.HasPrefix(seg.Source.ID, "prompt_rewrite:") {
			if pid := strings.TrimSpace(seg.Prov.PluginID); pid != "" {
				if _, dup := seenRewriter[pid]; !dup {
					seenRewriter[pid] = struct{}{}
					rewriters = append(rewriters, pid)
				}
			}
		}
		segs = append(segs, ContextManifestSegment{
			ID:         seg.ID,
			Layer:      string(seg.Layer),
			Category:   seg.Category,
			Origin:     seg.Prov.Origin,
			TrustLevel: seg.Prov.TrustLevel,
			Tokens:     compaction.EstimateTextTokens(text),
			Chars:      len([]rune(text)),
			Trimmed:    trimmedSet[seg.ID],
		})
	}
	if histTokens, histChars := estimateHistorySlice(plan.History); histTokens > 0 {
		segs = append(segs, ContextManifestSegment{
			ID:         "history",
			Layer:      "H1_history",
			Category:   "history",
			Origin:     "user",
			TrustLevel: "authorized_instruction",
			Tokens:     histTokens,
			Chars:      histChars,
		})
	}
	for _, ev := range plan.EventSegments {
		text := ev.RenderedText
		if text == "" {
			text = ev.RawText
		}
		segs = append(segs, ContextManifestSegment{
			ID:         ev.ID,
			Layer:      string(ev.Layer),
			Category:   ev.Category,
			Origin:     ev.Prov.Origin,
			TrustLevel: ev.Prov.TrustLevel,
			Tokens:     compaction.EstimateTextTokens(text),
			Chars:      len([]rune(text)),
		})
	}

	snap := ContextManifestSnapshot{
		SessionID:         state.SessionID,
		TurnID:            state.TurnID,
		StepIndex:         state.StepIndex,
		Epoch:             state.Version.Epoch,
		PersonaPresetID:   state.Persona.PresetID,
		PersonaCustom:     state.Persona.CustomOrOverridden,
		ControlKind:       state.Control.Kind,
		EffectiveReadOnly: state.Scope.EffectiveReadOnly(),
		ReadOnlyReasons:   activeReadOnlyReasons(state.Scope),
		IsolatedContext:   state.Scope.IsolatedContext,
		PromptRewriters:   rewriters,
		Segments:          segs,
		DirectToolCount:   max(0, directToolCount),
		DeferredToolCount: max(0, deferredToolCount),
		TrimmedSegmentIDs: slices.Clone(plan.TrimmedIDs),
		UpdatedAt:         now.UnixMilli(),
	}
	if state.Role != nil {
		snap.RoleID = state.Role.ID
		snap.RoleOrigin = state.Role.Origin
		snap.RolePluginID = state.Role.PluginID
		snap.PersonaPolicy = state.Role.PersonaPolicy
		snap.MemoryAccess = state.Role.MemoryAccess
	}
	if lastAttr != nil {
		snap.LastRebuildCause = lastAttr.Cause
		snap.LastDivergedSegmentID = lastAttr.FirstDivergedID
		snap.LastDivergedCategory = lastAttr.FirstDivergedCategory
		snap.LastCacheMetricsAvail = lastAttr.CacheMetricsAvailable
	}
	return snap
}

func activeReadOnlyReasons(sc ExecutionScope) []string {
	var reasons []string
	if sc.PlanReadOnly {
		reasons = append(reasons, "plan")
	}
	if sc.PolicyReadOnly {
		reasons = append(reasons, "policy")
	}
	if sc.IsolationReadOnly {
		reasons = append(reasons, "isolation")
	}
	if sc.InheritedReadOnly {
		reasons = append(reasons, "inherited")
	}
	return reasons
}

func estimateHistorySlice(msgs []llm.Message) (tokens, chars int) {
	for _, m := range msgs {
		if m.Synthetic && m.MidTurn {
			continue
		}
		for _, part := range m.Content {
			switch {
			case part.Text != "":
				tokens += compaction.EstimateTextTokens(part.Text)
				chars += len([]rune(part.Text))
			case part.Result != "":
				tokens += compaction.EstimateTextTokens(part.Result)
				chars += len([]rune(part.Result))
			case len(part.Input) > 0:
				s := strings.TrimSpace(string(part.Input))
				tokens += compaction.EstimateTextTokens(s)
				chars += len([]rune(s))
			}
		}
	}
	return tokens, chars
}

// AcceptedPrefixSnapshot 保存指定会话最近一次被模型真实受理的主对话编译前缀、直曝工具定义
// 及影响请求字节形态的线编码选项，供 L1 热缓存分叉压缩按字节同构复用，避免图片缺失或参数分歧击穿 Prompt Cache。
type AcceptedPrefixSnapshot struct {
	SessionID          string
	ProviderID         string
	ModelID            string
	Version            ContextVersion
	SystemSegments     []llm.SystemSegment
	DirectTools        []llm.ToolDefinition
	MediaDir           string
	Thinking           llm.ThinkingEffort
	ServiceTier        llm.ServiceTier
	SupportsThinking   *bool
	SupportsImages     *bool
	ThinkingOptions    []llm.ThinkingOption
	ResponsesImageMode string
	Route              string
}

func cloneAcceptedPrefixSnapshot(snap AcceptedPrefixSnapshot) AcceptedPrefixSnapshot {
	snap.SystemSegments = slices.Clone(snap.SystemSegments)
	snap.DirectTools = cloneToolDefinitions(snap.DirectTools)
	if snap.SupportsThinking != nil {
		v := *snap.SupportsThinking
		snap.SupportsThinking = &v
	}
	if snap.SupportsImages != nil {
		v := *snap.SupportsImages
		snap.SupportsImages = &v
	}
	snap.ThinkingOptions = slices.Clone(snap.ThinkingOptions)
	return snap
}

func cloneToolDefinitions(defs []llm.ToolDefinition) []llm.ToolDefinition {
	if len(defs) == 0 {
		return nil
	}
	out := make([]llm.ToolDefinition, len(defs))
	for i, d := range defs {
		out[i] = llm.ToolDefinition{
			Name:        d.Name,
			Description: d.Description,
			InputSchema: cloneSchemaMap(d.InputSchema),
		}
	}
	return out
}

func cloneSchemaMap(src map[string]any) map[string]any {
	if src == nil {
		return nil
	}
	out := make(map[string]any, len(src))
	for k, v := range src {
		out[k] = cloneSchemaValue(v)
	}
	return out
}

func cloneSchemaValue(v any) any {
	switch tv := v.(type) {
	case map[string]any:
		return cloneSchemaMap(tv)
	case []string:
		return slices.Clone(tv)
	case []any:
		out := make([]any, len(tv))
		for i := range tv {
			out[i] = cloneSchemaValue(tv[i])
		}
		return out
	default:
		return v
	}
}
