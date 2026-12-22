// locale_roundtrip_test.go 验证扩展中心主页面、活动栏导航面包屑、钩子运行记录弹窗与连接器编辑弹窗在中英文热切换时零重建原位更新。
package extensions

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	stateext "plume/internal/app/state/extensions"
	"plume/internal/core/agent/runtime/mcp"
	"plume/internal/core/agent/runtime/mcp/store"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

// TestExtensionsHubLocaleRoundTrip 验证扩展中心与钩子运行记录弹窗在中英双语热切时零重建原位更新。
func TestExtensionsHubLocaleRoundTrip(t *testing.T) {
	pal := theme.Compute(false, theme.AccentBlue, 0.5)
	pal.Reduced = true
	zh := locales.In("zh-Hans")
	en := locales.In("en")

	hubSt := &stateext.HubState{}
	runsSt := &stateext.HookRunsModalState{Open: true}

	rootBuilds := 0
	tt := ui.NewTester(func() {
		rootBuilds++
		theme.With(pal, func() {
			ui.Column().Children(func() {
				BuildHubPage(hubSt, HubHost{})
				BuildHookRunsModal(runsSt, HookRunsHost{})
			})
		})
	}, 960, 840)
	defer tt.Close()
	defer tt.SetLocale("")

	tt.SetLocale("zh-Hans")
	tt.Frame()
	for _, want := range []string{zh.ExtTabSkills(), zh.ExtTabConnectors(), zh.ExtTabPlugins(), zh.ExtHookRunsTitle(), zh.ExtHookRunsEmpty()} {
		if !tt.HasText(want) {
			t.Fatalf("初始中文页缺少词条 %q，texts=%v", want, tt.Texts())
		}
	}

	tt.SetLocale("en")
	tt.Frame()
	if rootBuilds != 1 {
		t.Fatalf("切换英文触发根视图重建：rootBuilds=%d", rootBuilds)
	}
	for _, want := range []string{en.ExtTabSkills(), en.ExtTabConnectors(), en.ExtTabPlugins(), en.ExtHookRunsTitle(), en.ExtHookRunsEmpty()} {
		if !tt.HasText(want) {
			t.Fatalf("切换英文后未原位更新 %q，texts=%v", want, tt.Texts())
		}
	}
	for _, stale := range []string{zh.ExtTabSkills(), zh.ExtTabConnectors(), zh.ExtHookRunsTitle()} {
		if tt.HasText(stale) {
			t.Fatalf("切换英文后残留中文词条 %q，texts=%v", stale, tt.Texts())
		}
	}

	tt.SetLocale("zh-Hans")
	tt.Frame()
	if rootBuilds != 1 {
		t.Fatalf("切回中文触发根视图重建：rootBuilds=%d", rootBuilds)
	}
	for _, want := range []string{zh.ExtTabSkills(), zh.ExtTabConnectors(), zh.ExtHookRunsTitle()} {
		if !tt.HasText(want) {
			t.Fatalf("切回中文后未恢复 %q，texts=%v", want, tt.Texts())
		}
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("untracked signal reads: %v", u)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("static effects: %v", se)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Fatalf("owned writes: %v", ow)
	}
}

// TestServerEditorDialogLocaleRoundTrip 验证「编辑连接器」弹窗内标题、标签、按钮与开关在中文→英文→中文双向切换时原位更新，
// 根视图零重建，且输入框内已键入的文本与焦点保持不变。
func TestServerEditorDialogLocaleRoundTrip(t *testing.T) {
	pal := theme.Compute(false, theme.AccentBlue, 0.5)
	pal.Reduced = true

	st := &stateext.HubState{}
	st.ServerEditor.OpenEdit(mcp.ServerConfig{
		ID:        "srv-gh",
		Name:      "GitHub",
		Scope:     store.ScopeUser,
		Transport: mcp.TransportStdio,
		Command:   "npx",
	}, nil)

	rootBuilds := 0
	tt := ui.NewTester(func() {
		rootBuilds++
		theme.With(pal, func() {
			BuildHubOverlays(st, HubHost{})
		})
	}, 720, 640)
	defer tt.Close()
	defer tt.SetLocale("")

	tt.SetLocale("zh-Hans")
	tt.Frame()

	for _, want := range []string{"编辑连接器", "服务器名称", "传输协议", "启动命令", "添加变量", "保存", "取消"} {
		if !tt.HasText(want) {
			t.Fatalf("初始中文编辑弹窗缺少词条 %q，texts=%v", want, tt.Texts())
		}
	}

	// 聚焦服务器名称输入框并追加输入，切语言期间必须保持焦点与内容。
	if !st.ServerEditor.NameHandle.Valid() {
		t.Fatal("服务器名称输入框未挂载")
	}
	st.ServerEditor.NameHandle.Focus()
	tt.Frame()
	tt.Type("-pro")
	tt.Frame()
	if !st.ServerEditor.NameHandle.Focused() {
		t.Fatal("服务器名称输入框应处于聚焦态")
	}
	wantDraft := st.ServerEditor.Name

	// 中文 → 英文
	tt.SetLocale("en")
	tt.Frame()
	if rootBuilds != 1 {
		t.Fatalf("切换英文触发根视图重建：rootBuilds=%d", rootBuilds)
	}
	for _, want := range []string{"Edit Connector", "Server name", "Transport", "Command", "Add variable", "Save", "Cancel"} {
		if !tt.HasText(want) {
			t.Fatalf("切换英文后编辑弹窗未原位更新 %q，texts=%v", want, tt.Texts())
		}
	}
	if tt.HasText("编辑连接器") {
		t.Fatalf("切换英文后不应残留硬编码中文「编辑连接器」，texts=%v", tt.Texts())
	}
	if st.ServerEditor.Name != wantDraft || !st.ServerEditor.NameHandle.Focused() {
		t.Fatalf("切换英文后输入或焦点丢失：name=%q want=%q focused=%v",
			st.ServerEditor.Name, wantDraft, st.ServerEditor.NameHandle.Focused())
	}

	// 英文 → 中文
	tt.SetLocale("zh-Hans")
	tt.Frame()
	if rootBuilds != 1 {
		t.Fatalf("切回中文触发根视图重建：rootBuilds=%d", rootBuilds)
	}
	for _, want := range []string{"编辑连接器", "服务器名称", "启动命令", "保存"} {
		if !tt.HasText(want) {
			t.Fatalf("切回中文后编辑弹窗未恢复 %q，texts=%v", want, tt.Texts())
		}
	}
	if st.ServerEditor.Name != wantDraft || !st.ServerEditor.NameHandle.Focused() {
		t.Fatalf("切回中文后输入或焦点丢失：name=%q want=%q focused=%v",
			st.ServerEditor.Name, wantDraft, st.ServerEditor.NameHandle.Focused())
	}

	if got := tt.Untracked(); len(got) > 0 {
		t.Fatalf("存在 Untracked 读取：%v", got)
	}
	if got := tt.StaticEffects(); len(got) > 0 {
		t.Fatalf("存在 StaticEffects：%v", got)
	}
	if got := tt.OwnedWrites(); len(got) > 0 {
		t.Fatalf("存在 OwnedWrites：%v", got)
	}
}

func TestRailNavAndBreadcrumbsReactiveLocaleZeroRebuild(t *testing.T) {
	p := testPalette()
	var nav stateext.SidebarNavState
	hub := &stateext.HubState{ActiveTab: stateext.TabPlugins}
	hub.EnsureInit()

	builds := 0
	tester := ui.NewTester(func() {
		builds++
		ui.Current().Root().Style(s.Background(p.Shell))
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Gap(8)).Children(func() {
			BuildRailNavItems(&nav, RailNavHost{})
			BuildHubTopBar(hub, HubHost{})
		})
	}, 640, 240)
	t.Cleanup(func() { tester.SetLocale("") })

	tester.SetLocale("zh-Hans")
	tester.Frame()
	if _, ok := tester.Find("对话"); !ok {
		t.Fatalf("中文态缺少活动栏「对话」按钮，texts=%v", tester.Texts())
	}
	if _, ok := tester.Find("插件市场"); !ok {
		t.Fatalf("中文态缺少「插件市场」文案，texts=%v", tester.Texts())
	}

	tester.SetLocale("en")
	tester.Frame()
	if _, ok := tester.Find("Chats"); !ok {
		t.Fatalf("英文态缺少活动栏 Chats 按钮，texts=%v", tester.Texts())
	}
	if _, ok := tester.Find("Marketplace"); !ok {
		t.Fatalf("英文态缺少 Marketplace 文案，texts=%v", tester.Texts())
	}
	if tester.HasText("插件市场") {
		t.Fatalf("英文态面包屑不应残留「插件市场」，texts=%v", tester.Texts())
	}

	tester.SetLocale("zh-Hans")
	tester.Frame()
	if _, ok := tester.Find("插件市场"); !ok {
		t.Fatalf("切回中文后应恢复「插件市场」，texts=%v", tester.Texts())
	}
	if builds != 1 {
		t.Fatalf("切语言应零重建原地更新，期望 builds=1，实际=%d", builds)
	}
	assertCleanExtSignals(t, tester)
}
