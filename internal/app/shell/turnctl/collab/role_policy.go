// role_policy.go 通过匿名内嵌 L1 *rolepolicy.Store 构造 L3 角色策略宿主（零 sync.Mutex、零 1:1 透传壳），
// 仅保留 Agent 投影、工具过滤包装、会话库按需恢复/修剪与严格模型解析。
package collab

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"plume/internal/app/state"
	"plume/internal/app/state/kit/pane"
	"plume/internal/core/agent"
	"plume/internal/core/agent/delivery/rolepolicy"
	"plume/internal/core/agent/prompt"
	"plume/internal/core/session"
)

const rolePolicyPruneLookup = 2 * time.Second

// RolePolicyHost 匿名内嵌 L1 *rolepolicy.Store 直接暴露策略读写与声明目录，
// 仅叠加 L3 所需的按会话库恢复/修剪、Agent RoleBinding/策略只读解析/ToolFilter 装配与无锁内存重载标记。
type RolePolicyHost struct {
	*rolepolicy.Store
	clearedMemory atomic.Bool
}

// NewMemoryRolePolicyHost 构造纯内存角色策略宿主。
func NewMemoryRolePolicyHost() *RolePolicyHost {
	return &RolePolicyHost{Store: rolepolicy.NewMemoryStore()}
}

// NewRolePolicyHost 构造绑定磁盘路径的角色策略宿主；path 为空时退化为纯内存，
// 坏文件或旧版格式由 L1 rolepolicy.OpenStore 自动备份为 .corrupt-<ts>.bak 并保留失忆降级，
// 目录占位或不可读路径自动退化为纯内存且绝不覆写原路径。
func NewRolePolicyHost(path string) *RolePolicyHost {
	trimmed := strings.TrimSpace(path)
	if trimmed == "" {
		return NewMemoryRolePolicyHost()
	}
	st, err := rolepolicy.OpenStore(trimmed)
	if err != nil {
		logCollabErr("load role policies", trimmed, err)
	}
	if st == nil {
		st = rolepolicy.NewMemoryStore()
	}
	return &RolePolicyHost{Store: st}
}

// ApplyForStore 结合显式调用方归属或会话库中的 Owner 归属，对非受限与受限会话统一执行声明式角色单向收紧并落盘。
func (h *RolePolicyHost) ApplyForStore(
	ctx context.Context,
	store *session.Store,
	callerOwner string,
	sessionID string,
	spec rolepolicy.RoleSpec,
) (rolepolicy.RoleSpec, error) {
	if h == nil || h.Store == nil || strings.TrimSpace(sessionID) == "" {
		return rolepolicy.RoleSpec{}, nil
	}
	owner := strings.TrimSpace(callerOwner)
	if owner == "" && store != nil {
		if sum, err := store.Get(ctx, strings.TrimSpace(sessionID)); err == nil {
			owner = strings.TrimSpace(sum.Owner)
		}
	}
	return h.ApplyTightened(sessionID, owner, spec)
}

// ClearAll 仅清空内存中的策略表并标记待重载（磁盘记录保留，下次 Restore 按需恢复）。
func (h *RolePolicyHost) ClearAll() {
	if h == nil || h.Store == nil {
		return
	}
	h.clearedMemory.Store(true)
	h.ClearMemory()
}

// Restore 在运行时挂载时按需重载磁盘策略（仅在 ClearAll 清空内存后触发 Reload，绝不冲掉构造期捕获的损坏失忆标记），
// 并剔除会话库中已确认不存在的陈旧会话策略（查库错误或损坏态下绝不误删）。
func (h *RolePolicyHost) Restore(store *session.Store) {
	if h == nil || h.Store == nil {
		return
	}
	if h.clearedMemory.Swap(false) && h.Path() != "" && !h.IsDiskDisabled() {
		if err := h.Reload(); err != nil {
			logCollabErr("reload role policies", h.Path(), err)
		}
	}
	if store == nil || h.IsCorrupt() {
		return
	}
	if _, err := h.Prune(func(sessionID string) bool {
		return !rolePolicySessionGone(store, sessionID)
	}); err != nil {
		logCollabErr("prune role policies", h.Path(), err)
	}
}

// RoleBindingForSession 将指定会话已持久化且经声明式角色收紧的完整策略投影为 agent.RoleBinding。
func (h *RolePolicyHost) RoleBindingForSession(sessionID string) *agent.RoleBinding {
	if h == nil || h.Store == nil {
		return nil
	}
	rb := h.Binding(sessionID)
	if rb == nil {
		return nil
	}
	return &agent.RoleBinding{
		ID:                rb.ID,
		Duty:              rb.Duty,
		ExtraRules:        rb.ExtraRules,
		Origin:            rb.Origin,
		PluginID:          rb.Owner,
		PersonaPolicy:     rb.PersonaPolicy,
		ReadOnly:          rb.ReadOnly,
		PermissionCeiling: normalizeAgentPermissionCeiling(rb.PermissionCeiling),
		MemoryAccess:      rb.MemoryAccess,
		AllowTools:        rolepolicy.CloneStringSlicePtr(rb.AllowTools),
		DenyTools:         slices.Clone(rb.DenyTools),
		Interactions:      slices.Clone(rb.Interactions),
	}
}

// WrapToolFilter 在基础过滤器之上直接复用 L1 rolepolicy.Store.AllowsTool，
// 统一执行 plugin_owned 归属隔离、禁用内置工具、拒绝优先、三态白名单与只读/损坏态 fail-closed（零特定插件硬编码）。
func (h *RolePolicyHost) WrapToolFilter(base agent.SessionToolFilter, store *session.Store) agent.SessionToolFilter {
	return func(sessionID string, t agent.Tool) bool {
		if base != nil && !base(sessionID, t) {
			return false
		}
		if t == nil {
			return true
		}
		var st *rolepolicy.Store
		if h != nil {
			st = h.Store
		}
		return st.AllowsTool(sessionID, toolDescriptorOf(t), sessionContextFromStore(store, sessionID))
	}
}

// IsSessionPolicyReadOnly 基于 L1 rolepolicy.Store 判定会话是否处于策略只读态（含受限与损坏失忆 fail-closed）。
func (h *RolePolicyHost) IsSessionPolicyReadOnly(store *session.Store, sessionID string) bool {
	var st *rolepolicy.Store
	if h != nil {
		st = h.Store
	}
	return st.IsSessionReadOnly(sessionID, sessionContextFromStore(store, sessionID))
}

// AttachAgent 向 Agent 内核挂载角色策略工具过滤器、RoleResolver 与 PolicyReadOnlyResolver，返回幂等解绑闭包。
func (h *RolePolicyHost) AttachAgent(ag *agent.Kernel, baseToolFilter agent.SessionToolFilter, store *session.Store) func() {
	if h == nil || ag == nil {
		return func() {}
	}
	prevFilter := ag.SessionToolFilter()
	base := prevFilter
	if baseToolFilter != nil {
		base = ag.EffectiveToolFilter(baseToolFilter)
	}
	ag.SetSessionToolFilter(h.WrapToolFilter(base, store))
	prevResolver := ag.RoleResolver()
	ag.SetRoleResolver(h.RoleBindingForSession)
	prevPolicyRO := ag.PolicyReadOnlyResolver()
	ag.SetPolicyReadOnlyResolver(func(sessionID string) bool {
		return h.IsSessionPolicyReadOnly(store, sessionID)
	})
	return func() {
		ag.SetSessionToolFilter(prevFilter)
		ag.SetRoleResolver(prevResolver)
		ag.SetPolicyReadOnlyResolver(prevPolicyRO)
	}
}

// DeliveryToolsFromAllowlist 从允许名单中提取显式授权的非写交付工具（如 yield）。
func DeliveryToolsFromAllowlist(allow []string) []string {
	var out []string
	for _, raw := range allow {
		trimmed := strings.TrimSpace(raw)
		if strings.EqualFold(rolepolicy.LocalToolName(trimmed), "yield") {
			out = append(out, trimmed)
		}
	}
	return out
}

// ModelHarnessID 返回外部引擎模型的归属引擎标识；原生直连模型返回空串。
func ModelHarnessID(m pane.ComposerModel) string {
	if !m.EngineMeta().IsExternalEngine() {
		return ""
	}
	return cmp.Or(strings.TrimSpace(m.AgentID), strings.TrimSpace(m.PluginID), strings.TrimSpace(m.ProviderID))
}

// FindModelByIDOrModelID 须在 UI 主线程调用：按完整模型 ID 或 ModelID 查找可用模型。
func (s *Service) FindModelByIDOrModelID(id string) (pane.ComposerModel, bool) {
	if s == nil || s.app == nil {
		return pane.ComposerModel{}, false
	}
	if id = strings.TrimSpace(id); id != "" {
		models := s.app.Models()
		if idx := s.app.ModelIndexByID(id); idx >= 0 {
			return models[idx], true
		}
		if idx := slices.IndexFunc(models, func(m pane.ComposerModel) bool { return m.ModelID == id }); idx >= 0 {
			return models[idx], true
		}
	}
	return pane.ComposerModel{}, false
}

// ResolveTopLevelSpawnModel 须在 UI 主线程调用：按显式指定 → 会话自身 → 项目覆写 → 全局默认 → 活动模型链解析顶层派生模型。
func (s *Service) ResolveTopLevelSpawnModel(sessionID, pinnedID string) (pane.ComposerModel, bool) {
	if s == nil || s.app == nil {
		return pane.ComposerModel{}, false
	}
	if strings.TrimSpace(pinnedID) != "" {
		return s.FindModelByIDOrModelID(pinnedID)
	}
	own := ""
	cwd := strings.TrimSpace(s.app.SessionCWD(sessionID))
	proj := ""
	if sum, ok := s.app.FindSession(sessionID); ok {
		own = strings.TrimSpace(sum.Model)
		cwd = cmp.Or(strings.TrimSpace(sum.CWD), cwd)
	}
	if cwd != "" && s.app.ProjectModelOverrideFor != nil {
		proj = strings.TrimSpace(s.app.ProjectModelOverrideFor(cwd).DefaultModel)
	}
	for _, cand := range []string{own, proj, strings.TrimSpace(s.app.Prefs.Model())} {
		if idx := s.app.ModelIndexByID(cand); cand != "" && idx >= 0 {
			return s.app.Models()[idx], true
		}
	}
	return s.app.ActiveModel()
}

// ResolveTurnModelOnUI 须在 UI 主线程调用：严格解析协作会话模型；显式绑定或父外部引擎缺失时拒绝静默回退。
func (s *Service) ResolveTurnModelOnUI(
	pinnedID, sessionID, parentID, parentHarness string,
	isTopLevelSpawn bool,
) (pane.ComposerModel, error) {
	if s == nil || s.app == nil {
		return pane.ComposerModel{}, errors.New("collab: no model configured to run subsession")
	}
	if id := strings.TrimSpace(pinnedID); id != "" {
		if m, ok := s.FindModelByIDOrModelID(id); ok {
			return m, nil
		}
		return pane.ComposerModel{}, fmt.Errorf("collab: bound model/engine %q is unavailable; refusing silent fallback", id)
	}
	wantHarness := strings.TrimSpace(parentHarness)
	parentModel := ""
	if parent, ok := s.app.FindSession(parentID); parentID != "" && ok {
		wantHarness = cmp.Or(wantHarness, strings.TrimSpace(parent.HarnessID))
		parentModel = strings.TrimSpace(parent.Model)
	}
	if sum, ok := s.app.FindSession(sessionID); ok && !sum.IsChild() && sum.SessionKind() == session.SessionKindTop {
		if wantHarness == "" || strings.TrimSpace(sum.Model) != "" || strings.TrimSpace(sum.HarnessID) != "" {
			isTopLevelSpawn = true
		}
	}
	if isTopLevelSpawn {
		if m, ok := s.ResolveTopLevelSpawnModel(sessionID, ""); ok {
			return m, nil
		}
		return pane.ComposerModel{}, errors.New("collab: no model configured to run subsession")
	}
	if wantHarness != "" {
		return resolveModelForHarness(s.app.Models(), wantHarness, parentModel)
	}
	for _, cand := range []string{sessionID, parentID} {
		if m, ok := s.app.ModelForSession(cand); cand != "" && ok {
			return m, nil
		}
	}
	if m, ok := s.app.ActiveModel(); ok {
		return m, nil
	}
	return pane.ComposerModel{}, errors.New("collab: no model configured to run subsession")
}

func resolveModelForHarness(models []pane.ComposerModel, wantHarness, parentModel string) (pane.ComposerModel, error) {
	idx := slices.IndexFunc(models, func(m pane.ComposerModel) bool {
		return parentModel != "" && ModelHarnessID(m) == wantHarness && (m.Id == parentModel || m.ModelID == parentModel)
	})
	if idx < 0 {
		idx = slices.IndexFunc(models, func(m pane.ComposerModel) bool { return ModelHarnessID(m) == wantHarness })
	}
	if idx >= 0 {
		return models[idx], nil
	}
	return pane.ComposerModel{}, fmt.Errorf("collab: parent external engine %q is unavailable; refusing silent fallback", wantHarness)
}

// ResolveInheritedModel 经受控 UI 线程严格解析派生会话应继承的父模型与外部引擎，拒绝静默回退全局默认。
func (s *Service) ResolveInheritedModel(
	ctx context.Context,
	parentID, parentModel, parentHarness string,
) (pane.ComposerModel, error) {
	var (
		mdl pane.ComposerModel
		err error
	)
	if callErr := s.callUISync(ctx, func() {
		if s == nil || s.app == nil {
			err = errors.New("collab: no model configured to run subsession")
			return
		}
		wantHarness := strings.TrimSpace(parentHarness)
		if wantHarness == "" && parentID != "" {
			if parent, ok := s.app.FindSession(parentID); ok {
				wantHarness = strings.TrimSpace(parent.HarnessID)
			}
		}
		// 存在父 Harness 时必须走严格引擎作用域匹配，避免同名 ModelID 绕过缺引擎守卫误选其他供应商。
		if wantHarness != "" {
			mdl, err = resolveModelForHarness(s.app.Models(), wantHarness, strings.TrimSpace(parentModel))
			return
		}
		mdl, err = s.ResolveTurnModelOnUI(parentModel, "", parentID, "", false)
	}); callErr != nil {
		return pane.ComposerModel{}, callErr
	}
	return mdl, err
}

func applySessionLaunchPolicy(ctx context.Context, store *session.Store, sid, permMode, approvalScope, peerInbound, thinkingEffort string) error {
	if permMode == "" && approvalScope == "" && peerInbound == "" && thinkingEffort == "" {
		return nil
	}
	if store == nil {
		return fmt.Errorf("%w: session store unavailable for launch policy", ErrUnsupported)
	}
	if permMode != "" || approvalScope != "" {
		if _, _, err := store.SetLaunchSettings(ctx, sid, permMode, approvalScope); err != nil {
			return err
		}
	}
	if peerInbound != "" {
		if _, err := store.SetPeerInbound(ctx, sid, peerInbound); err != nil {
			return err
		}
	}
	if thinkingEffort != "" {
		if _, err := store.ApplyModelChange(ctx, sid, session.ModelChange{ThinkingEffort: thinkingEffort}); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) patchSubsessionTurnOverridesOnUI(sid string, req TurnRequest) {
	if s == nil || s.app == nil {
		return
	}
	perm := strings.TrimSpace(req.PermissionMode)
	effort := strings.TrimSpace(req.ThinkingEffort)
	if perm == "" && effort == "" {
		return
	}
	s.app.PatchSessionSummary(sid, func(sum *session.Summary) {
		if perm != "" {
			sum.PermissionMode = perm
		}
		if effort != "" {
			sum.ThinkingEffort = effort
		}
	})
}

func toolDescriptorOf(t agent.Tool) rolepolicy.ToolDescriptor {
	desc := rolepolicy.ToolDescriptor{
		Name:     strings.TrimSpace(t.Definition().Name),
		ReadOnly: t.ReadOnly(),
	}
	if mt, ok := t.(interface{ Meta() prompt.ToolMeta }); ok {
		meta := mt.Meta()
		desc.PluginID = strings.TrimSpace(meta.Plugin)
		desc.Category = strings.TrimSpace(meta.Category)
		desc.Mutating = strings.EqualFold(strings.TrimSpace(string(meta.Kind)), "edit")
		desc.Builtin = meta.Builtin
	}
	if sc, ok := t.(interface{ SessionScope() string }); ok {
		desc.SessionScope = strings.TrimSpace(sc.SessionScope())
	}
	return desc
}

func sessionContextFromStore(store *session.Store, sessionID string) rolepolicy.SessionContext {
	sid := strings.TrimSpace(sessionID)
	sc := rolepolicy.SessionContext{SessionID: sid}
	if store == nil || sid == "" {
		return sc
	}
	ctx, cancel := context.WithTimeout(context.Background(), rolePolicyPruneLookup)
	defer cancel()
	sum, err := store.Get(ctx, sid)
	if err != nil {
		return sc
	}
	sc.Owner = strings.TrimSpace(sum.Owner)
	sc.OwnerKnown = true
	sc.Restricted = sum.Restricted
	return sc
}

func normalizeAgentPermissionCeiling(raw string) agent.PermissionMode {
	switch m := agent.PermissionMode(strings.ToLower(strings.TrimSpace(raw))); m {
	case agent.PermissionAsk, agent.PermissionAuto, agent.PermissionBypass:
		return m
	default:
		return ""
	}
}

func collabDataDir(explicit string, app *state.App, rt *state.Runtime) string {
	if dir := strings.TrimSpace(explicit); dir != "" {
		return dir
	}
	if app != nil {
		if dir := strings.TrimSpace(app.DataDir); dir != "" {
			return dir
		}
	}
	if rt != nil && rt.Data != nil {
		return strings.TrimSpace(rt.Data.DataDir)
	}
	return ""
}

func rolePolicyPath(dataDir string) string {
	if dir := strings.TrimSpace(dataDir); dir != "" {
		return filepath.Join(dir, "collab", "role-policies.json")
	}
	return ""
}

func rolePolicySessionGone(store *session.Store, sessionID string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), rolePolicyPruneLookup)
	defer cancel()
	_, err := store.Get(ctx, sessionID)
	return errors.Is(err, session.ErrSessionNotFound)
}
