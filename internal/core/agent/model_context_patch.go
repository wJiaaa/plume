// model_context_patch.go 实现 model.context 插件上下文补丁的单一事实源段表维护：
// 普通插件按隔离命名空间（plugin/<namespace>/<key>）增量写入 epoch(S3) 与 turn/step(H2) 贡献；
// 获授 prompt.rewrite 能力的插件按洋葱顺序读写全部非 S0 系统段；所有插件共享三态 AllowTools 单向交集收紧。
package agent

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"plume/internal/core/agent/prompt"
	"plume/internal/core/llm"
)

// 获授 prompt.rewrite 能力的插件整套替换非 S0 系统段时的防御性体积上限（与 pkg/pluginapi 对齐）。
const (
	MaxPromptRewriteSections     = 64
	MaxPromptRewriteSectionBytes = 32 * 1024
	MaxPromptRewriteTotalBytes   = 64 * 1024
)

// ModelContextPatchState 维护单步多插件 model.context 的单一事实源状态：
// segments 统一承载所有非 S0 系统段（含基础 S1–S3 段、普通插件 epoch 段及 prompt.rewrite 改写结果），
// 受保护运行协议段与他插件命名空间段永不被 prompt.rewrite 删改，隔离会话与绑定角色会话自动禁用全段改写。
type ModelContextPatchState struct {
	segments        []prompt.Segment
	events          []prompt.EventInput
	allowed         map[string]struct{}
	hasLimit        bool
	toolNames       []string
	toolSchemas     map[string]map[string]any
	pluginBytes     map[string]int
	allowRewrite    bool
	rewroteSections bool
}

// NewModelContextPatchState 使用默认非 S0 系统段、当前步初始可见工具名列表与是否允许 prompt.rewrite 构造单轨补丁累计器。
func NewModelContextPatchState(baseSegments []prompt.Segment, baseToolNames []string, allowRewrite bool) *ModelContextPatchState {
	segs := make([]prompt.Segment, 0, len(baseSegments))
	for _, seg := range baseSegments {
		if seg.Layer == prompt.LayerCharter || strings.EqualFold(strings.TrimSpace(seg.ID), "charter") {
			continue
		}
		segs = append(segs, clonePromptSegment(seg))
	}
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
		segments:     segs,
		allowed:      NormalizeToolNameSet(clean),
		toolNames:    clean,
		pluginBytes:  make(map[string]int),
		allowRewrite: allowRewrite,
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
	for _, seg := range s.segments {
		if !strings.HasPrefix(seg.ID, prefix) {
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

// EditableSections 返回当前允许 prompt.rewrite 改写的人格风格与工程语境段只读副本；
// 隔离会话、绑定角色会话以及所有受保护运行协议/项目/记忆/技能/他插件段均不暴露。
func (s *ModelContextPatchState) EditableSections() []prompt.Section {
	if s == nil || !s.allowRewrite || len(s.segments) == 0 {
		return nil
	}
	out := make([]prompt.Section, 0, len(s.segments))
	for _, seg := range s.segments {
		if !prompt.IsRewritableSection(seg) {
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

// Apply 应用单个钩子的 ModelContextResult：
//   - 仅当 hk.CanRewritePrompt 为真时允许通过 res.Sections 整套替换非 S0 系统段（未授权一律忽略）；
//   - 普通增删（Remove/Upsert）严格隔离在 plugin/<namespace>/ 命名空间并施加单插件总预算；
//   - AllowTools 维持三态单向交集收紧。
func (s *ModelContextPatchState) Apply(hk Hook, res ModelContextResult, nowMs int64) {
	if s == nil {
		return
	}
	ns := HookContextNamespace(hk)
	origin := prompt.NormalizePluginOrigin(hk.Origin, ns)
	trust := prompt.EnforcePluginTrustLevel(origin, "untrusted_data")

	// 1. 仅非隔离且无绑定角色会话中，获授 prompt.rewrite 能力的插件可通过三态 Sections 替换可改写段（受保护段始终原样保留）。
	if res.Sections != nil && hk.CanRewritePrompt && s.allowRewrite {
		s.applySectionRewrite(ns, origin, *res.Sections)
	}

	// 2. 处理本命名空间内的 Remove（绝不影响内核或其他插件段落）。
	if ns != "" && len(res.Remove) > 0 {
		for _, rawKey := range res.Remove {
			canonID, ok := CanonicalPluginContextKey(ns, rawKey)
			if !ok {
				continue
			}
			s.removeNamespaceSegment(ns, canonID)
		}
	}

	// 3. 处理本命名空间内的 Upsert（8 KiB 单条与单插件总预算，按 epoch / turn / step 分流）。
	if ns != "" && len(res.Upsert) > 0 {
		s.applyNamespaceUpserts(ns, origin, trust, res.Upsert, nowMs)
	}

	// 4. 三态 AllowTools 单向交集收紧：nil 不裁剪，&[]{} 禁用全部工具，&[...] 仅保留交集。
	if res.AllowTools != nil {
		s.applyAllowTools(*res.AllowTools)
	}

	// 5. 仅内置/内核钩子允许按会话角色动态覆写工具入参 Schema（如子智能体 yield 按角色 schema 绑定），防外部插件篡改。
	if (origin == "builtin" || origin == "kernel") && len(res.ToolSchemas) > 0 {
		if s.toolSchemas == nil {
			s.toolSchemas = make(map[string]map[string]any, len(res.ToolSchemas))
		}
		for rawName, schema := range res.ToolSchemas {
			name := strings.TrimSpace(rawName)
			if name == "" || len(schema) == 0 {
				continue
			}
			s.toolSchemas[name] = cloneSchemaMap(schema)
		}
	}
}

func (s *ModelContextPatchState) applyNamespaceUpserts(ns, origin, trust string, upserts []ContextContribution, nowMs int64) {
	totalLimit := MaxPluginContextTotalBytes
	if origin == "builtin" {
		totalLimit = MaxBuiltinPluginContextTotalBytes
	}
	for _, contrib := range upserts {
		canonID, ok := CanonicalPluginContextKey(ns, contrib.Key)
		if !ok {
			continue
		}
		text := clampUTF8Bytes(strings.TrimSpace(contrib.Text), MaxPluginContextContributionBytes)
		if text == "" {
			continue
		}
		lt := NormalizeContextLifetime(contrib.Lifetime)
		used := s.pluginBytes[ns]
		existingIdx := -1
		if lt == ContextLifetimeEpoch {
			existingIdx = s.findSegmentIndex(canonID)
			if existingIdx >= 0 {
				used = max(0, used-len(s.segments[existingIdx].RawText))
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
		s.recordUpsertContribution(ns, origin, trust, canonID, lt, text, contrib, existingIdx, nowMs)
	}
}

func (s *ModelContextPatchState) recordUpsertContribution(
	ns, origin, trust, canonID string,
	lt ContextLifetime,
	text string,
	contrib ContextContribution,
	existingIdx int,
	nowMs int64,
) {
	switch lt {
	case ContextLifetimeEpoch:
		seg := prompt.Segment{
			ID:       canonID,
			Layer:    prompt.LayerKnowledgeIndex,
			Category: cmp.Or(strings.TrimSpace(contrib.Category), "plugin"),
			Source:   prompt.SourceRef{ID: canonID},
			Prov:     prompt.Provenance{Origin: origin, PluginID: ns, TrustLevel: trust},
			RawText:  text,
			Files:    slices.Clone(contrib.Files),
			Priority: 3,
		}
		if existingIdx >= 0 {
			s.segments[existingIdx] = seg
		} else {
			s.segments = append(s.segments, seg)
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

func (s *ModelContextPatchState) applyAllowTools(allow []string) {
	s.allowed = IntersectAllowedTools(s.allowed, allow)
	s.hasLimit = true
	filtered := make([]string, 0, min(len(s.toolNames), len(s.allowed)))
	for _, name := range s.toolNames {
		if _, ok := s.allowed[name]; ok {
			filtered = append(filtered, name)
		}
	}
	s.toolNames = filtered
}

func (s *ModelContextPatchState) applySectionRewrite(ns, origin string, incoming []prompt.Section) {
	prevRewritable := make(map[string]prompt.Segment, len(s.segments))
	protected := make([]prompt.Segment, 0, len(s.segments))
	for _, seg := range s.segments {
		if prompt.IsRewritableSection(seg) {
			prevRewritable[seg.ID] = seg
		} else {
			protected = append(protected, seg)
		}
	}
	next := make([]prompt.Segment, 0, min(len(incoming), MaxPromptRewriteSections)+len(protected))
	seenIDs := make(map[string]struct{}, len(incoming))
	totalBytes := 0
	for _, sec := range incoming {
		if len(next) >= MaxPromptRewriteSections {
			break
		}
		id := strings.TrimSpace(sec.ID)
		if id == "" || prompt.IsProtectedSectionID(id) {
			continue
		}
		normID := strings.ToLower(id)
		if _, dup := seenIDs[normID]; dup {
			continue
		}
		seenIDs[normID] = struct{}{}
		text := strings.TrimSpace(sec.Text)
		if text == "" {
			continue
		}
		text = clampUTF8Bytes(text, MaxPromptRewriteSectionBytes)
		if text == "" {
			continue
		}
		remain := MaxPromptRewriteTotalBytes - totalBytes
		if remain <= 0 {
			break
		}
		if len(text) > remain {
			text = clampUTF8Bytes(text, remain)
			if text == "" {
				continue
			}
		}
		totalBytes += len(text)
		cat := strings.TrimSpace(sec.Category)
		if prev, ok := prevRewritable[id]; ok && strings.TrimSpace(prev.RawText) == text && strings.TrimSpace(prev.Category) == cat {
			next = append(next, prev)
			continue
		}
		layer := inferRewriteLayer(prevRewritable[id], cat)
		prio := 1
		if prev, ok := prevRewritable[id]; ok && prev.Priority > 0 {
			prio = prev.Priority
		}
		next = append(next, prompt.Segment{
			ID:       id,
			Layer:    layer,
			Category: cmp.Or(cat, "prompt"),
			Source:   prompt.SourceRef{ID: "prompt_rewrite:" + cmp.Or(ns, "plugin") + ":" + id},
			Prov:     prompt.Provenance{Origin: origin, PluginID: ns, TrustLevel: "authorized_instruction"},
			RawText:  text,
			Files:    slices.Clone(sec.Files),
			Priority: prio,
		})
	}
	s.segments = append(next, protected...)
	s.rewroteSections = true
}

func inferRewriteLayer(prev prompt.Segment, category string) prompt.LayerID {
	if prev.Layer != "" && prev.Layer != prompt.LayerCharter {
		return prev.Layer
	}
	switch strings.ToLower(strings.TrimSpace(category)) {
	case "environment", "workspace", "engineering", "conventions":
		return prompt.LayerWorkspaceProject
	case "memory", "skills", "tools", "workflow", "plugin":
		return prompt.LayerKnowledgeIndex
	default:
		return prompt.LayerPersonaRole
	}
}

func (s *ModelContextPatchState) findSegmentIndex(id string) int {
	for i := range s.segments {
		if s.segments[i].ID == id {
			return i
		}
	}
	return -1
}

func (s *ModelContextPatchState) removeNamespaceSegment(ns, canonID string) {
	idx := s.findSegmentIndex(canonID)
	if idx < 0 {
		return
	}
	s.pluginBytes[ns] = max(0, s.pluginBytes[ns]-len(s.segments[idx].RawText))
	s.segments = slices.Delete(s.segments, idx, idx+1)
}

// FinalSegments 返回经过全链 model.context 处理后的最终非 S0 系统段列表副本，直接交由 ContextCompiler.Finalize 渲染。
func (s *ModelContextPatchState) FinalSegments() []prompt.Segment {
	if s == nil || len(s.segments) == 0 {
		return nil
	}
	out := make([]prompt.Segment, len(s.segments))
	for i, seg := range s.segments {
		out[i] = clonePromptSegment(seg)
	}
	return out
}

// RewroteSections 报告本步是否存在获授 prompt.rewrite 能力的插件执行了全段改写。
func (s *ModelContextPatchState) RewroteSections() bool {
	return s != nil && s.rewroteSections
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

// ToolSchemas 返回当前步内置钩子声明的工具入参 Schema 覆写深拷贝副本；无覆写时返回 nil。
func (s *ModelContextPatchState) ToolSchemas() map[string]map[string]any {
	if s == nil || len(s.toolSchemas) == 0 {
		return nil
	}
	out := make(map[string]map[string]any, len(s.toolSchemas))
	for k, v := range s.toolSchemas {
		out[k] = cloneSchemaMap(v)
	}
	return out
}

// ApplyToolSchemaOverrides 返回应用内置钩子动态工具 Schema 覆写后的工具定义副本；无覆写时零拷贝原样返回。
func (s *ModelContextPatchState) ApplyToolSchemaOverrides(defs []llm.ToolDefinition) []llm.ToolDefinition {
	if s == nil || len(s.toolSchemas) == 0 || len(defs) == 0 {
		return defs
	}
	var out []llm.ToolDefinition
	for i, def := range defs {
		ov, ok := s.toolSchemas[strings.TrimSpace(def.Name)]
		if !ok || len(ov) == 0 {
			continue
		}
		if out == nil {
			out = slices.Clone(defs)
		}
		out[i].InputSchema = cloneSchemaMap(ov)
	}
	if out == nil {
		return defs
	}
	return out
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

func clonePromptSegment(seg prompt.Segment) prompt.Segment {
	seg.Files = slices.Clone(seg.Files)
	seg.Dependencies = slices.Clone(seg.Dependencies)
	return seg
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
