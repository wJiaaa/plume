// memory_summarizer.go 实现空闲 5 分钟后台自动脱敏总结引擎：
// 监测项目空闲满 5 分钟，筛选 12h–30d 内同主仓（含 worktree）已结束会话，每日每项目最多 1 次，
// 严格剔除工具结果并经 redact.Text 全量脱敏，截断/超长时保留旧 MEMORY.md 不冲毁，
// 仅在真实有新写入变更时落盘并触发完成提示回调。
package memory

import (
	"context"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"plume/internal/infra/redact"
)

// SummarizeRunOutcome 记录单次空闲自动总结检查的执行结论，便于日志观测与单测断言。
type SummarizeRunOutcome struct {
	Triggered        bool
	Updated          bool
	SkippedReason    string
	CanonicalProject string
	SessionCount     int
	Notice           *UpdateNotice
}

// IdleAutoSummarizer 协调项目空闲监测、会话筛选、脱敏摘要生成与 MEMORY.md 安全写回。
type IdleAutoSummarizer struct {
	mu             sync.Mutex
	store          *Store
	sessions       SessionSource
	summarizer     Summarizer
	clock          Clock
	onUpdated      func(UpdateNotice)
	activeSessions map[string]string // sessionID -> canonicalProject
	recentProject  string
	lastActivityAt time.Time
	runningSummary bool
}

// AutoSummarizerOptions 配置后台自动总结引擎的依赖项。
type AutoSummarizerOptions struct {
	Store      *Store
	Sessions   SessionSource
	Summarizer Summarizer
	Clock      Clock
	OnUpdated  func(UpdateNotice)
}

// NewIdleAutoSummarizer 创建空闲 5 分钟自动总结引擎实例。
func NewIdleAutoSummarizer(opts AutoSummarizerOptions) *IdleAutoSummarizer {
	clk := opts.Clock
	if clk == nil {
		if opts.Store != nil && opts.Store.clock != nil {
			clk = opts.Store.clock
		} else {
			clk = time.Now
		}
	}
	return &IdleAutoSummarizer{
		store:          opts.Store,
		sessions:       opts.Sessions,
		summarizer:     opts.Summarizer,
		clock:          clk,
		onUpdated:      opts.OnUpdated,
		activeSessions: make(map[string]string),
	}
}

// MarkSessionActive 标记某会话正在指定工作目录中活跃运行（自动归属主仓并重置空闲计时）。
func (a *IdleAutoSummarizer) MarkSessionActive(sessionID, cwd string) {
	canonical := ResolveCanonicalProject(cwd)
	a.mu.Lock()
	defer a.mu.Unlock()
	if sessionID != "" {
		a.activeSessions[sessionID] = canonical
	}
	if canonical != "" {
		a.recentProject = canonical
	}
	a.lastActivityAt = a.clock()
}

// MarkSessionIdle 标记某会话本轮结束转为闲置，并记录最近使用的项目与结束时间点。
func (a *IdleAutoSummarizer) MarkSessionIdle(sessionID, cwd string) {
	canonical := ResolveCanonicalProject(cwd)
	a.mu.Lock()
	defer a.mu.Unlock()
	if sessionID != "" {
		if prev, ok := a.activeSessions[sessionID]; ok && canonical == "" {
			canonical = prev
		}
		delete(a.activeSessions, sessionID)
	}
	if canonical != "" {
		a.recentProject = canonical
	}
	a.lastActivityAt = a.clock()
}

// RunLoop 启动受 ctx 控制的后台轮询协程（使用 time.Ticker 避免裸 time.Sleep），退出时零泄漏。
func (a *IdleAutoSummarizer) RunLoop(ctx context.Context, interval time.Duration) {
	if interval <= 0 {
		interval = time.Minute
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			_, _ = a.TickOnce(ctx) // 后台定时任务单次失败不影响后续周期继续重试。
		}
	}
}

// TickOnce 执行一次确定性的空闲检查与自动总结（若满足 5 分钟空闲、开关开启、每日未总结与窗口会话条件）。
func (a *IdleAutoSummarizer) TickOnce(ctx context.Context) (SummarizeRunOutcome, error) {
	if a.store == nil {
		return SummarizeRunOutcome{SkippedReason: "store_missing"}, nil
	}
	cfg, err := a.store.Settings()
	if err != nil {
		return SummarizeRunOutcome{SkippedReason: "settings_error"}, err
	}
	if !cfg.ProjectEnabled || !cfg.AutoSummarizeEnabled {
		return SummarizeRunOutcome{SkippedReason: "disabled"}, nil
	}

	now := a.clock()
	a.mu.Lock()
	if a.runningSummary {
		a.mu.Unlock()
		return SummarizeRunOutcome{SkippedReason: "in_flight"}, nil
	}
	if len(a.activeSessions) > 0 {
		a.mu.Unlock()
		return SummarizeRunOutcome{SkippedReason: "sessions_active"}, nil
	}
	project := a.recentProject
	lastAct := a.lastActivityAt
	if project == "" || lastAct.IsZero() {
		a.mu.Unlock()
		return SummarizeRunOutcome{SkippedReason: "no_recent_project"}, nil
	}
	if now.Sub(lastAct) < IdleThreshold {
		a.mu.Unlock()
		return SummarizeRunOutcome{SkippedReason: "not_idle_enough", CanonicalProject: project}, nil
	}
	a.runningSummary = true
	a.mu.Unlock()

	defer func() {
		a.mu.Lock()
		a.runningSummary = false
		a.mu.Unlock()
	}()

	return a.summarizeProject(ctx, cfg, project, now)
}

func (a *IdleAutoSummarizer) summarizeProject(ctx context.Context, cfg Settings, canonicalProject string, now time.Time) (SummarizeRunOutcome, error) {
	if a.summarizer == nil {
		return SummarizeRunOutcome{SkippedReason: "summarizer_missing", CanonicalProject: canonicalProject}, ErrSummarizerMissing
	}
	if a.sessions == nil {
		return SummarizeRunOutcome{SkippedReason: "sessions_missing", CanonicalProject: canonicalProject}, nil
	}

	_, dir, err := a.store.ProjectDir(canonicalProject)
	if err != nil {
		return SummarizeRunOutcome{SkippedReason: "invalid_project"}, err
	}
	metaPath := filepath.Join(dir, projectMetaName)
	summaryPath := filepath.Join(dir, summaryFileName)
	learnedPath := filepath.Join(dir, learnedFileName)

	a.store.mu.Lock()
	meta, metaErr := readProjectMetaFile(metaPath)
	existingSummary, sumErr := readOptionalText(summaryPath)
	existingLearned, learnErr := readOptionalText(learnedPath)
	a.store.mu.Unlock()
	if metaErr != nil {
		return SummarizeRunOutcome{CanonicalProject: canonicalProject}, metaErr
	}
	if sumErr != nil {
		return SummarizeRunOutcome{CanonicalProject: canonicalProject}, sumErr
	}
	if learnErr != nil {
		return SummarizeRunOutcome{CanonicalProject: canonicalProject}, learnErr
	}

	today := now.In(time.Local).Format("2006-01-02")
	if meta.LastSummarizedDay == today {
		return SummarizeRunOutcome{SkippedReason: "already_summarized_today", CanonicalProject: canonicalProject}, nil
	}

	allSessions, err := a.sessions.ListEndedSessions(ctx)
	if err != nil {
		return SummarizeRunOutcome{CanonicalProject: canonicalProject}, err
	}
	eligible, latestSessionID := selectEligibleSessions(allSessions, canonicalProject, meta.SummarizedSessionIDs, now)
	if len(eligible) == 0 {
		return SummarizeRunOutcome{SkippedReason: "no_eligible_sessions", CanonicalProject: canonicalProject}, nil
	}

	transcripts := ExtractSanitizedTranscript(eligible, MaxSummaryInputChars)
	if strings.TrimSpace(transcripts) == "" {
		return SummarizeRunOutcome{SkippedReason: "empty_transcripts", CanonicalProject: canonicalProject}, nil
	}

	sessionIDs := make([]string, len(eligible))
	for i, sess := range eligible {
		sessionIDs[i] = sess.ID
	}
	res, err := a.summarizer.Summarize(ctx, SummarizeRequest{
		CanonicalProject: canonicalProject,
		Model:            cfg.SummarizeModel,
		ExistingMemory:   strings.TrimSpace(existingSummary),
		LearnedMemory:    strings.TrimSpace(existingLearned),
		Transcripts:      transcripts,
		SessionIDs:       sessionIDs,
	})
	if err != nil {
		return SummarizeRunOutcome{Triggered: true, SkippedReason: "summarizer_error", CanonicalProject: canonicalProject, SessionCount: len(eligible)}, err
	}

	// 非完整回复（截断或中断）或空输出：严格保留旧 MEMORY.md，不覆写也不发通知。
	if res.Truncated || res.Incomplete || strings.TrimSpace(res.Content) == "" {
		return SummarizeRunOutcome{
			Triggered:        true,
			Updated:          false,
			SkippedReason:    "incomplete_or_truncated",
			CanonicalProject: canonicalProject,
			SessionCount:     len(eligible),
		}, nil
	}

	sanitizedIncoming := strings.TrimSpace(redact.Text(res.Content))
	merged, trimmed := mergeBoundedMemory(strings.TrimSpace(existingSummary), sanitizedIncoming, MaxMemoryFileBytes)
	if normalizeMemoryText(merged) == normalizeMemoryText(existingSummary) {
		return SummarizeRunOutcome{
			Triggered:        true,
			Updated:          false,
			SkippedReason:    "no_effective_change",
			CanonicalProject: canonicalProject,
			SessionCount:     len(eligible),
		}, nil
	}

	// 写入新 MEMORY.md 并记录当日已总结状态（不解除进行中会话的冻结快照）。
	a.store.mu.Lock()
	writeErr := atomicWriteFile(summaryPath, []byte(merged+"\n"), 0o600)
	if writeErr == nil {
		meta.CanonicalPath = canonicalProject
		meta.LastSummarizedDay = today
		meta.LastSummarizedAt = now.UnixMilli()
		meta.SummarizedSessionIDs = appendUniqueStrings(meta.SummarizedSessionIDs, sessionIDs)
		writeErr = writeProjectMetaFile(metaPath, meta)
	}
	a.store.mu.Unlock()
	if writeErr != nil {
		return SummarizeRunOutcome{Triggered: true, CanonicalProject: canonicalProject, SessionCount: len(eligible)}, writeErr
	}

	notice := UpdateNotice{
		CanonicalProject: canonicalProject,
		SummaryPath:      summaryPath,
		LatestSessionID:  latestSessionID,
		SummarizedCount:  len(eligible),
		WrittenAt:        now,
		Trimmed:          trimmed,
	}
	if a.onUpdated != nil {
		a.onUpdated(notice)
	}
	return SummarizeRunOutcome{
		Triggered:        true,
		Updated:          true,
		CanonicalProject: canonicalProject,
		SessionCount:     len(eligible),
		Notice:           &notice,
	}, nil
}
