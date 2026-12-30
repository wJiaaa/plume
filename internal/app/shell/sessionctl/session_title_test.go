// session_title_test.go 验证顶栏会话标题与项目面包屑零重建响应主题/语言/重命名，以及跨会话切换方向推导与 0fps 停钟。
package sessionctl

import (
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/prefs"
	"plume/internal/core/session"
	"plume/internal/core/workspace/project"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

func TestSessionTitleReactiveThemeLocaleAndCleanSignals(t *testing.T) {
	a := &state.App{
		Prefs: prefs.NewStore(prefs.DefaultPreferences()),
		Sessions: []session.Summary{
			{ID: "s-1", Title: "初始标题", ProjectID: "p-1"},
		},
		Views: map[string]*state.SessionView{
			"s-1": {Id: "s-1"},
		},
	}
	a.ReplaceProjects([]project.Project{
		{ID: "p-1", Name: "PlumeRepo", Path: "/tmp/plume"},
	})
	a.CurrentID = "s-1"
	ctrl := New(a)

	darkSig := ui.NewSignal(false)
	builds := 0
	tester := ui.NewTester(func() {
		res := theme.NewResolver(func() theme.Target {
			return theme.Target{
				Dark:     darkSig.Get(),
				Accent:   s.Hex("#339cff"),
				Contrast: 0.6,
				Reduced:  true,
			}
		})
		theme.Bind(res)
		builds++
		ui.Row().Key("session-title-bar").Style(
			s.Width(s.Fill), s.Height(40), s.Align(s.Center), s.Gap(6), s.Padding(0, 12),
			s.Background(theme.ColorOf(res, func(cur theme.Palette) s.Color { return cur.Shell })),
		).Children(func() {
			ctrl.BuildChatTitleControlForPane("s-1", nil)
		})
	}, 480, 60)
	tester.SetLocale("zh-Hans")
	tester.Frame()

	if !tester.HasText("PlumeRepo") || !tester.HasText("初始标题") {
		t.Fatalf("expected project crumb and session title, got %q", tester.Texts())
	}
	if _, ok := tester.Find(locales.In("zh-Hans").SidebarSessionActions()); !ok {
		t.Fatal("expected Chinese session actions menu label")
	}
	lightPx := tester.Image().RGBAAt(2, 2)

	// 更新会话标题 + 切暗黑主题 + 切英文语言：零重建全部实时响应。
	a.PatchSessionSummary(a.Sessions[0].ID, func(s *session.Summary) {
		s.Title = "已重命名标题"
	})
	a.SidebarSignals().BumpSessions()
	darkSig.Set(true)
	tester.SetDark(true)
	tester.SetLocale("en")
	tester.Frame()

	if builds != 1 {
		t.Fatalf("expected zero remount on theme/locale/title update, got builds=%d", builds)
	}
	if tester.Image().RGBAAt(2, 2) == lightPx {
		t.Fatal("expected title bar background pixel to update on dark theme switch")
	}
	if !tester.HasText("已重命名标题") {
		t.Fatalf("expected reactive updated session title, got %q", tester.Texts())
	}
	if _, ok := tester.Find(locales.In("en").SidebarSessionActions()); !ok {
		t.Fatal("expected English session actions menu label after locale switch")
	}

	if u := tester.Untracked(); len(u) > 0 {
		t.Fatalf("unexpected Untracked reads: %v", u)
	}
	if w := tester.OwnedWrites(); len(w) > 0 {
		t.Fatalf("unexpected OwnedWrites: %v", w)
	}
	if se := tester.StaticEffects(); len(se) > 0 {
		t.Fatalf("unexpected StaticEffects: %v", se)
	}
}

func TestSessionTitleSwitchDirAndNewChatTransition(t *testing.T) {
	list := []session.Summary{
		{ID: "s-1", Title: "会话一"},
		{ID: "s-2", Title: "会话二"},
	}
	if got := sessionTitleSwitchDir(list, "", "s-1"); got != 1 {
		t.Fatalf("新对话切进历史会话方向应为 +1，实际=%d", got)
	}
	if got := sessionTitleSwitchDir(list, "s-1", ""); got != -1 {
		t.Fatalf("历史会话切回新对话方向应为 -1，实际=%d", got)
	}
	if got := sessionTitleSwitchDir(list, "s-1", "s-2"); got != 1 {
		t.Fatalf("下切方向应为 +1，实际=%d", got)
	}
	if got := sessionTitleSwitchDir(list, "s-2", "s-1"); got != -1 {
		t.Fatalf("上切方向应为 -1，实际=%d", got)
	}

	a := &state.App{
		Prefs:    prefs.NewStore(prefs.DefaultPreferences()),
		Sessions: list,
		Views: map[string]*state.SessionView{
			"s-1": {Id: "s-1"},
			"s-2": {Id: "s-2"},
		},
	}
	ctrl := New(a)
	darkSig := ui.NewSignal(false)
	sidSig := ui.NewSignal("")

	tt := ui.NewTester(func() {
		res := theme.NewResolver(func() theme.Target {
			return theme.Target{Dark: darkSig.Get(), Accent: s.Hex("#339cff"), Contrast: 0.5, Reduced: false}
		})
		theme.Bind(res)
		ui.Row().Style(s.Width(s.Fill), s.Height(40), s.Align(s.Center)).Children(func() {
			ui.DynamicOn(sidSig.Get, func(sid string) {
				ctrl.BuildChatTitleControlForPane(sid, nil)
			})
		})
	}, 420, 60)
	tt.SetLocale("zh-Hans")
	tt.Frame()

	// 首帧静止。
	if tt.Animating() {
		t.Fatalf("顶栏标题首帧挂载不应触发动画")
	}

	// 从新对话 "" 切入 s-1：触发轻柔换字动效并最终停钟。
	sidSig.Set("s-1")
	tt.Frame()
	if !tt.Animating() {
		t.Fatalf("从新对话切入历史会话应触发顶栏标题换字动效")
	}
	if !tt.HasText("会话一") {
		t.Fatalf("切入 s-1 后应立即可见标题「会话一」，texts=%q", tt.Texts())
	}
	for range 24 {
		tt.Advance(16 * time.Millisecond)
		tt.Frame()
	}
	if tt.Animating() {
		t.Fatalf("顶栏标题换字动效收敛后应 0fps 停钟")
	}

	// 从 s-1 切回新对话 ""：同样触发轻柔换字并收敛。
	sidSig.Set("")
	tt.Frame()
	if !tt.Animating() {
		t.Fatalf("从历史会话切回新对话应触发顶栏标题换字动效")
	}
	for range 24 {
		tt.Advance(16 * time.Millisecond)
		tt.Frame()
	}
	if tt.Animating() {
		t.Fatalf("切回新对话动效收敛后应 0fps 停钟")
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("存在未追踪信号读取 Untracked=%v", u)
	}
	if w := tt.OwnedWrites(); len(w) > 0 {
		t.Fatalf("存在反应体内写信号 OwnedWrites=%v", w)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("存在无依赖静态 Effect StaticEffects=%v", se)
	}
}

func TestSessionTitleRenamePlaysTwoPhaseBlurReveal(t *testing.T) {
	a := &state.App{
		Prefs: prefs.NewStore(prefs.DefaultPreferences()),
		Sessions: []session.Summary{
			{ID: "s-1", Title: "初始长标题文本"},
		},
		Views: map[string]*state.SessionView{
			"s-1": {Id: "s-1"},
		},
	}
	a.CurrentID = "s-1"
	ctrl := New(a)

	darkSig := ui.NewSignal(false)
	builds := 0
	tt := ui.NewTester(func() {
		res := theme.NewResolver(func() theme.Target {
			return theme.Target{Dark: darkSig.Get(), Accent: s.Hex("#339cff"), Contrast: 0.6, Reduced: false}
		})
		theme.Bind(res)
		builds++
		ui.Row().Key("title-bar").Style(s.Width(s.Fill), s.Height(40), s.Align(s.Center), s.Padding(0, 12)).Children(func() {
			ctrl.BuildChatTitleControlForPane("s-1", nil)
		})
	}, 460, 60)
	tt.SetLocale("zh-Hans")
	tt.Frame()

	if tt.Animating() {
		t.Fatal("首帧挂载不应启动动画")
	}
	if !tt.HasText("初始长标题文本") {
		t.Fatalf("首帧应显示初始标题，texts=%q", tt.Texts())
	}

	// 同会话改标题：外层不重建，启动 200ms 退场 + 逐字聚焦显影。
	a.PatchSessionSummary(a.Sessions[0].ID, func(s *session.Summary) {
		s.Title = "简洁新标题"
	})
	a.SidebarSignals().BumpSessions()
	tt.Frame()
	if builds != 1 {
		t.Fatalf("同会话改标题不应重建顶栏，builds=%d", builds)
	}
	if !tt.Animating() {
		t.Fatal("同会话改标题应启动模糊显影动画")
	}

	// 推进越过 200ms 退场，进入逐字模糊显影阶段并产生模糊层。
	tt.Advance(220 * time.Millisecond)
	tt.Frame()
	if !tt.Animating() || !tt.HasText("简洁新标题") {
		t.Fatalf("退场后应进入新标题逐字显影，animating=%v texts=%q", tt.Animating(), tt.Texts())
	}
	layersBefore := tt.Stats().Layers
	tt.Advance(45 * time.Millisecond)
	tt.Frame()
	if tt.Stats().Layers == layersBefore {
		t.Fatal("顶栏逐字聚焦中段应渲染瞬态模糊层")
	}

	// 完整播完后应严格 0fps 停钟。
	for range 20 {
		tt.Advance(20 * time.Millisecond)
		tt.Frame()
	}
	if tt.Animating() {
		t.Fatal("顶栏标题改名动效完成后应 0fps 停钟")
	}
	if !tt.HasText("简洁新标题") {
		t.Fatalf("收敛后应保留新标题，texts=%q", tt.Texts())
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("unexpected Untracked reads: %v", u)
	}
	if w := tt.OwnedWrites(); len(w) > 0 {
		t.Fatalf("unexpected OwnedWrites: %v", w)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("unexpected StaticEffects: %v", se)
	}
}
