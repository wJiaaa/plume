// observe_spend.go 管理工具上下文运行时注入、通用脱敏轨迹上报以及零 preparedStepContext 耦合的纯数值费用账本写入。
package agent

import (
	"context"
	"fmt"
	"strings"
	"time"

	"plume/internal/core/agent/compaction"
	"plume/internal/core/agent/runtime/bgjobs"
	"plume/internal/core/agent/runtime/diagnostics"
	"plume/internal/core/agent/runtime/wakeups"
	"plume/internal/core/llm"
	"plume/internal/core/llm/catalog"
	"plume/internal/core/session"
	"plume/internal/infra/redact"
)

type runtimeHandles struct {
	bgJobs      *bgjobs.Manager
	wakeups     *wakeups.Manager
	diagnostics *diagnostics.Store
	observer    diagnostics.Observer
	lifecycle   TurnLifecycle
}

// LookupToolFor 按工具上下文所属会话、过滤规则与顶层资格查找可执行工具。
func (k *Kernel) LookupToolFor(tc *ToolContext, name string) (Tool, bool) {
	if k == nil || k.registry == nil {
		return nil, false
	}
	if tc == nil {
		return k.registry.Lookup(name)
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
	k.alwaysMu.Lock()
	alwaysStore := k.alwaysStore
	k.alwaysMu.Unlock()
	tc := &ToolContext{
		SessionID:         req.SessionID,
		Scope:             req.Scope,
		Permission:        *perm,
		EffectiveReadOnly: effReadOnly,
		Store:             k.store,
		Artifacts:         k.ArtifactStore(),
		Resources:         k.ResourceRouter(),
		FileChanges:       k.FileChangesManager(),
		HumanRequester:    req.HumanRequester,
		LaunchPlanSession: req.LaunchPlanSession,
		approver:          req.Approver,
		alwaysStore:       alwaysStore,
		alwaysMu:          &k.alwaysMu,
		alwaysAllow:       k.sessionAlwaysMap(req.SessionID),
		toolFilter:        k.EffectiveToolFilter(req.ToolFilter),
		registry:          k.registry,
	}
	k.populateRuntimeToolContext(tc, req, isTopLevel)
	tc.OnPlanApproved = func(enableAuto bool) {
		tc.EffectiveReadOnly = false
		req.Prompt.ReadOnly = false
		if enableAuto && !req.PermissionTightened && tc.Permission == PermissionAsk {
			tc.Permission = PermissionAuto
			*perm = PermissionAuto
		}
		if k.store != nil && req.SessionID != "" {
			_ = k.store.UpdateContext(context.WithoutCancel(ctx), req.SessionID, func(cur *session.ContextRecord) {
				cur.PlanMode = false
			})
		}
		if req.OnPlanApproved != nil {
			req.OnPlanApproved(enableAuto)
		}
	}
	return tc
}

// NewExternalToolContext 为外部执行引擎构造与默认循环等价的工具执行上下文（含注册表、永久授权、产物库与计划审批联动）。
func (k *Kernel) NewExternalToolContext(ctx context.Context, req TurnRequest, effReadOnly, isTopLevel bool) *ToolContext {
	if k == nil {
		return nil
	}
	perm := NormalizePermissionMode(req.Permission)
	return k.NewTurnToolContext(ctx, &req, &perm, effReadOnly, isTopLevel)
}

func (k *Kernel) populateRuntimeToolContext(tc *ToolContext, req *TurnRequest, isTopLevel bool) {
	k.alwaysMu.Lock()
	tc.Scratch = k.scratchMgr
	tc.BgJobs = k.rt.bgJobs
	tc.Wakeups = k.rt.wakeups
	tc.Diagnostics = k.rt.diagnostics
	tc.observer = k.rt.observer
	if tc.observer == nil && k.rt.diagnostics != nil {
		tc.observer = k.rt.diagnostics
	}
	k.alwaysMu.Unlock()

	tc.TurnID = req.TurnID
	tc.IsTopLevel = isTopLevel
	if k.registry != nil {
		reg := k.registry
		tc.HasTool = func(name string) bool {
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

// RecordBackgroundDelivery 将后台命令完工、monitor 批次或定时唤醒送达事件脱敏记入诊断轨迹。
func (k *Kernel) RecordBackgroundDelivery(sessionID, jobID, summary, detail string) {
	diagnostics.RecordNotice(k.Observer(), sessionID, jobID, summary, detail)
}

// ObserveToolStart 记录工具开始执行事件。
func (k *Kernel) ObserveToolStart(tc *ToolContext, call llm.Content, start time.Time) {
	if tc == nil {
		return
	}
	diagnostics.RecordToolCall(k.Observer(), tc.SessionID, call.Name, call.ID, string(call.Input), start.UnixMilli())
}

// ObserveToolDone 记录工具完成结果事件。
func (k *Kernel) ObserveToolDone(tc *ToolContext, call, res llm.Content, start time.Time) {
	if tc == nil {
		return
	}
	diagnostics.RecordToolResult(
		k.Observer(),
		tc.SessionID,
		call.Name,
		call.ID,
		res.Status,
		res.IsError,
		res.Summary,
		string(call.Input),
		res.Result,
		start.UnixMilli(),
		res.DurationMs,
	)
}

func observeApproval(tc *ToolContext, req ApprovalRequest, granted bool, err error) {
	if tc == nil {
		return
	}
	diagnostics.RecordApproval(tc.observer, tc.SessionID, req.ToolName, req.CallID, req.Summary, granted, err)
}

// ObserveTurnEnd 记录本轮停机终态到脱敏诊断轨迹。
func (k *Kernel) ObserveTurnEnd(sessionID string, reason session.TurnStopReason, errMsg string) {
	obs := k.Observer()
	if obs == nil || strings.TrimSpace(sessionID) == "" {
		return
	}
	status := diagnostics.StatusDone
	switch reason {
	case session.StopReasonError, session.StopReasonStalled, session.StopReasonMaxTurns:
		status = diagnostics.StatusError
	case session.StopReasonAborted:
		status = diagnostics.StatusInterrupted
	}
	obs.RecordObservation(diagnostics.Observation{
		SessionID: sessionID, At: time.Now().UnixMilli(), Source: diagnostics.SourceLifecycle,
		Status: status, Summary: redact.Text("turn end: " + string(reason)),
		Detail: redact.Text(diagnostics.ClipText(errMsg, diagnostics.MaxSnippetRunes)),
	})
}

// FinishTurnStop 持久化本轮停机原因并上报生命周期结束轨迹。
func (k *Kernel) FinishTurnStop(ctx context.Context, sessionID string, reason session.TurnStopReason, errMsg string) session.TurnStop {
	st := session.TurnStop{Reason: reason, Error: errMsg}
	if k != nil && k.store != nil && sessionID != "" {
		// 停机标记持久化失败时仍将结果通过 TurnResult 返回给内存视图。
		_ = k.store.SetTurnStop(context.WithoutCancel(ctx), sessionID, &st)
	}
	if k != nil {
		k.ObserveTurnEnd(sessionID, reason, errMsg)
	}
	return st
}

// SpendRecord 是 Kernel.RecordSpend 的纯数值入参，彻底解耦于内置推理循环的私有提示词上下文。
type SpendRecord struct {
	SessionID     string
	Timestamp     int64
	StartedAt     int64
	FirstWordAt   int64
	FinishedAt    int64
	Provider      string
	Model         string
	Pricing       *llm.ModelPricing
	Input         int
	Output        int
	CacheRead     int
	CacheWrite    int
	AttemptOutput int
	Cost          float64
	Priced        bool
	ThinkingMS    int64
	Tools         int
	ToolErrors    int
	ToolMS        int64
	Prompt        *int
	Parts         session.SpendParts
	HasParts      bool
	Turns         *int
	MissTokens    *int
	MissCost      *float64
	MissCause     *session.CacheMissCause
}

// ComputeSpendCost 按模型基础/阶梯定价计算单次调用费用。
func ComputeSpendCost(u llm.Usage, pricing *llm.ModelPricing) (float64, bool) {
	return compaction.ComputeSpendCost(u, pricing)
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

// SpendRecordFromReply 从一次普通/辅助模型回复（标题、提交信息、压缩摘要等）构造纯数值 SpendRecord。
func SpendRecordFromReply(sessionID, fallbackProvider, fallbackModel string, pricing *llm.ModelPricing, reply llm.Message) SpendRecord {
	if reply.Usage == nil {
		return SpendRecord{SessionID: sessionID}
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
	return SpendRecord{
		SessionID:   sessionID,
		Timestamp:   ts,
		StartedAt:   reply.StartedAt,
		FirstWordAt: reply.FirstWordAt,
		FinishedAt:  reply.FinishedAt,
		Provider:    provider,
		Model:       modelID,
		Pricing:     pricing,
		Input:       reply.Usage.Input,
		Output:      reply.Usage.Output,
		CacheRead:   reply.Usage.CacheRead,
		CacheWrite:  reply.Usage.CacheWrite,
	}
}

// RecordSpend 按纯数值入参补全费率、耗时与基础分摊并落盘到会话 spend 账本；无 token 消耗时安全空操作。
func (k *Kernel) RecordSpend(ctx context.Context, entry SpendRecord) error {
	if k == nil || k.store == nil {
		return nil
	}
	inTok := max(0, entry.Input)
	outTok := max(0, entry.Output)
	crTok := max(0, entry.CacheRead)
	cwTok := max(0, entry.CacheWrite)
	if inTok+outTok+crTok+cwTok == 0 {
		return nil
	}
	provider := strings.TrimSpace(entry.Provider)
	modelID := strings.TrimSpace(entry.Model)
	cost, priced := entry.Cost, entry.Priced
	if !priced {
		effPricing := ResolveEffectivePricing(provider, modelID, entry.Pricing)
		cost, priced = ComputeSpendCost(llm.Usage{Input: inTok, Output: outTok, CacheRead: crTok, CacheWrite: cwTok}, effPricing)
	}
	ts := entry.Timestamp
	if ts == 0 {
		ts = entry.FinishedAt
	}
	if ts == 0 {
		ts = time.Now().UnixMilli()
	}
	rec := session.SpendRecord{
		SessionID: entry.SessionID, Timestamp: ts, Provider: provider, Model: modelID,
		Input: inTok, Output: outTok, CacheRead: crTok, CacheWrite: cwTok,
		Cost: cost, Priced: priced, AttemptOutput: max(outTok, entry.AttemptOutput),
		Prompt: entry.Prompt, Parts: entry.Parts, Turns: entry.Turns,
		MissTokens: entry.MissTokens, MissCost: entry.MissCost, MissCause: entry.MissCause,
	}
	if entry.StartedAt > 0 && entry.FinishedAt >= entry.StartedAt {
		dur := entry.FinishedAt - entry.StartedAt
		rec.DurationMS = &dur
	}
	if entry.StartedAt > 0 && entry.FirstWordAt >= entry.StartedAt {
		ttft := entry.FirstWordAt - entry.StartedAt
		rec.FirstTokenMS = &ttft
		if entry.FinishedAt >= entry.FirstWordAt {
			if streamMS := entry.FinishedAt - entry.FirstWordAt; streamMS >= session.MinStreamMS {
				rec.StreamMS = &streamMS
			}
		}
	}
	if entry.ThinkingMS > 0 {
		tms := entry.ThinkingMS
		rec.ThinkingMS = &tms
	}
	if entry.Tools > 0 {
		tc, te, tm := entry.Tools, entry.ToolErrors, entry.ToolMS
		rec.Tools, rec.ToolErrors, rec.ToolMS = &tc, &te, &tm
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
