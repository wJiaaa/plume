// 验证 bash 前置等待拦截、后台任务去重和已读文件变更提示。
package tools

import (
	"encoding/json"
	"runtime"
	"strings"
	"testing"
	"time"

	"plume/internal/core/agent"
	"plume/internal/core/agent/runtime/bgjobs"
	"plume/internal/core/workspace/approval"
	"plume/internal/core/workspace/scratch"
)

func TestBashBlocksLeadingLongSleep(t *testing.T) {
	tc, cards := modeToolContext(t, agent.PermissionAsk, approval.AttendanceInteractive)
	tc.IsTopLevel = true
	tc.HasTool = func(name string) bool { return name == "monitor" || name == "schedule_wakeup" }
	for _, cmd := range []string{"sleep 30", "sleep 25 && echo ok", " sleep 25.5; echo ok"} {
		out := (bashTool{}).Execute(t.Context(), tc, bashCallArgs(t, cmd, false))
		if !out.IsError || !strings.Contains(out.Content, "monitor") || !strings.Contains(out.Content, "schedule_wakeup") || *cards != 0 {
			t.Fatalf("%s: %s, cards=%d", cmd, out.Content, *cards)
		}
	}
	tc.IsTopLevel = false
	for _, args := range []bashArgs{
		{Command: "sleep 5"}, {Command: "echo a; sleep 30"},
		{Command: "sleep 30", RunInBackground: true}, {Command: "sleep 30", Escalate: true},
		{Command: "sleep 30", TimeoutSec: 1}, {Command: "sleep 30", TimeoutMS: 1},
	} {
		if msg := checkBlockingSleepCommand(tc, args); msg != "" {
			t.Fatalf("%+v: %s", args, msg)
		}
	}
	if msg := checkBlockingSleepCommand(tc, bashArgs{Command: "sleep 25"}); !strings.Contains(msg, "bash_output") || strings.Contains(msg, "monitor") {
		t.Fatal(msg)
	}
}

func TestBashRejectsDuplicateRunningBackgroundCommand(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("使用 POSIX sleep")
	}
	tc, _ := modeToolContext(t, agent.PermissionBypass, approval.AttendanceInteractive)
	tc.Scratch = scratch.NewManager(tc.Scope.DataDir)
	tc.BgJobs = bgjobs.NewManager(tc.Scratch, nil, nil)
	defer tc.BgJobs.CloseAll()
	args := bashArgs{Command: "sleep 10", RunInBackground: true}
	run := func() agent.ToolOutput { return (bashTool{}).Execute(t.Context(), tc, mustJSON(t, args)) }
	if out := run(); out.IsError {
		t.Fatal(out.Content)
	}
	id := tc.BgJobs.List(tc.SessionID)[0].ID
	if out := run(); !out.IsError || !strings.Contains(out.Content, id) || !strings.Contains(out.Content, "bash_output") {
		t.Fatal(out.Content)
	}
	if msg := checkDuplicateBackgroundCommand(tc, bashArgs{Command: " sleep 10 "}); !strings.Contains(msg, id) {
		t.Fatal(msg)
	}
	if msg := checkDuplicateBackgroundCommand(tc, bashArgs{Command: "sleep 10", Escalate: true}); msg != "" {
		t.Fatal(msg)
	}
	other := *tc
	other.Scope.CWD = t.TempDir()
	if msg := checkDuplicateBackgroundCommand(&other, args); msg != "" {
		t.Fatal(msg)
	}
	if err := tc.BgJobs.Kill(id, true); err != nil {
		t.Fatal(err)
	}
	waitCond(t, 3*time.Second, func() bool { return len(tc.BgJobs.ListRunning()) == 0 }, "等待已停止的后台命令退出")
	if out := run(); out.IsError {
		t.Fatal(out.Content)
	}
}

func TestBashAppendsStaleReadFilesNoticeAfterMutation(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("使用 POSIX shell")
	}
	tc, _ := readNote(t, "initial")
	tc.Permission = agent.PermissionBypass
	for _, c := range []struct {
		cmd  string
		warn bool
	}{
		{"touch note.txt", false}, {"printf changed-content > note.txt", true}, {"pwd", false},
	} {
		out := (bashTool{}).Execute(t.Context(), tc, bashCallArgs(t, c.cmd, false))
		if out.IsError || strings.Contains(out.Content, "重新 read") != c.warn || (c.warn && !strings.Contains(out.Content, "note.txt")) {
			t.Fatalf("%s: %s", c.cmd, out.Content)
		}
	}
}

func TestBashReadOnlyForInputClassification(t *testing.T) {
	tool := bashTool{}
	if tool.ReadOnly() {
		t.Fatal("bashTool.ReadOnly() 应保持 false 以维持保守策略边界")
	}
	cases := []struct {
		name  string
		input string
		want  bool
	}{
		{name: "git status", input: `{"command":"git status"}`, want: true},
		{name: "git diff stat", input: `{"command":"git diff --stat"}`, want: true},
		{name: "rg search", input: `{"command":"rg foo ."}`, want: true},
		{name: "ls dir", input: `{"command":"ls -la"}`, want: true},
		{name: "empty command", input: `{"command":""}`, want: false},
		{name: "blank command", input: `{"command":"   "}`, want: false},
		{name: "invalid json", input: `{bad`, want: false},
		{name: "escalated readonly", input: `{"command":"git status","escalate":true}`, want: false},
		{name: "background readonly", input: `{"command":"git status","run_in_background":true}`, want: false},
		{name: "mutating rm", input: `{"command":"rm -f tmp.txt"}`, want: false},
		{name: "redirect write", input: `{"command":"echo a > b.txt"}`, want: false},
		{name: "chained write", input: `{"command":"git status && touch x"}`, want: false},
	}
	for _, tc := range cases {
		got := agent.ToolReadOnlyForCall(tool, json.RawMessage(tc.input))
		if got != tc.want {
			t.Fatalf("%s: ToolReadOnlyForCall(%s) = %v, want %v", tc.name, tc.input, got, tc.want)
		}
	}
}
