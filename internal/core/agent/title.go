// title.go 负责会话后台维护：自动生成并清洗简洁会话标题、手动/自动/空闲上下文压缩与两级超长恢复。
package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"
	"unicode"

	"plume/internal/core/agent/compaction"
	"plume/internal/core/agent/prompt"
	"plume/internal/core/llm"
	"plume/internal/core/session"
)

// ShouldGenerateTitle 先压缩空白再判断是否超过 12 个字符（对齐 Electron 自动起标题门槛）。
func ShouldGenerateTitle(firstUserText string) bool {
	return len([]rune(collapseSpaces(firstUserText))) > 12
}

// GenerateTitle 在后台把较长的首条消息概括成简洁会话标题；短于 12 字或已手动改名时跳过。
func (a *Agent) GenerateTitle(ctx context.Context, model Model, sessionID, firstUserText string) (session.Summary, bool, error) {
	return a.GenerateTitleWithMeta(ctx, model, sessionID, firstUserText, "", "", nil)
}

// GenerateTitleWithMeta 在自动生成会话标题时透传供应商/模型标识与定价信息，确保标题请求的费用准确计入账本。
func (a *Agent) GenerateTitleWithMeta(ctx context.Context, model Model, sessionID, firstUserText, providerID, modelID string, pricing *llm.ModelPricing) (session.Summary, bool, error) {
	collapsed := collapseSpaces(firstUserText)
	runes := []rune(collapsed)
	if len(runes) <= 12 {
		return session.Summary{}, false, nil
	}
	trimmed := strings.TrimSpace(firstUserText)
	if tRunes := []rune(trimmed); len(tRunes) > 4000 {
		trimmed = string(tRunes[:4000])
	}

	reqCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	prompt := "请用与下面用户消息相同的语言，将它概括为一个简短的对话标题（6 到 18 个字，若为英文 3 到 7 个词）。只输出标题本身，不要引号、句号、前缀或任何解释；如果用户是在提问，概括「问的是什么事」，不要回答问题。\n\n用户消息：\n" + trimmed
	history := []llm.Message{{
		Role:      llm.RoleUser,
		Content:   []llm.Content{{Type: "text", Text: prompt}},
		Timestamp: time.Now().UnixMilli(),
	}}

	var reply llm.Message
	var err error
	if rich, ok := model.(RichModel); ok {
		noRetry := llm.NoRetryPolicy()
		reply, err = rich.StreamWithOptions(reqCtx, history, llm.StreamOptions{
			Thinking:  llm.ThinkingOff,
			MaxTokens: 2000,
			Retry:     &noRetry,
			SessionID: sessionID,
		}, llm.StreamCallbacks{})
	} else {
		reply, err = model.Stream(reqCtx, history, func(string) {})
	}
	spendProvider := strings.TrimSpace(providerID)
	if spendProvider == "" {
		spendProvider = reply.Provider
	}
	spendModel := strings.TrimSpace(modelID)
	if spendModel == "" {
		spendModel = reply.Model
	}
	a.recordStepSpend(ctx, sessionID, spendProvider, spendModel, pricing, reply, 0, 0, 0, 0, nil)
	// RequireComplete：只接受正常完成的标题回复，拒绝 length/error/aborted 并返回诊断错误供上层记日志。
	if err != nil {
		return session.Summary{}, false, err
	}
	if reply.StopReason != "" && reply.StopReason != llm.StopDone {
		return session.Summary{}, false, fmt.Errorf("auto-title stopped with reason %q", reply.StopReason)
	}
	cleaned := cleanGeneratedTitle(reply.Text())
	if cleaned == "" {
		return session.Summary{}, false, nil
	}
	return a.store.SetAutoTitle(ctx, sessionID, cleaned)
}

func collapseSpaces(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	inSpace := false
	for _, r := range strings.TrimSpace(s) {
		if unicode.IsSpace(r) {
			if !inSpace {
				b.WriteByte(' ')
				inSpace = true
			}
			continue
		}
		inSpace = false
		b.WriteRune(r)
	}
	return b.String()
}

func cleanGeneratedTitle(raw string) string {
	text := stripThinkBlocks(raw)
	text = stripCodeFence(text)
	var line string
	for _, part := range strings.Split(text, "\n") {
		if t := strings.TrimSpace(part); t != "" {
			line = t
			break
		}
	}
	line = stripTitlePrefix(line)
	line = strings.TrimLeft(line, "#*-• ")
	line = strings.Trim(line, `"'“”‘’《》「」`+"`")
	line = strings.TrimRight(line, "。.!！?？:：;；")
	line = collapseSpaces(line)
	r := []rune(line)
	if len(r) < 2 {
		return ""
	}
	if len(r) > 30 {
		line = strings.TrimSpace(string(r[:30]))
	}
	return line
}

func stripThinkBlocks(s string) string {
	out := s
	for {
		lower := strings.ToLower(out)
		start := strings.Index(lower, "<think>")
		if start < 0 {
			break
		}
		end := strings.Index(lower[start+7:], "</think>")
		if end < 0 {
			out = out[:start]
			break
		}
		out = out[:start] + out[start+7+end+8:]
	}
	return strings.TrimSpace(out)
}

func stripCodeFence(s string) string {
	trimmed := strings.TrimSpace(s)
	if !strings.HasPrefix(trimmed, "```") {
		return trimmed
	}
	if nl := strings.IndexByte(trimmed, '\n'); nl >= 0 {
		trimmed = trimmed[nl+1:]
	} else {
		trimmed = strings.TrimPrefix(trimmed, "```")
	}
	if idx := strings.LastIndex(trimmed, "```"); idx >= 0 {
		trimmed = trimmed[:idx]
	}
	return strings.TrimSpace(trimmed)
}

func stripTitlePrefix(s string) string {
	prefixes := []string{"标题：", "标题:", "对话标题：", "对话标题:", "title:", "Title:", "TITLE:"}
	cur := strings.TrimSpace(s)
	for _, p := range prefixes {
		if strings.HasPrefix(cur, p) {
			return strings.TrimSpace(strings.TrimPrefix(cur, p))
		}
	}
	return cur
}

type compactSessionOptions struct {
	sessionID, note, reason, providerID, modelID string
	windowTokens                                 int
	manual, idleOnly                             bool
	lastReqAt                                    time.Time
	pricing                                      *llm.ModelPricing
	onCompaction                                 func(session.CompactionRun)
	onProgress                                   func(compaction.ProgressEvent)
}

// CompactSession 手动、自动或空闲触发一次会话上下文压缩，复用主对话冻结前缀命中热缓存并原子追加持久化结果。
func (a *Agent) CompactSession(ctx context.Context, model Model, sessionID string, windowTokens int, manual, idleOnly bool, note string, lastReqAt time.Time, onCompaction func(session.CompactionRun)) (compaction.CompactResult, error) {
	return a.compactSession(ctx, model, compactSessionOptions{
		sessionID: sessionID, windowTokens: windowTokens, manual: manual, idleOnly: idleOnly,
		note: note, reason: compaction.DefaultReason(manual, idleOnly), lastReqAt: lastReqAt, onCompaction: onCompaction,
	})
}

func (a *Agent) compactTurnSession(ctx context.Context, model Model, req TurnRequest, cb TurnCallbacks, lastReqAt time.Time, reason string) (compaction.CompactResult, error) {
	return a.compactSession(ctx, model, compactSessionOptions{
		sessionID: req.SessionID, windowTokens: req.WindowTokens, reason: reason, lastReqAt: lastReqAt,
		providerID: req.ProviderID, modelID: req.ModelID, pricing: req.Pricing,
		onCompaction: cb.OnCompaction, onProgress: cb.OnCompactionProgress,
	})
}

func (a *Agent) compactSession(ctx context.Context, model Model, opt compactSessionOptions) (compaction.CompactResult, error) {
	if a.store == nil || opt.sessionID == "" {
		return compaction.CompactResult{}, nil
	}
	emit := func(ev compaction.ProgressEvent) {
		ev.SessionID, ev.Manual, ev.IdleOnly = opt.sessionID, opt.manual, opt.idleOnly
		if ev.Reason == "" {
			ev.Reason = opt.reason
		}
		a.observeCompaction(ev)
		if opt.onProgress != nil {
			opt.onProgress(ev)
		}
	}
	records, err := a.store.Records(ctx, opt.sessionID)
	if err != nil {
		emit(compaction.ProgressEvent{Stage: compaction.ProgressFailed, Error: err.Error()})
		return compaction.CompactResult{}, err
	}
	rec, err := a.store.Context(ctx, opt.sessionID)
	if err != nil {
		emit(compaction.ProgressEvent{Stage: compaction.ProgressFailed, Error: err.Error()})
		return compaction.CompactResult{}, err
	}
	history, recordSeqs := compaction.ExtractHistoryAndSeqs(records)
	emit(compaction.ProgressEvent{Stage: compaction.ProgressRunning, Reason: opt.reason})
	baseCompactions, baseLastAt := compaction.BaseCompactionBaseline(rec)
	hooks := a.enabledHooks()
	res, fromHook := a.tryHookCompaction(ctx, opt, history, recordSeqs, rec, hooks)
	if !fromHook {
		sumFn, forkFn := a.buildCompactionSummarizers(model, opt, history, rec)
		res, err = compaction.Compact(ctx, compaction.CompactRequest{
			SessionID: opt.sessionID, Manual: opt.manual, IdleOnly: opt.idleOnly, Note: opt.note,
			WindowTokens: opt.windowTokens, PricingTiers: compaction.PricingTiers(opt.pricing),
			LastRequestAt: opt.lastReqAt, Now: time.Now(), Messages: history, RecordSeqs: recordSeqs,
			Record: rec, Summarize: sumFn, ForkSummarize: forkFn, Artifacts: a.artifactStore(), OnProgress: emit,
		})
	}
	if err != nil {
		a.notifyAfterCompact(ctx, opt, res, fromHook, err, hooks)
		emit(compaction.ProgressEvent{Stage: compaction.ProgressStageForError(ctx.Err(), err), Error: err.Error()})
		return res, err
	}
	if !res.Compacted {
		a.notifyAfterCompact(ctx, opt, res, fromHook, nil, hooks)
		emit(compaction.ProgressEvent{Stage: compaction.ProgressDone, Reason: "nothing_to_compact"})
		return res, nil
	}
	if ctx.Err() != nil {
		a.notifyAfterCompact(ctx, opt, compaction.CompactResult{}, fromHook, ctx.Err(), hooks)
		emit(compaction.ProgressEvent{Stage: compaction.ProgressCanceled, Error: ctx.Err().Error()})
		return compaction.CompactResult{}, ctx.Err()
	}
	if err := a.persistCompactionResult(ctx, opt.sessionID, history, baseCompactions, baseLastAt, &res); err != nil {
		a.notifyAfterCompact(ctx, opt, res, fromHook, err, hooks)
		emit(compaction.ProgressEvent{Stage: compaction.ProgressStageForError(ctx.Err(), err), Error: err.Error()})
		return compaction.CompactResult{}, err
	}
	a.notifyAfterCompact(ctx, opt, res, fromHook, nil, hooks)
	if lc := a.turnLifecycle(); lc.OnCompacted != nil {
		lc.OnCompacted(opt.sessionID)
	}
	runCopy := res.Run
	emit(compaction.ProgressEvent{
		Stage: compaction.ProgressDone, Via: res.Entry.Via,
		BeforeMsgs: res.Run.BeforeMsgs, AfterMsgs: res.Run.AfterMsgs, Run: &runCopy,
	})
	if opt.onCompaction != nil {
		opt.onCompaction(res.Run)
	}
	return res, nil
}

// buildCompactionSummarizers 构造 L2 独立总结器与 L1 热缓存分叉总结器（复用冻结 System/Tools 与已投影前缀以命中 Prompt Cache）。
func (a *Agent) buildCompactionSummarizers(model Model, opt compactSessionOptions, rawHistory []llm.Message, rec session.ContextRecord) (compaction.Summarizer, compaction.ForkSummarizer) {
	if model == nil {
		return nil, nil
	}
	sumFn := func(sctx context.Context, system string, msgs []llm.Message, maxTok int) (string, error) {
		return a.callCompactionModel(sctx, model, opt, system, nil, msgs, maxTok)
	}
	var forkFn compaction.ForkSummarizer
	if _, isRich := model.(RichModel); isRich && len(rec.Prompt) > 0 {
		var fp prompt.FrozenPrompt
		if uErr := json.Unmarshal(rec.Prompt, &fp); uErr == nil && fp.Head > 0 {
			frozenSystem, frozenTools := prompt.JoinSections(fp.Sections), fp.Tools
			eff := compaction.DropUneventful(compaction.EffectiveMessages(rawHistory, rec))
			pruned := compaction.ApplyWithheld(compaction.ApplyViews(eff, rec.Views), rec.Withheld)
			_, prefixMsgs := prompt.Prepare(&fp, pruned)
			prefixMsgs = prompt.WithEnvironmentDate(prefixMsgs, time.Now())
			forkFn = func(sctx context.Context, appendPrompt string, maxTok int) (string, error) {
				reqMsgs := append(append([]llm.Message(nil), prefixMsgs...), compaction.BuildForkUserMessage(appendPrompt, time.Now()))
				return a.callCompactionModel(sctx, model, opt, frozenSystem, frozenTools, reqMsgs, maxTok)
			}
		}
	}
	return sumFn, forkFn
}

func (a *Agent) callCompactionModel(ctx context.Context, model Model, opt compactSessionOptions, system string, tools []llm.ToolDefinition, msgs []llm.Message, maxTok int) (string, error) {
	var (
		out llm.Message
		err error
	)
	if rich, ok := model.(RichModel); ok {
		noRetry := llm.NoRetryPolicy()
		out, err = rich.StreamWithOptions(ctx, msgs, llm.StreamOptions{
			System: system, Tools: tools, Thinking: llm.ThinkingOff,
			MaxTokens: maxTok, Retry: &noRetry, SessionID: opt.sessionID,
		}, llm.StreamCallbacks{})
	} else {
		out, err = model.Stream(ctx, msgs, func(string) {})
	}
	// 无论摘要结果是否被采纳，只要模型返回了 Usage 均准确记入会话费用账本。
	a.recordStepSpend(ctx, opt.sessionID, opt.providerID, opt.modelID, opt.pricing, out, 0, 0, 0, 0, nil)
	if err != nil {
		return "", err
	}
	return compaction.ValidateSummaryReply(out)
}

func (a *Agent) persistCompactionResult(ctx context.Context, sessionID string, history []llm.Message, baseCompactions int, baseLastAt int64, res *compaction.CompactResult) error {
	est := compaction.FinalizeEstimate(history, res.Record, time.Now())
	res.Record.Estimate = &est
	if ctx.Err() != nil {
		return ctx.Err()
	}
	applied, saveErr := a.store.AppendCompactionAtomic(context.WithoutCancel(ctx), sessionID, baseCompactions, baseLastAt, res.Entry, res.Run, &est)
	if saveErr != nil {
		return saveErr
	}
	if !applied {
		return context.Canceled
	}
	if res.ViewsChanged {
		viewsCopy, viewsAt := res.Record.Views, res.Record.ViewsAt
		// 压缩尾部定向剪枝视图属缓存优化，落盘失败不影响已原子提交的压缩边界。
		_ = a.store.UpdateContext(context.WithoutCancel(ctx), sessionID, func(cur *session.ContextRecord) {
			cur.Views, cur.ViewsAt = viewsCopy, viewsAt
		})
	}
	return nil
}

// tryRecoverContextOverflow 在遇到上下文超长错误时执行两级恢复：
// 第 1 级先强制压缩再重发（保留最新工具结果）；第 2 级仍超长时收起同一模型上次成功之后的新大工具结果（换模型则整段），重发仍失败则撤销收起。
func (a *Agent) tryRecoverContextOverflow(ctx context.Context, model Model, req TurnRequest, cb TurnCallbacks, turn turnTraceState, step int, history []llm.Message, ctxRec *session.ContextRecord, modelErr error, overflow *compaction.OverflowState) bool {
	if (modelErr != nil || ctx.Err() != nil) && len(overflow.AddedWithheld) > 0 && overflow.Stage >= 2 {
		undo := overflow.AddedWithheld
		overflow.AddedWithheld = nil
		ctxRec.Withheld = compaction.RemoveWithheld(ctxRec.Withheld, undo)
		if a.store != nil && req.SessionID != "" {
			nextWithheld := append([]string(nil), ctxRec.Withheld...)
			_ = a.store.UpdateContext(context.WithoutCancel(ctx), req.SessionID, func(cur *session.ContextRecord) { cur.Withheld = nextWithheld })
		}
		return false
	}
	if modelErr == nil || ctx.Err() != nil || !compaction.IsContextOverflowError(modelErr) || overflow.Stage >= 2 {
		return false
	}
	resetStep := func(reason string) {
		if a.store != nil && req.SessionID != "" {
			_ = a.store.DropDraft(context.WithoutCancel(ctx), req.SessionID)
		}
		a.observeRetry(turn, step, llm.RetryNotice{Track: llm.FailureUpstream, Attempt: overflow.Stage, Reason: reason, Detail: modelErr.Error()})
		if cb.OnReset != nil {
			cb.OnReset()
		}
	}
	if overflow.Stage == 0 {
		overflow.Stage = 1
		// 上下文已超长时传零值 lastReqAt 跳过必然再超窗的 L1 热缓存分叉，先执行强制压缩并保留尾部最新工具结果。
		if cRes, cErr := a.compactTurnSession(ctx, model, req, cb, time.Time{}, "overflow"); cErr == nil && cRes.Compacted {
			if cRes.Record.Estimate != nil && cb.OnContextEstimate != nil {
				cb.OnContextEstimate(*cRes.Record.Estimate)
			}
			resetStep("context_overflow_compacted")
			return true
		}
	}
	if added := compaction.PickWithholdCandidatesSinceModel(history, req.ProviderID, req.ModelID, ctxRec.Withheld); len(added) > 0 && a.store != nil {
		ctxRec.Withheld = append(ctxRec.Withheld, added...)
		nextWithheld := append([]string(nil), ctxRec.Withheld...)
		_ = a.store.UpdateContext(context.WithoutCancel(ctx), req.SessionID, func(cur *session.ContextRecord) { cur.Withheld = nextWithheld })
		overflow.Stage, overflow.AddedWithheld = 2, added
		resetStep("context_overflow_withheld")
		return true
	}
	overflow.Stage = 2
	return false
}
