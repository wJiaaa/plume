// tool_mcp_deferred.go 实现统一延迟工具池的 tool_search 过滤检索与 tool_call 代理执行（同时覆盖外部插件工具与 MCP 工具），
// 单跳返回完整 InputSchema 与绑定 Ref，并在调用侧严格核验 InstanceGen / ContextEpoch / SchemaRev、
// 最终参数安全门控与结构化目标展示身份透出。
package ext

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"plume/internal/core/agent"
	"plume/internal/core/agent/prompt"
	"plume/internal/core/agent/runtime/mcp"
	"plume/internal/core/llm"
)

// --- tool_search ---

type mcpSearchTool struct {
	bundle *Bundle
	reg    *agent.Registry
}

// ReadOnly 返回 true，检索当前会话延迟工具目录为纯只读操作。
func (*mcpSearchTool) ReadOnly() bool { return true }

// Meta 返回 tool_search 工具的系统提示词元信息。
func (*mcpSearchTool) Meta() prompt.ToolMeta {
	return prompt.ToolMeta{
		Name:    agent.ProxyToolSearch,
		Kind:    prompt.ToolKindSearch,
		Plugin:  "plume.tools",
		Builtin: true,
	}
}

// Definition 返回 tool_search 工具的 JSON Schema 定义。
func (*mcpSearchTool) Definition() llm.ToolDefinition {
	return mcp.SearchToolDefinition()
}

// Execute 按关键词仅在当前会话已过滤的统一延迟池（插件工具 + MCP 工具）中检索，
// 绝不泄露越权工具名与 Schema，并单跳返回完整 InputSchema 与绑定 Ref。
func (t *mcpSearchTool) Execute(_ context.Context, tc *agent.ToolContext, input json.RawMessage) agent.ToolOutput {
	if (t.bundle == nil || t.bundle.MCP == nil) && t.reg == nil && (tc == nil || len(tc.DeferredTools) == 0) {
		return agent.ToolOutput{Content: "延迟工具运行时未初始化。", IsError: true, Summary: "搜索延迟工具失败"}
	}
	argsMap, err := decodeJSONObject(input)
	if err != nil {
		return agent.ToolOutput{
			Content:        fmt.Sprintf("%s 参数 JSON 无效：%v", agent.ProxyToolSearch, err),
			IsError:        true,
			Summary:        agent.ProxyToolSearch + ": 参数无效",
			SkipRepetition: true,
		}
	}
	query, _ := argsMap["query"].(string)
	sourceRaw, _ := argsMap["source"].(string)
	limit := parseSearchLimit(argsMap["limit"])
	pool := t.collectFilteredDeferredPool(tc)
	summary := "搜索延迟工具"
	if q := strings.TrimSpace(query); q != "" {
		summary = "搜索延迟工具 " + q
	}
	if len(pool) == 0 {
		return agent.ToolOutput{
			Content: fmt.Sprintf("No deferred tools are available for %q in this session.", query),
			Summary: summary,
		}
	}
	if src := strings.TrimSpace(sourceRaw); src != "" {
		hasSrc := false
		for _, c := range pool {
			if strings.EqualFold(c.SourceLabel, src) || strings.EqualFold(c.PluginID, src) {
				hasSrc = true
				break
			}
		}
		if !hasSrc {
			return agent.ToolOutput{
				Content: fmt.Sprintf("Nothing in the deferred tool list is called %q. Sources: %s.", sourceRaw, formatDeferredSources(pool)),
				IsError: true,
				Summary: summary,
			}
		}
	}
	shown, total := agent.SearchDeferredCandidates(pool, query, sourceRaw, limit)
	if len(shown) == 0 {
		return agent.ToolOutput{
			Content: fmt.Sprintf("No tool matched %q. Sources: %s. Try other words, or pass \"source\" to list one source's tools.", query, formatDeferredSources(pool)),
			Summary: summary,
		}
	}
	return agent.ToolOutput{
		Content: agent.FormatDeferredSearchResult(shown, total),
		Summary: summary,
	}
}

func (t *mcpSearchTool) collectFilteredDeferredPool(tc *agent.ToolContext) []agent.DeferredToolCandidate {
	var pool []agent.DeferredToolCandidate
	seen := make(map[string]bool)
	hasStepPool := tc != nil && len(tc.DeferredTools) > 0
	if hasStepPool {
		for _, cand := range tc.DeferredTools {
			if seen[cand.Name] {
				continue
			}
			target, liveMeta, ok := resolveUnifiedTarget(t.bundle, t.reg, cand.Name)
			if !ok || target == nil {
				continue
			}
			if !tc.AllowsTool(target, nil) {
				continue
			}
			if expectedGen, had := tc.StepToolGens[cand.Name]; had && expectedGen > 0 && liveMeta.InstanceGen != expectedGen {
				continue
			}
			seen[cand.Name] = true
			cand.InstanceGen = liveMeta.InstanceGen
			cand.SchemaRev = liveMeta.SchemaRev
			cand.Ref.InstanceGen = liveMeta.InstanceGen
			cand.Ref.SchemaRev = liveMeta.SchemaRev
			pool = append(pool, cand)
		}
	}
	sid := ""
	var epoch uint64
	if tc != nil {
		sid = tc.SessionID
		epoch = tc.ContextEpoch
	}
	// 始终将当前会话允许的非常驻 MCP 工具并入统一延迟池（按工具名去重），
	// 避免当同时存在大型延迟插件工具与延迟 MCP 工具时 MCP 工具被插件池遮蔽。
	if t.bundle != nil && t.bundle.MCP != nil {
		for _, entry := range t.bundle.MCP.Tools() {
			if entry.Pinned || seen[entry.Name] {
				continue
			}
			target := WrapMCPTool(t.bundle, entry)
			if tc != nil && !tc.AllowsTool(target, nil) {
				continue
			}
			var instGen uint64
			if t.reg != nil {
				instGen = t.reg.PluginInstanceGen(entry.Approval.PluginNamespace)
			}
			if tc != nil && tc.StepToolGens != nil {
				if expectedGen, had := tc.StepToolGens[entry.Name]; had && expectedGen > 0 && instGen != expectedGen {
					continue
				}
			}
			def := entry.LLMDefinition()
			rev := agent.ComputeToolSchemaRev(def)
			seen[entry.Name] = true
			pool = append(pool, agent.DeferredToolCandidate{
				Name:        entry.Name,
				PluginID:    entry.Approval.PluginNamespace,
				SourceLabel: entry.ServerName,
				Description: def.Description,
				InputSchema: def.InputSchema,
				ReadOnly:    entry.Approval.EffectiveReadOnly,
				InstanceGen: instGen,
				SchemaRev:   rev,
				Ref: agent.DeferredToolRef{
					SessionID:       sid,
					ContextEpoch:    epoch,
					CanonicalToolID: entry.Name,
					InstanceGen:     instGen,
					SchemaRev:       rev,
				},
			})
		}
	}
	if !hasStepPool && t.reg != nil {
		for _, def := range t.reg.Definitions() {
			if seen[def.Name] || def.Name == mcp.MCPToolSearch || def.Name == mcp.MCPToolCall || strings.HasPrefix(def.Name, "mcp__") {
				continue
			}
			regMeta, ok := t.reg.ToolRegistrationMeta(def.Name)
			if !ok || regMeta.PluginID == "" || regMeta.Tool == nil {
				continue
			}
			if mp, isMP := regMeta.Tool.(agent.ToolMetadataProvider); isMP && mp.Meta().Builtin {
				continue
			}
			if tc != nil && !tc.AllowsTool(regMeta.Tool, nil) {
				continue
			}
			seen[def.Name] = true
			pool = append(pool, agent.DeferredToolCandidate{
				Name:        def.Name,
				PluginID:    regMeta.PluginID,
				SourceLabel: regMeta.PluginID,
				Description: def.Description,
				InputSchema: def.InputSchema,
				ReadOnly:    regMeta.Tool.ReadOnly(),
				InstanceGen: regMeta.InstanceGen,
				SchemaRev:   regMeta.SchemaRev,
				Ref: agent.DeferredToolRef{
					SessionID:       sid,
					ContextEpoch:    epoch,
					CanonicalToolID: def.Name,
					InstanceGen:     regMeta.InstanceGen,
					SchemaRev:       regMeta.SchemaRev,
				},
			})
		}
	}
	return pool
}

func parseSearchLimit(raw any) int {
	switch v := raw.(type) {
	case float64:
		return int(v)
	case int:
		return v
	default:
		return 5
	}
}

func formatDeferredSources(pool []agent.DeferredToolCandidate) string {
	seen := make(map[string]bool)
	var list []string
	for _, c := range pool {
		label := strings.TrimSpace(c.SourceLabel)
		if label == "" || seen[label] {
			continue
		}
		seen[label] = true
		list = append(list, label)
	}
	if len(list) == 0 {
		return "(none)"
	}
	sort.Strings(list)
	return strings.Join(list, ", ")
}

// --- tool_call ---

type mcpCallTool struct {
	bundle *Bundle
	reg    *agent.Registry
}

// ReadOnly 返回 false，延迟插件或远端 MCP 工具调用可能产生外部副作用。
func (*mcpCallTool) ReadOnly() bool { return false }

// ReadOnlyForInput 仅当目标工具（MCP 或插件）存在且按最终目标入参明确为只读且非破坏性时返回 true；
// 代理递归调用、非只读、破坏性、未知工具或畸形参数一律保守返回 false。
func (t *mcpCallTool) ReadOnlyForInput(input json.RawMessage) bool {
	if t == nil {
		return false
	}
	argsMap, err := decodeJSONObject(input)
	if err != nil {
		return false
	}
	toolName := extractStringArg(argsMap, "tool")
	if toolName == "" || toolName == mcp.MCPToolCall || toolName == mcp.MCPToolSearch {
		return false
	}
	if t.bundle != nil && t.bundle.MCP != nil {
		if entry, ok := mcp.FindTool(t.bundle.MCP.Tools(), toolName); ok {
			return entry.Approval.EffectiveReadOnly
		}
	}
	if t.reg != nil {
		if regMeta, ok := t.reg.ToolRegistrationMeta(toolName); ok && regMeta.Tool != nil {
			targetArgsMap, validArgs := normalizeMCPCallArguments(argsMap["arguments"])
			if !validArgs {
				return false
			}
			rawArgs, mErr := json.Marshal(targetArgsMap)
			if mErr != nil {
				return false
			}
			return agent.ToolReadOnlyForCall(regMeta.Tool, rawArgs)
		}
	}
	return false
}

// Meta 返回 tool_call 工具的系统提示词元信息。
func (*mcpCallTool) Meta() prompt.ToolMeta {
	return prompt.ToolMeta{
		Name:    agent.ProxyToolCall,
		Plugin:  "plume.tools",
		Builtin: true,
	}
}

// ResolveCallTarget 在执行开始前解析并校验 tool_call 的规范目标工具名与入参 JSON，
// 供宿主事件流在运行态即按真实目标工具身份投影展示与匹配插件卡片。
func (t *mcpCallTool) ResolveCallTarget(tc *agent.ToolContext, input json.RawMessage) (string, json.RawMessage, bool) {
	if t == nil {
		return "", nil, false
	}
	argsMap, err := decodeJSONObject(input)
	if err != nil {
		return "", nil, false
	}
	toolName := extractStringArg(argsMap, "tool")
	if toolName == "" || toolName == agent.ProxyToolCall || toolName == agent.ProxyToolSearch {
		return "", nil, false
	}
	target, liveMeta, found := resolveUnifiedTarget(t.bundle, t.reg, toolName)
	if !found || target == nil || strings.TrimSpace(liveMeta.Name) == "" {
		return "", nil, false
	}
	if tc != nil && tc.HasStepToolLimit {
		if _, ok := tc.StepAllowedTools[liveMeta.Name]; !ok {
			return "", nil, false
		}
	}
	targetArgsMap, ok := normalizeMCPCallArguments(argsMap["arguments"])
	if !ok {
		return "", nil, false
	}
	targetArgsRaw, err := json.Marshal(targetArgsMap)
	if err != nil {
		return "", nil, false
	}
	return liveMeta.Name, targetArgsRaw, true
}

// Definition 返回 tool_call 统一延迟调用入口的 JSON Schema 定义。
func (*mcpCallTool) Definition() llm.ToolDefinition {
	return mcp.CallToolDefinition()
}

// Execute 解析统一延迟池中的规范目标工具（MCP 或插件），先核验绑定 Ref 与插件 InstanceGen、
// 会话/步骤白名单及只读硬拦截，再经 Kernel.RunResolvedTool 走完整 BeforeTool/改参二次校验/审批/AfterTool 管线。
func (t *mcpCallTool) Execute(ctx context.Context, tc *agent.ToolContext, input json.RawMessage) agent.ToolOutput {
	if (t.bundle == nil || t.bundle.MCP == nil) && t.reg == nil {
		return agent.ToolOutput{Content: "延迟工具运行时未初始化。", IsError: true, Summary: "调用延迟工具失败"}
	}
	argsMap, err := decodeJSONObject(input)
	if err != nil {
		return agent.ToolOutput{
			Content:        fmt.Sprintf("%s 参数 JSON 无效：%v", agent.ProxyToolCall, err),
			IsError:        true,
			Summary:        agent.ProxyToolCall + ": 参数无效",
			SkipRepetition: true,
		}
	}
	toolName := extractStringArg(argsMap, "tool")
	if toolName == "" {
		return agent.ToolOutput{
			Content: fmt.Sprintf(`%s needs "tool" (the exact name %s returned) and "arguments".`, agent.ProxyToolCall, agent.ProxyToolSearch),
			IsError: true,
			Summary: agent.ProxyToolCall + ": 缺少目标工具名",
		}
	}
	if toolName == mcp.MCPToolCall || toolName == mcp.MCPToolSearch {
		return agent.ToolOutput{
			Content: fmt.Sprintf("tool %q cannot be invoked recursively via %s", toolName, mcp.MCPToolCall),
			IsError: true,
			Status:  "denied",
			Summary: fmt.Sprintf("%s: 禁止递归代理调用", toolName),
		}
	}

	ref, hasRef, refErr := parseDeferredToolRef(argsMap["ref"])
	if refErr != nil {
		return agent.ToolOutput{
			Content:        fmt.Sprintf("%s ref 参数无效：%v", agent.ProxyToolCall, refErr),
			IsError:        true,
			Status:         "denied",
			Summary:        agent.ProxyToolCall + ": ref 无效",
			SkipRepetition: true,
		}
	}

	target, liveMeta, found := resolveUnifiedTarget(t.bundle, t.reg, toolName)
	var mcpEntry mcp.ToolEntry
	isMCP := false
	if t.bundle != nil && t.bundle.MCP != nil {
		mcpEntry, isMCP = mcp.FindTool(t.bundle.MCP.Tools(), toolName)
	}
	if !found || target == nil {
		if tc != nil && tc.HasStepToolLimit {
			if _, ok := tc.StepAllowedTools[toolName]; !ok {
				return agent.ToolOutput{
					Content: fmt.Sprintf("tool %q is not allowed in this step", toolName),
					IsError: true,
					Status:  "denied",
					Summary: fmt.Sprintf("%s: not allowed in this step", toolName),
				}
			}
		}
		if hasRef || (tc != nil && tc.StepToolGens != nil && tc.StepToolGens[toolName] > 0) {
			return agent.ToolOutput{
				Content: fmt.Sprintf("deferred tool %q is no longer available (plugin unloaded or instance generation changed)", toolName),
				IsError: true,
				Status:  "denied",
				Summary: fmt.Sprintf("%s: 工具已失效", toolName),
			}
		}
		return agent.ToolOutput{
			Content: fmt.Sprintf("Tool %q was not found; call %s first to discover allowed tools.", toolName, mcp.MCPToolSearch),
			IsError: true,
			Summary: fmt.Sprintf("未找到工具 %s", toolName),
		}
	}

	canonName := liveMeta.Name
	if hasRef {
		var sid string
		var epoch uint64
		if tc != nil {
			sid, epoch = tc.SessionID, tc.ContextEpoch
		}
		if vErr := agent.VerifyDeferredRef(ref, sid, epoch, liveMeta); vErr != nil {
			return agent.ToolOutput{
				Content: vErr.Error(),
				IsError: true,
				Status:  "denied",
				Summary: fmt.Sprintf("%s: 引用已失效", canonName),
			}
		}
	}
	if tc != nil && tc.StepToolGens != nil {
		if expectedGen, had := tc.StepToolGens[canonName]; had && expectedGen > 0 && liveMeta.InstanceGen != expectedGen {
			return agent.ToolOutput{
				Content: fmt.Sprintf("deferred tool %q rejected: plugin %q instanceGen %d != live %d", canonName, liveMeta.PluginID, expectedGen, liveMeta.InstanceGen),
				IsError: true,
				Status:  "denied",
				Summary: fmt.Sprintf("%s: 插件实例代际已变更", canonName),
			}
		}
	}

	if tc != nil && tc.HasStepToolLimit {
		if _, ok := tc.StepAllowedTools[canonName]; !ok {
			return agent.ToolOutput{
				Content: fmt.Sprintf("tool %q is not allowed in this step", canonName),
				IsError: true,
				Status:  "denied",
				Summary: fmt.Sprintf("%s: not allowed in this step", canonName),
			}
		}
	}

	targetArgsMap, ok := normalizeMCPCallArguments(argsMap["arguments"])
	if !ok {
		schemaRaw, _ := json.Marshal(target.Definition().InputSchema)
		return agent.ToolOutput{
			Content:        fmt.Sprintf(`"arguments" must be an object matching %s's input schema, so it was not called.`+"\nInput schema: %s", canonName, string(schemaRaw)),
			IsError:        true,
			Summary:        fmt.Sprintf("%s: 参数无效", canonName),
			SkipRepetition: true,
		}
	}
	targetArgsRaw, err := json.Marshal(targetArgsMap)
	if err != nil {
		return agent.ToolOutput{
			Content:        fmt.Sprintf("工具 %s 参数编码失败：%v", canonName, err),
			IsError:        true,
			Summary:        fmt.Sprintf("%s: 参数无效", canonName),
			SkipRepetition: true,
		}
	}
	if tc != nil && tc.EffectiveReadOnly && !agent.IsAllowedInPlanReadOnly(canonName, target, targetArgsRaw) {
		return agent.ToolOutput{
			Content: fmt.Sprintf("计划模式（只读）下禁止调用非只读工具：%s。", canonName),
			IsError: true,
			Status:  "denied",
			Summary: fmt.Sprintf("已拒绝 %s", canonName),
		}
	}
	if tc != nil && !tc.AllowsTool(target, targetArgsRaw) {
		return agent.ToolOutput{
			Content: fmt.Sprintf("tool %q is not allowed in this session", canonName),
			IsError: true,
			Status:  "denied",
			Summary: fmt.Sprintf("%s: not allowed in this session", canonName),
		}
	}

	if tc != nil {
		targetCall := llm.Content{
			Type:  "tool_use",
			ID:    tc.CallID,
			Name:  canonName,
			Input: targetArgsRaw,
		}
		if out, routed := tc.RunTargetTool(ctx, target, targetCall); routed {
			return out
		}
	}

	if isMCP && t.bundle != nil && t.bundle.MCP != nil {
		runCtx, denied := buildMCPRunContext(t.bundle, tc)
		res := t.bundle.MCP.ExecuteCallTool(ctx, argsMap, runCtx)
		out := mcpResultToToolOutput(ctx, res, formatMCPSummary(res, mcpEntry.ServerName+" → "+mcpEntry.RawName), denied)
		out.ResolvedName = canonName
		out.ResolvedInput = targetArgsRaw
		return out
	}
	out := target.Execute(ctx, tc, targetArgsRaw)
	out.ResolvedName = canonName
	out.ResolvedInput = targetArgsRaw
	return out
}

func resolveUnifiedTarget(bundle *Bundle, reg *agent.Registry, toolName string) (agent.Tool, agent.ToolRegistration, bool) {
	if bundle != nil && bundle.MCP != nil {
		if entry, ok := mcp.FindTool(bundle.MCP.Tools(), toolName); ok {
			wrapped := WrapMCPTool(bundle, entry)
			var instGen uint64
			if reg != nil {
				instGen = reg.PluginInstanceGen(entry.Approval.PluginNamespace)
			}
			return wrapped, agent.ToolRegistration{
				Name:        entry.Name,
				PluginID:    entry.Approval.PluginNamespace,
				InstanceGen: instGen,
				SchemaRev:   agent.ComputeToolSchemaRev(entry.LLMDefinition()),
				Tool:        wrapped,
			}, true
		}
	}
	if reg != nil {
		if regMeta, ok := reg.ToolRegistrationMeta(toolName); ok && regMeta.Tool != nil {
			return regMeta.Tool, regMeta, true
		}
	}
	return nil, agent.ToolRegistration{}, false
}

func parseDeferredToolRef(raw any) (agent.DeferredToolRef, bool, error) {
	if raw == nil {
		return agent.DeferredToolRef{}, false, nil
	}
	buf, err := json.Marshal(raw)
	if err != nil {
		return agent.DeferredToolRef{}, false, err
	}
	var ref agent.DeferredToolRef
	if err := json.Unmarshal(buf, &ref); err != nil {
		return agent.DeferredToolRef{}, false, err
	}
	return ref, true, nil
}

func normalizeMCPCallArguments(raw any) (map[string]any, bool) {
	if raw == nil {
		return map[string]any{}, true
	}
	if s, ok := raw.(string); ok {
		var parsed any
		if json.Unmarshal([]byte(s), &parsed) == nil {
			raw = parsed
		}
	}
	m, ok := raw.(map[string]any)
	if !ok || m == nil {
		return nil, false
	}
	return m, true
}
