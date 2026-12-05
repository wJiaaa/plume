package transcript

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/chat/transcript/cards"
	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/pane"
	"plume/internal/core/agent/runtime/bgjobs"
	"plume/internal/core/agent/workflow"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
)

func TestChildPaneHidesForkButton(t *testing.T) {
	a := &state.App{
		CurrentID: "child-1",
		Views: map[string]*state.SessionView{
			"child-1": {
				Id: "child-1",
				Messages: []*state.ChatMessage{
					{Id: 1, Seq: 1, Mine: true, Text: "子会话提问", Done: true},
					{Id: 2, Seq: 2, Mine: false, Text: "子会话回答", Done: true},
				},
			},
		},
	}
	p := kit.PlumePalette(false, ui.Hex("#3b82f6"), 0)
	childPane := pane.NewChatPane("side-pane", pane.ModeChild)
	childPane.SessionID = "child-1"

	tt := ui.NewTester(func(c *ui.Context) {
		BuildChatPaneFor(a, nil, c, p, childPane)
	}, 840, 620)
	tt.Frame()
	if tt.HasText(locales.In("").ChatForkHere()) {
		t.Fatalf("子会话窗格应隐藏「分叉」按钮，画面=%q", tt.Texts())
	}
}

func TestTranscriptMergeConsecutiveBashOutputAndBgDeliveries(t *testing.T) {
	sv := &state.SessionView{
		Id: "s1",
		Messages: []*state.ChatMessage{
			{Id: 1, Seq: 1, Mine: true, Text: "跑后台任务", Done: true},
			{
				Id: 2, Seq: 2, Mine: false, Done: true,
				ToolCalls: []*state.ToolCallEntry{
					{Id: "b1", Name: "bash", Done: true, Input: json.RawMessage(`{"command":"go test","description":"跑单测"}`), Details: json.RawMessage(`{"job_id":"job-1"}`), Result: "started"},
					{Id: "o1", Name: "bash_output", Done: true, Input: json.RawMessage(`{"job_id":"job-1"}`), Result: "line1"},
					{Id: "o2", Name: "bash_output", Done: true, Input: json.RawMessage(`{"job_id":"job-1"}`), Result: "line2"},
					{Id: "o3", Name: "bash_output", Done: true, Input: json.RawMessage(`{"job_id":"job-1"}`), Result: "line3"},
				},
			},
			{
				Id: 3, Seq: 3, Mine: true, Done: true,
				Delivery: &session.RecordDeliveryMeta{Kind: "background_command", Summary: "后台命令完成 #1"},
				Text:     "exit 0",
			},
			{
				Id: 4, Seq: 4, Mine: true, Done: true,
				Delivery: &session.RecordDeliveryMeta{Kind: "background_command", Summary: "后台命令完成 #2"},
				Text:     "exit 0",
			},
			{Id: 5, Seq: 5, Mine: false, Text: "全部完成。", Done: true},
		},
	}
	items := BuildTranscriptItemsForViewWithOptions(sv, false, false, false)
	var group *state.TranscriptItem
	for i := range items {
		if items[i].Kind == state.ItemUser && items[i].Msg != nil && (items[i].Msg.Id == 3 || items[i].Msg.Id == 4) {
			t.Fatalf("纯后台命令送达不应渲染为独立用户气泡：%#v", items[i])
		}
		if items[i].Kind == state.ItemToolGroup {
			group = &items[i]
		}
	}
	if group == nil {
		t.Fatalf("预期生成合并后的工具工作组，items=%+v", items)
	}
	if len(group.GroupMembers) != 3 {
		t.Fatalf("工作组应合并为 3 项（bash + 合并 bash_output + 合并 bg_delivery），got=%d", len(group.GroupMembers))
	}
	var outMeta struct {
		MergedCount    int    `json:"mergedCount"`
		JobDescription string `json:"jobDescription"`
	}
	_ = json.Unmarshal(group.GroupMembers[1].Call.Details, &outMeta)
	if outMeta.MergedCount != 3 || outMeta.JobDescription != "跑单测" {
		t.Fatalf("连续同 job_id bash_output 合并结果异常：%+v", outMeta)
	}
	var bgMeta struct {
		Count int `json:"count"`
	}
	_ = json.Unmarshal(group.GroupMembers[2].Call.Details, &bgMeta)
	if group.GroupMembers[2].Call.Name != "bg_delivery" || bgMeta.Count != 2 {
		t.Fatalf("连续后台送达合并结果异常：name=%q meta=%+v", group.GroupMembers[2].Call.Name, bgMeta)
	}
}

func TestPerRoundDeliveryCardAndBackgroundBlockingDeferral(t *testing.T) {
	sv := &state.SessionView{
		Id: "s1",
		Messages: []*state.ChatMessage{
			{Id: 1, Seq: 1, Mine: true, Text: "第一轮", Done: true},
			{
				Id: 2, Seq: 2, Mine: false, Text: "第一轮结果", Done: true,
				ToolCalls: []*state.ToolCallEntry{
					{Id: "e1", Name: "edit", Done: true, Changes: &llm.FileChangeRef{IDs: []string{"chg-1"}}},
				},
			},
			{Id: 3, Seq: 3, Mine: true, Text: "第二轮", Done: true},
			{
				Id: 4, Seq: 4, Mine: false, Text: "第二轮结果", Done: true,
				ToolCalls: []*state.ToolCallEntry{
					{Id: "e2", Name: "write", Done: true, Changes: &llm.FileChangeRef{IDs: []string{"chg-2"}}},
				},
			},
		},
	}
	a := &state.App{CurrentID: "s1", Views: map[string]*state.SessionView{"s1": sv}}

	countDelivery := func(blockingBg bool) int {
		n := 0
		for _, it := range BuildTranscriptItemsForViewWithOptions(sv, false, false, blockingBg) {
			if it.Kind == state.ItemDelivery {
				n++
			}
		}
		return n
	}
	if got := countDelivery(cards.HasBlockingBackgroundWork(a, "s1")); got != 2 {
		t.Fatalf("两轮有文件变更的已完成回合应挂出 2 张交付卡，got=%d", got)
	}

	// 存在未返回子 Agent 时：最末轮暂缓挂出。
	a.Sessions = []session.Summary{{ID: "sub-1", ParentSessionID: "s1", Kind: "subagent"}}
	a.Views["sub-1"] = &state.SessionView{Id: "sub-1", Cancel: func() {}}
	if !cards.HasBlockingBackgroundWork(a, "s1") {
		t.Fatalf("运行中子 Agent 应判定为阻塞性后台工作")
	}
	if got := countDelivery(cards.HasBlockingBackgroundWork(a, "s1")); got != 1 {
		t.Fatalf("存在运行中子 Agent 时最末轮应暂缓交付卡（仅保留首轮 1 张），got=%d", got)
	}
	delete(a.Views, "sub-1")
	a.Sessions = nil

	// 运行中一次性后台命令阻塞末轮，但开发服务器（Standing）与监视器（KindMonitor）不阻塞。
	mgr := bgjobs.NewManager(nil, nil, nil)
	defer mgr.CloseAll()
	a.RT = &state.Runtime{BgJobs: mgr}
	oneShot, err := mgr.Launch(bgjobs.LaunchRequest{SessionID: "s1", ToolCallID: "t-one", Command: "sleep 5", Kind: bgjobs.KindCommand})
	if err != nil {
		t.Fatalf("launch oneshot: %v", err)
	}
	if !cards.HasBlockingBackgroundWork(a, "s1") {
		t.Fatalf("运行中一次性后台命令应判定为阻塞性后台工作")
	}
	if got := countDelivery(cards.HasBlockingBackgroundWork(a, "s1")); got != 1 {
		t.Fatalf("运行中一次性后台命令应延后最末轮交付卡，got=%d", got)
	}
	_ = mgr.Kill(oneShot.ID, true)
	deadline := time.Now().Add(2 * time.Second)
	for cards.HasBlockingBackgroundWork(a, "s1") && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}

	if _, err := mgr.Launch(bgjobs.LaunchRequest{SessionID: "s1", ToolCallID: "t-mon", Command: "sleep 5", Kind: bgjobs.KindMonitor}); err != nil {
		t.Fatalf("launch monitor: %v", err)
	}
	if cards.HasBlockingBackgroundWork(a, "s1") {
		t.Fatalf("监视类常驻任务不应阻挡交付卡")
	}
	if got := countDelivery(cards.HasBlockingBackgroundWork(a, "s1")); got != 2 {
		t.Fatalf("监视类常驻任务不应阻挡末轮交付卡，got=%d", got)
	}
}

func TestCompactionProgressRowsAndManualCompactBubble(t *testing.T) {
	sv := &state.SessionView{
		Id:       "s1",
		Messages: []*state.ChatMessage{{Id: 1, Seq: 1, Mine: true, Text: "hi", Done: true}},
	}
	p := kit.PlumePalette(false, ui.Hex("#3b82f6"), 0)
	m := locales.In("")

	stages := []struct {
		stage   string
		attempt int
		errText string
		want    string
	}{
		{"running", 0, "", m.CompactRunning()},
		{"retrying", 2, "", "第 2 次"},
		{"fallback_local", 0, "", "本地降级"},
		{"failed", 0, "网络超时", "网络超时"},
	}
	for _, st := range stages {
		cards.ApplyCompactionProgressToView(sv, st.stage, false, "auto", "", st.attempt, st.errText, 12, 4, nil)
		run := sv.CompactionRuns[len(sv.CompactionRuns)-1]
		tt := ui.NewTester(func(c *ui.Context) {
			cards.BuildCompactionRow(c, p, m, "cmp-test", &run, false)
		}, 700, 120)
		tt.Frame()
		if !strings.Contains(strings.Join(tt.Texts(), " "), st.want) {
			t.Fatalf("自动压缩阶段 %q 应包含 %q，画面=%q", st.stage, st.want, tt.Texts())
		}
	}

	cards.ApplyCompactionProgressToView(sv, "done", false, "summary", "", 0, "", 12, 4, &session.CompactionRun{
		ID: "cmp-final", AfterSeq: 1, Status: "done", BeforeMsgs: 12, AfterMsgs: 4,
	})
	if sv.Compacting {
		t.Fatalf("done 后应清除 Compacting 标志")
	}
	doneRun := sv.CompactionRuns[len(sv.CompactionRuns)-1]
	ttDone := ui.NewTester(func(c *ui.Context) {
		cards.BuildCompactionRow(c, p, m, "cmp-done", &doneRun, false)
	}, 700, 120)
	ttDone.Frame()
	if !ttDone.HasText(m.CompactDoneSummary(12, 4)) {
		t.Fatalf("压完后应转为分隔线形态，画面=%q", ttDone.Texts())
	}

	svManual := &state.SessionView{Id: "s2", Messages: []*state.ChatMessage{{Id: 1, Seq: 1, Mine: true, Text: "hi", Done: true}}}
	cards.ApplyCompactionProgressToView(svManual, "running", true, "manual", "", 0, "", 10, 3, &session.CompactionRun{Note: "保留接口设计"})
	manRun := svManual.CompactionRuns[0]
	ttMan := ui.NewTester(func(c *ui.Context) {
		cards.BuildCompactionRow(c, p, m, "cmp-man", &manRun, false)
	}, 700, 140)
	ttMan.Frame()
	joined := strings.Join(ttMan.Texts(), " ")
	if !strings.Contains(joined, "/compact 保留接口设计") || !strings.Contains(joined, m.CompactRunning()) {
		t.Fatalf("手动 /compact 应渲染用户气泡与进度行，画面=%q", ttMan.Texts())
	}
}

func TestFooterBoundariesAndTodoHeaderAndToolMedia(t *testing.T) {
	tmp := t.TempDir()
	svgBytes := []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24"><rect width="24" height="24" fill="#00a"/></svg>`)
	todoPayload, _ := json.Marshal(workflow.TodoDetails{
		Todos: []workflow.TodoItem{
			{ID: "1", Content: "读源码", Status: workflow.TodoCompleted},
			{ID: "2", Content: "补齐单测", Status: workflow.TodoInProgress},
			{ID: "3", Content: "跑全量门禁", Status: workflow.TodoPending},
		},
	})
	mcpCall := &state.ToolCallEntry{
		Id:   "tc-mcp-1",
		Name: "mcp__docs__fetch",
		Done: true,
		Details: json.RawMessage(`{
			"documents": [{"id":"report.pdf","name":"验收报告.pdf","bytes":2048}]
		}`),
	}
	todoCall := &state.ToolCallEntry{
		Id:      "tc-todo-1",
		Name:    "todo_write",
		Done:    true,
		Details: todoPayload,
	}
	sv := &state.SessionView{
		Id: "s1",
		Messages: []*state.ChatMessage{
			{Id: 1, Seq: 1, Mine: true, Text: "开始", Done: true},
			{
				Id: 2, Seq: 2, Mine: false, Text: "先看结果", Done: true,
				ToolCalls: []*state.ToolCallEntry{todoCall, mcpCall},
				ToolImages: []llm.Content{
					{Type: "image", MediaType: "image/svg+xml", Data: base64.StdEncoding.EncodeToString(svgBytes)},
				},
			},
		},
	}
	a := &state.App{CurrentID: "s1", DataDir: tmp, Views: map[string]*state.SessionView{"s1": sv}}
	p := kit.PlumePalette(false, ui.Hex("#3b82f6"), 0)
	cp := a.EnsurePanes().Primary
	cp.SessionID = "s1"

	v := newView(a, nil)
	ttFoot := ui.NewTester(func(c *ui.Context) {
		cards.BuildInlineTodoCard(a, nil, c, sv, 640, p)
		v.buildTranscriptTailFor(c, sv, cp, sv.Messages, sv.Messages[1], false, true, p)
		cards.BuildToolMediaStripForGroup(a, nil, c, sv, cp, "s1", "grp-1", []state.ToolGroupMember{{Call: mcpCall}}, p)
	}, 900, 480)
	ttFoot.Frame()
	joined := strings.Join(ttFoot.Texts(), " ")
	for _, want := range []string{"计划还有 2 项未完成", "补齐单测", "验收报告.pdf"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("应渲染 %q，画面=%q", want, ttFoot.Texts())
		}
	}

	// 存在运行中子 Agent 时隐藏「继续」按钮。
	sv.LastStop = &session.TurnStop{Reason: session.StopReasonMaxTurns}
	a.Sessions = []session.Summary{{ID: "sub-2", ParentSessionID: "s1", Kind: "subagent"}}
	a.Views["sub-2"] = &state.SessionView{Id: "sub-2", Cancel: func() {}}
	ttBlocked := ui.NewTester(func(c *ui.Context) {
		v.buildTranscriptTailFor(c, sv, cp, sv.Messages, sv.Messages[1], false, true, p)
	}, 800, 120)
	ttBlocked.Frame()
	if ttBlocked.HasText(locales.In("").ChatContinue()) {
		t.Fatalf("有未完成子 Agent 时不应显示「继续」按钮，画面=%q", ttBlocked.Texts())
	}
	delete(a.Views, "sub-2")
	a.Sessions = nil

	// 请求被主动放弃（Stopped=true）时不显示「重试」按钮。
	sv.LastStop = &session.TurnStop{Reason: session.StopReasonAborted}
	abortedMsg := &state.ChatMessage{Id: 3, Seq: 3, Mine: false, Done: true, Stopped: true, Failed: "context canceled"}
	sv.Messages = append(sv.Messages, abortedMsg)
	ttAbort := ui.NewTester(func(c *ui.Context) {
		v.buildTranscriptTailFor(c, sv, cp, sv.Messages, abortedMsg, false, true, p)
	}, 800, 120)
	ttAbort.Frame()
	if ttAbort.HasText(locales.In("").RetryConfirmButton()) {
		t.Fatalf("请求被主动放弃时不应显示「重试」按钮，画面=%q", ttAbort.Texts())
	}
}
