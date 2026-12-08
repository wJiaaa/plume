// registry.go 实现微内核线程安全工具与钩子注册表，支持按插件热启停、按会话维度工具过滤与确定性 4 组排序。
package agent

import (
	"cmp"
	"slices"
	"strings"
	"sync"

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

// Registry 保存已注册的工具与钩子，线程安全，支持按插件启停与按会话过滤。
type Registry struct {
	mu            sync.RWMutex
	order         []string
	tools         map[string]Tool
	toolPlugin    map[string]string
	hooks         []hookEntry
	pluginEnabled map[string]bool
}

// NewRegistry 创建空的工具与钩子注册表。
func NewRegistry() *Registry {
	return &Registry{
		tools:         map[string]Tool{},
		toolPlugin:    map[string]string{},
		pluginEnabled: map[string]bool{},
	}
}

// RegisterTool 注册核心内置工具（永不可热停用）。
func (r *Registry) RegisterTool(t Tool) {
	r.RegisterPluginTool("", t)
}

// RegisterHook 注册核心循环钩子（永不可热停用）。
func (r *Registry) RegisterHook(h Hook) {
	r.RegisterPluginHook("", h)
}

// SyncPrefixedTools 原子替换所有指定前缀的已注册工具：先移除全部旧前缀工具，再按顺序注册新工具。
// prefix 为空时不执行删除，避免误清核心内置工具。
func (r *Registry) SyncPrefixedTools(prefix string, tools []Tool) {
	if r == nil || prefix == "" {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.tools == nil {
		r.tools = map[string]Tool{}
	}
	if r.toolPlugin == nil {
		r.toolPlugin = map[string]string{}
	}
	kept := make([]string, 0, len(r.order)+len(tools))
	for _, name := range r.order {
		if strings.HasPrefix(name, prefix) {
			delete(r.tools, name)
			delete(r.toolPlugin, name)
			continue
		}
		kept = append(kept, name)
	}
	r.order = kept
	for _, t := range tools {
		if t == nil {
			continue
		}
		name := t.Definition().Name
		if name == "" {
			continue
		}
		if _, exists := r.tools[name]; !exists {
			r.order = append(r.order, name)
		}
		r.tools[name] = t
		r.toolPlugin[name] = ""
	}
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

// RemovePluginHook 移除指定插件命名空间下的单个具名钩子；空 pluginID 或空 hookName 忽略。
func (r *Registry) RemovePluginHook(pluginID, hookName string) {
	pid, name := strings.TrimSpace(pluginID), strings.TrimSpace(hookName)
	if r == nil || pid == "" || name == "" {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	kept := make([]hookEntry, 0, len(r.hooks))
	for _, entry := range r.hooks {
		if entry.pluginID != pid || strings.TrimSpace(entry.hook.Name) != name {
			kept = append(kept, entry)
		}
	}
	r.hooks = kept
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
	if pluginID == "" || r.pluginEnabled == nil {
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

// Definitions 返回经 4 组确定性规则排序后的工具定义列表，以保证多轮之间工具表顺序与前缀缓存稳定。
func (r *Registry) Definitions() []llm.ToolDefinition { return r.DefinitionsForSession("", true, nil) }

// DefinitionsFor 按顶层会话资格过滤并返回确定性排序后的工具定义列表（非顶层隐藏 TopLevelOnly 工具）。
func (r *Registry) DefinitionsFor(isTopLevel bool) []llm.ToolDefinition {
	return r.DefinitionsForSession("", isTopLevel, nil)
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

// ToolMetas 返回按当前确定性顺序排列的全部工具元数据，供系统提示词动态点名写文件与命令工具。
func (r *Registry) ToolMetas() []prompt.ToolMeta { return r.ToolMetasForSession("", true, nil) }

// ToolMetasFor 按顶层会话资格过滤并返回与 DefinitionsFor 顺序一致的工具元数据列表。
func (r *Registry) ToolMetasFor(isTopLevel bool) []prompt.ToolMeta {
	return r.ToolMetasForSession("", isTopLevel, nil)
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

// Lookup 按工具名查找当前已启用的工具。
func (r *Registry) Lookup(name string) (Tool, bool) {
	return r.LookupFor("", name, nil)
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

// Hooks 返回当前所有已启用插件的钩子快照，按 Order 稳定升序排列。
func (r *Registry) Hooks() []Hook {
	return r.enabledHooks()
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
	slices.SortStableFunc(out, func(a, b Hook) int {
		return cmp.Compare(a.Order, b.Order)
	})
	return out
}
