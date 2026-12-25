// role_policy.go 实现协作子会话的无锁角色工具策略表 RolePolicyStore、只读态 Hook、专属 Owner 隔离与工具过滤器合成。
package collab

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/app/state"
	"plume/internal/core/agent"
	"plume/internal/core/agent/prompt"
	"plume/internal/core/session"
	collabsidechat "plume/internal/plugin/builtin/collab/sidechat"
	collabsubagents "plume/internal/plugin/builtin/collab/subagents"
	"plume/internal/plugin/runtime/capext/subsessions"
)

// RolePolicyHookName 是角色策略只读态 Hook 在 agent.Registry 中的唯一命名与命名空间标识。
const RolePolicyHookName = "plume.collab.role-policy"

// RolePolicyStore 以纯 string 键 sync.Map 维护子会话角色工具边界、全量 RoleDecl 声明与附加系统提示词（零互斥锁、无 UI 指针键），
// 配置了数据目录时同步落盘，重启后由 Restore 按会话恢复，并通过 RoleBindingForSession 投影给 agent.ContextResolver。
type RolePolicyStore struct {
	policies          sync.Map // sessionID(string) -> storedRolePolicy
	assistantPolicies atomic.Pointer[map[string][]string]
	declaredRoles     atomic.Pointer[map[string]map[string]pluginapi.RoleDecl]
	disk              *rolePolicyDisk // 为 nil 时策略只存内存
}

// storedRolePolicy 保存会话绑定的完整角色策略（三态 AllowTools 与 RoleDecl 全部约束字段）。
type storedRolePolicy struct {
	SessionID          string
	Role               string
	PluginID           string
	Origin             string
	Duty               string
	PersonaPolicy      string
	ReadOnly           bool
	PermissionCeiling  string
	MemoryAccess       string
	Interactions       []string
	AllowTools         *[]string
	DenyTools          []string
	SystemPromptAppend string
}

func storedPolicyFromSubsession(policy subsessions.RoleToolPolicy) storedRolePolicy {
	var allow *[]string
	if policy.StrictAllowlist || len(policy.ToolAllowlist) > 0 {
		cp := make([]string, len(policy.ToolAllowlist))
		copy(cp, policy.ToolAllowlist)
		allow = &cp
	}
	return storedRolePolicy{
		SessionID:          strings.TrimSpace(policy.SessionID),
		Role:               strings.TrimSpace(policy.Role),
		ReadOnly:           policy.ReadOnly,
		AllowTools:         allow,
		DenyTools:          slices.Clone(policy.ToolDenylist),
		SystemPromptAppend: strings.TrimSpace(policy.SystemPromptAppend),
	}
}

func (p storedRolePolicy) toSubsessionPolicy() subsessions.RoleToolPolicy {
	out := subsessions.RoleToolPolicy{
		SessionID:          p.SessionID,
		Role:               p.Role,
		ReadOnly:           p.ReadOnly,
		ToolDenylist:       slices.Clone(p.DenyTools),
		SystemPromptAppend: cmp.Or(strings.TrimSpace(p.SystemPromptAppend), strings.TrimSpace(p.Duty)),
	}
	if p.AllowTools != nil {
		out.StrictAllowlist = true
		out.ToolAllowlist = make([]string, len(*p.AllowTools))
		copy(out.ToolAllowlist, *p.AllowTools)
	}
	return out
}

func (p storedRolePolicy) toRoleBinding() *agent.RoleBinding {
	duty := strings.TrimSpace(p.Duty)
	extra := strings.TrimSpace(p.SystemPromptAppend)
	if duty == "" {
		duty = extra
		extra = ""
	} else if extra == duty {
		extra = ""
	}
	origin := strings.TrimSpace(p.Origin)
	if origin == "" {
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(p.PluginID)), "plume.") {
			origin = "builtin"
		} else if strings.TrimSpace(p.PluginID) != "" {
			origin = "plugin"
		}
	}
	return &agent.RoleBinding{
		ID:                strings.TrimSpace(p.Role),
		Duty:              duty,
		ExtraRules:        extra,
		Origin:            origin,
		PluginID:          strings.TrimSpace(p.PluginID),
		PersonaPolicy:     strings.TrimSpace(p.PersonaPolicy),
		ReadOnly:          p.ReadOnly,
		PermissionCeiling: normalizePermissionCeiling(p.PermissionCeiling),
		MemoryAccess:      strings.TrimSpace(p.MemoryAccess),
		AllowTools:        cloneStringSlicePtr(p.AllowTools),
		DenyTools:         slices.Clone(p.DenyTools),
		Interactions:      slices.Clone(p.Interactions),
	}
}

func normalizePermissionCeiling(raw string) agent.PermissionMode {
	switch m := agent.PermissionMode(strings.ToLower(strings.TrimSpace(raw))); m {
	case agent.PermissionAsk, agent.PermissionAuto, agent.PermissionBypass:
		return m
	default:
		return ""
	}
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

// SetDeclaredRoles 原子替换按插件 ID 与角色 ID 索引的清单声明式角色目录（源自 manifest.roles）。
func (s *RolePolicyStore) SetDeclaredRoles(rolesByPlugin map[string][]pluginapi.RoleDecl) {
	if s == nil {
		return
	}
	if len(rolesByPlugin) == 0 {
		s.declaredRoles.Store(nil)
		return
	}
	cp := make(map[string]map[string]pluginapi.RoleDecl, len(rolesByPlugin))
	for pid, list := range rolesByPlugin {
		pKey := strings.ToLower(strings.TrimSpace(pid))
		if pKey == "" || len(list) == 0 {
			continue
		}
		byRole := make(map[string]pluginapi.RoleDecl, len(list))
		for _, decl := range list {
			rKey := strings.ToLower(strings.TrimSpace(decl.ID))
			if rKey == "" {
				continue
			}
			cloned := decl
			if decl.AllowTools != nil {
				allow := slices.Clone(*decl.AllowTools)
				cloned.AllowTools = &allow
			}
			cloned.DenyTools = slices.Clone(decl.DenyTools)
			cloned.Interactions = slices.Clone(decl.Interactions)
			byRole[rKey] = cloned
		}
		if len(byRole) > 0 {
			cp[pKey] = byRole
		}
	}
	if len(cp) == 0 {
		s.declaredRoles.Store(nil)
		return
	}
	s.declaredRoles.Store(&cp)
}

// LookupDeclaredRole 从当前已启用插件的清单角色目录中查询指定插件声明的角色契约。
func (s *RolePolicyStore) LookupDeclaredRole(pluginID, roleID string) (pluginapi.RoleDecl, bool) {
	if s == nil {
		return pluginapi.RoleDecl{}, false
	}
	ptr := s.declaredRoles.Load()
	if ptr == nil {
		return pluginapi.RoleDecl{}, false
	}
	byRole := (*ptr)[strings.ToLower(strings.TrimSpace(pluginID))]
	if len(byRole) == 0 {
		return pluginapi.RoleDecl{}, false
	}
	decl, ok := byRole[strings.ToLower(strings.TrimSpace(roleID))]
	if !ok {
		return pluginapi.RoleDecl{}, false
	}
	if decl.AllowTools != nil {
		allow := slices.Clone(*decl.AllowTools)
		decl.AllowTools = &allow
	}
	decl.DenyTools = slices.Clone(decl.DenyTools)
	decl.Interactions = slices.Clone(decl.Interactions)
	return decl, true
}

// ApplyForStore 返回绑定会话库的 ApplyRolePolicy 回调：在子会话启动写入角色策略时，
// 按经网关鉴权的调用方插件（或会话 Owner）查询清单声明式 RoleDecl，对只读、黑白名单与职责做单向收紧并落盘。
func (s *RolePolicyStore) ApplyForStore(store *session.Store) func(context.Context, subsessions.RoleToolPolicy) error {
	return func(ctx context.Context, policy subsessions.RoleToolPolicy) error {
		pid := subsessions.CollabCallerPluginFromContext(ctx)
		if pid == "" && store != nil && strings.TrimSpace(policy.SessionID) != "" {
			if sum, err := store.Get(ctx, strings.TrimSpace(policy.SessionID)); err == nil {
				pid = strings.TrimSpace(sum.Owner)
			}
		}
		return s.ApplyWithDeclaredRole(ctx, pid, policy)
	}
}

// ApplyWithDeclaredRole 将启动请求生成的角色工具策略与插件清单声明的 RoleDecl 全部约束字段做单向收紧后落盘：
// ReadOnly 只能 false->true、DenyTools 取并集、AllowTools 取交集（三态 *[]string 无损保留空集语义），
// 并完整持久化和投影 Duty、PersonaPolicy、PermissionCeiling、MemoryAccess 与 Interactions。
func (s *RolePolicyStore) ApplyWithDeclaredRole(ctx context.Context, pluginID string, policy subsessions.RoleToolPolicy) error {
	if s == nil {
		return nil
	}
	pid := strings.TrimSpace(pluginID)
	sp := storedPolicyFromSubsession(policy)
	if sp.SessionID == "" {
		return nil
	}
	sp.PluginID = pid
	roleID := sp.Role
	if roleID == "" {
		roleID = pid
	}
	if decl, ok := s.LookupDeclaredRole(pid, roleID); ok {
		sp = tightenStoredPolicyWithDeclaredRole(sp, decl)
	}
	return s.storePolicy(sp)
}

func tightenStoredPolicyWithDeclaredRole(sp storedRolePolicy, decl pluginapi.RoleDecl) storedRolePolicy {
	if sp.Role == "" {
		sp.Role = strings.TrimSpace(decl.ID)
	}
	sp.Duty = strings.TrimSpace(decl.Duty)
	sp.PersonaPolicy = strings.TrimSpace(decl.PersonaPolicy)
	sp.PermissionCeiling = strings.TrimSpace(decl.PermissionCeiling)
	sp.MemoryAccess = strings.TrimSpace(decl.MemoryAccess)
	sp.Interactions = slices.Clone(decl.Interactions)
	sp.ReadOnly = sp.ReadOnly || decl.ReadOnly

	// 拒绝名单取并集（去重）。
	if len(decl.DenyTools) > 0 {
		seen := make(map[string]struct{}, len(sp.DenyTools)+len(decl.DenyTools))
		merged := make([]string, 0, len(sp.DenyTools)+len(decl.DenyTools))
		for _, raw := range sp.DenyTools {
			if k := strings.ToLower(strings.TrimSpace(raw)); k != "" {
				if _, dup := seen[k]; !dup {
					seen[k] = struct{}{}
					merged = append(merged, raw)
				}
			}
		}
		for _, raw := range decl.DenyTools {
			if k := strings.ToLower(strings.TrimSpace(raw)); k != "" {
				if _, dup := seen[k]; !dup {
					seen[k] = struct{}{}
					merged = append(merged, raw)
				}
			}
		}
		sp.DenyTools = merged
	}

	// 允许名单单向交集收紧：显式空集 &[]string{} 或无交集均保持非 nil 空切片指针，禁止全部工具。
	if decl.AllowTools != nil {
		declAllow := *decl.AllowTools
		if sp.AllowTools != nil {
			baseAllow := *sp.AllowTools
			intersected := make([]string, 0, min(len(baseAllow), len(declAllow)))
			seen := make(map[string]struct{}, len(declAllow))
			addUnique := func(item string) {
				k := strings.ToLower(strings.TrimSpace(item))
				if k == "" {
					return
				}
				if _, dup := seen[k]; !dup {
					seen[k] = struct{}{}
					intersected = append(intersected, item)
				}
			}
			for _, pRaw := range baseAllow {
				pNorm := strings.ToLower(strings.TrimSpace(pRaw))
				if pNorm == "" {
					continue
				}
				pShort := pNorm[strings.LastIndex(pNorm, "/")+1:]
				if matchesPolicyToolList(declAllow, pNorm, pShort) {
					addUnique(pRaw)
					continue
				}
				for _, dRaw := range declAllow {
					dNorm := strings.ToLower(strings.TrimSpace(dRaw))
					if dNorm != "" && dNorm[strings.LastIndex(dNorm, "/")+1:] == pNorm {
						addUnique(dRaw)
					}
				}
			}
			sp.AllowTools = &intersected
		} else {
			cp := make([]string, len(declAllow))
			copy(cp, declAllow)
			sp.AllowTools = &cp
		}
	}

	if sp.SystemPromptAppend == "" && sp.Duty != "" {
		sp.SystemPromptAppend = sp.Duty
	}
	return sp
}

// NewRolePolicyStore 构造只存内存的空角色策略表。
func NewRolePolicyStore() *RolePolicyStore {
	return &RolePolicyStore{}
}

// newPersistentRolePolicyStore 构造落盘到 path 的角色策略表；path 为空或无法安全读盘时退化为只存内存。
func newPersistentRolePolicyStore(path string) *RolePolicyStore {
	return &RolePolicyStore{disk: openRolePolicyDisk(path)}
}

func (s *RolePolicyStore) storePolicy(sp storedRolePolicy) error {
	if s == nil || sp.SessionID == "" {
		return nil
	}
	s.policies.Store(sp.SessionID, sp)
	rec := rolePolicyRecordOf(sp)
	s.disk.update(func(saved map[string]rolePolicyRecord) bool {
		saved[sp.SessionID] = rec
		return true
	})
	return nil
}

// Apply 登记或覆盖指定子会话的角色工具策略并排队落盘，同时满足 subsessions.CollabSubsessionConfig.ApplyRolePolicy 签名。
func (s *RolePolicyStore) Apply(_ context.Context, policy subsessions.RoleToolPolicy) error {
	sp := storedPolicyFromSubsession(policy)
	return s.storePolicy(sp)
}

// RoleBindingForSession 将指定会话已持久化且经声明式角色收紧的完整策略投影为 agent.RoleBinding；
// 未绑定角色策略的会话返回 nil。
func (s *RolePolicyStore) RoleBindingForSession(sessionID string) *agent.RoleBinding {
	sp, ok := s.lookupStored(sessionID)
	if !ok {
		return nil
	}
	return sp.toRoleBinding()
}

func (s *RolePolicyStore) lookupStored(sessionID string) (storedRolePolicy, bool) {
	if sid := strings.TrimSpace(sessionID); s != nil && sid != "" {
		if raw, ok := s.policies.Load(sid); ok {
			sp, valid := raw.(storedRolePolicy)
			return sp, valid
		}
	}
	return storedRolePolicy{}, false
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
	sp, ok := s.lookupStored(sessionID)
	if !ok {
		return subsessions.RoleToolPolicy{}, false
	}
	return sp.toSubsessionPolicy(), true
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

// AgentHook 返回带会话库校验的只读会话判定 Hook；受限会话策略缺失时默认按只读 fail-closed。
// 角色职责文本统一经 RoleBindingForSession 投影至 S1 <plume:role>，不再通过 PromptHook 重复注入。
func (s *RolePolicyStore) AgentHook(store *session.Store) agent.Hook {
	return agent.Hook{
		Name:  RolePolicyHookName,
		Order: 15,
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

// AttachAgent 向 Agent 内核挂载角色策略工具过滤器、角色提示词/只读 Hook 与 RoleResolver，返回幂等解绑闭包。
func (s *RolePolicyStore) AttachAgent(ag *agent.Kernel, pluginRT interface {
	ToolFilter() agent.SessionToolFilter
}, store *session.Store) func() {
	if s == nil || ag == nil {
		return func() {}
	}
	prevFilter := ag.SessionToolFilter()
	base := prevFilter
	if pluginRT != nil {
		base = ag.EffectiveToolFilter(pluginRT.ToolFilter())
	}
	ag.SetSessionToolFilter(s.WrapToolFilter(base, store))
	prevResolver := ag.RoleResolver()
	ag.SetRoleResolver(s.RoleBindingForSession)
	hookRegistered := false
	if reg := ag.Registry(); reg != nil {
		// 使用具名插件命名空间注册，确保解除运行时绑定时可通过 RemovePluginHook 彻底卸载。
		reg.RegisterPluginHook(RolePolicyHookName, s.AgentHook(store))
		hookRegistered = true
	}
	return func() {
		ag.SetSessionToolFilter(prevFilter)
		ag.SetRoleResolver(prevResolver)
		if hookRegistered {
			if reg := ag.Registry(); reg != nil {
				reg.RemovePluginHook(RolePolicyHookName, RolePolicyHookName)
			}
		}
	}
}

// ModelHarnessID 返回外部引擎模型的归属引擎标识；原生直连模型返回空串。
func ModelHarnessID(m state.ComposerModel) string {
	if !m.EngineMeta().IsExternalEngine() {
		return ""
	}
	return cmp.Or(strings.TrimSpace(m.AgentID), strings.TrimSpace(m.PluginID), strings.TrimSpace(m.ProviderID))
}
