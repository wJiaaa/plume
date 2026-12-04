package memory

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestSummarizerRedactsExistingAndLearnedMemoryAndLocalPaths(t *testing.T) {
	mainRepo := t.TempDir()
	base := time.Date(2026, 7, 1, 12, 0, 0, 0, time.Local)
	clk := newFakeClock(base)
	store := NewStore(t.TempDir(), clk.Now)
	store.homeDir = filepath.Dir(mainRepo)

	cfg := DefaultSettings()
	cfg.AutoSummarizeEnabled = true
	if err := store.SaveSettings(cfg); err != nil {
		t.Fatal(err)
	}

	canonical, dir, err := store.ProjectDir(mainRepo)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}

	summarySecret := "sk-ant-api03-existingmemorysecret1234567890"
	learnedSecret := "ghp_existinglearnedsecret1234567890abcdef"
	// 手工在磁盘植入含未脱敏密钥与本机绝对路径的旧 MEMORY.md 和 learned.md。
	if err := os.WriteFile(filepath.Join(dir, summaryFileName), []byte("- 旧规则路径 "+filepath.Join(mainRepo, "cmd", "app.go")+" 密钥 "+summarySecret+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, learnedFileName), []byte("- 教训路径 "+filepath.Join(mainRepo, "pkg", "x.go")+" 令牌 "+learnedSecret+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	src := &stubSessionSource{
		sessions: []EndedSession{{
			ID:      "sess-1",
			CWD:     mainRepo,
			EndedAt: base.Add(-20 * time.Hour),
			Messages: []TranscriptMessage{
				{Role: "user", Blocks: []TranscriptBlock{{Type: "text", Text: "请把 " + filepath.Join(mainRepo, "docs", "api.md") + " 保持同步"}}},
			},
		}},
	}

	var gotReq SummarizeRequest
	mock := &mockSummarizer{
		handler: func(req SummarizeRequest) (SummarizeResult, error) {
			gotReq = req
			// 返回超大内容迫使 mergeBoundedMemory 保留 existingSummary 分支。
			return SummarizeResult{Content: strings.Repeat("- 合并新增规则条目 "+strings.Repeat("y", 90)+"\n", 500)}, nil
		},
	}

	engine := NewIdleAutoSummarizer(AutoSummarizerOptions{
		Store:      store,
		Sessions:   src,
		Summarizer: mock,
		Clock:      clk.Now,
	})
	engine.MarkSessionIdle("live-1", mainRepo)
	clk.Advance(6 * time.Minute)

	out, err := engine.TickOnce(context.Background())
	if err != nil || !out.Triggered || !out.Updated {
		t.Fatalf("TickOnce failed: out=%+v err=%v", out, err)
	}

	// 1. 送入模型的 ExistingMemory / LearnedMemory / Transcripts 均必须彻底脱敏密钥与本机绝对路径。
	for _, forbidden := range []string{summarySecret, learnedSecret, mainRepo, canonical} {
		if strings.Contains(gotReq.ExistingMemory, forbidden) {
			t.Fatalf("ExistingMemory leaked %q: %s", forbidden, gotReq.ExistingMemory)
		}
		if strings.Contains(gotReq.LearnedMemory, forbidden) {
			t.Fatalf("LearnedMemory leaked %q: %s", forbidden, gotReq.LearnedMemory)
		}
		if strings.Contains(gotReq.Transcripts, forbidden) {
			t.Fatalf("Transcripts leaked %q: %s", forbidden, gotReq.Transcripts)
		}
	}
	if !strings.Contains(gotReq.ExistingMemory, "[secret]") || !strings.Contains(gotReq.ExistingMemory, "./cmd/app.go") {
		t.Fatalf("expected redacted ExistingMemory, got: %q", gotReq.ExistingMemory)
	}
	if !strings.Contains(gotReq.LearnedMemory, "[secret]") || !strings.Contains(gotReq.LearnedMemory, "./pkg/x.go") {
		t.Fatalf("expected redacted LearnedMemory, got: %q", gotReq.LearnedMemory)
	}

	// 2. 经 mergeBoundedMemory 写回磁盘后的 MEMORY.md 同样不含未脱敏密钥或绝对路径。
	pm, err := store.LoadProjectMemory(mainRepo)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(pm.SummaryRaw, summarySecret) || strings.Contains(pm.SummaryRaw, mainRepo) {
		t.Fatalf("merged MEMORY.md leaked raw secret or local path: %s", pm.SummaryRaw)
	}
}

func TestResolveCanonicalProjectWorktreeBidirectionalValidation(t *testing.T) {
	root := t.TempDir()
	victimRepo := filepath.Join(root, "victim")
	victimGit := filepath.Join(victimRepo, ".git")
	victimWTAdmin := filepath.Join(victimGit, "worktrees", "real-wt")
	realWT := filepath.Join(root, "real-wt")
	attackerRepo := filepath.Join(root, "attacker")
	noBackPtrWT := filepath.Join(root, "no-backptr")
	missingGitDirWT := filepath.Join(root, "missing-gitdir")

	for _, d := range []string{victimGit, victimWTAdmin, realWT, attackerRepo, noBackPtrWT, missingGitDirWT} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(victimWTAdmin, "commondir"), []byte("../..\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// 反向指针指向 realWT/.git，而非 attackerRepo/.git。
	if err := os.WriteFile(filepath.Join(victimWTAdmin, "gitdir"), []byte(filepath.Join(realWT, ".git")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(realWT, ".git"), []byte("gitdir: "+victimWTAdmin+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// 1. 合法双向匹配：realWT 归属 victimRepo。
	if got, want := ResolveCanonicalProject(realWT), ResolveCanonicalProject(victimRepo); got != want {
		t.Fatalf("valid bidirectional worktree should resolve to victimRepo: got=%q want=%q", got, want)
	}

	// 2. 跨项目劫持：attackerRepo 伪造 gitdir 指向 victimWTAdmin，但反向指针不指向 attackerRepo/.git -> 安全回退自身！
	if err := os.WriteFile(filepath.Join(attackerRepo, ".git"), []byte("gitdir: "+victimWTAdmin+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := ResolveCanonicalProject(attackerRepo); got == ResolveCanonicalProject(victimRepo) || got != canonicalPath(attackerRepo) {
		t.Fatalf("forged worktree hijacking must fall back to attackerRepo itself: got=%q victim=%q", got, ResolveCanonicalProject(victimRepo))
	}

	// 3. 缺失 <gitDir>/gitdir 反向指针文件 -> 安全回退自身！
	noBackAdmin := filepath.Join(victimGit, "worktrees", "no-back")
	if err := os.MkdirAll(noBackAdmin, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(noBackAdmin, "commondir"), []byte("../..\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(noBackPtrWT, ".git"), []byte("gitdir: "+noBackAdmin+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := ResolveCanonicalProject(noBackPtrWT); got != canonicalPath(noBackPtrWT) {
		t.Fatalf("worktree without back-pointer must fall back to self: got=%q", got)
	}

	// 4. gitdir 指向不存在目录 -> 安全回退自身！
	if err := os.WriteFile(filepath.Join(missingGitDirWT, ".git"), []byte("gitdir: "+filepath.Join(victimGit, "worktrees", "does-not-exist")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := ResolveCanonicalProject(missingGitDirWT); got != canonicalPath(missingGitDirWT) {
		t.Fatalf("worktree pointing to nonexistent gitdir must fall back to self: got=%q", got)
	}

	// 5. gitdir 为符号链接目录 -> 必须拒绝并安全回退自身（Unix）。
	if runtime.GOOS != "windows" {
		symWT := filepath.Join(root, "sym-wt")
		if err := os.MkdirAll(symWT, 0o755); err != nil {
			t.Fatal(err)
		}
		symGitDir := filepath.Join(root, "sym-gitdir")
		if err := os.Symlink(victimWTAdmin, symGitDir); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(symWT, ".git"), []byte("gitdir: "+symGitDir+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if got := ResolveCanonicalProject(symWT); got != canonicalPath(symWT) {
			t.Fatalf("symlink gitdir must be rejected and fall back to self: got=%q", got)
		}
	}
}

func TestSummarizeProjectTOCTOUProtectionAndMetaMerge(t *testing.T) {
	mainRepo := t.TempDir()
	base := time.Date(2026, 7, 5, 10, 0, 0, 0, time.Local)
	clk := newFakeClock(base)
	store := NewStore(t.TempDir(), clk.Now)

	cfg := DefaultSettings()
	cfg.AutoSummarizeEnabled = true
	if err := store.SaveSettings(cfg); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Learn(LearnInput{ProjectCWD: mainRepo, Entry: "保留并发 prompted 元数据"}); err != nil {
		t.Fatal(err)
	}

	src := &stubSessionSource{
		sessions: []EndedSession{{
			ID:      "sess-toctou",
			CWD:     mainRepo,
			EndedAt: base.Add(-20 * time.Hour),
			Messages: []TranscriptMessage{
				{Role: "user", Blocks: []TranscriptBlock{{Type: "text", Text: "测试并发清空与元数据合并"}}},
			},
		}},
	}

	// 场景 1：模型推理期间用户清空项目记忆 -> projectEpoch 递增，返回后严禁把旧结果复活写回磁盘！
	mockClear := &mockSummarizer{
		handler: func(req SummarizeRequest) (SummarizeResult, error) {
			if err := store.ClearProjectMemory(mainRepo, true); err != nil {
				t.Errorf("ClearProjectMemory during summarize: %v", err)
			}
			return SummarizeResult{Content: "## Should Not Resurrect\n- 幽灵记忆"}, nil
		},
	}
	engine1 := NewIdleAutoSummarizer(AutoSummarizerOptions{Store: store, Sessions: src, Summarizer: mockClear, Clock: clk.Now})
	engine1.MarkSessionIdle("s1", mainRepo)
	clk.Advance(6 * time.Minute)
	out1, err := engine1.TickOnce(context.Background())
	if err != nil || out1.Updated || out1.SkippedReason != "project_modified_during_summarize" {
		t.Fatalf("expected skipped after ClearProjectMemory during summarize, got out=%+v err=%v", out1, err)
	}
	if pm, err := store.LoadProjectMemory(mainRepo); err != nil || pm.SummaryRaw != "" {
		t.Fatalf("cleared project memory must NOT be resurrected: pm=%+v err=%v", pm, err)
	}

	// 场景 2：模型推理期间用户关闭自动总结开关 -> 返回后严禁落盘！
	mockDisable := &mockSummarizer{
		handler: func(req SummarizeRequest) (SummarizeResult, error) {
			off := DefaultSettings()
			off.AutoSummarizeEnabled = false
			if err := store.SaveSettings(off); err != nil {
				t.Errorf("SaveSettings off: %v", err)
			}
			return SummarizeResult{Content: "## Should Not Write When Disabled"}, nil
		},
	}
	engine2 := NewIdleAutoSummarizer(AutoSummarizerOptions{Store: store, Sessions: src, Summarizer: mockDisable, Clock: clk.Now})
	engine2.MarkSessionIdle("s2", mainRepo)
	clk.Advance(6 * time.Minute)
	out2, err := engine2.TickOnce(context.Background())
	if err != nil || out2.Updated || out2.SkippedReason != "disabled_during_summarize" {
		t.Fatalf("expected disabled_during_summarize, got out=%+v err=%v", out2, err)
	}
	if pm, err := store.LoadProjectMemory(mainRepo); err != nil || pm.SummaryRaw != "" {
		t.Fatalf("memory must NOT be written after auto-summarize disabled: pm=%+v err=%v", pm, err)
	}

	// 场景 3：模型推理期间 SnapshotForSession 刷新了 LearnedLastPromptedAt -> 合并写回 meta.json 绝不覆盖！
	if err := store.SaveSettings(cfg); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Learn(LearnInput{ProjectCWD: mainRepo, Entry: "必须保留最新进提示词时间"}); err != nil {
		t.Fatal(err)
	}
	var expectedPrompted int64
	mockMerge := &mockSummarizer{
		handler: func(req SummarizeRequest) (SummarizeResult, error) {
			clk.Advance(30 * time.Second)
			expectedPrompted = clk.Now().UnixMilli()
			if _, err := store.SnapshotForSession("sess-concurrent", mainRepo); err != nil {
				t.Errorf("SnapshotForSession: %v", err)
			}
			return SummarizeResult{Content: "## Valid Summary\n- 合并保留元数据"}, nil
		},
	}
	engine3 := NewIdleAutoSummarizer(AutoSummarizerOptions{Store: store, Sessions: src, Summarizer: mockMerge, Clock: clk.Now})
	engine3.MarkSessionIdle("s3", mainRepo)
	clk.Advance(6 * time.Minute)
	out3, err := engine3.TickOnce(context.Background())
	if err != nil || !out3.Updated {
		t.Fatalf("expected summary update, got out=%+v err=%v", out3, err)
	}
	pm3, err := store.LoadProjectMemory(mainRepo)
	if err != nil || pm3.LearnedLastPromptedAt != expectedPrompted || pm3.SummaryRaw == "" {
		t.Fatalf("meta.json merge clobbered concurrent LearnedLastPromptedAt: got=%d want=%d pm=%+v err=%v",
			pm3.LearnedLastPromptedAt, expectedPrompted, pm3, err)
	}
}

func TestDeleteSessionCaseFoldingDeepAncestorsAndEmptySanitizedReplace(t *testing.T) {
	// 1. DeleteSession 从活跃/空闲/待总结 map 彻底删除会话，防止已删活跃会话永久阻塞自动总结。
	clk := newFakeClock(time.Date(2026, 7, 6, 9, 0, 0, 0, time.Local))
	store := NewStore(t.TempDir(), clk.Now)
	engine := NewIdleAutoSummarizer(AutoSummarizerOptions{Store: store, Clock: clk.Now})
	repoA := t.TempDir()
	engine.MarkSessionActive("sess-del-active", repoA)
	engine.MarkSessionIdle("sess-del-idle", repoA)
	engine.DeleteSession("sess-del-active")
	engine.DeleteSession("sess-del-idle")
	engine.mu.Lock()
	activeCnt := len(engine.activeSessions)
	idleCnt := len(engine.idleSessions)
	pendingCnt := len(engine.pendingSessions)
	engine.mu.Unlock()
	if activeCnt != 0 || idleCnt != 0 || pendingCnt != 0 {
		t.Fatalf("DeleteSession left stale entries: active=%d idle=%d pending=%d", activeCnt, idleCnt, pendingCnt)
	}

	// 2. darwin/windows 规范路径与哈希统一折叠大小写。
	for _, goos := range []string{"darwin", "windows"} {
		k1 := projectStorageKeyForOS("/Users/Alice/RepoName", goos)
		k2 := projectStorageKeyForOS("/users/alice/reponame", goos)
		if k1 != k2 {
			t.Fatalf("%s storage key must fold case: %q != %q", goos, k1, k2)
		}
		p1 := canonicalPathForOS("/Users/Alice/RepoName", goos)
		p2 := canonicalPathForOS("/users/alice/reponame", goos)
		if p1 != p2 {
			t.Fatalf("%s canonical path must fold case: %q != %q", goos, p1, p2)
		}
	}

	// 3. 祖先目录遍历深度放宽至 64（测试 20 层深子目录正确定位到仓库根）。
	deepRepo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(deepRepo, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	nested := deepRepo
	for i := 0; i < 20; i++ {
		nested = filepath.Join(nested, "d")
	}
	if err := os.MkdirAll(nested, 0o755); err != nil {
		t.Fatal(err)
	}
	if got, want := ResolveCanonicalProject(nested), ResolveCanonicalProject(deepRepo); got != want {
		t.Fatalf("deep nested subdir (20 levels) must resolve to repo root: got=%q want=%q", got, want)
	}

	// 4. memory_learn: Replace 经清理后为空串（如 "- " 或 "*  "）时必须按新增处理，绝不误覆 entries[0]！
	learnRepo := t.TempDir()
	if _, err := store.Learn(LearnInput{ProjectCWD: learnRepo, Entry: "第一条宝贵教训绝不能被覆盖"}); err != nil {
		t.Fatal(err)
	}
	res, err := store.Learn(LearnInput{
		ProjectCWD: learnRepo,
		Replace:    "  -   ",
		Entry:      "第二条独立新增教训",
	})
	if err != nil || !res.Changed || res.Updated {
		t.Fatalf("empty-after-sanitize Replace must behave as append (Updated=false), got res=%+v err=%v", res, err)
	}
	pm, err := store.LoadProjectMemory(learnRepo)
	if err != nil || len(pm.LearnedEntries) != 2 {
		t.Fatalf("expected 2 entries preserved without clobbering entries[0], got %+v err=%v", pm.LearnedEntries, err)
	}
	if pm.LearnedEntries[0].Content != "第一条宝贵教训绝不能被覆盖" {
		t.Fatalf("entries[0] was unexpectedly clobbered: %+v", pm.LearnedEntries)
	}
}
