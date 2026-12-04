package scripts

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"plume/internal/core/agent/runtime/bgjobs"
)

type mockTermExec struct {
	lastOpts  bgjobs.TerminalRunOptions
	runErr    error
	compCh    chan bgjobs.TerminalExitResult
	closedTag string
}

func (m *mockTermExec) Run(_ context.Context, opts bgjobs.TerminalRunOptions) (bgjobs.TerminalRunResult, error) {
	m.lastOpts = opts
	if m.runErr != nil {
		return bgjobs.TerminalRunResult{}, m.runErr
	}
	return bgjobs.TerminalRunResult{TabID: "tab-1", Completion: m.compCh}, nil
}

func (m *mockTermExec) Reveal(_, _ string) {}
func (m *mockTermExec) CloseByTag(_, tag string) {
	m.closedTag = tag
}

func TestScriptsStoreInvariantsRepoImportDedupeAndReset(t *testing.T) {
	dataDir := t.TempDir()
	st := NewStore(dataDir)

	// 1. 同列表至多一条 RunOnWorktreeCreate，WaitForSetup 跟随，AutoOpenPreview 依赖 PreviewURL。
	err := st.SetGlobal([]ProjectScript{
		{ID: "a", Name: "Init 1", Command: "npm i", Icon: IconConfigure, RunOnWorktreeCreate: true, WaitForSetup: true},
		{ID: "b", Name: "Init 2", Command: "pnpm i", Icon: IconBuild, RunOnWorktreeCreate: true, WaitForSetup: true, AutoOpenPreview: true},
	}, "b")
	if err != nil {
		t.Fatal(err)
	}
	got := st.Global()
	if got[0].RunOnWorktreeCreate || got[0].WaitForSetup {
		t.Fatalf("旧项 RunOnWorktreeCreate 与 WaitForSetup 应被自动清除：%+v", got[0])
	}
	if !got[1].RunOnWorktreeCreate || !got[1].WaitForSetup || got[1].AutoOpenPreview {
		t.Fatalf("新项互斥不变量与无 URL 禁自动预览异常：%+v", got[1])
	}

	// 2. .plume/scripts.json 只读解析、非法 JSON 报错与命令/忽略大小写名去重。
	repoDir := t.TempDir()
	plumeDir := filepath.Join(repoDir, ".plume")
	if err := os.MkdirAll(plumeDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(plumeDir, "scripts.json"), []byte(`{"scripts":[
		{"name":"init 1","command":"other","icon":"play"},
		{"name":"Unique Name","command":"pnpm i","icon":"play"},
		{"name":"Dev Server","command":"npm run dev","icon":"play","previewUrl":"http://localhost:3000"}
	]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	res := LoadRepoScripts(repoDir)
	if res.Status != RepoScriptsOK || len(res.Scripts) != 3 {
		t.Fatalf("读取合法 .plume/scripts.json 失败：%+v", res)
	}
	importable := FilterImportableScripts(got, res.Scripts)
	if len(importable) != 1 || importable[0].Name != "Dev Server" {
		t.Fatalf("应按命令原文与忽略大小写名称双向去重，仅剩 Dev Server：%+v", importable)
	}

	// 3. 项目独立覆写与重置回全局默认。
	if err := st.SetForProject("proj-1", importable, ""); err != nil {
		t.Fatal(err)
	}
	eff, overridden := st.EffectiveForProject("proj-1")
	if !overridden || len(eff) != 1 || eff[0].Name != "Dev Server" {
		t.Fatalf("项目覆写应生效：overridden=%v eff=%+v", overridden, eff)
	}
	if err := st.ResetProject("proj-1"); err != nil {
		t.Fatal(err)
	}
	eff2, overridden2 := st.EffectiveForProject("proj-1")
	if overridden2 || len(eff2) != 2 {
		t.Fatalf("重置后应重新继承全局默认：overridden=%v len=%d", overridden2, len(eff2))
	}
}

func TestWorktreeInitRunnerSyncBarrierEnvAndCmdExeError(t *testing.T) {
	st := NewStore(t.TempDir())
	if err := st.SetForProject("p1", []ProjectScript{
		{ID: "setup", Name: "Install deps", Command: "pnpm i", Icon: IconConfigure, RunOnWorktreeCreate: true, WaitForSetup: true, StopOnArchive: true},
	}, "setup"); err != nil {
		t.Fatal(err)
	}

	// 1. 同步屏障：等待条激活 → 退出码 0 释放 → 等待条关闭，且注入 PLUME_PROJECT_ROOT 与 PLUME_WORKTREE_PATH。
	compCh := make(chan bgjobs.TerminalExitResult, 1)
	mock := &mockTermExec{compCh: compCh}
	runner := &DefaultWorktreeInitRunner{Store: st, Executor: mock}

	var states []SetupBarState
	doneCh := make(chan WorktreeInitOutcome, 1)
	errCh := make(chan error, 1)
	go func() {
		out, err := runner.RunWorktreeInit(context.Background(), WorktreeInitRequest{
			SessionID:    "sess-wt",
			ProjectID:    "p1",
			ProjectRoot:  "/repo",
			WorktreePath: "/repo-wt-1",
		}, func(s SetupBarState) {
			states = append(states, s)
		})
		doneCh <- out
		errCh <- err
	}()

	compCh <- bgjobs.TerminalExitResult{ExitCode: 0, HasCode: true}
	out := <-doneCh
	if err := <-errCh; err != nil {
		t.Fatalf("同步屏障执行失败：%v", err)
	}
	if !out.Waited || !out.HasCode || out.ExitCode != 0 || out.NoticeLvl != "" {
		t.Fatalf("期望 0 退出码无报错：%+v", out)
	}
	if mock.lastOpts.Env["PLUME_PROJECT_ROOT"] != "/repo" || mock.lastOpts.Env["PLUME_WORKTREE_PATH"] != "/repo-wt-1" {
		t.Fatalf("工作树环境变量注入异常：%+v", mock.lastOpts.Env)
	}
	if mock.lastOpts.Tag != StopOnArchiveTag || mock.lastOpts.ReuseIdle {
		t.Fatalf("工作树脚本应带独立标签且不复用空闲终端：%+v", mock.lastOpts)
	}
	if len(states) != 2 || !states[0].Active || states[1].Active {
		t.Fatalf("同步等待条应成对激活与清除：%+v", states)
	}

	// 2. cmd.exe 明确报错透传。
	mockCmdErr := &mockTermExec{runErr: bgjobs.ErrCmdExeWaitUnsupported}
	runnerCmdErr := &DefaultWorktreeInitRunner{Store: st, Executor: mockCmdErr}
	if _, err := runnerCmdErr.RunWorktreeInit(context.Background(), WorktreeInitRequest{
		SessionID: "sess-wt", ProjectID: "p1", ProjectRoot: "/repo", WorktreePath: "/repo-wt-2",
	}, nil); !errors.Is(err, bgjobs.ErrCmdExeWaitUnsupported) {
		t.Fatalf("cmd.exe waitForExit 应透传明确错误，got=%v", err)
	}
}
