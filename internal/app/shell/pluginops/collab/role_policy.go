// role_policy.go 实现协作子会话的无锁角色工具策略表 RolePolicyStore、提示词 Hook、专属 Owner 隔离与工具过滤器合成。
package collab

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"plume/internal/app/state"
	"plume/internal/core/agent"
	"plume/internal/core/agent/prompt"
	"plume/internal/core/session"
	collabsidechat "plume/internal/plugin/builtin/collab/sidechat"
	collabsubagents "plume/internal/plugin/builtin/collab/subagents"
	"plume/internal/plugin/runtime/capext/subsessions"
)

// RolePolicyHookName 是角色策略提示词与只读态 Hook 在 agent.Registry 中的唯一命名与命名空间标识。
const RolePolicyHookName = "plume.collab.role-policy"

// RolePolicyStore 以纯 string 键 sync.Map 维护子会话角色工具边界与附加系统提示词（零互斥锁、无 UI 指针键），
// 配置了数据目录时同步落盘，重启后由 Restore 按会话恢复。
type RolePolicyStore struct {
	policies          sync.Map // sessionID(string) -> subsessions.RoleToolPolicy
	assistantPolicies atomic.Pointer[map[string][]string]
	disk              *rolePolicyDisk // 为 nil 时策略只存内存
}

// SetAssistantPolicies 原子替换按插件 ID 索引的专属会话禁用内置工具表（源自 manifest.assistantPolicy.denyBuiltinTools）。
func (s *RolePolicyStore) SetAssistantPolicies(policies map[string][]string) {
	if s == nil {
		return
	}
	if len(policies) == 0 {
		s.assistantPolicies.Store(nil)
		return
	}
	cp := make(map[string][]string, len(policies))
	for pid, list := range policies {
		key := strings.ToLower(strings.TrimSpace(pid))
		if key == "" || len(list) == 0 {
			continue
		}
		norm := make([]string, 0, len(list))
		for _, item := range list {
			if n := strings.ToLower(strings.TrimSpace(item)); n != "" {
				norm = append(norm, n)
			}
		}
		if len(norm) > 0 {
			cp[key] = norm
		}
	}
	s.assistantPolicies.Store(&cp)
}

func (s *RolePolicyStore) denyBuiltinMap() map[string][]string {
	if s == nil {
		return nil
	}
	if ptr := s.assistantPolicies.Load(); ptr != nil {
		return *ptr
	}
	return nil
}

// NewRolePolicyStore 构造只存内存的空角色策略表。
func NewRolePolicyStore() *RolePolicyStore {
	return &RolePolicyStore{}
}

// newPersistentRolePolicyStore 构造落盘到 path 的角色策略表；path 为空或无法安全读盘时退化为只存内存。
func newPersistentRolePolicyStore(path string) *RolePolicyStore {
	return &RolePolicyStore{disk: openRolePolicyDisk(path)}
}

// Apply 登记或覆盖指定子会话的角色工具策略并排队落盘，同时满足 subsessions.CollabSubsessionConfig.ApplyRolePolicy 签名。
func (s *RolePolicyStore) Apply(_ context.Context, policy subsessions.RoleToolPolicy) error {
	if sid := strings.TrimSpace(policy.SessionID); s != nil && sid != "" {
		policy.SessionID = sid
		s.policies.Store(sid, policy)
		rec := rolePolicyRecordOf(policy)
		s.disk.update(func(saved map[string]rolePolicyRecord) bool {
			saved[sid] = rec
			return true
		})
	}
	return nil
}

// Clear 移除指定子会话的角色工具策略及其落盘记录，同时满足 subsessions.CollabSubsessionConfig.ClearRolePolicy 签名。
func (s *RolePolicyStore) Clear(_ context.Context, sessionID string) error {
	if sid := strings.TrimSpace(sessionID); s != nil && sid != "" {
		s.policies.Delete(sid)
		s.disk.update(func(saved map[string]rolePolicyRecord) bool {
			_, existed := saved[sid]
			delete(saved, sid)
			return existed
		})
	}
	return nil
}

// ClearAll 只清空内存中的全部会话策略，供运行时解绑与宿主退出调用；落盘记录保留，下次 Restore 时恢复。
func (s *RolePolicyStore) ClearAll() {
	if s == nil {
		return
	}
	s.policies.Clear()
}

// Has 报告指定子会话当前是否已登记角色工具策略。
func (s *RolePolicyStore) Has(sessionID string) bool {
	_, ok := s.Lookup(sessionID)
	return ok
}

// Lookup 查询指定子会话当前生效的角色工具策略。
func (s *RolePolicyStore) Lookup(sessionID string) (subsessions.RoleToolPolicy, bool) {
	if sid := strings.TrimSpace(sessionID); s != nil && sid != "" {
		if raw, ok := s.policies.Load(sid); ok {
			pol, valid := raw.(subsessions.RoleToolPolicy)
			return pol, valid
		}
	}
	return subsessions.RoleToolPolicy{}, false
}

// WrapToolFilter 在基础过滤器之上叠加专属 Owner 隔离、角色黑白名单（拒绝优先、完整名/短名匹配）与只读策略例外。
func (s *RolePolicyStore) WrapToolFilter(base agent.SessionToolFilter, store *session.Store) agent.SessionToolFilter {
	return func(sessionID string, t agent.Tool) bool {
		if base != nil && !base(sessionID, t) {
			return false
		}
		if t != nil && !collabOwnerScopedToolAllowed(store, sessionID, t, s.denyBuiltinMap()) {
			return false
		}
		if t == nil {
			return true
		}
		pol, ok := s.Lookup(sessionID)
		if !ok {
			// 受限会话在宿主重启或 ClearAll 后策略缺失时必须 fail-closed，拒绝暴露全部工具。
			return !isRestrictedSession(store, sessionID)
		}
		name := strings.ToLower(strings.TrimSpace(t.Definition().Name))
		shortName := name[strings.LastIndex(name, "/")+1:]
		if matchesPolicyToolList(pol.ToolDenylist, name, shortName) {
			return false
		}
		if (pol.StrictAllowlist || len(pol.ToolAllowlist) > 0) && !matchesPolicyToolList(pol.ToolAllowlist, name, shortName) {
			return false
		}
		return !pol.ReadOnly || t.ReadOnly() || shortName == collabsubagents.ToolYield || shortName == "todo_write"
	}
}

func matchesPolicyToolList(list []string, fullName, shortName string) bool {
	return slices.ContainsFunc(list, func(item string) bool {
		n := strings.ToLower(strings.TrimSpace(item))
		return n != "" && (n == fullName || n == shortName)
	})
}

type rolePolicyPromptHook struct {
	store *RolePolicyStore
}

func (h rolePolicyPromptHook) StaticPromptSections(ctx agent.PromptHookContext) []prompt.Section {
	pol, ok := h.store.Lookup(ctx.SessionID)
	if !ok || strings.TrimSpace(pol.SystemPromptAppend) == "" {
		return nil
	}
	return []prompt.Section{{
		ID:       "collab:role-policy:" + cmp.Or(strings.TrimSpace(pol.Role), "subagent"),
		Category: "role",
		Text:     strings.TrimSpace(pol.SystemPromptAppend),
	}}
}

func (rolePolicyPromptHook) DynamicPromptSections(agent.PromptHookContext) []prompt.Section {
	return nil
}

// AgentHook 返回带会话库校验的角色提示词与只读会话判定 Hook；受限会话策略缺失时默认按只读 fail-closed。
func (s *RolePolicyStore) AgentHook(store *session.Store) agent.Hook {
	return agent.Hook{
		Name:       RolePolicyHookName,
		Order:      15,
		PromptHook: rolePolicyPromptHook{store: s},
		SessionReadOnly: func(sessionID string) bool {
			pol, ok := s.Lookup(sessionID)
			if !ok {
				return isRestrictedSession(store, sessionID)
			}
			return pol.ReadOnly
		},
	}
}

func isRestrictedSession(store *session.Store, sessionID string) bool {
	sid := strings.TrimSpace(sessionID)
	if store == nil || sid == "" {
		return false
	}
	sum, err := store.Get(context.Background(), sid)
	return err == nil && sum.Restricted
}

// collabOwnerScopedToolAllowed 对专属隐藏会话归属工具执行双向 fail-closed 隔离：
// 1) 声明 sessionScope="plugin_owned" 的工具（以及内置 plume.side-chat）仅在已证实匹配 Owner 的会话内暴露；
// 2) 对内置工具按 manifest.assistantPolicy.denyBuiltinTools 单向收紧。
func collabOwnerScopedToolAllowed(store *session.Store, sessionID string, t agent.Tool, denyByOwner map[string][]string) bool {
	if t == nil {
		return true
	}
	name := strings.ToLower(strings.TrimSpace(t.Definition().Name))
	shortName := name[strings.LastIndex(name, "/")+1:]
	var meta prompt.ToolMeta
	hasMeta := false
	pluginID := ""
	if mt, ok := t.(interface{ Meta() prompt.ToolMeta }); ok {
		meta = mt.Meta()
		hasMeta = true
		pluginID = strings.ToLower(strings.TrimSpace(meta.Plugin))
	}
	wantOwner := ""
	if sc, ok := t.(interface{ SessionScope() string }); ok && strings.EqualFold(strings.TrimSpace(sc.SessionScope()), "plugin_owned") {
		wantOwner = pluginID
		if wantOwner == "" {
			if idx := strings.Index(name, "/"); idx > 0 {
				wantOwner = name[:idx]
			}
		}
	}
	if wantOwner == "" {
		if pluginID == collabsidechat.PluginID || strings.HasPrefix(name, collabsidechat.PluginID+"/") ||
			(pluginID == "" && slices.Contains([]string{
				collabsidechat.ToolReadMainChat,
				collabsidechat.ToolControlMain,
				collabsidechat.ToolDispatchTask,
				collabsidechat.ToolSendToSession,
			}, shortName)) {
			wantOwner = collabsidechat.PluginID
		}
	}
	sid := strings.TrimSpace(sessionID)
	if wantOwner != "" {
		// 因为归属无法证实时必须遵守 fail-closed，所以空存储、空会话 ID 或查库失败均拒绝暴露专属工具。
		if store == nil || sid == "" {
			return false
		}
		sum, err := store.Get(context.Background(), sid)
		return err == nil && strings.EqualFold(strings.TrimSpace(sum.Owner), wantOwner)
	}
	isBuiltinTool := (hasMeta && meta.Builtin) || pluginID == "" || pluginID == "plume.tools"
	if store != nil && sid != "" && isBuiltinTool {
		if sum, err := store.Get(context.Background(), sid); err == nil {
			owner := strings.ToLower(strings.TrimSpace(sum.Owner))
			if owner != "" {
				if denyList := denyByOwner[owner]; len(denyList) > 0 && matchesPolicyToolList(denyList, name, shortName) {
					return false
				}
			}
		}
	}
	return true
}

// ModelHarnessID 返回外部引擎模型的归属引擎标识；原生直连模型返回空串。
func ModelHarnessID(m state.ComposerModel) string {
	if !m.EngineMeta().IsExternalEngine() {
		return ""
	}
	return cmp.Or(strings.TrimSpace(m.AgentID), strings.TrimSpace(m.PluginID), strings.TrimSpace(m.ProviderID))
}
