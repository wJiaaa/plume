// childchat_p8_test.go 验证 P8 MyGo 1.0 化：子会话窗格在主题热切换期间零重建、像素同步变暗且无信号异常。
package childchat

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/core/session"
	"plume/internal/ui/tokens/theme"
)

func TestChildChatP8ThemeSwitchZeroRemountAndCleanSignals(t *testing.T) {
	a := newChildChatTestApp()
	a.Prefs.ReduceMotion = "on"
	a.Sessions = []session.Summary{
		{ID: "child-p8", Title: "P8 子会话", CWD: "/tmp/proj", Owner: "plume.side-chat"},
	}
	a.Views["child-p8"] = &state.SessionView{
		Id: "child-p8",
		Messages: []*state.ChatMessage{
			{Id: 1, Seq: 0, Mine: true, Text: "核验主题零重建", Done: true},
			{Id: 2, Seq: 1, Mine: false, Text: "已挂载保留模式。", Done: true},
		},
	}

	cp := New(nil)
	darkSig := ui.NewSignal(false)
	rootBuilds := 0
	headerBuilds := 0
	aboveBuilds := 0

	tester := ui.NewTester(func() {
		res := theme.NewResolver(func() theme.Target {
			return theme.Target{
				Dark:     darkSig.Get(),
				Accent:   s.RGB(59, 130, 246),
				Contrast: 0.6,
				Reduced:  true,
			}
		})
		theme.Bind(res)
		rootBuilds++
		cp.Build(a, Options{
			PaneID:    "p8-child",
			SessionID: "child-p8",
			Width:     360,
			Height:    600,
			HeaderSlot: func() {
				headerBuilds++
				ui.Box().Key("p8-child-hdr").Style(
					s.Width(s.Fill), s.Height(28),
					s.Background(theme.ColorOf(res, func(cur theme.Palette) s.Color { return cur.Card })),
				).Children(func() {
					ui.Text("子会话头").Style(
						s.FontSize(12),
						s.TextColor(theme.ColorOf(res, func(cur theme.Palette) s.Color { return cur.Ink })),
					)
				})
			},
			AboveComposerSlot: func() {
				aboveBuilds++
				ui.Box().Key("p8-child-above").Style(
					s.Width(s.Fill), s.Height(22),
					s.Background(theme.ColorOf(res, func(cur theme.Palette) s.Color { return cur.Card })),
				)
			},
		})
	}, 360, 600)
	tester.SetLocale("zh-Hans")
	tester.Frame()
	tester.Frame()

	beforeRoot, beforeHdr, beforeAbove := rootBuilds, headerBuilds, aboveBuilds
	if beforeRoot == 0 || beforeHdr == 0 || beforeAbove == 0 {
		t.Fatalf("expected childchat mounted before theme switch: root=%d hdr=%d above=%d", beforeRoot, beforeHdr, beforeAbove)
	}
	lightPx := tester.Image().RGBAAt(2, 40)

	darkSig.Set(true)
	tester.SetDark(true)
	tester.Frame()
	tester.Frame()

	if rootBuilds != beforeRoot || headerBuilds != beforeHdr || aboveBuilds != beforeAbove {
		t.Fatalf("theme switch must not remount childchat: before=(%d,%d,%d) after=(%d,%d,%d)",
			beforeRoot, beforeHdr, beforeAbove, rootBuilds, headerBuilds, aboveBuilds)
	}
	if tester.Image().RGBAAt(2, 40) == lightPx {
		t.Fatal("childchat background pixel must update reactively on dark theme switch")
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
