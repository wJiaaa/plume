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
			if _, err := store.DeleteMemory(context.Background(), DeleteMemoryRequest{
				Scope: ScopeProject, ProjectCWD: mainRepo, Confirmed: true, RemoveProjectDir: true,
			}); err != nil {
				t.Errorf("clear project during summarize: %v", err)
			}
			return SummarizeResult{Content: "## Should Not Resurrect\n- 幽灵记忆"}, nil
		},
	}
	engine1 := NewIdleAutoSummarizer(AutoSummarizerOptions{Store: store, Sessions: src, Summarizer: mockClear, Clock: clk.Now})
	engine1.MarkSessionIdle("s1", mainRepo)
	clk.Advance(6 * time.Minute)
	out1, err := engine1.TickOnce(context.Background())
	if err != nil || out1.Updated || out1.SkippedReason != "project_modified_during_summarize" {
		t.Fatalf("expected skipped after clearing project during summarize, got out=%+v err=%v", out1, err)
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

	// 2. darwin/windows 存储键与路径相等比较折叠大小写，但规范路径必须保留真实磁盘大小写。
	for _, goos := range []string{"darwin", "windows"} {
		k1 := projectStorageKeyForOS("/Users/Alice/RepoName", goos)
		k2 := projectStorageKeyForOS("/users/alice/reponame", goos)
		if k1 != k2 {
			t.Fatalf("%s storage key must fold case: %q != %q", goos, k1, k2)
		}
		if !sameCanonicalPathForOS("/Users/Alice/RepoName", "/users/alice/reponame", goos) {
			t.Fatalf("%s path equality fallback must fold case", goos)
		}
	}
	if sameCanonicalPathForOS("/Users/Alice/RepoName", "/users/alice/reponame", "linux") {
		t.Fatalf("linux path equality must remain case-sensitive")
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

func TestResolveCanonicalProjectBlocksLocalSelfConsistentThreeFileAttackAndSupportsBareWorktree(t *testing.T) {
	root := t.TempDir()
	victimRepo := filepath.Join(root, "VictimRepo")
	victimGit := filepath.Join(victimRepo, ".git")
	victimWTAdmin := filepath.Join(victimGit, "worktrees", "legit-wt")
	legitWT := filepath.Join(root, "legit-wt")

	for _, d := range []string{victimGit, victimWTAdmin, legitWT} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(victimWTAdmin, "commondir"), []byte("../..\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(victimWTAdmin, "gitdir"), []byte(filepath.Join(legitWT, ".git")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(legitWT, ".git"), []byte("gitdir: "+victimWTAdmin+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// 合法标准 Git worktree 仍正确归并主仓。
	victimCanon := ResolveCanonicalProject(victimRepo)
	if got := ResolveCanonicalProject(legitWT); got != victimCanon {
		t.Fatalf("legit git worktree should resolve to victimRepo: got=%q want=%q", got, victimCanon)
	}

	// 1. P0-2 核心对抗：攻击者在自有目录构造本地自洽 3 文件 + 伪造 commondir 指向受害者 .git，必须安全回退攻击者自身目录！
	attackerRepo := filepath.Join(root, "attacker")
	fakeWTDir := filepath.Join(attackerRepo, ".fake-wt")
	if err := os.MkdirAll(fakeWTDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(attackerRepo, ".git"), []byte("gitdir: "+fakeWTDir+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(fakeWTDir, "gitdir"), []byte(filepath.Join(attackerRepo, ".git")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(fakeWTDir, "commondir"), []byte(victimGit+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := ResolveCanonicalProject(attackerRepo); got == victimCanon || got != canonicalPath(attackerRepo) {
		t.Fatalf("3-file local self-consistent attack must fall back to attackerRepo: got=%q victim=%q", got, victimCanon)
	}

	// 2. 变体对抗：攻击者将伪造管理目录命名为 worktrees/spoof，仍不在 victim/.git/worktrees 下，必须拦截！
	attacker2 := filepath.Join(root, "attacker2")
	fakeWTDir2 := filepath.Join(attacker2, "worktrees", "spoof")
	if err := os.MkdirAll(fakeWTDir2, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(attacker2, ".git"), []byte("gitdir: "+fakeWTDir2+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(fakeWTDir2, "gitdir"), []byte(filepath.Join(attacker2, ".git")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(fakeWTDir2, "commondir"), []byte(victimGit+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := ResolveCanonicalProject(attacker2); got == victimCanon || got != canonicalPath(attacker2) {
		t.Fatalf("worktrees-named spoof dir must fall back to attacker2: got=%q victim=%q", got, victimCanon)
	}

	// 3. 非 git 普通目录（无 HEAD/objects 且非 .git/*.git）即使内含 worktrees/x 也绝不能被认作主仓！
	nonGitDir := filepath.Join(root, "plain-folder")
	nonGitAdmin := filepath.Join(nonGitDir, "worktrees", "fake")
	nonGitWT := filepath.Join(root, "non-git-wt")
	for _, d := range []string{nonGitAdmin, nonGitWT} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(nonGitAdmin, "commondir"), []byte("../..\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(nonGitAdmin, "gitdir"), []byte(filepath.Join(nonGitWT, ".git")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(nonGitWT, ".git"), []byte("gitdir: "+nonGitAdmin+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := ResolveCanonicalProject(nonGitWT); got != canonicalPath(nonGitWT) {
		t.Fatalf("non-git directory must never be accepted as canonical main repo: got=%q want=%q", got, canonicalPath(nonGitWT))
	}

	// 4. 兼容 bare repo worktree（带 *.git 后缀与无后缀但含 HEAD + objects 两种形态）。
	bareDotGit := filepath.Join(root, "Service.git")
	bareAdmin1 := filepath.Join(bareDotGit, "worktrees", "wt-a")
	bareWT1 := filepath.Join(root, "wt-a")
	for _, d := range []string{filepath.Join(bareDotGit, "objects"), bareAdmin1, bareWT1} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(bareDotGit, "HEAD"), []byte("ref: refs/heads/main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bareAdmin1, "commondir"), []byte("../..\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bareAdmin1, "gitdir"), []byte(filepath.Join(bareWT1, ".git")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bareWT1, ".git"), []byte("gitdir: "+bareAdmin1+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got, want := ResolveCanonicalProject(bareWT1), canonicalPath(bareDotGit); got != want {
		t.Fatalf("bare *.git worktree should resolve to bare repo: got=%q want=%q", got, want)
	}

	bareNoExt := filepath.Join(root, "BarePlain")
	bareAdmin2 := filepath.Join(bareNoExt, "worktrees", "wt-b")
	bareWT2 := filepath.Join(root, "wt-b")
	for _, d := range []string{filepath.Join(bareNoExt, "objects"), bareAdmin2, bareWT2} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(bareNoExt, "HEAD"), []byte("ref: refs/heads/main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bareAdmin2, "commondir"), []byte("../..\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bareAdmin2, "gitdir"), []byte(filepath.Join(bareWT2, ".git")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bareWT2, ".git"), []byte("gitdir: "+bareAdmin2+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got, want := ResolveCanonicalProject(bareWT2), canonicalPath(bareNoExt); got != want {
		t.Fatalf("bare repo with HEAD+objects should resolve to bare repo: got=%q want=%q", got, want)
	}

	// 5. 无 commondir 的合法精简 worktree 仍通过物理归属校验并归并主仓。
	noCommonAdmin := filepath.Join(victimGit, "worktrees", "no-common-wt")
	noCommonWT := filepath.Join(root, "no-common-wt")
	for _, d := range []string{noCommonAdmin, noCommonWT} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(noCommonAdmin, "gitdir"), []byte(filepath.Join(noCommonWT, ".git")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(noCommonWT, ".git"), []byte("gitdir: "+noCommonAdmin+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := ResolveCanonicalProject(noCommonWT); got != victimCanon {
		t.Fatalf("legit worktree without commondir should resolve to victimRepo: got=%q want=%q", got, victimCanon)
	}

	// 6. 中间段软链与软链 commondir 必须拒绝（Unix）。
	if runtime.GOOS != "windows" {
		symParent := filepath.Join(root, "sym-parent-git")
		if err := os.Symlink(victimGit, symParent); err != nil {
			t.Fatal(err)
		}
		symMidWT := filepath.Join(root, "sym-mid-wt")
		if err := os.MkdirAll(symMidWT, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(symMidWT, ".git"), []byte("gitdir: "+filepath.Join(symParent, "worktrees", "legit-wt")+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if got := ResolveCanonicalProject(symMidWT); got != canonicalPath(symMidWT) {
			t.Fatalf("symlink ancestor segment in gitdir must be rejected: got=%q", got)
		}

		// commondir 指向软链目录同样必须拒绝。
		symCommonWT := filepath.Join(root, "sym-common-wt")
		symCommonAdmin := filepath.Join(symCommonWT, ".fake-admin")
		if err := os.MkdirAll(symCommonAdmin, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(symCommonWT, ".git"), []byte("gitdir: "+symCommonAdmin+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(symCommonAdmin, "gitdir"), []byte(filepath.Join(symCommonWT, ".git")+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(symCommonAdmin, "commondir"), []byte(symParent+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if got := ResolveCanonicalProject(symCommonWT); got != canonicalPath(symCommonWT) {
			t.Fatalf("symlink commondir target must be rejected: got=%q", got)
		}
	}
}

func TestMixedCasePathPreservationAndUnicodeCaseFoldRedactionNoPanic(t *testing.T) {
	// 1. P1-5：ResolveCanonicalProject 必须保留真实磁盘大小写（修好 macOS Case-Sensitive APFS）。
	root := t.TempDir()
	mixedRepo := filepath.Join(root, "MixedOrg", "PlumeCaseRepo")
	if err := os.MkdirAll(filepath.Join(mixedRepo, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	gotCanon := ResolveCanonicalProject(mixedRepo)
	if !strings.Contains(gotCanon, filepath.Join("MixedOrg", "PlumeCaseRepo")) {
		t.Fatalf("ResolveCanonicalProject must preserve real disk case, got %q", gotCanon)
	}

	// 2. P2-1：replaceAllCaseAware 遇到大小写变长 Unicode（İ / Ⱥ / Ⱦ）绝不发生 slice bounds out of range panic。
	sample := "前缀 İ Ⱥ Ⱦ /Users/Alice/MixedRepo/cmd/app.go 中间 İȺȾ /USERS/ALICE/MIXEDREPO/pkg/x.go 尾部 İ"
	got := replaceAllCaseAware(sample, "/Users/Alice/MixedRepo/", "./", true)
	want := "前缀 İ Ⱥ Ⱦ ./cmd/app.go 中间 İȺȾ ./pkg/x.go 尾部 İ"
	if got != want {
		t.Fatalf("replaceAllCaseAware mismatch:\n got=%q\nwant=%q", got, want)
	}
	// 替换串含 $1 必须按字面量插入，不能触发正则反向引用；待替换旧串含 İ/Ⱥ/Ⱦ 也不得 panic。
	gotLit := replaceAllCaseAware("İ /Users/Alice/Repo/a.go Ⱥ", "/users/alice/repo/", "$1/", true)
	if gotLit != "İ $1/a.go Ⱥ" {
		t.Fatalf("replaceAllCaseAware must treat replacement literally, got %q", gotLit)
	}
	gotUniOld := replaceAllCaseAware("位于 /Users/ȺȾİ/Repo/main.go 的文件", "/users/ⱥⱦİ/repo/", "./", true)
	if gotUniOld != "位于 ./main.go 的文件" {
		t.Fatalf("replaceAllCaseAware with unicode oldStr mismatch: got %q", gotUniOld)
	}

	// 3. Store.Learn 端到端脱敏含 İ/Ⱥ/Ⱦ 与工作区绝对路径的教训，不 panic 且正确脱敏。
	store := NewStore(t.TempDir(), newFakeClock(time.Now()).Now)
	res, err := store.Learn(LearnInput{
		ProjectCWD: mixedRepo,
		Entry:      "处理土耳其字符 İ 和 Ⱥ Ⱦ 时参考 " + filepath.Join(mixedRepo, "docs", "i18n.md"),
	})
	if err != nil || !res.Changed {
		t.Fatalf("Learn with İ/Ⱥ/Ⱦ failed: res=%+v err=%v", res, err)
	}
	if strings.Contains(res.Entry, mixedRepo) || !strings.Contains(res.Entry, "./docs/i18n.md") || !strings.Contains(res.Entry, "İ") || !strings.Contains(res.Entry, "Ⱥ") {
		t.Fatalf("Learn unicode redaction unexpected: %q", res.Entry)
	}
}
