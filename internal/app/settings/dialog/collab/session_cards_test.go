// session_cards_test.go 验证会话状态卡片原生开关读写、宿主回填及热切语言。
package collab

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/prefs"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

func assertCleanReactive(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("unexpected untracked reads: %v", u)
	}
	if w := tt.OwnedWrites(); len(w) > 0 {
		t.Fatalf("unexpected owned writes: %v", w)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("unexpected static effects: %v", se)
	}
}

func TestSessionCardsSettingsSwitches(t *testing.T) {
	store := prefs.NewStore(prefs.DefaultPreferences())
	var saved []prefs.Preferences
	host := SessionCardsHost{
		Prefs:           &store,
		SavePreferences: func() { saved = append(saved, store.Snapshot()) },
	}
	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(theme.Compute(false, theme.AccentBlue, 0.5)))
		BuildSessionCardsPage(host)
	}, 600, 400)
	t.Cleanup(tt.Close)
	tt.SetLocale("zh-Hans")
	tt.Frame()
	check := func(name string, want bool) {
		t.Helper()
		sw, ok := tt.AccessByRole(ui.RoleSwitch, name)
		if !ok || sw.Checked != want {
			t.Fatalf("%q 开关缺失或状态错误，期望 %v，实际 %+v", name, want, sw)
		}
	}
	m := locales.In("zh-Hans")
	for _, label := range []string{m.SessionCardsShowTimerTitle(), m.SessionCardsClearOnViewTitle()} {
		check(label, true)
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		check(label, false)
	}
	if len(saved) != 2 || saved[0].SessionCardsShowTimer || !saved[0].SessionCardsClearDoneOnView ||
		saved[1].SessionCardsShowTimer || saved[1].SessionCardsClearDoneOnView {
		t.Fatal("每次切换应独立更新对应偏好后保存一次")
	}

	store.SetSessionCardsShowTimer(true)
	tt.SetLocale("en")
	tt.Frame()
	en := locales.In("en")
	check(en.SessionCardsShowTimerTitle(), true)
	check(en.SessionCardsClearOnViewTitle(), false)
	if len(saved) != 2 || !tt.HasText(en.SessionCardsSettingsSection()) {
		t.Fatal("宿主回填与语言切换不应触发保存，标题应同步更新")
	}
	assertCleanReactive(t, tt)
}
