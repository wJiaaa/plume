// context_handoff_test.go 验证上下文窗口用量 >= 80% 时的「整理交接到新会话」按钮展示条件、点击闭环与响应式零违规。
package overlays

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/tokens/theme"
)

func TestContextPopoverNearLimitHandoffButton(t *testing.T) {
	a := &state.App{
		Prefs: state.DefaultPreferences(),
		Sessions: []session.Summary{
			{ID: "sess-top", Title: "长对话", ProjectID: "proj-1"},
			{ID: "sess-child", Title: "子任务", ParentSessionID: "sess-top"},
		},
	}
	a.Prefs.ReduceMotion = "on"
	win := a.MainWindow()
	ps := win.EnsurePane(a.ActivePane())
	ps.Pane.SessionID = "sess-top"
	ps.ContextOpen = true

	usage := state.ContextUsageInfo{
		UsedTokens:  86000,
		WindowTotal: 100000,
		Ratio:       0.86,
		Measured:    true,
	}
	var handedOffID string
	h := &Host{
		SessionActionsHost: SessionActionsHost{
			ContextUsageForSession: func(string) (state.ContextUsageInfo, bool) { return usage, true },
		},
		SessionMetaHost: SessionMetaHost{
			HandoffToNewSession: func(sid string) { handedOffID = sid },
		},
	}
	palSig := ui.NewSignal(kit.PlumePalette(false, state.AccentPresets[0].Color, 0.5))

	tester := ui.NewTester(func() {
		theme.Bind(palSig)
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			primitive.ClickableBox(primitive.ClickableBoxSpec{
				Key:   "ctx-anchor",
				Label: func() string { return "ctx" },
				Ref:   &ps.Pane.ContextBtnHandle,
				ExtraStyle: []s.Attr{
					s.Position(s.Absolute), s.Left(300), s.Top(520), s.Width(80), s.Height(28),
				},
			})
			newView(a, h).buildContextPopoverFor(win, ps)
		})
	}, 900, 640)
	tester.SetLocale("zh-Hans")
	tester.Frame()

	mZH := locales.In("zh-Hans")
	if !tester.HasText(mZH.ContextNearLimit()) {
		t.Fatalf("比例 >= 80%% 时应展示上限提示，texts=%q", tester.Texts())
	}
	if !tester.HasText(mZH.ContextHandoffNewSession()) {
		t.Fatalf("顶层未归档会话应展示「整理交接到新会话」按钮，texts=%q", tester.Texts())
	}
	if err := tester.Click(mZH.ContextHandoffNewSession()); err != nil {
		t.Fatalf("点击交接按钮失败: %v", err)
	}
	tester.Frame()
	if handedOffID != "sess-top" {
		t.Fatalf("期望交接目标 sess-top，got %q", handedOffID)
	}
	if ps.ContextOpen {
		t.Fatal("点击交接按钮后应自动关闭上下文弹层")
	}
	assertReactiveClean(t, tester)
}

func TestContextPopoverHidesHandoffForChildSession(t *testing.T) {
	a := &state.App{
		Prefs: state.DefaultPreferences(),
		Sessions: []session.Summary{
			{ID: "sess-child", Title: "子任务", ParentSessionID: "sess-top"},
		},
	}
	a.Prefs.ReduceMotion = "on"
	win := a.MainWindow()
	ps := win.EnsurePane(a.ActivePane())
	ps.Pane.SessionID = "sess-child"
	ps.ContextOpen = true

	usage := state.ContextUsageInfo{UsedTokens: 90000, WindowTotal: 100000, Ratio: 0.90, Measured: true}
	h := &Host{
		SessionActionsHost: SessionActionsHost{
			ContextUsageForSession: func(string) (state.ContextUsageInfo, bool) { return usage, true },
		},
		SessionMetaHost: SessionMetaHost{
			HandoffToNewSession: func(string) {},
		},
	}
	palSig := ui.NewSignal(kit.PlumePalette(false, state.AccentPresets[0].Color, 0.5))

	tester := ui.NewTester(func() {
		theme.Bind(palSig)
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			primitive.ClickableBox(primitive.ClickableBoxSpec{
				Key:   "ctx-anchor-child",
				Label: func() string { return "ctx" },
				Ref:   &ps.Pane.ContextBtnHandle,
				ExtraStyle: []s.Attr{
					s.Position(s.Absolute), s.Left(300), s.Top(520), s.Width(80), s.Height(28),
				},
			})
			newView(a, h).buildContextPopoverFor(win, ps)
		})
	}, 900, 640)
	tester.SetLocale("zh-Hans")
	tester.Frame()

	mZH := locales.In("zh-Hans")
	if tester.HasText(mZH.ContextHandoffNewSession()) {
		t.Fatalf("子会话不应展示「整理交接到新会话」按钮，texts=%q", tester.Texts())
	}
	assertReactiveClean(t, tester)
}
