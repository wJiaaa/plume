// execution_state.go 定义五维正交权威执行状态（ExecutionState）、四类解耦只读标记、请求用途与 ContextResolver 解析器。
package agent

import (
	"cmp"
	"context"
	"errors"
	"strings"

	"plume/internal/core/agent/prompt"
	"plume/internal/core/agent/workflow"
	"plume/internal/core/session"
	"plume/internal/core/workspace/approval"
)

// ContextVersion 复用 prompt.ContextVersion，保证 Resolver、Compiler 与 RequestGate 共享单一零拷贝世代类型。
type ContextVersion = prompt.ContextVersion

// RequestPurpose 显式区分单次模型调用的业务用途，避免摘要/压缩/标题等辅助请求绕过隐私与工具裁剪。
type RequestPurpose string

// 模型请求用途常量。
const (
	PurposeConversation   RequestPurpose = "conversation"
	PurposeCompaction     RequestPurpose = "compaction"
	PurposeMemorySummary  RequestPurpose = "memory_summary"
	PurposeTitle          RequestPurpose = "title"
	PurposeBackgroundTask RequestPurpose = "background_task"
)

// AllowsToolExecution 报告该请求用途是否允许执行模型返回的工具调用（摘要/压缩/标题请求严格禁止）。
func (p RequestPurpose) AllowsToolExecution() bool {
	switch p {
	case PurposeCompaction, PurposeMemorySummary, PurposeTitle:
		return false
	default:
		return true
	}
}

// NormalizeRequestPurpose 规范化请求用途，空值回落到标准对话用途。
func NormalizeRequestPurpose(p RequestPurpose) RequestPurpose {
	switch p {
	case PurposeConversation, PurposeCompaction, PurposeMemorySummary, PurposeTitle, PurposeBackgroundTask:
		return p
	default:
		return PurposeConversation
	}
}

// RequestIdentity 绑定单次请求的回合、步骤、重试与工具调用唯一标识，隔离网络重试与并发取消竞态。
type RequestIdentity struct {
	TurnID     string `json:"turnId,omitempty"`
	StepID     string `json:"stepId,omitempty"`
	AttemptID  string `json:"attemptId,omitempty"`
	ToolCallID string `json:"toolCallId,omitempty"`
}

// ExecutionScope 描述宿主内核独立计算的工作区、权限上限与四类解耦只读状态。
type ExecutionScope struct {
	CWD                 string
	ChatWorkspace       bool
	ExtraRoots          []string
	DataDir             string
	ScratchDir          string
	IsolatedWorktree    bool
	IsolatedContext     bool
	Permission          PermissionMode
	PermissionTightened bool
	ApprovalScope       string
	PlanReadOnly        bool
	PolicyReadOnly      bool
	IsolationReadOnly   bool
	InheritedReadOnly   bool
}

// EffectiveReadOnly 综合四类解耦只读状态；任一为真时宿主强拒写操作与写沙箱。
func (s ExecutionScope) EffectiveReadOnly() bool {
	return s.PlanReadOnly || s.PolicyReadOnly || s.IsolationReadOnly || s.InheritedReadOnly
}

// RequiresStrongIsolation 报告当前作用域是否要求强上下文隔离或受限只读隔离（供外部 CLI 原生工具准入检查）。
// 普通 PlanReadOnly、InheritedReadOnly 与非隔离的 PolicyReadOnly 允许外部 CLI 经只读模式、只读 MCP 桥与宿主审批网关执行。
func (s ExecutionScope) RequiresStrongIsolation() bool {
	return s.IsolatedContext || s.IsolationReadOnly
}

// ApprovePlan 返回仅解除 PlanReadOnly 的副本，绝不误解封 PolicyReadOnly、IsolationReadOnly 或 InheritedReadOnly。
func (s ExecutionScope) ApprovePlan() ExecutionScope {
	s.PlanReadOnly = false
	return s
}

// PersonaBinding 记录会话绑定的人格预设、正文、语气与全局个人指令。
type PersonaBinding struct {
	PresetID           string
	Persona            prompt.Persona
	Tone               prompt.Tone
	CustomInstructions string
	CustomOrOverridden bool
}

// RoleBinding 记录会话严格单选（0..1）的协作角色职责、人格组合模式、交互资格与安全边界上限。
type RoleBinding struct {
	ID                string
	Duty              string
	ExtraRules        string
	Origin            string
	PluginID          string
	PersonaPolicy     string // "inherit" | "replace" | "none"（空默认 "inherit"）
	ReadOnly          bool
	PermissionCeiling PermissionMode
	MemoryAccess      string // "none" | "read" | "readwrite"
	AllowTools        *[]string
	DenyTools         []string
	Interactions      []string // 可选允许的交互形态白名单（"ask_user"|"submit_plan"|"choices"|"followup"|"native_action"）
}

// ControlKind 标识会话的控制权与血缘形态。
type ControlKind string

// 会话控制权形态常量。
const (
	ControlHuman    ControlKind = "human"
	ControlChild    ControlKind = "child"
	ControlSidechat ControlKind = "sidechat"
	ControlSpawned  ControlKind = "spawned"
	ControlSteward  ControlKind = "steward"
)

// ControlState 描述会话血缘归属与默认交互资格上限。
type ControlState struct {
	Kind            ControlKind
	Owner           string
	ParentSessionID string
	Steward         string
	IsTopLevel      bool
	AllowChoices    bool
	AllowFollowup   bool
	AllowPlanMode   bool
	Interactions    workflow.InteractionPolicy
}

// TargetProfile 描述本次请求的目标执行引擎画像（内置协议或外部 CLI 能力矩阵）。
type TargetProfile struct {
	EngineID                      string
	ProviderID                    string
	ModelID                       string
	IsExternalCLI                 bool
	HasUncontrolledNativeTools    bool
	SupportsReadOnlySandbox       bool
	SupportsIncrementalRevocation bool
	WindowTokens                  int
}

// ExecutionState 是 ContextResolver 解析出的五维正交不可变执行状态快照。
type ExecutionState struct {
	SessionID string
	Identity  RequestIdentity
	TurnID    string
	StepIndex int
	Purpose   RequestPurpose
	Persona   PersonaBinding
	Role      *RoleBinding
	Control   ControlState
	Scope     ExecutionScope
	Target    TargetProfile
	Salvage   bool
	Version   ContextVersion
}

// ResolveInput 汇总 ContextResolver 解析五维权威状态所需的单步请求上下文。
type ResolveInput struct {
	SessionID         string
	TurnID            string
	StepIndex         int
	AttemptIndex      int
	Purpose           RequestPurpose
	Request           TurnRequest
	Permission        PermissionMode
	PolicyReadOnly    bool
	IsolationReadOnly bool
	Role              *RoleBinding
	Target            TargetProfile
	Salvage           bool
	PersistPersona    bool
	Hooks             []Hook
}

// ContextResolver 从宿主权威存储、预设库与角色策略表实时解析五维 ExecutionState。
type ContextResolver struct {
	store          *session.Store
	presets        *prompt.PresetStore
	hooks          func() []Hook
	roleLookup     func(sessionID string) *RoleBinding
	policyROLookup func(sessionID string) bool
	planModeLookup func(sessionID string) (bool, bool)
}

// NewContextResolver 构造绑定宿主存储与预设库的权威执行状态解析器。
func NewContextResolver(store *session.Store, presets *prompt.PresetStore, hooksFn func() []Hook) *ContextResolver {
	return &ContextResolver{
		store:   store,
		presets: presets,
		hooks:   hooksFn,
	}
}

// WithRoleLookup 为解析器绑定按会话查询持久化角色契约的回调函数。
func (r *ContextResolver) WithRoleLookup(fn func(sessionID string) *RoleBinding) *ContextResolver {
	if r != nil {
		r.roleLookup = fn
	}
	return r
}

// WithPolicyReadOnlyLookup 为解析器绑定权威角色策略存储的策略只读判定回调（含受限与失忆 fail-closed）。
func (r *ContextResolver) WithPolicyReadOnlyLookup(fn func(sessionID string) bool) *ContextResolver {
	if r != nil {
		r.policyROLookup = fn
	}
	return r
}

// WithPlanModeLookup 为解析器绑定进程内实时 Plan Mode 快照查询回调（优先于异步落盘的 SQLite ContextRecord）。
func (r *ContextResolver) WithPlanModeLookup(fn func(sessionID string) (bool, bool)) *ContextResolver {
	if r != nil {
		r.planModeLookup = fn
	}
	return r
}

// Resolve 读取会话血缘、上下文世代版本、四类解耦只读标记、人格与权限上限，生成不可变 ExecutionState。
func (r *ContextResolver) Resolve(ctx context.Context, in ResolveInput) (ExecutionState, error) {
	purpose := NormalizeRequestPurpose(in.Purpose)
	req := in.Request
	sid := strings.TrimSpace(cmp.Or(in.SessionID, req.SessionID))
	turnID := EnsureTurnID(cmp.Or(in.TurnID, req.TurnID))

	sum, hasSum, ctxRec, err := r.loadSessionState(ctx, sid)
	if err != nil {
		// 存储读取或 context 解码出错时拒绝静默降级为宽松态，返回受限只读的 fail-closed 快照并向上传播错误。
		return r.failClosedState(sid, turnID, purpose, in, req), err
	}

	isolated := hasSum && sum.IsolatedContext
	parentID := strings.TrimSpace(cmp.Or(req.Prompt.ParentID, sum.ParentID()))
	owner := strings.TrimSpace(sum.Owner)
	steward := strings.TrimSpace(sum.Steward)

	roleIn := in.Role
	if roleIn == nil {
		roleIn = req.Prompt.Role
	}
	if roleIn == nil && r != nil && r.roleLookup != nil && sid != "" {
		roleIn = r.roleLookup(sid)
	}
	control := resolveControlState(req, sum, hasSum, parentID, owner, steward, isolated, roleIn)
	planRO, inheritedRO := r.resolvePlanAndInheritedReadOnly(ctx, sid, req, control, ctxRec)
	policyRO := in.PolicyReadOnly || (roleIn != nil && roleIn.ReadOnly) || r.isPolicyReadOnly(sid)
	isolationRO := in.IsolationReadOnly || (hasSum && sum.Restricted && req.Prompt.ReadOnly)
	if !purpose.AllowsToolExecution() {
		policyRO = true
	}

	effReadOnly := planRO || policyRO || isolationRO || inheritedRO
	var roleInteractions []string
	if roleIn != nil {
		roleInteractions = roleIn.Interactions
	}
	interPol := workflow.ResolveInteractionPolicy(workflow.InteractionPolicyInput{
		IsTopLevel:        control.IsTopLevel,
		IsolatedContext:   isolated,
		Stewarded:         control.Kind == ControlSteward,
		Unattended:        purpose == PurposeBackgroundTask || req.Attendance == approval.AttendanceUnattended,
		PlanMode:          planRO && control.AllowPlanMode,
		EffectiveReadOnly: effReadOnly,
		RoleAllowed:       roleInteractions,
	})
	control.Interactions = interPol
	control.AllowChoices = interPol.AllowChoices
	control.AllowFollowup = interPol.AllowFollowup

	var roleCeiling PermissionMode
	if roleIn != nil {
		roleCeiling = roleIn.PermissionCeiling
	}
	var spawnCap PermissionMode
	if hasSum {
		spawnCap = PermissionMode(sum.PermissionMode)
	}
	effPerm := approval.ResolvePermission(approval.PermissionInputs{
		DefaultMode:  cmp.Or(in.Permission, req.Permission),
		Attendance:   req.Attendance,
		Stewarded:    control.Kind == ControlSteward,
		RoleCeiling:  roleCeiling,
		SpawnCap:     spawnCap,
		PlanReadOnly: effReadOnly,
	}).Mode

	scope := ExecutionScope{
		CWD:                 req.Scope.CWD,
		ChatWorkspace:       req.Scope.ChatWorkspace,
		ExtraRoots:          append([]string(nil), req.Scope.ExtraRoots...),
		DataDir:             req.Scope.DataDir,
		ScratchDir:          req.Prompt.ScratchDir,
		IsolatedWorktree:    prompt.IsIsolatedWorktree(req.Scope.CWD),
		IsolatedContext:     isolated,
		Permission:          effPerm,
		PermissionTightened: req.PermissionTightened,
		ApprovalScope:       strings.TrimSpace(sum.ApprovalScope),
		PlanReadOnly:        planRO,
		PolicyReadOnly:      policyRO,
		IsolationReadOnly:   isolationRO,
		InheritedReadOnly:   inheritedRO,
	}

	persona := r.resolvePersonaBinding(sid, parentID, req, in.PersistPersona, isolated, ctxRec.State.PersonaPresetID)
	var roleCopy *RoleBinding
	if roleIn != nil {
		cp := *roleIn
		if roleIn.AllowTools != nil {
			allow := append([]string(nil), (*roleIn.AllowTools)...)
			cp.AllowTools = &allow
		}
		cp.DenyTools = append([]string(nil), roleIn.DenyTools...)
		cp.Interactions = append([]string(nil), roleIn.Interactions...)
		roleCopy = &cp
	}

	target := in.Target
	if target.ProviderID == "" {
		target.ProviderID = strings.TrimSpace(req.ProviderID)
	}
	if target.ModelID == "" {
		target.ModelID = strings.TrimSpace(req.ModelID)
	}
	if target.WindowTokens <= 0 {
		target.WindowTokens = req.WindowTokens
	}

	ver := ContextVersion{
		Epoch:           ctxRec.State.Epoch,
		HistoryRevision: ctxRec.State.HistoryRevision,
		PolicyRevision:  ctxRec.State.PolicyRevision,
		RevocationGen:   ctxRec.State.RevocationGen,
	}

	return ExecutionState{
		SessionID: sid,
		Identity: RequestIdentity{
			TurnID:    turnID,
			StepID:    buildStepID(turnID, in.StepIndex),
			AttemptID: buildAttemptID(turnID, in.StepIndex, in.AttemptIndex),
		},
		TurnID:    turnID,
		StepIndex: in.StepIndex,
		Purpose:   purpose,
		Persona:   persona,
		Role:      roleCopy,
		Control:   control,
		Scope:     scope,
		Target:    target,
		Salvage:   in.Salvage,
		Version:   ver,
	}, nil
}

func (r *ContextResolver) loadSessionState(
	ctx context.Context,
	sid string,
) (session.Summary, bool, session.ContextRecord, error) {
	if r == nil || r.store == nil || sid == "" {
		return session.Summary{}, false, session.ContextRecord{}, nil
	}
	var (
		sum    session.Summary
		hasSum bool
	)
	s, err := r.store.Get(ctx, sid)
	if err != nil {
		if !errors.Is(err, session.ErrSessionNotFound) {
			return session.Summary{}, false, session.ContextRecord{}, err
		}
	} else {
		sum = s
		hasSum = true
	}
	rec, err := r.store.ContextStrict(ctx, sid)
	if err != nil {
		return session.Summary{}, false, session.ContextRecord{}, err
	}
	return sum, hasSum, rec, nil
}

func (r *ContextResolver) failClosedState(
	sid, turnID string,
	purpose RequestPurpose,
	in ResolveInput,
	req TurnRequest,
) ExecutionState {
	target := in.Target
	if target.ProviderID == "" {
		target.ProviderID = strings.TrimSpace(req.ProviderID)
	}
	if target.ModelID == "" {
		target.ModelID = strings.TrimSpace(req.ModelID)
	}
	if target.WindowTokens <= 0 {
		target.WindowTokens = req.WindowTokens
	}
	return ExecutionState{
		SessionID: sid,
		Identity: RequestIdentity{
			TurnID:    turnID,
			StepID:    buildStepID(turnID, in.StepIndex),
			AttemptID: buildAttemptID(turnID, in.StepIndex, in.AttemptIndex),
		},
		TurnID:    turnID,
		StepIndex: in.StepIndex,
		Purpose:   purpose,
		Persona:   r.resolvePersonaBinding(sid, "", req, false, true, ""),
		Control: ControlState{
			Kind:       ControlChild,
			IsTopLevel: false,
		},
		Scope: ExecutionScope{
			CWD:                 req.Scope.CWD,
			ChatWorkspace:       req.Scope.ChatWorkspace,
			ExtraRoots:          append([]string(nil), req.Scope.ExtraRoots...),
			DataDir:             req.Scope.DataDir,
			ScratchDir:          req.Prompt.ScratchDir,
			IsolatedWorktree:    prompt.IsIsolatedWorktree(req.Scope.CWD),
			IsolatedContext:     true,
			Permission:          PermissionAsk,
			PermissionTightened: true,
			PolicyReadOnly:      true,
			IsolationReadOnly:   true,
		},
		Target:  target,
		Salvage: in.Salvage,
	}
}

func (r *ContextResolver) resolvePlanAndInheritedReadOnly(
	ctx context.Context,
	sid string,
	req TurnRequest,
	control ControlState,
	ctxRec session.ContextRecord,
) (planRO, inheritedRO bool) {
	var (
		st         *session.Store
		liveLookup func(string) (bool, bool)
	)
	if r != nil {
		st = r.store
		liveLookup = r.planModeLookup
	}
	if control.IsTopLevel {
		if liveLookup != nil && sid != "" {
			if on, known := liveLookup(sid); known {
				return on || req.Prompt.ReadOnly, false
			}
		}
		planRO = ctxRec.PlanMode || req.Prompt.ReadOnly
		return planRO, false
	}
	if sid != "" && (st != nil || liveLookup != nil) {
		inheritedRO = workflow.EffectiveReadOnlyWithLookup(ctx, st, sid, false, liveLookup)
	}
	if !inheritedRO && req.Prompt.ReadOnly {
		inheritedRO = true
	}
	return false, inheritedRO
}

func (r *ContextResolver) isPolicyReadOnly(sid string) bool {
	if r == nil || r.policyROLookup == nil || sid == "" {
		return false
	}
	return r.policyROLookup(sid)
}

func (r *ContextResolver) resolvePersonaBinding(
	sid, parentID string,
	req TurnRequest,
	persist, isolated bool,
	persistedPresetID string,
) PersonaBinding {
	tone := req.Prompt.Tone
	if tone == "" {
		tone = prompt.ToneFriendly
	}
	customInst := ""
	if !isolated {
		customInst = strings.TrimSpace(req.Prompt.CustomInstructions)
	}
	if r != nil && r.presets != nil {
		p := r.presets.ForRequest(sid, parentID, persist)
		_, customOrOverridden := r.presets.CustomOrOverriddenForRequest(sid, parentID, false)
		return PersonaBinding{
			PresetID:           cmp.Or(strings.TrimSpace(persistedPresetID), "general"),
			Persona:            p,
			Tone:               tone,
			CustomInstructions: customInst,
			CustomOrOverridden: customOrOverridden,
		}
	}
	def, _ := prompt.BuiltinPersona("general")
	return PersonaBinding{
		PresetID:           cmp.Or(strings.TrimSpace(persistedPresetID), "general"),
		Persona:            def,
		Tone:               tone,
		CustomInstructions: customInst,
	}
}

func resolveControlState(
	req TurnRequest,
	sum session.Summary,
	hasSum bool,
	parentID, owner, steward string,
	isolated bool,
	role *RoleBinding,
) ControlState {
	kind := ControlHuman
	isTop := true
	if hasSum && sum.SessionKind() != session.SessionKindTop {
		isTop = false
	}
	switch {
	case req.Prompt.Control == ControlSidechat || strings.EqualFold(owner, "plume.side-chat"):
		kind = ControlSidechat
		isTop = false
	case (hasSum && sum.IsChild()) || parentID != "" || (!hasSum && req.Prompt.Control == ControlChild):
		kind = ControlChild
		isTop = false
	case steward != "" || req.Prompt.Control == ControlSteward:
		kind = ControlSteward
	case (hasSum && sum.SpawnedFromMeta != nil) || (!hasSum && req.Prompt.Control == ControlSpawned):
		kind = ControlSpawned
	}
	allowPlan := isTop && !isolated
	if role != nil && len(role.Interactions) > 0 {
		hasSubmitPlan := false
		for _, k := range role.Interactions {
			if strings.EqualFold(strings.TrimSpace(k), string(workflow.InteractionSubmitPlan)) {
				hasSubmitPlan = true
				break
			}
		}
		allowPlan = allowPlan && hasSubmitPlan
	}
	interactiveTop := isTop && !isolated && kind != ControlSteward
	return ControlState{
		Kind:            kind,
		Owner:           owner,
		ParentSessionID: parentID,
		Steward:         steward,
		IsTopLevel:      isTop,
		AllowChoices:    interactiveTop,
		AllowFollowup:   interactiveTop,
		AllowPlanMode:   allowPlan,
	}
}

// ClampPermission 返回当前权限档位与上限档位中的较严格者，确保实时切档永不突破角色权限上限。
func ClampPermission(cur, ceiling PermissionMode) PermissionMode {
	if strings.TrimSpace(string(ceiling)) == "" {
		return approval.NormalizeMode(cur)
	}
	return approval.Tighter(cur, ceiling)
}

func buildStepID(turnID string, stepIdx int) string {
	return turnID + ":s" + intToDecimal(stepIdx)
}

func buildAttemptID(turnID string, stepIdx, attemptIdx int) string {
	return buildStepID(turnID, stepIdx) + ":a" + intToDecimal(attemptIdx)
}

func intToDecimal(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}
