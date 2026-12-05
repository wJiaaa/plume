package overlays

import (
	"context"
	"math"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
	"plume/internal/core/session"
	"plume/internal/core/skinstudio"
	"plume/internal/core/workspace/project"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

type stubCmdKRailPlugin struct{}

func (p *stubCmdKRailPlugin) Manifest() stateplugins.BuiltinManifest {
	return stateplugins.BuiltinManifest{
		ID:             "plume.test-cmdk-rail",
		Version:        "1.0.0",
		DefaultEnabled: true,
		CanDisable:     true,
	}
}
func (p *stubCmdKRailPlugin) Activate(stateplugins.HostContext) error { return nil }
func (p *stubCmdKRailPlugin) Deactivate(context.Context) error        { return nil }
func (p *stubCmdKRailPlugin) RailPages(locales.Messages) []stateplugins.RailPageSpec {
	return []stateplugins.RailPageSpec{
		{ID: "scheduled", Title: "定时任务", Tooltip: "自动周期任务", Icon: icons.Clock, Order: 10},
	}
}
func (p *stubCmdKRailPlugin) BuildRailPage(*ui.Context, theme.Palette, locales.Messages, string, float32, float32) {
}

func TestCmdKPlacesGroupAndStudioSkinHidesThemeEntries(t *testing.T) {
	reg := stateplugins.NewRegistry()
	if err := reg.Register(&stubCmdKRailPlugin{}); err != nil {
		t.Fatal(err)
	}
	reg.ConfigureEnabled(func(string, bool) bool { return true })

	skinActive := false
	a := &state.App{
		AgentRuntime: state.AgentRuntimeState{Plugins: reg},
	}
	a.Bus.ActiveStudioSkin = func() (skinstudio.StudioSkin, bool) {
		if !skinActive {
			return skinstudio.StudioSkin{}, false
		}
		return skinstudio.StudioSkin{ID: "s1", Name: "薄荷皮肤", Base: "light"}, true
	}
	a.Bus.ProjectNameForSession = func(session.Summary) string { return "" }

	m := locales.In("zh-Hans")
	entries := CmdKEntries(a, m, "")

	var extEntry, railEntry, setEntry *CmdKEntry
	themeCount := 0
	for i := range entries {
		e := &entries[i]
		if e.Group == "去处" {
			switch e.ID {
			case "place-extensions":
				extEntry = e
			case "place-rail-scheduled":
				railEntry = e
			case "place-settings":
				setEntry = e
			}
		}
		if e.Group == m.CmdKGroupTheme() {
			themeCount++
		}
		if e.ID == "act-git-panel" && !strings.HasSuffix(e.Subtitle, "R") {
			t.Fatalf("Git 面板 Cmd+K 快捷键应更新为 R，实际=%q", e.Subtitle)
		}
	}
	if extEntry == nil || railEntry == nil || setEntry == nil {
		t.Fatalf("Cmd+K「去处」分组应收录扩展、插件活动栏页面与设置：ext=%v rail=%v set=%v", extEntry != nil, railEntry != nil, setEntry != nil)
	}
	if themeCount != 3 {
		t.Fatalf("未启用工坊皮肤时应显示 3 条主题切换项，实际=%d", themeCount)
	}

	// 执行「去处」入口动作。
	extEntry.Run(nil)
	if !a.AgentRuntime.SidebarNav.IsExtensions() {
		t.Fatal("执行「扩展」入口应切换到扩展中心页")
	}
	railEntry.Run(nil)
	if a.ActivePluginRailPage != "scheduled" || a.AgentRuntime.SidebarNav.IsExtensions() {
		t.Fatalf("执行插件页入口应打开 scheduled 并离开扩展页：page=%q ext=%v", a.ActivePluginRailPage, a.AgentRuntime.SidebarNav.IsExtensions())
	}
	setEntry.Run(nil)
	if !a.SettingsOpen {
		t.Fatal("执行「设置」入口应打开设置页")
	}

	// 启用工坊皮肤后，隐藏浅色/深色/跟随系统 3 条主题切换项。
	skinActive = true
	entriesWithSkin := CmdKEntries(a, m, "")
	for _, e := range entriesWithSkin {
		if e.Group == m.CmdKGroupTheme() {
			t.Fatalf("工坊皮肤接管配色时应隐藏主题切换项，却发现 %+v", e)
		}
	}
}

func TestToastIconButtonsAndErrorTroubleshootDraft(t *testing.T) {
	var openedSID string
	a := &state.App{
		CurrentID: "s-cur",
		Projects:  []project.Project{{ID: "proj-1", Name: "当前项目", Path: "/tmp/proj1"}},
		Sessions:  []session.Summary{{ID: "s-cur", Title: "会话", ProjectID: "proj-1", CWD: "/tmp/proj1"}},
		Drafts:    map[string]state.SessionDraft{},
	}
	a.Bus.OpenSession = func(sid string) {
		openedSID = sid
		a.CurrentID = sid
	}

	p := kit.PlumePalette(false, state.AccentPresets[0].Color, 0.5)
	p.Reduced = true

	var injected bool
	tester := ui.NewTester(func(c *ui.Context) {
		if !injected {
			injected = true
			PushTroubleshootErrorToast(a, c, "err-1", "上游鉴权失败", "Bearer secret_token_1234567890 sk-abcdefghijklmno https://alice:pass123@example.com/api")
			for _, pt := range a.PendingToasts {
				c.AddToast(pt)
			}
			a.PendingToasts = nil
			c.AddToast(ui.Toast{
				ID:     "ok-1",
				Title:  "已导出文件",
				Type:   "success",
				Action: "在文件夹中显示",
			})
		}
		BuildToastViewportAt(a, c, p, 20)
	}, 640, 320)
	tester.SetLocale("zh-Hans")
	tester.Frame()
	tester.Frame()

	// 1. 动作区按钮均为 22×22 图标按钮且绝不挂 Tooltip。
	folderRect, ok := tester.Find("在文件夹中显示")
	if !ok {
		t.Fatalf("显式 Action Toast 应渲染纯图标按钮（Label=在文件夹中显示），all=%+v", tester.AccessAll())
	}
	if math.Abs(float64(folderRect.W-22)) > 0.5 || math.Abs(float64(folderRect.H-22)) > 0.5 {
		t.Fatalf("Toast 动作按钮应为 22×22 图标按钮，实际=%.2fx%.2f", folderRect.W, folderRect.H)
	}

	// 2. 无显式 Action 的错误 Toast 自动挂出 22×22「排查此错误」图标钮。
	troubleRect, ok := tester.Find("排查此错误")
	if !ok {
		t.Fatalf("错误型 Toast 应自动挂出「排查此错误」图标按钮，all=%+v", tester.AccessAll())
	}
	if math.Abs(float64(troubleRect.W-22)) > 0.5 || math.Abs(float64(troubleRect.H-22)) > 0.5 {
		t.Fatalf("错误排查按钮应为 22×22 图标按钮，实际=%.2fx%.2f", troubleRect.W, troubleRect.H)
	}

	// 3. 点击排查按钮：切到当前项目空白页并将脱敏错误摘要写入草稿。
	if err := tester.Click("排查此错误"); err != nil {
		t.Fatalf("点击「排查此错误」失败: %v", err)
	}
	tester.Frame()

	if openedSID != "" || a.CurrentID != "" {
		t.Fatalf("点击排查后应打开空白新对话页，actual opened=%q cur=%q", openedSID, a.CurrentID)
	}
	if a.Prefs.SelectedProjectID != "proj-1" {
		t.Fatalf("点击排查应保留当前项目 proj-1，actual=%q", a.Prefs.SelectedProjectID)
	}
	if !strings.Contains(a.Input, "上游鉴权失败") {
		t.Fatalf("排查草稿应包含错误摘要，got=%q", a.Input)
	}
	if strings.Contains(a.Input, "secret_token_1234567890") || strings.Contains(a.Input, "sk-abcdefghijklmno") || strings.Contains(a.Input, "alice:pass123") {
		t.Fatalf("排查草稿必须脱敏凭据信息，got=%q", a.Input)
	}
}
