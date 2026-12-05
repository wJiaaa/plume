package shell

import (
	"context"
	"sync"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/uischema"

	chattools "plume/internal/app/chat/tools"
	setstorage "plume/internal/app/settings/storage"
	shellbuiltin "plume/internal/app/shell/builtin"
	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/core/agent"
	"plume/internal/infra/locales"
	"plume/internal/ui/engines/pluginsurface"
	"plume/internal/ui/tokens/theme"
)

func TestAppPluginSurfaceProjectionAndAboutBrandLogo(t *testing.T) {
	h := newHarness(t)
	h.app.setGateway(testGateway)
	h.settle()

	// 1. 空快照时不渲染插件停靠区，不影响原有主界面。
	if h.tester.HasText("插件 ·") {
		t.Fatalf("empty plugin surfaces must not render dock: %q", h.tester.Texts())
	}

	// 2. 注入声明式插件快照后正常投影，并通过按钮点击回传携带代际与修订的 ActionEvent。
	var gotOwner, gotGen string
	var gotEvent uischema.ActionEvent
	h.app.PluginSurfaces.SetActionCallback(func(owner, generation string, ev uischema.ActionEvent) error {
		gotOwner = owner
		gotGen = generation
		gotEvent = ev
		return nil
	})
	h.app.PluginSurfaces.SetSurfaces([]pluginsurface.Surface{{
		Owner:      "fixture.merged",
		OwnerName:  "合并验证插件",
		Generation: "gen-merge-1",
		Revision:   3,
		Document: uischema.Document{
			SchemaVersion: 1,
			Kind:          uischema.KindCard,
			ID:            "card_merged",
			Title:         "插件卡片",
			Body: []uischema.Block{
				{Kind: uischema.BlockText, Text: "来自原生插件微内核的声明式快照"},
			},
			Actions: []uischema.Action{{ID: "confirm", Label: "触发插件动作", Style: uischema.StylePrimary}},
		},
	}})
	h.settle()

	for _, want := range []string{"插件 · 合并验证插件", "插件卡片", "来自原生插件微内核的声明式快照"} {
		if !h.tester.HasText(want) {
			t.Fatalf("expected plugin surface text %q in %q", want, h.tester.Texts())
		}
	}
	if err := h.tester.Click("触发插件动作"); err != nil {
		t.Fatalf("click plugin surface action failed: %v", err)
	}
	if gotOwner != "fixture.merged" || gotGen != "gen-merge-1" || gotEvent.DocumentID != "card_merged" || gotEvent.Revision != 3 || gotEvent.ActionID != "confirm" {
		t.Fatalf("unexpected action event: owner=%q gen=%q ev=%+v", gotOwner, gotGen, gotEvent)
	}

	// 3. 清空快照后停靠区立即消失。
	h.app.PluginSurfaces.SetSurfaces(nil)
	h.settle()
	if h.tester.HasText("插件 · 合并验证插件") {
		t.Fatalf("plugin dock should disappear after clearing surfaces: %q", h.tester.Texts())
	}

	// 4. 打开设置「关于」页，确认 M3 品牌行与版本更新区块同时呈现。
	if setstorage.AboutBrandLogoBitmap() == nil {
		t.Fatal("expected embedded M3 brand logo bitmap to decode cleanly")
	}
	h.app.Settings.SettingsOpen = true
	h.app.Settings.SettingsSection = state.SecAbout
	h.settle()
	for _, want := range []string{"原生 AI 工作台 · MyGo", "版本与更新"} {
		if !h.tester.HasText(want) {
			t.Fatalf("expected about page text %q in %q", want, h.tester.Texts())
		}
	}
}

func TestStewardBannerAndForbidAlwaysAllowInApprovalCard(t *testing.T) {
	h := newHarness(t)
	h.app.setGateway(testGateway)
	h.settle()

	stopped := false
	h.app.stopStewardFn = func() {
		stopped = true
		h.app.AgentRuntime.Steward = state.StewardBannerState{}
	}
	h.app.AgentRuntime.Steward = state.StewardBannerState{
		Active:      true,
		PluginID:    "com.plume.steward",
		DisplayName: "Steward Probe",
		RelayNotice: "由「Steward Probe」代管转话（来源未经本机用户核实；已禁止「以后不再问」）",
	}
	h.app.Overlays.Approvals = []*state.PendingApproval{{
		Req: agent.ApprovalRequest{
			ID:          "req-steward-1",
			SessionID:   h.app.CurrentID,
			ToolName:    "bash",
			Title:       "运行命令",
			Detail:      "echo hi",
			AllowAlways: true,
			Subject:     "bash:echo",
		},
	}}
	h.settle()

	if !h.tester.HasText("Steward Probe") || !h.tester.HasText("停止代管") {
		t.Fatalf("Steward 代管横幅未渲染：%q", h.tester.Texts())
	}
	if _, foundAlways := h.tester.Find("总是允许"); foundAlways {
		t.Fatalf("Steward 代管期间审批卡严禁出现「总是允许」按钮：%q", h.tester.Texts())
	}
	if _, foundAlwaysAlt := h.tester.Find("以后不再问"); foundAlwaysAlt {
		t.Fatalf("Steward 代管期间审批卡严禁出现「以后不再问」按钮：%q", h.tester.Texts())
	}
	if err := h.tester.Click("停止代管"); err != nil {
		t.Fatalf("点击停止代管失败：%v", err)
	}
	h.settle()
	if !stopped || h.app.AgentRuntime.Steward.Active {
		t.Fatal("点击停止代管后应立即收回代管权并关闭横幅")
	}
	// 停止代管后，带 AllowAlways=true 的审批卡应恢复展示永久授权选项。
	if _, okAllow := h.tester.Find("总是允许"); !okAllow {
		if _, okAlt := h.tester.Find("以后不再问"); !okAlt {
			t.Fatalf("停止代管后应恢复审批卡的「总是允许/以后不再问」选项：%q", h.tester.Texts())
		}
	}

	// 后端硬门禁回归（P0-2）：即使绕过 UI 按钮直接向 resolveApproval 投递 DecisionAlwaysAllow，
	// 只要宿主处于 Steward 代管态，必须强制降级为 DecisionAllowOnce。
	respCh := make(chan agent.ApprovalDecision, 1)
	h.app.RT.IsStewardActiveFn = func() bool { return true }
	h.app.Overlays.Approvals = []*state.PendingApproval{{
		Req: agent.ApprovalRequest{
			ID:          "req-steward-backend",
			SessionID:   h.app.CurrentID,
			ToolName:    "bash",
			AllowAlways: true,
			Subject:     "bash:echo",
		},
		RespCh: respCh,
	}}
	chattools.ResolveApproval(&h.app.App, "req-steward-backend", agent.DecisionAlwaysAllow)
	if got := <-respCh; got != agent.DecisionAllowOnce {
		t.Fatalf("Steward 激活期后端必须将 DecisionAlwaysAllow 降级为 DecisionAllowOnce，got=%v", got)
	}

	// Steward 激活期禁止经权限选择器将权限从 ask 提升为 auto/full，仅允许降权。
	h.app.Prefs.PermissionMode = string(agent.PermissionAsk)
	h.app.Overlays.FullAccessConfirm = false
	h.app.settings.dialog.RequestPermissionModeChange(agent.PermissionAuto)
	if got := h.app.Prefs.ResolvedPermissionMode(); got != agent.PermissionAsk {
		t.Fatalf("Steward 激活期必须阻止提升至 PermissionAuto，got=%v", got)
	}
	h.app.settings.dialog.RequestPermissionModeChange(agent.PermissionFull)
	if h.app.Overlays.FullAccessConfirm || h.app.Prefs.ResolvedPermissionMode() != agent.PermissionAsk {
		t.Fatalf("Steward 激活期必须阻止请求 PermissionFull：confirm=%v mode=%v", h.app.Overlays.FullAccessConfirm, h.app.Prefs.ResolvedPermissionMode())
	}
	// 降权（full -> auto -> ask）仍应允许。
	h.app.Prefs.PermissionMode = string(agent.PermissionFull)
	h.app.settings.dialog.RequestPermissionModeChange(agent.PermissionAsk)
	if got := h.app.Prefs.ResolvedPermissionMode(); got != agent.PermissionAsk {
		t.Fatalf("Steward 激活期应允许向下收紧权限为 PermissionAsk，got=%v", got)
	}
}

type shellStubPlugin struct {
	manifest stateplugins.BuiltinManifest
	mu       sync.Mutex
	events   []stateplugins.SessionEvent
}

func (p *shellStubPlugin) Manifest() stateplugins.BuiltinManifest  { return p.manifest }
func (p *shellStubPlugin) Activate(stateplugins.HostContext) error { return nil }
func (p *shellStubPlugin) Deactivate(context.Context) error        { return nil }
func (p *shellStubPlugin) BuildSettingsBody(c *ui.Context, pal theme.Palette, _ locales.Messages) {
	ui.Text(c.Key("shell-stub-plugin-cfg"), "壳层插件专属配置内容").FontSize(theme.FontCaption).TextColor(pal.Ink)
}
func (p *shellStubPlugin) OnSessionEvent(ev stateplugins.SessionEvent) {
	p.mu.Lock()
	p.events = append(p.events, ev)
	p.mu.Unlock()
}

func TestSettingsPluginsPageAndShellEventWiring(t *testing.T) {
	h := newHarness(t)
	stub := &shellStubPlugin{
		manifest: stateplugins.BuiltinManifest{
			ID:             "plume.shell-demo",
			Version:        "1.0.0",
			Name:           func(locales.Messages) string { return "壳层演示插件" },
			Desc:           func(locales.Messages) string { return "验证设置页与壳层事件广播集成" },
			Category:       stateplugins.CategoryWorkflow,
			DefaultEnabled: true,
			CanDisable:     true,
		},
	}
	if err := shellbuiltin.InitWithPlugins(&h.app.App, nil, &h.app.builtinHost, stub); err != nil {
		t.Fatalf("InitWithPlugins failed: %v", err)
	}

	// 1. 打开设置并切到「插件」页，验证导航项、内置插件与展开设置面板、热切换开关。
	h.app.Settings.SettingsOpen = true
	h.app.Settings.SettingsSection = state.SecPlugins
	h.settle()
	m := locales.In("zh-Hans")
	for _, want := range []string{m.SettingsNavPlugins(), "壳层演示插件", m.SettingsPluginsSectionBuiltin(), m.SettingsPluginsSectionExternal(), m.SettingsPluginsEmptyExternal()} {
		if !h.tester.HasText(want) {
			t.Fatalf("主设置插件页缺少 %q，实际文本：%q", want, h.tester.Texts())
		}
	}
	if err := h.tester.Click(m.SettingsPluginsConfigure()); err != nil {
		t.Fatalf("点击插件配置按钮失败: %v", err)
	}
	h.settle()
	if !h.tester.HasText("壳层插件专属配置内容") {
		t.Fatalf("展开插件配置后应呈现专属表单，实际文本：%q", h.tester.Texts())
	}
	if err := h.tester.Click(m.SettingsPluginsToggleLabel("壳层演示插件")); err != nil {
		t.Fatalf("点击插件开关失败: %v", err)
	}
	h.settle()
	if h.app.RT.Plugins.IsEnabled("plume.shell-demo") || h.app.Prefs.PluginEnabled("plume.shell-demo", true) {
		t.Fatal("设置页停用插件应同步更新注册表与偏好")
	}
	if err := h.tester.Click(m.SettingsPluginsToggleLabel("壳层演示插件")); err != nil {
		t.Fatalf("重新启用插件失败: %v", err)
	}
	h.settle()
	if !h.app.RT.Plugins.IsEnabled("plume.shell-demo") {
		t.Fatal("重新启用插件后应恢复启用态")
	}
	h.app.Settings.SettingsOpen = false
	h.settle()

	// 2. 验证主壳会话打开/关闭/归档事件通过 a.RT.Plugins 广播到订阅者。
	s1, err := h.store.Create(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	h.app.Sessions = append(h.app.Sessions, s1)
	h.app.sessions.OpenSession(s1.ID)
	h.app.sessions.OpenSession("")
	h.app.builtinHost.SetSessionArchived(s1.ID, true)
	h.settle()

	stub.mu.Lock()
	defer stub.mu.Unlock()
	var kinds []stateplugins.SessionEventKind
	for _, ev := range stub.events {
		if ev.SessionID == s1.ID {
			kinds = append(kinds, ev.Kind)
		}
	}
	wantKinds := []stateplugins.SessionEventKind{
		stateplugins.EventSessionOpened,
		stateplugins.EventSessionClosed,
		stateplugins.EventSessionArchived,
	}
	if len(kinds) < len(wantKinds) {
		t.Fatalf("壳层会话生命周期事件数量不足：got=%v want包含%v", kinds, wantKinds)
	}
	for i, wk := range wantKinds {
		if kinds[i] != wk {
			t.Fatalf("第 %d 个事件不匹配：got=%v want=%v", i, kinds, wantKinds)
		}
	}
}
