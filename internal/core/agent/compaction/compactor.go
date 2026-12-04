// compactor.go 编排上下文视图构建（有效窗口切片）与四级降级压缩（L1 热缓存分叉 / L2 独立分段 / L3 本地整理 / L4 丢弃）。
package compaction

import (
	"context"
	"fmt"
	"strings"
	"time"

	"plume/internal/core/llm"
	"plume/internal/core/session"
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

// CompactRequest 描述一次上下文压缩请求（自动、手动 /compact、空闲 L1 或应急恢复）。
type CompactRequest struct {
	SessionID     string
	Manual        bool
	IdleOnly      bool // 为真时仅尝试 L1 热缓存分叉，失败直接撤回不降级。
	Note          string
	WindowTokens  int
	LastRequestAt time.Time
	Now           time.Time
	Messages      []llm.Message
	Record        session.ContextRecord
	Summarize     Summarizer
	Artifacts     *scratch.ArtifactStore
}

// CompactResult 返回压缩产物、更新后的 ContextRecord 以及本次执行记录。
type CompactResult struct {
	Compacted bool
	Entry     session.CompactionEntry
	Run       session.CompactionRun
	Record    session.ContextRecord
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

// EffectiveMessages 根据历史已生效的压缩边界将原始消息切片投影为发往模型的有效窗口视图。
func EffectiveMessages(raw []llm.Message, rec session.ContextRecord) []llm.Message {
	latest, ok := activeCompaction(raw, rec)
	if !ok {
		return raw
	}
	out := make([]llm.Message, 0, len(latest.Head)+(len(raw)-latest.KeptFrom))
	out = append(out, latest.Head...)
	out = append(out, raw[latest.KeptFrom:]...)
	return out
}

// Compact 执行一次完整的上下文压缩：计算切分边界、尝试四级降级总结并更新 ContextRecord。
func Compact(ctx context.Context, req CompactRequest) (CompactResult, error) {
	now := req.Now
	if now.IsZero() {
		now = time.Now()
	}
	budget := ComputeBudget(req.WindowTokens)
	effective := EffectiveMessages(req.Messages, req.Record)
	splitEff := ChooseSplitIndex(effective, budget.KeepTailBudget)
	if splitEff <= 0 {
		return CompactResult{Compacted: false, Record: req.Record}, nil
	}

	// 将有效视图中的切分点映射回原始消息列表的真实下标 keptFrom（仅采信仍然有效的历史边界）。
	prevHeadLen := 0
	prevKeptFrom := 0
	if last, ok := activeCompaction(req.Messages, req.Record); ok {
		prevHeadLen = len(last.Head)
		prevKeptFrom = last.KeptFrom
	}
	if splitEff <= prevHeadLen {
		// 切分点未越过上一轮压缩头，推进量为零，不原地重复压缩旧摘要。
		return CompactResult{Compacted: false, Record: req.Record}, nil
	}
	keptFrom := prevKeptFrom + (splitEff - prevHeadLen)
	if keptFrom <= prevKeptFrom || keptFrom <= 0 || keptFrom >= len(req.Messages) {
		return CompactResult{Compacted: false, Record: req.Record}, nil
	}

	retired := effective[:splitEff]
	files := ExtractTouchedFiles(retired)
	beforeCount := len(effective)

	summary, via, err := summarizeWithFallback(ctx, req, retired, files, now)
	if err != nil {
		return CompactResult{Compacted: false, Record: req.Record}, err
	}

	var head []llm.Message
	if via == "dropped" {
		// L4 极端降级：不附加长摘要，仅放一条极简边界声明。
		head = BuildCompactedHead("## Goal\n- Earlier messages dropped to fit model context window.", req.Note, files, now)
	} else {
		head = BuildCompactedHead(summary, req.Note, files, now)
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
	}
	afterCount := len(head) + (len(req.Messages) - keptFrom)
	run := session.CompactionRun{
		ID:         fmt.Sprintf("cmp-%d", now.UnixNano()),
		At:         now.UnixMilli(),
		AfterSeq:   keptFrom - 1,
		AfterStamp: req.Messages[keptFrom-1].Timestamp,
		Manual:     req.Manual,
		Note:       strings.TrimSpace(req.Note),
		Status:     "done",
		Via:        via,
		BeforeMsgs: beforeCount,
		AfterMsgs:  afterCount,
	}

	nextRec := req.Record
	nextRec.Compactions = append(append([]session.CompactionEntry(nil), req.Record.Compactions...), entry)
	nextRec.Runs = append(append([]session.CompactionRun(nil), req.Record.Runs...), run)
	// 压缩后清空已过期的临时收起列表，重新从干净窗口出发。
	nextRec.Withheld = nil

	return CompactResult{
		Compacted: true,
		Entry:     entry,
		Run:       run,
		Record:    nextRec,
	}, nil
}

func summarizeWithFallback(ctx context.Context, req CompactRequest, retired []llm.Message, files FileTouchSummary, now time.Time) (string, string, error) {
	hot := !req.LastRequestAt.IsZero() && now.Sub(req.LastRequestAt) <= HotCacheWindow
	// 空闲压缩严格仅走热缓存 L1：无模型或已过期立刻撤回，绝不静默降级覆盖上下文。
	if req.IdleOnly && (req.Summarize == nil || !hot) {
		return "", "", context.Canceled
	}

	// L1：热缓存 4.5 分钟内直接分叉复用前缀缓存做单次总结。
	if req.Summarize != nil && hot {
		if hot {
			promptText := buildSummaryRequestText(req.Note)
			forkMsgs := make([]llm.Message, 0, len(retired)+1)
			forkMsgs = append(forkMsgs, retired...)
			forkMsgs = append(forkMsgs, llm.Message{
				Role:      llm.RoleUser,
				Content:   []llm.Content{{Type: "text", Text: promptText}},
				Timestamp: now.UnixMilli(),
				Synthetic: true,
			})
			if text, err := req.Summarize(ctx, SummaryPromptSystem, forkMsgs, 2048); err == nil && strings.TrimSpace(text) != "" {
				return strings.TrimSpace(text), "fork", nil
			}
		}
		if req.IdleOnly {
			// 空闲压缩仅跑 L1；未命中热缓存或调用失败直接撤回不降级。
			return "", "", context.Canceled
		}
	}

	// L2：独立分段总结（最多 4 遍滚动合并），绕开超长单次请求失败。
	if req.Summarize != nil && !req.IdleOnly && ctx.Err() == nil {
		if text, ok := summarizeIndependentChunked(ctx, req.Summarize, retired, req.Note, now); ok {
			return text, "independent", nil
		}
	}

	if ctx.Err() != nil {
		return "", "", ctx.Err()
	}

	// L3：本地机械整理（无模型依赖，提取首尾诉求、已改/已读文件与保留重点）。
	mech := BuildMechanicalFallbackSummary(retired, files, req.Note)
	if strings.TrimSpace(mech) != "" {
		return mech, "fallback", nil
	}
	// L4：极端兜底直接按条丢弃。
	return "", "dropped", nil
}

func summarizeIndependentChunked(ctx context.Context, sumFn Summarizer, retired []llm.Message, note string, now time.Time) (string, bool) {
	chunks := splitMessagesIntoChunks(retired, IndependentChunkTokens, IndependentMaxChunks)
	runningSummary := ""
	for i, ch := range chunks {
		if ctx.Err() != nil {
			return "", false
		}
		var b strings.Builder
		if runningSummary != "" {
			b.WriteString("Existing rolling summary so far:\n")
			b.WriteString(runningSummary)
			b.WriteString("\n\nIntegrate the next conversation segment below into an updated 6-section summary:\n")
		} else {
			b.WriteString(fmt.Sprintf("Summarize segment %d/%d of the conversation below:\n", i+1, len(chunks)))
		}
		for _, m := range ch {
			if txt := strings.TrimSpace(m.Text()); txt != "" {
				b.WriteString(fmt.Sprintf("[%s]: %s\n", m.Role, truncateRunes(txt, 1200)))
			}
		}
		if strings.TrimSpace(note) != "" {
			b.WriteString("\nFocus especially on: " + strings.TrimSpace(note) + "\n")
		}
		out, err := sumFn(ctx, SummaryPromptSystem, []llm.Message{{
			Role:      llm.RoleUser,
			Content:   []llm.Content{{Type: "text", Text: b.String()}},
			Timestamp: now.UnixMilli(),
		}}, 2048)
		if err != nil || strings.TrimSpace(out) == "" {
			return "", false
		}
		runningSummary = strings.TrimSpace(out)
	}
	return runningSummary, runningSummary != ""
}

func splitMessagesIntoChunks(msgs []llm.Message, maxTokPerChunk, maxChunks int) [][]llm.Message {
	if len(msgs) == 0 {
		return nil
	}
	var chunks [][]llm.Message
	var cur []llm.Message
	curTok := 0
	for _, m := range msgs {
		t := EstimateMessageTokens(m)
		if len(cur) > 0 && curTok+t > maxTokPerChunk && len(chunks) < maxChunks-1 {
			chunks = append(chunks, cur)
			cur = nil
			curTok = 0
		}
		cur = append(cur, m)
		curTok += t
	}
	if len(cur) > 0 {
		chunks = append(chunks, cur)
	}
	return chunks
}

func buildSummaryRequestText(note string) string {
	base := "Compact the conversation above into the 6-section summary format so we can continue cleanly."
	if strings.TrimSpace(note) != "" {
		base += " Special focus requested by the user: " + strings.TrimSpace(note)
	}
	return base
}
