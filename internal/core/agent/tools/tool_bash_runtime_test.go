package tools

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"plume/internal/core/agent"
	"plume/internal/core/agent/runtime/bgjobs"
	toolsruntime "plume/internal/core/agent/tools/runtime"
	"plume/internal/core/workspace"
	"plume/internal/core/workspace/scratch"
)

func waitCond(t *testing.T, timeout time.Duration, fn func() bool, desc string) {
	t.Helper()
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	tick := time.NewTicker(20 * time.Millisecond)
	defer tick.Stop()
	for {
		if fn() {
			return
		}
		select {
		case <-deadline.C:
			t.Fatalf("等待超时：%s", desc)
		case <-tick.C:
		}
	}
}

func TestBashRerouteTwoLayersAndAllowlist(t *testing.T) {
	ws := t.TempDir()
	dataDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(ws, "sample.txt"), []byte("alpha\nbeta\ngamma\ndelta\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	tc := &agent.ToolContext{
		SessionID:  "sess-reroute",
		Scope:      workspace.Scope{CWD: ws, DataDir: dataDir},
		Permission: agent.PermissionAuto,
	}

	// Layer 1：无歧义 cat / ls / rg 当场改道专用工具。
	catOut := (bashTool{}).Execute(context.Background(), tc, json.RawMessage(`{"command":"cat sample.txt"}`))
	if catOut.IsError || !strings.Contains(catOut.Content, "alpha") || !strings.Contains(catOut.Content, "[Executed with read;") {
		t.Fatalf("cat 应直接改道 read：%#v", catOut)
	}
	lsOut := (bashTool{}).Execute(context.Background(), tc, json.RawMessage(`{"command":"ls"}`))
	if lsOut.IsError || !strings.Contains(lsOut.Content, "sample.txt") || !strings.Contains(lsOut.Content, "[Executed with ls;") {
		t.Fatalf("ls 应直接改道 ls：%#v", lsOut)
	}
	rgOut := (bashTool{}).Execute(context.Background(), tc, json.RawMessage(`{"command":"rg beta sample.txt"}`))
	if rgOut.IsError || !strings.Contains(rgOut.Content, "sample.txt:2:") || !strings.Contains(rgOut.Content, "[Executed with grep;") {
		t.Fatalf("rg 应直接改道 grep：%#v", rgOut)
	}

	// Layer 2：拦截 head / sed -n / find / cd && ls。
	for _, tcCase := range []struct {
		cmd  string
		want string
	}{
		{cmd: "head -n 2 sample.txt", want: "`read`"},
		{cmd: "sed -n '1,2p' sample.txt", want: "`read`"},
		{cmd: "find . -name '*.txt'", want: "`glob`"},
		{cmd: "cd . && ls -lh", want: "do not follow `cd`"},
	} {
		out := (bashTool{}).Execute(context.Background(), tc, mustJSON(t, map[string]any{"command": tcCase.cmd}))
		if !out.IsError || !strings.Contains(out.Content, tcCase.want) {
			t.Fatalf("命令 %q 应被拦截建议改道（期望含 %q），实际：%#v", tcCase.cmd, tcCase.want, out)
		}
	}

	// 白名单放行：tail / grep -c / ls -t / fgrep 不拦截。
	if runtime.GOOS != "windows" {
		for _, cmd := range []string{"tail -n 2 sample.txt", "grep -c beta sample.txt", "ls -t", "fgrep beta sample.txt"} {
			out := (bashTool{}).Execute(context.Background(), tc, mustJSON(t, map[string]any{"command": cmd}))
			if out.IsError {
				t.Fatalf("白名单命令 %q 应放行执行，实际报错：%#v", cmd, out)
			}
		}
	}
}

func TestBashScratchLogOutputBufferExitCodesAndBundledRGPath(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell 验证跳过 Windows")
	}
	ws := t.TempDir()
	dataDir := t.TempDir()
	scratchMgr := scratch.NewManager(dataDir)
	sessDir, err := scratchMgr.EnsureSessionDir("sess-bash-log")
	if err != nil {
		t.Fatal(err)
	}

	// 伪造随包 rg 路径以校验 PATH 末尾附带其目录。
	rgDir := filepath.Join(t.TempDir(), "bundled-rg-bin")
	if err := os.MkdirAll(rgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	fakeRG := filepath.Join(rgDir, "rg")
	if err := os.WriteFile(fakeRG, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PLUME_RIPGREP", fakeRG)

	tc := &agent.ToolContext{
		SessionID:  "sess-bash-log",
		Scope:      workspace.Scope{CWD: ws, DataDir: dataDir, ScratchDirs: []string{sessDir}},
		Permission: agent.PermissionAuto,
		Scratch:    scratchMgr,
	}

	// 1. 验证 PATH 末尾附随包 rg 目录。
	pathOut := (bashTool{}).Execute(context.Background(), tc, mustJSON(t, map[string]any{"command": "printf '%s' \"$PATH\""}))
	if pathOut.IsError || !strings.Contains(pathOut.Content, rgDir) {
		t.Fatalf("bash PATH 应包含随包 rg 目录 %q，实际：%#v", rgDir, pathOut)
	}

	// 2. 验证完整输出落盘 scratch/tool-output (0600) + 35.4k 截断 + 错误行摘录 + full output 指针。
	script := `i=0; while [ $i -lt 900 ]; do if [ $i -eq 450 ]; then echo "FATAL: boom at line 450"; else echo "normal output line $i padding xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx"; fi; i=$((i+1)); done`
	bigOut := (bashTool{}).Execute(context.Background(), tc, mustJSON(t, map[string]any{"command": script}))
	if bigOut.IsError {
		t.Fatalf("大数据量命令不应失败：%#v", bigOut)
	}
	if !strings.Contains(bigOut.Content, "FATAL: boom at line 450") {
		t.Fatalf("截断输出应保留中段错误行上下文：%s", bigOut.Content)
	}
	if !strings.Contains(bigOut.Content, "[full output:") {
		t.Fatalf("超长截断输出应附带完整日志路径指针：%s", bigOut.Content)
	}
	var det struct {
		OutputPath string `json:"outputPath"`
	}
	if err := json.Unmarshal(bigOut.Details, &det); err != nil || det.OutputPath == "" {
		t.Fatalf("Details 应记录 outputPath：%s", string(bigOut.Details))
	}
	info, err := os.Stat(det.OutputPath)
	if err != nil {
		t.Fatalf("完整输出日志文件不存在：%v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("tool-output 日志权限应为 0600，实际 %o", info.Mode().Perm())
	}

	// 3. 验证 POSIX 退出码语义：grep 无命中退码 1 非错误；127 报 command not found。
	if err := os.WriteFile(filepath.Join(ws, "hay.txt"), []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	noMatch := (bashTool{}).Execute(context.Background(), tc, mustJSON(t, map[string]any{"command": "grep -c NEVER_MATCH hay.txt"}))
	if noMatch.IsError || !strings.Contains(noMatch.Content, "no matches found") {
		t.Fatalf("grep 退码 1 不应视为失败：%#v", noMatch)
	}
	notFound := (bashTool{}).Execute(context.Background(), tc, mustJSON(t, map[string]any{"command": "plume_nonexistent_cmd_xyz_123"}))
	if !notFound.IsError || !strings.Contains(notFound.Content, "command not found (exit 127)") {
		t.Fatalf("退码 127 应报可读错误：%#v", notFound)
	}
}

func TestBashBackgroundAutoAdoptAndHardTimeout(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell 验证跳过 Windows")
	}
	// 验证显式 timeout 硬杀上限钳位至 600s。
	if d, hard := toolsruntime.ResolveBashTimeout(999_999, 0, 0); !hard || d != 600*time.Second {
		t.Fatalf("显式 timeout 毫秒应钳位至 600s，实际 d=%s hard=%v", d, hard)
	}
	if d, hard := toolsruntime.ResolveBashTimeout(0, 999, 0); !hard || d != 600*time.Second {
		t.Fatalf("显式 timeout_sec 应钳位至 600s，实际 d=%s hard=%v", d, hard)
	}
	if d, hard := toolsruntime.ResolveBashTimeout(0, 0, 0); hard || d != 120*time.Second {
		t.Fatalf("未传 timeout 应默认 120s 且非硬杀，实际 d=%s hard=%v", d, hard)
	}

	ws := t.TempDir()
	dataDir := t.TempDir()
	scratchMgr := scratch.NewManager(dataDir)
	sessDir, err := scratchMgr.EnsureSessionDir("sess-bg")
	if err != nil {
		t.Fatal(err)
	}
	deliveredCh := make(chan string, 4)
	bgMgr := bgjobs.NewManager(scratchMgr, func(_, jobID, payload string) {
		deliveredCh <- jobID + ":" + payload
	}, nil)
	bgMgr.SetPollWaitInterval(0)
	defer bgMgr.CloseAll()

	reg := agent.NewRegistry()
	RegisterBuiltins(reg)
	toolsruntime.Register(reg, toolsruntime.Deps{BgJobs: bgMgr})

	tc := &agent.ToolContext{
		SessionID:  "sess-bg",
		CallID:     "call-bg-1",
		IsTopLevel: true,
		Scope:      workspace.Scope{CWD: ws, DataDir: dataDir, ScratchDirs: []string{sessDir}},
		Permission: agent.PermissionAuto,
		Scratch:    scratchMgr,
		BgJobs:     bgMgr,
	}

	// 1. run_in_background 立即返回 job_id，并能通过 bash_output 读取结果。
	bgOut := (bashTool{}).Execute(context.Background(), tc, mustJSON(t, map[string]any{
		"command":           "echo bg-hello",
		"run_in_background": true,
	}))
	if bgOut.IsError || !strings.Contains(bgOut.Content, "Started background job") {
		t.Fatalf("run_in_background 启动失败：%#v", bgOut)
	}
	var bgDet struct {
		JobID string `json:"jobId"`
	}
	if err := json.Unmarshal(bgOut.Details, &bgDet); err != nil || bgDet.JobID == "" {
		t.Fatalf("run_in_background 缺少 jobId：%s", string(bgOut.Details))
	}
	waitCond(t, 5*time.Second, func() bool {
		for _, s := range bgMgr.List("sess-bg") {
			if s.ID == bgDet.JobID && s.FinishedAt != nil {
				return true
			}
		}
		return false
	}, "后台任务完成")
	boTool, _ := reg.Lookup("bash_output")
	readOut := boTool.Execute(context.Background(), tc, mustJSON(t, map[string]any{"job_id": bgDet.JobID}))
	if readOut.IsError || !strings.Contains(readOut.Content, "bg-hello") {
		t.Fatalf("bash_output 读取失败：%#v", readOut)
	}

	// 2. 未显式传 timeout 满等待阈值自动 Adopt 转后台（测试中将 120s 缩短为 120ms 瞬时触发）。
	prevDelay := bashAutoBackgroundDelay
	bashAutoBackgroundDelay = 120 * time.Millisecond
	defer func() { bashAutoBackgroundDelay = prevDelay }()

	adoptOut := (bashTool{}).Execute(context.Background(), tc, mustJSON(t, map[string]any{
		"command": "echo before-adopt; sleep 0.35; echo after-adopt",
	}))
	if adoptOut.IsError || !strings.Contains(adoptOut.Content, "now background job") || !strings.Contains(adoptOut.Content, "before-adopt") {
		t.Fatalf("超时自动转后台结果异常：%#v", adoptOut)
	}
	var adoptDet struct {
		JobID        string `json:"jobId"`
		Backgrounded bool   `json:"backgrounded"`
	}
	if err := json.Unmarshal(adoptOut.Details, &adoptDet); err != nil || !adoptDet.Backgrounded || adoptDet.JobID == "" {
		t.Fatalf("自动转后台 Details 异常：%s", string(adoptOut.Details))
	}
	waitCond(t, 5*time.Second, func() bool {
		for _, s := range bgMgr.List("sess-bg") {
			if s.ID == adoptDet.JobID && s.FinishedAt != nil {
				return true
			}
		}
		return false
	}, "接管后台任务完成")
	afterOut := boTool.Execute(context.Background(), tc, mustJSON(t, map[string]any{"job_id": adoptDet.JobID}))
	if afterOut.IsError || !strings.Contains(afterOut.Content, "after-adopt") {
		t.Fatalf("自动转后台后 bash_output 应读到后续输出：%#v", afterOut)
	}

	// 3. 显式传 timeout 硬杀超时必须报 IsError。
	hardOut := (bashTool{}).Execute(context.Background(), tc, mustJSON(t, map[string]any{
		"command": "sleep 5",
		"timeout": 120,
	}))
	if !hardOut.IsError || !strings.Contains(hardOut.Content, "超时") {
		t.Fatalf("显式 timeout 硬杀应报错超时：%#v", hardOut)
	}
}

func mustJSON(t *testing.T, v any) json.RawMessage {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
