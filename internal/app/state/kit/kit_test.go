package kit

import (
	"testing"

	"plume/internal/core/llm"
)

func TestBrandRecognitionAndThinkingOptions(t *testing.T) {
	if got := BrandOfModel("claude-sonnet-4-5", ""); got != BrandClaude {
		t.Fatalf("BrandOfModel(claude) = %q, want %q", got, BrandClaude)
	}
	if got := BrandOfModel("gpt-5.4", ""); got != BrandOpenAI {
		t.Fatalf("BrandOfModel(gpt) = %q, want %q", got, BrandOpenAI)
	}
	opts := ThinkingOptionsForModel(false, nil)
	if len(opts) != 1 || opts[0].Value != llm.ThinkingOff {
		t.Fatalf("不支持思考的模型应仅返回 Off 档：%+v", opts)
	}
	if idx := ThinkingEffortIndex(llm.ThinkingHigh); idx != 3 {
		t.Fatalf("ThinkingEffortIndex(high) = %d, want 3", idx)
	}
}

func TestSettingsModelsLayoutWidths(t *testing.T) {
	cases := []struct {
		winW    float32
		modelsW float32
		detailW float32
		narrow  bool
	}{
		{0, 800, 580, false},
		{480, 376, 376, true},
		{640, 528, 528, true},
		{760, 536, 536, true},
		{959, 735, 515, false},
		{960, 592, 592, true},
		{1047, 679, 679, true},
		{1048, 680, 460, false},
		{1240, 872, 652, false},
	}
	for _, tc := range cases {
		mw, dw, narrow := SettingsModelsLayoutWidths(tc.winW)
		if mw != tc.modelsW || dw != tc.detailW || narrow != tc.narrow {
			t.Fatalf("SettingsModelsLayoutWidths(%.0f) = (%.0f, %.0f, %v), want (%.0f, %.0f, %v)",
				tc.winW, mw, dw, narrow, tc.modelsW, tc.detailW, tc.narrow)
		}
	}
}
