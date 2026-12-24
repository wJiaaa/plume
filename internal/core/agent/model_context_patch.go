// model_context_patch.go 实现 v2.13 model.context 插件上下文补丁的命名空间隔离、单条/单插件预算限制、
// epoch->S3 与 turn/step->H2 生命周期路由以及三态 AllowTools 单向交集收紧，供内置 Harness 与外部引擎共享。
package agent

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"plume/internal/core/agent/prompt"
)

// ModelContextPatchState 维护单步多插件 model.context 补丁的累计状态：
// 仅按各自隔离命名空间（plugin/<namespace>/<key>）隔离读写，严禁跨插件或覆写内核段落。
type ModelContextPatchState struct {
	epochOrder []string
	epochByID  map[string]prompt.ExtraSegmentInput
	events     []prompt.EventInput
	allowed    map[string]struct{}
	hasLimit   bool
	toolNames  []string
	// pluginBytes 追踪单插件在当步的累计贡献字节数，防止单插件无界膨胀上下文。
	pluginBytes map[string]int
}

// NewModelContextPatchState 使用当前步初始可见工具名列表构造补丁累计器。
func NewModelContextPatchState(baseToolNames []string) *ModelContextPatchState {
	clean := make([]string, 0, len(baseToolNames))
	seen := make(map[string]struct{}, len(baseToolNames))
	for _, raw := range baseToolNames {
		name := strings.TrimSpace(raw)
		if name == "" {
			continue
		}
		if _, dup := seen[name]; dup {
			continue
		}
		seen[name] = struct{}{}
		clean = append(clean, name)
	}
	return &ModelContextPatchState{
		epochByID:   make(map[string]prompt.ExtraSegmentInput),
		allowed:     NormalizeToolNameSet(clean),
		toolNames:   clean,
		pluginBytes: make(map[string]int),
	}
}

// HookContextNamespace 返回钩子所属的稳定隔离命名空间（优先 PluginID，其次 Name）。
func HookContextNamespace(hk Hook) string {
	if pid := strings.TrimSpace(hk.PluginID); pid != "" {
		return pid
	}
	return strings.TrimSpace(hk.Name)
}

// CanonicalPluginContextKey 将插件相对键归一化到隔离命名空间 plugin/<namespace>/<key>；
// 拒绝空键、路径穿越或越界指向其他插件命名空间的键。
func CanonicalPluginContextKey(namespace, rawKey string) (string, bool) {
	ns := strings.TrimSpace(namespace)
	if ns == "" {
		return "", false
	}
	key := strings.TrimSpace(rawKey)
	if key == "" {
		return "", false
	}
	prefix := "plugin/" + ns + "/"
	if strings.HasPrefix(key, "plugin/") {
		if !strings.HasPrefix(key, prefix) {
			return "", false
		}
		key = strings.TrimPrefix(key, prefix)
	}
	key = strings.Trim(key, "/")
	if key == "" || strings.Contains(key, "..") || strings.ContainsAny(key, "\r\n\x00") {
		return "", false
	}
	return prefix + key, true
}

// OwnSections 返回仅属于该钩子自身命名空间的已生效 epoch 段落快照，绝不暴露内核、记忆或其他插件段落。
func (s *ModelContextPatchState) OwnSections(hk Hook) []prompt.Section {
	if s == nil {
		return nil
	}
	ns := HookContextNamespace(hk)
	if ns == "" {
		return nil
	}
	prefix := "plugin/" + ns + "/"
	var out []prompt.Section
	for _, id := range s.epochOrder {
		if !strings.HasPrefix(id, prefix) {
			continue
		}
		seg, ok := s.epochByID[id]
		if !ok {
			continue
		}
		out = append(out, prompt.Section{
			ID:       seg.ID,
			Category: seg.Category,
			Text:     seg.RawText,
			Files:    slices.Clone(seg.Files),
		})
	}
	return out
}

// ToolNames 返回经过前置钩子 AllowTools 单向收紧后的当前可见工具名切片副本。
func (s *ModelContextPatchState) ToolNames() []string {
	if s == nil {
		return nil
	}
	return slices.Clone(s.toolNames)
}

// Apply 按命名空间隔离、预算限制与生命周期路由应用单个钩子的 ModelContextResult 补丁。
func (s *ModelContextPatchState) Apply(hk Hook, res ModelContextResult, nowMs int64) {
	if s == nil {
		return
	}
	ns := HookContextNamespace(hk)
	origin := prompt.NormalizePluginOrigin(hk.Origin, ns)
	trust := prompt.EnforcePluginTrustLevel(origin, "untrusted_data")

	// 1. 先处理本命名空间内的 Remove（绝不影响内核或其他插件段落）。
	if ns != "" {
		for _, rawKey := range res.Remove {
			canonID, ok := CanonicalPluginContextKey(ns, rawKey)
			if !ok {
				continue
			}
			if prev, exists := s.epochByID[canonID]; exists {
				s.pluginBytes[ns] = max(0, s.pluginBytes[ns]-len(prev.RawText))
				delete(s.epochByID, canonID)
			}
		}
	}

	// 2. 处理本命名空间内的 Upsert，强制 8 KiB 单条与单插件总预算（外部 32 KiB，内置用户显式指令分块 96 KiB），并按 epoch / turn / step 分流。
	totalLimit := MaxPluginContextTotalBytes
	if origin == "builtin" {
		totalLimit = MaxBuiltinPluginContextTotalBytes
	}
	if ns != "" {
		for _, contrib := range res.Upsert {
			canonID, ok := CanonicalPluginContextKey(ns, contrib.Key)
			if !ok {
				continue
			}
			text := strings.TrimSpace(contrib.Text)
			if text == "" {
				continue
			}
			text = clampUTF8Bytes(text, MaxPluginContextContributionBytes)
			if text == "" {
				continue
			}
			lt := NormalizeContextLifetime(contrib.Lifetime)
			used := s.pluginBytes[ns]
			if lt == ContextLifetimeEpoch {
				if prev, exists := s.epochByID[canonID]; exists {
					used = max(0, used-len(prev.RawText))
				}
			}
			remain := totalLimit - used
			if remain <= 0 {
				continue
			}
			if len(text) > remain {
				text = clampUTF8Bytes(text, remain)
				if text == "" {
					continue
				}
			}
			s.pluginBytes[ns] = used + len(text)

			switch lt {
			case ContextLifetimeEpoch:
				if _, exists := s.epochByID[canonID]; !exists {
					s.epochOrder = append(s.epochOrder, canonID)
				}
				s.epochByID[canonID] = prompt.ExtraSegmentInput{
					ID:         canonID,
					Layer:      prompt.LayerKnowledgeIndex,
					Category:   cmp.Or(strings.TrimSpace(contrib.Category), "plugin"),
					Origin:     origin,
					PluginID:   ns,
					TrustLevel: trust,
					RawText:    text,
					Files:      slices.Clone(contrib.Files),
					Priority:   3,
				}
			case ContextLifetimeTurn, ContextLifetimeStep:
				// 已受理步骤的 turn/step 级 H2 事件一律落盘为 UI 隐藏 runtime_midturn，
				// 避免步级事件在 Step N+1 变成幽灵消息破坏前缀缓存；未受理失败步骤不会调用落盘提交。
				s.events = append(s.events, prompt.EventInput{
					ID:        fmt.Sprintf("event:%s", canonID),
					Kind:      "plugin_context",
					PluginID:  ns,
					Origin:    origin,
					RawText:   text,
					Timestamp: nowMs,
					Persist:   true,
					Priority:  3,
				})
			}
		}
	}

	// 3. 三态 AllowTools 单向交集收紧：nil 不裁剪，&[]{} 禁用全部工具，&[...] 仅保留交集。
	if res.AllowTools != nil {
		s.allowed = IntersectAllowedTools(s.allowed, *res.AllowTools)
		s.hasLimit = true
		filtered := make([]string, 0, min(len(s.toolNames), len(s.allowed)))
		for _, name := range s.toolNames {
			if _, ok := s.allowed[name]; ok {
				filtered = append(filtered, name)
			}
		}
		s.toolNames = filtered
	}
}

// EpochSegments 按确定性顺序返回全部应进入 S3_knowledge_index 的插件 epoch 级上下文段。
func (s *ModelContextPatchState) EpochSegments() []prompt.ExtraSegmentInput {
	if s == nil || len(s.epochByID) == 0 {
		return nil
	}
	out := make([]prompt.ExtraSegmentInput, 0, len(s.epochByID))
	for _, id := range s.epochOrder {
		if seg, ok := s.epochByID[id]; ok {
			out = append(out, seg)
		}
	}
	return out
}

// EventInputs 返回全部应进入 H2_event 的插件 turn/step 级上下文事件。
func (s *ModelContextPatchState) EventInputs() []prompt.EventInput {
	if s == nil || len(s.events) == 0 {
		return nil
	}
	return slices.Clone(s.events)
}

// AllowedTools 返回三态 AllowTools 交集收紧后的单步工具白名单集合与是否启用了限制标记。
func (s *ModelContextPatchState) AllowedTools() (map[string]struct{}, bool) {
	if s == nil || !s.hasLimit {
		return nil, false
	}
	out := make(map[string]struct{}, len(s.allowed))
	for k := range s.allowed {
		out[k] = struct{}{}
	}
	return out, true
}

// ApplyRoleToolCeiling 将 0..1 协作角色的 AllowTools（三态指针，含 &[]{} 全禁）、DenyTools、
// Interactions 与 MemoryAccess 叠加到当前工具上限，供内置 DefaultHarness 与外部 CLI 共用单一权威实现。
func ApplyRoleToolCeiling(
	role *RoleBinding,
	baseToolNames []string,
	allowed map[string]struct{},
	hasLimit bool,
) (map[string]struct{}, bool) {
	if role == nil {
		return allowed, hasLimit
	}
	cur := allowed
	if !hasLimit {
		cur = NormalizeToolNameSet(baseToolNames)
	}
	if role.AllowTools != nil {
		cur = IntersectAllowedTools(cur, *role.AllowTools)
		hasLimit = true
	}
	if len(role.DenyTools) > 0 {
		for _, denied := range role.DenyTools {
			delete(cur, strings.TrimSpace(denied))
		}
		hasLimit = true
	}
	if len(role.Interactions) > 0 {
		allowAsk, allowPlan := false, false
		for _, raw := range role.Interactions {
			switch strings.ToLower(strings.TrimSpace(raw)) {
			case "ask_user":
				allowAsk = true
			case "submit_plan":
				allowPlan = true
			}
		}
		if !allowAsk {
			delete(cur, "ask_user")
			hasLimit = true
		}
		if !allowPlan {
			delete(cur, "submit_plan")
			hasLimit = true
		}
	}
	if access := strings.ToLower(strings.TrimSpace(role.MemoryAccess)); access != "" && access != "readwrite" {
		delete(cur, "learn")
		hasLimit = true
	}
	if !hasLimit {
		return nil, false
	}
	return cur, true
}

func clampUTF8Bytes(s string, maxBytes int) string {
	if maxBytes <= 0 {
		return ""
	}
	if len(s) <= maxBytes {
		return s
	}
	end := maxBytes
	for end > 0 && !utf8.RuneStart(s[end]) {
		end--
	}
	return strings.TrimSpace(s[:end])
}
