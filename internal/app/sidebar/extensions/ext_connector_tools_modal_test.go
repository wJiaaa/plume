// ext_connector_tools_modal_test.go 验证连接器工具免审批极简弹窗的核心交互与安全护栏：
// 1. 打开弹窗不触发卡片跨行重排，无底栏「完成」与右上角计数，按只读 / 变更 / 高风险无框分组直接展示工具名与说明；
// 2. 顶部「打开全部」「放行只读」「关闭全部」批量操作，含高风险工具时「打开全部」与单行开关均经原生二次确认框；
// 3. 回调报错在弹窗内就地展示、未连接态直达重连，以及中英文热切零重建。
package extensions

import (
	"errors"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	stateext "plume/internal/app/state/extensions"
	"plume/internal/core/agent/runtime/mcp"
	"plume/internal/core/agent/runtime/mcp/store"
)

func sampleToolsModalConnector() stateext.ConnectorItem {
	return stateext.ConnectorItem{
		Config: mcp.ServerConfig{
			ID:        "srv-flows",
			Name:      "Flows MCP",
			Transport: mcp.TransportHTTP,
			URL:       "https://mcp.example.com/flows",
			Enabled:   true,
			Scope:     store.ScopeUser,
		},
		Status: mcp.ServerStatus{State: mcp.StateConnected},
		Tools: []mcp.ToolEntry{
			{
				Name:        "mcp__flows__get_task",
				ServerID:    "srv-flows",
				RawName:     "get_task",
				Description: "Read task detail and comments",
				ReadOnly:    true,
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"task_id": map[string]any{"type": "string"},
					},
					"required": []any{"task_id"},
				},
				Approval: mcp.ToolApprovalMeta{Subject: "mcp__flows__get_task", EffectiveReadOnly: true},
			},
			{
				Name:        "mcp__flows__list_tasks",
				ServerID:    "srv-flows",
				RawName:     "list_tasks",
				Description: "List tasks by board",
				ReadOnly:    true,
				Approval:    mcp.ToolApprovalMeta{Subject: "mcp__flows__list_tasks", EffectiveReadOnly: true},
			},
			{
				Name:        "mcp__flows__create_task",
				ServerID:    "srv-flows",
				RawName:     "create_task",
				Description: "Create a new task",
				Approval:    mcp.ToolApprovalMeta{Subject: "mcp__flows__create_task"},
			},
			{
				Name:        "mcp__flows__update_task",
				ServerID:    "srv-flows",
				RawName:     "update_task",
				Description: "Update an existing task",
				Approval:    mcp.ToolApprovalMeta{Subject: "mcp__flows__update_task"},
			},
			{
				Name:        "mcp__flows__add_comment",
				ServerID:    "srv-flows",
				RawName:     "add_comment",
				Description: "Post a comment",
				Approval:    mcp.ToolApprovalMeta{Subject: "mcp__flows__add_comment"},
			},
			{
				Name:        "mcp__flows__delete_task",
				ServerID:    "srv-flows",
				RawName:     "delete_task",
				Description: "Permanently delete a task",
				Approval:    mcp.ToolApprovalMeta{Subject: "mcp__flows__delete_task", DestructiveHint: true},
			},
		},
		AlwaysAllowed: map[string]bool{},
	}
}

func TestConnectorToolsModalMinimalGroupsBatchAndDangerConfirm(t *testing.T) {
	p := testPalette()
	hub := &stateext.HubState{ActiveTab: stateext.TabConnectors}
	hub.EnsureInit()

	items := []stateext.ConnectorItem{sampleToolsModalConnector()}
	host := HubHost{
		WorkspaceContextHost: WorkspaceContextHost{Reduced: true},
		MCPConnectorsHost: MCPConnectorsHost{
			Connectors: func() []stateext.ConnectorItem { return items },
			OnToggleToolAlwaysAllow: func(_, subject string, allow bool) error {
				if allow {
					items[0].AlwaysAllowed[subject] = true
				} else {
					delete(items[0].AlwaysAllowed, subject)
				}
				return nil
			},
		},
	}

	tester := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.Shell))
		BuildHubPage(hub, host)
		BuildHubOverlays(hub, host)
	}, 1020, 860)
	tester.SetLocale("zh-Hans")
	t.Cleanup(func() { tester.SetLocale("") })
	tester.Frame()

	// 1. 点击卡片入口打开极简弹窗，不触发卡片跨行重排，且不出现底栏「完成」或右上角「0 / 6」。
	if err := tester.Click("工具 6"); err != nil {
		t.Fatalf("点击工具入口失败：%v", err)
	}
	tester.Frame()
	if hub.ToolsModalServerID != "srv-flows" {
		t.Fatalf("应打开 srv-flows 弹窗，got=%q", hub.ToolsModalServerID)
	}
	if connectorNeedsWideCard(hub, items[0]) {
		t.Fatal("打开工具弹窗不得触发卡片跨行撑宽")
	}
	if tester.HasText("完成") || tester.HasText("0 / 6") || tester.HasText("task_id") {
		t.Fatalf("极简弹窗不应显示完成按钮、右上角计数或参数 Schema，texts=%v", tester.Texts())
	}

	// 2. 顶部展示「打开全部」「放行只读」「关闭全部」，分组直接呈现工具名与说明。
	for _, want := range []string{"打开全部", "放行只读", "关闭全部", "只读", "变更", "高风险", "Read task detail and comments"} {
		if !tester.HasText(want) {
			t.Fatalf("弹窗缺少预期文本 %q，texts=%v", want, tester.Texts())
		}
	}

	// 3. 点击顶部「放行只读」仅放行 2 个只读工具。
	if err := tester.Click("放行只读"); err != nil {
		t.Fatalf("点击放行只读失败：%v", err)
	}
	tester.Frame()
	if got := items[0].AllowedToolCount(); got != 2 {
		t.Fatalf("放行只读后应允许 2 项，got=%d", got)
	}

	// 4. 点击顶部「打开全部」时因包含未放行高风险工具，先弹二次确认框，确认后全部开启。
	if err := tester.Click("打开全部"); err != nil {
		t.Fatalf("点击打开全部失败：%v", err)
	}
	tester.Frame()
	if got := items[0].AllowedToolCount(); got != 2 {
		t.Fatalf("打开全部确认前不应直接写入，got=%d", got)
	}
	if !tester.HasText("允许全部工具免确认？") {
		t.Fatalf("存在高风险工具时打开全部应弹确认框，texts=%v", tester.Texts())
	}
	if err := tester.Click("仍然开启"); err != nil {
		t.Fatalf("确认打开全部失败：%v", err)
	}
	tester.Frame()
	if got := items[0].AllowedToolCount(); got != 6 {
		t.Fatalf("确认打开全部后应放行全部 6 项，got=%d", got)
	}

	// 5. 点击顶部「关闭全部」全部清零。
	if err := tester.Click("关闭全部"); err != nil {
		t.Fatalf("点击关闭全部失败：%v", err)
	}
	tester.Frame()
	if got := items[0].AllowedToolCount(); got != 0 {
		t.Fatalf("关闭全部后应清零已允许数量，got=%d", got)
	}

	// 6. 单行拨动高风险工具开关仍须经原生二次确认框。
	if err := tester.Click("免确认 delete_task"); err != nil {
		t.Fatalf("拨动 delete_task 开关失败：%v", err)
	}
	tester.Frame()
	if items[0].AlwaysAllowed["mcp__flows__delete_task"] || !tester.HasText("允许高风险工具免确认？") {
		t.Fatalf("高风险单行开关须经二次确认，texts=%v", tester.Texts())
	}
	if err := tester.Click("仍然开启"); err != nil {
		t.Fatalf("点击高风险确认按钮失败：%v", err)
	}
	tester.Frame()
	if !items[0].AlwaysAllowed["mcp__flows__delete_task"] {
		t.Fatal("确认后应成功放行 delete_task")
	}
	assertCleanExtSignals(t, tester)
}

func TestConnectorToolsModalErrorAndReconnectAndLocaleRoundTrip(t *testing.T) {
	p := testPalette()
	hub := &stateext.HubState{ActiveTab: stateext.TabConnectors}
	hub.EnsureInit()
	hub.OpenToolsModal("srv-err")

	var reconnectCalled bool
	items := []stateext.ConnectorItem{
		{
			Config: mcp.ServerConfig{
				ID:        "srv-err",
				Name:      "Demo Server",
				Transport: mcp.TransportHTTP,
				URL:       "https://demo.example.com/mcp",
				Enabled:   true,
				Scope:     store.ScopeUser,
			},
			Status: mcp.ServerStatus{State: mcp.StateConnected},
			Tools: []mcp.ToolEntry{
				{
					Name:        "mcp__demo__ping",
					ServerID:    "srv-err",
					RawName:     "ping",
					Description: "Check server health",
					ReadOnly:    true,
					Approval:    mcp.ToolApprovalMeta{Subject: "mcp__demo__ping", EffectiveReadOnly: true},
				},
			},
			AlwaysAllowed: map[string]bool{},
		},
		{
			Config: mcp.ServerConfig{
				ID:        "srv-down",
				Name:      "Offline Server",
				Transport: mcp.TransportHTTP,
				URL:       "https://offline.example.com/mcp",
				Enabled:   true,
				Scope:     store.ScopeUser,
			},
			Status: mcp.ServerStatus{State: mcp.StateFailed},
		},
	}

	host := HubHost{
		WorkspaceContextHost: WorkspaceContextHost{Reduced: true},
		MCPConnectorsHost: MCPConnectorsHost{
			Connectors: func() []stateext.ConnectorItem { return items },
			OnToggleToolAlwaysAllow: func(_, _ string, _ bool) error {
				return errors.New("steward active: cannot grant")
			},
			OnReconnectServer: func(id string) error {
				if id == "srv-down" {
					reconnectCalled = true
				}
				return nil
			},
		},
	}

	builds := 0
	tester := ui.NewTester(func() {
		builds++
		ui.Current().Root().Style(s.Background(p.Shell))
		BuildHubOverlays(hub, host)
	}, 920, 760)
	tester.SetLocale("zh-Hans")
	t.Cleanup(func() { tester.SetLocale("") })
	tester.Frame()

	// 1. 权限写入失败时应在弹窗内部就地展示错误并保留弹窗。
	if err := tester.Click("免确认 ping"); err != nil {
		t.Fatalf("点击工具开关失败：%v", err)
	}
	tester.Frame()
	if !tester.HasText("steward active: cannot grant") || hub.ToolsModalServerID != "srv-err" {
		t.Fatalf("报错应在弹窗内展示且不关闭弹窗，texts=%v", tester.Texts())
	}

	// 2. 切语言热更新（中 -> 英 -> 中）必须零重建。
	tester.SetLocale("en")
	tester.Frame()
	if builds != 1 || !tester.HasText("Allow all") || !tester.HasText("Disable all") {
		t.Fatalf("切英文应零重建原位更新：builds=%d texts=%v", builds, tester.Texts())
	}
	tester.SetLocale("zh-Hans")
	tester.Frame()
	if builds != 1 || !tester.HasText("打开全部") || !tester.HasText("关闭全部") {
		t.Fatalf("切回中文应零重建恢复：builds=%d texts=%v", builds, tester.Texts())
	}

	// 3. 切到未连接服务器，空状态应直接提供「重连」入口。
	hub.OpenToolsModal("srv-down")
	SyncHubState(hub)
	tester.Frame()
	if err := tester.Click("重连"); err != nil {
		t.Fatalf("未连接弹窗空状态应提供重连按钮：%v", err)
	}
	if !reconnectCalled {
		t.Fatal("点击弹窗内重连按钮应触发 OnReconnectServer")
	}
	assertCleanExtSignals(t, tester)
}
