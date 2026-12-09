// session_title_p8_test.go 验证 P8 MyGo 1.0 化：顶栏会话标题与项目面包屑零重建响应主题、语言与会话重命名且无信号异常。
package sessionctl

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/core/session"
	"plume/internal/core/workspace/project"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

func TestSessionTitleP8ReactiveThemeLocaleAndCleanSignals(t *testing.T) {
	a := &state.App{
		Prefs: state.DefaultPreferences(),
		Projects: []project.Project{
			{ID: "p-1", Name: "PlumeRepo", Path: "/tmp/plume"},
		},
		Sessions: []session.Summary{
			{ID: "s-1", Title: "初始标题", ProjectID: "p-1"},
		},
		Views: map[string]*state.SessionView{
			"s-1": {Id: "s-1"},
		},
	}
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
		ui.Row().Key("p8-title-bar").Style(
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
	a.Sessions[0].Title = "已重命名标题"
	a.Signals.Notify(kit.DomainSidebar)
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
