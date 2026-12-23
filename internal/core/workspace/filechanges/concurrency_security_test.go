package filechanges

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"plume/internal/core/llm"
)

func TestChangeLockUndoRollbackAndPruneGrace(t *testing.T) {
	// 1. 按项目 CWD 的 ChangeLock：无关项目运行中绝不阻断本项目的 Undo；同项目/子目录正确阻断。
	projA := t.TempDir()
	projB := t.TempDir()
	lock := NewChangeLock()
	relA, err := lock.BeginPromptFor(projA)
	if err != nil {
		t.Fatalf("BeginPromptFor(projA) 失败：%v", err)
	}
	if _, err := lock.BeginUndoFor(projA); err != ErrUndoRunning {
		t.Fatalf("同项目运行中应拒绝 Undo，实际 err=%v", err)
	}
	if _, err := lock.BeginUndoFor(filepath.Join(projA, "sub")); err != ErrUndoRunning {
		t.Fatalf("嵌套子目录运行中应拒绝 Undo，实际 err=%v", err)
	}
	relUndoB, err := lock.BeginUndoFor(projB)
	if err != nil {
		t.Fatalf("无关项目 projB 应允许 Undo，不因 projA 运行而误锁：%v", err)
	}
	relUndoB()
	relA()

	// 2. CaptureBeforeToolWrite 遇二进制原文件返回降级警告，绝不记空快照误删原文件。
	dataDir := t.TempDir()
	mgr := NewManager(dataDir)
	binFile := filepath.Join(projA, "blob.dat")
	if err := os.WriteFile(binFile, []byte{0x00, 0x01, 0xFF, 0xFE}, 0o644); err != nil {
		t.Fatal(err)
	}
	relMut, before, _, warn, err := mgr.CaptureBeforeToolWrite(binFile, dataDir)
	if err != nil {
		t.Fatalf("CaptureBeforeToolWrite 失败：%v", err)
	}
	relMut()
	if warn == "" || before != nil {
		t.Fatalf("二进制原文件必须返回降级警告且不保存快照：before=%v warn=%q", before, warn)
	}

	// 3. cwd == "" 拒绝自动回滚；中间父目录换成软链拒绝回滚；UndoFilesWithRollback 补偿有效。
	subDir := filepath.Join(projA, "pkg")
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatal(err)
	}
	fPath := filepath.Join(subDir, "a.txt")
	if err := os.WriteFile(fPath, []byte("v1"), 0o644); err != nil {
		t.Fatal(err)
	}
	relM, bSnap, bStat, pWarn, err := mgr.CaptureBeforeToolWrite(fPath, dataDir)
	if err != nil || pWarn != "" {
		t.Fatalf("采样失败：err=%v warn=%q", err, pWarn)
	}
	if err := os.WriteFile(fPath, []byte("v2"), 0o644); err != nil {
		t.Fatal(err)
	}
	relM()
	ref := mgr.RecordAfterToolWrite("s1", projA, fPath, bSnap, bStat, "v2", "")
	if ref == nil || len(ref.IDs) != 1 {
		t.Fatalf("应记录一条快照：%+v", ref)
	}
	if _, err := mgr.UndoFiles("s1", "", ref.IDs, nil); err == nil {
		t.Fatal("cwd 为空时必须拒绝自动回滚")
	}

	// 验证撤销成功 + 模拟数据库截断失败调用 rollback 逆序复原为 v2。
	paths, rollback, err := mgr.UndoFilesWithRollback("s1", projA, ref.IDs, nil)
	if err != nil || len(paths) != 1 {
		t.Fatalf("UndoFilesWithRollback 失败：paths=%v err=%v", paths, err)
	}
	if raw, _ := os.ReadFile(fPath); string(raw) != "v1" {
		t.Fatalf("撤回后应为 v1，实际=%q", string(raw))
	}
	if err := rollback(); err != nil {
		t.Fatalf("补偿回滚失败：%v", err)
	}
	if raw, _ := os.ReadFile(fPath); string(raw) != "v2" {
		t.Fatalf("补偿后应恢复为 v2，实际=%q", string(raw))
	}

	// 验证撤销删除前若目标路径已被外部重新创建，拒绝覆写。
	oldTxt := "deleted-body"
	delID, err := mgr.Store.Record("s1", filepath.Join(projA, "ghost.txt"), &oldTxt, nil, SourceTool, nil, nil)
	if err != nil || delID == "" {
		t.Fatalf("记录删除快照失败：%v", err)
	}
	if err := os.WriteFile(filepath.Join(projA, "ghost.txt"), []byte("user-new-file"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.UndoFiles("s1", projA, []string{delID}, nil); err == nil {
		t.Fatal("撤销删除前若目标路径已存在外部新建文件，必须拒绝覆写")
	}
	if raw, _ := os.ReadFile(filepath.Join(projA, "ghost.txt")); string(raw) != "user-new-file" {
		t.Fatalf("外部新建文件被破坏：%q", string(raw))
	}

	// 4. 中间祖先目录替换为软链时必须拒绝回滚。
	outside := t.TempDir()
	_ = os.RemoveAll(subDir)
	if err := os.Symlink(outside, subDir); err != nil {
		t.Fatal(err)
	}
	if verifyNoSymlinkAncestors(projA, fPath) {
		t.Fatal("中间父目录替换为软链后 verifyNoSymlinkAncestors 必须返回 false")
	}

	// 5. Prune 宽限期保护刚新建的目录不被误删。
	s2ID, _ := mgr.Store.Record("s-brand-new", filepath.Join(projB, "x.txt"), nil, &oldTxt, SourceTool, nil, nil)
	if s2ID == "" {
		t.Fatal("记录 s-brand-new 失败")
	}
	if err := mgr.Store.Prune(nil); err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.Store.Load("s-brand-new", s2ID); err != nil {
		t.Fatalf("60s 宽限期内的新快照目录不应被 Prune 误删：%v", err)
	}
	// 将目录 mtime 改老后 Prune 才清理。
	oldDir := sessionHashDir(dataDir, "s-brand-new")
	oldTime := time.Now().Add(-5 * time.Minute)
	_ = os.Chtimes(oldDir, oldTime, oldTime)
	if err := mgr.Store.Prune(nil); err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.Store.Load("s-brand-new", s2ID); err == nil {
		t.Fatal("超过宽限期的孤儿快照目录应被 Prune 清理")
	}
}

func TestCommandObserverSubdirRepoAndPreExistingDirtyEnv(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("环境缺少 git")
	}
	repo := t.TempDir()
	runGit := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v 失败：%v %s", args, err, out)
		}
	}
	runGit("init")
	runGit("config", "user.email", "test@example.com")
	runGit("config", "user.name", "tester")
	sub := filepath.Join(repo, "sub")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sub, "hello.txt"), []byte("v1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit("add", ".")
	runGit("commit", "-m", "init")

	// 命令运行前已存在未改动的脏 .env 文件。
	if err := os.WriteFile(filepath.Join(sub, ".env"), []byte("SECRET=1\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	mgr := NewManager(t.TempDir())
	obs, err := mgr.BeginCommandObservation(context.Background(), "s-sub", sub, "")
	if err != nil || obs == nil {
		t.Fatalf("BeginCommandObservation 失败：%v", err)
	}
	// 命令仅改了 sub/hello.txt，未碰 .env。
	if err := os.WriteFile(filepath.Join(sub, "hello.txt"), []byte("v2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ref := obs.Finish(context.Background())
	if ref == nil || len(ref.IDs) != 1 {
		t.Fatalf("子目录仓库应精准记录 hello.txt 变更：%+v", ref)
	}
	if ref.Warning != "" {
		t.Fatalf("命令未碰已有脏 .env，不应产生假警告封死整轮撤回：%q", ref.Warning)
	}
}

func TestChangeLockEmptyCWDMutexAndUndoWithCommit(t *testing.T) {
	// 1. 空 CWD 自由会话必须与任意项目撤销严格互斥，反之亦然（防止 Canonical("")=="." 漏判）。
	lock := NewChangeLock()
	relPrompt, err := lock.BeginPromptFor("")
	if err != nil {
		t.Fatalf("BeginPromptFor: %v", err)
	}
	if _, uerr := lock.BeginUndoFor(t.TempDir()); uerr != ErrUndoRunning {
		t.Fatalf("空 CWD 在途回合存在时任意项目撤销必须被拦截，实际=%v", uerr)
	}
	relPrompt()

	proj := t.TempDir()
	relProj, err := lock.BeginPromptFor(proj)
	if err != nil {
		t.Fatalf("BeginPromptFor: %v", err)
	}
	if _, uerr := lock.BeginUndoFor(""); uerr != ErrUndoRunning {
		t.Fatalf("项目在途回合存在时全局 BeginUndoFor 必须被拦截，实际=%v", uerr)
	}
	relProj()

	// 2. UndoFilesWithCommit 持单把独占锁执行回滚 + commit；commit 失败时在同锁内自动复原磁盘。
	mgr := NewManager(t.TempDir())
	target := filepath.Join(proj, "a.txt")
	_ = os.WriteFile(target, []byte("v1"), 0o644)
	rel, before, beforeStat, warn, err := mgr.CaptureBeforeToolWrite(target, "")
	if err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(target, []byte("v2"), 0o644)
	ref := mgr.RecordAfterToolWrite("s-commit", proj, target, before, beforeStat, "v2", warn)
	rel()

	commitErr := context.DeadlineExceeded
	_, err = mgr.UndoFilesWithCommit("s-commit", proj, ref.IDs, nil, func() error {
		// 在 commit 回调内部 ChangeLock 仍必须处于锁定状态。
		if !mgr.Lock.IsUndoing() {
			t.Errorf("commit 执行期间必须保持 ChangeLock 独占撤销锁")
		}
		return commitErr
	})
	if err == nil {
		t.Fatalf("commit 失败应向上返回错误")
	}
	got, _ := os.ReadFile(target)
	if string(got) != "v2" {
		t.Fatalf("commit 失败后同锁补偿应将磁盘复原回 v2，实际=%q", string(got))
	}
}

func TestSymlinkAncestorsPreCanonicalLstatAndHardlinkUndoProtection(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink/hardlink unix regression")
	}
	ws := t.TempDir()
	outside := t.TempDir()
	dataDir := t.TempDir()
	mgr := NewManager(dataDir)

	// 1. sampleFileForObservation 必须拒绝中间祖先目录含符号链接的文件，绝不读取外部内容。
	outsideFile := filepath.Join(outside, "ext.txt")
	if err := os.WriteFile(outsideFile, []byte("secret-outside"), 0o600); err != nil {
		t.Fatal(err)
	}
	linkDir := filepath.Join(ws, "linked_sub")
	if err := os.Symlink(outside, linkDir); err != nil {
		t.Fatal(err)
	}
	ent, n, warn := sampleFileForObservation(ws, filepath.Join(linkDir, "ext.txt"), dataDir)
	if ent.content != nil || ent.skipped != "nonregular" || n != 0 || warn == "" {
		t.Fatalf("中间祖先软链文件必须跳过采样：ent=%+v n=%d warn=%q", ent, n, warn)
	}

	// 2. CaptureBeforeToolWrite 必须在 Canonical 前执行 os.Lstat，识别目标软链并降级警告（不得解引用后读出外部内容）。
	symFile := filepath.Join(ws, "sym.txt")
	if err := os.Symlink(outsideFile, symFile); err != nil {
		t.Fatal(err)
	}
	release, before, _, capWarn, err := mgr.CaptureBeforeToolWrite(symFile, dataDir)
	if err != nil {
		t.Fatalf("CaptureBeforeToolWrite 意外失败：%v", err)
	}
	release()
	if before != nil || capWarn == "" {
		t.Fatalf("符号链接目标必须在 Canonical 前被 Lstat 拦下并降级：before=%v warn=%q", before, capWarn)
	}

	// 3. 撤销校验检测到 Nlink > 1 硬链接时必须降级拒绝自动撤销。
	realFile := filepath.Join(ws, "doc.txt")
	if err := os.WriteFile(realFile, []byte("v1"), 0o600); err != nil {
		t.Fatal(err)
	}
	rel, beforePtr, beforeStat, preWarn, err := mgr.CaptureBeforeToolWrite(realFile, dataDir)
	if err != nil || preWarn != "" {
		t.Fatalf("正常文件采样失败：warn=%q err=%v", preWarn, err)
	}
	if err := os.WriteFile(realFile, []byte("v2"), 0o600); err != nil {
		rel()
		t.Fatal(err)
	}
	ref := mgr.RecordAfterToolWrite("s1", ws, realFile, beforePtr, beforeStat, "v2", preWarn)
	rel()
	if ref == nil || len(ref.IDs) != 1 {
		t.Fatalf("正常写入应记录快照：ref=%+v", ref)
	}

	// 写入后为该文件添加硬链接（使 Nlink == 2），预演与执行撤销均须降级保护拒绝。
	hardlink := filepath.Join(ws, "doc_hardlink.txt")
	if err := os.Link(realFile, hardlink); err != nil {
		t.Fatal(err)
	}
	plan := mgr.ComputeRevertPlan("s1", ws, []*llm.FileChangeRef{ref})
	if plan.AllSafe() || len(plan.Files) != 1 || plan.Files[0].Problem != ProblemOutside {
		t.Fatalf("硬链接文件预演应降级为 ProblemOutside：plan=%+v", plan)
	}
	if _, err := mgr.UndoFiles("s1", ws, ref.IDs, nil); err == nil {
		t.Fatal("含硬链接的目标文件绝不可自动撤销")
	}
	gotRaw, err := os.ReadFile(realFile)
	if err != nil || string(gotRaw) != "v2" {
		t.Fatalf("拒绝撤销后文件内容应保持 v2，got=%q err=%v", string(gotRaw), err)
	}
}
