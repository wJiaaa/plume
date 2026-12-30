package transcript

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/chat/transcript/cards"
	"plume/internal/app/chat/transcript/viewport"
	"plume/internal/app/state"
	statetranscript "plume/internal/app/state/interaction/transcript"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/pane"
	"plume/internal/core/agent/runtime/bgjobs"
	"plume/internal/core/agent/workflow"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/core/workspace/filechanges"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

func TestChildPaneHidesForkButton(t *testing.T) {
	a := &state.App{
		CurrentID: "child-1",
		Views: map[string]*state.SessionView{
			"child-1": {
				Id: "child-1",
				Messages: []*statetranscript.ChatMessage{
					{Id: 1, Seq: 1, Mine: true, Text: "子会话提问", Done: true},
					{Id: 2, Seq: 2, Mine: false, Text: "子会话回答", Done: true},
				},
			},
		},
	}
	p := theme.Compute(false, s.Hex("#3b82f6"), 0)
	childPane := pane.NewChatPane("side-pane", pane.ModeChild)
	childPane.SessionID = "child-1"

	tt := ui.NewTester(func() {
		theme.Bind(ui.NewSignal(p))
		BuildChatPaneFor(a, nil, childPane)
	}, 840, 620)
	tt.Frame()
	if tt.HasText(locales.In("").ChatForkHere()) {
		t.Fatalf("子会话窗格应隐藏「分叉」按钮，画面=%q", tt.Texts())
	}
	assertCleanReactive(t, tt)
}

func TestTranscriptMergeConsecutiveBashOutputAndBgDeliveries(t *testing.T) {
	sv := &state.SessionView{
		Id: "s1",
		Messages: []*statetranscript.ChatMessage{
			{Id: 1, Seq: 1, Mine: true, Text: "跑后台任务", Done: true},
			{
				Id: 2, Seq: 2, Mine: false, Done: true,
				ToolCalls: []*statetranscript.ToolCallEntry{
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
	var group *statetranscript.TranscriptItem
	for i := range items {
		if items[i].Kind == statetranscript.ItemUser && items[i].Msg != nil && (items[i].Msg.Id == 3 || items[i].Msg.Id == 4) {
			t.Fatalf("纯后台命令送达不应渲染为独立用户气泡：%#v", items[i])
		}
		if items[i].Kind == statetranscript.ItemToolGroup {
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

func TestLatestSettledDeliveryCardAndBackgroundBlockingDeferral(t *testing.T) {
	sv := &state.SessionView{
		Id: "s1",
		Messages: []*statetranscript.ChatMessage{
			{Id: 1, Seq: 1, Mine: true, Text: "第一轮", Done: true},
			{
				Id: 2, Seq: 2, Mine: false, Done: true,
				ToolCalls: []*statetranscript.ToolCallEntry{
					{Id: "e1", Name: "edit", Done: true, Changes: &llm.FileChangeRef{IDs: []string{"chg-1"}}},
				},
			},
			{Id: 3, Seq: 3, Mine: false, Text: "第一轮结果", Done: true},
			{Id: 4, Seq: 4, Mine: true, Text: "第二轮", Done: true},
			{
				Id: 5, Seq: 5, Mine: false, Done: true,
				ToolCalls: []*statetranscript.ToolCallEntry{
					{Id: "e2", Name: "write", Done: true, Changes: &llm.FileChangeRef{IDs: []string{"chg-2"}}},
				},
			},
			{Id: 6, Seq: 6, Mine: false, Text: "第二轮结果", Done: true},
		},
	}
	a := &state.App{CurrentID: "s1", Views: map[string]*state.SessionView{"s1": sv}}

	countDelivery := func(blockingBg bool) int {
		n := 0
		for _, it := range BuildTranscriptItemsForViewWithOptions(sv, false, false, blockingBg) {
			if it.Kind == statetranscript.ItemDelivery {
				n++
			}
		}
		return n
	}
	if got := countDelivery(cards.HasBlockingBackgroundWork(a, "s1")); got != 1 {
		t.Fatalf("两轮有文件变更的已完成会话应仅在最末已结算回合挂出 1 张交付卡，got=%d", got)
	}

	// 存在未返回子 Agent 时：最末轮暂缓挂出（整会话为 0 张）。
	a.ReplaceSessionList([]session.Summary{{ID: "sub-1", ParentSessionID: "s1", Owner: "plume.subagents"}})
	a.Views["sub-1"] = &state.SessionView{Id: "sub-1", Cancel: func() {}}
	if !cards.HasBlockingBackgroundWork(a, "s1") {
		t.Fatalf("运行中子 Agent 应判定为阻塞性后台工作")
	}
	if got := countDelivery(cards.HasBlockingBackgroundWork(a, "s1")); got != 0 {
		t.Fatalf("存在运行中子 Agent 时最末轮应暂缓交付卡，got=%d", got)
	}
	delete(a.Views, "sub-1")
	a.ReplaceSessionList(nil)

	// 运行中一次性后台命令阻塞末轮，但开发服务器（Standing）与监视器（KindMonitor）不阻塞。
	mgr := bgjobs.NewManager(nil, nil, nil)
	defer mgr.CloseAll()
	a.RT = &state.Runtime{Ext: &state.ExtensionHub{BgJobs: mgr}}
	oneShot, err := mgr.Launch(bgjobs.LaunchRequest{SessionID: "s1", ToolCallID: "t-one", Command: "sleep 5", Kind: bgjobs.KindCommand})
	if err != nil {
		t.Fatalf("launch oneshot: %v", err)
	}
	if !cards.HasBlockingBackgroundWork(a, "s1") {
		t.Fatalf("运行中一次性后台命令应判定为阻塞性后台工作")
	}
	if got := countDelivery(cards.HasBlockingBackgroundWork(a, "s1")); got != 0 {
		t.Fatalf("运行中一次性后台命令应延后最末轮交付卡，got=%d", got)
	}
	_ = mgr.Kill(oneShot.ID, true)
	deadline := time.After(2 * time.Second)
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for cards.HasBlockingBackgroundWork(a, "s1") {
		select {
		case <-tick.C:
		case <-deadline:
			t.Fatal("等待一次性后台命令清理阻塞状态超时")
		}
	}

	if _, err := mgr.Launch(bgjobs.LaunchRequest{SessionID: "s1", ToolCallID: "t-mon", Command: "sleep 5", Kind: bgjobs.KindMonitor}); err != nil {
		t.Fatalf("launch monitor: %v", err)
	}
	if cards.HasBlockingBackgroundWork(a, "s1") {
		t.Fatalf("监视类常驻任务不应阻挡交付卡")
	}
	if got := countDelivery(cards.HasBlockingBackgroundWork(a, "s1")); got != 1 {
		t.Fatalf("监视类常驻任务不应阻挡末轮交付卡，got=%d", got)
	}
}

func TestDeliveryCardDisplayConditionsAlignElectron(t *testing.T) {
	countDelivery := func(sv *state.SessionView, running, blockingBg bool) []statetranscript.TranscriptItem {
		var out []statetranscript.TranscriptItem
		for _, it := range BuildTranscriptItemsForViewWithOptions(sv, running, false, blockingBg) {
			if it.Kind == statetranscript.ItemDelivery {
				out = append(out, it)
			}
		}
		return out
	}

	// 1. 仅含 Warning 无 IDs 的回合不应挂出交付卡。
	svWarnOnly := &state.SessionView{
		Id: "s-warn",
		Messages: []*statetranscript.ChatMessage{
			{Id: 1, Seq: 1, Mine: true, Text: "跑测试", Done: true},
			{
				Id: 2, Seq: 2, Mine: false, Done: true,
				ToolCalls: []*statetranscript.ToolCallEntry{
					{Id: "b1", Name: "bash", Done: true, Changes: &llm.FileChangeRef{Warning: "命令执行前已有超过 200 个未提交改动文件"}},
				},
			},
			{Id: 3, Seq: 3, Mine: false, Text: "测试通过。", Done: true},
		},
	}
	if got := countDelivery(svWarnOnly, false, false); len(got) != 0 {
		t.Fatalf("仅含观测警告且无文件 ID 时不应挂出交付卡，got=%d", len(got))
	}

	// 2. 首轮有文件改动，但最末轮为纯问答无改动时，整会话不挂交付卡。
	svOldChange := &state.SessionView{
		Id: "s-old",
		Messages: []*statetranscript.ChatMessage{
			{Id: 1, Seq: 1, Mine: true, Text: "改代码", Done: true},
			{
				Id: 2, Seq: 2, Mine: false, Done: true,
				ToolCalls: []*statetranscript.ToolCallEntry{
					{Id: "e1", Name: "edit", Done: true, Changes: &llm.FileChangeRef{IDs: []string{"chg-1"}}},
				},
			},
			{Id: 3, Seq: 3, Mine: false, Text: "已修改。", Done: true},
			{Id: 4, Seq: 4, Mine: true, Text: "解释一下为什么", Done: true},
			{Id: 5, Seq: 5, Mine: false, Text: "原因如下。", Done: true},
		},
	}
	if got := countDelivery(svOldChange, false, false); len(got) != 0 {
		t.Fatalf("最末已结算回合无文件变更时不应残留旧轮交付卡，got=%d", len(got))
	}

	// 3. 两轮都有文件变更且均已结算时，仅最末回合挂出 1 张交付卡。
	svTwoRounds := &state.SessionView{
		Id: "s-two",
		Messages: []*statetranscript.ChatMessage{
			{Id: 1, Seq: 1, Mine: true, Text: "第一轮", Done: true},
			{Id: 2, Seq: 2, Mine: false, Done: true, ToolCalls: []*statetranscript.ToolCallEntry{{Id: "e1", Name: "edit", Done: true, Changes: &llm.FileChangeRef{IDs: []string{"chg-1"}}}}},
			{Id: 3, Seq: 3, Mine: false, Text: "第一轮完成", Done: true},
			{Id: 4, Seq: 4, Mine: true, Text: "第二轮", Done: true},
			{Id: 5, Seq: 5, Mine: false, Done: true, ToolCalls: []*statetranscript.ToolCallEntry{{Id: "e2", Name: "write", Done: true, Changes: &llm.FileChangeRef{IDs: []string{"chg-2"}}}}},
			{Id: 6, Seq: 6, Mine: false, Text: "第二轮完成", Done: true},
		},
	}
	if got := countDelivery(svTwoRounds, false, false); len(got) != 1 || got[0].Turn != 2 {
		t.Fatalf("两轮均有改动时应仅在最末已结算回合挂 1 张交付卡，got=%+v", got)
	}

	// 4. 停在未结算工具步（Done=true 但有 ToolCalls 且未 Stopped/Failed）时不得挂出。
	svUnsettledTool := &state.SessionView{
		Id: "s-unsettled",
		Messages: []*statetranscript.ChatMessage{
			{Id: 1, Seq: 1, Mine: true, Text: "改代码", Done: true},
			{Id: 2, Seq: 2, Mine: false, Done: true, ToolCalls: []*statetranscript.ToolCallEntry{{Id: "e1", Name: "edit", Done: true, Changes: &llm.FileChangeRef{IDs: []string{"chg-1"}}}}},
		},
	}
	if got := countDelivery(svUnsettledTool, false, false); len(got) != 0 {
		t.Fatalf("停在未结算工具步时不应挂出交付卡，got=%d", len(got))
	}

	// 5. 主动停止或出错中断（Stopped/Failed）属于已结算，应保留交付卡供用户核对撤销。
	svAborted := &state.SessionView{
		Id: "s-aborted",
		Messages: []*statetranscript.ChatMessage{
			{Id: 1, Seq: 1, Mine: true, Text: "改代码", Done: true},
			{Id: 2, Seq: 2, Mine: false, Done: true, Stopped: true, ToolCalls: []*statetranscript.ToolCallEntry{{Id: "e1", Name: "edit", Done: true, Changes: &llm.FileChangeRef{IDs: []string{"chg-1"}}}}},
		},
	}
	if got := countDelivery(svAborted, false, false); len(got) != 1 {
		t.Fatalf("主动停止但已有文件改动时应挂出交付卡，got=%d", len(got))
	}

	// 6. 正式回答后仅补勾 todo_write 的静默收尾步，仍应保留本轮交付卡。
	svPlanTick := &state.SessionView{
		Id: "s-tick",
		Messages: []*statetranscript.ChatMessage{
			{Id: 1, Seq: 1, Mine: true, Text: "改代码", Done: true},
			{Id: 2, Seq: 2, Mine: false, Done: true, ToolCalls: []*statetranscript.ToolCallEntry{{Id: "e1", Name: "edit", Done: true, Changes: &llm.FileChangeRef{IDs: []string{"chg-1"}}}}},
			{Id: 3, Seq: 3, Mine: false, Text: "已修改完成。", Done: true},
			{Id: 4, Seq: 4, Mine: false, Done: true, ToolCalls: []*statetranscript.ToolCallEntry{{Id: "t1", Name: "todo_write", Done: true}}},
		},
	}
	if got := countDelivery(svPlanTick, false, false); len(got) != 1 {
		t.Fatalf("回答后补勾 todo_write 不应吞掉本轮交付卡，got=%d", len(got))
	}

	// 7. 没有前置已结算回答、直接停在 todo_write 时属于未说完，不应挂出交付卡。
	svBareTodo := &state.SessionView{
		Id: "s-bare-todo",
		Messages: []*statetranscript.ChatMessage{
			{Id: 1, Seq: 1, Mine: true, Text: "改代码", Done: true},
			{Id: 2, Seq: 2, Mine: false, Done: true, ToolCalls: []*statetranscript.ToolCallEntry{{Id: "e1", Name: "edit", Done: true, Changes: &llm.FileChangeRef{IDs: []string{"chg-1"}}}}},
			{Id: 3, Seq: 3, Mine: false, Done: true, ToolCalls: []*statetranscript.ToolCallEntry{{Id: "t1", Name: "todo_write", Done: true}}},
		},
	}
	if got := countDelivery(svBareTodo, false, false); len(got) != 0 {
		t.Fatalf("无前置已结算回答而停在 todo_write 时不应挂出交付卡，got=%d", len(got))
	}

	// 8. 回答末尾紧跟未回复的用户插话（Mine=true）时不应挂出交付卡。
	svTrailingSteer := &state.SessionView{
		Id: "s-steer",
		Messages: []*statetranscript.ChatMessage{
			{Id: 1, Seq: 1, Mine: true, Text: "改代码", Done: true},
			{Id: 2, Seq: 2, Mine: false, Done: true, ToolCalls: []*statetranscript.ToolCallEntry{{Id: "e1", Name: "edit", Done: true, Changes: &llm.FileChangeRef{IDs: []string{"chg-1"}}}}},
			{Id: 3, Seq: 3, Mine: false, Text: "改好了。", Done: true},
			{Id: 4, Seq: 4, Mine: true, Steered: true, Text: "顺便检查一下", Done: true},
		},
	}
	if got := countDelivery(svTrailingSteer, false, false); len(got) != 0 {
		t.Fatalf("末尾为待回复插话消息时不应挂出交付卡，got=%d", len(got))
	}
}

func TestCompactionProgressRowsAndManualCompactBubble(t *testing.T) {
	sv := &state.SessionView{
		Id:       "s1",
		Messages: []*statetranscript.ChatMessage{{Id: 1, Seq: 1, Mine: true, Text: "hi", Done: true}},
	}
	p := theme.Compute(false, s.Hex("#3b82f6"), 0)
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
		tt := ui.NewTester(func() {
			theme.Bind(theme.StaticReader(p))
			cards.BuildCompactionRow("cmp-test", &run, false)
		}, 700, 120)
		tt.Frame()
		if !strings.Contains(strings.Join(tt.Texts(), " "), st.want) {
			t.Fatalf("自动压缩阶段 %q 应包含 %q，画面=%q", st.stage, st.want, tt.Texts())
		}
		assertCleanReactive(t, tt)
	}

	cards.ApplyCompactionProgressToView(sv, "done", false, "summary", "", 0, "", 12, 4, &session.CompactionRun{
		ID: "cmp-final", AfterSeq: 1, Status: "done", BeforeMsgs: 12, AfterMsgs: 4,
	})
	if sv.Compacting {
		t.Fatalf("done 后应清除 Compacting 标志")
	}
	doneRun := sv.CompactionRuns[len(sv.CompactionRuns)-1]
	ttDone := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(p))
		cards.BuildCompactionRow("cmp-done", &doneRun, false)
	}, 700, 120)
	ttDone.Frame()
	if !ttDone.HasText(m.CompactDoneSummary(12, 4)) {
		t.Fatalf("压完后应转为分隔线形态，画面=%q", ttDone.Texts())
	}
	assertCleanReactive(t, ttDone)

	svManual := &state.SessionView{Id: "s2", Messages: []*statetranscript.ChatMessage{{Id: 1, Seq: 1, Mine: true, Text: "hi", Done: true}}}
	cards.ApplyCompactionProgressToView(svManual, "running", true, "manual", "", 0, "", 10, 3, &session.CompactionRun{Note: "保留接口设计"})
	manRun := svManual.CompactionRuns[0]
	ttMan := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(p))
		cards.BuildCompactionRow("cmp-man", &manRun, false)
	}, 700, 140)
	ttMan.Frame()
	joined := strings.Join(ttMan.Texts(), " ")
	if !strings.Contains(joined, "/compact 保留接口设计") || !strings.Contains(joined, m.CompactRunning()) {
		t.Fatalf("手动 /compact 应渲染用户气泡与进度行，画面=%q", ttMan.Texts())
	}
	assertCleanReactive(t, ttMan)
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
	mcpCall := &statetranscript.ToolCallEntry{
		Id:   "tc-mcp-1",
		Name: "mcp__docs__fetch",
		Done: true,
		Details: json.RawMessage(`{
			"documents": [{"id":"report.pdf","name":"验收报告.pdf","bytes":2048}]
		}`),
	}
	todoCall := &statetranscript.ToolCallEntry{
		Id:      "tc-todo-1",
		Name:    "todo_write",
		Done:    true,
		Details: todoPayload,
	}
	sv := &state.SessionView{
		Id: "s1",
		Messages: []*statetranscript.ChatMessage{
			{Id: 1, Seq: 1, Mine: true, Text: "开始", Done: true},
			{
				Id: 2, Seq: 2, Mine: false, Text: "先看结果", Done: true,
				ToolCalls: []*statetranscript.ToolCallEntry{todoCall, mcpCall},
				ToolImages: []llm.Content{
					{Type: "image", MediaType: "image/svg+xml", Data: base64.StdEncoding.EncodeToString(svgBytes)},
				},
			},
		},
	}
	a := &state.App{CurrentID: "s1", DataDir: tmp, Views: map[string]*state.SessionView{"s1": sv}}
	a.AgentRuntime.Workflow.EnsureInit()
	a.AgentRuntime.Workflow.TodoOpen[sv.UiKey()] = true
	p := theme.Compute(false, s.Hex("#3b82f6"), 0)
	cp := a.EnsurePanes().Primary
	cp.SessionID = "s1"

	v := newView(a, nil)
	ttFoot := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(p))
		cards.BuildInlineTodoCard(a, nil, sv, 640)
		v.buildTranscriptTailFor(sv, cp, sv.Messages, sv.Messages[1], false, true)
		cards.BuildToolMediaStripForGroup(a, nil, sv, cp, "s1", "grp-1", []statetranscript.ToolGroupMember{{Call: mcpCall}})
	}, 900, 480)
	ttFoot.Frame()
	joined := strings.Join(ttFoot.Texts(), " ")
	for _, want := range []string{"补齐单测", "验收报告.pdf"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("应渲染 %q，画面=%q", want, ttFoot.Texts())
		}
	}
	if strings.Contains(joined, "计划还有 2 项未完成") {
		t.Fatalf("主窗格底部已展示未完成待办卡时不应重复渲染「计划还有 2 项未完成」，画面=%q", ttFoot.Texts())
	}
	assertCleanReactive(t, ttFoot)

	// 子窗格未承接主计划卡时，仍保留未完成待办提示行。
	childCP := &pane.ChatPane{ID: "child-1", SessionID: "s1", Mode: pane.ModeChild}
	ttChild := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(p))
		v.buildTranscriptTailFor(sv, childCP, sv.Messages, sv.Messages[1], false, true)
	}, 800, 120)
	ttChild.Frame()
	if !strings.Contains(strings.Join(ttChild.Texts(), " "), "计划还有 2 项未完成") {
		t.Fatalf("子窗格无主计划卡时应保留未完成待办提示行，画面=%q", ttChild.Texts())
	}
	assertCleanReactive(t, ttChild)

	// 存在运行中子 Agent 时隐藏「继续」按钮。
	sv.LastStop = &session.TurnStop{Reason: session.StopReasonMaxTurns}
	a.ReplaceSessionList([]session.Summary{{ID: "sub-2", ParentSessionID: "s1", Owner: "plume.subagents"}})
	a.Views["sub-2"] = &state.SessionView{Id: "sub-2", Cancel: func() {}}
	ttBlocked := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(p))
		v.buildTranscriptTailFor(sv, cp, sv.Messages, sv.Messages[1], false, true)
	}, 800, 120)
	ttBlocked.Frame()
	if ttBlocked.HasText(locales.In("").ChatContinue()) {
		t.Fatalf("有未完成子 Agent 时不应显示「继续」按钮，画面=%q", ttBlocked.Texts())
	}
	assertCleanReactive(t, ttBlocked)
	delete(a.Views, "sub-2")
	a.ReplaceSessionList(nil)

	// 请求被主动放弃（Stopped=true）时不显示「重试」按钮。
	sv.LastStop = &session.TurnStop{Reason: session.StopReasonAborted}
	abortedMsg := &statetranscript.ChatMessage{Id: 3, Seq: 3, Mine: false, Done: true, Stopped: true, Failed: "context canceled"}
	sv.Messages = append(sv.Messages, abortedMsg)
	ttAbort := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(p))
		v.buildTranscriptTailFor(sv, cp, sv.Messages, abortedMsg, false, true)
	}, 800, 120)
	ttAbort.Frame()
	if ttAbort.HasText(locales.In("").RetryConfirmButton()) {
		t.Fatalf("请求被主动放弃时不应显示「重试」按钮，画面=%q", ttAbort.Texts())
	}
	assertCleanReactive(t, ttAbort)
}

func TestDeliveryExcludedFromQuestionNavAndChildHooks(t *testing.T) {
	// 1. Subagent Delivery 与 Peer 消息不得进入 QuestionNav，也不得占用 lastUserIdx。
	sv := &state.SessionView{
		Id: "p1",
		Messages: []*statetranscript.ChatMessage{
			{Id: 1, Seq: 1, Mine: true, Text: "真正的人类提问", Done: true},
			{Id: 2, Seq: 2, Mine: false, Text: "已派出子智能体", Done: true},
			{
				Id: 3, Seq: 3, Mine: true, Done: true,
				Text:     "[internal delivery prompt]",
				Delivery: &session.RecordDeliveryMeta{Kind: "plume.subagents", Summary: "消息来自 @explore"},
			},
			{Id: 4, Seq: 4, Mine: false, Text: "汇总结论", Done: true},
		},
	}
	items := BuildTranscriptItemsForViewWithOptions(sv, false, false, false)
	qs := viewport.CollectNavQuestions(viewport.CollectNavQuestionsSpec{
		LocaleMsgs:    locales.In("zh-Hans"),
		Items:         items,
		Messages:      sv.Messages,
		IsRegularUser: isRegularUserMsg,
		IsHumanUser:   isHumanUserMsg,
	})
	if len(qs) != 1 || qs[0].MsgID != 1 {
		t.Fatalf("QuestionNav 应仅收录真实人类提问，排除 Delivery；got=%+v", qs)
	}
	if isHumanUserMsg(sv.Messages[2]) {
		t.Fatal("Delivery 消息不应被视作人类用户消息")
	}

	// 2. 子会话内 Origin=="parent"（含 resume）走 RenderFirstUserMsg，且被 FilterReplyText 清空的回复不渲染孤立页脚。
	childSV := &state.SessionView{
		Id: "child-2",
		Messages: []*statetranscript.ChatMessage{
			{Id: 10, Seq: 1, Mine: true, Origin: "parent", Text: "raw", DisplayText: "主任务摘要", Done: true},
			{Id: 11, Seq: 2, Mine: false, Text: "重复的结论文本", Done: true},
			{Id: 12, Seq: 3, Mine: true, Origin: "parent", Text: "续跑补充说明", Done: true},
		},
	}
	a := &state.App{CurrentID: "child-2", Views: map[string]*state.SessionView{"child-2": childSV}}
	p := theme.Compute(false, s.Hex("#3b82f6"), 0)
	childPane := pane.NewChatPane("sub-pane", pane.ModeChild)
	childPane.SessionID = "child-2"
	briefByID := map[int]string{}
	childPane.Child = pane.ChildHooks{
		RenderFirstUserMsg: func(msgText string, msgID int, _ float32) bool {
			briefByID[msgID] = msgText
			return true
		},
		FilterReplyText: func(_ int, _ bool, _ string) string {
			return ""
		},
	}
	tt := ui.NewTester(func() {
		theme.Bind(ui.NewSignal(p))
		BuildChatPaneFor(a, nil, childPane)
	}, 720, 480)
	tt.SetLocale("zh-Hans")
	tt.Frame()
	if len(briefByID) != 2 || briefByID[10] != "主任务摘要" || briefByID[12] != "续跑补充说明" {
		t.Fatalf("Origin==parent 与 DisplayText 应均进入 RenderFirstUserMsg，got=%v", briefByID)
	}
	if tt.HasText("复制") {
		t.Fatalf("被 FilterReplyText 去重清空的回复不应留下孤立复制页脚，texts=%q", tt.Texts())
	}
	assertCleanReactive(t, tt)
}

func TestMidTurnDeliveryDoesNotSplitTranscriptRound(t *testing.T) {
	now := time.Now()
	msgs := []*statetranscript.ChatMessage{
		{Id: 1, Seq: 1, Mine: true, Text: "请帮我检查", Done: true, CreatedAt: now},
		{Id: 2, Seq: 2, Mine: false, Text: "已派出独立会话检查。", Done: true, CreatedAt: now.Add(time.Second)},
		{
			Id: 3, Seq: 3, Mine: true, Text: "<session-report id=\"c1\" title=\"勘察\" status=\"done\">\n完成\n</session-report>",
			Done: true, CreatedAt: now.Add(10 * time.Minute),
			Delivery: &session.RecordDeliveryMeta{Kind: "spawned_report", SourceSession: "c1", Status: "done", Summary: "勘察"},
		},
		{Id: 4, Seq: 4, Mine: false, Text: "收到独立会话汇报。", Done: true, CreatedAt: now.Add(10*time.Minute + time.Second)},
	}
	if rounds := countTranscriptRounds(msgs); rounds != 1 {
		t.Fatalf("mid-turn Delivery must not split transcript rounds, got rounds=%d", rounds)
	}
	items := BuildTranscriptItems(msgs, false, false)
	for _, it := range items {
		if it.Msg != nil && it.Msg.Id == 3 {
			if it.Turn != 1 || it.ShowTimeSep || it.TopGap != 10 {
				t.Fatalf("mid-turn Delivery must stay in Turn 1 without ShowTimeSep and with TopGap=10, got %+v", it)
			}
			return
		}
	}
	t.Fatalf("expected Delivery item in transcript items, got %+v", items)
}

func TestDeliveryItemHiddenUntilLastReplyRevealedAndSettleHelpers(t *testing.T) {
	items := []statetranscript.TranscriptItem{
		{Kind: statetranscript.ItemReply, Key: "reply-1"},
		{Kind: statetranscript.ItemDelivery, Key: "delivery-t1-1"},
	}
	if hidden := viewport.VisibleListItems(items, false); len(hidden) != 1 || hidden[0].Kind != statetranscript.ItemReply {
		t.Fatalf("lastReplyRevealed=false 时应过滤 ItemDelivery，got=%+v", hidden)
	}
	if shown := viewport.VisibleListItems(items, true); len(shown) != 2 || shown[1].Kind != statetranscript.ItemDelivery {
		t.Fatalf("lastReplyRevealed=true 时应保留 ItemDelivery，got=%+v", shown)
	}

	dataDir, ws := t.TempDir(), t.TempDir()
	mgr := filechanges.NewManager(dataDir)
	abs := filepath.Join(ws, "demo.txt")
	if err := os.WriteFile(abs, []byte("old\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	rel, bPtr, bStat, warn, err := mgr.CaptureBeforeToolWrite(abs, dataDir)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(abs, []byte("new\n"), 0o644); err != nil {
		rel()
		t.Fatal(err)
	}
	ref := mgr.RecordAfterToolWrite("sess-delivery-gate", ws, abs, bPtr, bStat, "new\n", warn)
	rel()

	app := newWiringTestApp()
	app.DataDir = dataDir
	if app.RT == nil {
		app.RT = &state.Runtime{}
	}
	app.AgentRuntime.Workflow.FileChanges = mgr
	app.AgentRuntime.Workflow.EnsureInit()
	app.ReplaceSessionList([]session.Summary{{ID: "sess-delivery-gate", CWD: ws}})
	cp := app.Composer.Panes.Primary
	cp.SessionID = "sess-delivery-gate"
	sv := &state.SessionView{
		Id: cp.SessionID,
		Messages: []*statetranscript.ChatMessage{
			{Id: 1, Seq: 0, Mine: true, Done: true, Text: "改文件"},
			{Id: 2, Seq: 1, Done: true, ToolCalls: []*statetranscript.ToolCallEntry{{Id: "e1", Name: "write", Done: true, Changes: ref}}},
		},
	}
	v := newView(app, &Host{})
	revealed := ui.NewSignal(false)
	rc := &transcriptRowCtx{
		view: sv, cp: cp, readSnap: func() transcriptSnap { return transcriptSnap{} },
		readCols:          func() transcriptColMetrics { return transcriptColMetrics{bubbleMaxW: 520} },
		lastReplyRevealed: revealed,
	}
	it := statetranscript.TranscriptItem{Kind: statetranscript.ItemDelivery, Key: "delivery-t1-2", TurnMessages: sv.Messages[1:]}
	wantTitle := locales.In("").DeliveryCardTitle(1)
	tt := ui.NewTester(func() {
		theme.Bind(ui.NewSignal(theme.Compute(false, s.Hex("#3b82f6"), 0)))
		v.renderTranscriptRow(rc, it, 8, false)
	}, 640, 200)
	defer tt.Close()
	tt.Frame()
	if tt.HasText(wantTitle) {
		t.Fatalf("lastReplyRevealed=false 时不应渲染交付卡：texts=%q", tt.Texts())
	}
	revealed.Set(true)
	tt.Frame()
	if !tt.HasText(wantTitle) {
		t.Fatalf("lastReplyRevealed 变为 true 后应渲染交付卡 %q：texts=%q", wantTitle, tt.Texts())
	}
	assertCleanReactive(t, tt)

	// 回合刚结算且 SlackHoldUntil 已过期时应回收残留 Slack。
	now := time.Now()
	vp := &statetranscript.TranscriptViewport{Slack: 200, SlackHoldUntil: now.Add(-time.Second)}
	if !viewport.ShouldTrimSlackOnSettle(vp, now, viewport.SettleTrimState{PrevRunning: true}) {
		t.Fatal("回合结算且 Slack 已过期时应触发回收")
	}
}

func TestStaticSessionFollowAnimDoesNotGlideOnLateGrowth(t *testing.T) {
	posWrites := 0
	prevHook := viewport.OnGrowingReplyPinWrite
	viewport.OnGrowingReplyPinWrite = func(_ string, h float32) {
		if h >= 0 {
			posWrites++
		}
	}
	t.Cleanup(func() { viewport.OnGrowingReplyPinWrite = prevHook })

	sv := makeMultiRoundView("sess-static-no-glide", 8, false)
	a := newWiringTestApp()
	a.Prefs.SetReduceMotion("off")
	a.CurrentID = sv.Id
	a.ReplaceSessionList([]session.Summary{{ID: sv.Id, Title: "静态历史会话", CWD: "/tmp/proj"}})
	a.Views[sv.Id] = sv

	cp := pane.NewChatPane(pane.PrimaryID, pane.ModeFull)
	cp.SessionID = sv.Id
	cp.StageW = 820
	a.Composer.Panes.Primary = cp
	a.Composer.Panes.ActiveID = cp.ID

	p := theme.Compute(false, s.RGB(59, 130, 246), 0.5)
	tt := ui.NewTester(func() {
		theme.Bind(ui.NewSignal(p))
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.Shell)).Children(func() {
			BuildTranscriptFor(a, &Host{}, sv, cp)
		})
	}, 820, 480)
	defer tt.Close()
	tt.SetLocale("zh-Hans")
	tt.Frame()

	vp := a.TranscriptViewportFor(cp, sv)
	beforeMaxY := kit.ScrollMaxY(vp.ScrollState)
	if vp == nil || vp.ScrollState == nil || beforeMaxY < 200 {
		t.Fatalf("前置历史会话应充分溢出，MaxY=%.1f", beforeMaxY)
	}

	// 静态历史会话（Cancel == nil）首帧后底部增高时，不应出现任何滚动滞后。
	sv.Messages = append(sv.Messages, &statetranscript.ChatMessage{
		Id: 901, Seq: 901, Mine: false, Done: true,
		Text: "静态迟到补齐段落一。\n\n静态迟到补齐段落二。\n\n静态迟到补齐段落三。",
	})
	a.ViewSignal(sv.Id, sv).BumpMessages()
	tt.Frame()
	afterStaticMaxY := kit.ScrollMaxY(vp.ScrollState)
	if afterStaticMaxY <= beforeMaxY+20 {
		t.Fatalf("静态增高前置未生效：before=%.1f after=%.1f", beforeMaxY, afterStaticMaxY)
	}
	if lag := afterStaticMaxY - kit.ScrollY(vp.ScrollState); lag > 0.5 {
		t.Fatalf("静态历史会话不应出现滚动滞后：lag=%.2f", lag)
	}

	// 一旦同一已挂载会话进入活跃运行态（Cancel != nil），由单一运动源 GrowingReply 平滑释放高度，同时列表保持零下压滚动滞后。
	now := time.Unix(1_700_000_000, 0)
	liveReply := &statetranscript.ChatMessage{
		Id: 999, Seq: 999, Mine: false, Done: false, ModelID: "model-a",
		CreatedAt: now, StartedAt: now, FirstWordAt: now,
		Text: "开始流式输出第一段。\n",
	}
	sv.Messages = append(sv.Messages, liveReply)
	sv.Cancel = func() {}
	liveReply.SyncStream(true)
	a.ViewSignal(sv.Id, sv).BumpMessages()
	a.ViewSignal(sv.Id, sv).BumpRunning()
	tt.Frame()
	writesBeforeLive := posWrites
	for step := 1; step <= 24; step++ {
		liveReply.Text += "\n- 流式新增条目：持续拉高正文验证单一运动源平滑增高且零滚动滞后。"
		liveReply.SyncStream(true)
		a.ViewSignal(sv.Id, sv).BumpMessages()
		tt.Advance(16 * time.Millisecond)
		tt.Frame()
		if lag := kit.ScrollMaxY(vp.ScrollState) - kit.ScrollY(vp.ScrollState); lag > 1.0 {
			t.Fatalf("活跃流式输出第 %d 帧不应产生滚动下压滞后：lag=%.2f", step, lag)
		}
	}
	if posWrites <= writesBeforeLive {
		t.Fatalf("静态会话转入活跃流式输出后 GrowingReply 应持续驱动平滑追高：before=%d after=%d", writesBeforeLive, posWrites)
	}
	assertCleanReactive(t, tt)
}

func TestDeliveryCardExpandsUpwardAtBottomAndHoldsPlaceWhenScrolledAway(t *testing.T) {
	dataDir, ws := t.TempDir(), t.TempDir()
	mgr := filechanges.NewManager(dataDir)
	toolCalls := make([]*statetranscript.ToolCallEntry, 0, 7)
	for i := 1; i <= 7; i++ {
		abs := filepath.Join(ws, fmt.Sprintf("pkg/file%d.go", i))
		if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(abs, []byte("package pkg\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		rel, bPtr, bStat, warn, err := mgr.CaptureBeforeToolWrite(abs, dataDir)
		if err != nil {
			t.Fatal(err)
		}
		after := fmt.Sprintf("package pkg\n// change %d\n", i)
		if err := os.WriteFile(abs, []byte(after), 0o644); err != nil {
			rel()
			t.Fatal(err)
		}
		ref := mgr.RecordAfterToolWrite("sess-deliv-up", ws, abs, bPtr, bStat, after, warn)
		rel()
		toolCalls = append(toolCalls, &statetranscript.ToolCallEntry{
			Id: fmt.Sprintf("call-%d", i), Name: "write", Done: true, Changes: ref,
		})
	}

	sv := makeMultiRoundView("sess-deliv-up", 6, false)
	baseSeq := len(sv.Messages)
	now := time.Unix(1_700_000_000, 0)
	liveReply := &statetranscript.ChatMessage{
		Id: baseSeq + 3, Seq: baseSeq + 2, Mine: false, Done: false, ModelID: "model-a",
		CreatedAt: now, StartedAt: now, FirstWordAt: now,
		Text: "正在写入文件并核对修改摘要。\n",
	}
	sv.Messages = append(sv.Messages,
		&statetranscript.ChatMessage{Id: baseSeq + 1, Seq: baseSeq, Mine: true, Done: true, Text: "批量修改七个文件"},
		&statetranscript.ChatMessage{Id: baseSeq + 2, Seq: baseSeq + 1, Done: true, ToolCalls: toolCalls},
		liveReply,
	)
	sv.Cancel = func() {}

	a := newWiringTestApp()
	a.DataDir = dataDir
	a.Prefs.SetReduceMotion("off")
	a.AgentRuntime.Workflow.FileChanges = mgr
	a.AgentRuntime.Workflow.EnsureInit()
	a.CurrentID = sv.Id
	a.ReplaceSessionList([]session.Summary{{ID: sv.Id, Title: "交付卡向上张开", CWD: ws}})
	a.Views[sv.Id] = sv

	cp := pane.NewChatPane(pane.PrimaryID, pane.ModeFull)
	cp.SessionID = sv.Id
	cp.StageW = 820
	a.Composer.Panes.Primary = cp
	a.Composer.Panes.ActiveID = cp.ID

	posWrites := 0
	prevHook := viewport.OnGrowingReplyPinWrite
	viewport.OnGrowingReplyPinWrite = func(_ string, h float32) {
		if h >= 0 {
			posWrites++
		}
	}
	t.Cleanup(func() { viewport.OnGrowingReplyPinWrite = prevHook })

	const viewH = float32(520)
	p := theme.Compute(true, s.RGB(59, 130, 246), 0.5)
	tt := ui.NewTester(func() {
		theme.Bind(ui.NewSignal(p))
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.Shell)).Children(func() {
			BuildTranscriptFor(a, &Host{Deps: Deps{Cards: &cards.Host{
				OpenReviewPanel: func(string, string, string, string, string, filechanges.Summary) {},
			}},
			}, sv, cp)
		})
	}, 820, viewH)
	defer tt.Close()
	tt.SetLocale("zh-Hans")
	tt.Frame()

	vp := a.TranscriptViewportFor(cp, sv)
	if vp == nil || vp.ListEl == nil || vp.ScrollState == nil {
		t.Fatal("未挂载对话列表视口")
	}

	// 0. 真实经历一轮流式输出使 GrowingReply 活跃追高且列表零滞后，随后结算并等落底。
	for range 20 {
		liveReply.Text += "\n- 流式补齐段落：持续增长触发 GrowingReply 平滑追高。"
		liveReply.SyncStream(true)
		a.ViewSignal(sv.Id, sv).BumpMessages()
		tt.Advance(16 * time.Millisecond)
		if lag := kit.ScrollMaxY(vp.ScrollState) - kit.ScrollY(vp.ScrollState); lag > 1.0 {
			t.Fatalf("前置：流式期间列表不应产生滚动滞后，Y=%.1f MaxY=%.1f lag=%.2f",
				kit.ScrollY(vp.ScrollState), kit.ScrollMaxY(vp.ScrollState), lag)
		}
	}
	if posWrites == 0 {
		t.Fatalf("前置：流式期间 GrowingReply 应活跃执行高度平滑追高")
	}
	liveReply.Text = "已完成 7 个文件修改，请核对下方列表。"
	liveReply.Done = true
	liveReply.FinishedAt = now.Add(2 * time.Second)
	sv.Cancel = nil
	liveReply.SyncStream(false)
	a.ViewSignal(sv.Id, sv).BumpMessages()
	a.ViewSignal(sv.Id, sv).BumpRunning()
	for range 30 {
		tt.Advance(16 * time.Millisecond)
	}
	if kit.ScrollMaxY(vp.ScrollState) < 200 || !vp.IsAtBottom() {
		t.Fatalf("结算落底后应为溢出且贴底状态：Y=%.1f MaxY=%.1f IsAtBottom=%v",
			kit.ScrollY(vp.ScrollState), kit.ScrollMaxY(vp.ScrollState), vp.IsAtBottom())
	}

	m := locales.In("zh-Hans")
	titleText := m.DeliveryCardTitle(7)
	expandText := m.DeliveryShowMoreFiles(2)
	collapseText := m.DeliveryCollapseFiles()

	headerBefore, okH := tt.Find(titleText)
	if !okH {
		t.Fatalf("未找到交付卡标题 %q，texts=%q", titleText, tt.Texts())
	}

	// 1. 滚动条在底端：纯原生 FollowEnd（零定时帧循环）应逐帧零滞后向上张开，5 个文件与二级展开按钮直接可见。
	if err := tt.Click(titleText); err != nil {
		t.Fatalf("点击交付卡一级展开失败：%v", err)
	}
	tt.MoveTo(ui.Point{X: 2, Y: 2})
	for f := 1; f <= 22; f++ {
		tt.Advance(16 * time.Millisecond)
		if lag := kit.ScrollMaxY(vp.ScrollState) - kit.ScrollY(vp.ScrollState); lag > 1.5 {
			t.Fatalf("贴底一级展开第 %d 帧不应出现滚动滞后（若直接跑裸 go test 请改经 scripts/build/mygo_locale.py 运行）：Y=%.1f MaxY=%.1f lag=%.2f",
				f, kit.ScrollY(vp.ScrollState), kit.ScrollMaxY(vp.ScrollState), lag)
		}
	}
	headerOpen5, okH5 := tt.Find(titleText)
	file5Rect, okF5 := tt.Find("file5.go")
	expRect, okExp := tt.Find(expandText)
	if !okH5 || !okF5 || !okExp {
		t.Fatalf("一级展开后应露出标题、file5.go 与展开其余按钮：h=%v f5=%v exp=%v texts=%q", okH5, okF5, okExp, tt.Texts())
	}
	if !(headerOpen5.Y < headerBefore.Y-100) {
		t.Fatalf("贴底一级展开应将顶栏向上推开：beforeY=%.1f afterY=%.1f", headerBefore.Y, headerOpen5.Y)
	}
	if file5Rect.Y+file5Rect.H > viewH || expRect.Y+expRect.H > viewH {
		t.Fatalf("贴底一级展开后文件行与底部按钮应完整留在视口内：file5=%+v exp=%+v viewH=%.0f", file5Rect, expRect, viewH)
	}

	// 2. 仍在底端：点击二级「展开其余 2 个文件」继续向上张开，file7.go 与「收起文件」直接可见。
	if err := tt.Click(expandText); err != nil {
		t.Fatalf("点击二级展开失败：%v", err)
	}
	tt.MoveTo(ui.Point{X: 2, Y: 2})
	for range 22 {
		tt.Advance(16 * time.Millisecond)
	}
	file7Rect, okF7 := tt.Find("file7.go")
	colRect, okCol := tt.Find(collapseText)
	if !okF7 || !okCol || !vp.IsAtBottom() {
		t.Fatalf("二级展开后应保持贴底并显示 file7.go 与收起按钮：f7=%v col=%v atBottom=%v", okF7, okCol, vp.IsAtBottom())
	}
	if file7Rect.Y+file7Rect.H > viewH || colRect.Y+colRect.H > viewH {
		t.Fatalf("二级展开后底部行应完整可见：file7=%+v col=%+v viewH=%.0f", file7Rect, colRect, viewH)
	}

	// 3. 仍在底端：收起二级与一级应对称回落到底端，不残留空洞 Slack 且顶栏回到原位。
	if err := tt.Click(collapseText); err != nil {
		t.Fatalf("点击二级收起失败：%v", err)
	}
	tt.MoveTo(ui.Point{X: 2, Y: 2})
	for range 22 {
		tt.Advance(16 * time.Millisecond)
	}
	if err := tt.Click(titleText); err != nil {
		t.Fatalf("点击一级收起失败：%v", err)
	}
	tt.MoveTo(ui.Point{X: 2, Y: 2})
	for range 22 {
		tt.Advance(16 * time.Millisecond)
	}
	headerRestored, okRest := tt.Find(titleText)
	if !okRest || math.Abs(float64(headerRestored.Y-headerBefore.Y)) > 1.5 || vp.Slack > 0.5 || !vp.IsAtBottom() {
		t.Fatalf("贴底收起后顶栏应回落至原位且零 Slack：restored=%+v before=%+v slack=%.1f atBottom=%v",
			headerRestored, headerBefore, vp.Slack, vp.IsAtBottom())
	}

	// 4. 贴底展开动画中途用户向上滚轮：原生 FollowEnd 立刻让权，不得把用户拉回底端。
	if err := tt.Click(titleText); err != nil {
		t.Fatalf("再次点击一级展开失败：%v", err)
	}
	tt.Advance(48 * time.Millisecond)
	tt.Scroll(ui.Point{X: 410, Y: 260}, 0, -120)
	for range 20 {
		tt.Advance(16 * time.Millisecond)
	}
	if vp.IsAtBottom() || kit.ScrollMaxY(vp.ScrollState)-kit.ScrollY(vp.ScrollState) < 20 {
		t.Fatalf("展开中途上滚后必须立刻解除跟底：Y=%.1f MaxY=%.1f IsAtBottom=%v",
			kit.ScrollY(vp.ScrollState), kit.ScrollMaxY(vp.ScrollState), vp.IsAtBottom())
	}

	// 5. 同帧实时几何判据：即使在下一帧 beforeLayout 更新 AtEnd 前，ScrollState 离底后 IsAtBottom 必须立刻返回 false。
	vp.ResetToLatest()
	for range 4 {
		tt.Advance(16 * time.Millisecond)
	}
	if err := tt.Click(titleText); err != nil {
		t.Fatalf("回底收起失败：%v", err)
	}
	for range 22 {
		tt.Advance(16 * time.Millisecond)
	}
	tt.Scroll(ui.Point{X: 410, Y: 260}, 0, -80)
	if vp.IsAtBottom() {
		t.Fatalf("同帧上滚后 IsAtBottom 必须以实时 ScrollState 为准返回 false：Y=%.1f MaxY=%.1f AtEnd=%v",
			kit.ScrollY(vp.ScrollState), kit.ScrollMaxY(vp.ScrollState), vp.ListEl.AtEnd())
	}
	vp.ResetToLatest()
	for range 4 {
		tt.Advance(16 * time.Millisecond)
	}

	// 6. 滚动条不在底端时保持现状（原地锚定，不把滚动条拉回底端）。
	tt.Scroll(ui.Point{X: 410, Y: 260}, 0, -30)
	for range 6 {
		tt.Advance(16 * time.Millisecond)
	}
	if vp.IsAtBottom() {
		t.Fatalf("前置上滚后应已离开底端：Y=%.1f MaxY=%.1f", kit.ScrollY(vp.ScrollState), kit.ScrollMaxY(vp.ScrollState))
	}
	headerAwayBefore, okAway := tt.Find(titleText)
	if !okAway {
		t.Fatalf("轻度上滚后交付卡标题仍应在视口内，texts=%q", tt.Texts())
	}
	if err := tt.Click(titleText); err != nil {
		t.Fatalf("离底点击交付卡展开失败：%v", err)
	}
	tt.MoveTo(ui.Point{X: 2, Y: 2})
	for range 22 {
		tt.Advance(16 * time.Millisecond)
	}
	headerAwayAfter, okAwayAfter := tt.Find(titleText)
	if !okAwayAfter {
		t.Fatalf("离底展开后交付卡标题应仍在视口内，texts=%q", tt.Texts())
	}
	if math.Abs(float64(headerAwayAfter.Y-headerAwayBefore.Y)) > 1.5 {
		t.Fatalf("离底展开应维持原有原地锚定行为，标题不得上移：before=%.1f after=%.1f", headerAwayBefore.Y, headerAwayAfter.Y)
	}
	if vp.IsAtBottom() {
		t.Fatalf("离底展开不得擅自将滚动条拉回底端：Y=%.1f MaxY=%.1f", kit.ScrollY(vp.ScrollState), kit.ScrollMaxY(vp.ScrollState))
	}

	// 7. 下一轮再次进入流式输出时，GrowingReply 必须继续平滑追高且列表保持零下压滚动滞后。
	vp.ResetToLatest()
	for range 4 {
		tt.Advance(16 * time.Millisecond)
	}
	nextReply := &statetranscript.ChatMessage{
		Id: baseSeq + 5, Seq: baseSeq + 4, Mine: false, Done: false, ModelID: "model-a",
		CreatedAt: now.Add(10 * time.Second), StartedAt: now.Add(10 * time.Second), FirstWordAt: now.Add(10 * time.Second),
		Text: "新一轮流式开始。\n",
	}
	sv.Messages = append(sv.Messages,
		&statetranscript.ChatMessage{Id: baseSeq + 4, Seq: baseSeq + 3, Mine: true, Done: true, Text: "继续下一轮"},
		nextReply,
	)
	sv.Cancel = func() {}
	nextReply.SyncStream(true)
	a.ViewSignal(sv.Id, sv).BumpMessages()
	a.ViewSignal(sv.Id, sv).BumpRunning()
	tt.Frame()
	writesBeforeNext := posWrites
	for range 24 {
		nextReply.Text += "\n- 新一轮流式增高条目：验证单一运动源在下轮继续平滑追高。"
		nextReply.SyncStream(true)
		a.ViewSignal(sv.Id, sv).BumpMessages()
		tt.Advance(16 * time.Millisecond)
		if lag := kit.ScrollMaxY(vp.ScrollState) - kit.ScrollY(vp.ScrollState); lag > 1.0 {
			t.Fatalf("下一轮流式输出不应产生滚动下压滞后：Y=%.1f MaxY=%.1f lag=%.2f",
				kit.ScrollY(vp.ScrollState), kit.ScrollMaxY(vp.ScrollState), lag)
		}
	}
	if posWrites <= writesBeforeNext {
		t.Fatalf("下一轮流式输出 GrowingReply 应继续平滑追高：before=%d after=%d", writesBeforeNext, posWrites)
	}
	assertCleanReactive(t, tt)
}
