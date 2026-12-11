// locale_roundtrip_test.go 验证钩子管理设置页在中文→英文→中文热切换时零重建原位更新。
package hooks

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

// TestHooksLocaleRoundTrip 验证钩子设置页标题、作用域分段与主操作按钮中英热切零重建原位更新。
func TestHooksLocaleRoundTrip(t *testing.T) {
	pal := theme.Compute(false, theme.AccentBlue, 0.5)
	pal.Reduced = true
	zh := locales.In("zh-Hans")
	en := locales.In("en")

	st := &State{}

	rootBuilds := 0
	tt := ui.NewTester(func() {
		rootBuilds++
		theme.With(pal, func() {
			BuildPage(st, Host{})
		})
	}, 900, 760)
	defer tt.Close()
	defer tt.SetLocale("")

	tt.SetLocale("zh-Hans")
	tt.Frame()
	for _, want := range []string{"钩子", zh.HooksScopeGlobal(), zh.HooksScopeProject(), zh.HooksAddHook(), zh.HooksEmptyGlobalTitle()} {
		if !tt.HasText(want) {
			t.Fatalf("初始中文页缺少词条 %q，texts=%v", want, tt.Texts())
		}
	}

	tt.SetLocale("en")
	tt.Frame()
	if rootBuilds != 1 {
		t.Fatalf("切换英文触发根视图重建：rootBuilds=%d", rootBuilds)
	}
	for _, want := range []string{"Hooks", en.HooksScopeGlobal(), en.HooksScopeProject(), en.HooksAddHook(), en.HooksEmptyGlobalTitle()} {
		if !tt.HasText(want) {
			t.Fatalf("切换英文后未原位更新 %q，texts=%v", want, tt.Texts())
		}
	}
	for _, stale := range []string{"钩子", zh.HooksScopeGlobal(), zh.HooksScopeProject(), zh.HooksAddHook()} {
		if tt.HasText(stale) {
			t.Fatalf("切换英文后残留中文词条 %q，texts=%v", stale, tt.Texts())
		}
	}

	tt.SetLocale("zh-Hans")
	tt.Frame()
	if rootBuilds != 1 {
		t.Fatalf("切回中文触发根视图重建：rootBuilds=%d", rootBuilds)
	}
	for _, want := range []string{"钩子", zh.HooksScopeGlobal(), zh.HooksAddHook()} {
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
