// resize_and_collapse_test.go 验证常驻左侧边栏连续横向改宽零重建、折叠分组箭头与长标题间距以及收展保活。
package rail

import (
	"encoding/json"
	"os"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	statenav "plume/internal/app/state/interaction/navigation"
	"plume/internal/app/state/kit"
	stateprefs "plume/internal/app/state/prefs"
	"plume/internal/core/session"
	"plume/internal/core/workspace/project"
	storageprefs "plume/internal/infra/storage/prefs"
	"plume/internal/ui/tokens/theme"
)

func TestSidebarLiveZeroRebuildDuringResizes(t *testing.T) {
	a := &state.App{
		CurrentID:   "sess-resize-side",
		SidebarOpen: true,
		Prefs:       stateprefs.NewStore(stateprefs.Preferences{SidebarWidth: 260}),
		Sessions:    []session.Summary{{ID: "sess-resize-side", Title: "侧栏拖拽零重建"}},
	}
	h := &Host{}
	p := theme.Compute(false, stateprefs.AccentPresets[0].Color, 0.5)
	p.Reduced = true

	sideWSig := ui.NewSignal(float32(260))
	tester := ui.NewTester(func() {
		ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			BuildSidebarLive(a, h, SidebarLiveLayout{
				SidebarW:     sideWSig.Get,
				OpenProgress: func() float32 { return 1 },
				TopSpacerH:   func() float32 { return 36 },
			})
			ui.Box().Style(s.Grow(1), s.MinWidth(0), s.Height(s.Fill))
		})
	}, 1200, 720)
	tester.SetLocale("zh-Hans")
	tester.Frame()
	tester.Frame()

	initialNav := h.ViewState().TopNavAnchorHandle()
	if !initialNav.Valid() {
		t.Fatalf("侧栏顶部胶囊导航锚点句柄应有效")
	}
	for i := 0; i < 60; i++ {
		sideWSig.Set(float32(228 + (i%16)*8))
		tester.Frame()
		if h.ViewState().TopNavAnchorHandle() != initialNav {
			t.Fatalf("第 %d 次横向调宽不应销毁重建侧栏顶导航栏", i)
		}
	}
}

func TestCollapsedProjectsShowsChevronAndLongTitleClearsAge(t *testing.T) {
	now := time.Now()
	longTitle := "虚构主题可研报告撰写写作请帮我写一份五万字的完整行业分析"
	renderSidebar := func(collapsed bool) *ui.Tester {
		prefs := stateprefs.DefaultPreferences()
		prefs.SidebarWidth = 240
		if collapsed {
			prefs.CollapsedSections = []string{statenav.SectionKeyProjects}
		}
		a := &state.App{
			CurrentID:   "s-long",
			SidebarOpen: true,
			Prefs:       stateprefs.NewStore(prefs),
			Sessions: []session.Summary{
				{ID: "s-proj", Title: "项目内会话", ProjectID: "p1", UpdatedAt: now.Add(-2 * time.Hour).UnixMilli()},
				{ID: "s-long", Title: longTitle, UpdatedAt: now.Add(-4 * time.Hour).UnixMilli()},
			},
		}
		a.ReplaceProjects([]project.Project{{ID: "p1", Name: "示例项目", Path: "/tmp/demo"}})
		p := theme.Compute(false, stateprefs.AccentPresets[0].Color, 0.5)
		p.Reduced = true
		tt := ui.NewTester(func() {
			ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.Sidebar)).Children(func() {
				BuildSidebarLive(a, &Host{}, SidebarLiveLayout{
					SidebarW:     func() float32 { return 240 },
					OpenProgress: func() float32 { return 1 },
					TopSpacerH:   func() float32 { return 36 },
				})
				ui.Box().Style(s.Grow(1), s.MinWidth(0), s.Height(s.Fill))
			})
		}, 320, 480)
		tt.SetLocale("zh-Hans")
		tt.Frame()
		tt.Frame()
		return tt
	}

	// 1. 折叠态「项目」分组头在未悬停时必须在「项目」标题右侧渲染可见小箭头；展开未悬停时隐藏保持极简
	countChevronInk := func(tt *ui.Tester, projRect ui.Rect) int {
		img := tt.Image()
		bg := img.At(int(projRect.X)+2, int(projRect.Y)+2)
		bgR, bgG, bgB, _ := bg.RGBA()
		n := 0
		// sectionHeader 按钮左内边距 8px + "项目" 约 26px + Gap 4px → 12px 箭头位于 projRect.X + [36..54]
		for y := int(projRect.Y) + 5; y < int(projRect.Y+projRect.H)-5; y++ {
			for x := int(projRect.X) + 36; x < int(projRect.X)+56; x++ {
				r, g, b, _ := img.At(x, y).RGBA()
				if absInt(int(r>>8)-int(bgR>>8))+absInt(int(g>>8)-int(bgG>>8))+absInt(int(b>>8)-int(bgB>>8)) > 30 {
					n++
				}
			}
		}
		return n
	}
	ttCollapsed := renderSidebar(true)
	projRect, ok := ttCollapsed.Find("项目")
	if !ok {
		t.Fatalf("未找到侧栏「项目」分组头，texts=%q", ttCollapsed.Texts())
	}
	if n := countChevronInk(ttCollapsed, projRect); n < 6 {
		t.Fatalf("折叠态「项目」分组头右侧应常显克制展开箭头，实测仅检测到 %d 个前景像素（projRect=%+v）", n, projRect)
	}
	ttExpanded := renderSidebar(false)
	if expRect, okExp := ttExpanded.Find("项目"); okExp {
		if n := countChevronInk(ttExpanded, expRect); n != 0 {
			t.Fatalf("展开态「项目」分组头未悬停时应隐藏箭头保持克制，实测检测到 %d 个像素", n)
		}
	}

	// 2. 长标题与右侧时间标签之间必须留有清晰净空（Gap 8 + MarginLeft 4 = 12px，时间标签左侧 11px 内零标题前景像素）
	ageRect, okAge := ttCollapsed.Find("4 小时")
	if !okAge {
		t.Fatalf("未找到长标题行的时间标签，texts=%q", ttCollapsed.Texts())
	}
	imgRow := ttCollapsed.Image()
	rowBg := imgRow.At(int(ageRect.X)-2, int(ageRect.Y)-3)
	rbR, rbG, rbB, _ := rowBg.RGBA()
	gapInk := 0
	for y := int(ageRect.Y); y < int(ageRect.Y+ageRect.H); y++ {
		for x := int(ageRect.X) - 11; x < int(ageRect.X)-1; x++ {
			r, g, b, _ := imgRow.At(x, y).RGBA()
			if absInt(int(r>>8)-int(rbR>>8))+absInt(int(g>>8)-int(rbG>>8))+absInt(int(b>>8)-int(rbB>>8)) > 36 {
				gapInk++
			}
		}
	}
	if gapInk != 0 {
		t.Fatalf("时间标签左侧 11px 呼吸净空内不应有标题残字（检测到 %d 个前景像素，age=%+v）", gapInk, ageRect)
	}
}

func TestSidebarLiveCollapseAndReopenKeepsTreeMounted(t *testing.T) {
	a := &state.App{
		CurrentID:   "sess-keep-mounted",
		SidebarOpen: true,
		Prefs:       stateprefs.NewStore(stateprefs.Preferences{SidebarWidth: 260}),
		Sessions:    []session.Summary{{ID: "sess-keep-mounted", Title: "侧栏收展保活"}},
	}
	p := theme.Compute(false, stateprefs.AccentPresets[0].Color, 0.5)
	p.Reduced = true

	h := &Host{}
	openProg := ui.NewSignal(float32(1))
	tester := ui.NewTester(func() {
		ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			BuildSidebarLive(a, h, SidebarLiveLayout{
				SidebarW:     func() float32 { return 260 },
				OpenProgress: openProg.Get,
				TopSpacerH:   func() float32 { return 36 },
			})
			ui.Box().Style(s.Grow(1), s.MinWidth(0), s.Height(s.Fill))
		})
	}, 1200, 720)
	tester.SetLocale("zh-Hans")
	tester.Frame()
	tester.Frame()

	initialNav := h.ViewState().TopNavAnchorHandle()
	if !initialNav.Valid() {
		t.Fatal("展开态顶部导航锚点句柄应有效")
	}
	if _, ok := tester.Find("侧栏收展保活"); !ok {
		t.Fatalf("展开态应可见会话标题，texts=%q", tester.Texts())
	}

	a.SetSidebarOpen(false)
	openProg.Set(0)
	tester.Frame()
	if _, ok := tester.Find("侧栏收展保活"); ok {
		t.Fatalf("完全收起态不应向无障碍树/Tester 暴露隐藏侧栏文案，texts=%q", tester.Texts())
	}

	a.SetSidebarOpen(true)
	openProg.Set(1)
	tester.Frame()
	if _, ok := tester.Find("侧栏收展保活"); !ok {
		t.Fatalf("重新展开后应恢复可见会话标题，texts=%q", tester.Texts())
	}
	if h.ViewState().TopNavAnchorHandle() != initialNav {
		t.Fatal("侧栏收起再展开不应销毁重建顶部导航栏子树")
	}
	if u := tester.Untracked(); len(u) > 0 {
		t.Fatalf("侧栏收展保活流程不应产生 Untracked 信号读：%v", u)
	}
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

func TestSidebarResizerDoubleClickResetsOnceAndPersistsDefault(t *testing.T) {
	dataDir := t.TempDir()
	prefsWriter := storageprefs.NewWriter(dataDir, nil)
	a := &state.App{
		SidebarOpen: true,
		Prefs:       stateprefs.NewStore(stateprefs.Preferences{SidebarWidth: 320}),
		RT: &state.Runtime{
			Data: &state.DataHub{PrefsWriter: prefsWriter},
		},
	}
	h := &Host{}
	widthSig := ui.NewSignal(float32(320))
	activeSig := ui.NewSignal(false)
	pal := theme.Compute(false, stateprefs.AccentPresets[0].Color, 0.5)
	pal.Reduced = true

	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(pal))
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			BuildSidebarResizer(a, h, 1200, 320, 420, 1, 0, widthSig, activeSig)
		})
	}, 1200, 720)
	defer tt.Close()
	tt.SetLocale("zh-Hans")
	tt.Frame()

	revBefore := a.MainWindow().Layout.SidebarWidthRev.Peek()
	resizerPt := ui.Point{X: 320, Y: 200}
	tt.PressButton(resizerPt, 0, 2)
	tt.Release(resizerPt)
	tt.Frame()

	revAfter := a.MainWindow().Layout.SidebarWidthRev.Peek()
	if revAfter-revBefore != 1 {
		t.Fatalf("双击复位侧栏宽度应仅递增一次 SidebarWidthRev：before=%d after=%d", revBefore, revAfter)
	}
	if got := a.Prefs.SidebarWidth(); got != kit.SidebarDefaultWidth {
		t.Fatalf("双击复位后偏好侧栏宽度应为默认 %.0f，got=%.0f", kit.SidebarDefaultWidth, got)
	}
	if got := widthSig.Peek(); got != kit.SidebarDefaultWidth {
		t.Fatalf("双击复位后响应式宽度信号应为默认 %.0f，got=%.0f", kit.SidebarDefaultWidth, got)
	}

	// 关闭写队列后核对 preferences.json 已持久化默认侧栏宽度。
	prefsWriter.Close()
	raw, err := os.ReadFile(storageprefs.Path(dataDir))
	if err != nil {
		t.Fatalf("读取持久化偏好文件失败：%v", err)
	}
	var saved stateprefs.Preferences
	if err := json.Unmarshal(raw, &saved); err != nil {
		t.Fatalf("解析持久化偏好 JSON 失败：%v", err)
	}
	if saved.SidebarWidth != kit.SidebarDefaultWidth {
		t.Fatalf("持久化偏好 SidebarWidth 应为 %.0f，got=%.0f", kit.SidebarDefaultWidth, saved.SidebarWidth)
	}

	// 双击复位后立即拖拽调宽仍应正常工作，确认 resetting 守卫已被清零。
	dragStart := ui.Point{X: kit.SidebarDefaultWidth, Y: 200}
	dragEnd := ui.Point{X: kit.SidebarDefaultWidth + 40, Y: 200}
	tt.Press(dragStart, 0)
	tt.MoveTo(dragEnd)
	tt.Release(dragEnd)
	tt.Frame()
	if got := a.Prefs.SidebarWidth(); got != kit.SidebarDefaultWidth+40 {
		t.Fatalf("复位后继续拖拽调宽应正常生效：want=%.0f got=%.0f", kit.SidebarDefaultWidth+40, got)
	}
	assertCleanRailSignals(t, tt)
}
