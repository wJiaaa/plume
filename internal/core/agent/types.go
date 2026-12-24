// types.go 定义代理模型、轮次请求/回调/结果、权限档位、审批请求、工具接口与 ToolContext 核心契约。
package agent

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"

	"plume/internal/core/agent/compaction"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/agent/guard"
	"plume/internal/core/agent/prompt"
	"plume/internal/core/agent/runtime/bgjobs"
	"plume/internal/core/agent/runtime/telemetry"
	"plume/internal/core/agent/runtime/wakeups"
	"plume/internal/core/agent/workflow"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/core/workspace"
	"plume/internal/core/workspace/filechanges"
	"plume/internal/core/workspace/resources"
	"plume/internal/core/workspace/scratch"
)

// ErrTurnInterrupted 标记应用生命周期结束导致的停轮，区别于用户主动停止。
var ErrTurnInterrupted = errors.New("application interrupted the turn")

// Model 是一轮用到的基础模型调用，`llm.Anthropic` 实现它，测试里换成假的。
type Model interface {
	Stream(ctx context.Context, history []llm.Message, onText func(string)) (llm.Message, error)
}

// RichModel 是支持思考块、图片、工具定义、系统提示词和重试通知的模型接口，`llm.Anthropic` 实现它。
type RichModel interface {
	StreamWithOptions(ctx context.Context, history []llm.Message, opts llm.StreamOptions, cb llm.StreamCallbacks) (llm.Message, error)
}

// PromptConfig 承载单轮对话所需的个性化、预设继承、临时目录、控制形态与角色绑定信息。
type PromptConfig struct {
	Tone               prompt.Tone
	CustomInstructions string
	ScratchDir         string
	ModelName          string
	ReadOnly           bool
	Shell              *prompt.ShellInfo
	ParentID           string
	Control            ControlKind  // 可选控制权形态回退（会话已落盘时由 ContextResolver 以 session.Summary 为权威）
	Role               *RoleBinding // 可选 0..1 协作角色绑定
}

// TurnRequest 描述一轮对话的输入、工作区边界、权限档、审批与人工交互入口。
type TurnRequest struct {
	SessionID           string
	TurnID              string
	Text                string
	DisplayText         string
	Attachments         []llm.Content
	FileRefs            []llm.FileAttachment
	Delivery            *session.RecordDeliveryMeta
	Peer                *session.RecordPeerMeta
	Collab              *delivery.Batch
	OutcomeReply        *session.RecordOutcomeReply // 用户点击选择卡选项后附带的结构化回传凭据（CardID + OptionID）
	Origin              string                      // 消息来源（如 "child" / "background"），独立于 Delivery 避免误标 Synthetic
	FromPlugin          string                      // 来源插件 ID（如 "plume.side-chat"），独立于 Delivery 透传给气泡与落盘
	InterruptedPrev     bool                        // 本轮是否由用户主动打断上一轮（「现在就发」）触发
	PanelContext        string                      // 主线程发轮前拍齐的右侧面板动态状态快照（<workspace_panel_state>），仅随本轮消息副本注入，不写入静态 SystemPrompt
	Continue            bool
	Options             llm.StreamOptions
	Scope               workspace.Scope
	Permission          PermissionMode
	PermissionTightened bool // 项目配置已收紧权限时禁止在计划批准时自动提权至 auto
	RecomputePermission func(cwd string) (PermissionMode, bool)
	LivePermission      func(cwd string) (PermissionMode, uint64) // 跟上用户在这一轮里切的档位：按目录回此刻的档位和切档次数，次数没变就是没切过；nil 表示整轮沿用 Permission
	Approver            Approver
	HumanRequester      workflow.HumanRequester
	LaunchPlanSession   workflow.PlanSessionLauncher
	OnPlanApproved      func(enableAuto bool)
	MaxSteps            int
	DisableTools        bool
	ToolFilter          SessionToolFilter
	ProviderID          string
	ModelID             string
	Pricing             *llm.ModelPricing
	Prompt              PromptConfig
	WindowTokens        int
	Waiters             guard.PendingWaiters
	ConsumeSteered      func() (session.QueueItem, func(), bool)
	RemoveQueueItem     func(itemID string)
}

// CompactionProgress 透出压缩阶段进度事件，便于上层直接订阅而无需额外引入 compaction 子包。
type CompactionProgress = compaction.ProgressEvent

// InterruptedTurnNotice 透出用户主动打断上一轮时的标准上下文说明，供外部执行引擎统一复用。
const InterruptedTurnNotice = delivery.InterruptedBeforeNoteText

// ShouldScheduleIdleCompaction 按窗口大小与阶梯定价分档判断是否达到空闲热缓存预压水位（≥75% 分档有效输入）。
func ShouldScheduleIdleCompaction(windowTokens, usedTokens int, pricing *llm.ModelPricing) bool {
	budget := compaction.ComputeBudgetWithTiers(windowTokens, compaction.PricingTiers(pricing))
	return compaction.ShouldIdleCompact(usedTokens, budget)
}

// TurnCallbacks 接收一轮多步对话中的流式增量、工具起止、插话与上下文压缩通知。
type TurnCallbacks struct {
	OnStepStart           func(step int, replySeq int)
	OnStepSaved           func(step int, replySeq int, usage *llm.Usage)
	OnSteered             func(item session.QueueItem, seq int)
	OnDelivery            func(rec session.Record, seq int)
	OnCompaction          func(run session.CompactionRun)
	OnCompactionProgress  func(ev compaction.ProgressEvent)
	OnContextEstimate     func(est session.ContextEstimate)
	OnText                func(string)
	OnThinking            func(string)
	OnReset               func()
	OnToolUseStart        func(id, name string)
	OnToolUseDelta        func(id, partialJSON string)
	OnToolUse             func(llm.Content)
	OnToolStart           func(call llm.Content)
	OnToolOutputDelta     func(id, chunk string)
	OnToolCallIDReconcile func(oldID, newID string)
	OnToolDone            func(call llm.Content, result llm.Content)
	OnRetry               func(llm.RetryNotice)
	OnWarning             func(string)
}

// TurnResult 返回本轮写入数据库的首条用户序号、最后一条助手序号、停下原因、持久化交互卡与最终回复。
type TurnResult struct {
	UserSeq         int
	ReplySeq        int
	Steps           int
	Stop            session.TurnStop
	Reply           llm.Message
	InteractionCard *session.RecordInteractionCard
}

// TurnLifecycle 由扩展层注入，承载每轮动态工具过滤、上下文绑定、记忆令牌列表、记忆开关与受理后推进回调。
type TurnLifecycle struct {
	FilterTools     func(defs []llm.ToolDefinition, metas []prompt.ToolMeta, sessionID, cwd string) ([]llm.ToolDefinition, []prompt.ToolMeta)
	PrepareModelCtx func(ctx context.Context, sessionID string) context.Context
	MemoryFiles     func(sessionID, cwd string) []session.MemoryFileToken
	MemoryEnabled   func(sessionID, cwd string) bool
	OnCompacted     func(sessionID string)
	OnStepAccepted  func(sessionID, cwd, logicalReqID string, memoryEntryIDs []string)
}

// PermissionMode 控制工具执行与命令沙箱的审批档位。
type PermissionMode string

const (
	PermissionAsk  PermissionMode = "ask"  // 请求批准：改文件与非只读命令均询问，命令跑只读沙箱
	PermissionAuto PermissionMode = "auto" // 帮我批准：风险操作与越界/提权询问，命令跑工作区写沙箱
	PermissionFull PermissionMode = "full" // 完全访问：不进沙箱，仅保护 Plume 数据目录与密钥
)

// NormalizePermissionMode 把未知取值回落到默认档「帮我批准」。
func NormalizePermissionMode(mode PermissionMode) PermissionMode {
	switch mode {
	case PermissionAsk, PermissionAuto, PermissionFull:
		return mode
	default:
		return PermissionAuto
	}
}

// ApprovalDecision 是人在审批卡上的回应。
type ApprovalDecision string

// DecisionDeny、DecisionAllowOnce 与 DecisionAlwaysAllow 定义用户对工具审批请求的三种裁决结果；
// DecisionRejudge 不是人的回答：审批卡挂着时用户切了档位，宿主把卡撤下，交回去按新档位重判。
const (
	DecisionDeny        ApprovalDecision = "deny"
	DecisionAllowOnce   ApprovalDecision = "allow_once"
	DecisionAlwaysAllow ApprovalDecision = "always_allow"
	DecisionRejudge     ApprovalDecision = "rejudge"
)

// ErrPermissionChanged 表示审批卡挂着时用户切了档位：tc.Permission 已换成新档位，发起方从头再判一次（只回给标了 Rejudge 的请求）。
var ErrPermissionChanged = errors.New("agent: permission mode changed while waiting for approval")

// ApprovalRequest 描述一张需要人工确认的审批卡内容。
type ApprovalRequest struct {
	RecordAnswerer  func(string)    `json:"-"`
	ID              string          `json:"id,omitempty"`
	CallID          string          `json:"callId,omitempty"`
	SessionID       string          `json:"sessionId,omitempty"`
	ToolName        string          `json:"toolName,omitempty"`
	Title           string          `json:"title,omitempty"`
	Summary         string          `json:"summary,omitempty"`
	Reason          string          `json:"reason,omitempty"`
	Detail          string          `json:"detail,omitempty"`
	DiffPath        string          `json:"diffPath,omitempty"`
	DiffOld         string          `json:"diffOld,omitempty"`
	DiffNew         string          `json:"diffNew,omitempty"`
	Subject         string          `json:"subject,omitempty"`
	Plugin          string          `json:"plugin,omitempty"`    // 提出方命名空间：空表示核心，非空表示对应插件/内置工具集
	ToolInput       json.RawMessage `json:"toolInput,omitempty"` // 当前工具调用原始/改写后入参，供外层审批护栏与 PermissionRequest 钩子核验
	AllowAlways     bool            `json:"allowAlways,omitempty"`
	IsEscalation    bool            `json:"isEscalation,omitempty"` // 显式标记提权审批，任何外层 tool.approve 钩子均不可改为放行
	MustAskHuman    bool            `json:"mustAskHuman,omitempty"` // 显式标记强制人工确认（如凭据红线、持久化写入、高危警示），独立于提权语义且不可被钩子或永久授权绕过
	SkipPromptHooks bool            `json:"-"`                      // 为 true 表示本次审批由前置拦截层（如 PreToolUse ask）直接发起，跳过 tool.approve 外层/人审前钩子与预批准防递归
	Rejudge         bool            `json:"-"`                      // 发起方认 ErrPermissionChanged、会按新档位从头再判（命令要跟着换沙箱）；没标的由审批闸门按新档位兜底
}

// Approver 由宿主界面实现：阻塞等待人在审批卡上作答或 ctx 取消。
type Approver func(ctx context.Context, req ApprovalRequest) (ApprovalDecision, error)

// ToolOutput 是单个工具执行完返回给循环的结果与展示元数据。
type ToolOutput struct {
	Content        string
	Images         []llm.Content
	IsError        bool
	Status         string // "stopped" | "denied" | ""
	Summary        string
	DiffPath       string
	DiffOld        string
	DiffNew        string
	Changes        *llm.FileChangeRef
	Details        json.RawMessage
	Terminate      string // "done" 表示工具要求立即静默结束本轮不再生成新正文
	SkipRepetition bool   // 参数缺失或 JSON 畸形导致跳过执行时置真，不计入重复死循环统计。
}

// autoBlockNote 记下本次工具调用里被「帮我批准」自动拦下的原因；用指针挂在 ToolContext 上，
// 让工具内部复制出的 ToolContext（插件能力调用）也记到同一处。
type autoBlockNote struct {
	mu     sync.Mutex
	reason string
	hit    bool
}

// MemoryEnabledFor 查询微内核挂载的长期记忆总开关（未挂载扩展生命周期时返回 false, false）。
func (tc *ToolContext) MemoryEnabledFor(sessionID, cwd string) (bool, bool) {
	if tc == nil || tc.kernel == nil {
		return false, false
	}
	lc := tc.kernel.TurnLifecycle()
	if lc.MemoryEnabled == nil {
		return false, false
	}
	return lc.MemoryEnabled(sessionID, cwd), true
}

// NoteAutoBlocked 记下「帮我批准」把这次调用里的某个操作自动拦下了，工具卡会改成「已拦下：原因」。
func (tc *ToolContext) NoteAutoBlocked(reason string) {
	if tc == nil || tc.autoBlocked == nil {
		return
	}
	tc.autoBlocked.mu.Lock()
	defer tc.autoBlocked.mu.Unlock()
	if !tc.autoBlocked.hit {
		tc.autoBlocked.reason, tc.autoBlocked.hit = reason, true
	}
}

func (tc *ToolContext) takeAutoBlocked() (string, bool) {
	if tc == nil || tc.autoBlocked == nil {
		return "", false
	}
	tc.autoBlocked.mu.Lock()
	defer tc.autoBlocked.mu.Unlock()
	return tc.autoBlocked.reason, tc.autoBlocked.hit
}

// preApprovalGrant 绑定单次工具调用的一次性前置预批准凭据，防止跨调用、子能力克隆或后续改参后被复用。
type preApprovalGrant struct {
	callID      string
	toolName    string
	inputDigest [32]byte
	consumed    bool
}

func preApprovalInputDigest(raw json.RawMessage) [32]byte {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		trimmed = []byte("{}")
	}
	return sha256.Sum256(trimmed)
}

// ToolContext 为一次工具调用提供工作区边界、权限档、审批、资源路由与只读会话库访问。
type ToolContext struct {
	autoBlocked            *autoBlockNote
	preApproval            *preApprovalGrant
	AnsweredBy             string
	SessionID              string
	TurnID                 string
	TurnNo                 int
	AssistantRecordSeq     *int
	CallID                 string
	IsTopLevel             bool
	ReadOnlyBatchScheduled bool // 为 true 表示本调用已被排入并行只读工具批次，禁止前置改参将其改为有副作用操作
	Scope                  workspace.Scope
	ScopeState             ExecutionScope // 四类解耦只读标记与权威策略边界（批准计划仅清除 PlanReadOnly）
	Role                   *RoleBinding   // 当前会话绑定的 0..1 协作角色（供工具侧透传 MemoryAccess 等边界）
	ContextEpoch           uint64         // 当前步绑定的会话上下文世代，供延迟工具调用核验旧引用失效
	Permission             PermissionMode
	PermissionTightened    bool // 为 true 表示本轮权限曾被未信任工作区或策略收紧，严禁因 Plan 批准静默提权至 PermissionAuto
	EffectiveReadOnly      bool // 计划模式开启或继承自父会话时为 true，本体强拒写工具并锁死只读沙箱
	DisableAlwaysAllow     bool // 为 true 时本轮禁止命中已有永久授权，也禁止新增永久授权（如 turn_only 收紧态）
	OnOutput               func(chunk string)
	Store                  *session.Store
	Scratch                *scratch.Manager
	Artifacts              *scratch.ArtifactStore
	Resources              *resources.Router
	FileChanges            *filechanges.Manager
	BgJobs                 *bgjobs.Manager
	Wakeups                *wakeups.Manager
	Telemetry              telemetry.Observer
	EngineID               string
	HasTool                func(name string) bool
	HumanRequester         workflow.HumanRequester
	LaunchPlanSession      workflow.PlanSessionLauncher
	OnPlanApproved         func(enableAuto bool)
	SoloToolCall           bool
	CurrentToolInput       json.RawMessage                  // 当前正在执行的工具入参（含应用 UpdatedToolInput 后的最新值）
	UpdatedToolInput       json.RawMessage                  // PreToolUse 钩子改写后的工具入参（可选）
	StepAllowedTools       map[string]struct{}              // 本步 model.context 单向收紧后的工具白名单（仅 HasStepToolLimit=true 时生效）
	HasStepToolLimit       bool                             // 区分“本步未裁剪”与“本步显式裁剪（含空集禁止全部工具）”
	StepToolGens           map[string]uint64                // 本步编译时快照的插件工具实例代际，用于拒绝在途过期插件调用
	DeferredTools          map[string]DeferredToolCandidate // 本步已按会话策略过滤后的统一延迟工具池（插件+MCP）
	approver               Approver
	livePermission         func(cwd string) (PermissionMode, uint64)
	permissionRev          uint64 // Permission 对应的切档次数，实时来源的次数比它新才换档
	alwaysStore            *AlwaysAllowStore
	alwaysMu               *sync.Mutex
	alwaysAllow            map[string]bool
	toolFilter             SessionToolFilter
	registry               *Registry
	kernel                 *Kernel
	hooks                  []Hook
}

// AllowsTool 判定目标工具在当前步骤白名单、顶层资格、会话工具过滤器与计划只读约束下是否允许被发现或调用。
func (tc *ToolContext) AllowsTool(t Tool, input json.RawMessage) bool {
	if t == nil {
		return false
	}
	if tc == nil {
		return true
	}
	name := strings.TrimSpace(t.Definition().Name)
	if name == "" {
		return false
	}
	if tc.HasStepToolLimit {
		if _, ok := tc.StepAllowedTools[name]; !ok {
			return false
		}
	}
	if !tc.IsTopLevel {
		if tl, isTL := t.(TopLevelOnlyTool); isTL && tl.TopLevelOnly() {
			return false
		}
	}
	if tc.toolFilter != nil && !tc.toolFilter(tc.SessionID, t) {
		return false
	}
	if tc.EffectiveReadOnly && !IsAllowedInPlanReadOnly(name, t, input) {
		return false
	}
	return true
}

// RunTargetTool 复用绑定微内核的统一单工具管线（策略拦截、BeforeTool、改参二次校验、只读门控、执行与 AfterTool）
// 执行已解析的目标工具（如 mcp_call 代理转发的真实远端工具）；若上下文未绑定内核则返回 (_, false)。
func (tc *ToolContext) RunTargetTool(ctx context.Context, target Tool, call llm.Content) (ToolOutput, bool) {
	if tc == nil || tc.kernel == nil || target == nil {
		return ToolOutput{}, false
	}
	subTC := *tc
	subTC.UpdatedToolInput = nil
	subTC.CurrentToolInput = call.Input
	subTC.preApproval = nil
	subTC.autoBlocked = &autoBlockNote{}
	if call.ID != "" {
		subTC.CallID = call.ID
	}
	hooks := tc.kernel.EnabledHooks()
	if len(hooks) == 0 {
		hooks = tc.effectiveHooks()
	}
	out := tc.kernel.RunResolvedTool(ctx, &subTC, target, call, hooks)
	if subTC.AnsweredBy != "" {
		tc.AnsweredBy = subTC.AnsweredBy
	}
	if reason, hit := subTC.takeAutoBlocked(); hit {
		tc.NoteAutoBlocked(reason)
	}
	return out, true
}

// GrantPreApproval 为当前单次工具调用登记绑定调用标识、工具名与生效入参摘要的一次性前置预批准。
// 该凭据仅对首次匹配的非受保护审批生效一次，且绝不可绕过受保护红线或被子能力请求继承。
func (tc *ToolContext) GrantPreApproval(callID, toolName string, rawInput json.RawMessage) {
	if tc == nil {
		return
	}
	name := strings.TrimSpace(toolName)
	if name == "" {
		return
	}
	tc.preApproval = &preApprovalGrant{
		callID:      strings.TrimSpace(callID),
		toolName:    name,
		inputDigest: preApprovalInputDigest(rawInput),
	}
}

// ClearPreApproval 清除当前工具上下文上的前置预批准凭据，供调用起止、子请求克隆、改参失效与切档重判使用。
func (tc *ToolContext) ClearPreApproval() {
	if tc != nil {
		tc.preApproval = nil
	}
}

func (tc *ToolContext) invalidatePreApprovalIfInputChanged(rawInput json.RawMessage) {
	if tc == nil || tc.preApproval == nil {
		return
	}
	if tc.preApproval.inputDigest != preApprovalInputDigest(rawInput) {
		tc.preApproval = nil
	}
}

func (tc *ToolContext) consumePreApproval(callID, toolName string, rawInput json.RawMessage) bool {
	if tc == nil || tc.preApproval == nil || tc.preApproval.consumed {
		return false
	}
	if tc.preApproval.toolName != strings.TrimSpace(toolName) {
		return false
	}
	if cid := strings.TrimSpace(callID); tc.preApproval.callID != "" && cid != "" && tc.preApproval.callID != cid {
		return false
	}
	if tc.preApproval.inputDigest != preApprovalInputDigest(rawInput) {
		return false
	}
	tc.preApproval.consumed = true
	return true
}

// AskHuman 通过 30 分钟非审批通道向用户发问或提交计划，不经权限模式、alwaysAllow 与审批钩子。
func (tc *ToolContext) AskHuman(ctx context.Context, req workflow.HumanRequest) (workflow.HumanResponse, error) {
	if tc == nil || tc.HumanRequester == nil {
		return workflow.HumanResponse{}, fmt.Errorf("human request channel unavailable")
	}
	if req.ID == "" {
		req.ID = newApprovalID()
	}
	if req.SessionID == "" {
		req.SessionID = tc.SessionID
	}
	if req.CallID == "" {
		req.CallID = tc.CallID
	}
	resp, err := tc.HumanRequester(ctx, req)
	tc.AnsweredBy = resp.AnsweredBy
	return resp, err
}

// EmitOutput 向界面推送工具执行期间的增量输出。
func (tc *ToolContext) EmitOutput(chunk string) {
	if tc != nil && tc.OnOutput != nil && chunk != "" {
		tc.OnOutput(chunk)
	}
}

// Approve 请求人工审批；按 Order 执行 tool.approve 洋葱链（plume.approval 默认 order=1000），
// 并强校验提权、显式 MustAskHuman 与写 Plume 数据目录硬不变量、原 Reason/Detail 不可隐藏不变量及永久授权名单。
func (tc *ToolContext) Approve(ctx context.Context, req ApprovalRequest) (bool, error) {
	dec, err := tc.ApproveDecision(ctx, req)
	return dec == DecisionAllowOnce || dec == DecisionAlwaysAllow, err
}

// ApproveDecision 请求人工审批并返回最终裁决（deny / allow_once / always_allow），完整保留洋葱钩子与安全不变量。
func (tc *ToolContext) ApproveDecision(ctx context.Context, req ApprovalRequest) (ApprovalDecision, error) {
	answerers := make(chan string, 1)
	req.RecordAnswerer = func(pluginID string) {
		select {
		case answerers <- pluginID:
		default:
		}
	}
	decision, err := tc.approveDecisionWithHooks(ctx, req)
	select {
	case tc.AnsweredBy = <-answerers:
	default:
	}
	return decision, err
}

// SetApprover 注入审批回调，供脱离默认主循环的受控调用与跨包单测配置人工审批卡。
func (tc *ToolContext) SetApprover(fn Approver) {
	if tc != nil {
		tc.approver = fn
	}
}

// SetLivePermission 注入用户中途切档的实时来源，供脱离默认主循环的受控调用与跨包单测使用。
func (tc *ToolContext) SetLivePermission(fn func(cwd string) (PermissionMode, uint64)) {
	if tc != nil {
		tc.livePermission = fn
	}
}

// SyncPermission 让这次调用按用户此刻选的档位走：这一轮里切过档就换成新档位，返回是否换了。
// 没切过不动，免得把计划批准时在轮内提上去的档位又改回去。
func (tc *ToolContext) SyncPermission() bool {
	if tc == nil {
		return false
	}
	mode, rev, changed := tc.liveMode()
	if !changed {
		return false
	}
	prev := tc.Permission
	tc.Permission, tc.permissionRev = mode, rev
	return tc.Permission != prev
}

// liveMode 读用户此刻选的档位但不改 tc：这一轮里没切过档（或没有实时来源）时回 tc.Permission；
// 若当前会话绑定了角色 PermissionCeiling，始终对其单向收紧，绝不允许动态切档越权。
func (tc *ToolContext) liveMode() (PermissionMode, uint64, bool) {
	if tc.livePermission != nil {
		if mode, rev := tc.livePermission(tc.Scope.CWD); rev != tc.permissionRev && mode != "" {
			eff := NormalizePermissionMode(mode)
			if tc.Role != nil && tc.Role.PermissionCeiling != "" {
				eff = ClampPermission(eff, tc.Role.PermissionCeiling)
			}
			return eff, rev, true
		}
	}
	return NormalizePermissionMode(tc.Permission), tc.permissionRev, false
}

// SetRegistry 绑定工具与钩子注册表，供独立调用 ToolContext.Approve 时感知实时生效的 tool.approve 钩子链。
func (tc *ToolContext) SetRegistry(reg *Registry) {
	if tc != nil {
		tc.registry = reg
	}
}

// SetHooks 显式注入审批阶段使用的钩子快照（用于脱离主循环的单测或受控调用）。
func (tc *ToolContext) SetHooks(hooks []Hook) {
	if tc != nil {
		tc.hooks = append([]Hook(nil), hooks...)
	}
}

func (tc *ToolContext) effectiveHooks() []Hook {
	if tc == nil {
		return nil
	}
	if tc.registry != nil {
		return SortHooksStable(tc.registry.Hooks())
	}
	return SortHooksStable(tc.hooks)
}

// ToolMetadataProvider 由工具按需实现，声明所属插件、内置身份与行为类别，用于确定性工具排序与提示词点名。
type ToolMetadataProvider interface {
	Meta() prompt.ToolMeta
}

// TopLevelOnlyTool 由仅允许顶层会话（非子会话、非侧聊独立会话）暴露的工具实现。
type TopLevelOnlyTool interface {
	TopLevelOnly() bool
}

// InputAwareReadOnlyTool 由只读性取决于具体调用入参的工具按需实现（例如 mcp_call 区分只读与写工具）。
type InputAwareReadOnlyTool interface {
	ReadOnlyForInput(input json.RawMessage) bool
}

// Tool 是内置或外部扩展工具统一实现的 Go 接口。
type Tool interface {
	Definition() llm.ToolDefinition
	// ReadOnly 为真时，相邻的只读工具调用会在循环中自动并发执行。
	ReadOnly() bool
	Execute(ctx context.Context, tc *ToolContext, input json.RawMessage) ToolOutput
}

// CompactInput 承载 context.compact before 阶段只读快照，供外部策略提供自定义压缩建议。
type CompactInput struct {
	SessionID    string                `json:"sessionId,omitempty"`
	Manual       bool                  `json:"manual,omitempty"`
	IdleOnly     bool                  `json:"idleOnly,omitempty"`
	Note         string                `json:"note,omitempty"`
	Reason       string                `json:"reason,omitempty"`
	WindowTokens int                   `json:"windowTokens,omitempty"`
	Messages     []llm.Message         `json:"messages,omitempty"`
	Effective    []llm.Message         `json:"effective,omitempty"`
	PrevKeptFrom int                   `json:"prevKeptFrom,omitempty"`
	PrevHeadLen  int                   `json:"prevHeadLen,omitempty"`
	Record       session.ContextRecord `json:"record"`
}

// CompactSuggestion 描述 context.compact before 钩子的自定义压缩建议；Handled=false 表示交由本体压缩器执行。
type CompactSuggestion struct {
	Handled bool
	Keep    int
	Summary string
	Head    []llm.Message
	Via     string
	Views   map[string][]string
}

func newApprovalID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return "apr-" + hex.EncodeToString(b[:])
}

type sessionIDContextKey struct{}

// WithSessionID 在 ctx 中绑定会话 ID，使 ObserveModelEvents 等钩子在多会话并发时精准匹配所属会话。
func WithSessionID(ctx context.Context, sessionID string) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, sessionIDContextKey{}, strings.TrimSpace(sessionID))
}

// SessionIDFromContext 从 ctx 中取出由 WithSessionID 绑定的会话 ID。
func SessionIDFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	v, _ := ctx.Value(sessionIDContextKey{}).(string)
	return strings.TrimSpace(v)
}
