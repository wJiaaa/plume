// ext_dialogs_elicitation_test.go 回归验证 Wave 4A 扩展界面修复：
// 1. 聚焦输入框时点击暗幕可关闭（Esc 仍先退焦再关窗，Saving 时才锁止暗幕关闭）；
// 2. Elicitation FIFO 自动出队与多会话隔离防串显；
// 3. 只读托管连接器禁配开关（保留单工具 AlwaysAllow / 重连 / OAuth）；
// 4. 500 条钩子运行记录按会话精确隔离；
// 5. 大记忆文件预览限 800 行有界截断提示。
package extensions

import (
	"fmt"
	"strings"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	stateext "plume/internal/app/state/extensions"
	"plume/internal/core/agent/runtime/hooks"
	"plume/internal/core/agent/runtime/mcp"
	"plume/internal/core/agent/runtime/mcp/content"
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

	// 3. 钩子运行记录弹窗：搜索框获焦时按 Esc 先退焦不关窗，聚焦态点击暗幕直接关闭。
	runs := &stateext.HookRunsModalState{}
	runs.Show("s1")
	runs.FocusField = "search"
	runsTester := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.Shell))
		BuildHookRunsModal(runs, HookRunsHost{})
	}, 960, 760)
	runsTester.Frame()
	runsTester.Key(0, ui.KeyEscape)
	runsTester.Frame()
	if !runs.Open || runs.FocusField != "dialog" {
		t.Fatalf("搜索框聚焦按 Esc 应先退焦不关窗：open=%v focus=%q", runs.Open, runs.FocusField)
	}
	runs.FocusField = "search"
	SyncHookRunsState(runs)
	runsTester.Frame()
	runsTester.Press(ui.Point{X: 8, Y: 8}, 0)
	runsTester.Frame()
	runsTester.Release(ui.Point{X: 8, Y: 8})
	runsTester.Frame()
	if runs.Open {
		t.Fatal("运行记录弹窗搜索框聚焦时点击暗幕应立即关闭")
	}
	assertCleanExtSignals(t, runsTester)
}

func TestElicitationCardSessionIsolationAndFIFOAdvance(t *testing.T) {
	p := testPalette()
	st := &stateext.ElicitationState{}

	var answered []string
	st.Enqueue(mcp.ElicitContext{
		ServerID:   "srv-a",
		ServerName: "Alpha MCP",
		SessionID:  "s1",
		Request: content.FormRequest{
			Message: "请输入会话 s1 的参数",
			Fields:  []content.FormField{{Name: "key", Label: "密钥名", Type: "string", Required: true}},
		},
	}, func(ans mcp.ElicitAnswer) error {
		answered = append(answered, "s1:"+string(ans.Action))
		return nil
	})
	st.Enqueue(mcp.ElicitContext{
		ServerID:   "srv-b",
		ServerName: "Beta MCP",
		SessionID:  "s1",
		Request: content.FormRequest{
			Message: "请输入会话 s1 的第二条参数",
			Fields:  []content.FormField{{Name: "env", Label: "目标环境", Type: "string"}},
		},
	}, func(ans mcp.ElicitAnswer) error {
		answered = append(answered, "s1-2:"+string(ans.Action))
		return nil
	})

	currentSID := ui.NewSignal("s2")
	switchedTo := ""
	tester := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.Shell))
		BuildElicitationCard(st, ElicitationHost{
			Reduced:          true,
			CurrentSessionID: currentSID.Get,
			OnSwitchSession:  func(sid string) { switchedTo = sid },
		})
	}, 640, 680)

	// 1. 当前在会话 s2：绝不串显 s1 的表单卡与提交按钮，仅显示轻提示与跳转按钮。
	tester.Frame()
	if _, ok := tester.Find("提交"); ok {
		t.Fatalf("跨会话时严禁渲染表单提交按钮，texts=%v", tester.Texts())
	}
	if _, ok := tester.Find("其他会话有来自「Alpha MCP」的待补充信息请求（另有 1 条排队）"); !ok {
		t.Fatalf("跨会话时应渲染轻提示条，texts=%v", tester.Texts())
	}
	if err := tester.Click("前往处理"); err != nil {
		t.Fatalf("点击前往处理失败：%v", err)
	}
	if switchedTo != "s1" {
		t.Fatalf("前往处理应回调目标会话 s1，got=%q", switchedTo)
	}

	// 2. 切回会话 s1：展示 Alpha MCP 表单卡与 +1 排队；点击拒绝后自动出队激活 Beta MCP。
	currentSID.Set("s1")
	tester.Frame()
	if _, ok := tester.Find("Alpha MCP 请求补充信息"); !ok {
		t.Fatalf("匹配会话应渲染 Alpha MCP 表单卡，texts=%v", tester.Texts())
	}
	if _, ok := tester.Find("+1 排队"); !ok {
		t.Fatalf("应展示 +1 排队徽标，texts=%v", tester.Texts())
	}
	if err := tester.Click("拒绝提供"); err != nil {
		t.Fatalf("点击拒绝提供失败：%v", err)
	}
	tester.Frame()
	if st.Active == nil || st.Active.ServerID != "srv-b" || st.QueuedCount != 0 {
		t.Fatalf("首条决议后应自动出队激活 Beta MCP：active=%+v queued=%d", st.Active, st.QueuedCount)
	}
	if _, ok := tester.Find("Beta MCP 请求补充信息"); !ok {
		t.Fatalf("界面应自动切到 Beta MCP 表单卡，texts=%v", tester.Texts())
	}
	if len(answered) != 1 || answered[0] != "s1:decline" {
		t.Fatalf("首条决议回调异常：%v", answered)
	}
	assertCleanExtSignals(t, tester)
}

func TestElicitationCardWelcomePageIsolatesBackgroundSession(t *testing.T) {
	p := testPalette()
	st := &stateext.ElicitationState{}
	st.Enqueue(mcp.ElicitContext{
		ServerID:   "srv-bg",
		ServerName: "SecretMCP",
		SessionID:  "s1",
		Request: content.FormRequest{
			Message: "请输入后台会话 s1 的生产凭证",
			Fields:  []content.FormField{{Name: "token", Label: "生产令牌", Type: "string", Required: true}},
		},
	}, func(mcp.ElicitAnswer) error { return nil })

	currentSID := ui.NewSignal("")
	switchedTo := ""
	tester := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.Shell))
		BuildElicitationCard(st, ElicitationHost{
			Reduced:          true,
			FilterBySession:  true,
			CurrentSessionID: currentSID.Get,
			OnSwitchSession:  func(sid string) { switchedTo = sid },
		})
	}, 640, 680)

	// 1. 欢迎页（CurrentSessionID == ""）且 FilterBySession == true：不得串显后台会话 s1 的敏感表单。
	tester.Frame()
	if _, ok := tester.Find("提交"); ok {
		t.Fatalf("欢迎页遇后台会话 Elicitation 严禁渲染提交按钮，texts=%v", tester.Texts())
	}
	if _, ok := tester.Find("请输入后台会话 s1 的生产凭证"); ok {
		t.Fatalf("欢迎页遇后台会话 Elicitation 严禁渲染敏感表单正文，texts=%v", tester.Texts())
	}
	if _, ok := tester.Find("其他会话有来自「SecretMCP」的待补充信息请求"); !ok {
		t.Fatalf("欢迎页应展示跨会话跳转轻提示，texts=%v", tester.Texts())
	}
	if err := tester.Click("前往处理"); err != nil {
		t.Fatalf("点击欢迎页前往处理失败：%v", err)
	}
	if switchedTo != "s1" {
		t.Fatalf("点击前往处理应跳转至后台会话 s1，got=%q", switchedTo)
	}

	// 2. 切回源会话 s1 后恢复渲染完整表单卡。
	currentSID.Set("s1")
	tester.Frame()
	if _, ok := tester.Find("SecretMCP 请求补充信息"); !ok {
		t.Fatalf("切回源会话 s1 后应渲染完整表单卡，texts=%v", tester.Texts())
	}
	if _, ok := tester.Find("提交"); !ok {
		t.Fatalf("切回源会话 s1 后应显示提交按钮，texts=%v", tester.Texts())
	}
	assertCleanExtSignals(t, tester)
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
						Status: mcp.ServerStatus{State: mcp.StateConnected},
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

func TestMemoryPreviewModalCapsLargeFilesAndHookRunsFiltersSession(t *testing.T) {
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

	// 2. HookRunsModal 按会话精确隔离，混入其他会话记录不串显也不计入总数。
	runsState := &stateext.HookRunsModalState{}
	runsState.Show("s1")
	runsTester := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.Shell))
		BuildHookRunsModal(runsState, HookRunsHost{
			Records: func() []hooks.RunRecord {
				return []hooks.RunRecord{
					{ID: "hk-s1", SessionID: "s1", Event: hooks.EventPreToolUse, Command: "cmd-s1", Status: hooks.RunStatusOK},
					{ID: "hk-s2", SessionID: "s2", Event: hooks.EventPreToolUse, Command: "cmd-s2", Status: hooks.RunStatusBlocked},
				}
			},
		})
	}, 880, 720)
	runsTester.Frame()
	if _, ok := runsTester.Find("1 / 1"); !ok {
		t.Fatalf("按会话 s1 过滤后计数应为 1 / 1，texts=%v", runsTester.Texts())
	}
	if _, ok := runsTester.Find("cmd-s2"); ok {
		t.Fatal("其他会话 s2 的钩子运行记录绝不应串显")
	}
	assertCleanExtSignals(t, runsTester)
}
