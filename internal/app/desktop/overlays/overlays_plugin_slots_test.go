package overlays

import (
	"context"
	"testing"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
	"plume/internal/core/commands"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

type stubOverlayPlugin struct {
	stageOn  bool
	stageVis []string
	lastSID  string
	ran      int
}

func (p *stubOverlayPlugin) Manifest() stateplugins.BuiltinManifest {
	return stateplugins.BuiltinManifest{
		ID:             "plume.test-overlays",
		Version:        "1.0.0",
		DefaultEnabled: true,
		CanDisable:     true,
	}
}
func (p *stubOverlayPlugin) Activate(stateplugins.HostContext) error { return nil }
func (p *stubOverlayPlugin) Deactivate(context.Context) error        { return nil }
func (p *stubOverlayPlugin) IsStageActive() bool                     { return p.stageOn }
func (p *stubOverlayPlugin) ActiveSessionID() string {
	if len(p.stageVis) > 0 {
		return p.stageVis[0]
	}
	return ""
}
func (p *stubOverlayPlugin) VisibleSessionIDs() []string { return append([]string(nil), p.stageVis...) }
func (p *stubOverlayPlugin) BuildStageBody(*ui.Context, theme.Palette, float32, float32, func(stateplugins.PaneRenderReq)) bool {
	return false
}
func (p *stubOverlayPlugin) CmdKEntries(sessionID string, _ locales.Messages) []stateplugins.PluginCmdKEntry {
	p.lastSID = sessionID
	return []stateplugins.PluginCmdKEntry{
		{
			ID:       "toggle-split",
			Group:    "分屏工作区",
			Title:    "开关双会话分屏",
			Subtitle: "⌘\\",
			Keywords: []string{"splitview", "dual-pane"},
			Icon:     icons.Box,
			Run:      func(*ui.Context) { p.ran++ },
		},
	}
}
func (p *stubOverlayPlugin) SlashCommands(locales.Messages) []commands.Entry { return nil }
func (p *stubOverlayPlugin) HandleGlobalShortcut(*ui.Context, string) bool   { return false }

func TestCmdKMergesPluginEntriesAndExecutesOnClickAndEnter(t *testing.T) {
	reg := stateplugins.NewRegistry()
	stub := &stubOverlayPlugin{}
	if err := reg.Register(stub); err != nil {
		t.Fatal(err)
	}
	reg.ConfigureEnabled(func(string, bool) bool { return true })

	a := &state.App{
		CurrentID: "sess-active",
		AgentRuntime: state.AgentRuntimeState{
			Plugins: reg,
		},
	}
	a.Bus.ProjectNameForSession = func(session.Summary) string { return "" }

	p := kit.PlumePalette(false, state.AccentPresets[0].Color, 0.5)
	tester := ui.NewTester(func(c *ui.Context) {
		ui.Box(c).Fill().Children(func() {
			(&view{App: a}).buildCmdKOverlay(c, p)
		})
	}, 900, 640)
	tester.SetLocale("zh-Hans")

	// 1. 打开 Cmd+K 并按插件自定义关键字过滤，点击执行。
	a.CmdKOpen = true
	a.CmdKQuery = "dual-pane"
	tester.Frame()
	tester.Frame()
	if stub.lastSID != "sess-active" {
		t.Fatalf("CmdKEntries 应收到当前激活会话 ID，实际 %q", stub.lastSID)
	}
	if !tester.HasText("开关双会话分屏") {
		t.Fatalf("Cmd+K 按插件关键字检索应命中条目，实际文本：%q", tester.Texts())
	}
	if err := tester.Click("开关双会话分屏"); err != nil {
		t.Fatalf("点击插件 Cmd+K 条目失败: %v", err)
	}
	tester.Frame()
	if stub.ran != 1 || a.CmdKOpen {
		t.Fatalf("点击插件 Cmd+K 条目应执行并关闭面板：ran=%d open=%v", stub.ran, a.CmdKOpen)
	}

	// 2. 再次打开 Cmd+K，通过回车执行聚焦条目。
	a.CmdKOpen = true
	a.CmdKQuery = "splitview"
	a.CmdKActive = 0
	tester.Frame()
	tester.Frame()
	tester.Frame()
	tester.Key(0, ui.KeyEnter)
	tester.Frame()
	if stub.ran != 2 || a.CmdKOpen {
		t.Fatalf("回车应执行插件 Cmd+K 条目并关闭面板：ran=%d open=%v", stub.ran, a.CmdKOpen)
	}
}

func TestNotificationSuppressesSplitVisibleSessions(t *testing.T) {
	reg := stateplugins.NewRegistry()
	stub := &stubOverlayPlugin{
		stageOn:  true,
		stageVis: []string{"s-left", "s-right"},
	}
	if err := reg.Register(stub); err != nil {
		t.Fatal(err)
	}
	reg.ConfigureEnabled(func(string, bool) bool { return true })

	a := &state.App{
		CurrentID: "s-left",
		LastWinW:  1280,
		Sessions: []session.Summary{
			{ID: "s-left", Title: "左屏会话", MessageCount: 1},
			{ID: "s-right", Title: "右屏会话", MessageCount: 1},
			{ID: "s-bg", Title: "后台会话", MessageCount: 1},
		},
		SessionList: state.SessionListState{
			Activity: map[string]state.SessionActivity{
				"s-left":  state.ActivityDone,
				"s-right": state.ActivityFailed,
				"s-bg":    state.ActivityDone,
			},
		},
		AgentRuntime: state.AgentRuntimeState{
			Plugins: reg,
		},
	}
	a.Bus.HasPendingApprovalForSession = func(string) bool { return false }
	a.Bus.IsSessionVisible = func(sid string) bool { return sid == a.CurrentID }

	m := locales.In("zh-Hans")
	p := kit.PlumePalette(false, state.AccentPresets[0].Color, 0.5)

	// 双分屏中左右两屏均可见，未读结果仅统计后台会话 s-bg。
	if got := UnreadNotificationCount(a); got != 1 {
		t.Fatalf("双分屏可见会话不应计入未读结果数，want=1 got=%d", got)
	}
	entries := NotificationEntries(a, m, p)
	if len(entries) != 1 || entries[0].SessionID != "s-bg" {
		t.Fatalf("通知菜单应仅展示不可见的后台完成会话，实际 %+v", entries)
	}

	// 窄屏退化期间 VisibleSessionIDs 仅保留当前焦点屏，隐藏的 s-right 恢复显示未读失败提醒。
	stub.stageVis = []string{"s-left"}
	a.LastWinW = 700
	if got := UnreadNotificationCount(a); got != 2 {
		t.Fatalf("退化隐藏副屏后应恢复提示其未读失败，want=2 got=%d", got)
	}
}
