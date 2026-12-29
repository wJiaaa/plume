// session_title_offer_test.go 验证顶栏动态标题建议芯片、锚点浮层交互以及采纳/保留/静音状态收敛。
package sessionctl

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	statetranscript "plume/internal/app/state/interaction/transcript"
	"plume/internal/app/state/prefs"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

func newTitleOfferTestApp(offer *session.TitleOffer) *state.App {
	var refresh *session.TitleRefreshState
	if offer != nil {
		cp := *offer
		refresh = &session.TitleRefreshState{
			CheckCount:    offer.Ordinal,
			LastCheckTurn: 3,
			PendingOffer:  &cp,
		}
	}
	a := &state.App{
		Prefs: prefs.NewStore(prefs.DefaultPreferences()),
		Sessions: []session.Summary{
			{
				ID:           "s-1",
				Title:        "排查登录报错",
				TitleRefresh: refresh,
			},
		},
		Views: map[string]*state.SessionView{
			"s-1": {
				Id: "s-1",
				Messages: []*statetranscript.ChatMessage{
					{Mine: true, Text: "1"}, {Mine: false, Text: "ok", Done: true},
					{Mine: true, Text: "2"}, {Mine: false, Text: "ok", Done: true},
					{Mine: true, Text: "3"}, {Mine: false, Text: "ok", Done: true},
				},
			},
		},
	}
	a.CurrentID = "s-1"
	return a
}

func TestSessionTitleOfferChipPopoverAcceptAndLocaleSwitch(t *testing.T) {
	a := newTitleOfferTestApp(&session.TitleOffer{
		Ordinal:       1,
		ProposedTitle: "重构缓存淘汰策略",
		TitleAtOffer:  "排查登录报错",
		At:            1000,
	})
	ctrl := New(a)
	darkSig := ui.NewSignal(false)
	builds := 0

	tt := ui.NewTester(func() {
		res := theme.NewResolver(func() theme.Target {
			return theme.Target{Dark: darkSig.Get(), Accent: s.Hex("#339cff"), Contrast: 0.6, Reduced: true}
		})
		theme.Bind(res)
		builds++
		ui.Row().Key("title-offer-test-bar").Style(
			s.Width(s.Fill), s.Height(44), s.Align(s.Center), s.Gap(6), s.Padding(0, 12),
		).Children(func() {
			ctrl.BuildChatTitleControlForPane("s-1", nil)
		})
	}, 640, 260)
	tt.SetLocale("zh-Hans")
	tt.Frame()

	chipLabel := locales.In("zh-Hans").TitleOfferChipLabel()
	if !tt.HasText(chipLabel) {
		t.Fatalf("expected title offer chip %q in %q", chipLabel, tt.Texts())
	}

	// 切换语言与暗黑主题应零重建更新芯片文案。
	darkSig.Set(true)
	tt.SetDark(true)
	tt.SetLocale("en")
	tt.Frame()
	if builds != 1 {
		t.Fatalf("expected zero remount on theme/locale switch, got builds=%d", builds)
	}
	enChipLabel := locales.In("en").TitleOfferChipLabel()
	if !tt.HasText(enChipLabel) {
		t.Fatalf("expected English chip label %q in %q", enChipLabel, tt.Texts())
	}

	// 点击芯片展开浮层并校验英文三枚操作按钮水平有序且互不重叠。
	tt.Click(enChipLabel)
	tt.Frame()

	if !tt.HasText("重构缓存淘汰策略") {
		t.Fatalf("expected proposed title in popover, got %q", tt.Texts())
	}
	enMsgs := locales.In("en")
	supRect, okSup := tt.Find(enMsgs.TitleOfferSuppress())
	keepRect, okKeep := tt.Find(enMsgs.TitleOfferKeep())
	acceptRect, okAccept := tt.Find(enMsgs.TitleOfferAccept())
	if !okSup || !okKeep || !okAccept {
		t.Fatalf("expected all popover actions visible: sup=%v keep=%v accept=%v", okSup, okKeep, okAccept)
	}
	if supRect.X+supRect.W > keepRect.X-1 || keepRect.X+keepRect.W > acceptRect.X-1 {
		t.Fatalf("expected popover actions non-overlapping, got sup=%+v keep=%+v accept=%+v", supRect, keepRect, acceptRect)
	}
	acceptLabel := enMsgs.TitleOfferAccept()
	tt.Click(acceptLabel)
	tt.Frame()

	sum, _ := a.FindSession("s-1")
	if sum.Title != "重构缓存淘汰策略" {
		t.Fatalf("expected session title updated to proposed title, got %q", sum.Title)
	}
	if sum.PendingTitleOffer() != nil {
		t.Fatalf("expected pending offer cleared after accept, got %+v", sum.PendingTitleOffer())
	}
	if sum.TitleRefresh == nil || sum.TitleRefresh.TitleTurn != 3 {
		t.Fatalf("expected TitleTurn=3 after accept, got %+v", sum.TitleRefresh)
	}
	if tt.HasText(enChipLabel) {
		t.Fatalf("expected chip hidden after accepting offer, got %q", tt.Texts())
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

func TestSessionTitleOfferKeepAndSuppress(t *testing.T) {
	// 1. 保留原名：只清除本次提议，不静音后续检测。
	aKeep := newTitleOfferTestApp(&session.TitleOffer{
		Ordinal: 1, ProposedTitle: "新标题一", TitleAtOffer: "排查登录报错", At: 1000,
	})
	ctrlKeep := New(aKeep)
	ctrlKeep.DismissTitleOffer("s-1", 1, false)
	sumKeep, _ := aKeep.FindSession("s-1")
	if sumKeep.Title != "排查登录报错" || sumKeep.PendingTitleOffer() != nil {
		t.Fatalf("expected keep to preserve title and clear offer: %+v", sumKeep)
	}
	if sumKeep.TitleRefresh != nil && sumKeep.TitleRefresh.SuggestionsOff {
		t.Fatal("expected keep not to set SuggestionsOff")
	}

	// 2. 不再提示：清除提议且永久静音本会话。
	aSuppress := newTitleOfferTestApp(&session.TitleOffer{
		Ordinal: 1, ProposedTitle: "新标题二", TitleAtOffer: "排查登录报错", At: 1000,
	})
	ctrlSuppress := New(aSuppress)
	ctrlSuppress.DismissTitleOffer("s-1", 1, true)
	sumSuppress, _ := aSuppress.FindSession("s-1")
	if sumSuppress.Title != "排查登录报错" || sumSuppress.PendingTitleOffer() != nil {
		t.Fatalf("expected suppress to preserve title and clear offer: %+v", sumSuppress)
	}
	if sumSuppress.TitleRefresh == nil || !sumSuppress.TitleRefresh.SuggestionsOff {
		t.Fatalf("expected SuggestionsOff=true after suppress, got %+v", sumSuppress.TitleRefresh)
	}
}
