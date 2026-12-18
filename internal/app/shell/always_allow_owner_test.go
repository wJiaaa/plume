package shell

import (
	"testing"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/core/agent"
)

// 设置 › 常规 › 以后不再问：授权的归属走真实插件运行时的目录取名，
// 浏览器插件的授权显示「内置浏览器」，不把 plume.browser 这样的内部 ID 露给用户。
func TestAlwaysAllowOwnerUsesRealPluginCatalogName(t *testing.T) {
	h, _ := newBuiltinPluginsHarness(t)
	h.tester.SetLocale("zh-Hans")
	h.tester.Resize(1600, 900)
	for _, g := range []agent.AlwaysAllowGrant{
		{Subject: "browser:site:https://github.com", Plugin: "plume.browser"},
		{Subject: "browser:eval:docs.github.com", Plugin: "plume.browser"},
	} {
		if err := h.app.RT.Data.AlwaysAllow.Grant(g); err != nil {
			t.Fatal(err)
		}
	}
	h.app.SyncSettingsSignals()
	h.app.OpenSettings(state.SecGeneral)
	h.settle()

	opened := false
	for y := float32(0); y <= 3000 && !opened; y += 120 {
		kit.EnsureScroll(&h.app.Settings.SettingsScroll).ScrollTo(0, y)
		h.settle()
		if h.tester.Click("管理") == nil {
			h.settle()
			opened = h.tester.HasText("访问 github.com")
		}
	}
	if !opened {
		t.Fatalf("常规页点「管理」应打开授权管理弹窗，texts=%q", h.tester.Texts())
	}
	for _, want := range []string{"访问 github.com", "在 docs.github.com 运行网页脚本", "内置浏览器"} {
		if !h.tester.HasText(want) {
			t.Fatalf("授权管理弹窗缺少 %q，texts=%q", want, h.tester.Texts())
		}
	}
	if h.tester.HasText("plume.browser") {
		t.Fatalf("授权归属不应露出插件内部 ID，texts=%q", h.tester.Texts())
	}
}
