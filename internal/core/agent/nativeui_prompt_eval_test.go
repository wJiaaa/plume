package agent_test

import (
	"os"
	"path/filepath"
	"testing"
	"unicode/utf8"

	"plume/internal/core/agent"
)

func estimatePromptTokens(text string) float64 {
	asciiBytes := 0
	nonASCIIRunes := 0
	for _, r := range text {
		if r < utf8.RuneSelf {
			asciiBytes++
		} else {
			nonASCIIRunes++
		}
	}
	return float64(asciiBytes)/3.5 + float64(nonASCIIRunes)*1.1
}

func TestNativeUIPromptTokenBudgetAndDump(t *testing.T) {
	hook := agent.NewNativeUIHook(agent.NewNativeUIDiagnostics(), func() bool { return true }, nil)
	secs := hook.PromptHook.StaticPromptSections(agent.PromptHookContext{IsChild: false})
	if len(secs) != 1 || secs[0].ID != agent.NativeUIPromptSectionID {
		t.Fatalf("expected single %q section, got=%+v", agent.NativeUIPromptSectionID, secs)
	}
	text := secs[0].Text
	est := estimatePromptTokens(text)
	t.Logf("nativeui prompt section bytes=%d estimated_tokens=%.1f (limit=950)", len(text), est)
	if est > 950 {
		t.Fatalf("nativeui prompt section exceeds 950 tokens: %.1f\n%s", est, text)
	}
	if outPath := os.Getenv("PLUME_DUMP_NATIVEUI_PROMPT"); outPath != "" {
		if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
			t.Fatalf("mkdir dump dir: %v", err)
		}
		if err := os.WriteFile(outPath, []byte(text), 0o600); err != nil {
			t.Fatalf("write prompt dump: %v", err)
		}
		t.Logf("dumped prompt section to %s", outPath)
	}
}
