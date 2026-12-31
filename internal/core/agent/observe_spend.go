// observe_spend.go 管理工具上下文运行时注入、通用脱敏轨迹上报以及零 preparedStepContext 耦合的纯数值费用账本写入。
package agent

import (
	"cmp"
	"context"
	"fmt"
	"log"
	"strings"
	"time"

	"plume/internal/core/agent/compaction"
	"plume/internal/core/agent/prompt"
	"plume/internal/core/agent/runtime/bgjobs"
	"plume/internal/core/agent/runtime/telemetry"
	"plume/internal/core/agent/runtime/wakeups"
	"plume/internal/core/llm"
	"plume/internal/core/llm/catalog"
	"plume/internal/core/session"
	"plume/internal/core/workspace/approval"
	"plume/internal/infra/redact"
)

type runtimeHandles struct {
	bgJobs    *bgjobs.Manager
	wakeups   *wakeups.Manager
	observer  telemetry.Observer
	lifecycle TurnLifecycle
}

// LookupToolFor 按工具上下文所属会话、过滤规则、单步裁剪集合与顶层资格查找可执行工具。
func (k *Kernel) LookupToolFor(tc *ToolContext, name string) (Tool, bool) {
	if k == nil || k.registry == nil {
		return nil, false
	}
	if tc == nil {
		return k.registry.Lookup(name)
	}
	if tc.HasStepToolLimit {
		if _, allowed := tc.StepAllowedTools[name]; !allowed {
			return nil, false
		}
	}
	t, ok := k.registry.LookupFor(tc.SessionID, name, tc.toolFilter)
	if !ok {
		return nil, false
	}
	if !tc.IsTopLevel {
		if tl, isTL := t.(TopLevelOnlyTool); isTL && tl.TopLevelOnly() {
			return nil, false
		}
	}
	return t, true
}

// ToolMetaSnapshot 描述从工具上下文或注册表解析出的真实工具元数据、只读声明与会话作用域。
type ToolMetaSnapshot struct {
	Meta         prompt.ToolMeta
	ReadOnly     bool
	SessionScope string
}

// LookupToolMeta 按工具名从注册表查找已启用工具的真实元数据与只读声明，供未绑定内核的回落路径复用。
func (r *Registry) LookupToolMeta(name string) (ToolMetaSnapshot, bool) {
	if r == nil {
		return ToolMetaSnapshot{}, false
	}
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return ToolMetaSnapshot{}, false
	}
	t, ok := r.Lookup(trimmed)
	if !ok || t == nil {
		return ToolMetaSnapshot{}, false
	}
	return toolMetaSnapshotFromRegistry(r, t, trimmed), true
}

// LookupToolMeta 按当前工具上下文查找可执行工具的真实元数据与只读声明。
// 优先委托绑定内核的 LookupToolFor；未绑定内核时回退检查 tc.registry，并兼顾当前步延迟工具池。
func (tc *ToolContext) LookupToolMeta(name string) (ToolMetaSnapshot, bool) {
	if tc == nil {
		return ToolMetaSnapshot{}, false
	}
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return ToolMetaSnapshot{}, false
	}
	var (
		t   Tool
		ok  bool
		reg *Registry
	)
	if tc.kernel != nil {
		reg = tc.kernel.registry
		t, ok = tc.kernel.LookupToolFor(tc, trimmed)
	} else if tc.registry != nil {
		reg = tc.registry
		t, ok = tc.registry.LookupFor(tc.SessionID, trimmed, tc.toolFilter)
	}
	if ok && t != nil {
		return toolMetaSnapshotFromRegistry(reg, t, trimmed), true
	}
	if cand, found := tc.DeferredTools[trimmed]; found {
		cat := ""
		if strings.HasPrefix(strings.ToLower(trimmed), "mcp__") {
			cat = "mcp"
		}
		return ToolMetaSnapshot{
			Meta: prompt.ToolMeta{
				Name:     cmp.Or(strings.TrimSpace(cand.Name), trimmed),
				Plugin:   strings.TrimSpace(cand.PluginID),
				Category: cat,
			},
			ReadOnly: cand.ReadOnly,
		}, true
	}
	return ToolMetaSnapshot{}, false
}

func toolMetaSnapshotOf(t Tool) ToolMetaSnapshot {
	if t == nil {
		return ToolMetaSnapshot{}
	}
	snap := ToolMetaSnapshot{
		Meta:     prompt.ToolMeta{Name: strings.TrimSpace(t.Definition().Name)},
		ReadOnly: t.ReadOnly(),
	}
	if mp, ok := t.(ToolMetadataProvider); ok {
		m := mp.Meta()
		if strings.TrimSpace(m.Name) == "" {
			m.Name = snap.Meta.Name
		}
		snap.Meta = m
	}
	if sc, ok := t.(interface{ SessionScope() string }); ok {
		snap.SessionScope = strings.TrimSpace(sc.SessionScope())
	}
	return snap
}

func toolMetaSnapshotFromRegistry(reg *Registry, t Tool, name string) ToolMetaSnapshot {
	snap := toolMetaSnapshotOf(t)
	if reg != nil && snap.Meta.Plugin == "" {
		if regMeta, ok := reg.ToolRegistrationMeta(name); ok && regMeta.PluginID != "" {
			snap.Meta.Plugin = regMeta.PluginID
			if !snap.Meta.Builtin {
				if _, hasMP := t.(ToolMetadataProvider); !hasMP {
					snap.Meta.Builtin = strings.HasPrefix(regMeta.PluginID, "plume.")
				}
			}
		}
	}
	return snap
}

// RejectTopLevelOnlyCall 在 BeforeTool 钩子与工具执行前于内核层强制拦截子会话调用 TopLevelOnlyTool。
func (k *Kernel) RejectTopLevelOnlyCall(tc *ToolContext, name string) (ToolOutput, bool) {
	if k == nil || k.registry == nil || tc == nil || tc.IsTopLevel {
		return ToolOutput{}, false
	}
	t, ok := k.registry.Lookup(name)
	if !ok {
		return ToolOutput{}, false
	}
	if tl, isTL := t.(TopLevelOnlyTool); isTL && tl.TopLevelOnly() {
		return ToolOutput{
			Content: fmt.Sprintf("Tool %s is only available in top-level sessions.", name),
			IsError: true, Status: "denied", Summary: fmt.Sprintf("%s: top-level only", name),
		}, true
	}
	return ToolOutput{}, false
}

// NewTurnToolContext 为默认推理循环构造带权限升级联动的工具执行上下文。
func (k *Kernel) NewTurnToolContext(ctx context.Context, req *TurnRequest, perm *PermissionMode, effReadOnly, isTopLevel bool) *ToolContext {
	tc := k.buildBaseToolContext(ctx, req, *perm, effReadOnly, isTopLevel)
	tc.ScopeState = ExecutionScope{
		CWD:                 req.Scope.CWD,
		ChatWorkspace:       req.Scope.ChatWorkspace,
		ExtraRoots:          append([]string(nil), req.Scope.ExtraRoots...),
		DataDir:             req.Scope.DataDir,
		ScratchDir:          req.Prompt.ScratchDir,
		Permission:          *perm,
		PermissionTightened: req.PermissionTightened,
		PlanReadOnly:        effReadOnly && isTopLevel,
		InheritedReadOnly:   effReadOnly && !isTopLevel,
	}
	tc.OnPlanApproved = func(enableAuto bool) {
		tc.ScopeState = tc.ScopeState.ApprovePlan()
		stillReadOnly := tc.ScopeState.EffectiveReadOnly()
		tc.EffectiveReadOnly = stillReadOnly
		req.Prompt.ReadOnly = stillReadOnly
		if enableAuto && !stillReadOnly && !req.PermissionTightened && tc.Permission == PermissionAsk {
			tc.Permission = PermissionAuto
			*perm = PermissionAuto
		}
		if req.SessionID != "" {
			k.SetLivePlanMode(req.SessionID, false)
		}
		if k.store != nil && req.SessionID != "" {
			if err := k.store.UpdateContext(context.WithoutCancel(ctx), req.SessionID, func(cur *session.ContextRecord) {
				cur.PlanMode = false
			}); err != nil {
				log.Printf("plume: agent clear plan mode (session=%q) failed: %v", req.SessionID, err)
			}
		}
		if req.OnPlanApproved != nil {
			req.OnPlanApproved(enableAuto)
		}
	}
	return tc
}

// NewExternalToolContext 为外部执行引擎构造并发只读不可变的工具执行上下文（含注册表、永久授权、产物库与计划审批联动）。
// 因为该 *ToolContext 会被 mcpbridge HTTP 协程与 capimpl 能力协程并发拷贝读取，
// 所以 OnPlanApproved 绝不原地改写 tc 字段，动态解锁由 mcpbridge 原子状态与引擎续跑回合承载。
func (k *Kernel) NewExternalToolContext(ctx context.Context, req TurnRequest, effReadOnly, isTopLevel bool) *ToolContext {
	if k == nil {
		return nil
	}
	tc := k.buildBaseToolContext(ctx, &req, approval.NormalizeMode(req.Permission), effReadOnly, isTopLevel)
	onPlanApproved := req.OnPlanApproved
	sessionID := req.SessionID
	tc.OnPlanApproved = func(enableAuto bool) {
		if sessionID != "" {
			k.SetLivePlanMode(sessionID, false)
		}
		if k.store != nil && sessionID != "" {
			if err := k.store.UpdateContext(context.WithoutCancel(ctx), sessionID, func(cur *session.ContextRecord) {
				cur.PlanMode = false
			}); err != nil {
				log.Printf("plume: agent clear external plan mode (session=%q) failed: %v", sessionID, err)
			}
		}
		if onPlanApproved != nil {
			onPlanApproved(enableAuto)
		}
	}
	return tc
}

func (k *Kernel) buildBaseToolContext(ctx context.Context, req *TurnRequest, perm PermissionMode, effReadOnly, isTopLevel bool) *ToolContext {
	k.alwaysMu.Lock()
	alwaysStore := k.alwaysStore
	k.alwaysMu.Unlock()
	tc := &ToolContext{
		IsSubagent:            k.IsSubagentSession(ctx, *req),
		SessionID:             req.SessionID,
		Scope:                 req.Scope,
		Permission:            approval.NormalizeMode(perm),
		Attendance:            req.Attendance,
		PermissionTightened:   req.PermissionTightened,
		EffectiveReadOnly:     effReadOnly,
		DisableStandingGrants: req.DisableStandingGrants,
		Store:                 k.store,
		Artifacts:             k.ArtifactStore(),
		Resources:             k.ResourceRouter(),
		FileChanges:           k.FileChangesManager(),
		HumanRequester:        req.HumanRequester,
		LaunchPlanSession:     req.LaunchPlanSession,
		approver:              req.Approver,
		livePermission:        req.LivePermission,
		alwaysStore:           alwaysStore,
		onGrantCommitted:      req.OnGrantCommitted,
		onGrantSaveError:      req.OnGrantSaveError,
		toolFilter:            k.EffectiveToolFilter(req.ToolFilter),
		registry:              k.registry,
		kernel:                k,
	}
	k.populateRuntimeToolContext(tc, req, isTopLevel)
	return tc
}

func (k *Kernel) populateRuntimeToolContext(tc *ToolContext, req *TurnRequest, isTopLevel bool) {
	k.alwaysMu.Lock()
	tc.Scratch = k.scratchMgr
	tc.BgJobs = k.rt.bgJobs
	tc.Wakeups = k.rt.wakeups
	tc.Telemetry = k.rt.observer
	k.alwaysMu.Unlock()

	tc.TurnID = req.TurnID
	tc.IsTopLevel = isTopLevel
	if k.registry != nil {
		reg := k.registry
		tc.HasTool = func(name string) bool {
			if tc.HasStepToolLimit {
				if _, allowed := tc.StepAllowedTools[name]; !allowed {
					return false
				}
			}
			t, ok := reg.LookupFor(tc.SessionID, name, tc.toolFilter)
			if !ok {
				return false
			}
			if !isTopLevel {
				if tl, isTL := t.(TopLevelOnlyTool); isTL && tl.TopLevelOnly() {
					return false
				}
			}
			return true
		}
	}
}

// RecordBackgroundDelivery 将后台命令完工、monitor 批次或定时唤醒送达事件脱敏记入遥测流。
func (k *Kernel) RecordBackgroundDelivery(sessionID, jobID, summary, detail string) {
	telemetry.RecordNotice(k.Observer(), "", sessionID, jobID, summary, detail)
}

// ObserveToolStart 记录工具开始执行事件；RecordSeq 绑定所属助手 tool_use 记录序号，结合 CallID 关联执行轨迹。
func (k *Kernel) ObserveToolStart(tc *ToolContext, call llm.Content, start time.Time) {
	if tc == nil {
		return
	}
	telemetry.RecordToolCall(k.Observer(), telemetry.ToolCallInput{
		EngineID:  tc.EngineID,
		SessionID: tc.SessionID,
		Turn:      tc.TurnNo,
		RecordSeq: tc.AssistantRecordSeq,
		ToolName:  call.Name,
		CallID:    call.ID,
		RawInput:  string(call.Input),
		StartedAt: start.UnixMilli(),
	})
}

// ObserveToolDone 记录工具完成结果事件。
// 因为 tool_result 记录在整批工具执行完毕后才统一写入 records，存在延迟可见性，
// 所以此处 RecordSeq 指向所属助手 tool_use 记录序号，消费方须结合 callId、requestId 与 recordSeq 联合定位。
func (k *Kernel) ObserveToolDone(tc *ToolContext, call, res llm.Content, start time.Time) {
	if tc == nil {
		return
	}
	telemetry.RecordToolResult(k.Observer(), telemetry.ToolResultInput{
		EngineID:   tc.EngineID,
		SessionID:  tc.SessionID,
		Turn:       tc.TurnNo,
		RecordSeq:  tc.AssistantRecordSeq,
		ToolName:   call.Name,
		CallID:     call.ID,
		ResStatus:  res.Status,
		IsError:    res.IsError,
		Summary:    res.Summary,
		RawInput:   string(call.Input),
		Output:     res.Result,
		Detail:     string(res.Details),
		StartedAt:  start.UnixMilli(),
		DurationMs: res.DurationMs,
	})
}

func observeApproval(tc *ToolContext, req ApprovalRequest, granted bool, err error) {
	if tc == nil {
		return
	}
	telemetry.RecordApproval(tc.Telemetry, telemetry.ApprovalInput{
		EngineID:   tc.EngineID,
		SessionID:  tc.SessionID,
		Turn:       tc.TurnNo,
		RecordSeq:  tc.AssistantRecordSeq,
		ToolName:   req.ToolName,
		CallID:     req.CallID,
		ReqSummary: req.Summary,
		Granted:    granted,
		Err:        err,
	})
}

// ObserveTurnEnd 记录本轮停机终态到脱敏遥测流。
func (k *Kernel) ObserveTurnEnd(sessionID, engineID string, turn int, reason session.TurnStopReason, errMsg string) {
	obs := k.Observer()
	if obs == nil || !obs.Enabled() || strings.TrimSpace(sessionID) == "" {
		return
	}
	status := telemetry.StatusDone
	switch reason {
	case session.StopReasonError, session.StopReasonStalled, session.StopReasonMaxTurns:
		status = telemetry.StatusError
	case session.StopReasonAborted:
		status = telemetry.StatusInterrupted
	}
	obs.Record(telemetry.Event{
		SessionID: sessionID,
		EngineID:  strings.TrimSpace(engineID),
		At:        time.Now().UnixMilli(),
		Turn:      max(0, turn),
		Source:    telemetry.SourceLifecycle,
		Status:    status,
		Summary:   redact.Text("turn end: " + string(reason)),
		Detail:    telemetry.SanitizeText(errMsg, telemetry.MaxSnippetRunes),
	})
}

// FinishTurnStop 持久化本轮停机原因并上报生命周期结束轨迹。
func (k *Kernel) FinishTurnStop(ctx context.Context, sessionID, engineID string, turn int, reason session.TurnStopReason, errMsg string) session.TurnStop {
	st := session.TurnStop{Reason: reason, Error: errMsg}
	if k != nil && k.store != nil && sessionID != "" {
		// 停机标记持久化失败时记录诊断日志，并仍将结果通过 TurnResult 返回给内存视图。
		if err := k.store.SetTurnStop(context.WithoutCancel(ctx), sessionID, &st); err != nil {
			log.Printf("plume: agent persist turn stop (session=%q) failed: %v", sessionID, err)
		}
	}
	if k != nil {
		k.ObserveTurnEnd(sessionID, engineID, turn, reason, errMsg)
	}
	return st
}

// TurnSpendInput 是 Kernel.RecordSpend 的统一单轨入参，直接复用 session.SpendRecord 核心账本字段，
// 仅附带流式时间戳、可选定价与 HasParts 标记，彻底消除双结构体逐字段拷贝。
type TurnSpendInput struct {
	Record      session.SpendRecord
	StartedAt   int64
	FirstWordAt int64
	FinishedAt  int64
	Pricing     *llm.ModelPricing
	HasParts    bool
}

// ResolveEffectivePricing 解析生效定价（优先显式定价，否则按 chatgpt 零费率或内置目录回退）。
func ResolveEffectivePricing(provider, modelID string, pricing *llm.ModelPricing) *llm.ModelPricing {
	if pricing != nil {
		return pricing
	}
	if strings.TrimSpace(provider) == "chatgpt" {
		return llm.ZeroPricing()
	}
	if entry, ok := catalog.CatalogModelFor("", strings.TrimSpace(modelID)); ok {
		return catalog.CatalogPricing(entry.Model)
	}
	return nil
}

// SpendRecordFromReply 从一次普通/辅助模型回复（标题、提交信息、压缩摘要等）构造单轨 TurnSpendInput。
func SpendRecordFromReply(sessionID, fallbackProvider, fallbackModel string, pricing *llm.ModelPricing, reply llm.Message) TurnSpendInput {
	if reply.Usage == nil {
		return TurnSpendInput{Record: session.SpendRecord{SessionID: sessionID}}
	}
	provider := strings.TrimSpace(reply.Provider)
	if provider == "" {
		provider = strings.TrimSpace(fallbackProvider)
	}
	modelID := strings.TrimSpace(reply.Model)
	if modelID == "" {
		modelID = strings.TrimSpace(fallbackModel)
	}
	ts := reply.FinishedAt
	if ts == 0 {
		ts = reply.Timestamp
	}
	return TurnSpendInput{
		Record: session.SpendRecord{
			SessionID:  sessionID,
			Timestamp:  ts,
			Provider:   provider,
			Model:      modelID,
			Input:      reply.Usage.Input,
			Output:     reply.Usage.Output,
			CacheRead:  reply.Usage.CacheRead,
			CacheWrite: reply.Usage.CacheWrite,
		},
		StartedAt:   reply.StartedAt,
		FirstWordAt: reply.FirstWordAt,
		FinishedAt:  reply.FinishedAt,
		Pricing:     pricing,
	}
}

// RecordSpend 按单轨 TurnSpendInput 补全费率、耗时与基础分摊并落盘到会话 spend 账本；无 token 消耗时安全空操作。
func (k *Kernel) RecordSpend(ctx context.Context, entry TurnSpendInput) error {
	if k == nil || k.store == nil {
		return nil
	}
	rec := entry.Record
	inTok := max(0, rec.Input)
	outTok := max(0, rec.Output)
	crTok := max(0, rec.CacheRead)
	cwTok := max(0, rec.CacheWrite)
	if inTok+outTok+crTok+cwTok == 0 {
		return nil
	}
	rec.Provider = strings.TrimSpace(rec.Provider)
	rec.Model = strings.TrimSpace(rec.Model)
	rec.Input, rec.Output, rec.CacheRead, rec.CacheWrite = inTok, outTok, crTok, cwTok
	rec.AttemptOutput = max(outTok, rec.AttemptOutput)
	if !rec.Priced {
		effPricing := ResolveEffectivePricing(rec.Provider, rec.Model, entry.Pricing)
		rec.Cost, rec.Priced = compaction.ComputeSpendCost(llm.Usage{Input: inTok, Output: outTok, CacheRead: crTok, CacheWrite: cwTok}, effPricing)
	}
	if rec.Timestamp == 0 {
		rec.Timestamp = entry.FinishedAt
	}
	if rec.Timestamp == 0 {
		rec.Timestamp = time.Now().UnixMilli()
	}
	if rec.DurationMS == nil && entry.StartedAt > 0 && entry.FinishedAt >= entry.StartedAt {
		dur := entry.FinishedAt - entry.StartedAt
		rec.DurationMS = &dur
	}
	if entry.StartedAt > 0 && entry.FirstWordAt >= entry.StartedAt {
		if rec.FirstTokenMS == nil {
			ttft := entry.FirstWordAt - entry.StartedAt
			rec.FirstTokenMS = &ttft
		}
		if rec.StreamMS == nil && entry.FinishedAt >= entry.FirstWordAt {
			if streamMS := entry.FinishedAt - entry.FirstWordAt; streamMS >= session.MinStreamMS {
				rec.StreamMS = &streamMS
			}
		}
	}
	promptTotal := inTok + crTok + cwTok
	if rec.Prompt == nil && promptTotal > 0 {
		p := promptTotal
		rec.Prompt = &p
	}
	if !entry.HasParts {
		if promptTotal > 0 {
			fillFallbackPromptParts(&rec.Parts, float64(promptTotal))
		}
		if outTok > 0 {
			rec.Parts.OutputThinking, rec.Parts.OutputReply = floatPtr(0), floatPtr(float64(outTok))
		}
	}
	_, err := k.store.RecordSpend(context.WithoutCancel(ctx), rec)
	return err
}

func fillFallbackPromptParts(parts *session.SpendParts, promptTotal float64) {
	parts.System = floatPtr(0)
	parts.Instructions = floatPtr(0)
	parts.Skills = floatPtr(0)
	parts.ToolDefs = floatPtr(0)
	parts.User = floatPtr(promptTotal)
	parts.Injected = floatPtr(0)
	parts.Assistant = floatPtr(0)
	parts.ToolResults = floatPtr(0)
}

func floatPtr(v float64) *float64 { return &v }
