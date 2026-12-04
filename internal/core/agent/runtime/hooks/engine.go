// engine.go 实现 Claude 兼容钩子总引擎：9 大生命周期主调度、SessionStart 去重、SessionEnd 退出 2s 上限与异步后台托管。
package hooks

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"plume/internal/core/agent/runtime/diagnostics"
)

// BypassReason 常量标识试图用 hook allow 绕过人工审批护栏时被拦截的具体原因。
const (
	BypassReasonElevation        = "elevation_requires_human_approval"
	BypassReasonProtectedDataDir = "protected_data_dir_write_requires_human_approval"
)

// EngineConfig 配置钩子引擎的存储、执行器、超时策略与诊断回调。
type EngineConfig struct {
	Store                *Store
	Executor             CommandExecutor
	Observer             diagnostics.Observer
	OnTrace              TraceCallback
	MaxRecordsPerSession int
	MaxStopContinuations int
	QuitTimeout          time.Duration
	Clock                func() time.Time
}

// Engine 协调 9 大钩子事件的加载、匹配、信任校验、安全护栏、执行、环形记录与诊断轨迹上报。
type Engine struct {
	store       *Store
	executor    CommandExecutor
	observer    diagnostics.Observer
	onTrace     TraceCallback
	records     *RecordBuffer
	maxStop     int
	quitTimeout time.Duration
	nowFn       func() time.Time

	stateMu        sync.Mutex
	sessionStarted map[string]bool
	stopCounts     map[string]int // key = sessionID + "\x00" + turnID

	bgMu     sync.Mutex
	closed   bool
	bgCtx    context.Context
	bgCancel context.CancelFunc
	bgWG     sync.WaitGroup
}

// NewEngine 创建 Claude 兼容钩子引擎实例。
func NewEngine(cfg EngineConfig) *Engine {
	execImpl := cfg.Executor
	if execImpl == nil {
		execImpl = DefaultExecutor()
	}
	maxStop := cfg.MaxStopContinuations
	if maxStop <= 0 {
		maxStop = MaxStopContinuations
	}
	quitTimeout := cfg.QuitTimeout
	if quitTimeout <= 0 {
		quitTimeout = SessionEndQuitTimeout
	}
	nowFn := cfg.Clock
	if nowFn == nil {
		nowFn = time.Now
	}
	bgCtx, bgCancel := context.WithCancel(context.Background())
	return &Engine{
		store:          cfg.Store,
		executor:       execImpl,
		observer:       cfg.Observer,
		onTrace:        cfg.OnTrace,
		records:        NewRecordBuffer(cfg.MaxRecordsPerSession),
		maxStop:        maxStop,
		quitTimeout:    quitTimeout,
		nowFn:          nowFn,
		sessionStarted: map[string]bool{},
		stopCounts:     map[string]int{},
		bgCtx:          bgCtx,
		bgCancel:       bgCancel,
	}
}

// Records 返回底层 500 条内存环形运行记录缓冲。
func (e *Engine) Records() *RecordBuffer { return e.records }

// Store 返回绑定的钩子配置与信任存储（可能为 nil）。
func (e *Engine) Store() *Store { return e.store }

// ResetTurn 重置某会话指定轮次的 Stop 续跑计数（新轮次开始时调用）。
func (e *Engine) ResetTurn(sessionID, turnID string) {
	e.stateMu.Lock()
	delete(e.stopCounts, stopTurnKey(sessionID, turnID))
	e.stateMu.Unlock()
}

// ClearSession 清理会话维度的 SessionStart 去重标记、Stop 续跑计数与内存运行记录。
func (e *Engine) ClearSession(sessionID string) {
	e.stateMu.Lock()
	delete(e.sessionStarted, sessionID)
	prefix := sessionID + "\x00"
	for k := range e.stopCounts {
		if strings.HasPrefix(k, prefix) {
			delete(e.stopCounts, k)
		}
	}
	e.stateMu.Unlock()
	e.records.ClearSession(sessionID)
}

// WaitAsync 等待所有已派发的后台异步钩子执行完毕，或在 ctx 取消时提前返回。
func (e *Engine) WaitAsync(ctx context.Context) error {
	done := make(chan struct{})
	go func() {
		e.bgWG.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Close 取消所有未结束的后台异步钩子并等待回收（受 ctx 截止时间约束），保证零 goroutine 泄漏与零 WaitGroup 竞态。
func (e *Engine) Close(ctx context.Context) error {
	e.bgMu.Lock()
	e.closed = true
	e.bgMu.Unlock()
	e.bgCancel()
	return e.WaitAsync(ctx)
}

// Dispatch 执行指定生命周期事件的全部匹配钩子并返回聚合裁决、上下文注入与安全护栏结论。
func (e *Engine) Dispatch(ctx context.Context, in DispatchInput) (DispatchResult, error) {
	res := DispatchResult{Event: in.Event}
	if !IsValidEvent(in.Event) {
		return res, fmt.Errorf("hooks: unsupported hook event %q", in.Event)
	}
	// 非审批类人机提问/计划/表单卡绝不经由 PermissionRequest 钩子代答或拦截。
	if in.Event == EventPermissionRequest && in.Guard.NonApprovalPrompt {
		return res, nil
	}
	// SessionStart 在单会话生命周期内仅运行一次。
	if in.Event == EventSessionStart && in.SessionID != "" {
		e.stateMu.Lock()
		already := e.sessionStarted[in.SessionID]
		if !already {
			e.sessionStarted[in.SessionID] = true
		}
		e.stateMu.Unlock()
		if already {
			return res, nil
		}
	}

	// 应用退出（SessionEnd reason=quit）强制施加 2s 硬上限，绝不拖慢退出。
	eventCtx := ctx
	var eventCancel context.CancelFunc
	if in.Event == EventSessionEnd && strings.EqualFold(strings.TrimSpace(in.Reason), SessionEndQuit) {
		eventCtx, eventCancel = context.WithTimeout(ctx, e.quitTimeout)
		defer eventCancel()
	}

	candidates, loadErrs := e.collectEventHooks(in.Event, in.WorkspaceDir)
	for _, le := range loadErrs {
		rec := e.records.Append(RunRecord{
			Timestamp: e.nowFn().UnixMilli(),
			SessionID: in.SessionID,
			TurnID:    in.TurnID,
			CallID:    in.CallID,
			Event:     in.Event,
			Scope:     ScopeProject,
			Status:    RunStatusFailed,
			ExitCode:  -1,
			Error:     le,
		})
		res.Records = append(res.Records, rec)
	}
	if len(candidates) == 0 {
		return res, nil
	}

	curStopCount := 0
	if in.Event == EventStop {
		e.stateMu.Lock()
		curStopCount = e.stopCounts[stopTurnKey(in.SessionID, in.TurnID)]
		e.stateMu.Unlock()
		res.ContinuationCount = curStopCount
	}

	stdinBytes, err := EncodeStdinPayload(in, curStopCount)
	if err != nil {
		return res, fmt.Errorf("hooks: encode stdin payload: %w", err)
	}

	target := MatchTarget(in)
	slot := InjectionSlotFor(in.Event)
	var traceLayers []diagnostics.HookPass
	stopRequested := false
	stopReason := ""

	for idx, cand := range candidates {
		if eventCtx.Err() != nil {
			break
		}
		if !cand.Definition.IsEnabled() {
			continue
		}
		matched, merr := Matches(in.Event, cand.Matcher, target)
		if merr != nil {
			res.Records = append(res.Records, e.appendSimpleRecord(cand, in, RunStatusFailed, -1, "", merr.Error(), false))
			traceLayers = append(traceLayers, diagnostics.HookPass{Plugin: hookTracePlugin(cand), Order: idx, Outcome: "failed"})
			continue
		}
		if !matched {
			continue
		}
		// 未信任的项目钩子绝不执行，仅记录一条 untrusted 拦截记录。
		if cand.Scope == ScopeProject && cand.Trust != TrustApproved {
			res.Records = append(res.Records, e.appendSimpleRecord(cand, in, RunStatusUntrusted, -1, "untrusted project hook blocked", "", false))
			traceLayers = append(traceLayers, diagnostics.HookPass{Plugin: hookTracePlugin(cand), Order: idx, Outcome: "next"})
			continue
		}
		// 后台异步模式：不阻塞当前事件返回，在受控协程池里执行并落入运行记录。
		if cand.Definition.IsAsync() {
			if e.launchAsync(cand, in, stdinBytes) {
				res.Records = append(res.Records, e.appendSimpleRecord(cand, in, RunStatusAsync, 0, "dispatched in background", "", true))
			}
			traceLayers = append(traceLayers, diagnostics.HookPass{Plugin: hookTracePlugin(cand), Order: idx, Outcome: "next"})
			continue
		}

		execRes := e.executor.Execute(eventCtx, ExecRequest{
			Hook:      cand.Definition,
			Event:     in.Event,
			SessionID: in.SessionID,
			WorkDir:   in.WorkspaceDir,
			Stdin:     stdinBytes,
			Timeout:   cand.Definition.EffectiveTimeout(),
		})
		pass, blockedNow, wantsStopContinue, stopWhy := e.applyExecResult(&res, cand, in, idx, slot, execRes)
		traceLayers = append(traceLayers, pass)
		if wantsStopContinue {
			stopRequested = true
			if stopWhy != "" {
				stopReason = stopWhy
			}
		}
		if blockedNow && (in.Event == EventPreToolUse || in.Event == EventUserPromptSubmit || in.Event == EventPermissionRequest) {
			break
		}
	}

	// Stop 单轮最多续跑 MaxStopContinuations（3）次防死循环。
	if in.Event == EventStop && stopRequested {
		e.applyStopContinuation(&res, in, stopReason)
	}
	// 绝对安全铁律：无论钩子返回何种 allow 决策，严禁绕过提权与写 <dataDir> 审批！
	if in.Event == EventPreToolUse || in.Event == EventPermissionRequest {
		enforceApprovalGuard(&res, in.Guard)
	}

	e.emitTrace(in, traceLayers, res.Blocked || res.PermissionDecision == DecisionDeny)
	return res, nil
}

func (e *Engine) appendSimpleRecord(cand ResolvedHook, in DispatchInput, status RunStatus, exitCode int, summary, errMsg string, async bool) RunRecord {
	return e.records.Append(RunRecord{
		Timestamp:   e.nowFn().UnixMilli(),
		SessionID:   in.SessionID,
		TurnID:      in.TurnID,
		CallID:      in.CallID,
		Event:       in.Event,
		Scope:       cand.Scope,
		HookName:    hookDisplayName(cand.Definition),
		Matcher:     cand.Matcher,
		Fingerprint: cand.Fingerprint,
		Command:     RedactedCommandDisplay(cand.Definition),
		Status:      status,
		ExitCode:    exitCode,
		Summary:     summary,
		Error:       errMsg,
		Async:       async,
	})
}

func (e *Engine) collectEventHooks(ev Event, workspaceDir string) ([]ResolvedHook, []string) {
	var out []ResolvedHook
	var errs []string
	if e.store == nil {
		return nil, nil
	}
	userSet, err := e.store.LoadUserHooks()
	if err != nil {
		errs = append(errs, err.Error())
	} else {
		for _, g := range userSet.Events[ev] {
			for _, h := range g.Hooks {
				out = append(out, ResolvedHook{
					Scope:       ScopeUser,
					Event:       ev,
					Matcher:     g.Matcher,
					Fingerprint: Fingerprint(ev, g.Matcher, h),
					Trust:       TrustApproved,
					Definition:  h,
				})
			}
		}
	}
	if strings.TrimSpace(workspaceDir) != "" {
		insp := e.store.InspectWorkspace(workspaceDir)
		if insp.LoadError != "" {
			errs = append(errs, insp.LoadError)
		}
		for _, list := range [][]ResolvedHook{insp.Trusted, insp.Pending, insp.Rejected} {
			for _, item := range list {
				if item.Event == ev {
					out = append(out, item)
				}
			}
		}
	}
	return out, errs
}

func (e *Engine) launchAsync(cand ResolvedHook, in DispatchInput, stdinBytes []byte) bool {
	e.bgMu.Lock()
	if e.closed {
		e.bgMu.Unlock()
		return false
	}
	e.bgWG.Add(1)
	e.bgMu.Unlock()
	go func() {
		defer e.bgWG.Done()
		execRes := e.executor.Execute(e.bgCtx, ExecRequest{
			Hook:      cand.Definition,
			Event:     in.Event,
			SessionID: in.SessionID,
			WorkDir:   in.WorkspaceDir,
			Stdin:     stdinBytes,
			Timeout:   cand.Definition.EffectiveTimeout(),
		})
		rec := RunRecord{
			Timestamp:   e.nowFn().UnixMilli(),
			SessionID:   in.SessionID,
			TurnID:      in.TurnID,
			CallID:      in.CallID,
			Event:       in.Event,
			Scope:       cand.Scope,
			HookName:    hookDisplayName(cand.Definition),
			Matcher:     cand.Matcher,
			Fingerprint: cand.Fingerprint,
			Command:     RedactedCommandDisplay(cand.Definition),
			ExitCode:    execRes.ExitCode,
			DurationMs:  execRes.Duration.Milliseconds(),
			Async:       true,
		}
		switch {
		case execRes.TimedOut:
			rec.Status = RunStatusTimeout
			if execRes.Err != nil {
				rec.Error = execRes.Err.Error()
			}
		case execRes.ExitCode != 0 || execRes.Err != nil:
			rec.Status = RunStatusFailed
			if msg := strings.TrimSpace(string(execRes.Stderr)); msg != "" {
				rec.Error = msg
			} else if execRes.Err != nil {
				rec.Error = execRes.Err.Error()
			}
		default:
			rec.Status = RunStatusOK
		}
		e.records.Append(rec)
	}()
	return true
}
