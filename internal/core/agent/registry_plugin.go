// registry_plugin.go 扩展 Agent 工具/钩子注册表，提供按插件热启停控制、按会话维度工具过滤及会话级系统提示词钩子。
package agent

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"plume/internal/core/agent/compaction"
	"plume/internal/core/agent/prompt"
	"plume/internal/core/llm"
)

// SessionToolFilter 按目标会话动态决定某工具是否对该会话可见及可调用。
type SessionToolFilter func(sessionID string, t Tool) bool

// PromptHookContext 承载会话级提示词扩展钩子所需的只读会话与工作区上下文。
type PromptHookContext struct {
	SessionID  string
	CWD        string
	ParentID   string
	IsChild    bool
	ExtraRoots []string
}

// SessionPromptHook 是 Hook 可按需实现的会话级系统提示词扩展接口。
// StaticPromptSections 排在稳定静态区，DynamicPromptSections 排在末尾动态区；
// 两者均经 prompt/freeze.go 按 Section.ID 参与首轮冻结与跨轮 <system-update> 增量更新，绝不破坏前缀缓存。
type SessionPromptHook interface {
	StaticPromptSections(ctx PromptHookContext) []prompt.Section
	DynamicPromptSections(ctx PromptHookContext) []prompt.Section
}

type hookEntry struct {
	pluginID string
	hook     Hook
}

type toolSnapshot struct {
	tool     Tool
	pluginID string
}

// RegisterPluginTool 以插件命名空间 pluginID 注册工具；pluginID 为空表示核心内置工具（永不可停用）。
func (r *Registry) RegisterPluginTool(pluginID string, t Tool) {
	if r == nil || t == nil {
		return
	}
	name := t.Definition().Name
	if name == "" {
		return
	}
	pid := strings.TrimSpace(pluginID)

	r.mu.Lock()
	defer r.mu.Unlock()
	if r.tools == nil {
		r.tools = map[string]Tool{}
	}
	if r.toolPlugin == nil {
		r.toolPlugin = map[string]string{}
	}
	if _, exists := r.tools[name]; !exists {
		r.order = append(r.order, name)
	}
	r.tools[name] = t
	r.toolPlugin[name] = pid
}

// RegisterPluginHook 以插件命名空间 pluginID 注册循环钩子；pluginID 为空表示核心钩子。
// 具名钩子按 (pluginID, hook.Name) 原地覆盖更新，既防止热启停重复叠加，又确保重新激活后绑定最新实例。
func (r *Registry) RegisterPluginHook(pluginID string, h Hook) {
	if r == nil {
		return
	}
	pid := strings.TrimSpace(pluginID)
	name := strings.TrimSpace(h.Name)
	r.mu.Lock()
	defer r.mu.Unlock()
	if name != "" {
		for i, existing := range r.hooks {
			if existing.pluginID == pid && strings.TrimSpace(existing.hook.Name) == name {
				r.hooks[i].hook = h
				return
			}
		}
	}
	r.hooks = append(r.hooks, hookEntry{
		pluginID: pid,
		hook:     h,
	})
}

// SetPluginEnabled 在运行期热启用或热停用指定插件注册的全部工具与钩子；空 pluginID（核心）忽略。
func (r *Registry) SetPluginEnabled(pluginID string, enabled bool) {
	if r == nil {
		return
	}
	pid := strings.TrimSpace(pluginID)
	if pid == "" {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.pluginEnabled == nil {
		r.pluginEnabled = map[string]bool{}
	}
	r.pluginEnabled[pid] = enabled
}

// IsPluginEnabled 报告指定插件当前是否处于启用态；未显式设置或空 pluginID 默认返回 true。
func (r *Registry) IsPluginEnabled(pluginID string) bool {
	if r == nil {
		return true
	}
	pid := strings.TrimSpace(pluginID)
	if pid == "" {
		return true
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.isPluginEnabledLocked(pid)
}

func (r *Registry) isPluginEnabledLocked(pluginID string) bool {
	if pluginID == "" {
		return true
	}
	if r.pluginEnabled == nil {
		return true
	}
	en, ok := r.pluginEnabled[pluginID]
	if !ok {
		return true
	}
	return en
}

func (r *Registry) snapshotEnabledTools() []toolSnapshot {
	if r == nil {
		return nil
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]toolSnapshot, 0, len(r.order))
	for _, name := range r.order {
		pid := r.toolPlugin[name]
		if !r.isPluginEnabledLocked(pid) {
			continue
		}
		if t := r.tools[name]; t != nil {
			out = append(out, toolSnapshot{tool: t, pluginID: pid})
		}
	}
	return out
}

func collectFilteredTools(snaps []toolSnapshot, sessionID string, isTopLevel bool, filter SessionToolFilter) ([]llm.ToolDefinition, map[string]prompt.ToolMeta) {
	defs := make([]llm.ToolDefinition, 0, len(snaps))
	metas := make(map[string]prompt.ToolMeta, len(snaps))
	for _, s := range snaps {
		if !isTopLevel {
			if tl, ok := s.tool.(TopLevelOnlyTool); ok && tl.TopLevelOnly() {
				continue
			}
		}
		if filter != nil && !filter(sessionID, s.tool) {
			continue
		}
		def := s.tool.Definition()
		defs = append(defs, def)
		if mp, ok := s.tool.(ToolMetadataProvider); ok {
			m := mp.Meta()
			if m.Name == "" {
				m.Name = def.Name
			}
			if m.Plugin == "" && s.pluginID != "" {
				m.Plugin = s.pluginID
			}
			metas[def.Name] = m
		} else {
			metas[def.Name] = prompt.ToolMeta{
				Name:    def.Name,
				Plugin:  s.pluginID,
				Builtin: strings.HasPrefix(s.pluginID, "plume."),
			}
		}
	}
	return prompt.SortTools(defs, metas), metas
}

// DefinitionsForSession 返回指定会话在插件启停、顶层会话资格与 filter 过滤后、经 4 组确定性排序的工具定义列表。
func (r *Registry) DefinitionsForSession(sessionID string, isTopLevel bool, filter SessionToolFilter) []llm.ToolDefinition {
	if r == nil {
		return nil
	}
	snaps := r.snapshotEnabledTools()
	defs, _ := collectFilteredTools(snaps, sessionID, isTopLevel, filter)
	return defs
}

// ToolMetasForSession 返回指定会话在插件启停、顶层会话资格与 filter 过滤后、按确定性顺序排列的工具元数据列表。
func (r *Registry) ToolMetasForSession(sessionID string, isTopLevel bool, filter SessionToolFilter) []prompt.ToolMeta {
	if r == nil {
		return nil
	}
	snaps := r.snapshotEnabledTools()
	sorted, metas := collectFilteredTools(snaps, sessionID, isTopLevel, filter)
	out := make([]prompt.ToolMeta, 0, len(sorted))
	for _, d := range sorted {
		out = append(out, metas[d.Name])
	}
	return out
}

// LookupFor 查找指定会话允许调用的工具；若所属插件已停用或被 filter 拒绝则返回 false。
func (r *Registry) LookupFor(sessionID, name string, filter SessionToolFilter) (Tool, bool) {
	if r == nil {
		return nil, false
	}
	r.mu.RLock()
	t, ok := r.tools[name]
	pid := r.toolPlugin[name]
	enabled := r.isPluginEnabledLocked(pid)
	r.mu.RUnlock()
	if !ok || t == nil || !enabled {
		return nil, false
	}
	if filter != nil && !filter(sessionID, t) {
		return nil, false
	}
	return t, true
}

func (r *Registry) enabledHooks() []Hook {
	if r == nil {
		return nil
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]Hook, 0, len(r.hooks))
	for _, entry := range r.hooks {
		if !r.isPluginEnabledLocked(entry.pluginID) {
			continue
		}
		out = append(out, entry.hook)
	}
	return out
}

// SetSessionToolFilter 注入 Agent 级会话工具过滤函数（与 TurnRequest.ToolFilter 按逻辑与组合生效）。
func (a *Agent) SetSessionToolFilter(filter SessionToolFilter) {
	a.alwaysMu.Lock()
	a.toolFilter = filter
	a.alwaysMu.Unlock()
}

func (a *Agent) effectiveToolFilter(reqFilter SessionToolFilter) SessionToolFilter {
	a.alwaysMu.Lock()
	globalFilter := a.toolFilter
	a.alwaysMu.Unlock()
	if globalFilter == nil {
		return reqFilter
	}
	if reqFilter == nil {
		return globalFilter
	}
	return func(sessionID string, t Tool) bool {
		return globalFilter(sessionID, t) && reqFilter(sessionID, t)
	}
}

func (a *Agent) resolveTurnTools(req TurnRequest, isTopLevel bool) ([]llm.ToolDefinition, []prompt.ToolMeta, []Hook) {
	if a.registry == nil || req.DisableTools {
		return nil, nil, nil
	}
	filter := a.effectiveToolFilter(req.ToolFilter)
	return a.registry.DefinitionsForSession(req.SessionID, isTopLevel, filter),
		a.registry.ToolMetasForSession(req.SessionID, isTopLevel, filter),
		a.registry.Hooks()
}

func (a *Agent) lookupToolFor(tc *ToolContext, name string) (Tool, bool) {
	if a.registry == nil {
		return nil, false
	}
	if tc == nil {
		return a.registry.Lookup(name)
	}
	return a.registry.LookupFor(tc.SessionID, name, tc.toolFilter)
}

func (a *Agent) definitionsFor(tc *ToolContext) []llm.ToolDefinition {
	if a.registry == nil {
		return nil
	}
	if tc == nil {
		return a.registry.Definitions()
	}
	return a.registry.DefinitionsForSession(tc.SessionID, tc.IsTopLevel, tc.toolFilter)
}

func buildPromptHookContext(req TurnRequest) PromptHookContext {
	return PromptHookContext{
		SessionID:  req.SessionID,
		CWD:        req.Scope.CWD,
		ParentID:   req.Prompt.ParentID,
		IsChild:    req.Prompt.IsSubsession || strings.TrimSpace(req.Prompt.ParentID) != "",
		ExtraRoots: slices.Clone(req.Scope.ExtraRoots),
	}
}

// appendSessionPromptSections 收集各已启用 Hook 挂载的 SessionPromptHook 静态或动态段落。
// 为保证跨轮 diff 稳定，省略空正文段落并自动为空 ID 段落补齐确定性前缀标识。
func appendSessionPromptSections(sections []prompt.Section, pctx PromptHookContext, hooks []Hook, dynamic bool) []prompt.Section {
	kind := "static"
	if dynamic {
		kind = "dynamic"
	}
	for i, h := range hooks {
		if h.PromptHook == nil {
			continue
		}
		var extras []prompt.Section
		if dynamic {
			extras = h.PromptHook.DynamicPromptSections(pctx)
		} else {
			extras = h.PromptHook.StaticPromptSections(pctx)
		}
		hookName := strings.TrimSpace(h.Name)
		if hookName == "" {
			hookName = fmt.Sprintf("hook_%d", i)
		}
		for j, sec := range extras {
			text := strings.TrimSpace(sec.Text)
			if text == "" {
				continue
			}
			sec.Text = text
			if strings.TrimSpace(sec.ID) == "" {
				sec.ID = fmt.Sprintf("hook:%s:%s_%d", hookName, kind, j)
			}
			sections = append(sections, sec)
		}
	}
	return sections
}

// buildContextBreakdownInput 按工具元数据与段落类别构造上下文多段估算输入，区分系统工具、MCP、子智能体与外部插件。
func buildContextBreakdownInput(prepared preparedStepContext, toolDefs []llm.ToolDefinition, measured int, now time.Time) compaction.BreakdownInput {
	secs := make([]compaction.SectionInput, 0, len(prepared.Sections))
	for _, s := range prepared.Sections {
		secs = append(secs, compaction.SectionInput{ID: s.ID, Category: s.Category, Text: s.Text})
	}
	metaByName := make(map[string]prompt.ToolMeta, len(prepared.ToolMetas))
	for _, m := range prepared.ToolMetas {
		metaByName[m.Name] = m
	}
	var builtinTools, mcpTools, subagentTools, pluginTools []llm.ToolDefinition
	for _, def := range toolDefs {
		m := metaByName[def.Name]
		switch {
		case m.Category == "mcp" || m.Plugin == "plume.mcp" || strings.HasPrefix(def.Name, "mcp__"):
			mcpTools = append(mcpTools, def)
		case m.Plugin == "plume.subagents":
			subagentTools = append(subagentTools, def)
		case !m.Builtin && m.Plugin != "" && !strings.HasPrefix(m.Plugin, "plume."):
			pluginTools = append(pluginTools, def)
		default:
			builtinTools = append(builtinTools, def)
		}
	}
	return compaction.BreakdownInput{
		Sections:      secs,
		MemoryFiles:   prepared.MemoryFiles,
		BuiltinTools:  builtinTools,
		MCPTools:      mcpTools,
		SubagentTools: subagentTools,
		PluginTools:   pluginTools,
		Messages:      prepared.Messages,
		MeasuredTot:   measured,
		Now:           now,
	}
}
