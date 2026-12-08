// Package turnctl 负责单轮对话执行、草稿转正与回复收尾、排队与插话调度以及基于 Runtime.DBWriter 的队列写盘。
// controller.go 定义轮次控制器入口与项目权限/模型配置解析、压缩与消息构造辅助函数。
package turnctl

import (
	"cmp"
	"context"
	"errors"
	"log"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/ui"

	chatcomposer "plume/internal/app/chat/composer"
	chatmodelmenu "plume/internal/app/chat/modelmenu"
	setproviders "plume/internal/app/settings/providers"
	"plume/internal/app/shell/sessionctl"
	"plume/internal/app/shell/turnhost"
	"plume/internal/app/shell/turnhost/sessionops"
	sidebarproj "plume/internal/app/sidebar/projects"
	sidebarsess "plume/internal/app/sidebar/sessions"
	"plume/internal/app/state"
	"plume/internal/core/agent"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/agent/prompt"
	"plume/internal/core/agent/workflow"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/core/workspace/project"
	"plume/internal/plugin/harness"
)

// DefaultApprovalTimeout 是审批卡默认超时自动拒绝时长。
const DefaultApprovalTimeout = 5 * time.Minute

// Controller 封装无窗口依赖的轮次与发送队列核心状态机。
type Controller struct {
	App                              *state.App
	Sessions                         *sessionctl.Controller
	SidebarSess                      *sidebarsess.Host
	ChatComposer                     *chatcomposer.Host
	ChatModelMenu                    *chatmodelmenu.Host
	TurnHost                         *turnhost.Host
	PrepareSessionWorktreeBeforeSend func(sessionID, projectID, fallbackCWD string) (string, error)
	RestoreSessionWorktreeIfNeeded   func(sessionID string) (string, error)
	WakeCollabSession                func(sessionID string)
	ApprovalTimeout                  time.Duration
	EngineRunner                     EngineRunner
	activeEngines                    sync.Map
	pendingEngineResets              sync.Map
}

// New 构造轮次控制器。
func New(app *state.App, sessions *sessionctl.Controller) *Controller {
	return &Controller{
		App:             app,
		Sessions:        sessions,
		ApprovalTimeout: DefaultApprovalTimeout,
	}
}

func (t *Controller) approvalTimeout() time.Duration {
	if t.ApprovalTimeout > 0 {
		return t.ApprovalTimeout
	}
	return DefaultApprovalTimeout
}

// NewMessage 在主线程分配单调递增的消息 ID 并构造初始气泡状态。
func (t *Controller) NewMessage(mine bool, text string, at time.Time) *state.ChatMessage {
	t.App.NextMsgID++
	return &state.ChatMessage{Id: t.App.NextMsgID, Seq: -1, Mine: mine, Text: text, CreatedAt: at, ThinkingPinned: true}
}

// EffectivePermissionFor 按目标工作目录解析项目分层收紧后的实际权限档位，避免后台/分屏会话串读 CurrentID 权限。
func (t *Controller) EffectivePermissionFor(cwd string) (mode agent.PermissionMode, tightened bool, warnings []string) {
	a := t.App
	global := a.Prefs.ResolvedPermissionMode()
	cwd = strings.TrimSpace(cwd)
	if cwd == "" {
		return global, false, nil
	}
	cfg := sidebarproj.EffectiveProjectConfigFor(a, cwd)
	eff, tight := project.EffectivePermission(string(global), cfg.PermissionMode)
	return agent.NormalizePermissionMode(agent.PermissionMode(eff)), tight, cfg.Warnings
}

// ResolveTurnProjectConfigWithTightened 检测目标目录的项目配置是否收紧了权限（仅依赖并发安全的 *state.Runtime 与值快照）。
func ResolveTurnProjectConfigWithTightened(
	rt *state.Runtime,
	sessionID, parentID, cwd, modelName string,
	globalSnap project.GlobalSnapshot,
	basePerm agent.PermissionMode,
) (agent.PermissionMode, bool, agent.PromptConfig, func() llm.RetryPolicy) {
	effPerm := basePerm
	tightened := false
	inst := globalSnap.CustomInstructions
	tone := prompt.NormalizeTone(globalSnap.Tone)
	var retryOverride *project.RetryPolicyConfig

	if cwd = strings.TrimSpace(cwd); cwd != "" {
		cfg := project.LoadProjectConfigWithGlobal(cwd, globalSnap)
		eff, tight := project.EffectivePermission(string(basePerm), cfg.PermissionMode)
		effPerm = agent.NormalizePermissionMode(agent.PermissionMode(eff))
		tightened = tight
		if !tightened && basePerm == agent.PermissionAsk {
			probeSnap := globalSnap
			probeSnap.PermissionMode = project.PermAuto
			if _, autoTight := project.EffectivePermission(project.PermAuto, project.LoadProjectConfigWithGlobal(cwd, probeSnap).PermissionMode); autoTight {
				tightened = true
			}
		}
		if p := cfg.Effective.Personalization; p != nil {
			if p.CustomInstructions != nil {
				inst = *p.CustomInstructions
			}
			if p.Tone != nil {
				tone = prompt.NormalizeTone(*p.Tone)
			}
		}
		retryOverride = cfg.Effective.RetryPolicy
	}

	scratchDir := ""
	if rt != nil && rt.ScratchMgr != nil && sessionID != "" {
		if dir, err := rt.ScratchMgr.SessionDir(sessionID); err == nil {
			scratchDir = dir
		}
	}
	promptCfg := agent.PromptConfig{
		Tone:               tone,
		CustomInstructions: inst,
		ScratchDir:         scratchDir,
		ModelName:          modelName,
		ParentID:           parentID,
	}
	retrySource := rt.RetryPolicy
	if retryOverride != nil {
		baseFn := rt.RetryPolicy
		ov := retryOverride
		retrySource = func() llm.RetryPolicy {
			return state.ApplyProjectRetryPolicy(baseFn(), ov)
		}
	}
	return effPerm, tightened, promptCfg, retrySource
}

// ResolveTurnProjectConfig 根据会话工作区加载完整项目级覆写，返回收紧后的权限模式、Prompt 个性化配置与动态重试策略源。
func (t *Controller) ResolveTurnProjectConfig(
	sessionID, parentID, cwd, modelName string,
	globalSnap project.GlobalSnapshot,
	globalPerm agent.PermissionMode,
) (agent.PermissionMode, agent.PromptConfig, func() llm.RetryPolicy) {
	effPerm, _, promptCfg, retrySrc := ResolveTurnProjectConfigWithTightened(t.App.RT, sessionID, parentID, cwd, modelName, globalSnap, globalPerm)
	return effPerm, promptCfg, retrySrc
}

// ResolveAutoTitleTarget 按独立 TitleModel 偏好解析标题生成目标模型；
// 若用户显式配置了独立标题模型但该模型当前不可用，记录警告日志并跳过生成，绝不静默回退到昂贵主模型。
func (t *Controller) ResolveAutoTitleTarget(sessionID, text string, mainModel state.ComposerModel) (agent.Model, string, string, *llm.ModelPricing, bool) {
	a := t.App
	trimmed := strings.TrimSpace(text)
	if !a.Prefs.AutoTitleEnabled() || !workflow.ShouldGenerateTitle(trimmed) {
		return nil, "", "", nil, false
	}
	if strings.HasPrefix(trimmed, delivery.DeliveredHeader) || strings.HasPrefix(trimmed, "<env>") || strings.HasPrefix(trimmed, "<system-update>") {
		return nil, "", "", nil, false
	}
	if sessionID != "" {
		if s, ok := a.FindSession(sessionID); ok && (s.Kind == "subagent" || s.Kind == "sidechat") {
			return nil, "", "", nil, false
		}
	}
	target := mainModel
	if prefID := strings.TrimSpace(a.Prefs.TitleModel); prefID != "" {
		idx := a.ModelIndexByID(prefID)
		if idx < 0 {
			log.Printf("plume: configured titleModel %q is unavailable; skipping auto-title without fallback", prefID)
			return nil, "", "", nil, false
		}
		target = a.Models[idx]
	}
	if target.Route == llm.ProviderRoutePluginEngine {
		return nil, "", "", nil, false
	}
	return setproviders.CreateTurnModel(a, target), target.ProviderID, target.ModelID, sidebarsess.ResolveComposerModelPricing(a, t.SidebarSess, target), true
}

// ExecuteBuiltinCompact 对当前会话执行 /compact 压缩并清空输入框。
func (t *Controller) ExecuteBuiltinCompact(note string, setText func(string)) {
	t.ExecuteCompactForSession(t.App.CurrentID, note, func() { chatcomposer.ClearComposerDraft(t.App, t.ChatComposer, setText) }, nil)
}

// ExecuteCompactForSession 对指定会话执行上下文压缩。
func (t *Controller) ExecuteCompactForSession(sessionID, note string, clearDraft func(), pushToast func(ui.Toast)) {
	a := t.App
	turnhost.ExecuteCompactForSessionWithEngine(a, t.TurnHost, sessionID, note, func(mdl state.ComposerModel) agent.Model {
		return setproviders.CreateTurnModel(a, mdl)
	}, t.buildEngineCompactFunc, clearDraft, pushToast)
}

// TruncateAndRunTurn 从指定消息序号截断历史并原位启动新一轮对话。
func (t *Controller) TruncateAndRunTurn(view *state.SessionView, fromSeq int, text string, images []llm.Content, model state.ComposerModel, fileRefs ...llm.FileAttachment) {
	ctx := context.Background()
	if t.App != nil && t.App.RT != nil && t.App.RT.LifeCtx != nil {
		ctx = t.App.RT.LifeCtx
	}
	sessionops.TruncateAndRunTurnWithHook(t.App, view, fromSeq, text, images, model, t.StartTurn, func(sid string) {
		t.HandleEngineSessionTruncated(ctx, sid)
	}, fileRefs...)
}

// ContinueCurrent 接着当前会话中断或失败的回复继续生成，不新增用户气泡。
func (t *Controller) ContinueCurrent() {
	t.ContinueSession(t.App.CurrentID)
}

// ContinueSession 接着指定会话中断或失败的回复继续生成。
func (t *Controller) ContinueSession(sessionID string) {
	sessionops.ContinueSession(t.App, t.ChatModelMenu, sessionID, t.StartTurn)
}

// CarryOnSession 以界面合成续跑指令接着指定会话继续执行，不画成用户气泡。
func (t *Controller) CarryOnSession(sessionID, prompt string) {
	sessionops.CarryOnSession(t.App, t.ChatModelMenu, sessionID, prompt, t.StartTurn)
}

// RetryLastTurn 从当前会话最近一条用户消息重新发出。
func (t *Controller) RetryLastTurn() {
	t.RetryLastTurnFor(t.App.CurrentID)
}

// RetryLastTurnFor 从指定会话最近一条用户消息重新发出。
func (t *Controller) RetryLastTurnFor(sessionID string) {
	sessionops.RetryLastTurnFor(t.App, t.ChatModelMenu, sessionID, t.TruncateAndRunTurn)
}

func watchEngineCancel(ctx context.Context, runner EngineRunner, pluginID, turnID, sessionID string) func() {
	done := make(chan struct{})
	var sent atomic.Bool
	send := func() {
		if sent.CompareAndSwap(false, true) {
			// 取消通知属于尽力中止信号；传输错误不覆盖主流程返回。
			_ = runner.CancelEngineTurn(pluginID, turnID, sessionID, "cancelled")
		}
	}
	go func() {
		select {
		case <-ctx.Done():
			send()
		case <-done:
		}
	}()
	return func() {
		close(done)
		if ctx.Err() != nil {
			send()
		}
	}
}

func (t *Controller) createTurnModelIfNeeded(model state.ComposerModel) agent.Model {
	if model.Route == llm.ProviderRoutePluginEngine {
		return nil
	}
	return setproviders.CreateTurnModel(t.App, model)
}

func generateAutoTitle(ctx context.Context, fallbackStore *session.Store, k *agent.Kernel, model agent.Model, sid, firstText, providerID, modelID string, pricing *llm.ModelPricing) (session.Summary, bool, error) {
	store := fallbackStore
	var recordSpend workflow.TitleSpendRecorder
	if k != nil {
		if k.Store() != nil {
			store = k.Store()
		}
		recordSpend = func(rctx context.Context, rsid, rprov, rmdl string, rpr *llm.ModelPricing, reply llm.Message) {
			_ = k.RecordSpend(rctx, agent.SpendRecordFromReply(rsid, rprov, rmdl, rpr, reply))
		}
	}
	return workflow.GenerateTitleWithMeta(ctx, store, model, sid, firstText, providerID, modelID, pricing, recordSpend)
}

func (t *Controller) executeTurn(
	ctx context.Context,
	store *session.Store,
	turnAgent *agent.Kernel,
	turnModel agent.Model,
	model state.ComposerModel,
	req agent.TurnRequest,
	cb agent.TurnCallbacks,
) (agent.TurnResult, error) {
	if model.Route == llm.ProviderRoutePluginEngine {
		return t.runPluginEngineTurn(ctx, store, turnAgent, req, model, cb)
	}
	return harness.NewDefaultHarness(turnAgent).RunTurn(ctx, turnModel, req, cb)
}

func appendEngineUserMessage(ctx context.Context, store *session.Store, req agent.TurnRequest) (int, error) {
	content := append([]llm.Content(nil), req.Attachments...)
	if req.Text != "" || len(content) == 0 {
		content = append(content, llm.Content{Type: "text", Text: req.Text})
	}
	user := llm.Message{
		Role:        llm.RoleUser,
		Content:     content,
		DisplayText: req.DisplayText,
		Synthetic:   req.Delivery != nil,
		Timestamp:   time.Now().UnixMilli(),
		Attachments: append([]llm.FileAttachment(nil), req.FileRefs...),
	}
	return store.AppendRecord(ctx, req.SessionID, session.Record{Message: user, Delivery: req.Delivery})
}

func buildEngineToolContext(ctx context.Context, turnID string, store *session.Store, turnAgent *agent.Kernel, app *state.App, req agent.TurnRequest, effReadOnly bool) *agent.ToolContext {
	isTopLevel := !req.Prompt.IsSubsession && !req.Prompt.IsSidechat
	req.TurnID = turnID
	if turnAgent != nil {
		tc := turnAgent.NewExternalToolContext(ctx, req, effReadOnly, isTopLevel)
		tc.CallID = turnID
		if tc.Store == nil {
			tc.Store = store
		}
		if tc.Scratch == nil && app != nil && app.RT != nil {
			tc.Scratch = app.RT.ScratchMgr
		}
		return tc
	}
	tc := &agent.ToolContext{
		SessionID: req.SessionID, TurnID: turnID, CallID: turnID, IsTopLevel: isTopLevel,
		Scope: req.Scope, Permission: agent.NormalizePermissionMode(req.Permission), EffectiveReadOnly: effReadOnly,
		Store: store, HumanRequester: req.HumanRequester, LaunchPlanSession: req.LaunchPlanSession, OnPlanApproved: req.OnPlanApproved,
	}
	if app != nil && app.RT != nil {
		tc.Scratch = app.RT.ScratchMgr
	}
	tc.SetApprover(req.Approver)
	return tc
}

func resolveEngineStopOutcome(ctx context.Context, res EngineTurnResult, runErr error) (string, session.TurnStopReason, string, error) {
	switch {
	case ctx.Err() != nil && (runErr == nil || errors.Is(runErr, context.Canceled) || errors.Is(runErr, context.DeadlineExceeded)):
		return llm.StopAborted, session.StopReasonAborted, "", nil
	case runErr != nil:
		return llm.StopError, session.StopReasonError, runErr.Error(), runErr
	case res.StopReason == "aborted":
		return llm.StopAborted, session.StopReasonAborted, "", nil
	case res.StopReason == "error":
		msg := cmp.Or(strings.TrimSpace(res.ErrorMessage), "plugin engine turn failed")
		return llm.StopError, session.StopReasonError, msg, errors.New(msg)
	case res.StopReason == "max_turns":
		return llm.StopLength, session.StopReasonMaxTurns, strings.TrimSpace(res.ErrorMessage), nil
	case res.StopReason == "stalled":
		return llm.StopDone, session.StopReasonStalled, strings.TrimSpace(res.ErrorMessage), nil
	default:
		return llm.StopDone, session.StopReasonDone, "", nil
	}
}

func buildEngineUsage(res EngineTurnResult) *llm.Usage {
	inTok, outTok := max(0, res.InputTokens), max(0, res.OutputTokens)
	cacheR, cacheW := max(0, res.CacheReadTokens), max(0, res.CacheWriteTokens)
	total := inTok + outTok + cacheR + cacheW
	if total == 0 {
		return nil
	}
	return &llm.Usage{Input: inTok, Output: outTok, CacheRead: cacheR, CacheWrite: cacheW, Total: total}
}

func persistEngineTurnStop(ctx context.Context, store *session.Store, sessionID string, reason session.TurnStopReason, errMsg string) session.TurnStop {
	st := session.TurnStop{Reason: reason, Error: errMsg}
	if store != nil && sessionID != "" {
		// 停机标记落盘失败仍通过 TurnResult 返回给内存视图。
		_ = store.SetTurnStop(context.WithoutCancel(ctx), sessionID, &st)
	}
	return st
}

func callIf[T any](fn func(T), v T) {
	if fn != nil {
		fn(v)
	}
}

func callIfText(fn func(string), s string) {
	if fn != nil && s != "" {
		fn(s)
	}
}

func callIf2[A, B any](fn func(A, B), a A, b B) {
	if fn != nil {
		fn(a, b)
	}
}
