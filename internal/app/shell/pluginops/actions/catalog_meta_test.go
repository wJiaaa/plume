// catalog_meta_test.go 验证 mapPluginOverview 按清单声明取分类与图标，外部插件未声明图标时复用官方品牌 SVG。
package actions

import (
	"testing"

	"github.com/wJiaaa/plume/pkg/pluginapi"

	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
	pluginruntime "plume/internal/plugin/runtime"
	"plume/internal/ui/tokens/icons"
)

func TestMapPluginOverviewResolvesExternalBrandIcons(t *testing.T) {
	cases := []struct {
		id, name, origin string
		want             kit.ModelBrand
	}{
		{"antigravity-acp", "Antigravity (ACP)", "market", kit.BrandAntigravity},
		{"codex-cli", "Codex CLI", "market", kit.BrandOpenAI},
		{"gemini-cli-acp", "Gemini CLI (ACP)", "local", kit.BrandGemini},
		{"kiro-cli-acp", "Kiro CLI (ACP)", "market", kit.BrandKiro},
		{"opencode-acp", "OpenCode (ACP)", "env", kit.BrandOpenCode},
		{"pi-coding-agent", "Pi Coding Agent", "market", kit.BrandPi},
		{"qwen-code-acp", "Qwen Code (ACP)", "market", kit.BrandQwen},
		{"chatgpt-subscription", "ChatGPT 订阅", "market", kit.BrandOpenAI},
	}
	for _, tc := range cases {
		ov := mapPluginOverview(pluginruntime.PluginEntry{
			ID:     tc.id,
			Name:   tc.name,
			Origin: tc.origin,
		}, nil, false)
		wantSVG := kit.BrandMarks[tc.want].SVG
		if ov.Icon != wantSVG {
			t.Fatalf("外部插件 (%q, %q) 应命中品牌 %q 的 SVG，got=%v want=%v", tc.id, tc.name, tc.want, ov.Icon, wantSVG)
		}
	}

	unknown := mapPluginOverview(pluginruntime.PluginEntry{
		ID:     "acme.custom-tool",
		Name:   "Custom Utility",
		Origin: "local",
	}, nil, false)
	if unknown.Icon != nil {
		t.Fatalf("未知外部插件不应错误命中品牌 SVG，got=%v", unknown.Icon)
	}

	declared := mapPluginOverview(pluginruntime.PluginEntry{
		ID:     "codex-cli",
		Name:   "Codex CLI",
		Origin: "market",
		Icon:   "terminal",
	}, nil, false)
	if declared.Icon != icons.Terminal {
		t.Fatalf("外部插件清单声明了图标时应优先用声明的图标，got=%v", declared.Icon)
	}
}

func TestMapPluginOverviewReadsManifestCategoryAndIcon(t *testing.T) {
	builtin := mapPluginOverview(pluginruntime.PluginEntry{
		ID:       "plume.browser",
		Name:     "Browser",
		Origin:   "builtin",
		Category: pluginapi.CategoryWorkspace,
		Icon:     "globe",
	}, nil, false)
	if builtin.Icon != icons.Globe || builtin.Category != stateplugins.CategoryWorkspace {
		t.Fatalf("内置插件应使用清单声明的分类与图标，got category=%q icon=%v", builtin.Category, builtin.Icon)
	}

	bare := mapPluginOverview(pluginruntime.PluginEntry{
		ID:       "plume.bare",
		Name:     "Bare",
		Origin:   "builtin",
		Category: "tools",
		Icon:     "no-such-icon",
	}, nil, false)
	if bare.Icon != nil || bare.Category != stateplugins.CategoryExtension {
		t.Fatalf("未知分类与未登记图标应回落到 extension 与空图标，got category=%q icon=%v", bare.Category, bare.Icon)
	}
}
