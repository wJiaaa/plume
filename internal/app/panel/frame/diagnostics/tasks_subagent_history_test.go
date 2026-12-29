// tasks_subagent_history_test.go 回归测试后台任务单浏览器打开按钮、完整日志编辑器直开与子 Agent 条目合并去重。
package diagnostics

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	statediag "plume/internal/app/state/interaction/diagnostics"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/agent/runtime/bgjobs"
	"plume/internal/ui/tokens/theme"
)

func TestTasksPanelSingleExternalOpenButtonAndFullLogOpenEditor(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "server.log")
	if err := os.WriteFile(logPath, []byte("hello full log\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	now := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	st := &statediag.JobsPanelState{SessionID: "s1"}
	st.SetEndpoints("s1", map[string][]bgjobs.ServiceEndpoint{
		"job-1": {{Host: "127.0.0.1", Port: 3000, URL: "http://127.0.0.1:3000/", IsHTTP: true}},
	}, "", now)
	p := theme.Compute(false, theme.AccentBlue, 0.5)
	p.Reduced = true

	var openedExternal, openedFile string
	jobs := []bgjobs.JobSnapshot{{
		ID: "job-1", SessionID: "s1", Command: "npm run dev", Description: "开发服务",
		Status: bgjobs.StatusRunning, LogPath: logPath, StartedAt: now.Add(-10 * time.Second),
	}}
	host := TasksHost{
		SessionID:      func() string { return "s1" },
		Shown:          true,
		Reduced:        true,
		Now:            now,
		ScratchRoot:    dir,
		Jobs:           func() []bgjobs.JobSnapshot { return jobs },
		OnOpenExternal: func(rawURL string) { openedExternal = rawURL },
		OnOpenFile:     func(path string) error { openedFile = path; return nil },
	}

	tester := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.Shell))
		BuildTasksPanel(st, host)
		BuildTasksOverlays(st, host)
	}, 520, 720)
	tester.Frame()

	// 无内置浏览器（OnOpenURL == nil）时，只渲染单一「在浏览器中打开」按钮，不重复出现「打开」按钮。
	if _, hasDup := tester.Find("打开"); hasDup {
		t.Fatalf("OnOpenURL 为空时不应画出重复的「打开」按钮，texts=%v", tester.Texts())
	}
	if err := tester.Click("在浏览器中打开"); err != nil {
		t.Fatalf("应存在单一「在浏览器中打开」按钮：%v", err)
	}
	if openedExternal != "http://127.0.0.1:3000/" {
		t.Fatalf("点击外部打开按钮应回调 OnOpenExternal，got=%q", openedExternal)
	}

	// 打开完整日志模态框并点击「用编辑器打开」：已有日志路径直接交给 OnOpenFile。
	st.OpenFullLog(jobs[0])
	st.SetFullLogResult("job-1", "hello full log\n", false, "")
	SyncTasksState(st)
	tester.Frame()
	if err := tester.Click("用编辑器打开"); err != nil {
		t.Fatalf("完整日志抽屉缺少「用编辑器打开」按钮：%v", err)
	}
	if openedFile != logPath {
		t.Fatalf("应优先打开已有日志路径：got=%q want=%q", openedFile, logPath)
	}

	// 若无现成日志文件，落盘临时日志并打开。
	openedFile = ""
	st.FullLogPath = ""
	st.FullLogText = "in-memory-log-payload"
	SyncTasksState(st)
	tester.Frame()
	if err := tester.Click("用编辑器打开"); err != nil {
		t.Fatalf("点击「用编辑器打开」失败：%v", err)
	}
	if openedFile == "" || openedFile == logPath {
		t.Fatalf("无已有路径时应落盘临时日志文件并打开，got=%q", openedFile)
	}
	defer os.Remove(openedFile)
	raw, err := os.ReadFile(openedFile)
	if err != nil || string(raw) != "in-memory-log-payload" {
		t.Fatalf("临时日志内容不符：raw=%q err=%v", string(raw), err)
	}
	assertNoReactiveIssues(t, tester)
}

func TestBuildSubagentItemsMergeAndDeduplicate(t *testing.T) {
	now := time.Now()
	subs := BuildSubagentItems(
		[]delivery.TaskRecord{{
			ID: "t1", ChildSessionID: "c1", Description: "代码审阅", State: delivery.TaskRunning,
			StartedAt: now.UnixMilli(), UpdatedAt: now.Add(time.Minute).UnixMilli(),
		}},
		[]SubagentSessionSnapshot{
			{ID: "c1", Title: "重复子会话", Running: true},
			{ID: "c2", Title: "历史探索", Running: false, CreatedAt: 1000, UpdatedAt: 2000},
		},
	)
	if len(subs) != 2 {
		t.Fatalf("应合并去重为 2 条子 Agent，got=%d (%+v)", len(subs), subs)
	}
	if !subs[0].Active() || subs[1].Active() || subs[0].StartedAt == nil || subs[0].StartedAt.UnixMilli() != now.UnixMilli() {
		t.Fatalf("子 Agent 状态映射异常：%+v", subs)
	}
}
