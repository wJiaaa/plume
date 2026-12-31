package memory

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type stubSessionSource struct {
	mu       sync.Mutex
	sessions []EndedSession
}

func (s *stubSessionSource) ListEndedSessions(context.Context) ([]EndedSession, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]EndedSession, len(s.sessions))
	copy(out, s.sessions)
	return out, nil
}

type mockSummarizer struct {
	mu      sync.Mutex
	calls   []SummarizeRequest
	handler func(req SummarizeRequest) (SummarizeResult, error)
}

func (m *mockSummarizer) Summarize(_ context.Context, req SummarizeRequest) (SummarizeResult, error) {
	m.mu.Lock()
	m.calls = append(m.calls, req)
	fn := m.handler
	m.mu.Unlock()
	if fn == nil {
		return SummarizeResult{}, nil
	}
	return fn(req)
}

func TestIdleAutoSummarizerFiveMinWindowDailyCapAndRedaction(t *testing.T) {
	mainRepo, worktreeDir, _ := makeFakeRepoWithWorktree(t)
	otherRepo := t.TempDir()

	base := time.Date(2026, 6, 10, 12, 0, 0, 0, time.Local)
	clk := newFakeClock(base)
	store := NewStore(t.TempDir(), clk.Now)

	// 先开启自动总结开关。
	cfg := DefaultSettings()
	cfg.AutoSummarizeEnabled = true
	cfg.SummarizeModel = "claude-haiku"
	if err := store.SaveSettings(cfg); err != nil {
		t.Fatal(err)
	}

	secret := "ghp_1234567890abcdefghijklmnopqrstuvwx"
	src := &stubSessionSource{
		sessions: []EndedSession{
			// 1. 符合窗口（24h 前，位于 worktree，应归属主仓！），含工具结果和密钥，必须剔除工具结果并脱敏。
			{
				ID:      "sess-wt-ok",
				CWD:     worktreeDir,
				EndedAt: base.Add(-24 * time.Hour),
				Messages: []TranscriptMessage{
					{
						Role: "user",
						Blocks: []TranscriptBlock{
							{Type: "text", Text: "请把接口文档放到 docs/ 下，别用令牌 " + secret},
						},
					},
					{
						Role: "assistant",
						Blocks: []TranscriptBlock{
							{Type: "thinking", Text: "INTERNAL_THINKING_SHOULD_DROP"},
							{Type: "tool_use", Text: "TOOL_CALL_SHOULD_DROP"},
							{Type: "tool_result", Text: "TOOL_RESULT_SECRET_DUMP_SHOULD_DROP"},
							{Type: "text", Text: "好的，已约定文档统一放 docs/ 目录。"},
						},
					},
				},
			},
			// 2. 结束太近（6h 前 < 12h）：必须跳过。
			{
				ID:      "sess-too-recent",
				CWD:     mainRepo,
				EndedAt: base.Add(-6 * time.Hour),
				Messages: []TranscriptMessage{
					{Role: "user", Blocks: []TranscriptBlock{{Type: "text", Text: "TOO_RECENT"}}},
				},
			},
			// 3. 结束太久（31 天前 > 30d）：必须跳过。
			{
				ID:      "sess-too-old",
				CWD:     mainRepo,
				EndedAt: base.Add(-31 * 24 * time.Hour),
				Messages: []TranscriptMessage{
					{Role: "user", Blocks: []TranscriptBlock{{Type: "text", Text: "TOO_OLD"}}},
				},
			},
			// 4. 非顶层或隔离会话：必须跳过。
			{
				ID:              "sess-sub",
				CWD:             mainRepo,
				SkipAutoSummary: true,
				EndedAt:         base.Add(-20 * time.Hour),
				Messages: []TranscriptMessage{
					{Role: "user", Blocks: []TranscriptBlock{{Type: "text", Text: "SUB_SESSION"}}},
				},
			},
			// 5. 其他项目：必须跳过。
			{
				ID:      "sess-other",
				CWD:     otherRepo,
				EndedAt: base.Add(-20 * time.Hour),
				Messages: []TranscriptMessage{
					{Role: "user", Blocks: []TranscriptBlock{{Type: "text", Text: "OTHER_PROJECT"}}},
				},
			},
		},
	}

	var notices []UpdateNotice
	mock := &mockSummarizer{
		handler: func(req SummarizeRequest) (SummarizeResult, error) {
			return SummarizeResult{Content: "## Conventions\n- 文档统一放 docs/ 目录。"}, nil
		},
	}
	engine := NewIdleAutoSummarizer(AutoSummarizerOptions{
		Store:      store,
		Sessions:   src,
		Summarizer: mock,
		Clock:      clk.Now,
		OnUpdated:  func(n UpdateNotice) { notices = append(notices, n) },
	})

	// 会话活跃中绝不触发。
	engine.MarkSessionActive("live-1", worktreeDir)
	clk.Advance(10 * time.Minute)
	out, err := engine.TickOnce(context.Background())
	if err != nil || out.Triggered || out.SkippedReason != "sessions_active" {
		t.Fatalf("expected skipped while session active, got %+v err=%v", out, err)
	}

	// 会话转空闲，刚过 4m59s 仍不触发。
	engine.MarkSessionIdle("live-1", worktreeDir)
	clk.Advance(4*time.Minute + 59*time.Second)
	out, err = engine.TickOnce(context.Background())
	if err != nil || out.Triggered || out.SkippedReason != "not_idle_enough" {
		t.Fatalf("expected not_idle_enough at 4m59s, got %+v err=%v", out, err)
	}

	// 再推进 1 秒满 5 分钟，立即触发自动总结！
	clk.Advance(1 * time.Second)
	out, err = engine.TickOnce(context.Background())
	if err != nil || !out.Triggered || !out.Updated || out.SessionCount != 1 {
		t.Fatalf("expected successful auto summarize at 5m, got %+v err=%v", out, err)
	}
	if len(notices) != 1 || notices[0].LatestSessionID != "sess-too-recent" {
		t.Fatalf("expected update notice referencing latest project session, got %+v", notices)
	}

	// 核对送给模型的材料：仅含目标会话、无工具结果/思考块、密钥已脱敏、透传整理模型 ID。
	if len(mock.calls) != 1 {
		t.Fatalf("expected 1 summarizer call, got %d", len(mock.calls))
	}
	req := mock.calls[0]
	if req.Model != "claude-haiku" {
		t.Fatalf("expected model claude-haiku, got %q", req.Model)
	}
	for _, forbidden := range []string{secret, "TOOL_RESULT_SECRET_DUMP", "TOOL_CALL_SHOULD_DROP", "INTERNAL_THINKING", "TOO_RECENT", "TOO_OLD", "SUB_SESSION", "OTHER_PROJECT"} {
		if strings.Contains(req.Transcripts, forbidden) {
			t.Fatalf("transcript leaked forbidden content %q: %s", forbidden, req.Transcripts)
		}
	}
	if !strings.Contains(req.Transcripts, "[secret]") || !strings.Contains(req.Transcripts, "docs/") {
		t.Fatalf("expected redacted token and conversation text in transcript: %s", req.Transcripts)
	}

	// 每日每项目最多总结 1 次：当日再有新窗口会话也不触发。
	src.sessions = append(src.sessions, EndedSession{
		ID:      "sess-second-same-day",
		CWD:     mainRepo,
		EndedAt: base.Add(-18 * time.Hour),
		Messages: []TranscriptMessage{
			{Role: "user", Blocks: []TranscriptBlock{{Type: "text", Text: "第二条会话"}}},
		},
	})
	clk.Advance(10 * time.Minute)
	outSameDay, err := engine.TickOnce(context.Background())
	if err != nil || outSameDay.Triggered || outSameDay.SkippedReason != "already_summarized_today" {
		t.Fatalf("expected already_summarized_today, got %+v err=%v", outSameDay, err)
	}

	// 推进到次日并满足空闲，可再次总结。
	clk.Advance(24 * time.Hour)
	mock.handler = func(req SummarizeRequest) (SummarizeResult, error) {
		return SummarizeResult{Content: req.ExistingMemory + "\n- 次日补充规范。"}, nil
	}
	outNextDay, err := engine.TickOnce(context.Background())
	if err != nil || !outNextDay.Triggered || !outNextDay.Updated {
		t.Fatalf("expected next-day summarize to succeed, got %+v err=%v", outNextDay, err)
	}
	if len(notices) != 2 {
		t.Fatalf("expected 2 notices across 2 days, got %d", len(notices))
	}
}

func TestAutoSummarizerPreservesOldMemoryOnTruncatedAndOversizedOutput(t *testing.T) {
	mainRepo := t.TempDir()
	base := time.Date(2026, 6, 15, 10, 0, 0, 0, time.Local)
	clk := newFakeClock(base)
	store := NewStore(t.TempDir(), clk.Now)

	cfg := DefaultSettings()
	cfg.AutoSummarizeEnabled = true
	if err := store.SaveSettings(cfg); err != nil {
		t.Fatal(err)
	}

	// 先预置一份旧 MEMORY.md。
	_, dir, err := store.ProjectDir(mainRepo)
	if err != nil {
		t.Fatal(err)
	}
	oldMem := "## Old Knowledge\n- 关键旧记忆：绝对不能被截断回复冲毁。"
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, summaryFileName), []byte(oldMem+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	src := &stubSessionSource{
		sessions: []EndedSession{{
			ID:      "sess-1",
			CWD:     mainRepo,
			EndedAt: base.Add(-20 * time.Hour),
			Messages: []TranscriptMessage{
				{Role: "user", Blocks: []TranscriptBlock{{Type: "text", Text: "一些新约定"}}},
			},
		}},
	}

	noticeCount := 0
	mock := &mockSummarizer{}
	engine := NewIdleAutoSummarizer(AutoSummarizerOptions{
		Store:      store,
		Sessions:   src,
		Summarizer: mock,
		Clock:      clk.Now,
		OnUpdated:  func(UpdateNotice) { noticeCount++ },
	})
	engine.MarkSessionIdle("s", mainRepo)
	clk.Advance(6 * time.Minute)

	// 1. 模型返回截断输出：必须完整保留旧记忆且不发通知。
	mock.handler = func(req SummarizeRequest) (SummarizeResult, error) {
		return SummarizeResult{Content: "半截输出...", Truncated: true}, nil
	}
	out1, err := engine.TickOnce(context.Background())
	if err != nil || out1.Updated || out1.SkippedReason != "incomplete_or_truncated" {
		t.Fatalf("expected truncated reply skipped, got %+v err=%v", out1, err)
	}
	pm1, err := store.LoadProjectMemory(mainRepo)
	if err != nil || pm1.SummaryRaw != oldMem || noticeCount != 0 {
		t.Fatalf("old memory must remain intact on truncated reply: pm=%+v notices=%d", pm1, noticeCount)
	}

	// 2. 模型返回无实质变化：不写盘、不发通知。上次没成功，一小时后才重试。
	clk.Advance(time.Hour)
	mock.handler = func(req SummarizeRequest) (SummarizeResult, error) {
		return SummarizeResult{Content: oldMem}, nil
	}
	out2, err := engine.TickOnce(context.Background())
	if err != nil || out2.Updated || out2.SkippedReason != "no_effective_change" || noticeCount != 0 {
		t.Fatalf("expected no_effective_change without notice, got %+v notices=%d", out2, noticeCount)
	}

	clk.Advance(24 * time.Hour)
	// 3. 模型返回完整但超过 32KiB 的超长内容：截断但必须保留旧记忆内容，不整份冲毁！
	var huge strings.Builder
	for i := 0; i < 600; i++ {
		huge.WriteString("- 新增条目 ")
		huge.WriteString(strings.Repeat("x", 80))
		huge.WriteByte('\n')
	}
	mock.handler = func(req SummarizeRequest) (SummarizeResult, error) {
		return SummarizeResult{Content: huge.String()}, nil
	}
	out3, err := engine.TickOnce(context.Background())
	if err != nil || !out3.Updated || out3.Notice == nil || !out3.Notice.Trimmed || noticeCount != 1 {
		t.Fatalf("expected trimmed update with notice, got %+v notices=%d err=%v", out3, noticeCount, err)
	}
	pm3, err := store.LoadProjectMemory(mainRepo)
	if err != nil {
		t.Fatal(err)
	}
	if len(pm3.SummaryRaw) > MaxMemoryFileBytes {
		t.Fatalf("summary exceeded MaxMemoryFileBytes: %d > %d", len(pm3.SummaryRaw), MaxMemoryFileBytes)
	}
	if !strings.Contains(pm3.SummaryRaw, "关键旧记忆：绝对不能被截断回复冲毁。") {
		t.Fatalf("oversized write must preserve old memory, got head=%q", pm3.SummaryRaw[:min(200, len(pm3.SummaryRaw))])
	}

	// 4. 只清空项目总结。
	if _, err := store.DeleteMemory(context.Background(), DeleteMemoryRequest{
		Scope: ScopeProject, ProjectCWD: mainRepo, Kinds: []EntryKind{KindSummary}, Confirmed: true,
	}); err != nil {
		t.Fatal(err)
	}
	pm4, err := store.LoadProjectMemory(mainRepo)
	if err != nil || pm4.SummaryRaw != "" {
		t.Fatalf("expected empty summary after discard, got %+v", pm4)
	}
}

func TestIdleAutoSummarizerRunLoopCancelsCleanly(t *testing.T) {
	store := NewStore(t.TempDir(), newFakeClock(time.Now()).Now)
	engine := NewIdleAutoSummarizer(AutoSummarizerOptions{Store: store})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		engine.RunLoop(ctx, time.Hour)
		close(done)
	}()
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("RunLoop did not exit promptly after context cancel")
	}
}

// 空闲后每个用过的项目都要轮到，不能只总结最后碰的那个；查过的项目不必每分钟再查、再调模型、再读一遍全部消息。
func TestAutoSummarizerCoversEveryProjectWithoutRepeatingWork(t *testing.T) {
	ctx := context.Background()
	clk := newFakeClock(time.Date(2026, 7, 3, 9, 0, 0, 0, time.Local))
	store := NewStore(t.TempDir(), clk.Now)
	if err := store.SaveSettings(Settings{UserEnabled: true, ProjectEnabled: true, AutoSummarizeEnabled: true}); err != nil {
		t.Fatal(err)
	}
	first, second, fresh := t.TempDir(), t.TempDir(), t.TempDir()
	loaded := map[string]int{}
	session := func(id, cwd string, age time.Duration) EndedSession {
		return EndedSession{ID: id, CWD: cwd, EndedAt: clk.Now().Add(-age), LoadMessages: func(context.Context) ([]TranscriptMessage, error) {
			loaded[id]++
			return []TranscriptMessage{{Role: "user", Blocks: []TranscriptBlock{{Type: "text", Text: "记住 " + id}}}}, nil
		}}
	}
	src := &stubSessionSource{sessions: []EndedSession{
		session("s-first", first, 13*time.Hour), session("s-second", second, 14*time.Hour), session("s-fresh", fresh, time.Hour),
	}}
	calls := map[string]int{}
	auto := NewIdleAutoSummarizer(AutoSummarizerOptions{
		Store: store, Sessions: src, Clock: clk.Now,
		Summarizer: &mockSummarizer{handler: func(req SummarizeRequest) (SummarizeResult, error) {
			calls[req.CanonicalProject]++
			if sameCanonicalPath(req.CanonicalProject, ResolveCanonicalProject(second)) {
				return SummarizeResult{Content: req.ExistingMemory}, nil // 没有新内容
			}
			return SummarizeResult{Content: "- 新总结"}, nil
		}},
	})
	for i, dir := range []string{first, second, fresh} {
		auto.MarkSessionIdle([]string{"s-first", "s-second", "s-fresh"}[i], dir)
	}
	clk.Advance(6 * time.Minute)
	for range 10 {
		if _, err := auto.TickOnce(ctx); err != nil {
			t.Fatal(err)
		}
		clk.Advance(time.Minute)
	}
	if calls[ResolveCanonicalProject(first)] != 1 || calls[ResolveCanonicalProject(second)] != 1 || len(calls) != 2 {
		t.Fatalf("两个到时间的项目应各总结一次，实际 %v", calls)
	}
	if loaded["s-first"] != 1 || loaded["s-second"] != 1 || loaded["s-fresh"] != 0 {
		t.Fatalf("只该读到时间的会话，且只读一次，实际 %v", loaded)
	}

	// 当时还不到 12 小时的会话，过后要能轮到。
	clk.Advance(12 * time.Hour)
	for range 4 {
		if _, err := auto.TickOnce(ctx); err != nil {
			t.Fatal(err)
		}
		clk.Advance(time.Minute)
	}
	if calls[ResolveCanonicalProject(fresh)] != 1 {
		t.Fatalf("到时间后应轮到剩下的项目，实际 %v", calls)
	}
}
