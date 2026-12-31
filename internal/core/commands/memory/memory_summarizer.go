// memory_summarizer.go 实现空闲 5 分钟后台自动脱敏总结引擎：
// 监测空闲满 5 分钟后，逐个检查用过的项目，筛选 12h–30d 内同主仓（含 worktree）已结束会话，每日每项目最多 1 次，
// 严格剔除工具结果并经 redact.Text 全量脱敏，截断/超长时保留旧 MEMORY.md 不冲毁，
// 仅在真实有新写入变更时落盘并触发完成提示回调。
package memory

import (
	"context"
	"log"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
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
	mu              sync.Mutex
	store           *Store
	sessions        SessionSource
	summarizer      Summarizer
	clock           Clock
	onUpdated       func(UpdateNotice)
	activeSessions  map[string]string // sessionID -> canonicalProject
	idleSessions    map[string]string // sessionID -> canonicalProject
	pendingSessions map[string]string // sessionID -> canonicalProject
	recentProject   string
	recentSessionID string
	lastActivityAt  time.Time
	runningSummary  bool
	checks          map[string]projectCheck // canonicalProject -> 最近一次检查的结论
}

// projectCheck 记住一个项目上次检查的结论，nextAt 之前不再查，避免空闲时每分钟重复调模型、重读会话。
type projectCheck struct {
	nextAt time.Time
	reason string
}

const (
	summaryRetryDelay   = time.Hour // 模型出错或回复不完整后隔多久再试
	summaryRecheckDelay = time.Hour // 没有到时间的会话时隔多久再看
)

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
		store:           opts.Store,
		sessions:        opts.Sessions,
		summarizer:      opts.Summarizer,
		clock:           clk,
		onUpdated:       opts.OnUpdated,
		activeSessions:  make(map[string]string),
		idleSessions:    make(map[string]string),
		pendingSessions: make(map[string]string),
		checks:          make(map[string]projectCheck),
	}
}

// MarkSessionActive 标记某会话正在指定工作目录中活跃运行（自动归属主仓并重置空闲计时）。
func (a *IdleAutoSummarizer) MarkSessionActive(sessionID, cwd string) {
	canonical := ResolveCanonicalProject(cwd)
	a.mu.Lock()
	defer a.mu.Unlock()
	if sessionID != "" {
		a.activeSessions[sessionID] = canonical
		delete(a.idleSessions, sessionID)
		delete(a.pendingSessions, sessionID)
		a.recentSessionID = sessionID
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
		a.idleSessions[sessionID] = canonical
		if canonical != "" {
			a.pendingSessions[sessionID] = canonical
		}
		a.recentSessionID = sessionID
	}
	if canonical != "" {
		a.recentProject = canonical
	}
	a.lastActivityAt = a.clock()
}

// DeleteSession 在会话删除时将其从活跃、空闲与待总结映射中彻底移除（供 OnSessionDeleted 调用）。
func (a *IdleAutoSummarizer) DeleteSession(sessionID string) {
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	delete(a.activeSessions, sid)
	delete(a.idleSessions, sid)
	delete(a.pendingSessions, sid)
	if a.recentSessionID == sid {
		a.recentSessionID = ""
		if len(a.activeSessions) == 0 && len(a.idleSessions) == 0 && len(a.pendingSessions) == 0 {
			a.recentProject = ""
			a.lastActivityAt = time.Time{}
		}
	}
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
	if a.store.IsPaused(ScopeProject) {
		return SummarizeRunOutcome{SkippedReason: "paused"}, nil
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
	project, waiting := a.nextProjectLocked(now)
	lastAct := a.lastActivityAt
	if project == "" || lastAct.IsZero() {
		a.mu.Unlock()
		return SummarizeRunOutcome{SkippedReason: "no_recent_project"}, nil
	}
	if now.Sub(lastAct) < IdleThreshold {
		a.mu.Unlock()
		return SummarizeRunOutcome{SkippedReason: "not_idle_enough", CanonicalProject: project}, nil
	}
	if waiting != "" {
		a.mu.Unlock()
		return SummarizeRunOutcome{SkippedReason: waiting, CanonicalProject: project}, nil
	}
	a.runningSummary = true
	a.mu.Unlock()

	defer func() {
		a.mu.Lock()
		a.runningSummary = false
		a.mu.Unlock()
	}()

	out, err := a.summarizeProject(ctx, cfg, project, now)
	a.scheduleNextCheck(project, out, err, now)
	return out, err
}

// nextProjectLocked 选出这次要检查的项目，最近用过的优先；全都还没到时间时返回最近那个和它上次的结论。
func (a *IdleAutoSummarizer) nextProjectLocked(now time.Time) (project, waiting string) {
	candidates := slices.Sorted(maps.Values(a.pendingSessions))
	if a.recentProject != "" {
		candidates = slices.Insert(candidates, 0, a.recentProject)
	}
	for _, p := range candidates {
		if !now.Before(a.checks[p].nextAt) {
			return p, ""
		}
	}
	if len(candidates) == 0 {
		return "", ""
	}
	return candidates[0], a.checks[candidates[0]].reason
}

// scheduleNextCheck 按结论决定这个项目多久之后再查；没列出的情况（如总结途中被清空）下个周期就能重来。
func (a *IdleAutoSummarizer) scheduleNextCheck(project string, out SummarizeRunOutcome, err error, now time.Time) {
	check := projectCheck{nextAt: now, reason: out.SkippedReason}
	switch {
	case err != nil || out.SkippedReason == "incomplete_or_truncated":
		check.nextAt = now.Add(summaryRetryDelay)
	case out.Updated || out.SkippedReason == "already_summarized_today" || out.SkippedReason == "no_effective_change":
		// 每个项目每天最多总结一次。
		y, m, d := now.In(time.Local).Date()
		check.nextAt = time.Date(y, m, d+1, 0, 0, 0, 0, time.Local)
		if out.Updated {
			check.reason = "already_summarized_today"
		}
	case out.SkippedReason == "no_eligible_sessions" || out.SkippedReason == "empty_transcripts":
		check.nextAt = now.Add(summaryRecheckDelay)
	}
	a.mu.Lock()
	a.checks[project] = check
	a.mu.Unlock()
}

// loadEndedMessages 读出要总结的会话正文。一个会话读不出来不该拖住整个项目，少总结它一个。
func loadEndedMessages(ctx context.Context, sessions []EndedSession) {
	for i := range sessions {
		if sessions[i].LoadMessages == nil {
			continue
		}
		msgs, err := sessions[i].LoadMessages(ctx)
		if err != nil {
			log.Printf("plume: memory summary skipped session %s: %v", sessions[i].ID, err)
			continue
		}
		sessions[i].Messages = msgs
	}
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
	startEpoch := a.store.projectEpochLocked(canonicalProject)
	if _, err := a.store.loadAndSyncProjectEntriesLocked(canonicalProject, dir); err != nil {
		a.store.mu.Unlock()
		return SummarizeRunOutcome{CanonicalProject: canonicalProject}, err
	}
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

	loadEndedMessages(ctx, eligible)
	transcripts := ExtractSanitizedTranscript(eligible, MaxSummaryInputChars)
	if strings.TrimSpace(transcripts) == "" {
		return SummarizeRunOutcome{SkippedReason: "empty_transcripts", CanonicalProject: canonicalProject}, nil
	}

	// 在送入模型和合并写回前，对磁盘读出的既有 MEMORY.md 与 learned.md 统一执行密钥与本机路径脱敏。
	sanitizedExistingSummary := sanitizeMemoryText(existingSummary, canonicalProject, "", a.store.homeDir)
	sanitizedExistingLearned := sanitizeMemoryText(existingLearned, canonicalProject, "", a.store.homeDir)

	sessionIDs := make([]string, len(eligible))
	for i, sess := range eligible {
		sessionIDs[i] = sess.ID
	}
	res, err := a.summarizer.Summarize(ctx, SummarizeRequest{
		CanonicalProject: canonicalProject,
		Model:            cfg.SummarizeModel,
		ExistingMemory:   sanitizedExistingSummary,
		LearnedMemory:    sanitizedExistingLearned,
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

	sanitizedIncoming := sanitizeMemoryText(res.Content, canonicalProject, "", a.store.homeDir)
	merged, trimmed := mergeBoundedMemory(sanitizedExistingSummary, sanitizedIncoming, MaxMemoryFileBytes)
	if normalizeMemoryText(merged) == normalizeMemoryText(existingSummary) {
		return SummarizeRunOutcome{
			Triggered:        true,
			Updated:          false,
			SkippedReason:    "no_effective_change",
			CanonicalProject: canonicalProject,
			SessionCount:     len(eligible),
		}, nil
	}

	// 持锁二次校验开关、暂停态与 projectEpoch（防期间被关闭、暂停、清空或丢弃产生 TOCTOU 复活），
	// 并严格保护四级所有权中的用户明示/纠正条目（严禁自动总结覆写或删除），再同步写回 MEMORY.md、entries.json 与 meta.json。
	a.store.mu.Lock()
	latestCfg, cfgErr := a.store.readSettingsLocked()
	if cfgErr != nil {
		a.store.mu.Unlock()
		return SummarizeRunOutcome{Triggered: true, CanonicalProject: canonicalProject, SessionCount: len(eligible)}, cfgErr
	}
	if !latestCfg.ProjectEnabled || !latestCfg.AutoSummarizeEnabled || a.store.isScopePausedLocked(ScopeProject) {
		a.store.mu.Unlock()
		return SummarizeRunOutcome{
			Triggered:        true,
			Updated:          false,
			SkippedReason:    "disabled_during_summarize",
			CanonicalProject: canonicalProject,
			SessionCount:     len(eligible),
		}, nil
	}
	if a.store.projectEpochLocked(canonicalProject) != startEpoch {
		a.store.mu.Unlock()
		return SummarizeRunOutcome{
			Triggered:        true,
			Updated:          false,
			SkippedReason:    "project_modified_during_summarize",
			CanonicalProject: canonicalProject,
			SessionCount:     len(eligible),
		}, nil
	}
	latestMeta, latestMetaErr := readProjectMetaFile(metaPath)
	if latestMetaErr != nil {
		a.store.mu.Unlock()
		return SummarizeRunOutcome{Triggered: true, CanonicalProject: canonicalProject, SessionCount: len(eligible)}, latestMetaErr
	}
	if latestMeta.LastSummarizedDay == today {
		a.store.mu.Unlock()
		return SummarizeRunOutcome{
			Triggered:        true,
			Updated:          false,
			SkippedReason:    "already_summarized_today",
			CanonicalProject: canonicalProject,
			SessionCount:     len(eligible),
		}, nil
	}

	doc, docErr := a.store.loadAndSyncProjectEntriesLocked(canonicalProject, dir)
	if docErr != nil {
		a.store.mu.Unlock()
		return SummarizeRunOutcome{Triggered: true, CanonicalProject: canonicalProject, SessionCount: len(eligible)}, docErr
	}
	finalInferred, finalTrimmed := applyProtectedSummaryMerge(
		&doc,
		canonicalProject,
		a.store.homeDir,
		sanitizedExistingSummary,
		sanitizedIncoming,
		MaxMemoryFileBytes,
		now.UnixMilli(),
	)
	trimmed = trimmed || finalTrimmed
	writeErr := a.store.persistProjectEntriesDocLocked(canonicalProject, dir, &doc)
	if writeErr == nil {
		if latestSummary, rErr := readOptionalText(summaryPath); rErr == nil && normalizeMemoryText(latestSummary) == normalizeMemoryText(existingSummary) && finalInferred == "" {
			a.store.mu.Unlock()
			return SummarizeRunOutcome{
				Triggered:        true,
				Updated:          false,
				SkippedReason:    "no_effective_change",
				CanonicalProject: canonicalProject,
				SessionCount:     len(eligible),
			}, nil
		}
		latestMeta.CanonicalPath = canonicalProject
		latestMeta.LastSummarizedDay = today
		latestMeta.LastSummarizedAt = now.UnixMilli()
		latestMeta.SummarizedSessionIDs = appendUniqueStrings(latestMeta.SummarizedSessionIDs, sessionIDs)
		writeErr = writeProjectMetaFile(metaPath, latestMeta)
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

// applyProtectedSummaryMerge 在写入后台自动总结前保留全部用户明示/纠正（Ownership >= OwnershipUserCorrection）摘要条目，
// 对既有模型推断摘要执行密钥与路径脱敏后再于剩余预算内合并新摘要，绝不覆写或删除用户手工维护内容。
func applyProtectedSummaryMerge(doc *projectEntriesDoc, canonicalProject, homeDir, existingSummary, incoming string, maxBytes int, nowMs int64) (string, bool) {
	protectedBytes := 0
	var existingInferred []string
	inferredIdx := -1
	for i := range doc.Entries {
		e := &doc.Entries[i]
		if e.Status != StatusActive || e.Kind != KindSummary {
			continue
		}
		if e.Ownership >= OwnershipUserCorrection {
			protectedBytes += len(strings.TrimSpace(e.Content)) + 2
			continue
		}
		if inferredIdx < 0 {
			inferredIdx = i
		}
		if cleaned := sanitizeMemoryText(e.Content, canonicalProject, "", homeDir); cleaned != "" {
			existingInferred = append(existingInferred, cleaned)
		}
	}

	budget := maxBytes - protectedBytes
	if budget <= 0 {
		return "", true
	}
	baseInferred := strings.Join(existingInferred, "\n\n")
	if baseInferred == "" && protectedBytes == 0 {
		baseInferred = existingSummary
	}
	mergedInferred, trimmed := mergeBoundedMemory(baseInferred, incoming, budget)
	mergedInferred = strings.TrimSpace(mergedInferred)
	if mergedInferred == "" {
		return "", trimmed
	}

	if inferredIdx >= 0 {
		doc.Entries[inferredIdx].Content = mergedInferred
		doc.Entries[inferredIdx].Ownership = OwnershipModelInferred
		doc.Entries[inferredIdx].Source = "auto_summarizer"
		doc.Entries[inferredIdx].Revision++
		doc.Entries[inferredIdx].UpdatedAt = nowMs
		// 合并其余冗余模型推断摘要条目为单条最新推断记录，避免重复累积。
		for i := inferredIdx + 1; i < len(doc.Entries); i++ {
			e := &doc.Entries[i]
			if e.Status == StatusActive && e.Kind == KindSummary && e.Ownership < OwnershipUserCorrection {
				e.Status = StatusRevoked
				e.Revision++
				e.UpdatedAt = nowMs
			}
		}
	} else {
		doc.Entries = append(doc.Entries, Entry{
			ID:        newEntryID(),
			Scope:     ScopeProject,
			Kind:      KindSummary,
			Revision:  1,
			Ownership: OwnershipModelInferred,
			Source:    "auto_summarizer",
			Status:    StatusActive,
			CreatedAt: nowMs,
			UpdatedAt: nowMs,
			Content:   mergedInferred,
		})
	}
	return mergedInferred, trimmed
}
