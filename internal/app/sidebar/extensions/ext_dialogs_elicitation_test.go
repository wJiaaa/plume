// ext_dialogs_elicitation_test.go 验证扩展弹窗与托管连接器边界：
// 1. 聚焦输入框时点击暗幕可关闭（Esc 仍先退焦再关窗，Saving 时才锁止暗幕关闭）；
// 2. 只读托管连接器禁配开关（保留单工具 AlwaysAllow / 重连 / OAuth）；
// 3. 大记忆文件预览限 800 行有界截断提示。
package extensions

import (
	"fmt"
	"strings"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	stateext "plume/internal/app/state/extensions"
	"plume/internal/core/agent/runtime/mcp"
	"plume/internal/core/agent/runtime/mcp/oauth"
	"plume/internal/core/commands/memory"
)

func TestModalDialogsAllowBackdropCloseWhileInputFocused(t *testing.T) {
	p := testPalette()

	// 1. 技能编辑弹窗：输入框获焦时按 Esc 先退焦不关窗；再次聚焦后点击暗幕（左上角 8,8）必须立即关闭！
	hub := &stateext.HubState{ActiveTab: stateext.TabSkills}
	hub.EnsureInit()
	hub.SkillEditor = stateext.SkillEditorState{
		Open:       true,
		SkillName:  "demo-skill",
		SkillPath:  "/tmp/demo/SKILL.md",
		Content:    "initial content",
		Original:   "initial content",
		FocusField: "content",
	}
	skillTester := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.Shell))
		BuildHubOverlays(hub, HubHost{WorkspaceContextHost: WorkspaceContextHost{Reduced: true}})
	}, 960, 760)
	skillTester.Frame()
	if !hub.SkillEditor.Open || hub.SkillEditor.FocusField != "content" {
		t.Fatalf("技能编辑弹窗打开后文本域应获焦：open=%v focus=%q", hub.SkillEditor.Open, hub.SkillEditor.FocusField)
	}
	// Saving=true 时点击暗幕不得关闭。
	hub.SkillEditor.Saving = true
	SyncHubState(hub)
	skillTester.Frame()
	skillTester.Press(ui.Point{X: 8, Y: 8}, 0)
	skillTester.Frame()
	skillTester.Release(ui.Point{X: 8, Y: 8})
	skillTester.Frame()
	if !hub.SkillEditor.Open {
		t.Fatal("Saving=true 时点击暗幕不应关闭技能编辑弹窗")
	}
	// Saving=false 且输入框聚焦时点击暗幕必须关闭。
	hub.SkillEditor.Saving = false
	SyncHubState(hub)
	skillTester.Frame()
	skillTester.Press(ui.Point{X: 8, Y: 8}, 0)
	skillTester.Frame()
	skillTester.Release(ui.Point{X: 8, Y: 8})
	skillTester.Frame()
	if hub.SkillEditor.Open {
		t.Fatal("输入框聚焦但未保存中时，点击暗幕应立即关闭技能编辑弹窗")
	}
	assertCleanExtSignals(t, skillTester)

	// 2. MCP 连接器编辑弹窗：名称框获焦时点击暗幕直接关闭。
	hub.ServerEditor.OpenNew("user")
	srvTester := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.Shell))
		BuildHubOverlays(hub, HubHost{WorkspaceContextHost: WorkspaceContextHost{Reduced: true}})
	}, 960, 760)
	srvTester.Frame()
	if !hub.ServerEditor.Open || hub.ServerEditor.FocusField != "name" {
		t.Fatalf("连接器编辑弹窗打开后名称输入框应获焦：open=%v focus=%q", hub.ServerEditor.Open, hub.ServerEditor.FocusField)
	}
	srvTester.Press(ui.Point{X: 8, Y: 8}, 0)
	srvTester.Frame()
	srvTester.Release(ui.Point{X: 8, Y: 8})
	srvTester.Frame()
	if hub.ServerEditor.Open {
		t.Fatal("连接器编辑弹窗输入框聚焦时点击暗幕应立即关闭")
	}
	assertCleanExtSignals(t, srvTester)
}

func TestReadOnlyManagedConnectorHidesConfigTogglesAndKeepsToolAllow(t *testing.T) {
	p := testPalette()
	hub := &stateext.HubState{ActiveTab: stateext.TabConnectors}
	hub.EnsureInit()
	hub.ExpandedServerTools["srv-ext"] = true

	var toggleErrCalls int
	var allowCalled, reconnectCalled, oauthCalled bool
	host := HubHost{
		WorkspaceContextHost: WorkspaceContextHost{Reduced: true},
		MCPConnectorsHost: MCPConnectorsHost{
			Connectors: func() []stateext.ConnectorItem {
				return []stateext.ConnectorItem{
					{
						Config: mcp.ServerConfig{
							ID:        "srv-ext",
							Name:      "Magpie GitHub",
							Transport: mcp.TransportHTTP,
							URL:       "https://mcp.example.com",
							Enabled:   true,
							ManagedBy: mcp.ManagedByExternal,
						},
						Status: mcp.ServerStatus{
							State:       mcp.StateNeedsLogin,
							LoginReason: oauth.ReasonNever,
						},
						Tools: []mcp.ToolEntry{
							{
								Name:     "mcp__ext__search",
								ServerID: "srv-ext",
								RawName:  "search",
								Approval: mcp.ToolApprovalMeta{Subject: "mcp__ext__search"},
							},
						},
						AlwaysAllowed: map[string]bool{},
						UsesOAuth:     true,
					},
				}
			},
			OnToggleServer:        func(string, bool) error { toggleErrCalls++; return fmt.Errorf("read-only") },
			OnTogglePinned:        func(string, bool) error { toggleErrCalls++; return fmt.Errorf("read-only") },
			OnTogglePerSession:    func(string, bool) error { toggleErrCalls++; return fmt.Errorf("read-only") },
			OnToggleTrustReadOnly: func(string, bool) error { toggleErrCalls++; return fmt.Errorf("read-only") },
			OnToggleToolAlwaysAllow: func(_, _ string, allow bool) error {
				allowCalled = allow
				return nil
			},
			OnReconnectServer: func(string) error { reconnectCalled = true; return nil },
			OnOAuthLogin:      func(string) error { oauthCalled = true; return nil },
		},
	}

	tester := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.Shell))
		BuildHubPage(hub, host)
	}, 960, 820)
	tester.Frame()

	// 4 个会改写配置的开关必须隐藏，绝不暴露点击即报错的入口。
	for _, forbidden := range []string{
		"启用连接器 Magpie GitHub",
		"信任只读注解 Magpie GitHub",
		"常驻",
		"每会话独立",
	} {
		if _, ok := tester.Find(forbidden); ok {
			t.Fatalf("只读托管连接器不应渲染可写开关 %q，texts=%v", forbidden, tester.Texts())
		}
	}
	if _, ok := tester.Find("只读托管"); !ok {
		t.Fatalf("只读托管连接器应显示只读托管徽标，texts=%v", tester.Texts())
	}

	// 单工具 AlwaysAllow、重连与 OAuth 必须保留可用。
	if err := tester.Click("始终允许 search"); err != nil {
		t.Fatalf("只读托管连接器应保留单工具始终允许开关：%v", err)
	}
	if err := tester.Click("重连 Magpie GitHub"); err != nil {
		t.Fatalf("只读托管连接器应保留重连按钮：%v", err)
	}
	if err := tester.Click("OAuth 登录"); err != nil {
		t.Fatalf("只读托管连接器应保留 OAuth 登录按钮：%v", err)
	}
	if !allowCalled || !reconnectCalled || !oauthCalled || toggleErrCalls != 0 {
		t.Fatalf("只读托管连接器回调状态异常：allow=%v reconnect=%v oauth=%v errCalls=%d", allowCalled, reconnectCalled, oauthCalled, toggleErrCalls)
	}
	assertCleanExtSignals(t, tester)
}

func TestConnectedNonOAuthConnectorHidesOAuthControls(t *testing.T) {
	p := testPalette()
	hub := &stateext.HubState{ActiveTab: stateext.TabConnectors}
	hub.EnsureInit()

	host := HubHost{
		WorkspaceContextHost: WorkspaceContextHost{Reduced: true},
		MCPConnectorsHost: MCPConnectorsHost{
			Connectors: func() []stateext.ConnectorItem {
				return []stateext.ConnectorItem{
					{
						Config: mcp.ServerConfig{
							ID:        "srv-magpie-local",
							Name:      "magpie",
							Transport: mcp.TransportHTTP,
							URL:       "http://127.0.0.1:3425/mcp/magpie/hub",
							Enabled:   true,
							ManagedBy: mcp.ManagedByExternal,
						},
						Status:        mcp.ServerStatus{State: mcp.StateConnected},
						AlwaysAllowed: map[string]bool{},
						UsesOAuth:     true,
						OAuthSignedIn: false,
					},
				}
			},
			OnOAuthLogin: func(string) error { return nil },
		},
	}

	tester := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.Shell))
		BuildHubPage(hub, host)
	}, 960, 820)
	tester.SetLocale("zh-Hans")
	t.Cleanup(func() { tester.SetLocale("") })
	tester.Frame()

	for _, forbidden := range []string{"OAuth 登录", "重新授权", "退出登录"} {
		if _, ok := tester.Find(forbidden); ok {
			t.Fatalf("免 OAuth 已直连 HTTP 连接器不应误显按钮 %q，texts=%v", forbidden, tester.Texts())
		}
	}
	assertCleanExtSignals(t, tester)
}

func TestHubActionErrorBannerDismissAndTabSwitchClear(t *testing.T) {
	p := testPalette()
	hub := &stateext.HubState{
		ActiveTab:   stateext.TabConnectors,
		ActionError: "mcp oauth noMetadata",
	}
	hub.EnsureInit()

	host := HubHost{
		WorkspaceContextHost: WorkspaceContextHost{Reduced: true},
	}
	tester := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.Shell))
		BuildHubPage(hub, host)
	}, 960, 820)
	tester.SetLocale("zh-Hans")
	t.Cleanup(func() { tester.SetLocale("") })
	tester.Frame()

	if !tester.HasText("mcp oauth noMetadata") {
		t.Fatalf("存在 ActionError 时应展示错误横幅，texts=%v", tester.Texts())
	}
	if err := tester.Click("关闭"); err != nil {
		t.Fatalf("ActionError 横幅应提供可点击关闭按钮：%v", err)
	}
	tester.Frame()
	if hub.ActionError != "" || tester.HasText("mcp oauth noMetadata") {
		t.Fatalf("点击关闭后应清空 ActionError 并隐藏横幅：err=%q texts=%v", hub.ActionError, tester.Texts())
	}

	// 切换分类页签时也应自动清空上一页签遗留的 ActionError。
	hub.ActionError = "connector error"
	SyncHubState(hub)
	tester.Frame()
	if !tester.HasText("connector error") {
		t.Fatalf("应重新展示错误横幅，texts=%v", tester.Texts())
	}
	hub.SetTab(stateext.TabSkills)
	SyncHubState(hub)
	tester.Frame()
	if hub.ActionError != "" || tester.HasText("connector error") {
		t.Fatalf("切换分类页签后应清空旧 ActionError：err=%q texts=%v", hub.ActionError, tester.Texts())
	}
	assertCleanExtSignals(t, tester)
}

func TestMemoryPreviewModalCapsLargeFiles(t *testing.T) {
	p := testPalette()

	// 1. 构造 1200 行大记忆文件，验证仅渲染前 800 行且出现截断提示 Banner。
	var sb strings.Builder
	for i := 1; i <= 1200; i++ {
		fmt.Fprintf(&sb, "LINE-%04d memory entry content\n", i)
	}
	fullContent := sb.String()
	lines, truncated := sliceMemoryPreviewLines(fullContent, maxMemoryPreviewLines, maxMemoryPreviewBytes)
	if !truncated || len(lines) != maxMemoryPreviewLines {
		t.Fatalf("1200 行正文应截断为 %d 行：len=%d truncated=%v", maxMemoryPreviewLines, len(lines), truncated)
	}

	memState := &stateext.MemoryPreviewState{}
	memState.Show(memory.MemoryFileRef{Kind: "summary", Path: "/repo/MEMORY.md", Chars: len(fullContent)}, "大记忆文件", fullContent)
	var copied string
	memTester := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.Shell))
		BuildMemoryFileModal(memState, MemoryModalHost{
			OnCopyText: func(text string) { copied = text },
		})
	}, 860, 720)
	memTester.Frame()

	if _, ok := memTester.Find("LINE-0001 memory entry content"); !ok {
		t.Fatal("预览弹窗应渲染首行内容")
	}
	if _, ok := memTester.Find("LINE-0900 memory entry content"); ok {
		t.Fatal("超过 800 行上限的内容不应创建文本节点")
	}
	foundTruncNotice := false
	for _, txt := range memTester.Texts() {
		if strings.Contains(txt, "仅预览前 800 行") {
			foundTruncNotice = true
			break
		}
	}
	if !foundTruncNotice {
		t.Fatalf("大文件截断时应提示仅预览前 800 行并引导外部打开，texts=%v", memTester.Texts())
	}
	if err := memTester.Click("复制"); err != nil {
		t.Fatalf("点击复制失败：%v", err)
	}
	if copied != fullContent {
		t.Fatal("点击复制应仍复制完整记忆正文")
	}
	assertCleanExtSignals(t, memTester)
}
