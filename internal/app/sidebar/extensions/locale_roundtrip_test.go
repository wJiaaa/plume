// locale_roundtrip_test.go 验证扩展中心主页面与钩子运行记录弹窗在中文→英文→中文热切换时零重建原位更新。
package extensions

import (
	"testing"

	"github.com/egoist/mygo/ui"

	stateext "plume/internal/app/state/extensions"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

// TestExtensionsHubLocaleRoundTrip 验证扩展中心与钩子运行记录弹窗在中英双语热切时零重建原位更新。
func TestExtensionsHubLocaleRoundTrip(t *testing.T) {
	pal := theme.Compute(false, theme.AccentBlue, 0.5)
	pal.Reduced = true
	zh := locales.In("zh-Hans")
	en := locales.In("en")

	hubSt := &stateext.HubState{}
	runsSt := &stateext.HookRunsModalState{Open: true}

	rootBuilds := 0
	tt := ui.NewTester(func() {
		rootBuilds++
		theme.With(pal, func() {
			ui.Column().Children(func() {
				BuildHubPage(hubSt, HubHost{})
				BuildHookRunsModal(runsSt, HookRunsHost{})
			})
		})
	}, 960, 840)
	defer tt.Close()
	defer tt.SetLocale("")

	tt.SetLocale("zh-Hans")
	tt.Frame()
	for _, want := range []string{zh.ExtTabSkills(), zh.ExtTabConnectors(), zh.ExtTabPlugins(), zh.ExtHookRunsTitle(), zh.ExtHookRunsEmpty()} {
		if !tt.HasText(want) {
			t.Fatalf("初始中文页缺少词条 %q，texts=%v", want, tt.Texts())
		}
	}

	tt.SetLocale("en")
	tt.Frame()
	if rootBuilds != 1 {
		t.Fatalf("切换英文触发根视图重建：rootBuilds=%d", rootBuilds)
	}
	for _, want := range []string{en.ExtTabSkills(), en.ExtTabConnectors(), en.ExtTabPlugins(), en.ExtHookRunsTitle(), en.ExtHookRunsEmpty()} {
		if !tt.HasText(want) {
			t.Fatalf("切换英文后未原位更新 %q，texts=%v", want, tt.Texts())
		}
	}
	for _, stale := range []string{zh.ExtTabSkills(), zh.ExtTabConnectors(), zh.ExtHookRunsTitle()} {
		if tt.HasText(stale) {
			t.Fatalf("切换英文后残留中文词条 %q，texts=%v", stale, tt.Texts())
		}
	}

	tt.SetLocale("zh-Hans")
	tt.Frame()
	if rootBuilds != 1 {
		t.Fatalf("切回中文触发根视图重建：rootBuilds=%d", rootBuilds)
	}
	for _, want := range []string{zh.ExtTabSkills(), zh.ExtTabConnectors(), zh.ExtHookRunsTitle()} {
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
