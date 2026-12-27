package runtime

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"plume/internal/core/agent"
	"plume/internal/core/agent/runtime/bgjobs"
	"plume/internal/core/workspace"
	"plume/internal/core/workspace/filechanges"
	"plume/internal/core/workspace/sandbox"
	"plume/internal/core/workspace/scratch"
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
	if !IsGitIgnoredPath(ctx, filepath.Join(ws, "gen_out"), nil) {
		t.Fatal("IsGitIgnoredPath 应识别被忽略目录 gen_out")
	}
	if !IsGitIgnoredPath(ctx, filepath.Join(ws, "scratch.tmp"), nil) {
		t.Fatal("IsGitIgnoredPath 应识别被忽略文件 scratch.tmp")
	}
	if IsGitIgnoredPath(ctx, filepath.Join(ws, "keep.go"), nil) {
		t.Fatal("IsGitIgnoredPath 不应误判已跟踪文件 keep.go")
	}

	files, ok := ListGitSearchFiles(ctx, ws, nil)
	if !ok {
		t.Fatal("ListGitSearchFiles 应成功返回清单")
	}
	joined := strings.Join(files, "\n")
	if !strings.Contains(joined, "keep.go") || strings.Contains(joined, "gen_out") || strings.Contains(joined, "scratch.tmp") {
		t.Fatalf("ListGitSearchFiles 应只包含未忽略文件：%v", files)
	}

	argsWithNoIgnore := BuildRipgrepArgs(RipgrepArgsSpec{Pattern: "foo", Root: ws, NoIgnore: true, Limit: 50})
	if !strings.Contains(strings.Join(argsWithNoIgnore, " "), "--no-ignore") {
		t.Fatalf("noIgnore=true 时应追加 --no-ignore：%v", argsWithNoIgnore)
	}
}

func TestBuildRipgrepArgsSpec(t *testing.T) {
	spec := RipgrepArgsSpec{Root: "src", Pattern: "-p", FileType: "go", Limit: 3, Multiline: true, SingleThread: true}
	for mode, want := range map[string]string{"count": "--count --with-filename", "files_with_matches": "--files-with-matches", "content": "--json --max-count 3"} {
		spec.OutputMode = mode
		args := strings.Join(BuildRipgrepArgs(spec), " ")
		for _, flag := range []string{"--no-config --crlf --no-heading --color never", want, "-j 1", "-U --multiline-dotall", "--type go", "--glob !.git -- -p src"} {
			if !strings.Contains(args, flag) {
				t.Errorf("%s 缺少 %q: %s", mode, flag, args)
			}
		}
	}
	spec.OutputMode = "content"
	spec.Offset = 2
	if args := strings.Join(BuildRipgrepArgs(spec), " "); strings.Contains(args, "--max-count") {
		t.Fatal(args)
	}
}
