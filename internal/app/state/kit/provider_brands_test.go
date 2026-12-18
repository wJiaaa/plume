// provider_brands_test.go 回归验证供应商官方品牌识别优先级（名称 → 域名 → 模型多数）与零字母矢量徽章渲染。
package kit

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/core/llm"
	"plume/internal/ui/tokens/theme"
)

func TestBrandOfProviderPriority(t *testing.T) {
	cases := []struct {
		name    string
		baseURL string
		models  []string
		want    ModelBrand
	}{
		{name: "Codex", baseURL: "https://relay.example.com/v1", want: BrandOpenAI},
		{name: "Qwen4", baseURL: "https://relay.example.com/v1", want: BrandQwen},
		{name: "Custom", baseURL: "https://api.anthropic.com/v1", want: BrandClaude},
		{name: "Custom", baseURL: "https://dashscope.aliyuncs.com/compatible-mode/v1", want: BrandQwen},
		{name: "Relay", baseURL: "https://relay.example.com/v1", models: []string{"deepseek-chat", "deepseek-reasoner", "gpt-4o"}, want: BrandDeepSeek},
		{name: "TiedRelay", baseURL: "https://relay.example.com/v1", models: []string{"gpt-4o", "claude-3-7-sonnet"}, want: BrandOther},
		{name: "Unknown", baseURL: "https://relay.example.com/v1", want: BrandOther},
	}
	for _, tc := range cases {
		if got := BrandOfProvider(tc.name, tc.baseURL, tc.models); got != tc.want {
			t.Errorf("BrandOfProvider(%q, %q, %v) = %q, want %q", tc.name, tc.baseURL, tc.models, got, tc.want)
		}
	}
}

func TestBuildProviderBrandBadgeRendersNoInitialText(t *testing.T) {
	for _, dark := range []bool{false, true} {
		p := theme.Compute(dark, theme.AccentBlue, 0.5)
		tt := ui.NewTester(func() {
			theme.With(p, func() {
				ui.Row().Style(s.Padding(12), s.Gap(8)).Children(func() {
					BuildProviderBrandBadge(BrandOpenAI, llm.APIOpenAIResponses, 24, false)
					BuildProviderBrandBadge(BrandQwen, llm.APIOpenAIChat, 34, true)
					BuildProviderBrandBadge(BrandOther, llm.APIOpenAIResponses, 24, false)
					BuildProviderBrandBadge(BrandOther, llm.APIAnthropicMessages, 24, false)
					BuildProviderBrandBadge(BrandOther, llm.APIOpenAIChat, 24, true)
				})
			})
		}, 260, 80)
		tt.SetDark(dark)
		tt.Frame()
		if texts := tt.Texts(); len(texts) != 0 {
			t.Fatalf("dark=%v 供应商徽章严禁渲染任何单字母/字符文本，got=%v", dark, texts)
		}
	}
}
