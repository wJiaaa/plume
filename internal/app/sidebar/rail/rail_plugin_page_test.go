package rail

import (
	"testing"

	"github.com/egoist/mygo/ui"

	sidebarsess "plume/internal/app/sidebar/sessions"
	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
)

func TestTopToolbarOrderAndSearchClick(t *testing.T) {
	cmdKHits := 0
	toggledSidebar := 0
	a := &state.App{SidebarOpen: true}
	h := &Host{
		ToggleCmdK:         func(*ui.Context) { cmdKHits++ },
		ToggleSidebarClean: func() { toggledSidebar++ },
	}
	p := kit.PlumePalette(false, state.AccentPresets[0].Color, 0.5)
	p.Reduced = true

	tester := ui.NewTester(func(c *ui.Context) {
		c.Root().Background(p.WindowBg)
		BuildTopToolbarForPage(a, h, c, p, 82, 40, true, nil)
	}, 420, 80)
	tester.SetLocale("zh-Hans")
	tester.Frame()

	m := locales.In("zh-Hans")
	toggle, ok1 := tester.Find(m.ToolbarCollapseSidebar(kit.ShortcutLabel("B")))
	back, ok2 := tester.Find(m.ToolbarBack())
	forward, ok3 := tester.Find(m.ToolbarForward())
	search, ok4 := tester.Find(m.RailSearch())
	if !ok1 || !ok2 || !ok3 || !ok4 {
		t.Fatalf("顶栏应按顺序包含侧栏/后退/前进/搜索按钮：ok=%v/%v/%v/%v texts=%q", ok1, ok2, ok3, ok4, tester.Texts())
	}
	if !(toggle.X < back.X && back.X < forward.X && forward.X < search.X) {
		t.Fatalf("顶栏按钮顺序应为 [侧栏] [后退] [前进] [搜索]：toggle=%v back=%v forward=%v search=%v", toggle, back, forward, search)
	}
	if err := tester.Click(m.RailSearch()); err != nil {
		t.Fatalf("点击顶栏搜索按钮失败：%v", err)
	}
	if cmdKHits != 1 {
		t.Fatalf("点击搜索按钮应触发 ToggleCmdK，实际=%d", cmdKHits)
	}
	if err := tester.Click(m.ToolbarCollapseSidebar(kit.ShortcutLabel("B"))); err != nil {
		t.Fatalf("点击侧栏开关失败：%v", err)
	}
	if toggledSidebar != 1 {
		t.Fatalf("点击侧栏开关应触发 ToggleSidebarClean，实际=%d", toggledSidebar)
	}
}

func TestSidebarBottomLeftSettingsOpensModal(t *testing.T) {
	a := &state.App{SidebarOpen: true}
	h := &Host{
		Sessions:           &sidebarsess.Host{HasAnyOverlayOpen: func() bool { return false }},
		HasUpdateIndicator: func() bool { return true },
	}
	p := kit.PlumePalette(false, state.AccentPresets[0].Color, 0.5)
	p.Reduced = true

	tester := ui.NewTester(func(c *ui.Context) {
		c.Root().Background(p.WindowBg)
		BuildSidebar(a, h, c, p, 248, 1, 40)
	}, 320, 560)
	tester.SetLocale("zh-Hans")
	tester.Frame()

	m := locales.In("zh-Hans")
	newChat, ok1 := tester.Find(m.MenuNewChat())
	settingsBtn, ok2 := tester.Find(m.SettingsTitle())
	if !ok1 || !ok2 {
		t.Fatalf("侧栏应包含顶部「新对话」与左下角「设置」按钮：ok=%v/%v texts=%q", ok1, ok2, tester.Texts())
	}
	if settingsBtn.Y <= newChat.Y+360 || settingsBtn.Y+settingsBtn.H < 520 {
		t.Fatalf("设置按钮应固定贴底于侧栏左下角：newChat=%v settings=%v", newChat, settingsBtn)
	}
	if err := tester.Click(m.SettingsTitle()); err != nil {
		t.Fatalf("点击左下角设置按钮失败：%v", err)
	}
	if !a.Settings.SettingsOpen {
		t.Fatal("点击侧栏左下角设置按钮应打开设置弹窗")
	}
}
