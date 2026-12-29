// locale_roundtrip_test.go 验证项目脚本设置页与工作树初始化状态条在中文→英文→中文热切换时零重建原位更新。
package scripts

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	statediag "plume/internal/app/state/interaction/diagnostics"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

// TestScriptsLocaleRoundTrip 验证项目脚本设置页与工作树初始化状态条中英热切零重建原位更新。
func TestScriptsLocaleRoundTrip(t *testing.T) {
	pal := theme.Compute(false, theme.AccentBlue, 0.5)
	pal.Reduced = true
	zh := locales.In("zh-Hans")
	en := locales.In("en")

	st := &ScriptsSettingsState{}
	bar := &statediag.SetupStatusBar{
		Active:     true,
		SessionID:  "s-locale",
		ScriptName: "bootstrap",
		StartedAt:  time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC),
	}
	now := bar.StartedAt.Add(3 * time.Second)

	rootBuilds := 0
	tt := ui.NewTester(func() {
		rootBuilds++
		theme.Bind(theme.StaticReader(pal))
		ui.Column().Children(func() {
			BuildPage(st, Host{})
			BuildSetupStatusBar(bar, Icons{}, now)
		})
	}, 900, 760)
	defer tt.Close()
	defer tt.SetLocale("")

	tt.SetLocale("zh-Hans")
	tt.Frame()
	for _, want := range []string{"项目脚本", zh.ScriptsSubtitle(), zh.ScriptsAddScript(), zh.ScriptsSetupRunning("bootstrap")} {
		if !tt.HasText(want) {
			t.Fatalf("初始中文页缺少词条 %q，texts=%v", want, tt.Texts())
		}
	}

	tt.SetLocale("en")
	tt.Frame()
	if rootBuilds != 1 {
		t.Fatalf("切换英文触发根视图重建：rootBuilds=%d", rootBuilds)
	}
	for _, want := range []string{"Project Scripts", en.ScriptsSubtitle(), en.ScriptsAddScript(), en.ScriptsSetupRunning("bootstrap")} {
		if !tt.HasText(want) {
			t.Fatalf("切换英文后未原位更新 %q，texts=%v", want, tt.Texts())
		}
	}
	for _, stale := range []string{"项目脚本", zh.ScriptsAddScript(), zh.ScriptsSetupRunning("bootstrap")} {
		if tt.HasText(stale) {
			t.Fatalf("切换英文后残留中文词条 %q，texts=%v", stale, tt.Texts())
		}
	}

	tt.SetLocale("zh-Hans")
	tt.Frame()
	if rootBuilds != 1 {
		t.Fatalf("切回中文触发根视图重建：rootBuilds=%d", rootBuilds)
	}
	for _, want := range []string{"项目脚本", zh.ScriptsAddScript(), zh.ScriptsSetupRunning("bootstrap")} {
		if !tt.HasText(want) {
			t.Fatalf("切回中文后未恢复 %q，texts=%v", want, tt.Texts())
		}
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("untracked signal reads: %v", u)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("static effects: %v", se)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Fatalf("owned writes: %v", ow)
	}
}
