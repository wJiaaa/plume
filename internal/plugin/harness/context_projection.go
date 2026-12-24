// context_projection.go 负责将编译后的 ContextPlan 段映射到结构化视图，并构造 H2 持久化事件与统一延迟工具池投影。
package harness

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"plume/internal/core/agent"
	"plume/internal/core/agent/compaction"
	"plume/internal/core/agent/prompt"
	"plume/internal/core/llm"
	"plume/internal/core/workspace/resources"
)

func sectionsFromPlan(segs []prompt.Segment) []prompt.Section {
	out := make([]prompt.Section, 0, len(segs))
	for _, seg := range segs {
		text := seg.RenderedText
		if text == "" {
			text = seg.RawText
		}
		out = append(out, prompt.Section{
			ID:       seg.ID,
			Category: seg.Category,
			Text:     text,
			Files:    slices.Clone(seg.Files),
		})
	}
	return out
}

func collectPersistedMidTurnMessages(events []prompt.EventInput, now time.Time) []llm.Message {
	var out []llm.Message
	for _, ev := range events {
		if !ev.Persist || strings.TrimSpace(ev.RawText) == "" {
			continue
		}
		out = append(out, prompt.RenderEventMessage(ev, now))
	}
	return out
}

func appendProxyCandidates(
	defs []llm.ToolDefinition,
	metas []prompt.ToolMeta,
	reg *agent.Registry,
	sessionID string,
	isTopLevel bool,
	filter agent.SessionToolFilter,
	role *agent.RoleBinding,
) ([]llm.ToolDefinition, []prompt.ToolMeta) {
	if reg == nil {
		return defs, metas
	}
	if role != nil && role.AllowTools != nil && len(*role.AllowTools) == 0 {
		return defs, metas
	}
	roleDenied := make(map[string]bool)
	if role != nil {
		for _, denied := range role.DenyTools {
			if name := strings.TrimSpace(denied); name != "" {
				roleDenied[name] = true
			}
		}
	}
	has := make(map[string]bool, len(defs))
	outDefs := make([]llm.ToolDefinition, 0, len(defs)+2)
	for _, d := range defs {
		if d.Name == agent.ProxyToolSearch || d.Name == agent.ProxyToolCall {
			if roleDenied[d.Name] {
				continue
			}
			t, ok := reg.LookupFor(sessionID, d.Name, filter)
			if !ok || t == nil {
				continue
			}
			if !isTopLevel {
				if tl, isTL := t.(agent.TopLevelOnlyTool); isTL && tl.TopLevelOnly() {
					continue
				}
			}
		}
		has[d.Name] = true
		outDefs = append(outDefs, d)
	}
	outMetas := slices.Clone(metas)
	for _, proxyName := range []string{agent.ProxyToolSearch, agent.ProxyToolCall} {
		if has[proxyName] || roleDenied[proxyName] {
			continue
		}
		t, ok := reg.LookupFor(sessionID, proxyName, filter)
		if !ok || t == nil {
			continue
		}
		if !isTopLevel {
			if tl, isTL := t.(agent.TopLevelOnlyTool); isTL && tl.TopLevelOnly() {
				continue
			}
		}
		def := t.Definition()
		outDefs = append(outDefs, def)
		if mp, isMP := t.(agent.ToolMetadataProvider); isMP {
			outMetas = append(outMetas, mp.Meta())
		} else {
			outMetas = append(outMetas, prompt.ToolMeta{Name: def.Name, Builtin: true, Category: "mcp"})
		}
	}
	return outDefs, outMetas
}

func extractExtraSegmentByID(segs []prompt.ExtraSegmentInput, targetID string) ([]prompt.ExtraSegmentInput, string, bool) {
	out := make([]prompt.ExtraSegmentInput, 0, len(segs))
	var foundText string
	found := false
	for _, s := range segs {
		if s.ID == targetID {
			found = true
			foundText = s.RawText
			continue
		}
		out = append(out, s)
	}
	return out, foundText, found
}

func mergeUnifiedDeferredCatalog(pluginCatalog, mcpCatalog string) string {
	base := strings.TrimSpace(pluginCatalog)
	var mcpLines []string
	for _, line := range strings.Split(mcpCatalog, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "- ") {
			mcpLines = append(mcpLines, trimmed)
		}
	}
	if len(mcpLines) == 0 {
		return base
	}
	return base + "\n" + strings.Join(mcpLines, "\n")
}

func stripExtraSegmentByID(segs []prompt.ExtraSegmentInput, targetID string) []prompt.ExtraSegmentInput {
	out, _, _ := extractExtraSegmentByID(segs, targetID)
	return out
}

func hasExtraSegmentID(segs []prompt.ExtraSegmentInput, targetID string) bool {
	for _, s := range segs {
		if s.ID == targetID {
			return true
		}
	}
	return false
}

func appendFilteredMCPProxies(
	defs []llm.ToolDefinition,
	metas []prompt.ToolMeta,
	sourceDefs []llm.ToolDefinition,
	sourceMetas []prompt.ToolMeta,
	keepSearch, keepCall bool,
) ([]llm.ToolDefinition, []prompt.ToolMeta) {
	metaMap := make(map[string]prompt.ToolMeta, len(metas)+len(sourceMetas))
	for _, m := range sourceMetas {
		if m.Name != "" {
			metaMap[m.Name] = m
		}
	}
	for _, m := range metas {
		if m.Name != "" {
			metaMap[m.Name] = m
		}
	}
	seen := make(map[string]bool, len(defs)+2)
	outDefs := make([]llm.ToolDefinition, 0, len(defs)+2)
	for _, d := range defs {
		seen[d.Name] = true
		outDefs = append(outDefs, d)
	}
	for _, d := range sourceDefs {
		if seen[d.Name] {
			continue
		}
		if (d.Name == agent.ProxyToolSearch && keepSearch) || (d.Name == agent.ProxyToolCall && keepCall) {
			seen[d.Name] = true
			outDefs = append(outDefs, d)
		}
	}
	sorted := prompt.SortTools(outDefs, metaMap)
	outMetas := make([]prompt.ToolMeta, 0, len(sorted))
	for _, d := range sorted {
		outMetas = append(outMetas, metaMap[d.Name])
	}
	return sorted, outMetas
}

func extractToolNames(defs []llm.ToolDefinition) []string {
	if len(defs) == 0 {
		return nil
	}
	names := make([]string, 0, len(defs))
	seen := make(map[string]struct{}, len(defs))
	for _, def := range defs {
		name := strings.TrimSpace(def.Name)
		if name == "" {
			continue
		}
		if _, dup := seen[name]; dup {
			continue
		}
		seen[name] = struct{}{}
		names = append(names, name)
	}
	return names
}

func filterStepTools(
	defs []llm.ToolDefinition,
	metas []prompt.ToolMeta,
	allowed map[string]struct{},
	hasLimit bool,
) ([]llm.ToolDefinition, []prompt.ToolMeta) {
	if !hasLimit {
		return defs, metas
	}
	if len(allowed) == 0 {
		return nil, nil
	}
	effDefs := make([]llm.ToolDefinition, 0, min(len(defs), len(allowed)))
	for _, def := range defs {
		if _, ok := allowed[def.Name]; ok {
			effDefs = append(effDefs, def)
		}
	}
	effMetas := make([]prompt.ToolMeta, 0, min(len(metas), len(allowed)))
	for _, m := range metas {
		if _, ok := allowed[m.Name]; ok {
			effMetas = append(effMetas, m)
		}
	}
	return effDefs, effMetas
}

func collectObservedModelEvents(ctx context.Context, history []llm.Message, hooks []agent.Hook) []prompt.EventInput {
	var out []prompt.EventInput
	for _, hk := range hooks {
		if hk.ObserveModelEvents == nil {
			continue
		}
		evs := hk.ObserveModelEvents(ctx, agent.CloneLLMMessages(history))
		if len(evs) > 0 {
			out = append(out, evs...)
		}
	}
	return out
}

func buildPromptHookContext(req agent.TurnRequest, execState agent.ExecutionState) agent.PromptHookContext {
	pctx := agent.PromptHookContext{
		SessionID:       req.SessionID,
		CWD:             req.Scope.CWD,
		ParentID:        execState.Control.ParentSessionID,
		IsChild:         !execState.Control.IsTopLevel || execState.Control.ParentSessionID != "",
		IsolatedContext: execState.Scope.IsolatedContext,
		ExtraRoots:      slices.Clone(req.Scope.ExtraRoots),
	}
	if execState.Role != nil {
		pctx.RoleID = execState.Role.ID
		pctx.MemoryAccess = execState.Role.MemoryAccess
	}
	return pctx
}

func collectSessionHookExtraSegments(pctx agent.PromptHookContext, hooks []agent.Hook, dynamic bool) []prompt.ExtraSegmentInput {
	kind := "static"
	layer := prompt.LayerPersonaRole
	prio := 2
	if dynamic {
		kind = "dynamic"
		layer = prompt.LayerKnowledgeIndex
		prio = 3
	}
	var out []prompt.ExtraSegmentInput
	for i, hk := range hooks {
		if hk.PromptHook == nil {
			continue
		}
		var extras []prompt.Section
		if dynamic {
			extras = hk.PromptHook.DynamicPromptSections(pctx)
		} else {
			extras = hk.PromptHook.StaticPromptSections(pctx)
		}
		hookName := strings.TrimSpace(hk.Name)
		if hookName == "" {
			hookName = fmt.Sprintf("hook_%d", i)
		}
		for j, sec := range extras {
			text := strings.TrimSpace(sec.Text)
			if text == "" {
				continue
			}
			id := strings.TrimSpace(sec.ID)
			if id == "" {
				id = fmt.Sprintf("hook:%s:%s_%d", hookName, kind, j)
			}
			origin := strings.TrimSpace(hk.Origin)
			if origin == "" {
				origin = "plugin"
			}
			secLayer := layer
			if strings.EqualFold(sec.Category, "memory") || id == "memory" || strings.HasPrefix(id, "memory:") {
				origin = "memory"
				secLayer = prompt.LayerKnowledgeIndex
			}
			out = append(out, prompt.ExtraSegmentInput{
				ID:             id,
				Layer:          secLayer,
				Category:       sec.Category,
				Origin:         origin,
				PluginID:       hk.PluginID,
				RawText:        text,
				Files:          sec.Files,
				MemoryEntryIDs: slices.Clone(sec.MemoryEntryIDs),
				Priority:       prio,
			})
		}
	}
	return out
}

func isMemoryExtraSegment(seg prompt.ExtraSegmentInput) bool {
	id := strings.TrimSpace(seg.ID)
	return strings.EqualFold(strings.TrimSpace(seg.Origin), "memory") ||
		strings.EqualFold(strings.TrimSpace(seg.Category), "memory") ||
		id == "memory" || strings.HasPrefix(id, "memory:")
}

func stripMemoryExtraSegments(segs []prompt.ExtraSegmentInput) []prompt.ExtraSegmentInput {
	if len(segs) == 0 {
		return segs
	}
	out := segs[:0]
	for _, seg := range segs {
		if isMemoryExtraSegment(seg) {
			continue
		}
		out = append(out, seg)
	}
	return out
}

func collectPromptedMemoryIDs(segs []prompt.ExtraSegmentInput, trimmedIDs []string) []string {
	trimmed := make(map[string]bool, len(trimmedIDs))
	for _, id := range trimmedIDs {
		trimmed[id] = true
	}
	seen := make(map[string]bool)
	var out []string
	for _, seg := range segs {
		if trimmed[seg.ID] || len(seg.MemoryEntryIDs) == 0 {
			continue
		}
		for _, id := range seg.MemoryEntryIDs {
			clean := strings.TrimSpace(id)
			if clean == "" || seen[clean] {
				continue
			}
			seen[clean] = true
			out = append(out, clean)
		}
	}
	return out
}

// buildPromptResourceAuthScope 构造与 read 工具同源的受信任会话鉴权上下文，供 S2 资源协议清单按权限与隔离态预过滤。
func buildPromptResourceAuthScope(
	ctx context.Context,
	req agent.TurnRequest,
	execState agent.ExecutionState,
	memoryEnabledFn func(sessionID, cwd string) bool,
) (context.Context, resources.Scope) {
	sid := strings.TrimSpace(req.SessionID)
	scope := resources.Scope{
		SessionID:       sid,
		ScratchDir:      req.Prompt.ScratchDir,
		Owner:           execState.Control.Owner,
		ProjectCWD:      req.Scope.CWD,
		IsolatedContext: execState.Scope.IsolatedContext,
	}
	if execState.Role != nil {
		scope.RoleID = strings.TrimSpace(execState.Role.ID)
	}
	if sid == "" {
		return ctx, scope
	}
	auth := resources.SessionAuth{
		SessionID:       sid,
		Owner:           scope.Owner,
		RoleID:          scope.RoleID,
		ProjectCWD:      scope.ProjectCWD,
		IsolatedContext: scope.IsolatedContext,
		RevocationGen:   execState.Version.RevocationGen,
	}
	if execState.Role != nil {
		auth.MemoryAccess = strings.TrimSpace(execState.Role.MemoryAccess)
	}
	if memoryEnabledFn != nil {
		auth.MemoryEnabled = resources.BoolPtr(memoryEnabledFn(sid, scope.ProjectCWD))
	}
	return resources.WithSessionAuth(ctx, auth), scope
}

// computePrefixBudgetBytes 根据目标模型有效输入窗口推导 S0–S3 编码前字节上限，
// 为常规窗口留出充裕前缀空间，同时在小窗口或异常大 S3 注入时触发 P5->P1 确定性预算裁剪。
func computePrefixBudgetBytes(windowTokens int) int {
	budget := compaction.ComputeBudget(windowTokens)
	return max(8*1024, budget.EffectiveInput*2)
}
