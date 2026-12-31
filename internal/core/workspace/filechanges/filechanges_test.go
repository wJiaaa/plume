package filechanges

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"plume/internal/core/llm"
)

func TestChangeLockConcurrencyAndOverlapRejection(t *testing.T) {
	lock := NewChangeLock()
	relUndo, err := lock.BeginUndoFor("")
	if err != nil {
		t.Fatalf("空闲时 BeginUndoFor 应成功：%v", err)
	}
	if _, err := lock.BeginMutation(); err != ErrUndoBusy {
		t.Fatalf("撤销期 BeginMutation 应返回 ErrUndoBusy，got=%v", err)
	}
	if _, err := lock.BeginPromptFor(""); err != ErrUndoBusy {
		t.Fatalf("撤销期 BeginPromptFor 应返回 ErrUndoBusy，got=%v", err)
	}
	relUndo()

	relMut, err := lock.BeginMutation()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := lock.BeginUndoFor(""); err != ErrUndoRunning {
		t.Fatalf("有在途修改时 BeginUndoFor 应返回 ErrUndoRunning，got=%v", err)
	}
	relMut()

	// 同目录及父子嵌套目录运行中会话拒撤。
	parent := t.TempDir()
	child := filepath.Join(parent, "sub")
	_ = os.MkdirAll(child, 0o755)
	other := t.TempDir()
	if !HasOverlappingRunningSession(parent, []string{child}) {
		t.Fatal("子目录运行中会话应阻断父目录撤销")
	}
	if !HasOverlappingRunningSession(child, []string{parent}) {
		t.Fatal("父目录运行中会话应阻断子目录撤销")
	}
	if HasOverlappingRunningSession(parent, []string{other}) {
		t.Fatal("无关目录运行中会话不应阻断撤销")
	}

	// 并发竞态压测（-race -count=3 验证零数据竞争）。
	var wg sync.WaitGroup
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for k := 0; k < 20; k++ {
				if id%3 == 0 {
					if rel, err := lock.BeginUndoFor(""); err == nil {
						rel()
					}
				} else if id%3 == 1 {
					if rel, err := lock.BeginMutation(); err == nil {
						rel()
					}
				} else {
					if rel, err := lock.BeginPromptFor(""); err == nil {
						rel()
					}
				}
			}
		}(i)
	}
	wg.Wait()
}

func TestToolRecordAggregateUndoForkIsolationAndExternalModifyBlock(t *testing.T) {
	ws := t.TempDir()
	dataDir := t.TempDir()
	mgr := NewManager(dataDir)

	// 1. 新建文件 f1 + 修改已有文件 f2，随后撤销整轮（f1 应删除，f2 恢复原样）。
	f1 := filepath.Join(ws, "new.txt")
	f2 := filepath.Join(ws, "exist.txt")
	_ = os.WriteFile(f2, []byte("line1\nold\n"), 0o644)

	rel1, b1, bs1, w1, err := mgr.CaptureBeforeToolWrite(f1, dataDir)
	if err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(f1, []byte("hello new\n"), 0o644)
	ref1 := mgr.RecordAfterToolWrite("sess-1", ws, f1, b1, bs1, "hello new\n", w1)
	rel1()

	rel2, b2, bs2, w2, err := mgr.CaptureBeforeToolWrite(f2, dataDir)
	if err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(f2, []byte("line1\nnew\n"), 0o644)
	ref2 := mgr.RecordAfterToolWrite("sess-1", ws, f2, b2, bs2, "line1\nnew\n", w2)
	rel2()

	sum := mgr.CollectTurnSummary("sess-1", ws, []*llm.FileChangeRef{ref1, ref2})
	if len(sum.Files) != 2 || !sum.Files[0].CanUndo || !sum.Files[1].CanUndo {
		t.Fatalf("交付汇总异常：%+v", sum)
	}

	// 分叉会话 ID 读不到源会话私有快照（天然隔离）。
	forkSum := mgr.CollectTurnSummary("sess-fork", ws, []*llm.FileChangeRef{ref1, ref2})
	if !forkSum.Unrecorded || len(forkSum.Files) != 0 {
		t.Fatalf("分叉会话不应读到源会话私有快照：%+v", forkSum)
	}

	// 同项目有运行中会话时拒撤。
	allIDs := append(append([]string(nil), ref1.IDs...), ref2.IDs...)
	if _, err := mgr.UndoFiles("sess-1", ws, allIDs, []string{ws}); err != ErrUndoRunning {
		t.Fatalf("同项目他会话运行时应拒撤，got=%v", err)
	}

	// 正常原子回滚：f1 删除、f2 还原。
	restored, err := mgr.UndoFiles("sess-1", ws, allIDs, nil)
	if err != nil || len(restored) != 2 {
		t.Fatalf("原子撤销失败：restored=%v err=%v", restored, err)
	}
	if _, err := os.Stat(f1); !os.IsNotExist(err) {
		t.Fatalf("撤销新建文件后 f1 应被删除")
	}
	got2, _ := os.ReadFile(f2)
	if string(got2) != "line1\nold\n" {
		t.Fatalf("f2 应恢复为原内容，实际=%q", string(got2))
	}

	// 外部修改后预演必须标 ProblemModified 且拒绝撤销。
	rel3, b3, bs3, w3, _ := mgr.CaptureBeforeToolWrite(f2, dataDir)
	_ = os.WriteFile(f2, []byte("line1\nv2\n"), 0o644)
	ref3 := mgr.RecordAfterToolWrite("sess-1", ws, f2, b3, bs3, "line1\nv2\n", w3)
	rel3()
	// C 类保留：确保真实文件系统 mtime 递增以触发外部修改检测。
	time.Sleep(15 * time.Millisecond)
	_ = os.WriteFile(f2, []byte("line1\nuser-edited\n"), 0o644)
	plan := mgr.ComputeRevertPlan("sess-1", ws, []*llm.FileChangeRef{ref3})
	if plan.AllSafe() || len(plan.Files) != 1 || plan.Files[0].Problem != ProblemModified {
		t.Fatalf("外部修改后预演应标 ProblemModified：%+v", plan)
	}
	if _, err := mgr.UndoFiles("sess-1", ws, ref3.IDs, nil); err == nil {
		t.Fatal("外部修改后执行撤销必须拒绝")
	}

	// Forget / Prune 清理验证。
	if err := mgr.Store.Forget("sess-1"); err != nil {
		t.Fatal(err)
	}
	if err := mgr.Store.Prune(nil); err != nil {
		t.Fatal(err)
	}
}

func TestCommandObserverRecordsGitChangesAndDegradesSecretsAndBinary(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("环境无 git")
	}
	ws := t.TempDir()
	dataDir := t.TempDir()
	runGit := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = ws
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v failed: %v %s", args, err, out)
		}
	}
	runGit("init")
	_ = os.WriteFile(filepath.Join(ws, "tracked.txt"), []byte("v1\n"), 0o644)
	runGit("add", "tracked.txt")
	runGit("commit", "-m", "init")

	mgr := NewManager(dataDir)
	obs, err := mgr.BeginCommandObservation(context.Background(), "s-cmd", ws, dataDir)
	if err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(ws, "tracked.txt"), []byte("v2\n"), 0o644)
	_ = os.WriteFile(filepath.Join(ws, ".env"), []byte("API_KEY=secret\n"), 0o600)
	_ = os.WriteFile(filepath.Join(ws, "bin.dat"), []byte{0, 1, 2, 3}, 0o644)
	ref := obs.Finish(context.Background())
	if ref == nil || len(ref.IDs) != 1 || !strings.Contains(ref.Warning, "敏感") || !strings.Contains(ref.Warning, "二进制") {
		t.Fatalf("命令观测应记录普通文件并降级告警密钥/二进制：%+v", ref)
	}
	plan := mgr.ComputeRevertPlan("s-cmd", ws, []*llm.FileChangeRef{ref})
	if plan.AllSafe() || len(plan.Files) != 1 || plan.Files[0].Problem != ProblemCommand {
		t.Fatalf("命令修改的文件应标 ProblemCommand 不可自动撤：%+v", plan)
	}
}

func TestCommandObserverIsActiveAndPreservesFileIdentity(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("环境无 git")
	}
	var nilObs *CommandObserver
	if nilObs.IsActive() {
		t.Fatal("nil CommandObserver.IsActive 应返回 false")
	}
	nonGitDir := t.TempDir()
	dataDir := t.TempDir()
	mgr := NewManager(dataDir)
	nonGitObs, err := mgr.BeginCommandObservation(context.Background(), "s-nongit", nonGitDir, dataDir)
	if err != nil {
		t.Fatal(err)
	}
	if nonGitObs.IsActive() {
		nonGitObs.Finish(context.Background())
		t.Fatal("非 Git 目录 CommandObserver.IsActive 应返回 false")
	}
	nonGitObs.Finish(context.Background())

	ws := t.TempDir()
	runGit := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = ws
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v failed: %v %s", args, err, out)
		}
	}
	runGit("init")
	target := filepath.Join(ws, "a.go")
	_ = os.WriteFile(target, []byte("v0\n"), 0o644)
	runGit("add", "a.go")
	runGit("commit", "-m", "init")
	// 预先制造脏文件，验证启动前采样到的 beforeEnt.stat 与写后 afterEnt.stat 均完整落盘。
	_ = os.WriteFile(target, []byte("v1\n"), 0o644)

	obs, err := mgr.BeginCommandObservation(context.Background(), "s-stat", ws, dataDir)
	if err != nil {
		t.Fatal(err)
	}
	if !obs.IsActive() {
		obs.Finish(context.Background())
		t.Fatal("正常 Git 仓库 CommandObserver.IsActive 应返回 true")
	}
	_ = os.WriteFile(target, []byte("v2-longer\n"), 0o644)
	ref := obs.Finish(context.Background())
	if ref == nil || len(ref.IDs) != 1 {
		t.Fatalf("期望记录 1 条命令观测快照，got=%+v", ref)
	}
	rec, err := mgr.Store.Load("s-stat", ref.IDs[0])
	if err != nil {
		t.Fatalf("Load snapshot: %v", err)
	}
	if rec.BeforeStat == nil || rec.AfterStat == nil {
		t.Fatalf("CommandObserver.Finish 必须保留 BeforeStat 与 AfterStat: %+v", rec)
	}
	if rec.BeforeStat.Size != int64(len("v1\n")) || rec.AfterStat.Size != int64(len("v2-longer\n")) {
		t.Fatalf("BeforeStat/AfterStat 大小不符: before=%+v after=%+v", rec.BeforeStat, rec.AfterStat)
	}
}

func TestCommandObserverPinsPreCommandHeadSHA(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("环境无 git")
	}
	ws := t.TempDir()
	dataDir := t.TempDir()
	runGit := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = ws
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v failed: %v %s", args, err, out)
		}
	}
	runGit("init")
	_ = os.WriteFile(filepath.Join(ws, "a.txt"), []byte("v1\n"), 0o644)
	runGit("add", "a.txt")
	runGit("commit", "-m", "c1")
	_ = os.WriteFile(filepath.Join(ws, "a.txt"), []byte("v2\n"), 0o644)
	_ = os.WriteFile(filepath.Join(ws, "b.txt"), []byte("hello\n"), 0o644)
	runGit("add", "a.txt", "b.txt")
	runGit("commit", "-m", "c2")

	mgr := NewManager(dataDir)

	// 1. 仅执行 git reset --soft HEAD~1（磁盘内容零变化），不应误报任何文件改动。
	obs, err := mgr.BeginCommandObservation(context.Background(), "s-soft-reset", ws, dataDir)
	if err != nil {
		t.Fatal(err)
	}
	runGit("reset", "--soft", "HEAD~1")
	if ref := obs.Finish(context.Background()); ref != nil {
		t.Fatalf("仅移动 HEAD 未改工作区文件时不应记录任何文件变更，got=%+v", ref)
	}

	// 2. 恢复到 c2 后，若同时 reset --soft 且修改了 a.txt，应仅记录 a.txt 且基线为命令前 c2 的 v2。
	runGit("commit", "-m", "c2-recommit")
	obs2, err := mgr.BeginCommandObservation(context.Background(), "s-soft-reset-edit", ws, dataDir)
	if err != nil {
		t.Fatal(err)
	}
	runGit("reset", "--soft", "HEAD~1")
	_ = os.WriteFile(filepath.Join(ws, "a.txt"), []byte("v3\n"), 0o644)
	ref2 := obs2.Finish(context.Background())
	if ref2 == nil || len(ref2.IDs) != 1 || len(ref2.Paths) != 1 || ref2.Paths[0] != "a.txt" {
		t.Fatalf("reset --soft 同时修改 a.txt 时应仅记录 a.txt，got=%+v", ref2)
	}
	sum := mgr.CollectTurnSummary("s-soft-reset-edit", ws, []*llm.FileChangeRef{ref2})
	if len(sum.Files) != 1 || strPtrVal(sum.Files[0].Before) != "v2\n" || strPtrVal(sum.Files[0].After) != "v3\n" {
		t.Fatalf("a.txt 基线应为命令前 HEAD 内容 v2，got=%+v", sum.Files)
	}
}

func TestChangeLockBackgroundMutationPerCWDAndUndoBlock(t *testing.T) {
	projA := t.TempDir()
	projB := t.TempDir()
	lock := NewChangeLock()

	// 1. 撤销进行中禁止启动新的非只读后台命令。
	relUndo, err := lock.BeginUndoFor(projA)
	if err != nil {
		t.Fatalf("BeginUndoFor(projA): %v", err)
	}
	if _, err := lock.BeginBackgroundMutation(projA); err != ErrUndoBusy {
		t.Fatalf("撤销窗口期 BeginBackgroundMutation 应返回 ErrUndoBusy，got=%v", err)
	}
	relUndo()

	// 2. projA 后台写入运行期间：拦截 projA、子目录与全局撤销，但不误拦无关 projB。
	relBg, err := lock.BeginBackgroundMutation(projA)
	if err != nil {
		t.Fatalf("BeginBackgroundMutation(projA): %v", err)
	}
	if _, err := lock.BeginUndoFor(projA); err != ErrUndoRunning {
		t.Fatalf("后台写入运行期间同项目撤销应返回 ErrUndoRunning，got=%v", err)
	}
	if _, err := lock.BeginUndoFor(filepath.Join(projA, "nested")); err != ErrUndoRunning {
		t.Fatalf("后台写入运行期间子目录撤销应返回 ErrUndoRunning，got=%v", err)
	}
	if _, err := lock.BeginUndoFor(""); err != ErrUndoRunning {
		t.Fatalf("后台写入运行期间全局撤销应返回 ErrUndoRunning，got=%v", err)
	}
	relB, err := lock.BeginUndoFor(projB)
	if err != nil {
		t.Fatalf("无关项目 projB 不应被 projA 后台写锁误拦：%v", err)
	}
	relB()

	// 3. 释放后幂等且立即解除 projA 撤销拦截。
	relBg()
	relBg()
	relA, err := lock.BeginUndoFor(projA)
	if err != nil {
		t.Fatalf("后台写锁释放后 projA 撤销应恢复放行：%v", err)
	}
	relA()
}

func TestDefaultWorktreeFileChangesTrackedAndUndoable(t *testing.T) {
	dataDir := filepath.Join(t.TempDir(), ".plume-mygo")
	wtRoot := filepath.Join(dataDir, "worktrees")
	wtDir := filepath.Join(wtRoot, "repo-12345678")
	if err := os.MkdirAll(wtDir, 0o755); err != nil {
		t.Fatal(err)
	}
	appFile := filepath.Join(wtDir, "app.go")
	if err := os.WriteFile(appFile, []byte("package app\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	sessionsJSON := filepath.Join(wtRoot, "sessions.json")
	if err := os.WriteFile(sessionsJSON, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	mgr := NewManager(dataDir)

	// 1. 默认工作树内的文件修改应正常采集快照并支持原子撤销。
	rel, before, beforeStat, warn, err := mgr.CaptureBeforeToolWrite(appFile, dataDir)
	if err != nil {
		t.Fatal(err)
	}
	if warn != "" {
		t.Fatalf("默认工作树内普通源码不应被跳过或告警：warn=%q", warn)
	}
	if err := os.WriteFile(appFile, []byte("package app\n// v2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ref := mgr.RecordAfterToolWrite("sess-wt", wtDir, appFile, before, beforeStat, "package app\n// v2\n", warn)
	rel()
	if ref == nil || len(ref.IDs) != 1 {
		t.Fatalf("默认工作树修改应生成 1 条快照，got=%+v", ref)
	}
	restored, err := mgr.UndoFiles("sess-wt", wtDir, ref.IDs, nil)
	if err != nil || len(restored) != 1 {
		t.Fatalf("默认工作树原子撤销失败：restored=%v err=%v", restored, err)
	}
	got, _ := os.ReadFile(appFile)
	if string(got) != "package app\n" {
		t.Fatalf("撤销后内容未还原，got=%q", string(got))
	}

	// 2. <dataDir>/worktrees/sessions.json 仍按 DataDir 拒绝采集快照。
	relMeta, _, _, warnMeta, err := mgr.CaptureBeforeToolWrite(sessionsJSON, dataDir)
	if err != nil {
		t.Fatal(err)
	}
	relMeta()
	if warnMeta == "" {
		t.Fatal("worktrees 根目录元数据 sessions.json 仍应被拒绝快照并给出提示")
	}
}

func BenchmarkBeginCommandObservation(b *testing.B) {
	if _, err := exec.LookPath("git"); err != nil {
		b.Skip("环境无 git")
	}
	ws := b.TempDir()
	dataDir := b.TempDir()
	runGit := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = ws
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
		if out, err := cmd.CombinedOutput(); err != nil {
			b.Fatalf("git %v failed: %v %s", args, err, out)
		}
	}
	runGit("init")
	for i := 0; i < 10; i++ {
		name := filepath.Join(ws, "file_"+string(rune('a'+i))+".txt")
		if err := os.WriteFile(name, []byte("initial content line 1\ninitial content line 2\n"), 0o644); err != nil {
			b.Fatal(err)
		}
	}
	runGit("add", ".")
	runGit("commit", "-m", "init")
	// 制造 1 个已脏文件，覆盖脏区列表与预采样路径。
	if err := os.WriteFile(filepath.Join(ws, "file_a.txt"), []byte("dirty content before observation\n"), 0o644); err != nil {
		b.Fatal(err)
	}

	mgr := NewManager(dataDir)
	ctx := context.Background()
	canceledCtx, cancel := context.WithCancel(ctx)
	cancel()

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		obs, err := mgr.BeginCommandObservation(ctx, "bench-sess", ws, dataDir)
		if err != nil {
			b.Fatalf("BeginCommandObservation failed: %v", err)
		}
		b.StopTimer()
		obs.Finish(canceledCtx)
		b.StartTimer()
	}
}
