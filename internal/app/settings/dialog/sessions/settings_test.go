// settings_test.go 验证 plume.sessions 原生设置详情页的响应式计数刷新、双语切换与响应式零违规。
package sessions

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/extensions/collabdata"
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

func TestSessionsSettingsPageStatsAndLocales(t *testing.T) {
	palSig := ui.NewSignal(theme.Compute(false, theme.AccentBlue, 0.6))
	revSig := ui.NewSignal[uint64](1)
	curStats := collabdata.PeerStatsSnapshot{
		Total:       5,
		MaxFates:    200,
		Queued:      2,
		Delivered:   3,
		ActivePairs: 4,
		MaxPairs:    256,
	}

	tt := ui.NewTester(func() {
		theme.Bind(palSig)
		ui.Column().Style(s.Width(s.Fill), s.Padding(16)).Children(func() {
			BuildPage(Host{
				Stats:    func() collabdata.PeerStatsSnapshot { return curStats },
				WatchRev: revSig.Get,
			})
		})
	}, 720, 600)
	tt.SetLocale("zh-Hans")
	tt.Frame()

	if !tt.HasText("回执 5 / 200") || !tt.HasText("限流对 4 / 256") || !tt.HasText("排队中 2") {
		t.Fatal("expected zh-Hans receipt stats badges rendered")
	}

	curStats.Total = 9
	curStats.Replied = 4
	revSig.Set(2)
	tt.Frame()
	if !tt.HasText("回执 9 / 200") || !tt.HasText("已回复 4") {
		t.Fatal("expected stats badges to refresh on WatchRev bump")
	}

	tt.SetLocale("en")
	tt.Frame()
	if !tt.HasText("Receipts 9 / 200") || !tt.HasText("Visibility Isolation Rules") {
		t.Fatal("expected en locale rendered after switch")
	}
	assertCleanReactive(t, tt)
}
