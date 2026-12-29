// settings_test.go 验证 plume.spawn-session 原生设置详情页与常规设置开关行的切换、清空已忽略建议与双语热切。
package spawnsession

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

func TestSpawnSessionSettingsPageAndGeneralRow(t *testing.T) {
	palSig := ui.NewSignal(theme.Compute(false, theme.AccentBlue, 0.6))
	revSig := ui.NewSignal[uint64](1)
	offersOn := true
	dismissed := 3
	activeLinks := 2
	var toastLevel, toastBody string

	host := Host{
		OffersEnabled: func() bool { return offersOn },
		SetOffersEnabled: func(on bool) {
			offersOn = on
			revSig.Update(func(v uint64) uint64 { return v + 1 })
		},
		Stats: func() collabdata.SpawnModuleStats {
			return collabdata.SpawnModuleStats{
				OffersEnabled:  offersOn,
				DismissedCount: dismissed,
				MaxDismissed:   200,
				ActiveLinks:    activeLinks,
			}
		},
		ClearDismissed: func() bool {
			if dismissed == 0 {
				return false
			}
			dismissed = 0
			revSig.Update(func(v uint64) uint64 { return v + 1 })
			return true
		},
		WatchRev: revSig.Get,
		NotifyToast: func(level, _, body string) {
			toastLevel = level
			toastBody = body
		},
	}

	tt := ui.NewTester(func() {
		theme.Bind(palSig)
		ui.Column().Style(s.Width(s.Fill), s.Padding(16)).Children(func() {
			BuildPage(host)
		})
	}, 720, 480)
	tt.SetLocale("zh-Hans")
	tt.Frame()

	if !tt.HasText("已忽略建议 3 / 200") || !tt.HasText("已绑定回传会话 2") {
		t.Fatal("expected zh-Hans stats badges rendered")
	}

	// 切换「另开会话前先问我」开关。
	if err := tt.Click("另开会话前先问我"); err != nil {
		t.Fatalf("click offers switch: %v", err)
	}
	tt.Frame()
	if offersOn {
		t.Fatal("expected offers switch click to turn OffersEnabled off")
	}

	// 点击清空已忽略建议按钮 -> 归零并触发提示 Toast。
	if err := tt.Click("清空已忽略记录"); err != nil {
		t.Fatalf("click clear dismissed button: %v", err)
	}
	tt.Frame()
	if dismissed != 0 || toastLevel != "info" || toastBody == "" {
		t.Fatalf("expected ClearDismissed + info toast, dismissed=%d level=%q body=%q", dismissed, toastLevel, toastBody)
	}
	if !tt.HasText("已忽略建议 0 / 200") {
		t.Fatal("expected dismissed count badge updated to 0")
	}

	// 切换英文校验双语词条。
	tt.SetLocale("en")
	tt.Frame()
	if !tt.HasText("Ask before starting a separate chat") || !tt.HasText("Dismissed suggestions 0 / 200") {
		t.Fatal("expected en locale rendered after switch")
	}
	assertCleanReactive(t, tt)
}
