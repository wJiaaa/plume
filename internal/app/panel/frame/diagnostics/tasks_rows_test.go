// tasks_rows_test.go 验收「后台任务」面板一行随时间走的样子：在跑的任务计时每秒跳一下；收起时标题下是日志最新一行（去掉颜色控制符），
// 日志写了新的一行，下一跳跟着换；看着结束的任务先在「运行中」停一会儿（行首换成对勾），停够了再挪去「已结束」。
package diagnostics

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	statediag "plume/internal/app/state/interaction/diagnostics"
	"plume/internal/core/agent/runtime/bgjobs"
	"plume/internal/infra/locales"
)

func TestTasksPanelRowTicksHoldsThenMoves(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "job.log")
	writeLog := func(text string) {
		t.Helper()
		if err := os.WriteFile(logPath, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	writeLog("compiling...\n")
	// 测试时钟从 time.Unix(1_000_000, 0) 起步，任务比它早 5 秒启动。
	start := time.Unix(1_000_000, 0)
	jobs := []bgjobs.JobSnapshot{{
		ID: "job-build", SessionID: "s1", Kind: bgjobs.KindCommand, Command: "pnpm build", Description: "构建",
		Status: bgjobs.StatusRunning, LogPath: logPath, StartedAt: start.Add(-5 * time.Second),
	}}
	st := &statediag.JobsPanelState{}
	host := TasksHost{
		SessionID:   func() string { return "s1" },
		Shown:       true,
		Reduced:     true,
		ScratchRoot: dir,
		Jobs:        func() []bgjobs.JobSnapshot { return jobs },
		// 汇总模式下来源不到两个时顶部不出筛选，「运行中」「已结束」只作组头出现，好认。
		Sources: func() []JobSource { return nil },
	}
	tester := ui.NewTester(func() { BuildTasksPanel(st, host) }, 520, 720)
	tester.Frame()

	if _, ok := tester.Find("5s"); !ok {
		t.Fatalf("在跑的任务应写已经跑了多久：%q", tester.Texts())
	}
	if !tester.HasExactText("compiling...") {
		t.Fatalf("收起时标题下应是日志最新一行：%q", tester.Texts())
	}
	tester.Advance(time.Second)
	if _, ok := tester.Find("6s"); !ok {
		t.Fatalf("计时应每秒跳一下：%q", tester.Texts())
	}
	writeLog("compiling...\n\x1b[32mbundled 12 files\x1b[0m\n\n")
	tester.Advance(time.Second)
	if !tester.HasExactText("bundled 12 files") || tester.HasExactText("compiling...") {
		t.Fatalf("日志写了新的一行，下一跳标题下应换成它（去掉颜色控制符、跳过空行）：%q", tester.Texts())
	}

	// 任务跑完：先在「运行中」停着，行首换成对勾；停够了挪去「已结束」。
	fin, code := start.Add(2*time.Second), 0
	jobs[0].Status, jobs[0].FinishedAt, jobs[0].ExitCode = bgjobs.StatusExited, &fin, &code
	SyncTasksState(st)
	tester.Frame()
	group := func() string {
		running, ended := tester.HasExactText(locales.DiagJobRunning()), tester.HasExactText(locales.DiagJobEnded())
		switch {
		case running && !ended:
			return "running"
		case ended && !running:
			return "ended"
		}
		return "?"
	}
	if g := group(); g != "running" || !tester.HasExactText(locales.DiagJobDone()) {
		t.Fatalf("刚跑完的任务应先停在「运行中」、行首换成对勾：组=%s %q", g, tester.Texts())
	}
	tester.Advance(time.Second)
	if g := group(); g != "running" {
		t.Fatalf("停留还没到时候不该挪走：组=%s %q", g, tester.Texts())
	}
	tester.Advance(time.Second)
	if g := group(); g != "ended" {
		t.Fatalf("停够了应挪去「已结束」：组=%s %q", g, tester.Texts())
	}
	if _, ok := tester.Find("7s"); !ok {
		t.Fatalf("已结束的任务右侧应写用了多久：%q", tester.Texts())
	}
	assertNoReactiveIssues(t, tester)
}
