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
	a.recordStepSpend(ctx, sessionID, spendProvider, spendModel, pricing, reply, 0, 0, 0, 0)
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

// CompactSession 手动、自动或空闲触发一次会话上下文压缩，复用主对话冻结前缀命中热缓存并原子追加持久化结果。
func (a *Agent) CompactSession(
	ctx context.Context,
	model Model,
	sessionID string,
	windowTokens int,
	manual, idleOnly bool,
	note string,
	lastReqAt time.Time,
	onCompaction func(session.CompactionRun),
) (compaction.CompactResult, error) {
	if a.store == nil || sessionID == "" {
		return compaction.CompactResult{}, nil
	}
	records, err := a.store.Records(ctx, sessionID)
	if err != nil {
		return compaction.CompactResult{}, err
	}
	history := make([]llm.Message, len(records))
	recordSeqs := make([]int, len(records))
	for i, r := range records {
		history[i] = r.Message
		recordSeqs[i] = r.Seq
	}
	rec, err := a.store.Context(ctx, sessionID)
	if err != nil {
		return compaction.CompactResult{}, err
	}
	baseCompactions := len(rec.Compactions)
	var baseLastAt int64
	if baseCompactions > 0 {
		baseLastAt = rec.Compactions[baseCompactions-1].At
	}
	sumFn, forkFn := a.buildCompactionSummarizers(model, sessionID, history, rec)

	res, err := compaction.Compact(ctx, compaction.CompactRequest{
		SessionID:     sessionID,
		Manual:        manual,
		IdleOnly:      idleOnly,
		Note:          note,
		WindowTokens:  windowTokens,
		LastRequestAt: lastReqAt,
		Now:           time.Now(),
		Messages:      history,
		RecordSeqs:    recordSeqs,
		Record:        rec,
		Summarize:     sumFn,
		ForkSummarize: forkFn,
		Artifacts:     a.artifactStore(),
	})
	if err != nil || !res.Compacted {
		return res, err
	}
	if ctx.Err() != nil {
		return compaction.CompactResult{}, ctx.Err()
	}
	if err := a.persistCompactionResult(ctx, sessionID, history, baseCompactions, baseLastAt, &res); err != nil {
		return compaction.CompactResult{}, err
	}
	if lc := a.turnLifecycle(); lc.OnCompacted != nil {
		lc.OnCompacted(sessionID)
	}
	if onCompaction != nil {
		onCompaction(res.Run)
	}
	return res, nil
}

// buildCompactionSummarizers 构造 L2 独立总结器与 L1 热缓存分叉总结器（复用冻结 System/Tools 与已投影前缀以命中 Prompt Cache）。
func (a *Agent) buildCompactionSummarizers(model Model, sessionID string, rawHistory []llm.Message, rec session.ContextRecord) (compaction.Summarizer, compaction.ForkSummarizer) {
	if model == nil {
		return nil, nil
	}
	sumFn := func(sctx context.Context, system string, msgs []llm.Message, maxTok int) (string, error) {
		return callCompactionModel(sctx, model, sessionID, system, nil, msgs, maxTok)
	}
	var forkFn compaction.ForkSummarizer
	if _, isRich := model.(RichModel); isRich && len(rec.Prompt) > 0 {
		var fp prompt.FrozenPrompt
		if uErr := json.Unmarshal(rec.Prompt, &fp); uErr == nil && fp.Head > 0 {
			frozenSystem := prompt.JoinSections(fp.Sections)
			frozenTools := fp.Tools
			eff := compaction.DropUneventful(compaction.EffectiveMessages(rawHistory, rec))
			// 只读前缀投影传 nil ArtifactStore，仅复用已有 rec.Views 而不产生孤儿 artifact 文件。
			pruned, _, _ := compaction.PruneOldResults(eff, nil, sessionID, rec.Views)
			pruned = compaction.ApplyWithheld(pruned, rec.Withheld)
			_, prefixMsgs := prompt.Prepare(&fp, pruned)
			prefixMsgs = prompt.WithEnvironmentDate(prefixMsgs, time.Now())
			forkFn = func(sctx context.Context, appendPrompt string, maxTok int) (string, error) {
				reqMsgs := make([]llm.Message, 0, len(prefixMsgs)+1)
				reqMsgs = append(reqMsgs, prefixMsgs...)
				reqMsgs = append(reqMsgs, llm.Message{
					Role: llm.RoleUser,
					Content: []llm.Content{{
						Type: "text",
						Text: "[COMPACTION TASK — DO NOT call any tools and DO NOT answer any pending user request above. Output ONLY the 6-section markdown summary.]\n\n" +
							compaction.SummaryPromptSystem + "\n\n" + appendPrompt,
					}},
					Timestamp: time.Now().UnixMilli(),
					Synthetic: true,
				})
				return callCompactionModel(sctx, model, sessionID, frozenSystem, frozenTools, reqMsgs, maxTok)
			}
		}
	}
	return sumFn, forkFn
}

func callCompactionModel(ctx context.Context, model Model, sessionID, system string, tools []llm.ToolDefinition, msgs []llm.Message, maxTok int) (string, error) {
	var (
		out llm.Message
		err error
	)
	if rich, ok := model.(RichModel); ok {
		noRetry := llm.NoRetryPolicy()
		out, err = rich.StreamWithOptions(ctx, msgs, llm.StreamOptions{
			System:    system,
			Tools:     tools,
			Thinking:  llm.ThinkingOff,
			MaxTokens: maxTok,
			Retry:     &noRetry,
			SessionID: sessionID,
		}, llm.StreamCallbacks{})
	} else {
		out, err = model.Stream(ctx, msgs, func(string) {})
	}
	if err != nil {
		return "", err
	}
	if len(out.ToolUses()) > 0 {
		return "", fmt.Errorf("compaction model attempted tool calls instead of summary")
	}
	if out.StopReason != "" && out.StopReason != llm.StopDone {
		return "", fmt.Errorf("compaction summary incomplete (stop_reason=%s)", out.StopReason)
	}
	text := strings.TrimSpace(out.Text())
	if text == "" {
		return "", fmt.Errorf("compaction model returned empty summary")
	}
	return text, nil
}

func (a *Agent) persistCompactionResult(ctx context.Context, sessionID string, history []llm.Message, baseCompactions int, baseLastAt int64, res *compaction.CompactResult) error {
	eff := compaction.EffectiveMessages(history, res.Record)
	est := compaction.EstimateContext(compaction.BreakdownInput{Messages: eff, Now: time.Now()})
	if res.Record.Estimate != nil {
		est.SystemPrompt = res.Record.Estimate.SystemPrompt
		est.Conventions = res.Record.Estimate.Conventions
		est.Memory = res.Record.Estimate.Memory
		est.Tools = res.Record.Estimate.Tools
		est.MCPTools = res.Record.Estimate.MCPTools
		est.Skills = res.Record.Estimate.Skills
		est.MemoryFiles = res.Record.Estimate.MemoryFiles
	}
	est.Compacted = true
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
	return nil
}

// tryRecoverContextOverflow 在遇到模型上下文超长/请求过大错误时执行两级恢复：
// L1 临时收起大段老工具输出重跑；L2 撤销收起并执行紧急压缩重跑。返回 true 前会清草稿并回调 OnReset 供原位重试。
func (a *Agent) tryRecoverContextOverflow(
	ctx context.Context,
	model Model,
	req TurnRequest,
	cb TurnCallbacks,
	history []llm.Message,
	ctxRec *session.ContextRecord,
	lastReqAt time.Time,
	modelErr error,
	stage *int,
) bool {
	if modelErr == nil || ctx.Err() != nil || !compaction.IsContextOverflowError(modelErr) || *stage >= 2 {
		return false
	}
	resetStep := func() {
		if a.store != nil && req.SessionID != "" {
			// 重试前清理草稿失败不阻断原位重试，后续流式草稿会覆盖。
			_ = a.store.DropDraft(context.WithoutCancel(ctx), req.SessionID)
		}
		if cb.OnReset != nil {
			cb.OnReset()
		}
	}
	if *stage == 0 {
		if added := compaction.PickWithholdCandidates(history, ctxRec.Withheld); len(added) > 0 && a.store != nil {
			ctxRec.Withheld = append(ctxRec.Withheld, added...)
			nextWithheld := append([]string(nil), ctxRec.Withheld...)
			// 临时收起列表仅用于应急降载，落盘失败仍可继续尝试 L2。
			_ = a.store.UpdateContext(context.WithoutCancel(ctx), req.SessionID, func(cur *session.ContextRecord) {
				cur.Withheld = nextWithheld
			})
			*stage = 1
			resetStep()
			return true
		}
	}
	if a.store != nil && len(ctxRec.Withheld) > 0 {
		ctxRec.Withheld = nil
		// 回退 L1 收起标记，后续 L2 压缩成功会统一清空 Withheld。
		_ = a.store.UpdateContext(context.WithoutCancel(ctx), req.SessionID, func(cur *session.ContextRecord) {
			cur.Withheld = nil
		})
	}
	*stage = 2
	// 上下文已报超长时跳过必然再超窗的 L1 热缓存分叉，传零值 lastReqAt 直接进入 L2 独立分段压缩。
	cRes, cErr := a.CompactSession(ctx, model, req.SessionID, req.WindowTokens, false, false, "", time.Time{}, cb.OnCompaction)
	if cErr == nil && cRes.Compacted {
		if cRes.Record.Estimate != nil && cb.OnContextEstimate != nil {
			cb.OnContextEstimate(*cRes.Record.Estimate)
		}
		resetStep()
		return true
	}
	return false
}
