package runtime

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"plume/internal/core/agent"
	"plume/internal/core/agent/runtime/bgjobs"
	"plume/internal/core/workspace"
	"plume/internal/core/workspace/filechanges"
	"plume/internal/core/workspace/sandbox"
	"plume/internal/core/workspace/scratch"
	"plume/internal/infra/locales"
)

func waitUntilLockCondition(t *testing.T, timeout time.Duration, cond func() bool) bool {
	t.Helper()
	deadline := time.Now().Add(timeout)
	ticker := time.NewTicker(15 * time.Millisecond)
	defer ticker.Stop()
	if cond() {
		return true
	}
	for {
		select {
		case <-ticker.C:
			if cond() {
				return true
			}
			if time.Now().After(deadline) {
				return false
			}
		}
	}
}

func TestRunBashBackgroundAcquiresAndReleasesChangeLock(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell 验证跳过 Windows")
	}
	projA := t.TempDir()
	projB := t.TempDir()
	dataDir := t.TempDir()
	scratchMgr := scratch.NewManager(dataDir)
	fcMgr := filechanges.NewManager(dataDir)
	bgMgr := bgjobs.NewManager(scratchMgr, nil, nil)
	bgMgr.SetPollWaitInterval(0)
	defer bgMgr.CloseAll()

	tc := &agent.ToolContext{
		SessionID:   "sess-bg-lock",
		CallID:      "call-bg-1",
		IsTopLevel:  true,
		Scope:       workspace.Scope{CWD: projA, DataDir: dataDir},
		Permission:  agent.PermissionAuto,
		BgJobs:      bgMgr,
		FileChanges: fcMgr,
	}
	policy := sandbox.Policy{Mode: sandbox.ModeFullAccess}

	// 1. 撤销窗口期禁止启动非只读后台命令。
	relUndo, err := fcMgr.Lock.BeginUndoFor(projA)
	if err != nil {
		t.Fatal(err)
	}
	deniedOut := RunBashBackground(tc, BashExecSpec{
		Command: "touch marker.txt",
		Policy:  policy,
	})
	if !deniedOut.IsError || !strings.Contains(deniedOut.Content, filechanges.ErrUndoBusy.Error()) {
		relUndo()
		t.Fatalf("撤销窗口期启动非只读后台命令应被 ChangeLock 拦截：%#v", deniedOut)
	}
	relUndo()

	// 2. 启动长运行非只读后台命令：运行期间拦截 projA 撤销、放行无关 projB，并在 kill 结束后自动释放锁。
	out := RunBashBackground(tc, BashExecSpec{
		Command: "touch marker.txt; sleep 30",
		Policy:  policy,
	})
	if out.IsError {
		t.Fatalf("启动非只读后台命令失败：%#v", out)
	}
	var det struct {
		JobID string `json:"jobId"`
	}
	if err := json.Unmarshal(out.Details, &det); err != nil || det.JobID == "" {
		t.Fatalf("解析后台 jobId 失败：%s", string(out.Details))
	}

	if _, err := fcMgr.Lock.BeginUndoFor(projA); err != filechanges.ErrUndoRunning {
		t.Fatalf("后台非只读命令运行期间同项目撤销应返回 ErrUndoRunning，got=%v", err)
	}
	relB, err := fcMgr.Lock.BeginUndoFor(projB)
	if err != nil {
		t.Fatalf("无关项目 projB 不应受 projA 后台写锁影响：%v", err)
	}
	relB()

	// 终止后台任务后，ChangeLock 必须自动释放。
	if err := bgMgr.Kill(det.JobID, true); err != nil {
		t.Fatalf("Kill bg job failed: %v", err)
	}
	released := waitUntilLockCondition(t, 3*time.Second, func() bool {
		rel, err := fcMgr.Lock.BeginUndoFor(projA)
		if err != nil {
			return false
		}
		rel()
		return true
	})
	if !released {
		t.Fatal("后台非只读命令结束后超时未释放 ChangeLock")
	}

	// 3. 只读后台命令不应占位 ChangeLock。
	roOut := RunBashBackground(tc, BashExecSpec{
		Command: "ls",
		Policy:  policy,
	})
	if roOut.IsError {
		t.Fatalf("只读后台命令失败：%#v", roOut)
	}
	relRO, err := fcMgr.Lock.BeginUndoFor(projA)
	if err != nil {
		t.Fatalf("只读后台命令不应阻塞 projA 撤销：%v", err)
	}
	relRO()
}

func TestGrepHelperGitIgnoreAndLsFiles(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("环境无 git")
	}
	ws := t.TempDir()
	runGit := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = ws
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v failed: %v %s", args, err, out)
		}
	}
	runGit("init")
	_ = os.WriteFile(filepath.Join(ws, ".gitignore"), []byte("gen_out/\n*.tmp\n"), 0o644)
	_ = os.WriteFile(filepath.Join(ws, "keep.go"), []byte("package main\n"), 0o644)
	_ = os.MkdirAll(filepath.Join(ws, "gen_out"), 0o755)
	_ = os.WriteFile(filepath.Join(ws, "gen_out", "data.txt"), []byte("ignored\n"), 0o644)
	_ = os.WriteFile(filepath.Join(ws, "scratch.tmp"), []byte("ignored\n"), 0o644)
	runGit("add", ".gitignore", "keep.go")
	runGit("commit", "-m", "init")

	ctx := context.Background()
	if ignored, inRepo := workspace.MatchGitIgnorePath(filepath.Join(ws, "gen_out")); !inRepo || !ignored {
		t.Fatal("workspace.MatchGitIgnorePath 应识别被忽略目录 gen_out")
	}
	if ignored, inRepo := workspace.MatchGitIgnorePath(filepath.Join(ws, "scratch.tmp")); !inRepo || !ignored {
		t.Fatal("workspace.MatchGitIgnorePath 应识别被忽略文件 scratch.tmp")
	}
	if ignored, _ := workspace.MatchGitIgnorePath(filepath.Join(ws, "keep.go")); ignored {
		t.Fatal("workspace.MatchGitIgnorePath 不应误判已跟踪文件 keep.go")
	}

	files, ok := workspace.WalkGitSearchFiles(ctx, ws)
	if !ok {
		t.Fatal("workspace.WalkGitSearchFiles 应成功返回清单")
	}
	joined := strings.Join(files, "\n")
	if !strings.Contains(joined, "keep.go") || strings.Contains(joined, "gen_out") || strings.Contains(joined, "scratch.tmp") {
		t.Fatalf("workspace.WalkGitSearchFiles 应只包含未忽略文件：%v", files)
	}

	argsWithNoIgnore := workspace.BuildRipgrepArgs(workspace.RipgrepArgsSpec{Pattern: "foo", Root: ws, NoIgnore: true, Limit: 50})
	if !strings.Contains(strings.Join(argsWithNoIgnore, " "), "--no-ignore") {
		t.Fatalf("noIgnore=true 时应追加 --no-ignore：%v", argsWithNoIgnore)
	}
}

func TestBuildRipgrepArgsSpec(t *testing.T) {
	spec := workspace.RipgrepArgsSpec{Root: "src", Pattern: "-p", FileType: "go", Limit: 3, Multiline: true, SingleThread: true}
	for mode, want := range map[string]string{"count": "--count --with-filename", "files_with_matches": "--files-with-matches", "content": "--json --max-count 3"} {
		spec.OutputMode = mode
		args := strings.Join(workspace.BuildRipgrepArgs(spec), " ")
		for _, flag := range []string{"--no-config --crlf --no-heading --color never", want, "-j 1", "-U --multiline-dotall", "--type go", "--glob !.git -- -p src"} {
			if !strings.Contains(args, flag) {
				t.Errorf("%s 缺少 %q: %s", mode, flag, args)
			}
		}
	}
	spec.OutputMode = "content"
	spec.Offset = 2
	if args := strings.Join(workspace.BuildRipgrepArgs(spec), " "); strings.Contains(args, "--max-count") {
		t.Fatal(args)
	}
}

func TestOnceReleaseIdempotencyAndNil(t *testing.T) {
	if onceRelease(nil) != nil {
		t.Fatal("onceRelease(nil) 应返回 nil")
	}
	var calls atomic.Int32
	rel := onceRelease(func() { calls.Add(1) })
	rel()
	rel()
	if got := calls.Load(); got != 1 {
		t.Fatalf("onceRelease 应保证最多执行一次，got=%d", got)
	}
}

func TestConcurrentManagersSameJobIDIndependentChangeLockRelease(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell 验证跳过 Windows")
	}
	proj1, dataDir1 := t.TempDir(), t.TempDir()
	proj2, dataDir2 := t.TempDir(), t.TempDir()
	fc1 := filechanges.NewManager(dataDir1)
	fc2 := filechanges.NewManager(dataDir2)
	mgr1 := bgjobs.NewManager(scratch.NewManager(dataDir1), nil, nil)
	mgr2 := bgjobs.NewManager(scratch.NewManager(dataDir2), nil, nil)
	mgr1.SetPollWaitInterval(0)
	mgr2.SetPollWaitInterval(0)
	defer mgr1.CloseAll()
	defer mgr2.CloseAll()

	tc1 := &agent.ToolContext{
		SessionID:   "sess-m1",
		CallID:      "call-m1",
		IsTopLevel:  true,
		Scope:       workspace.Scope{CWD: proj1, DataDir: dataDir1},
		Permission:  agent.PermissionAuto,
		BgJobs:      mgr1,
		FileChanges: fc1,
	}
	tc2 := &agent.ToolContext{
		SessionID:   "sess-m2",
		CallID:      "call-m2",
		IsTopLevel:  true,
		Scope:       workspace.Scope{CWD: proj2, DataDir: dataDir2},
		Permission:  agent.PermissionAuto,
		BgJobs:      mgr2,
		FileChanges: fc2,
	}

	policy := sandbox.Policy{Mode: sandbox.ModeFullAccess}
	startCh := make(chan struct{})
	var out1, out2 agent.ToolOutput
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		<-startCh
		out1 = RunBashBackground(tc1, BashExecSpec{Command: "touch m1.txt; sleep 30", Policy: policy})
	}()
	go func() {
		defer wg.Done()
		<-startCh
		out2 = RunBashBackground(tc2, BashExecSpec{Command: "touch m2.txt; sleep 30", Policy: policy})
	}()
	close(startCh)
	wg.Wait()

	if out1.IsError || out2.IsError {
		t.Fatalf("双 Manager 并发启动后台命令失败：out1=%#v out2=%#v", out1, out2)
	}
	var det1, det2 struct {
		JobID string `json:"jobId"`
	}
	if err := json.Unmarshal(out1.Details, &det1); err != nil || det1.JobID != "job-1" {
		t.Fatalf("mgr1 应分配 job-1，got=%s err=%v", string(out1.Details), err)
	}
	if err := json.Unmarshal(out2.Details, &det2); err != nil || det2.JobID != "job-1" {
		t.Fatalf("mgr2 应分配同 ID job-1，got=%s err=%v", string(out2.Details), err)
	}

	if _, err := fc1.Lock.BeginUndoFor(proj1); err != filechanges.ErrUndoRunning {
		t.Fatalf("mgr1 运行期 proj1 撤销应被拦截，got=%v", err)
	}
	if _, err := fc2.Lock.BeginUndoFor(proj2); err != filechanges.ErrUndoRunning {
		t.Fatalf("mgr2 运行期 proj2 撤销应被拦截，got=%v", err)
	}

	reg1 := agent.NewRegistry()
	Register(reg1, Deps{BgJobs: mgr1})
	bo1, _ := reg1.Lookup("bash_output")
	kill1 := bo1.Execute(context.Background(), tc1, mustMarshal(t, map[string]any{"job_id": det1.JobID, "kill": true}))
	if kill1.IsError {
		t.Fatalf("停止 mgr1 job-1 失败：%#v", kill1)
	}

	// 停止 mgr1 的 job-1 后，fc1 必须瞬时释放，而 mgr2 的同 ID job-1 锁绝不能受串扰。
	rel1, err := fc1.Lock.BeginUndoFor(proj1)
	if err != nil {
		t.Fatalf("mgr1 job-1 结束后 fc1 应立即释放 ChangeLock，got=%v", err)
	}
	rel1()
	if _, err := fc2.Lock.BeginUndoFor(proj2); err != filechanges.ErrUndoRunning {
		t.Fatalf("mgr1 job-1 退出不得串扰释放 mgr2 同 ID job-1 的 ChangeLock，got=%v", err)
	}

	reg2 := agent.NewRegistry()
	Register(reg2, Deps{BgJobs: mgr2})
	bo2, _ := reg2.Lookup("bash_output")
	kill2 := bo2.Execute(context.Background(), tc2, mustMarshal(t, map[string]any{"job_id": det2.JobID, "kill": true}))
	if kill2.IsError {
		t.Fatalf("停止 mgr2 job-1 失败：%#v", kill2)
	}
	rel2, err := fc2.Lock.BeginUndoFor(proj2)
	if err != nil {
		t.Fatalf("mgr2 job-1 结束后 fc2 应立即释放 ChangeLock，got=%v", err)
	}
	rel2()
}

func TestBackgroundExitReleasesChangeLockImmediately(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell 验证跳过 Windows")
	}
	proj := t.TempDir()
	dataDir := t.TempDir()
	scratchMgr := scratch.NewManager(dataDir)
	fcMgr := filechanges.NewManager(dataDir)

	deliveredCh := make(chan string, 4)
	bgMgr := bgjobs.NewManager(scratchMgr, func(_, jobID, _ string) {
		deliveredCh <- jobID
	}, nil)
	bgMgr.SetPollWaitInterval(0)
	defer bgMgr.CloseAll()

	reg := agent.NewRegistry()
	Register(reg, Deps{BgJobs: bgMgr})
	boTool, _ := reg.Lookup("bash_output")
	monTool, _ := reg.Lookup("monitor")

	tc := &agent.ToolContext{
		SessionID:   "sess-instant-lock",
		CallID:      "call-instant-1",
		IsTopLevel:  true,
		Scope:       workspace.Scope{CWD: proj, DataDir: dataDir},
		Permission:  agent.PermissionAuto,
		BgJobs:      bgMgr,
		FileChanges: fcMgr,
	}
	policy := sandbox.Policy{Mode: sandbox.ModeFullAccess, WorkspaceRoot: proj}

	// 1. 自然退出送达后瞬时释放 ChangeLock（零轮询等待）。
	out := RunBashBackground(tc, BashExecSpec{
		Command: "touch natural_exit.txt",
		Policy:  policy,
	})
	if out.IsError {
		t.Fatalf("启动短后台任务失败：%#v", out)
	}
	select {
	case <-deliveredCh:
	case <-time.After(5 * time.Second):
		t.Fatal("等待后台任务自然退出送达超时")
	}
	relNatural, err := fcMgr.Lock.BeginUndoFor(proj)
	if err != nil {
		t.Fatalf("后台任务自然退出后应瞬时释放 ChangeLock，got=%v", err)
	}
	relNatural()

	// 2. bash_output(kill=true) 唤醒 <-doneCh 返回后瞬时释放 ChangeLock（零轮询等待）。
	holdOut := RunBashBackground(tc, BashExecSpec{
		Command: "touch hold_kill.txt; sleep 30",
		Policy:  policy,
	})
	if holdOut.IsError {
		t.Fatalf("启动长后台任务失败：%#v", holdOut)
	}
	var holdDet struct {
		JobID string `json:"jobId"`
	}
	if err := json.Unmarshal(holdOut.Details, &holdDet); err != nil || holdDet.JobID == "" {
		t.Fatalf("解析长后台任务 jobId 失败：%s", string(holdOut.Details))
	}
	if _, err := fcMgr.Lock.BeginUndoFor(proj); err != filechanges.ErrUndoRunning {
		t.Fatalf("后台任务运行期应持有 ChangeLock，got=%v", err)
	}
	killOut := boTool.Execute(context.Background(), tc, mustMarshal(t, map[string]any{
		"job_id": holdDet.JobID,
		"kill":   true,
	}))
	if killOut.IsError {
		t.Fatalf("bash_output kill 失败：%#v", killOut)
	}
	relKilled, err := fcMgr.Lock.BeginUndoFor(proj)
	if err != nil {
		t.Fatalf("bash_output kill 返回后应瞬时释放 ChangeLock，got=%v", err)
	}
	relKilled()

	// 3. monitor 非只读命令经 OnDone 在 bash_output kill 返回后瞬时释放 ChangeLock。
	monOut := monTool.Execute(context.Background(), tc, mustMarshal(t, map[string]any{
		"command": "touch monitor_hold.txt; sleep 30",
	}))
	if monOut.IsError {
		t.Fatalf("启动 monitor 失败：%#v", monOut)
	}
	var monDet struct {
		JobID string `json:"jobId"`
	}
	if err := json.Unmarshal(monOut.Details, &monDet); err != nil || monDet.JobID == "" {
		t.Fatalf("解析 monitor jobId 失败：%s", string(monOut.Details))
	}
	if _, err := fcMgr.Lock.BeginUndoFor(proj); err != filechanges.ErrUndoRunning {
		t.Fatalf("monitor 非只读命令运行期应持有 ChangeLock，got=%v", err)
	}
	killMon := boTool.Execute(context.Background(), tc, mustMarshal(t, map[string]any{
		"job_id": monDet.JobID,
		"kill":   true,
	}))
	if killMon.IsError {
		t.Fatalf("停止 monitor 失败：%#v", killMon)
	}
	relMon, err := fcMgr.Lock.BeginUndoFor(proj)
	if err != nil {
		t.Fatalf("monitor 停止后应瞬时释放 ChangeLock，got=%v", err)
	}
	relMon()

	// 4. 前台命令自动转后台成功接力持锁，CloseAll 返回后瞬时释放 ChangeLock。
	autoOut := RunBashForeground(context.Background(), tc, BashExecSpec{
		Command:             "touch auto_handover.txt; sleep 30",
		AutoBackgroundDelay: 80 * time.Millisecond,
		Policy:              policy,
	})
	if autoOut.IsError {
		t.Fatalf("前台自动转后台失败：%#v", autoOut)
	}
	if _, err := fcMgr.Lock.BeginUndoFor(proj); err != filechanges.ErrUndoRunning {
		t.Fatalf("转后台后应无缝继续持有 ChangeLock，got=%v", err)
	}
	bgMgr.CloseAll()
	relClose, err := fcMgr.Lock.BeginUndoFor(proj)
	if err != nil {
		t.Fatalf("CloseAll 返回后应瞬时释放 ChangeLock，got=%v", err)
	}
	relClose()
}

func TestRunBashForegroundAutoBackgroundLockConflictKillsWithoutAdopt(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell 验证跳过 Windows")
	}
	proj := t.TempDir()
	dataDir := t.TempDir()
	scratchMgr := scratch.NewManager(dataDir)
	fcMgr := filechanges.NewManager(dataDir)
	bgMgr := bgjobs.NewManager(scratchMgr, nil, nil)
	bgMgr.SetPollWaitInterval(0)
	defer bgMgr.CloseAll()

	// 模拟同目录存在 Undo 独占锁。
	relUndo, err := fcMgr.Lock.BeginUndoFor(proj)
	if err != nil {
		t.Fatalf("申请同目录 Undo 独占锁失败：%v", err)
	}
	defer relUndo()

	pidFile := filepath.Join(proj, "child.pid")
	cmd := fmt.Sprintf("printf '%%d\\n' $$ > %q; touch conflict.txt; echo ready; sleep 30", pidFile)
	tc := &agent.ToolContext{
		SessionID:  "sess-auto-conflict",
		CallID:     "call-auto-conflict",
		IsTopLevel: true,
		Scope:      workspace.Scope{CWD: proj, DataDir: dataDir},
		Permission: agent.PermissionAuto,
		Scratch:    scratchMgr,
		BgJobs:     bgMgr,
	}

	started := time.Now()
	out := RunBashForeground(context.Background(), tc, BashExecSpec{
		Command:             cmd,
		AutoBackgroundDelay: 250 * time.Millisecond,
		Policy:              sandbox.Policy{Mode: sandbox.ModeFullAccess, WorkspaceRoot: proj},
		FlushLive: func() {
			// 转后台临界点绑定持有同目录 Undo 独占锁的管理器，触发 acquireBackgroundMutation 锁冲突。
			tc.FileChanges = fcMgr
		},
	})
	elapsed := time.Since(started)

	if !out.IsError {
		t.Fatalf("自动转后台遇到同目录锁冲突应返回 IsError=true，got=%#v", out)
	}
	if !strings.Contains(out.Content, filechanges.ErrUndoBusy.Error()) {
		t.Fatalf("错误正文应包含锁冲突信息，got=%q", out.Content)
	}
	wantSummary := locales.ToolSummaryDeniedRun(CommandLabel("", cmd))
	if out.Summary != wantSummary {
		t.Fatalf("Summary 不符：got=%q want=%q", out.Summary, wantSummary)
	}
	if jobs := bgMgr.List(""); len(jobs) != 0 {
		t.Fatalf("锁冲突时严禁调用 Adopt，BgJobs.List 必须为空，got=%+v", jobs)
	}
	if elapsed >= 5*time.Second {
		t.Fatalf("子进程应被立即终止回收而非继续睡眠，elapsed=%s", elapsed)
	}

	rawPID, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatalf("应已写入子进程 PID 文件：%v", err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(rawPID)))
	if err != nil || pid <= 0 {
		t.Fatalf("解析子进程 PID 失败：%q err=%v", string(rawPID), err)
	}
	if err := exec.Command("kill", "-0", strconv.Itoa(pid)).Run(); err == nil {
		t.Fatalf("子进程 pid=%d 应已被终止回收，不应继续存活", pid)
	}
}
