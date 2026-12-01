package modelpicker

import "testing"

func TestAllBrandSVGsParsedAndMonoFlags(t *testing.T) {
	expected := map[Brand]bool{
		BrandOpenAI:   true,
		BrandClaude:   false,
		BrandDeepSeek: false,
		BrandGemini:   false,
		BrandQwen:     false,
		BrandGrok:     true,
		BrandMistral:  false,
		BrandHunyuan:  false,
		BrandMiniMax:  false,
		BrandStepFun:  false,
		BrandGLM:      true,
	}
	if len(brandMarks) != len(expected) {
		t.Fatalf("厂商图标数量应为 %d，实际 %d", len(expected), len(brandMarks))
	}
	for brand, wantMono := range expected {
		spec, ok := brandMarks[brand]
		if !ok || spec.svg == nil {
			t.Fatalf("厂商 %s 未正确解析缓存 SVG", brand)
		}
		if spec.mono != wantMono {
			t.Fatalf("厂商 %s mono=%v, want %v", brand, spec.mono, wantMono)
		}
	}
	if got := BrandDisplayName(BrandOther); got != "其他" {
		t.Fatalf("未知厂商名应为 其他，实际 %q", got)
	}
}

func TestBrandMatchingPriorityAndFallback(t *testing.T) {
	cases := []struct {
		id, name string
		want     Brand
	}{
		{"deepseek-r1", "DeepSeek R1", BrandDeepSeek},
		{"anthropic/claude-sonnet-4", "Sonnet 4", BrandClaude},
		{"openai/gpt-5", "GPT-5", BrandOpenAI},
		{"o3-mini", "o3 mini", BrandOpenAI},
		{"zhipu/glm-4.5", "GLM-4.5", BrandGLM},
		{"qwen3-coder", "通义千问", BrandQwen},
		{"google/gemini-2.5-pro", "Gemini", BrandGemini},
		{"xai/grok-3", "Grok 3", BrandGrok},
		{"mistral/codestral", "Codestral", BrandMistral},
		{"tencent/hunyuan-turbo", "混元", BrandHunyuan},
		{"minimax/abab6.5", "MiniMax", BrandMiniMax},
		{"stepfun/step-2", "阶跃", BrandStepFun},
		{"company/custom-unknown", "模型 A", BrandOther},
		{"", "", BrandOther},
	}
	for _, tc := range cases {
		if got := BrandOfModel(tc.id, tc.name); got != tc.want {
			t.Fatalf("BrandOfModel(%q, %q) = %q, want %q", tc.id, tc.name, got, tc.want)
		}
	}
}

func TestFormatWindowAndSearchFilter(t *testing.T) {
	if got := FormatWindow(400_000); got != "400K" {
		t.Fatalf("FormatWindow(400000) = %q", got)
	}
	if got := FormatWindow(1_000_000); got != "1M" {
		t.Fatalf("FormatWindow(1000000) = %q", got)
	}
	if got := FormatWindow(0); got != "" {
		t.Fatalf("FormatWindow(0) = %q", got)
	}
	models := []Model{
		{ID: "magpie/gpt-4o", ModelID: "gpt-4o", Name: "GPT 4o", Provider: "Magpie"},
		{ID: "magpie/claude-3", ModelID: "claude-3", Name: "Claude 3", Provider: "Magpie"},
	}
	groups := modelGroupsAll(models)
	filtered := filterModelGroups(models, groups, "gpt_4o")
	if len(filtered) != 1 || len(filtered[0].models) != 1 || filtered[0].models[0] != 0 {
		t.Fatalf("搜索过滤结果异常：%+v", filtered)
	}
}
