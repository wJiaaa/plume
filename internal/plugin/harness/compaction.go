// compaction.go 实现默认代理插件的手动/自动/空闲上下文压缩、context.compact 洋葱钩子接管与两级上下文超长恢复。
package harness

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"plume/internal/core/agent"
	"plume/internal/core/agent/compaction"
	"plume/internal/core/agent/prompt"
	"plume/internal/core/llm"
	"plume/internal/core/session"
)

// CompactOptions 描述默认代理插件执行会话上下文压缩的输入配置。
type CompactOptions struct {
	SessionID        string
	TurnNo           int
	WindowTokens     int
	MaxOutputTokens  int
	Manual           bool
	IdleOnly         bool
	Note             string
	Reason           string
	LastReqAt        time.Time
	ProviderID       string
	ModelID          string
	MediaDir         string
	SupportsImages   *bool
	SupportsThinking *bool
	Pricing          *llm.ModelPricing
	OnCompaction     func(session.CompactionRun)
	OnProgress       func(compaction.ProgressEvent)
}

// Compact 手动、自动或空闲触发一次会话上下文压缩，复用主对话冻结前缀命中热缓存并原子追加持久化结果。
func (h *DefaultHarness) Compact(ctx context.Context, model agent.Model, opt CompactOptions) (compaction.CompactResult, error) {
	if h == nil || h.kernel == nil {
		return compaction.CompactResult{}, nil
	}
	store := h.kernel.Store()
	if store == nil || opt.SessionID == "" {
		return compaction.CompactResult{}, nil
	}
	if strings.TrimSpace(opt.Reason) == "" {
		opt.Reason = compaction.DefaultReason(opt.Manual, opt.IdleOnly)
	}
	emit := func(ev compaction.ProgressEvent) {
		ev.SessionID, ev.Manual, ev.IdleOnly = opt.SessionID, opt.Manual, opt.IdleOnly
		if ev.Reason == "" {
			ev.Reason = opt.Reason
		}
		h.observeCompaction(opt.TurnNo, ev)
		if opt.OnProgress != nil {
			opt.OnProgress(ev)
		}
	}
	records, err := store.Records(ctx, opt.SessionID)
	if err != nil {
		emit(compaction.ProgressEvent{Stage: compaction.ProgressFailed, Error: err.Error()})
		return compaction.CompactResult{}, err
	}
	rec, err := store.ContextStrict(ctx, opt.SessionID)
	if err != nil {
		emit(compaction.ProgressEvent{Stage: compaction.ProgressFailed, Error: err.Error()})
		return compaction.CompactResult{}, err
	}
	history, recordSeqs := compaction.ExtractHistoryAndSeqs(records)
	emit(compaction.ProgressEvent{Stage: compaction.ProgressRunning, Reason: opt.Reason})
	baseCompactions, baseLastAt := compaction.BaseCompactionBaseline(rec)
	base := session.CompactionBaseline{
		CompactionCount: baseCompactions,
		LastCompactedAt: baseLastAt,
		HistoryRevision: rec.State.HistoryRevision,
		RevocationGen:   rec.State.RevocationGen,
		RecordCount:     len(records),
	}
	hooks := h.kernel.EnabledHooks()
	res, fromHook := h.tryHookCompaction(ctx, opt, history, recordSeqs, rec, hooks)
	if !fromHook {
		sumFn, forkFn, buildErr := h.buildCompactionSummarizers(ctx, model, opt, records, rec)
		if buildErr != nil {
			emit(compaction.ProgressEvent{Stage: compaction.ProgressStageForError(ctx.Err(), buildErr), Error: buildErr.Error()})
			return compaction.CompactResult{}, buildErr
		}
		endpointURL := ""
		if epModel, ok := model.(interface{ EndpointURL() string }); ok {
			endpointURL = epModel.EndpointURL()
		}
		res, err = compaction.Compact(ctx, compaction.CompactRequest{
			SessionID: opt.SessionID, Manual: opt.Manual, IdleOnly: opt.IdleOnly, Note: opt.Note,
			WindowTokens: opt.WindowTokens, PricingTiers: compaction.PricingTiers(opt.Pricing),
			HotCacheWindow: llm.ResolveVendorCacheHotWindow(endpointURL, opt.ModelID),
			LastRequestAt:  opt.LastReqAt, Now: time.Now(), Messages: history, RecordSeqs: recordSeqs,
			Record: rec, Summarize: sumFn, ForkSummarize: forkFn, Artifacts: h.kernel.ArtifactStore(), OnProgress: emit,
		})
	}
	if err != nil {
		emit(compaction.ProgressEvent{Stage: compaction.ProgressStageForError(ctx.Err(), err), Error: err.Error()})
		return res, err
	}
	if !res.Compacted {
		emit(compaction.ProgressEvent{Stage: compaction.ProgressDone, Reason: "nothing_to_compact"})
		return res, nil
	}
	if ctx.Err() != nil {
		emit(compaction.ProgressEvent{Stage: compaction.ProgressCanceled, Error: ctx.Err().Error()})
		return compaction.CompactResult{}, ctx.Err()
	}
	if err := h.persistCompactionResult(ctx, opt.SessionID, history, base, &res); err != nil {
		emit(compaction.ProgressEvent{Stage: compaction.ProgressStageForError(ctx.Err(), err), Error: err.Error()})
		return compaction.CompactResult{}, err
	}
	if lc := h.kernel.TurnLifecycle(); lc.OnCompacted != nil {
		lc.OnCompacted(opt.SessionID)
	}
	runCopy := res.Run
	emit(compaction.ProgressEvent{
		Stage: compaction.ProgressDone, Via: res.Entry.Via,
		BeforeMsgs: res.Run.BeforeMsgs, AfterMsgs: res.Run.AfterMsgs, Run: &runCopy,
	})
	if opt.OnCompaction != nil {
		opt.OnCompaction(res.Run)
	}
	return res, nil
}

func (h *DefaultHarness) compactTurnSession(
	ctx context.Context,
	model agent.Model,
	req agent.TurnRequest,
	cb agent.TurnCallbacks,
	turnNo int,
	lastReqAt time.Time,
	reason string,
) (compaction.CompactResult, error) {
	return h.Compact(ctx, model, CompactOptions{
		SessionID:        req.SessionID,
		TurnNo:           turnNo,
		WindowTokens:     req.WindowTokens,
		MaxOutputTokens:  req.Options.MaxTokens,
		Reason:           reason,
		LastReqAt:        lastReqAt,
		ProviderID:       req.ProviderID,
		ModelID:          req.ModelID,
		MediaDir:         req.Options.MediaDir,
		SupportsImages:   req.Options.SupportsImages,
		SupportsThinking: req.Options.SupportsThinking,
		Pricing:          req.Pricing,
		OnCompaction:     cb.OnCompaction,
		OnProgress:       cb.OnCompactionProgress,
	})
}

func (h *DefaultHarness) buildCompactionSummarizers(
	ctx context.Context,
	model agent.Model,
	opt CompactOptions,
	records []session.Record,
	rec session.ContextRecord,
) (compaction.Summarizer, compaction.ForkSummarizer, error) {
	if model == nil {
		return nil, nil, nil
	}
	baseMediaDir := strings.TrimSpace(opt.MediaDir)
	if baseMediaDir == "" && h.kernel != nil {
		if snap, ok := h.kernel.AcceptedPrefix(opt.SessionID); ok {
			baseMediaDir = strings.TrimSpace(snap.MediaDir)
		}
	}
	k := h.kernel
	baseVer := agent.ContextVersion{
		Epoch:           rec.State.Epoch,
		HistoryRevision: rec.State.HistoryRevision,
		PolicyRevision:  rec.State.PolicyRevision,
		RevocationGen:   rec.State.RevocationGen,
	}
	// 因为 L1 热缓存分叉、L2 冷缓存分段与非 RichModel 压缩均会向模型外发会话历史，
	// 所以统一收口到同一 RequestGate.Admit 闸门并在拒绝时返回不可降级中止错误。
	admitAndCall := func(sctx context.Context, ver agent.ContextVersion, wireOpts llm.StreamOptions, msgs []llm.Message, maxTok int) (string, error) {
		releaseGate, gateErr := k.RequestGate().Admit(sctx, opt.SessionID, ver)
		if gateErr != nil {
			return "", compaction.Abort(gateErr)
		}
		releaseGate()
		return h.callCompactionModel(sctx, model, opt, wireOpts, msgs, maxTok)
	}
	sumFn := func(sctx context.Context, system string, msgs []llm.Message, maxTok int) (string, error) {
		wireOpts := llm.StreamOptions{
			System:           llm.SingleSystemSegment("compaction", system),
			Thinking:         llm.ThinkingOff,
			SupportsImages:   opt.SupportsImages,
			SupportsThinking: opt.SupportsThinking,
			MediaDir:         baseMediaDir,
		}
		return admitAndCall(sctx, baseVer, wireOpts, msgs, maxTok)
	}
	var forkFn compaction.ForkSummarizer
	if _, isRich := model.(agent.RichModel); isRich && len(records) > 0 {
		forkWire, forkHistory, forkVer, err := h.buildForkCompactionPrefix(ctx, opt, baseMediaDir, records, rec)
		if err != nil {
			return nil, nil, err
		}
		forkFn = func(sctx context.Context, appendPrompt string, maxTok int) (string, error) {
			reqMsgs := append(append([]llm.Message(nil), forkHistory...), compaction.BuildForkUserMessage(appendPrompt, time.Now()))
			return admitAndCall(sctx, forkVer, forkWire, reqMsgs, maxTok)
		}
	}
	return sumFn, forkFn, nil
}

// buildForkCompactionPrefix 构造与主对话逐字节对齐的 L1 热缓存分叉前缀与线编码选项：
// 优先复用当前世代未失效的已受理主对话前缀快照（含 MediaDir/Thinking/ServiceTier/Route 等线参数），
// 若快照缺失或已因隐私撤销/策略收紧失效则走与主循环同源的完整编译管线。
func (h *DefaultHarness) buildForkCompactionPrefix(
	ctx context.Context,
	opt CompactOptions,
	baseMediaDir string,
	records []session.Record,
	rec session.ContextRecord,
) (llm.StreamOptions, []llm.Message, agent.ContextVersion, error) {
	k := h.kernel
	now := time.Now()
	pruned, liveRec, err := h.projectRequestRecords(ctx, opt.SessionID, records)
	if err != nil {
		return llm.StreamOptions{}, nil, agent.ContextVersion{}, err
	}
	if liveRec.State.Epoch > 0 || liveRec.State.RevocationGen > 0 || liveRec.State.PolicyRevision > 0 || liveRec.State.HistoryRevision > 0 {
		rec = liveRec
	}
	liveVer := agent.ContextVersion{
		Epoch:           rec.State.Epoch,
		HistoryRevision: rec.State.HistoryRevision,
		PolicyRevision:  rec.State.PolicyRevision,
		RevocationGen:   rec.State.RevocationGen,
	}

	if snap, ok := k.AcceptedPrefix(opt.SessionID); ok && len(snap.System) > 0 &&
		snapshotMatchesTargetModel(snap, opt) &&
		snap.Version.Epoch == liveVer.Epoch &&
		snap.Version.PolicyRevision == liveVer.PolicyRevision &&
		snap.Version.RevocationGen == liveVer.RevocationGen {
		var wireOpts llm.StreamOptions
		wireOpts.ApplyPrefixWire(snap.PrefixWireOptions)
		if mediaDir := strings.TrimSpace(wireOpts.MediaDir); mediaDir != "" {
			wireOpts.MediaDir = mediaDir
		} else {
			wireOpts.MediaDir = baseMediaDir
		}
		return wireOpts, prompt.WithEnvironmentDate(slices.Clone(pruned), now), liveVer, nil
	}

	req := agent.TurnRequest{
		SessionID:    opt.SessionID,
		ProviderID:   opt.ProviderID,
		ModelID:      opt.ModelID,
		WindowTokens: opt.WindowTokens,
	}
	if store := k.Store(); store != nil && opt.SessionID != "" {
		if sum, err := store.Get(ctx, opt.SessionID); err == nil {
			req.Scope.CWD = sum.CWD
		}
	}
	if sm := k.ScratchManager(); sm != nil && opt.SessionID != "" {
		if sdir, err := sm.SessionDir(opt.SessionID); err == nil {
			req.Prompt.ScratchDir = sdir
		}
	}
	isTop := k.IsTopLevelSession(ctx, req)
	toolDefs, toolMetas, hooks := k.ResolveTurnTools(req, isTop)
	prepared := h.prepareStepContextWithEvents(ctx, req, agent.PermissionAsk, true, pruned, toolDefs, toolMetas, hooks, "", nil, 0, now)
	wireOpts := llm.StreamOptions{
		System:           prepared.SystemSegments,
		Tools:            prepared.Tools,
		Thinking:         llm.ThinkingOff,
		SupportsImages:   opt.SupportsImages,
		SupportsThinking: opt.SupportsThinking,
		MediaDir:         baseMediaDir,
	}
	return wireOpts, prepared.Messages, prepared.State.Version, nil
}

func snapshotMatchesTargetModel(snap agent.AcceptedPrefixSnapshot, opt CompactOptions) bool {
	snapProv, optProv := strings.TrimSpace(snap.ProviderID), strings.TrimSpace(opt.ProviderID)
	snapModel, optModel := strings.TrimSpace(snap.ModelID), strings.TrimSpace(opt.ModelID)
	if snapProv != "" && optProv != "" && snapProv != optProv {
		return false
	}
	if snapModel != "" && optModel != "" && snapModel != optModel {
		return false
	}
	return true
}

// resolveCompactionMaxTokens 在保留主对话思考档位命中 Prompt Cache 时，为思考预算叠加足够正文余量，
// 防止 2048 固定上限将 Anthropic budget_tokens 钳至 2047 引发 StopLength 失败或击穿缓存。
func resolveCompactionMaxTokens(wireOpts llm.StreamOptions, modelMaxOutput, requestedMax int) int {
	supportsThinking := wireOpts.SupportsThinking == nil || *wireOpts.SupportsThinking
	effort := llm.EffectiveThinking(wireOpts.Thinking, supportsThinking, wireOpts.ThinkingOptions)
	if !supportsThinking || effort == "" || effort == llm.ThinkingOff {
		return requestedMax
	}
	budget := 0
	for _, option := range wireOpts.ThinkingOptions {
		if option.ID == effort && option.BudgetTokens > 0 {
			budget = option.BudgetTokens
			break
		}
	}
	if budget <= 0 {
		budget = llm.ThinkingBudget(effort)
	}
	if budget > 0 && budget < 1024 {
		budget = 1024
	}
	// 当调用方未提供模型最大输出上限时返回 0，交由底层协议客户端沿用自身配置上限与主对话保持一致。
	if modelMaxOutput <= 0 {
		return 0
	}
	wanted := budget + max(requestedMax, 2048)
	if wanted > modelMaxOutput {
		return modelMaxOutput
	}
	return wanted
}

func (h *DefaultHarness) callCompactionModel(
	ctx context.Context,
	model agent.Model,
	opt CompactOptions,
	wireOpts llm.StreamOptions,
	msgs []llm.Message,
	maxTok int,
) (string, error) {
	var (
		out llm.Message
		err error
	)
	if rich, ok := model.(agent.RichModel); ok {
		noRetry := llm.NoRetryPolicy()
		wireOpts.MaxTokens = resolveCompactionMaxTokens(wireOpts, opt.MaxOutputTokens, maxTok)
		wireOpts.Retry = &noRetry
		wireOpts.SessionID = opt.SessionID
		out, err = rich.StreamWithOptions(ctx, msgs, wireOpts, llm.StreamCallbacks{})
	} else {
		out, err = model.Stream(ctx, msgs, func(string) {})
	}
	// 无论摘要结果是否被采纳，只要模型返回了 Usage 均准确记入会话费用账本。
	h.recordStepSpend(ctx, opt.SessionID, opt.ProviderID, opt.ModelID, opt.Pricing, out, 0, 0, 0, 0, nil)
	if err != nil {
		return "", err
	}
	return compaction.ValidateSummaryReply(out)
}

func (h *DefaultHarness) persistCompactionResult(
	ctx context.Context,
	sessionID string,
	history []llm.Message,
	base session.CompactionBaseline,
	res *compaction.CompactResult,
) error {
	store := h.kernel.Store()
	est := compaction.FinalizeEstimate(history, res.Record, time.Now())
	res.Record.Estimate = &est
	if ctx.Err() != nil {
		return ctx.Err()
	}
	commit := session.CompactionCommit{
		Entry:        res.Entry,
		Run:          res.Run,
		Estimate:     &est,
		ViewsChanged: res.ViewsChanged,
		Views:        res.Record.Views,
		ViewsAt:      res.Record.ViewsAt,
	}
	applied, saveErr := store.AppendCompactionAtomic(context.WithoutCancel(ctx), sessionID, base, commit)
	if saveErr != nil {
		return saveErr
	}
	if !applied {
		return context.Canceled
	}
	return nil
}

// tryRecoverContextOverflow 在遇到上下文超长错误时执行两级恢复：
// 第 1 级先强制压缩再重发（保留最新工具结果）；第 2 级仍超长时收起同一模型上次成功之后的新大工具结果（换模型则整段），重发仍失败则撤销收起。
func (h *DefaultHarness) tryRecoverContextOverflow(
	ctx context.Context,
	model agent.Model,
	req agent.TurnRequest,
	cb agent.TurnCallbacks,
	turn turnTraceState,
	step int,
	history []llm.Message,
	ctxRec *session.ContextRecord,
	modelErr error,
	overflow *compaction.OverflowState,
) bool {
	store := h.kernel.Store()
	if (modelErr != nil || ctx.Err() != nil) && len(overflow.AddedWithheld) > 0 && overflow.Stage >= 2 {
		undo := overflow.AddedWithheld
		overflow.AddedWithheld = nil
		ctxRec.Withheld = compaction.RemoveWithheld(ctxRec.Withheld, undo)
		if store != nil && req.SessionID != "" {
			nextWithheld := append([]string(nil), ctxRec.Withheld...)
			if err := store.UpdateContext(context.WithoutCancel(ctx), req.SessionID, func(cur *session.ContextRecord) { cur.Withheld = nextWithheld }); err != nil {
				logPersistErr("undo overflow withheld", req.SessionID, err)
			}
		}
		return false
	}
	if modelErr == nil || ctx.Err() != nil || !compaction.IsContextOverflowError(modelErr) || overflow.Stage >= 2 {
		return false
	}
	resetStep := func(reason string) {
		if store != nil && req.SessionID != "" {
			if err := store.DropDraft(context.WithoutCancel(ctx), req.SessionID); err != nil {
				logPersistErr("drop draft on overflow reset", req.SessionID, err)
			}
		}
		h.observeRetry(turn, step, llm.RetryNotice{Track: llm.FailureUpstream, Attempt: overflow.Stage, Reason: reason, Detail: modelErr.Error()})
		if cb.OnReset != nil {
			cb.OnReset()
		}
	}
	if overflow.Stage == 0 {
		overflow.Stage = 1
		// 上下文已超长时传零值 lastReqAt 跳过必然再超窗的 L1 热缓存分叉，先执行强制压缩并保留尾部最新工具结果。
		compacted, aborted := h.tryOverflowStage1Compact(ctx, model, req, cb, turn.turnNo)
		if aborted {
			overflow.Stage = 2
			return false
		}
		if compacted {
			resetStep("context_overflow_compacted")
			return true
		}
	}
	if added := compaction.PickWithholdCandidatesSinceModel(history, req.ProviderID, req.ModelID, ctxRec.Withheld); len(added) > 0 && store != nil {
		ctxRec.Withheld = append(ctxRec.Withheld, added...)
		nextWithheld := append([]string(nil), ctxRec.Withheld...)
		if err := store.UpdateContext(context.WithoutCancel(ctx), req.SessionID, func(cur *session.ContextRecord) { cur.Withheld = nextWithheld }); err != nil {
			logPersistErr("save overflow withheld", req.SessionID, err)
		}
		overflow.Stage, overflow.AddedWithheld = 2, added
		resetStep("context_overflow_withheld")
		return true
	}
	overflow.Stage = 2
	return false
}

func (h *DefaultHarness) tryOverflowStage1Compact(
	ctx context.Context,
	model agent.Model,
	req agent.TurnRequest,
	cb agent.TurnCallbacks,
	turnNo int,
) (compacted bool, aborted bool) {
	cRes, cErr := h.compactTurnSession(ctx, model, req, cb, turnNo, time.Time{}, "overflow")
	if cErr != nil && compaction.IsAbort(cErr) {
		return false, true
	}
	if cErr != nil || !cRes.Compacted {
		return false, false
	}
	if cRes.Record.Estimate != nil && cb.OnContextEstimate != nil {
		cb.OnContextEstimate(*cRes.Record.Estimate)
	}
	return true, false
}

func activeCompactionBaseline(raw []llm.Message, rec session.ContextRecord) (int, int) {
	if len(rec.Compactions) == 0 {
		return 0, 0
	}
	latest := rec.Compactions[len(rec.Compactions)-1]
	if latest.KeptFrom < 0 || latest.KeptFrom > len(raw) {
		return 0, 0
	}
	if latest.KeptFrom < len(raw) && latest.KeptStamp > 0 && raw[latest.KeptFrom].Timestamp != latest.KeptStamp {
		return 0, 0
	}
	return latest.KeptFrom, len(latest.Head)
}

func (h *DefaultHarness) tryHookCompaction(
	ctx context.Context,
	opt CompactOptions,
	history []llm.Message,
	recordSeqs []int,
	rec session.ContextRecord,
	hooks []agent.Hook,
) (compaction.CompactResult, bool) {
	if len(hooks) == 0 || len(history) == 0 {
		return compaction.CompactResult{}, false
	}
	prevKeptFrom, prevHeadLen := activeCompactionBaseline(history, rec)
	effective := compaction.EffectiveMessages(history, rec)
	in := agent.CompactInput{
		SessionID: opt.SessionID, Manual: opt.Manual, IdleOnly: opt.IdleOnly, Note: opt.Note,
		Reason: opt.Reason, WindowTokens: opt.WindowTokens, Messages: llm.CloneMessages(history),
		Effective: llm.CloneMessages(effective), PrevKeptFrom: prevKeptFrom, PrevHeadLen: prevHeadLen, Record: rec,
	}
	for _, hk := range agent.SortHooksStable(hooks) {
		if hk.BeforeCompact == nil {
			continue
		}
		sug, err := hk.BeforeCompact(ctx, in)
		if err != nil || !sug.Handled || agent.ValidateCompactKeep(history, prevKeptFrom, sug.Keep) != nil {
			continue
		}
		if res, ok := buildHookCompactResult(opt, history, recordSeqs, effective, rec, prevHeadLen, sug); ok {
			return res, true
		}
	}
	return compaction.CompactResult{}, false
}

func buildHookCompactResult(
	opt CompactOptions,
	history []llm.Message,
	recordSeqs []int,
	effective []llm.Message,
	rec session.ContextRecord,
	prevHeadLen int,
	sug agent.CompactSuggestion,
) (compaction.CompactResult, bool) {
	now := time.Now()
	keep := sug.Keep
	files := compaction.ExtractTouchedFiles(history[:keep])
	head := llm.CloneMessages(sug.Head)
	summary := strings.TrimSpace(sug.Summary)
	if len(head) == 0 {
		if summary == "" {
			return compaction.CompactResult{}, false
		}
		head = compaction.BuildCompactedHeadForNext(summary, opt.Note, files, now, history[keep].Role)
	} else {
		for _, m := range head {
			if (m.Role != llm.RoleUser && m.Role != llm.RoleAssistant) || len(m.Content) == 0 {
				return compaction.CompactResult{}, false
			}
		}
	}
	via := strings.TrimSpace(sug.Via)
	if via == "" {
		via = "hook"
	}
	afterSeq := keep - 1
	if keep-1 < len(recordSeqs) {
		afterSeq = recordSeqs[keep-1]
	}
	entry := session.CompactionEntry{
		At: now.UnixMilli(), KeptFrom: keep, KeptStamp: history[keep].Timestamp, RetiredCount: keep,
		Head: head, Via: via, Summary: summary, ReadFiles: files.ReadFiles, WrittenFiles: files.WrittenFiles, PreviousHeadLen: prevHeadLen,
	}
	run := session.CompactionRun{
		ID: fmt.Sprintf("cmp-%d", now.UnixNano()), At: now.UnixMilli(), AfterSeq: afterSeq,
		AfterStamp: history[keep-1].Timestamp, Manual: opt.Manual, Note: strings.TrimSpace(opt.Note),
		Status: "done", Via: via, BeforeMsgs: len(effective), AfterMsgs: len(head) + (len(history) - keep),
	}
	nextRec := rec
	nextRec.Compactions = append(slices.Clone(rec.Compactions), entry)
	nextRec.Runs = append(slices.Clone(rec.Runs), run)
	nextRec.Withheld = nil
	viewsChanged := false
	if len(sug.Views) > 0 {
		merged := make(map[string][]string, len(rec.Views)+len(sug.Views))
		for k, v := range rec.Views {
			merged[k] = slices.Clone(v)
		}
		for k, v := range sug.Views {
			merged[k] = slices.Clone(v)
		}
		nextRec.Views, nextRec.ViewsAt, viewsChanged = merged, now.UnixMilli(), true
	}
	return compaction.CompactResult{Compacted: true, ViewsChanged: viewsChanged, Entry: entry, Run: run, Record: nextRec}, true
}
