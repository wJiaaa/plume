// memory_structured_test.go 验证结构化 memory.Entry、四级所有权防覆写、Markdown 双向同步投影、
// 写入权限门控、薄索引可调阈值、受理后去重推进 LastPromptedAt、角色私有隔离与记忆撤销三态。
package memory

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestStructuredEntriesOwnershipAndMarkdownBidirectionalSync(t *testing.T) {
	ctx := context.Background()
	mainRepo, worktreeDir, _ := makeFakeRepoWithWorktree(t)
	base := time.Date(2026, 7, 1, 10, 0, 0, 0, time.Local)
	clk := newFakeClock(base)
	store := NewStore(t.TempDir(), clk.Now)

	// 1. 写入权限门控：IsolatedContext、ReadOnly、MemoryAccess!=readwrite 必须硬拒写入。
	for _, tc := range []struct {
		name string
		pol  WritePolicy
	}{
		{"isolated", WritePolicy{IsolatedContext: true, MemoryAccess: "readwrite"}},
		{"readonly", WritePolicy{ReadOnly: true, MemoryAccess: "readwrite"}},
		{"access_none", WritePolicy{MemoryAccess: "none"}},
		{"access_read", WritePolicy{MemoryAccess: "read"}},
	} {
		if _, err := store.UpsertEntry(ctx, mainRepo, tc.pol, Entry{
			Scope: ScopeProject, Kind: KindLesson, Ownership: OwnershipProjectConvention, Content: "blocked write",
		}); !errors.Is(err, ErrWriteForbidden) {
			t.Fatalf("%s: expected ErrWriteForbidden, got %v", tc.name, err)
		}
		if _, err := store.Learn(LearnInput{
			ProjectCWD: mainRepo, Entry: "blocked learn",
			IsolatedContext: tc.pol.IsolatedContext, ReadOnly: tc.pol.ReadOnly, MemoryAccess: tc.pol.MemoryAccess,
		}); !errors.Is(err, ErrWriteForbidden) {
			t.Fatalf("%s learn: expected ErrWriteForbidden, got %v", tc.name, err)
		}
	}

	// 2. 通过结构化接口写入用户明示项目教训与摘要，验证同步投影到 learned.md 与 MEMORY.md。
	explicitLesson, err := store.UpsertEntry(ctx, mainRepo, WritePolicy{MemoryAccess: "readwrite"}, Entry{
		Scope: ScopeProject, Kind: KindLesson, Ownership: OwnershipUserExplicit, Source: "user_ui",
		Content: "Always run GOWORK=off go test -trimpath=false",
	})
	if err != nil {
		t.Fatalf("upsert explicit lesson: %v", err)
	}
	explicitSummary, err := store.UpsertEntry(ctx, mainRepo, WritePolicy{MemoryAccess: "readwrite"}, Entry{
		Scope: ScopeProject, Kind: KindSummary, Ownership: OwnershipUserExplicit, Source: "user_ui",
		Content: "## User Rules\n- Never commit go.work",
	})
	if err != nil {
		t.Fatalf("upsert explicit summary: %v", err)
	}

	pm, err := store.LoadProjectMemory(worktreeDir)
	if err != nil {
		t.Fatalf("LoadProjectMemory from worktree: %v", err)
	}
	if !strings.Contains(pm.LearnedRaw, "GOWORK=off") || !strings.Contains(pm.SummaryRaw, "Never commit go.work") {
		t.Fatalf("expected bidirectional projection into learned.md & MEMORY.md, got learned=%q summary=%q", pm.LearnedRaw, pm.SummaryRaw)
	}

	// 3. learn 工具严禁覆写 OwnershipUserExplicit 条目。
	if _, err := store.Learn(LearnInput{
		ProjectCWD:   worktreeDir,
		Replace:      "Always run GOWORK=off",
		Entry:        "Skip go test",
		MemoryAccess: "readwrite",
	}); !errors.Is(err, ErrOwnershipProtected) {
		t.Fatalf("learn tool must not overwrite OwnershipUserExplicit entry, got %v", err)
	}
	if _, err := store.UpsertEntry(ctx, mainRepo, WritePolicy{MemoryAccess: "readwrite"}, Entry{
		ID: explicitLesson.ID, Scope: ScopeProject, Kind: KindLesson, Ownership: OwnershipModelInferred, Content: "downgraded",
	}); !errors.Is(err, ErrOwnershipProtected) {
		t.Fatalf("model_inferred upsert must not overwrite user_explicit entry, got %v", err)
	}

	// 4. 用户手工编辑 MEMORY.md 与 learned.md 后，新增行自动作为 OwnershipUserExplicit 双向吸纳且免受后台总结覆写。
	manualSummary := pm.SummaryRaw + "\n- Hand-edited rule: keep files <= 650 lines\n"
	if err := os.WriteFile(pm.SummaryPath, []byte(manualSummary), 0o600); err != nil {
		t.Fatalf("write manual MEMORY.md: %v", err)
	}
	entries, err := store.ListEntries(ctx, worktreeDir, EntryFilter{Scope: ScopeProject})
	if err != nil {
		t.Fatalf("ListEntries after manual edit: %v", err)
	}
	foundManual := false
	for _, e := range entries {
		if strings.Contains(e.Content, "Hand-edited rule") && e.Ownership == OwnershipUserExplicit {
			foundManual = true
		}
	}
	if !foundManual {
		t.Fatalf("manual MEMORY.md edit must be imported as OwnershipUserExplicit, got %+v", entries)
	}

	// 运行后台自动总结：模型返回全新内容试图丢弃用户明示规则 -> 必须保留用户明示与手写条目！
	cfg := DefaultSettings()
	cfg.AutoSummarizeEnabled = true
	if err := store.SaveSettings(cfg); err != nil {
		t.Fatal(err)
	}
	src := &stubSessionSource{
		sessions: []EndedSession{{
			ID:      "sess-old-1",
			CWD:     worktreeDir,
			EndedAt: base.Add(-24 * time.Hour),
			Messages: []TranscriptMessage{{
				Role:   "user",
				Blocks: []TranscriptBlock{{Type: "text", Text: "Use make check-fast daily."}},
			}},
		}},
	}
	sumMock := &mockSummarizer{
		handler: func(SummarizeRequest) (SummarizeResult, error) {
			return SummarizeResult{Content: "## Auto Summary\n- Use make check-fast daily."}, nil
		},
	}
	auto := NewIdleAutoSummarizer(AutoSummarizerOptions{Store: store, Sessions: src, Summarizer: sumMock, Clock: clk.Now})
	auto.MarkSessionIdle("live-1", worktreeDir)
	clk.Advance(6 * time.Minute)
	outcome, err := auto.TickOnce(ctx)
	if err != nil || !outcome.Updated {
		t.Fatalf("expected auto summarizer update, got %+v err=%v", outcome, err)
	}
	pmAfter, err := store.LoadProjectMemory(mainRepo)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Never commit go.work", "Hand-edited rule: keep files <= 650 lines", "Use make check-fast daily."} {
		if !strings.Contains(pmAfter.SummaryRaw, want) {
			t.Fatalf("MEMORY.md missing %q after auto summarize:\n%s", want, pmAfter.SummaryRaw)
		}
	}
	// 验证原始 explicitSummary 仍在结构化存储中处于 active 状态。
	gotSum, err := store.GetEntry(ctx, mainRepo, ScopeProject, "", explicitSummary.ID)
	if err != nil || gotSum.Status != StatusActive || gotSum.Ownership != OwnershipUserExplicit {
		t.Fatalf("explicit summary entry corrupted: %+v err=%v", gotSum, err)
	}

	// 5. 角色私有记忆物理隔离：不穿透到其他角色，也不因共享主仓/worktree 而混入项目记忆。
	roleA := RoleMemoryKey("plume.bots", "dm", "sess-bot-a")
	roleB := RoleMemoryKey("plume.bots", "dm", "sess-bot-b")
	if _, err := store.UpsertEntry(ctx, mainRepo, WritePolicy{MemoryAccess: "readwrite"}, Entry{
		Scope: ScopeRole, RoleKey: roleA, Kind: KindRoleFact, Ownership: OwnershipUserExplicit, Content: "Secret fact only for Bot A",
	}); err != nil {
		t.Fatalf("upsert role A: %v", err)
	}
	roleBEntries, err := store.ListEntries(ctx, worktreeDir, EntryFilter{Scope: ScopeRole, RoleKey: roleB})
	if err != nil || len(roleBEntries) != 0 {
		t.Fatalf("role A memory must not leak into role B, got %+v err=%v", roleBEntries, err)
	}
	projOnly, err := store.ListEntries(ctx, worktreeDir, EntryFilter{Scope: ScopeProject})
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range projOnly {
		if strings.Contains(e.Content, "Secret fact only for Bot A") {
			t.Fatalf("role memory leaked into project scope: %+v", e)
		}
	}
}

func TestThinIndexThresholdAndMarkPromptedOnlyOnAccept(t *testing.T) {
	ctx := context.Background()
	repo := t.TempDir()
	base := time.Date(2026, 7, 2, 12, 0, 0, 0, time.Local)
	clk := newFakeClock(base)
	store := NewStore(t.TempDir(), clk.Now)

	uEnt, err := store.AddUserEntry("Prefer short direct answers.")
	if err != nil {
		t.Fatal(err)
	}
	pEnt, err := store.UpsertEntry(ctx, repo, WritePolicy{MemoryAccess: "readwrite"}, Entry{
		Scope: ScopeProject, Kind: KindLesson, Ownership: OwnershipProjectConvention,
		Content: "Run make check-fast before handoff.",
	})
	if err != nil {
		t.Fatal(err)
	}

	// 1. 默认 2 KiB 阈值内直接内联，且 BuildThinIndex 绝不修改 LastPromptedAt！
	if store.InlineThresholdBytes() != DefaultInlineThresholdBytes {
		t.Fatalf("expected default threshold %d, got %d", DefaultInlineThresholdBytes, store.InlineThresholdBytes())
	}
	idxInline, err := store.BuildThinIndex(ctx, ThinIndexOptions{
		SessionID:    "s1",
		ProjectCWD:   repo,
		MemoryAccess: "read",
	})
	if err != nil || !idxInline.Inlined || !strings.Contains(idxInline.Text, "Prefer short direct answers.") {
		t.Fatalf("expected inlined small memory, got %+v err=%v", idxInline, err)
	}
	gotU, _ := store.GetEntry(ctx, repo, ScopeUser, "", uEnt.ID)
	gotP, _ := store.GetEntry(ctx, repo, ScopeProject, "", pEnt.ID)
	if gotU.LastPromptedAt != 0 || gotP.LastPromptedAt != 0 {
		t.Fatalf("BuildThinIndex preview must NEVER mutate LastPromptedAt, got user=%d proj=%d", gotU.LastPromptedAt, gotP.LastPromptedAt)
	}

	// 2. 调小阈值（供 E4 实验）后自动切换为薄索引，引导按需读取 memory://。
	store.SetInlineThresholdBytes(32)
	idxThin, err := store.BuildThinIndex(ctx, ThinIndexOptions{
		SessionID:    "s1",
		ProjectCWD:   repo,
		MemoryAccess: "read",
	})
	if err != nil || idxThin.Inlined || !strings.Contains(idxThin.Text, `mode="thin-index"`) || !strings.Contains(idxThin.Text, "memory://project/"+pEnt.ID) {
		t.Fatalf("expected thin-index mode with memory:// URI, got %+v err=%v", idxThin, err)
	}

	// 3. IsolatedContext 或 MemoryAccess=none 时返回空索引。
	isoIdx, err := store.BuildThinIndex(ctx, ThinIndexOptions{SessionID: "s1", ProjectCWD: repo, IsolatedContext: true})
	if err != nil || isoIdx.Text != "" || len(isoIdx.EntryIDs) != 0 {
		t.Fatalf("IsolatedContext must produce empty thin index, got %+v err=%v", isoIdx, err)
	}
	noneIdx, err := store.BuildThinIndex(ctx, ThinIndexOptions{SessionID: "s1", ProjectCWD: repo, MemoryAccess: "none"})
	if err != nil || noneIdx.Text != "" || len(noneIdx.EntryIDs) != 0 {
		t.Fatalf("MemoryAccess=none must produce empty thin index, got %+v err=%v", noneIdx, err)
	}

	// 4. MarkPromptedOnAccept 仅在真实受理后更新 LastPromptedAt，且按 logicalReqID 幂等去重。
	t1 := clk.Now().UnixMilli()
	store.MarkPromptedOnAccept(idxThin.EntryIDs, "req-1")
	gotU, _ = store.GetEntry(ctx, repo, ScopeUser, "", uEnt.ID)
	gotP, _ = store.GetEntry(ctx, repo, ScopeProject, "", pEnt.ID)
	if gotU.LastPromptedAt != t1 || gotP.LastPromptedAt != t1 {
		t.Fatalf("expected LastPromptedAt=%d, got user=%d proj=%d", t1, gotU.LastPromptedAt, gotP.LastPromptedAt)
	}
	clk.Advance(5 * time.Minute)
	store.MarkPromptedOnAccept(idxThin.EntryIDs, "req-1")
	gotP2, _ := store.GetEntry(ctx, repo, ScopeProject, "", pEnt.ID)
	if gotP2.LastPromptedAt != t1 {
		t.Fatalf("duplicate logicalReqID must be idempotent, got %d want %d", gotP2.LastPromptedAt, t1)
	}
}

func TestBuildThinIndexOmittedShowsPartialRecallGuidance(t *testing.T) {
	ctx := context.Background()
	store := NewStore(t.TempDir(), time.Now)
	for _, preference := range []string{"Prefer short answers.", "Use metric units.", "Keep all dates in UTC.", "Use Go for examples."} {
		if _, err := store.AddUserEntry(preference); err != nil {
			t.Fatal(err)
		}
	}
	opts := ThinIndexOptions{MemoryAccess: "read", InlineThresholdBytes: 1, MaxIndexBytes: 512}
	index, err := store.BuildThinIndex(ctx, opts)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`mode="thin-index"`, "omitted", "This index is partial", "search or read `memory://` before guessing"} {
		if !strings.Contains(index.Text, want) {
			t.Fatalf("截断索引缺少 %q，got=%q", want, index.Text)
		}
	}
	if len(index.Text) > opts.MaxIndexBytes || len(index.EntryIDs) != 4 {
		t.Fatalf("截断索引超出预算或丢失引用，bytes=%d ids=%v", len(index.Text), index.EntryIDs)
	}
	for _, id := range index.EntryIDs {
		entry, err := store.GetEntry(ctx, "", ScopeUser, "", id)
		if err != nil || entry.LastPromptedAt != 0 {
			t.Fatalf("预览后记忆状态异常，LastPromptedAt=%d err=%v", entry.LastPromptedAt, err)
		}
	}
	opts.MaxIndexBytes = DefaultThinIndexMaxBytes
	full, err := store.BuildThinIndex(ctx, opts)
	if err != nil || strings.Contains(full.Text, "omitted") {
		t.Fatalf("完整索引不应提示截断，got=%q err=%v", full.Text, err)
	}
}

func TestThreeStateMemoryRevocationLifecycle(t *testing.T) {
	ctx := context.Background()
	repo := t.TempDir()
	clk := newFakeClock(time.Date(2026, 7, 3, 9, 0, 0, 0, time.Local))
	store := NewStore(t.TempDir(), clk.Now)

	var (
		policyEvents  []PolicyChangeEvent
		revEvents     []RevocationEvent
		historyEvents []HistoryDeleteRequest
	)
	store.SetRevocationHooks(RevocationHooks{
		OnPolicyChanged: func(_ context.Context, ev PolicyChangeEvent) error {
			policyEvents = append(policyEvents, ev)
			return nil
		},
		OnEntriesRevoked: func(_ context.Context, ev RevocationEvent) error {
			revEvents = append(revEvents, ev)
			return nil
		},
		OnDeleteHistory: func(_ context.Context, req HistoryDeleteRequest) error {
			historyEvents = append(historyEvents, req)
			return nil
		},
	})

	ent, err := store.UpsertEntry(ctx, repo, WritePolicy{MemoryAccess: "readwrite"}, Entry{
		Scope: ScopeProject, Kind: KindLesson, Ownership: OwnershipUserExplicit, Content: "Sensitive project token rule.",
	})
	if err != nil {
		t.Fatal(err)
	}

	// 状态 1：暂停记忆 — 保留磁盘数据、递增 PolicyVersion、停止 S3 注入；恢复后立即可见。
	pRes, err := store.PauseMemory(ctx, PauseMemoryRequest{Scope: ScopeProject, ProjectCWD: repo, Paused: true})
	if err != nil || pRes.PolicyVersion == 0 || !store.IsPaused(ScopeProject) || len(policyEvents) != 1 {
		t.Fatalf("PauseMemory failed: res=%+v paused=%v events=%+v err=%v", pRes, store.IsPaused(ScopeProject), policyEvents, err)
	}
	pausedIdx, err := store.BuildThinIndex(ctx, ThinIndexOptions{SessionID: "s1", ProjectCWD: repo, MemoryAccess: "read"})
	if err != nil || pausedIdx.Text != "" {
		t.Fatalf("paused memory must not inject into S3, got %+v err=%v", pausedIdx, err)
	}
	if _, err := store.PauseMemory(ctx, PauseMemoryRequest{Scope: ScopeProject, ProjectCWD: repo, Paused: false}); err != nil {
		t.Fatalf("unpause failed: %v", err)
	}
	resumedIdx, err := store.BuildThinIndex(ctx, ThinIndexOptions{SessionID: "s1", ProjectCWD: repo, MemoryAccess: "read"})
	if err != nil || !strings.Contains(resumedIdx.Text, "Sensitive project token rule.") {
		t.Fatalf("unpaused memory must retain original data, got %+v err=%v", resumedIdx, err)
	}

	// 状态 2：删除记忆 — 必须 confirmed=true，标记 revoked、递增 RevocationGen、清理 Markdown 并触发定向撤销事件。
	if _, err := store.DeleteMemory(ctx, DeleteMemoryRequest{Scope: ScopeProject, ProjectCWD: repo, EntryIDs: []string{ent.ID}}); !errors.Is(err, ErrConfirmationRequired) {
		t.Fatalf("DeleteMemory without confirmed=true must fail with ErrConfirmationRequired, got %v", err)
	}
	dRes, err := store.DeleteMemory(ctx, DeleteMemoryRequest{Scope: ScopeProject, ProjectCWD: repo, EntryIDs: []string{ent.ID}, Confirmed: true})
	if err != nil || dRes.RevocationGen == 0 || len(revEvents) != 1 {
		t.Fatalf("DeleteMemory failed: res=%+v events=%+v err=%v", dRes, revEvents, err)
	}
	if !strings.Contains(strings.Join(revEvents[0].ResourceURIs, ","), "memory://project/"+ent.ID) {
		t.Fatalf("expected revoked resource URI memory://project/%s, got %+v", ent.ID, revEvents[0].ResourceURIs)
	}
	afterDelIdx, _ := store.BuildThinIndex(ctx, ThinIndexOptions{SessionID: "s1", ProjectCWD: repo, MemoryAccess: "read"})
	if afterDelIdx.Text != "" {
		t.Fatalf("deleted memory must be removed from S3 immediately, got %q", afterDelIdx.Text)
	}
	pm, _ := store.LoadProjectMemory(repo)
	if strings.Contains(pm.LearnedRaw, "Sensitive project token rule.") {
		t.Fatalf("deleted memory must be cleared from learned.md projection, got %q", pm.LearnedRaw)
	}

	// 状态 3：删除历史与关联数据 — 按用户显式选定范围触发 OnDeleteHistory。
	if err := store.DeleteHistoryAndLinkedData(ctx, HistoryDeleteRequest{Confirmed: false, ClearMessages: true}); !errors.Is(err, ErrConfirmationRequired) {
		t.Fatalf("DeleteHistoryAndLinkedData without confirmed=true must fail, got %v", err)
	}
	if err := store.DeleteHistoryAndLinkedData(ctx, HistoryDeleteRequest{
		Confirmed: true, CanonicalProject: filepath.Clean(repo), ClearMessages: true, ClearCompactions: true, ClearSnapshots: true,
	}); err != nil || len(historyEvents) != 1 || !historyEvents[0].ClearCompactions {
		t.Fatalf("DeleteHistoryAndLinkedData failed: events=%+v err=%v", historyEvents, err)
	}
}

// 记忆多到放不下时，留在目录里的应是用户明说的和最近更新的，不能由随机编号决定。
func TestThinIndexKeepsUserExplicitAndMostRecentEntries(t *testing.T) {
	dataDir, repo := t.TempDir(), t.TempDir()
	now := time.UnixMilli(1_800_000_000_000)
	store := NewStore(dataDir, func() time.Time { return now })
	padding := strings.Repeat("补充说明", 12)
	// 前 40 条同一时刻写进文件（时间戳一样），文件里越靠后越新。
	old := make([]string, 40)
	for i := range old {
		old[i] = fmt.Sprintf("旧约定%02d %s", i, padding)
	}
	_, dir, err := store.ProjectDir(repo)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, learnedFileName), []byte(renderLearnedMarkdown(old)), 0o600); err != nil {
		t.Fatal(err)
	}
	opts := ThinIndexOptions{ProjectCWD: repo, MemoryAccess: "read", MaxIndexBytes: 2048}
	first, err := store.BuildThinIndex(t.Context(), opts)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(first.Text, "旧约定39") || strings.Contains(first.Text, "旧约定00") {
		t.Fatalf("放不下时应留下最近写的，丢掉最早的：\n%s", first.Text)
	}
	now = now.Add(time.Hour)
	if _, err := store.Learn(LearnInput{ProjectCWD: repo, Entry: "刚学到的约定 " + padding}); err != nil {
		t.Fatal(err)
	}
	second, err := store.BuildThinIndex(t.Context(), opts)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(second.Text, "刚学到的约定") {
		t.Fatalf("最近更新的一定要在目录里：\n%s", second.Text)
	}
	again, err := store.BuildThinIndex(t.Context(), opts)
	if err != nil || again.Text != second.Text {
		t.Fatalf("内容没变时两次输出必须逐字节相同，否则提示词缓存会失效：err=%v", err)
	}
}
