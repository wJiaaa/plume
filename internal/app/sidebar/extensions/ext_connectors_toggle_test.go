// ext_connectors_toggle_test.go 回归验证 Wave 2 连接器页对齐能力：
// 1. 插件 .mcp.json 连接器解锁启停开关与 ${NAME} 变量填写/替换/清除，Magpie 外部托管仍只读锁定；
// 2. OAuth 等待态提供可点击「取消」按钮并触发 host.OnCancelOAuth；
// 3. 连接器失败态展示脱敏后的最近 5 行 stderr；
// 4. 自定义连接器支持卡片内就地编辑核心字段（确认保存与失焦自动保存）。
package extensions

import (
	"strings"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	stateext "plume/internal/app/state/extensions"
	"plume/internal/core/agent/runtime/mcp"
	"plume/internal/core/agent/runtime/mcp/store"
)

func TestPluginConnectorToggleVarsAndMagpieRemainsLocked(t *testing.T) {
	p := testPalette()
	hub := &stateext.HubState{ActiveTab: stateext.TabConnectors}
	hub.EnsureInit()

	connectors := []stateext.ConnectorItem{
		{
			Config: mcp.ServerConfig{
				ID:        "plugin__demo__github",
				Name:      "Demo GitHub",
				Transport: mcp.TransportStdio,
				Command:   "npx",
				Args:      []string{"-y", "@demo/mcp-github"},
				Env: map[string]string{
					"GITHUB_TOKEN": "${GITHUB_TOKEN}",
					"API_HOST":     "${API_HOST:-https://api.github.com}",
				},
				Enabled:   true,
				ManagedBy: mcp.ManagedByPlugin,
				Plugin:    "demo",
			},
			Status: mcp.ServerStatus{
				State:   mcp.StateMissing,
				Missing: []string{"GITHUB_TOKEN"},
			},
		},
		{
			Config: mcp.ServerConfig{
				ID:        "external__plume.magpie__linear",
				Name:      "Magpie Linear",
				Transport: mcp.TransportHTTP,
				URL:       "https://mcp.linear.app",
				Enabled:   true,
				ManagedBy: mcp.ManagedByExternal,
			},
			Status:        mcp.ServerStatus{State: mcp.StateConnected},
			ExternalLabel: "Magpie",
		},
	}

	var toggledID string
	var toggledVal bool
	var savedVarsServerID string
	var savedVars []mcp.VarDraft

	host := HubHost{
		Reduced:        true,
		ConnectorsFunc: func() []stateext.ConnectorItem { return connectors },
		OnToggleServer: func(serverID string, enabled bool) error {
			toggledID = serverID
			toggledVal = enabled
			for i := range connectors {
				if connectors[i].Config.ID == serverID {
					connectors[i].Config.Enabled = enabled
				}
			}
			return nil
		},
		OnSavePluginVars: func(serverID string, vars []mcp.VarDraft) error {
			savedVarsServerID = serverID
			savedVars = append([]mcp.VarDraft(nil), vars...)
			return nil
		},
	}

	tester := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.Shell))
		BuildHubPage(p, hub, host)
	}, 980, 900)
	tester.Frame()

	// 1. 插件连接器可切换启停开关，Magpie 外部托管仍显示「只读托管」且不可切换。
	if err := tester.Click("启用连接器 Demo GitHub"); err != nil {
		t.Fatalf("插件连接器应解锁启停开关：%v", err)
	}
	tester.Frame()
	if toggledID != "plugin__demo__github" || toggledVal {
		t.Fatalf("插件连接器启停回调异常：id=%q enabled=%v", toggledID, toggledVal)
	}
	if _, ok := tester.Find("启用连接器 Magpie Linear"); ok {
		t.Fatal("Magpie 外部托管连接器必须维持只读锁定，不得显示启停开关")
	}
	if _, ok := tester.Find("只读托管"); !ok {
		t.Fatal("Magpie 外部托管连接器应显示「只读托管」徽章")
	}

	// 2. 展开插件连接器变量面板：填写 GITHUB_TOKEN、替换并清除 API_HOST 后保存。
	if err := tester.Click("填写变量 (1)"); err != nil {
		t.Fatalf("插件连接器应显示变量填写入口：%v", err)
	}
	tester.Frame()
	pv := hub.PluginVarsFor("plugin__demo__github")
	if pv == nil || len(pv.Slots) < 2 {
		t.Fatalf("插件变量面板应加载占位符槽位：%+v", pv)
	}
	for i, sl := range pv.Slots {
		switch sl.Name {
		case "GITHUB_TOKEN":
			pv.SetSlotValue(i, "ghp_newtokenvalue1234567890")
		case "API_HOST":
			pv.SetSlotValue(i, "https://enterprise.local")
		}
	}
	SyncHubState(hub)
	tester.Frame()
	if err := tester.Click("清除 API_HOST"); err != nil {
		t.Fatalf("点击清除插件变量失败：%v", err)
	}
	tester.Frame()
	if err := tester.Click("保存变量"); err != nil {
		t.Fatalf("点击保存变量失败：%v", err)
	}
	tester.Frame()
	if savedVarsServerID != "plugin__demo__github" || len(savedVars) < 2 {
		t.Fatalf("保存插件变量回调异常：id=%q vars=%+v", savedVarsServerID, savedVars)
	}
	var gotToken, gotHost string
	for _, v := range savedVars {
		if v.Name == "GITHUB_TOKEN" && v.Value != nil {
			gotToken = *v.Value
		}
		if v.Name == "API_HOST" && v.Value != nil {
			gotHost = *v.Value
		}
	}
	if gotToken != "ghp_newtokenvalue1234567890" || gotHost != "" {
		t.Fatalf("插件变量填写与清除结果不符：token=%q host=%q", gotToken, gotHost)
	}
	assertCleanExtSignals(t, tester)
}

func TestOAuthCancelFailedStderrRedactionAndInlineEdit(t *testing.T) {
	p := testPalette()
	hub := &stateext.HubState{ActiveTab: stateext.TabConnectors}
	hub.EnsureInit()
	hub.SetOAuthInFlight("srv-custom", true)

	rawStderr := strings.Join([]string{
		"line-1 old noise",
		"line-2 old noise",
		"line-3 auth header Authorization: Bearer super_secret_token_987654321",
		"line-4 key sk-ant-1234567890abcdefghij",
		"line-5 API_KEY=my_very_secret_api_key_99",
		"line-6 failed to bind port 9090",
		"line-7 exit status 1",
	}, "\n")

	connectors := []stateext.ConnectorItem{
		{
			Config: mcp.ServerConfig{
				ID:        "srv-custom",
				Name:      "My Local MCP",
				Transport: mcp.TransportStdio,
				Command:   "uvx",
				Args:      []string{"mcp-demo"},
				Env:       map[string]string{"MODE": "dev"},
				Enabled:   true,
				Scope:     store.ScopeUser,
			},
			Status: mcp.ServerStatus{
				State:  mcp.StateFailed,
				Error:  "connection exited",
				Stderr: rawStderr,
			},
			UsesOAuth: true,
		},
	}

	var cancelOAuthID string
	var savedDrafts []mcp.ServerDraft
	host := HubHost{
		Reduced:        true,
		ConnectorsFunc: func() []stateext.ConnectorItem { return connectors },
		OnOAuthLogin: func(string) error {
			return nil
		},
		OnCancelOAuth: func(serverID string) error {
			cancelOAuthID = serverID
			return nil
		},
		OnSaveServer: func(_ store.ConfigScope, _ string, draft mcp.ServerDraft) error {
			savedDrafts = append(savedDrafts, draft)
			connectors[0].Config.Name = draft.Name
			connectors[0].Config.Command = draft.Command
			return nil
		},
	}

	tester := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.Shell))
		BuildHubPage(p, hub, host)
	}, 980, 960)
	tester.Frame()

	// 1. 验证失败态展示脱敏后的最近 5 行 stderr（不泄露原文密钥、不显示更早的第 1/2 行）。
	allTexts := strings.Join(tester.Texts(), "\n")
	if !strings.Contains(allTexts, "[secret]") || !strings.Contains(allTexts, "line-7 exit status 1") {
		t.Fatalf("失败态应展示脱敏后的最近 stderr：%s", allTexts)
	}
	for _, forbidden := range []string{"super_secret_token_987654321", "sk-ant-1234567890abcdefghij", "my_very_secret_api_key_99", "line-1 old noise"} {
		if strings.Contains(allTexts, forbidden) {
			t.Fatalf("stderr 展示泄露了敏感信息或未截取尾部行：%q", forbidden)
		}
	}

	// 2. OAuth 等待态点击「取消」按钮应触发 host.OnCancelOAuth 并退出 OAuthInFlight。
	if err := tester.Click("取消"); err != nil {
		t.Fatalf("OAuth 等待态应渲染可点击的取消按钮：%v", err)
	}
	tester.Frame()
	if cancelOAuthID != "srv-custom" || hub.IsOAuthInFlight("srv-custom") {
		t.Fatalf("点击 OAuth 取消后应清理等待态并回调宿主：id=%q inflight=%v", cancelOAuthID, hub.IsOAuthInFlight("srv-custom"))
	}

	// 3. 点击编辑按钮在卡片内展开就地编辑：修改名称与启动命令后测试失焦自动保存与确认保存。
	if err := tester.Click("编辑 My Local MCP"); err != nil {
		t.Fatalf("点击卡片编辑按钮失败：%v", err)
	}
	tester.Frame()
	draft := hub.InlineEditFor("srv-custom")
	if draft == nil {
		t.Fatal("自定义连接器应展开卡片内就地编辑区")
	}
	draft.Name = "My Renamed MCP"
	draft.Command = "npx"
	draft.Dirty = true
	draft.WasFocused = true
	draft.FocusField = ""
	SyncHubState(hub)
	tester.Frame() // 模拟失焦触发自动保存
	if len(savedDrafts) != 1 || savedDrafts[0].Name != "My Renamed MCP" || savedDrafts[0].Command != "npx" {
		t.Fatalf("就地编辑失焦应自动保存最新核心字段：got=%+v", savedDrafts)
	}

	// 再次修改环境变量并点击「保存」按钮确认保存收起。
	draft.AddVarRow()
	draft.MarkVarNameChanged(len(draft.Vars)-1, "NEW_VAR")
	draft.MarkVarValueChanged(len(draft.Vars)-1, "hello")
	SyncHubState(hub)
	tester.Frame()
	if err := tester.Click("保存"); err != nil {
		t.Fatalf("点击就地编辑保存按钮失败：%v", err)
	}
	tester.Frame()
	if hub.InlineEditFor("srv-custom") != nil || len(savedDrafts) != 2 {
		t.Fatalf("点击保存后应提交并收起就地编辑区：open=%v saves=%d", hub.InlineEditFor("srv-custom") != nil, len(savedDrafts))
	}
	assertCleanExtSignals(t, tester)
}
