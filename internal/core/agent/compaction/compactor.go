// compactor.go 编排上下文视图构建（有效窗口切片）与四级降级压缩（L1 热缓存分叉 / L2 独立分段 / L3 本地整理 / L4 丢弃）。
package compaction

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"plume/internal/core/agent/workflow"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/core/workspace/resources"
	"plume/internal/core/workspace/scratch"
)

const (
	// HotCacheWindow 热缓存有效窗口（4.5 分钟内走 L1 分叉总结复用前缀缓存）。
	HotCacheWindow = 270 * time.Second
	// IndependentChunkTokens L2 独立总结每个分段的目标估算 token 上限。
	IndependentChunkTokens = 28_000
	// IndependentMaxChunks L2 最多分段遍数。
	IndependentMaxChunks = 4
)

// Summarizer 是用于 L1/L2 压缩总结的抽象模型调用函数。
type Summarizer func(ctx context.Context, system string, messages []llm.Message, maxTokens int) (string, error)

type abortError struct {
	err error
}

func (e abortError) Error() string { return e.err.Error() }
func (e abortError) Unwrap() error { return e.err }

// Abort 标记不可降级的中止错误（如发包门禁拒绝或存储损坏），阻止压缩回退至 L2/L3/L4。
func Abort(err error) error {
	if err == nil {
		return nil
	}
	return abortError{err: err}
}

// IsAbort 报告 err 是否为禁止降级至 L2/L3/L4 的中止错误。
func IsAbort(err error) bool {
	var target abortError
	return errors.As(err, &target)
}

// ForkSummarizer 是 L1 热缓存分叉总结函数：复用主对话冻结 System/Tools 与已投影前缀，仅在末尾追加总结请求。
type ForkSummarizer func(ctx context.Context, appendPrompt string, maxTokens int) (string, error)

// CompactRequest 描述一次上下文压缩请求（自动、手动 /compact、空闲 L1 或应急恢复）。
type CompactRequest struct {
	SessionID      string
	Manual         bool
	IdleOnly       bool // 为真时仅尝试 L1 热缓存分叉，失败直接撤回不降级。
	Note           string
	WindowTokens   int
	PricingTiers   []llm.PricingTier
	HotCacheWindow time.Duration // 可选：覆盖默认 4.5 分钟热缓存窗口（如 DeepSeek 1 小时）；<=0 时使用 HotCacheWindow 常量。
	LastRequestAt  time.Time
	Now            time.Time
	Messages       []llm.Message
	RecordSeqs     []int // 可选：与 Messages 一一对应的数据库真实 Record.Seq，供 CompactionRun.AfterSeq 精确定位。
	Record         session.ContextRecord
	Summarize      Summarizer
	ForkSummarize  ForkSummarizer
	Artifacts      *scratch.ArtifactStore
	OnProgress     func(ProgressEvent)
}

// CompactResult 返回压缩产物、更新后的 ContextRecord 以及本次执行记录。
type CompactResult struct {
	Compacted    bool
	ViewsChanged bool
	Entry        session.CompactionEntry
	Run          session.CompactionRun
	Record       session.ContextRecord
}

// activeCompaction 返回当前在 raw 上仍然有效的最新一条压缩记录；若因截断或时间戳不匹配失效则返回 false。
func activeCompaction(raw []llm.Message, rec session.ContextRecord) (session.CompactionEntry, bool) {
	if len(rec.Compactions) == 0 {
		return session.CompactionEntry{}, false
	}
	latest := rec.Compactions[len(rec.Compactions)-1]
	if latest.KeptFrom < 0 || latest.KeptFrom > len(raw) {
		return session.CompactionEntry{}, false
	}
	if latest.KeptFrom < len(raw) && latest.KeptStamp > 0 && raw[latest.KeptFrom].Timestamp != latest.KeptStamp {
		return session.CompactionEntry{}, false
	}
	return latest, true
}

// EffectiveMessages 根据历史已生效的压缩边界将原始消息切片投影为发往模型的有效窗口视图；
// 若保留尾部已产生新的 todo_write 更新，自动剥离压缩头中过期的 <todo-list> 避免新旧冲突。
func EffectiveMessages(raw []llm.Message, rec session.ContextRecord) []llm.Message {
	latest, ok := activeCompaction(raw, rec)
	if !ok {
		return raw
	}
	tail := raw[latest.KeptFrom:]
	stripOldTodo := workflow.HasTailTodoUpdate(tail)
	out := make([]llm.Message, 0, len(latest.Head)+len(tail))
	for i, hm := range latest.Head {
		if i == 0 && stripOldTodo {
			cp := hm
			cp.Content = append([]llm.Content(nil), hm.Content...)
			for j := range cp.Content {
				if cp.Content[j].Type == "text" {
					cp.Content[j].Text = workflow.StripTodoBlock(cp.Content[j].Text)
				}
			}
			out = append(out, cp)
			continue
		}
		out = append(out, hm)
	}
	out = append(out, tail...)
	return out
}

// Compact 执行一次完整的上下文压缩：计算切分边界、尝试四级降级总结并更新 ContextRecord。
func Compact(ctx context.Context, req CompactRequest) (CompactResult, error) {
	now := req.Now
	if now.IsZero() {
		now = time.Now()
	}
	budget := ComputeBudgetWithTiers(req.WindowTokens, req.PricingTiers)
	effective := EffectiveMessages(req.Messages, req.Record)

	// 先确定上一次仍然有效的历史压缩头长度，防止切分点卡死在旧压缩头边界或二次压缩丢失历史文件清单。
	prevHeadLen := 0
	prevKeptFrom := 0
	var prevEntry *session.CompactionEntry
	if last, ok := activeCompaction(req.Messages, req.Record); ok {
		prevHeadLen = len(last.Head)
		prevKeptFrom = last.KeptFrom
		cp := last
		prevEntry = &cp
	}
	splitEff := ChooseSplitIndexAfter(effective, budget.KeepTailBudget, max(1, prevHeadLen))
	if splitEff <= prevHeadLen {
		return CompactResult{Compacted: false, Record: req.Record}, nil
	}
	keptFrom := prevKeptFrom + (splitEff - prevHeadLen)
	if keptFrom <= prevKeptFrom || keptFrom <= 0 || keptFrom >= len(req.Messages) {
		return CompactResult{Compacted: false, Record: req.Record}, nil
	}

	retired := effective[:splitEff]
	files := ExtractTouchedFiles(retired)
	if prevEntry != nil {
		files = mergePriorTouchedFiles(files, prevEntry.ReadFiles, prevEntry.WrittenFiles)
	}
	if !workflow.HasTailTodoUpdate(req.Messages[keptFrom:]) {
		if todos := workflow.LatestTodoList(retired); workflow.HasOpenTodos(todos) {
			files.TodoBlock = workflow.FormatTodoBlock(todos)
		}
	}
	var approvedPlanRaw json.RawMessage
	if !workflow.HasTailApprovedPlan(req.Messages[keptFrom:]) {
		plan, ok := workflow.ExtractLastApprovedPlan(retired)
		if !ok && prevEntry != nil {
			plan, ok = workflow.ParseApprovedPlanMetadata(prevEntry.ApprovedPlan)
		}
		if ok {
			files.ApprovedPlanBlock = workflow.FormatApprovedPlanBlock(plan)
			if raw, mErr := json.Marshal(plan); mErr == nil {
				approvedPlanRaw = raw
			}
		}
	}
	beforeCount := len(effective)

	summary, via, err := summarizeWithFallback(ctx, req, retired, files, now)
	if err != nil {
		return CompactResult{Compacted: false, Record: req.Record}, err
	}
	if via != "dropped" && via != "fallback" {
		priorSummary, _ := extractPriorTaskContext(retired)
		summary = FinalizeSummary(summary, priorSummary, retired)
	}

	nextRole := req.Messages[keptFrom].Role
	summaryText := resources.EscapeBoundaryText(summary)
	if via == "dropped" {
		// L4 极端降级：不附加长摘要，仅放一条极简边界声明。
		summaryText = "## Goal\n- Earlier messages dropped to fit model context window."
	} else {
		latestReq, earlierReqs := ExtractUserRequests(retired)
		files.LatestUserRequest = resources.EscapeBoundaryText(latestReq)
		if len(earlierReqs) > 0 {
			escapedReqs := make([]string, len(earlierReqs))
			for i, r := range earlierReqs {
				escapedReqs[i] = resources.EscapeBoundaryText(r)
			}
			files.EarlierRequests = escapedReqs
		}
	}
	head := BuildCompactedHeadForNext(summaryText, resources.EscapeBoundaryText(req.Note), files, now, nextRole)
	afterSeq := keptFrom - 1
	if keptFrom-1 < len(req.RecordSeqs) {
		afterSeq = req.RecordSeqs[keptFrom-1]
	}

	entry := session.CompactionEntry{
		At:              now.UnixMilli(),
		KeptFrom:        keptFrom,
		KeptStamp:       req.Messages[keptFrom].Timestamp,
		RetiredCount:    len(retired),
		Head:            head,
		Via:             via,
		Summary:         summary,
		ReadFiles:       files.ReadFiles,
		WrittenFiles:    files.WrittenFiles,
		PreviousHeadLen: prevHeadLen,
		ApprovedPlan:    approvedPlanRaw,
	}
	afterCount := len(head) + (len(req.Messages) - keptFrom)
	run := session.CompactionRun{
		ID:         fmt.Sprintf("cmp-%d", now.UnixNano()),
		At:         now.UnixMilli(),
		AfterSeq:   afterSeq,
		AfterStamp: req.Messages[keptFrom-1].Timestamp,
		Manual:     req.Manual,
		Note:       strings.TrimSpace(req.Note),
		Status:     "done",
		Via:        via,
		BeforeMsgs: beforeCount,
		AfterMsgs:  afterCount,
	}

	// 剪枝收敛回压缩阶段：仅对压缩后保留的尾部消息执行四类定向剪枝并按需落盘 artifact://（被摘要替换的前段绝不落盘）。
	nextViews, viewsChanged := PruneForCompaction(req.Messages[keptFrom:], req.Artifacts, req.SessionID, req.Record.Views)

	nextRec := req.Record
	nextRec.Compactions = append(append([]session.CompactionEntry(nil), req.Record.Compactions...), entry)
	nextRec.Runs = append(append([]session.CompactionRun(nil), req.Record.Runs...), run)
	// 压缩后清空已过期的临时收起列表，重新从干净窗口出发。
	nextRec.Withheld = nil
	if viewsChanged {
		nextRec.Views = nextViews
		nextRec.ViewsAt = now.UnixMilli()
	}

	return CompactResult{
		Compacted:    true,
		ViewsChanged: viewsChanged,
		Entry:        entry,
		Run:          run,
		Record:       nextRec,
	}, nil
}

func summarizeWithFallback(ctx context.Context, req CompactRequest, retired []llm.Message, files FileTouchSummary, now time.Time) (string, string, error) {
	hotWindow := req.HotCacheWindow
	if hotWindow <= 0 {
		hotWindow = HotCacheWindow
	}
	hot := !req.LastRequestAt.IsZero() && now.Sub(req.LastRequestAt) <= hotWindow
	hasModel := req.ForkSummarize != nil || req.Summarize != nil
	// 空闲压缩严格仅走热缓存 L1：无模型或已过期立刻撤回，绝不静默降级覆盖上下文。
	if req.IdleOnly && (!hasModel || !hot) {
		return "", "", context.Canceled
	}

	// L1：热缓存 4.5 分钟内优先通过 ForkSummarize 复用主对话冻结 System/Tools/前缀命中 Prompt Cache。
	if hasModel && hot {
		promptText := buildSummaryRequestText(req.Note)
		if checklist := FormatIdentifierChecklist(retired); checklist != "" {
			promptText += "\n\n" + checklist
		}
		var (
			text string
			err  error
		)
		if req.ForkSummarize != nil {
			text, err = req.ForkSummarize(ctx, promptText, 2048)
		} else {
			forkMsgs := make([]llm.Message, 0, len(retired)+1)
			forkMsgs = append(forkMsgs, retired...)
			forkMsgs = append(forkMsgs, llm.Message{
				Role:      llm.RoleUser,
				Content:   []llm.Content{{Type: "text", Text: promptText}},
				Timestamp: now.UnixMilli(),
				Synthetic: true,
			})
			text, err = req.Summarize(ctx, SummaryPromptSystem, forkMsgs, 2048)
		}
		if err == nil && strings.TrimSpace(text) != "" {
			return strings.TrimSpace(text), "fork", nil
		}
		if IsAbort(err) {
			// 因为门禁拒绝（如并发隐私撤销）或上下文损坏不可通过降级规避，所以严禁回退至 L2/L3/L4。
			return "", "", err
		}
		if req.IdleOnly {
			// 空闲压缩仅跑 L1；调用失败或被抢占取消直接撤回不降级。
			return "", "", context.Canceled
		}
		errMsg := ""
		if err != nil {
			errMsg = err.Error()
		}
		if req.Summarize != nil && ctx.Err() == nil {
			emitProgress(req.OnProgress, ProgressEvent{
				SessionID: req.SessionID,
				Stage:     ProgressRetrying,
				Manual:    req.Manual,
				IdleOnly:  req.IdleOnly,
				Via:       "independent",
				Reason:    "fork_failed",
				Attempt:   2,
				Error:     errMsg,
			})
		}
	}

	// L2：独立分段总结（最多 4 遍滚动合并），绕开超长单次请求失败。
	if req.Summarize != nil && !req.IdleOnly && ctx.Err() == nil {
		text, ok, abortErr := summarizeIndependentChunked(ctx, req.Summarize, retired, req.Note, now)
		if abortErr != nil {
			return "", "", abortErr
		}
		if ok {
			return text, "independent", nil
		}
	}

	if ctx.Err() != nil {
		return "", "", ctx.Err()
	}

	// L3：本地机械整理（无模型依赖，提取首尾诉求、已改/已读文件与保留重点）。
	emitProgress(req.OnProgress, ProgressEvent{
		SessionID: req.SessionID,
		Stage:     ProgressFallbackLocal,
		Manual:    req.Manual,
		IdleOnly:  req.IdleOnly,
		Via:       "fallback",
		Reason:    "model_summary_unavailable",
	})
	mech := BuildMechanicalFallbackSummary(retired, files, req.Note)
	if strings.TrimSpace(mech) != "" {
		return mech, "fallback", nil
	}
	// L4：极端兜底直接按条丢弃。
	return "", "dropped", nil
}

func summarizeIndependentChunked(ctx context.Context, sumFn Summarizer, retired []llm.Message, note string, now time.Time) (string, bool, error) {
	runningSummary, body := extractPriorTaskContext(retired)
	chunks := splitMessagesIntoChunks(body, IndependentChunkTokens, IndependentMaxChunks)
	if len(chunks) == 0 {
		return runningSummary, runningSummary != "", nil
	}
	for i, ch := range chunks {
		if ctx.Err() != nil {
			return "", false, nil
		}
		prompt := formatChunkSummaryPrompt(runningSummary, ch, i, len(chunks), note)
		out, err := sumFn(ctx, SummaryPromptSystem, []llm.Message{{
			Role:      llm.RoleUser,
			Content:   []llm.Content{{Type: "text", Text: prompt}},
			Timestamp: now.UnixMilli(),
		}}, 2048)
		if IsAbort(err) {
			return "", false, err
		}
		if err != nil || strings.TrimSpace(out) == "" {
			return "", false, nil
		}
		runningSummary = FinalizeSummary(out, runningSummary, ch)
	}
	return runningSummary, runningSummary != "", nil
}
