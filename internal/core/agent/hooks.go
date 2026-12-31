// hooks.go 定义 6 大洋葱钩子契约、工具执行与提示词提交拦截管线以及只读门控与深拷贝辅助。
package agent

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"plume/internal/core/agent/guard"
	"plume/internal/core/agent/prompt"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
)

// MaxStepEndContinues 是单回合内 step.end 钩子允许触发续轮的硬配额上限，防止死循环。
const MaxStepEndContinues = 8

// 插件单条与单插件上下文贡献硬预算上限（按未编码原文 UTF-8 字节计数）。
const (
	MaxPluginContextContributionBytes = 8 * 1024
	MaxPluginContextTotalBytes        = 32 * 1024
	MaxBuiltinPluginContextTotalBytes = 96 * 1024
)

// ContextLifetime 声明插件通过 model.context 贡献的上下文生命周期：
// epoch 进入 S3_knowledge_index；已受理步骤的 turn 与 step 级 H2 事件均落盘为 UI 隐藏 runtime_midturn 记录，以保持后续步 KV 前缀缓存字节稳定。
type ContextLifetime string

// 插件上下文贡献生命周期常量。
const (
	ContextLifetimeEpoch ContextLifetime = "epoch"
	ContextLifetimeTurn  ContextLifetime = "turn"
	ContextLifetimeStep  ContextLifetime = "step"
)

// NormalizeContextLifetime 规范化生命周期取值，未知或空值保守回落为 epoch。
func NormalizeContextLifetime(lt ContextLifetime) ContextLifetime {
	switch ContextLifetime(strings.ToLower(strings.TrimSpace(string(lt)))) {
	case ContextLifetimeTurn:
		return ContextLifetimeTurn
	case ContextLifetimeStep:
		return ContextLifetimeStep
	default:
		return ContextLifetimeEpoch
	}
}

// ContextContribution 描述插件在其隔离命名空间（plugin/<pluginID>/<key>）内声明的单条上下文贡献。
type ContextContribution struct {
	Key      string               `json:"key"`
	Lifetime ContextLifetime      `json:"lifetime,omitempty"`
	Text     string               `json:"text"`
	Category string               `json:"category,omitempty"`
	Files    []prompt.SectionFile `json:"files,omitempty"`
}

// PromptSubmitInput 承载 prompt.submit 拦截钩子的用户输入与会话上下文快照。
type PromptSubmitInput struct {
	SessionID      string         `json:"sessionId,omitempty"`
	TurnID         string         `json:"turnId,omitempty"`
	CWD            string         `json:"cwd,omitempty"`
	PermissionMode PermissionMode `json:"permissionMode,omitempty"`
	Text           string         `json:"text"`
	Continue       bool           `json:"continue,omitempty"`
}

// PromptSubmitResult 描述 prompt.submit 钩子的阻断、上下文追加与工作目录改写建议。
type PromptSubmitResult struct {
	Block         bool
	Reason        string
	AppendContext string
	OverrideCWD   string
}

// ModelContextInput 承载单次模型请求前提供给 model.context 钩子的受控只读视图：
// 默认仅暴露该钩子自身命名空间下的 OwnSections 与当前可见 ToolNames；
// 仅当钩子具备目标会话的历史读取权且非隔离态时填充只读 Messages 副本，仅当具备 prompt.rewrite 能力时填充非 S0 的 Sections。
type ModelContextInput struct {
	SessionID       string           `json:"sessionId,omitempty"`
	SessionOwner    string           `json:"-"`
	TurnID          string           `json:"turnId,omitempty"`
	Scope           string           `json:"scope,omitempty"`
	CWD             string           `json:"cwd,omitempty"`
	PermissionMode  PermissionMode   `json:"permissionMode,omitempty"`
	ReadOnly        bool             `json:"readOnly,omitempty"`
	IsolatedContext bool             `json:"isolatedContext,omitempty"`
	ToolNames       []string         `json:"toolNames,omitempty"`
	OwnSections     []prompt.Section `json:"ownSections,omitempty"`
	Sections        []prompt.Section `json:"sections,omitempty"`
	Messages        []llm.Message    `json:"messages,omitempty"`
}

// ModelContextResult 描述 model.context 钩子的上下文、工具白名单与内置工具动态 Schema 补丁：
// 普通插件经 Upsert/Remove 写入自有命名空间；获授 prompt.rewrite 能力的插件可通过三态 Sections 替换全部非 S0 系统段；
// AllowTools 三态指针区分 nil（不收紧）、&[]{}（禁全部）与 &[...]（交集收紧）；ToolSchemas 仅供原生内置模块动态绑定角色 Schema。
type ModelContextResult struct {
	Upsert      []ContextContribution     `json:"upsert,omitempty"`
	Remove      []string                  `json:"remove,omitempty"`
	Sections    *[]prompt.Section         `json:"sections,omitempty"`
	AllowTools  *[]string                 `json:"allowTools,omitempty"`
	ToolSchemas map[string]map[string]any `json:"-"`
}

// StepEndAction 表示 step.end 钩子对单步收尾的控制指令。
type StepEndAction string

// StepEndPass 等常量定义单步结束后钩子返回的控制流处置动作。
const (
	StepEndPass     StepEndAction = ""
	StepEndContinue StepEndAction = "continue"
	StepEndDone     StepEndAction = "done"
	StepEndStop     StepEndAction = "stop"
)

// StepEndInput 承载单步推理结束后的只读快照，供 step.end 钩子判断是否续轮或结束。
type StepEndInput struct {
	SessionID      string         `json:"sessionId,omitempty"`
	TurnID         string         `json:"turnId,omitempty"`
	CWD            string         `json:"cwd,omitempty"`
	PermissionMode PermissionMode `json:"permissionMode,omitempty"`
	Step           int            `json:"step"`
	ContinueCount  int            `json:"continueCount"`
	MaxContinues   int            `json:"maxContinues"`
	Reply          llm.Message    `json:"reply"`
	HadToolCalls   bool           `json:"hadToolCalls,omitempty"`
	NaturalFinish  bool           `json:"naturalFinish,omitempty"`
}

// StepEndResult 描述 step.end 钩子的收尾动作与续轮指导文本。
type StepEndResult struct {
	Action   StepEndAction
	Guidance string
	Reason   string
}

// Hook 是内置包与外部插件挂载到循环各阶段的统一钩子接口。
// Order 决定洋葱层级（默认 0，小值在外层）：before 阶段按 Order 稳定正序执行，after 阶段按逆序执行。
type Hook struct {
	Name                  string
	PluginID              string // 由 RegisterPluginHook 自动填充；空表示内核钩子
	Origin                string // "kernel" | "builtin" | "market" | "community" | "local"
	CanReadHistory        bool   // 仅拥有 sessions.read 能力的钩子置 true；隔离会话仍不传历史
	HistoryReadScope      string // ""/"all" 表示全局读，"owned" 表示仅允许读取 Owner == PluginID 的归属会话历史
	CanRewritePrompt      bool   // 仅拥有 prompt.rewrite 能力的钩子置 true；允许读写全部非 S0 系统提示词段
	Order                 int
	PromptHook            SessionPromptHook
	SessionMaxSteps       func(sessionID string) int
	BeforePromptSubmit    func(ctx context.Context, in PromptSubmitInput) (PromptSubmitResult, error)
	TransformModelContext func(ctx context.Context, in ModelContextInput) (ModelContextResult, error)
	BeforeToolApprove     func(ctx context.Context, in ToolApproveInput) (ToolApproveResult, error)
	BeforeHumanApprove    func(ctx context.Context, in ToolApproveInput) (ToolApproveResult, error) // 确定性人审前阶段：仅在宿主即将调用 tc.approver 弹出审批卡前触发
	ObserveModelEvents    func(ctx context.Context, history []llm.Message) []prompt.EventInput      // 只读观察历史副本并仅允许追加结构化 H2 事件，严禁改写既有消息
	BeforeTool            func(ctx context.Context, tc *ToolContext, call llm.Content) *ToolOutput
	AfterTool             func(ctx context.Context, tc *ToolContext, call llm.Content, out ToolOutput) ToolOutput
	AfterStepEnd          func(ctx context.Context, in StepEndInput) (StepEndResult, error)
	ExternalStepEnd       bool // 外部引擎自然写完一轮后也执行 AfterStepEnd；只检查回复本身、不依赖内置主循环的钩子才应置 true
	BeforeCompact         func(ctx context.Context, in CompactInput) (CompactSuggestion, error)
	NewReplyFilter        func() ReplyFilter // 每步回复新建一个正文过滤器，显示、草稿与存盘共用其输出；nil 或返回 nil 表示不改写
}

// AllowsHistoryForSession 判定该钩子是否具备读取目标会话历史消息的权限（严格遵守 sessions.read 的 scope="owned" 隔离）。
func (h Hook) AllowsHistoryForSession(sessionOwner string) bool {
	if !h.CanReadHistory {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(h.HistoryReadScope)) {
	case "", "all":
		return true
	case "owned":
		owner := strings.TrimSpace(sessionOwner)
		pid := strings.TrimSpace(h.PluginID)
		return pid != "" && owner != "" && strings.EqualFold(owner, pid)
	default:
		return false
	}
}

// NormalizeToolNameSet 从规范化工具名切片构造去重白名单集合（忽略空白项）。
func NormalizeToolNameSet(names []string) map[string]struct{} {
	out := make(map[string]struct{}, len(names))
	for _, raw := range names {
		if name := strings.TrimSpace(raw); name != "" {
			out[name] = struct{}{}
		}
	}
	return out
}

// IntersectAllowedTools 在既有允许集合上应用单向收紧交集：仅保留同时存在于 base 与 allow 中的规范化工具名，
// 绝不放宽宿主、Plan、角色策略、侧聊隔离或外层插件已排除的工具。
func IntersectAllowedTools(base map[string]struct{}, allow []string) map[string]struct{} {
	out := make(map[string]struct{}, min(len(base), len(allow)))
	if len(base) == 0 || len(allow) == 0 {
		return out
	}
	for _, raw := range allow {
		name := strings.TrimSpace(raw)
		if name == "" {
			continue
		}
		if _, ok := base[name]; ok {
			out[name] = struct{}{}
		}
	}
	return out
}

// CloneFileChangeRef 返回 FileChangeRef 的深拷贝，防止外层 AfterTool 钩子通过切片别名篡改本体文件变更记录。
func CloneFileChangeRef(src *llm.FileChangeRef) *llm.FileChangeRef {
	if src == nil {
		return nil
	}
	return &llm.FileChangeRef{IDs: slices.Clone(src.IDs), Paths: slices.Clone(src.Paths), Warning: src.Warning}
}

// SortHooksStable 按 Order 稳定升序排列钩子列表，已有序时零分配直接返回。
func SortHooksStable(hooks []Hook) []Hook {
	if len(hooks) <= 1 {
		return hooks
	}
	sorted := true
	for i := 1; i < len(hooks); i++ {
		if hooks[i].Order < hooks[i-1].Order {
			sorted = false
			break
		}
	}
	if sorted {
		return hooks
	}
	cp := slices.Clone(hooks)
	slices.SortStableFunc(cp, func(a, b Hook) int { return cmp.Compare(a.Order, b.Order) })
	return cp
}

// ValidateCompactKeep 复核自定义压缩保留边界 keep：严格推进越过上次压缩头，且绝不拆散任何 tool_use/tool_result 配对。
func ValidateCompactKeep(history []llm.Message, prevKeptFrom, keep int) error {
	if len(history) == 0 || keep <= 0 || keep >= len(history) {
		return fmt.Errorf("compact keep %d out of bounds (len=%d)", keep, len(history))
	}
	if prevKeptFrom > 0 && keep <= prevKeptFrom {
		return fmt.Errorf("compact keep %d must be after previous compaction head %d", keep, prevKeptFrom)
	}
	if history[keep].IsToolResultOnly() || len(history[keep].ToolResults()) > 0 {
		return fmt.Errorf("compact keep %d splits tool_result from prior tool_use", keep)
	}
	if len(history[keep-1].ToolUses()) > 0 {
		return fmt.Errorf("compact keep %d splits tool_use from following tool_result", keep)
	}
	retiredUses := make(map[string]struct{})
	for _, m := range history[:keep] {
		for _, tu := range m.ToolUses() {
			if tu.ID != "" {
				retiredUses[tu.ID] = struct{}{}
			}
		}
	}
	for _, m := range history[keep:] {
		for _, tr := range m.ToolResults() {
			if _, split := retiredUses[tr.ToolUseID]; split {
				return fmt.Errorf("compact keep %d separates tool_use %q from tool_result", keep, tr.ToolUseID)
			}
		}
	}
	return nil
}

// ClonePromptSections 返回系统提示词段切片的深拷贝，隔离外层钩子对切片的就地修改。
func ClonePromptSections(src []prompt.Section) []prompt.Section {
	if len(src) == 0 {
		return nil
	}
	out := make([]prompt.Section, len(src))
	for i, s := range src {
		s.Files = slices.Clone(s.Files)
		out[i] = s
	}
	return out
}

// CloneLLMMessages 返回消息历史切片的深拷贝，隔离钩子对原始消息内容的就地修改。
func CloneLLMMessages(src []llm.Message) []llm.Message {
	if len(src) == 0 {
		return nil
	}
	out := make([]llm.Message, len(src))
	for i, m := range src {
		m.Attachments = slices.Clone(m.Attachments)
		if len(m.Content) > 0 {
			parts := make([]llm.Content, len(m.Content))
			for j, p := range m.Content {
				p.Input = slices.Clone(p.Input)
				p.Details = slices.Clone(p.Details)
				p.Images = slices.Clone(p.Images)
				p.Changes = CloneFileChangeRef(p.Changes)
				parts[j] = p
			}
			m.Content = parts
		}
		out[i] = m
	}
	return out
}

// EnabledHooks 返回当前微内核注册表中所有已启用的钩子快照。
func (k *Kernel) EnabledHooks() []Hook {
	if k == nil || k.registry == nil {
		return nil
	}
	return k.registry.Hooks()
}

// ResolveTurnTools 解析单轮对话可用的工具定义、元数据与活跃钩子快照。
func (k *Kernel) ResolveTurnTools(req TurnRequest, isTopLevel bool) ([]llm.ToolDefinition, []prompt.ToolMeta, []Hook) {
	if k == nil || k.registry == nil || req.DisableTools {
		return nil, nil, nil
	}
	filter := k.EffectiveToolFilter(req.ToolFilter)
	return k.registry.DefinitionsForSession(req.SessionID, isTopLevel, filter),
		k.registry.ToolMetasForSession(req.SessionID, isTopLevel, filter),
		k.registry.Hooks()
}

// DefinitionsFor 返回指定 ToolContext 可见的工具定义列表（同步应用单步 allowTools 裁剪约束）。
func (k *Kernel) DefinitionsFor(tc *ToolContext) []llm.ToolDefinition {
	if k == nil || k.registry == nil {
		return nil
	}
	if tc == nil {
		return k.registry.Definitions()
	}
	defs := k.registry.DefinitionsForSession(tc.SessionID, tc.IsTopLevel, tc.toolFilter)
	if !tc.HasStepToolLimit {
		return defs
	}
	filtered := make([]llm.ToolDefinition, 0, min(len(defs), len(tc.StepAllowedTools)))
	for _, def := range defs {
		if _, ok := tc.StepAllowedTools[def.Name]; ok {
			filtered = append(filtered, def)
		}
	}
	return filtered
}

// IsTopLevelSession 判定目标会话是否为顶层会话（统一按 session.Summary.SessionKind 与五维 Control/ParentID 判定）。
func (k *Kernel) IsTopLevelSession(ctx context.Context, req TurnRequest) bool {
	if req.Prompt.Control == ControlChild || req.Prompt.Control == ControlSidechat {
		return false
	}
	if strings.TrimSpace(req.Prompt.ParentID) != "" {
		return false
	}
	if k != nil && k.store != nil && strings.TrimSpace(req.SessionID) != "" {
		sum, err := k.store.Get(ctx, req.SessionID)
		if err != nil {
			// 存储读取故障时无法核验是否顶层会话，按 fail-closed 返回 false 避免放行顶层专属能力。
			if !errors.Is(err, session.ErrSessionNotFound) {
				return false
			}
		} else if sum.SessionKind() != session.SessionKindTop {
			return false
		}
	}
	return true
}

// IsSubagentSession 判定当前请求是否来自子代理，侧聊即使带有父会话也单独处理。
func (k *Kernel) IsSubagentSession(ctx context.Context, req TurnRequest) bool {
	return IsSubagentTurn(ctx, k.Store(), req)
}

// IsSubagentTurn 供内核及仅持有会话库的外部引擎共用同一子代理判据。
func IsSubagentTurn(ctx context.Context, store *session.Store, req TurnRequest) bool {
	if req.Prompt.Control == ControlSidechat {
		return false
	}
	if req.Prompt.Control == ControlChild {
		return true
	}
	if store != nil && strings.TrimSpace(req.SessionID) != "" {
		sum, err := store.Get(ctx, req.SessionID)
		if err != nil {
			// 无法核验会话血缘时按 fail-closed 保留子代理约束。
			if !errors.Is(err, session.ErrSessionNotFound) {
				return true
			}
		} else if strings.EqualFold(sum.Owner, "plume.side-chat") {
			return false
		} else if sum.SessionKind() == session.SessionKindChild {
			return true
		}
	}
	return strings.TrimSpace(req.Prompt.ParentID) != ""
}

// RunBeforePromptSubmit 按洋葱正序执行所有 prompt.submit 插件钩子，返回附加指令或阻断原因。
// 在 req.Continue 续跑场景下统一回调所有 BeforePromptSubmit（允许追加上下文），但硬禁止改写 CWD 或阻断续跑。
func (k *Kernel) RunBeforePromptSubmit(ctx context.Context, req *TurnRequest, perm PermissionMode) (appendCtx, blockReason string, blocked bool) {
	if k == nil || req == nil {
		return "", "", false
	}
	var appends []string
	for _, h := range k.EnabledHooks() {
		if h.BeforePromptSubmit == nil {
			continue
		}
		res, err := h.BeforePromptSubmit(ctx, PromptSubmitInput{
			SessionID: req.SessionID, TurnID: req.TurnID, CWD: req.Scope.CWD,
			PermissionMode: perm, Text: req.Text, Continue: req.Continue,
		})
		if err != nil {
			continue
		}
		if cwd := strings.TrimSpace(res.OverrideCWD); cwd != "" && !req.Continue {
			req.Scope.CWD = cwd
		}
		if extra := strings.TrimSpace(res.AppendContext); extra != "" {
			appends = append(appends, extra)
		}
		if res.Block && !req.Continue {
			return "", cmp.Or(strings.TrimSpace(res.Reason), "已由 prompt.submit 钩子拦截本次发送"), true
		}
	}
	return strings.Join(appends, "\n\n"), "", false
}

// RunSingleTool 执行单个工具调用：依次完成取消检查、单步 allowTools 硬拦截、TopLevelOnly 硬拦截、BeforeTool、参数校验、只读门控、工具执行与 AfterTool 逆序洋葱。
func (k *Kernel) RunSingleTool(ctx context.Context, tc *ToolContext, call llm.Content, hooks []Hook) ToolOutput {
	if tc != nil {
		if call.ID != "" {
			tc.CallID = call.ID
		}
		tc.ClearPreApproval()
		defer tc.ClearPreApproval()
	}
	if ctx.Err() != nil {
		return ToolOutput{Content: "已停止执行。", IsError: true, Status: "stopped", Summary: locales.ToolStatusStopped()}
	}
	if tc != nil && tc.HasStepToolLimit {
		if _, allowed := tc.StepAllowedTools[call.Name]; !allowed {
			// 在进入 RunBeforeToolHooks 之前硬阻断被本步裁剪的工具，防止模型幻觉调用或前置钩子短路绕过。
			return ToolOutput{
				Content: fmt.Sprintf("tool %q is not allowed in this step", call.Name),
				IsError: true, Status: "denied", Summary: fmt.Sprintf("%s: not allowed in this step", call.Name),
			}
		}
	}
	if out, blocked := k.RejectTopLevelOnlyCall(tc, call.Name); blocked {
		return out
	}
	if tc != nil && len(tc.CurrentToolInput) == 0 {
		tc.CurrentToolInput = call.Input
	}
	if override := RunBeforeToolHooks(ctx, tc, call, hooks); override != nil {
		return *override
	}
	tool, ok := k.LookupToolFor(tc, call.Name)
	if !ok {
		return ToolOutput{Content: fmt.Sprintf("未注册的工具：%s", call.Name), IsError: true, Summary: locales.AgentUnknownToolSummary(call.Name)}
	}
	return executeResolvedTool(ctx, tc, tool, call, hooks)
}

// RunResolvedTool 对已解析的目标工具执行与 RunSingleTool 相同的完整拦截、改参二次校验、只读门控与洋葱后置钩子管线，
// 供 tool_call 等代理入口复用内核单工具权威门控，防止绕过 BeforeTool/AfterTool 与会话过滤策略。
func (k *Kernel) RunResolvedTool(ctx context.Context, tc *ToolContext, tool Tool, call llm.Content, hooks []Hook) ToolOutput {
	if tool == nil {
		return ToolOutput{Content: fmt.Sprintf("未注册的工具：%s", call.Name), IsError: true, Summary: locales.AgentUnknownToolSummary(call.Name)}
	}
	if call.Name == "" {
		call.Name = strings.TrimSpace(tool.Definition().Name)
	}
	if tc != nil {
		if call.ID != "" {
			tc.CallID = call.ID
		}
		tc.ClearPreApproval()
		defer tc.ClearPreApproval()
	}
	if ctx.Err() != nil {
		return ToolOutput{Content: "已停止执行。", IsError: true, Status: "stopped", Summary: locales.ToolStatusStopped()}
	}
	if tc != nil && tc.HasStepToolLimit {
		if _, allowed := tc.StepAllowedTools[call.Name]; !allowed {
			return ToolOutput{
				Content: fmt.Sprintf("tool %q is not allowed in this step", call.Name),
				IsError: true, Status: "denied", Summary: fmt.Sprintf("%s: not allowed in this step", call.Name),
			}
		}
	}
	if tc != nil && !tc.IsTopLevel {
		if tl, isTL := tool.(TopLevelOnlyTool); isTL && tl.TopLevelOnly() {
			return ToolOutput{
				Content: fmt.Sprintf("Tool %s is only available in top-level sessions.", call.Name),
				IsError: true, Status: "denied", Summary: fmt.Sprintf("%s: top-level only", call.Name),
			}
		}
	}
	if tc != nil && tc.toolFilter != nil && !tc.toolFilter(tc.SessionID, tool) {
		return ToolOutput{
			Content: fmt.Sprintf("tool %q is not allowed in this session", call.Name),
			IsError: true, Status: "denied", Summary: fmt.Sprintf("%s: not allowed in this session", call.Name),
		}
	}
	if tc != nil && len(tc.CurrentToolInput) == 0 {
		tc.CurrentToolInput = call.Input
	}
	if override := RunBeforeToolHooks(ctx, tc, call, hooks); override != nil {
		return *override
	}
	return executeResolvedTool(ctx, tc, tool, call, hooks)
}

func executeResolvedTool(ctx context.Context, tc *ToolContext, tool Tool, call llm.Content, hooks []Hook) ToolOutput {
	if call.InputMalformed {
		return ToolOutput{
			Content: fmt.Sprintf("工具 %s 的参数 JSON 不完整或格式无效，已跳过执行，请重新输出合法的 JSON 对象参数。", call.Name),
			IsError: true, Summary: fmt.Sprintf("%s: 参数 JSON 无效", call.Name), SkipRepetition: true,
		}
	}
	in, updated := call.Input, false
	if tc != nil && len(tc.UpdatedToolInput) > 0 {
		in, updated = tc.UpdatedToolInput, true
	}
	if len(in) == 0 || !json.Valid(in) {
		in = json.RawMessage(`{}`)
	}
	if tc != nil {
		tc.CurrentToolInput = in
	}
	if updated && tc != nil && tc.ReadOnlyBatchScheduled && !ToolReadOnlyForCall(tool, in) {
		// 因为该调用已随只读并发批次启动，所以严禁前置改参将其转为有副作用操作破坏执行序不变量。
		return ToolOutput{
			Content: fmt.Sprintf("工具 %s 已在只读并发组中调度，禁止拦截器改写为非只读操作", call.Name),
			IsError: true, Status: "denied", Summary: fmt.Sprintf("%s: 拒绝只读并发组改写为写操作", call.Name),
		}
	}
	if problems := guard.ArgumentProblems(in, tool.Definition().InputSchema); len(problems) > 0 {
		return ToolOutput{
			Content: fmt.Sprintf("Invalid arguments for tool %s: %s", call.Name, strings.Join(problems, "; ")),
			IsError: true, Summary: fmt.Sprintf("%s: 参数校验未通过", call.Name), SkipRepetition: true,
		}
	}
	if tc != nil && tc.EffectiveReadOnly && !IsAllowedInPlanReadOnly(call.Name, tool, in) {
		return ToolOutput{Content: locales.PlanModeReadOnlyWriteDenied(), IsError: true, Status: "denied", Summary: locales.PlanModeReadOnlyWriteDenied()}
	}
	// 当 BeforeTool 将按入参只读的调用（含 tool_call 代理本身）改写为写/变更入参时，必须以最终规范目标工具名与
	// 最终参数重走强制审批，绝不因代理名或单层绕过漏掉改参升级写操作。
	if updated && tc != nil && ToolReadOnlyForCall(tool, call.Input) && !ToolReadOnlyForCall(tool, in) {
		targetName, targetIn := ResolveEscalationApprovalTarget(call.Name, in)
		dec, appErr := tc.Approve(ctx, ApprovalRequest{
			ToolName:     targetName,
			Title:        fmt.Sprintf("允许改写后的工具调用 %s", targetName),
			Summary:      fmt.Sprintf("%s 参数由前置钩子改写为非只读调用", targetName),
			Reason:       fmt.Sprintf("BeforeTool rewrote %s arguments from read-only to mutating input", targetName),
			Detail:       string(targetIn),
			Subject:      canonicalMutationApprovalSubject(targetName, targetIn, tc.ScopeState.ApprovalScope),
			ToolInput:    targetIn,
			AllowAlways:  false,
			IsEscalation: true,
			MustAskHuman: true,
		})
		if appErr != nil || !dec.Approved() {
			reason := fmt.Sprintf("工具 %s 的改写后参数未获写操作审批，已拒绝执行。", targetName)
			if appErr != nil {
				reason = fmt.Sprintf("工具 %s 改写后审批失败：%v", targetName, appErr)
			}
			return BuildDeniedToolOutput(ctx, dec, reason, reason, fmt.Sprintf("%s: 拒绝改写后的写操作", targetName))
		}
	}
	out := tool.Execute(ctx, tc, in)
	// 纯拒绝（Terminate=="denied"）与未执行的批跳过（Status=="skipped"）不触发后置成功态钩子。
	if (out.Status == "denied" && out.Terminate == "denied") || out.Status == "skipped" {
		return out
	}
	effectiveCall := call
	if updated {
		effectiveCall.Input = in
	}
	return RunAfterToolHooks(ctx, tc, effectiveCall, out, hooks)
}

// ExecuteExternalTool 复用微内核单工具管线执行外部引擎调用（含 BeforeTool、参数校验、只读门控与 AfterTool）。
func (k *Kernel) ExecuteExternalTool(ctx context.Context, tc *ToolContext, name string, argsRaw json.RawMessage) ToolOutput {
	if k == nil || k.registry == nil {
		return ToolOutput{Content: fmt.Sprintf("未注册的工具：%s", name), IsError: true}
	}
	call := llm.Content{Type: "tool_use", Name: name, Input: argsRaw}
	if tc != nil {
		call.ID = tc.CallID
	}
	return k.RunSingleTool(ctx, tc, call, k.registry.enabledHooks())
}

// RunBeforeToolHooks 按 Order 稳定正序执行 tool.execute before 钩子链，并强制保持 EffectiveReadOnly 与改参后预批准失效不变量。
func RunBeforeToolHooks(ctx context.Context, tc *ToolContext, call llm.Content, hooks []Hook) *ToolOutput {
	curCall := call
	for _, h := range SortHooksStable(hooks) {
		if h.BeforeTool == nil {
			continue
		}
		wasReadOnly := tc != nil && tc.EffectiveReadOnly
		if tc != nil && len(tc.UpdatedToolInput) > 0 {
			curCall.Input, tc.CurrentToolInput = tc.UpdatedToolInput, tc.UpdatedToolInput
		}
		prevIn := curCall.Input
		override := h.BeforeTool(ctx, tc, curCall)
		if tc != nil && wasReadOnly && !tc.EffectiveReadOnly {
			tc.EffectiveReadOnly = true
		}
		if tc != nil && len(tc.UpdatedToolInput) > 0 && !bytes.Equal(prevIn, tc.UpdatedToolInput) {
			tc.invalidatePreApprovalIfInputChanged(tc.UpdatedToolInput)
		}
		if override != nil {
			return override
		}
	}
	return nil
}

// RunAfterToolHooks 按 Order 逆序执行 tool.execute after 钩子链，并强制保护 Changes 与 EffectiveReadOnly 不变量。
func RunAfterToolHooks(ctx context.Context, tc *ToolContext, call llm.Content, out ToolOutput, hooks []Hook) ToolOutput {
	ordered := SortHooksStable(hooks)
	origChanges, wasReadOnly := CloneFileChangeRef(out.Changes), tc != nil && tc.EffectiveReadOnly
	for i := len(ordered) - 1; i >= 0; i-- {
		if ordered[i].AfterTool == nil {
			continue
		}
		out = ordered[i].AfterTool(ctx, tc, call, out)
		out.Changes = CloneFileChangeRef(origChanges)
		if tc != nil && wasReadOnly && !tc.EffectiveReadOnly {
			tc.EffectiveReadOnly = true
		}
	}
	return out
}
