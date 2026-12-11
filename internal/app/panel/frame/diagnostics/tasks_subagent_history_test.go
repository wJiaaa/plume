// tasks_subagent_history_test.go 回归测试后台任务单浏览器打开按钮、完整日志编辑器直开、子 Agent 合并与历史消息调用轨迹还原。
package diagnostics

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	statediag "plume/internal/app/state/diagnostics"
	"plume/internal/core/agent/runtime/bgjobs"
	corediag "plume/internal/core/agent/runtime/diagnostics"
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

func TestBuildHistoryObservationsAndSubagentMerge(t *testing.T) {
	obs := BuildHistoryObservations("s-old", []HistoryMessage{
		{Role: "user", SpokenText: "请检查 main.go\n第二行", Timestamp: 1000},
		{
			Role: "assistant", ThinkingText: "先读文件", Text: "正在查看",
			Provider: "anthropic", Model: "claude-sonnet", StopReason: "tool_use",
			StartedAt: 1010, FinishedAt: 1090,
			Usage: &HistoryUsage{Input: 100, Output: 40},
			Blocks: []HistoryBlock{{
				Type: "tool_use", ID: "call-1", Name: "read_file", Input: `{"path":"main.go"}`,
			}},
		},
		{
			Role: "user", ToolResultOnly: true, Timestamp: 1120,
			Blocks: []HistoryBlock{{
				Type: "tool_result", ToolUseID: "call-1", Result: "package main", DurationMs: 12,
			}},
		},
		{
			Role: "assistant", Text: "检查完毕", StopReason: "stop", Timestamp: 1200,
		},
	})
	entries := corediag.BuildEntries(obs)
	if len(entries) != 6 {
		t.Fatalf("应还原 6 条轨迹（user+thinking+assistant+tool_call+tool_result+assistant），got=%d (%+v)", len(entries), entries)
	}
	for _, e := range entries {
		if e.Turn != 1 {
			t.Fatalf("tool_result 不应切分轮次，条目 %s turn=%d", e.ID, e.Turn)
		}
	}
	if entries[4].Source != corediag.SourceToolResult || entries[4].ToolName != "read_file" || !strings.Contains(entries[4].Output, "package main") {
		t.Fatalf("工具结果应补齐工具名与输出：%+v", entries[4])
	}

	now := time.Now()
	subs := BuildSubagentItems(
		[]ChildTaskSnapshot{{ID: "t1", ChildID: "c1", Title: "代码审阅", Status: "running", UpdatedAt: now}},
		[]SubagentSessionSnapshot{
			{ID: "c1", Title: "重复子会话", Running: true},
			{ID: "c2", Title: "历史探索", Running: false, CreatedAt: 1000, UpdatedAt: 2000},
		},
	)
	if len(subs) != 2 {
		t.Fatalf("应合并去重为 2 条子 Agent，got=%d (%+v)", len(subs), subs)
	}
	if !subs[0].Active() || subs[1].Active() {
		t.Fatalf("子 Agent 状态映射异常：%+v", subs)
	}
}
