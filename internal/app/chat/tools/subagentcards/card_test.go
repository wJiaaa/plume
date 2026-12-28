// card_test.go 验证原生对话流子智能体任务卡 BuildTaskCard：实时账本增量刷新、点击直达面板、
// 外部引擎原生名称净化、流式入参预览、派发前报错降级及双主题双语零重建。
package subagentcards

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/extensions/collabdata"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/core/agent/delivery"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

func newSubagentCardPalette(dark bool) theme.Palette {
	p := theme.Compute(dark, theme.AccentBlue, 0.6)
	p.Reduced = true
	return p
}

func assertCleanSubagentCardReactive(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if got := tt.Untracked(); len(got) > 0 {
		t.Fatalf("存在未追踪信号读取：%v", got)
	}
	if got := tt.StaticEffects(); len(got) > 0 {
		t.Fatalf("存在静态效果：%v", got)
	}
	if got := tt.OwnedWrites(); len(got) > 0 {
		t.Fatalf("存在渲染期非法写信号 OwnedWrites：%v", got)
	}
}

func TestSubagentCardLiveRefreshClickAndProviderNative(t *testing.T) {
	liveSnap := collabdata.TaskSnapshot{
		TaskRecord: delivery.TaskRecord{
			ID:              "sa-live-1",
			ParentSessionID: "sess-p1",
			ChildSessionID:  "sess-c1",
			ToolCallID:      "call-1",
			Agent:           "explore",
			Description:     "检索认证模块",
			State:           collabdata.TaskRunning,
			Origin:          collabdata.TaskOriginLocal,
		},
	}
	var (
		watchFn func()
		opened  []OpenTaskReq
	)
	host := Host{
		GetTask: func(parentID, taskID, callID string) (collabdata.TaskSnapshot, bool) {
			if taskID == "sa-live-1" || callID == "call-1" {
				return liveSnap.Clone(), true
			}
			return collabdata.TaskSnapshot{}, false
		},
		WatchTasks: func(_ *ui.Context, fn func()) func() {
			watchFn = fn
			return func() { watchFn = nil }
		},
		OpenTask: func(req OpenTaskReq) {
			opened = append(opened, req)
		},
	}

	rawDet, _ := json.Marshal(map[string]any{
		"taskId": "sa-live-1", "parentSessionId": "sess-p1", "childSessionId": "sess-c1",
		"agent": "explore", "description": "检索认证模块", "state": "running",
	})
	spec := CardSpec{
		ToolCardReq: stateplugins.ToolCardReq{
			PaneID: "main", SessionID: "sess-p1", CallID: "call-1",
			ToolName: "task", Details: rawDet,
		},
	}

	palSig := ui.NewSignal(newSubagentCardPalette(false))
	tt := ui.NewTester(func() {
		theme.Bind(palSig)
		BuildTaskCard(spec, host)
	}, 640, 200)
	t.Cleanup(tt.Close)
	tt.SetLocale("zh-Hans")
	tt.Frame()
	tt.Frame()

	if !tt.HasText("explore") || !tt.HasText("检索认证模块") {
		t.Fatalf("任务卡缺少角色名或描述：%v", tt.Texts())
	}
	if err := tt.Click("检索认证模块"); err != nil {
		t.Fatalf("点击任务卡失败：%v", err)
	}
	tt.Frame()
	if len(opened) != 1 || opened[0].TaskID != "sa-live-1" || opened[0].ChildSessionID != "sess-c1" {
		t.Fatalf("点击任务卡未正确路由宿主 OpenTask：got=%+v", opened)
	}

	// 实时账本增量刷新描述与终态，随后切换暗色与英文无未追踪读取。
	liveSnap.Description = "认证模块检索完成"
	liveSnap.State = collabdata.TaskDone
	if watchFn != nil {
		watchFn()
	}
	tt.Frame()
	if !tt.HasText("认证模块检索完成") {
		t.Fatalf("实时增量刷新未生效：%v", tt.Texts())
	}
	palSig.Set(newSubagentCardPalette(true))
	tt.SetLocale("en")
	tt.Frame()
	assertCleanSubagentCardReactive(t, tt)

	// 外部引擎原生只读快照净化内部 eng-* 标识并清空 ChildSessionID。
	nativeSnap := ParseTaskCardSnapshot(CardSpec{
		ToolCardReq: stateplugins.ToolCardReq{
			SessionID: "sess-p1", CallID: "call-nat", ToolName: "Agent",
			Details: json.RawMessage(`{"id":"sa-nat-1","childSessionId":"remote-1","agent":"eng-com-plumeai-codex","provider":"eng-codex","description":"External run"}`),
		},
	}, func(provider string) (string, string, bool) {
		if provider == "eng-codex" {
			return "Codex (ACP)", "terminal", true
		}
		return "", "", false
	})
	if nativeSnap.Agent != "codex" || !nativeSnap.IsProviderNative() || nativeSnap.ChildSessionID != "" {
		t.Fatalf("外部引擎任务卡净化失败：%+v", nativeSnap)
	}
}

func TestSubagentCardStreamingPreviewAndErrorFallback(t *testing.T) {
	streamSpec := CardSpec{
		ToolCardReq: stateplugins.ToolCardReq{
			PaneID: "main", SessionID: "sess-p2", CallID: "call-stream",
			ToolName: "task", Partial: `{"agent":"review","description":"审阅支付改动`,
			Pending: true,
		},
	}
	errSpec := CardSpec{
		ToolCardReq: stateplugins.ToolCardReq{
			PaneID: "main", SessionID: "sess-p2", CallID: "call-err",
			ToolName: "task", Done: true, IsError: true,
			Result: "unknown subagent role",
		},
	}

	var clicked bool
	host := Host{OpenTask: func(OpenTaskReq) { clicked = true }}
	palSig := ui.NewSignal(newSubagentCardPalette(false))
	tt := ui.NewTester(func() {
		theme.Bind(palSig)
		BuildTaskCard(streamSpec, host)
		BuildTaskCard(errSpec, host)
	}, 640, 240)
	t.Cleanup(tt.Close)
	tt.SetLocale("zh-Hans")
	tt.Frame()
	assertCleanSubagentCardReactive(t, tt)

	joined := strings.Join(tt.Texts(), " ")
	if !strings.Contains(joined, "review") || !strings.Contains(joined, "审阅支付改动") {
		t.Fatalf("流式任务卡未提取未闭合 JSON 预览：%q", joined)
	}
	if !strings.Contains(joined, "unknown subagent role") {
		t.Fatalf("派发前错误降级行缺少错误摘要：%q", joined)
	}
	_ = tt.Click("unknown subagent role")
	tt.Frame()
	if clicked {
		t.Fatal("派发前无任务 ID 的报错降级行不得触发 OpenTask")
	}

	// 验证空结果回退国际化默认错误提示。
	emptyErrSpec := CardSpec{
		ToolCardReq: stateplugins.ToolCardReq{
			PaneID: "main", SessionID: "sess-p2", CallID: "call-err2",
			ToolName: "task", Done: true, IsError: true,
		},
	}
	tt2 := ui.NewTester(func() {
		theme.Bind(palSig)
		BuildTaskCard(emptyErrSpec, Host{})
	}, 640, 120)
	t.Cleanup(tt2.Close)
	tt2.SetLocale("en")
	tt2.Frame()
	if !tt2.HasText(locales.In("en").SubagentsCardDispatchFailed()) {
		t.Fatalf("缺少英文默认派发失败文案：%v", tt2.Texts())
	}
	assertCleanSubagentCardReactive(t, tt2)
}
