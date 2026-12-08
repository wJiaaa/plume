// native_ui_test.go 验证外部引擎原生 subagent 与 MCP task 卡片匹配、sa-* ID 提取以及只读侧栏/环境栏/AgentsBar 渲染。
package subagents

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/collab/subagents"
	subnative "plume/internal/plugin/builtin/collab/subagents/native"
	"plume/internal/ui/tokens/theme"
)

func TestMCPTaskAndNativeSubagentCardMatchingAndParsing(t *testing.T) {
	h := newUITestHarness(t)
	if !h.plugin.MatchToolCard(stateplugins.ToolCardReq{ToolName: "mcp__plume__task"}) {
		t.Fatal("expected MatchToolCard to accept mcp__plume__task")
	}
	if !h.plugin.MatchToolCard(stateplugins.ToolCardReq{ToolName: "mcp__plume_direct__task"}) {
		t.Fatal("expected MatchToolCard to accept mcp__plume_direct__task")
	}
	if !h.plugin.MatchToolCard(stateplugins.ToolCardReq{ToolName: "subagent"}) {
		t.Fatal("expected MatchToolCard to accept subagent")
	}

	// MCP task 调用无 Details JSON 且 CallID 与宿主内部不同，须从文本 Result 中反查 sa-* ID。
	meta := parseCardMeta(stateplugins.ToolCardReq{
		SessionID: "parent-1",
		CallID:    "call_codex_99",
		ToolName:  "task",
		Input:     json.RawMessage(`{"subagent_type":"explore","description":"扫描架构"}`),
		Result:    "Dispatched subagent task sa-deadbeef1234 (@explore, state=running, resource=agent://sa-deadbeef1234).",
	})
	if meta.TaskID != "sa-deadbeef1234" || meta.Agent != "explore" || meta.Description != "扫描架构" {
		t.Fatalf("unexpected parsed MCP task meta: %+v", meta)
	}
}

func TestProviderNativeSubagentRendersPanelBarAndEnvWithoutStop(t *testing.T) {
	h := newUITestHarness(t)
	in, _ := json.Marshal(map[string]any{
		"provider":       "codex",
		"childSessionId": "thr-native-1",
		"agent":          "explorer",
		"description":    "分析插件协议",
		"prompt":         "检查 Codex 插件的 subAgentActivity 与 MCP 配置",
		"model":          "gpt-5.4",
		"activity":       "→ read items.go",
		"toolCalls":      3,
	})
	rec, ok := subnative.ApplyEvent(h.plugin.Registry(), subnative.Event{
		ParentID:   "parent-1",
		TurnID:     "turn-1",
		Kind:       "tool_start",
		ToolCallID: "subagent-thr-native-1",
		ToolInput:  in,
	})
	if !ok || rec.State != domain.TaskRunning {
		t.Fatalf("ApplyEvent failed: ok=%v state=%q", ok, rec.State)
	}
	subnative.ApplyEvent(h.plugin.Registry(), subnative.Event{
		ParentID:   "parent-1",
		TurnID:     "turn-1",
		Kind:       "tool_output_delta",
		ToolCallID: "subagent-thr-native-1",
		ToolOutput: "→ read items.go\n→ grep subAgentActivity\n",
	})

	pal := theme.Compute(false, theme.AccentBlue, 0.6)
	pal.Reduced = true
	m := locales.In("zh-Hans")

	// 1. AgentsBar 渲染原生子智能体描述与实时活动。
	barTester := ui.NewTester(func(c *ui.Context) {
		h.plugin.BuildComposerAbove(c, pal, locales.In(c.Locale()), stateplugins.ComposerAboveReq{
			SessionID: "parent-1", PaneID: "main", CWD: h.wsDir,
		})
	}, 640, 120)
	barTester.SetLocale("zh-Hans")
	barTester.Frame()
	barTester.Frame()
	if !barTester.HasText("分析插件协议") || !barTester.HasText("→ grep subAgentActivity") {
		t.Fatalf("expected AgentsBar to render native task description and live activity; texts=%q", barTester.Texts())
	}

	// 2. EnvironmentSections 渲染原生子智能体行且不显示停止按钮。
	secs := h.plugin.EnvironmentSections(stateplugins.EnvironmentSectionReq{
		SessionID: "parent-1", CWD: h.wsDir,
	}, m)
	if len(secs) != 1 || !secs[0].Running || secs[0].ItemCount != 1 {
		t.Fatalf("unexpected environment sections: %+v", secs)
	}
	envTester := ui.NewTester(func(c *ui.Context) { secs[0].Render(c, pal) }, 320, 200)
	envTester.SetLocale("zh-Hans")
	envTester.Frame()
	if !envTester.HasText("分析插件协议") {
		t.Fatalf("expected EnvironmentSection to show native subagent; texts=%q", envTester.Texts())
	}
	if envTester.HasText("停止") {
		t.Fatalf("provider_native subagent row must not render Stop button; texts=%q", envTester.Texts())
	}

	// 3. 右侧面板渲染 TaskBrief + 只读活动卡片 + 禁用插话提示，无停止按钮。
	h.plugin.selectedTask["parent-1"] = rec.ID
	panelTester := ui.NewTester(func(c *ui.Context) {
		h.plugin.BuildPanelBody(c, pal, locales.In(c.Locale()), stateplugins.PanelBodyReq{
			TabID: 1, SessionID: "parent-1", CWD: h.wsDir, PanelW: 420,
		})
	}, 420, 560)
	panelTester.SetLocale("zh-Hans")
	panelTester.Frame()
	panelTester.Frame()
	if !panelTester.HasText("分析插件协议") || !panelTester.HasText("→ read items.go") || !panelTester.HasText("Codex · gpt-5.4 · 2 条记录") {
		t.Fatalf("expected right panel to render native activity card and provider/model metadata; texts=%q", panelTester.Texts())
	}
	if !panelTester.HasText("由 Codex 自主运行，请在主对话中沟通") {
		t.Fatalf("expected disabled composer placeholder for native subagent; texts=%q", panelTester.Texts())
	}
	if panelTester.HasText("停止") {
		t.Fatalf("provider_native panel header must not render Stop button; texts=%q", panelTester.Texts())
	}

	// 4. 对话流 TaskCard 渲染并能定位到同一个原生任务。
	cardTester := ui.NewTester(func(c *ui.Context) {
		h.plugin.BuildToolCard(c, pal, locales.In(c.Locale()), stateplugins.ToolCardReq{
			SessionID: "parent-1", PaneID: "main", CallID: "subagent-thr-native-1",
			ToolName: "subagent", Input: in, Pending: true,
		})
	}, 520, 80)
	cardTester.SetLocale("zh-Hans")
	cardTester.Frame()
	if !cardTester.HasText("分析插件协议") || !cardTester.HasText("@explorer") || !strings.Contains(h.plugin.liveTaskActivity(rec, bundleFor(nil, m)), "read items.go") {
		t.Fatalf("expected inline TaskCard to render native subagent; texts=%q", cardTester.Texts())
	}
}
