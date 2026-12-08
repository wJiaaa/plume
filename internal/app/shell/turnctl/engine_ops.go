// engine_ops.go 承接外部插件执行引擎的扩展生命周期操作：
// 截断重发时的远端会话重置标记与存储清理、原生 /compact 压缩分流、以及隔离单轮自动会话标题生成与清洗落盘。
package turnctl

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	sidebarsess "plume/internal/app/sidebar/sessions"
	"plume/internal/app/state"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/agent/workflow"
	"plume/internal/core/llm"
	"plume/internal/core/session"
)

const (
	engineAutoTitleTimeout   = 20 * time.Second
	maxEngineTitleInputRunes = 4000
	maxEngineTitleRunes      = 30
)

// EngineSessionResetter 是 EngineRunner 的可选扩展能力，用于在截断重发时同步清理插件持久化会话绑定。
type EngineSessionResetter interface {
	ClearPluginSessionStore(ctx context.Context, sessionID string) error
}

// EngineActionRunner 是 EngineRunner 的可选扩展能力，用于向外部引擎透传带 action（如 "compact"、"title"）与 resetSession 标志的回合请求。
type EngineActionRunner interface {
	RunEngineActionTurn(ctx context.Context, pluginID string, req EngineTurnRequest, action string, resetSession bool, onEvent func(EngineTurnEvent)) (EngineTurnResult, error)
}

func runEngineActionTurn(ctx context.Context, runner EngineRunner, pluginID string, req EngineTurnRequest, action string, resetSession bool, onEvent func(EngineTurnEvent)) (EngineTurnResult, error) {
	if runner == nil {
		return EngineTurnResult{}, errors.New("plugin engine runner unavailable")
	}
	if ar, ok := runner.(EngineActionRunner); ok && ar != nil {
		return ar.RunEngineActionTurn(ctx, pluginID, req, action, resetSession, onEvent)
	}
	req.Action = cmp.Or(req.Action, action)
	req.ResetSession = req.ResetSession || resetSession
	return runner.RunEngineTurn(ctx, pluginID, req, onEvent)
}

// MarkEngineSessionReset 标记指定会话下一次外部引擎回合须重置远端会话，并立刻清理插件持久化的会话绑定记录。
func (t *Controller) MarkEngineSessionReset(ctx context.Context, sessionID string) {
	sid := strings.TrimSpace(sessionID)
	if t == nil || sid == "" {
		return
	}
	t.pendingEngineResets.Store(sid, true)
	if resetter, ok := t.EngineRunner.(EngineSessionResetter); ok && resetter != nil {
		if ctx == nil {
			ctx = context.Background()
		}
		if err := resetter.ClearPluginSessionStore(ctx, sid); err != nil {
			log.Printf("plume: clear plugin session store for %q failed: %v", sid, err)
		}
	}
}

// TakeEngineSessionReset 原子消费指定会话的一次性外部引擎重置标记。
func (t *Controller) TakeEngineSessionReset(sessionID string) bool {
	sid := strings.TrimSpace(sessionID)
	if t == nil || sid == "" {
		return false
	}
	v, ok := t.pendingEngineResets.LoadAndDelete(sid)
	flag, _ := v.(bool)
	return ok && flag
}

func (t *Controller) buildEngineCompactFunc(sid string, mdl state.ComposerModel) func(ctx context.Context, note string) (session.CompactionRun, *session.ContextEstimate, error) {
	if mdl.Route != llm.ProviderRoutePluginEngine {
		return nil
	}
	cwd := ""
	if t != nil && t.App != nil {
		cwd = t.App.SessionCWD(sid)
	}
	return func(ctx context.Context, note string) (session.CompactionRun, *session.ContextEstimate, error) {
		return t.executeEngineCompact(ctx, sid, cwd, mdl, note)
	}
}

// ExecuteEngineCompact 通过外部执行引擎发起原生 /compact 压缩，并返回可直接写盘与渲染的压缩运行记录与上下文估算。
func (t *Controller) ExecuteEngineCompact(ctx context.Context, sessionID string, model state.ComposerModel, note string) (session.CompactionRun, *session.ContextEstimate, error) {
	return t.executeEngineCompact(ctx, sessionID, "", model, note)
}

func (t *Controller) executeEngineCompact(ctx context.Context, sessionID, cwd string, model state.ComposerModel, note string) (session.CompactionRun, *session.ContextEstimate, error) {
	if t == nil || t.EngineRunner == nil {
		return session.CompactionRun{}, nil, errors.New("plugin engine runner unavailable")
	}
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		return session.CompactionRun{}, nil, errors.New("session id is empty")
	}
	pluginID, engineID, ok := t.EngineRunner.ResolveEngine(model.ProviderID, model.ManagedBy)
	if !ok {
		return session.CompactionRun{}, nil, fmt.Errorf("plugin engine provider %q not found", model.ProviderID)
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if strings.TrimSpace(cwd) == "" && t.App != nil && t.App.RT != nil && t.App.RT.Store != nil {
		if sum, err := t.App.RT.Store.Get(ctx, sid); err == nil {
			cwd = sum.CWD
		}
	}
	trimmedNote := strings.TrimSpace(note)
	promptText := "/compact"
	if trimmedNote != "" {
		promptText = "/compact " + trimmedNote
	}
	turnID := fmt.Sprintf("eng-cmp-%s-%d-%d", sid, time.Now().UnixNano(), engineTurnSeq.Add(1))
	req := EngineTurnRequest{TurnID: turnID, SessionID: sid, EngineID: engineID, ModelID: model.ModelID, Text: promptText, CWD: cwd, Continue: true}
	sem := make(chan struct{}, 1)
	var usedTokens, windowTokens int
	var compactErr string
	stopCancelWatch := watchEngineCancel(ctx, t.EngineRunner, pluginID, turnID, sid)
	res, runErr := runEngineActionTurn(ctx, t.EngineRunner, pluginID, req, "compact", false, func(ev EngineTurnEvent) {
		sem <- struct{}{}
		defer func() { <-sem }()
		if ev.Kind == "compaction" && ev.IsError {
			compactErr = cmp.Or(strings.TrimSpace(ev.Text), "plugin engine compaction failed")
		} else if ev.Kind == "compaction" || ev.Kind == "context_estimate" {
			if ev.UsedTokens > 0 {
				usedTokens = ev.UsedTokens
			}
			if ev.WindowTokens > 0 {
				windowTokens = ev.WindowTokens
			}
		}
	})
	stopCancelWatch()

	switch {
	case runErr != nil:
		return session.CompactionRun{}, nil, runErr
	case ctx.Err() != nil:
		return session.CompactionRun{}, nil, ctx.Err()
	case res.StopReason == "aborted":
		return session.CompactionRun{}, nil, context.Canceled
	case res.StopReason == "error":
		return session.CompactionRun{}, nil, errors.New(cmp.Or(strings.TrimSpace(res.ErrorMessage), "plugin engine compaction failed"))
	case compactErr != "":
		return session.CompactionRun{}, nil, errors.New(compactErr)
	}
	if usedTokens == 0 && res.InputTokens > 0 {
		usedTokens = res.InputTokens
	}
	nowMs := time.Now().UnixMilli()
	run := session.CompactionRun{
		ID: fmt.Sprintf("cmp-engine-%d", time.Now().UnixNano()), At: nowMs, AfterSeq: -1,
		Manual: true, Note: trimmedNote, Status: "done", Via: "engine",
	}
	return run, &session.ContextEstimate{Messages: usedTokens, WindowTokens: windowTokens, At: nowMs, Compacted: true}, nil
}

// shouldStartEngineAutoTitle 在 UI 主线程判断首轮是否应交由外部执行引擎后台生成会话标题。
// 仅当 EngineRunner 实现 EngineActionRunner 时自动触发，避免向未适配 action 扩展接口的引擎误发普通对话回合。
func (t *Controller) shouldStartEngineAutoTitle(sessionID, text string, mainModel state.ComposerModel) bool {
	if t == nil || t.App == nil || t.EngineRunner == nil || mainModel.Route != llm.ProviderRoutePluginEngine {
		return false
	}
	if _, ok := t.EngineRunner.(EngineActionRunner); !ok {
		return false
	}
	a, trimmed := t.App, strings.TrimSpace(text)
	if strings.TrimSpace(a.Prefs.TitleModel) != "" || !a.Prefs.AutoTitleEnabled() || !workflow.ShouldGenerateTitle(trimmed) {
		return false
	}
	if strings.HasPrefix(trimmed, delivery.DeliveredHeader) || strings.HasPrefix(trimmed, "<env>") || strings.HasPrefix(trimmed, "<system-update>") {
		return false
	}
	if sessionID != "" {
		if s, ok := a.FindSession(sessionID); ok && (s.Kind == "subagent" || s.Kind == "sidechat") {
			return false
		}
	}
	return true
}

// StartEngineAutoTitleAsync 在 20s 超时上下文中异步调用外部执行引擎（action="title", ReadOnly=true）生成首轮会话标题，
// 清洗后经 store.SetAutoTitle 落盘（绝不覆盖手工改名）并刷新侧边栏摘要。
func (t *Controller) StartEngineAutoTitleAsync(view *state.SessionView, sid, firstText string, model state.ComposerModel, updateAndNotify func(func())) {
	if t == nil || t.App == nil || t.App.RT == nil || t.EngineRunner == nil {
		return
	}
	sid, trimmedText := strings.TrimSpace(sid), strings.TrimSpace(firstText)
	if sid == "" || trimmedText == "" {
		return
	}
	if runes := []rune(trimmedText); len(runes) > maxEngineTitleInputRunes {
		trimmedText = string(runes[:maxEngineTitleInputRunes])
	}
	a, rt, runner := t.App, t.App.RT, t.EngineRunner
	store, parentCtx := rt.Store, rt.LifeCtx
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	notify := updateAndNotify
	if notify == nil {
		notify = rt.DispatchFn()
	}
	titleCtx, titleCancel := context.WithTimeout(parentCtx, engineAutoTitleTimeout)
	if notify != nil {
		notify(func() {
			if view == nil || view.Disposed || (view.Id != "" && a.Views[view.Id] != view) {
				titleCancel()
				return
			}
			view.TitleCancel = titleCancel
		})
	}
	doneTurn := rt.TrackTurn()
	go func() {
		defer func() {
			if notify != nil {
				notify(func() {
					if view != nil && view.TitleCancel != nil {
						view.TitleCancel = nil
					}
				})
			}
			titleCancel()
			doneTurn()
		}()
		if titleCtx.Err() != nil {
			return
		}
		pluginID, engineID, ok := runner.ResolveEngine(model.ProviderID, model.ManagedBy)
		if !ok {
			return
		}
		turnID := fmt.Sprintf("eng-title-%s-%d-%d", sid, time.Now().UnixNano(), engineTurnSeq.Add(1))
		req := EngineTurnRequest{TurnID: turnID, SessionID: sid, EngineID: engineID, ModelID: model.ModelID, Text: trimmedText, ReadOnly: true}
		sem := make(chan struct{}, 1)
		var eventTitle string
		var textBuf strings.Builder
		stopCancelWatch := watchEngineCancel(titleCtx, runner, pluginID, turnID, sid)
		res, runErr := runEngineActionTurn(titleCtx, runner, pluginID, req, "title", false, func(ev EngineTurnEvent) {
			sem <- struct{}{}
			defer func() { <-sem }()
			if ev.Kind == "session_title" {
				eventTitle = cmp.Or(strings.TrimSpace(ev.Text), eventTitle)
			} else if ev.Kind == "text" && ev.Text != "" {
				textBuf.WriteString(ev.Text)
			}
		})
		stopCancelWatch()
		if runErr != nil {
			if titleCtx.Err() == nil {
				log.Printf("plume: engine auto-title failed for session %q: %v", sid, runErr)
			}
			return
		}
		if titleCtx.Err() != nil || res.StopReason == "error" || res.StopReason == "aborted" {
			return
		}
		if _, _, err := t.ApplyEngineSessionTitle(titleCtx, store, view, sid, cmp.Or(eventTitle, textBuf.String(), res.Text), notify); err != nil && titleCtx.Err() == nil {
			log.Printf("plume: apply engine auto-title failed for session %q: %v", sid, err)
		}
	}()
}

// ApplyEngineSessionTitle 清洗外部引擎返回的原始标题，通过 store.SetAutoTitle 原子落盘（严格尊重 TitleEdited）并通知主线程更新侧边栏摘要。
func (t *Controller) ApplyEngineSessionTitle(ctx context.Context, store *session.Store, view *state.SessionView, sid, rawTitle string, updateAndNotify func(func())) (session.Summary, bool, error) {
	sid, cleaned := strings.TrimSpace(sid), cleanEngineSessionTitle(rawTitle)
	if store == nil || sid == "" || cleaned == "" {
		return session.Summary{}, false, nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	updated, ok, err := store.SetAutoTitle(ctx, sid, cleaned)
	if err != nil || !ok {
		return updated, ok, err
	}
	if t != nil && t.App != nil {
		a := t.App
		notify := updateAndNotify
		if notify == nil && a.RT != nil {
			notify = a.RT.DispatchFn()
		}
		if notify != nil {
			notify(func() {
				if view != nil && (view.Disposed || (a.Views != nil && a.Views[sid] != view)) {
					return
				}
				sidebarsess.ReplaceSessionSummary(a, updated)
			})
		}
	}
	return updated, true, nil
}

func cleanEngineSessionTitle(raw string) string {
	text := raw
	for {
		lower := strings.ToLower(text)
		start := strings.Index(lower, "<think>")
		if start < 0 {
			break
		}
		end := strings.Index(lower[start+7:], "</think>")
		if end < 0 {
			text = text[:start]
			break
		}
		text = text[:start] + text[start+7+end+8:]
	}
	text = strings.TrimSpace(text)
	if strings.HasPrefix(text, "```") {
		if nl := strings.IndexByte(text, '\n'); nl >= 0 {
			text = text[nl+1:]
		} else {
			text = strings.TrimPrefix(text, "```")
		}
		if idx := strings.LastIndex(text, "```"); idx >= 0 {
			text = text[:idx]
		}
	}
	var line string
	for _, part := range strings.Split(strings.TrimSpace(text), "\n") {
		if trimmed := strings.TrimSpace(part); trimmed != "" {
			line = trimmed
			break
		}
	}
	prefixes := []string{"对话标题：", "对话标题:", "标题：", "标题:", "title:", "Title:", "TITLE:"}
	for range 3 {
		prev := line
		for _, p := range prefixes {
			if strings.HasPrefix(line, p) {
				line = strings.TrimSpace(strings.TrimPrefix(line, p))
				break
			}
		}
		line = strings.TrimLeft(line, "#*-•> ")
		line = strings.Trim(line, `"'“”‘’《》「」『』*_`+"`")
		line = strings.TrimRight(line, "。.!！?？:：;；")
		line = strings.Join(strings.Fields(line), " ")
		if line == prev {
			break
		}
	}
	runes := []rune(line)
	if len(runes) < 2 {
		return ""
	}
	if len(runes) > maxEngineTitleRunes {
		return strings.TrimSpace(string(runes[:maxEngineTitleRunes]))
	}
	return line
}

func (t *Controller) maybeRestoreEngineSessionReset(sessionID string, resetConsumed bool, runErr error, acc *engineTurnAcc, engRes EngineTurnResult) {
	sid := strings.TrimSpace(sessionID)
	if t == nil || sid == "" || !resetConsumed || runErr == nil || engRes.Text != "" || engRes.Thinking != "" {
		return
	}
	if acc != nil {
		acc.sem <- struct{}{}
		saw := acc.sawAnyEvent
		<-acc.sem
		if saw {
			return
		}
	}
	t.pendingEngineResets.Store(sid, true)
}

func mergeEngineContextEstimate(prev *session.ContextEstimate, usedTokens, windowTokens int) session.ContextEstimate {
	est := session.ContextEstimate{Messages: usedTokens, WindowTokens: windowTokens, At: time.Now().UnixMilli()}
	if prev != nil {
		if est.Messages == 0 {
			est.Messages = prev.Messages
		}
		if est.WindowTokens == 0 {
			est.WindowTokens = prev.WindowTokens
		}
	}
	return est
}

func (t *Controller) applyStreamedEngineSessionTitle(ctx context.Context, store *session.Store, sid, rawTitle string) {
	if _, _, err := t.ApplyEngineSessionTitle(ctx, store, nil, sid, rawTitle, nil); err != nil && (ctx == nil || ctx.Err() == nil) {
		log.Printf("plume: apply streamed engine session title failed for %q: %v", sid, err)
	}
}
