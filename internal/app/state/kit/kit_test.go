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
