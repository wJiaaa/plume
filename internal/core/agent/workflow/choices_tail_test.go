// choices_tail_test.go 验证 choices 提示词与解析器共用 MinChoices..MaxChoices 单一常量源，
// 以及回复末尾 ```choices 卡片与 :followup[...] 建议行的互斥裁决。
package workflow

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func buildChoicesJSON(t *testing.T, count int) string {
	t.Helper()
	opts := make([]ChoiceItem, 0, count)
	for i := range count {
		opts = append(opts, ChoiceItem{
			Label:       fmt.Sprintf("Option %d", i+1),
			Send:        fmt.Sprintf("Choose option %d", i+1),
			Recommended: i == 0,
		})
	}
	raw, err := json.Marshal(map[string]any{
		"summary":  "Current decision summary.",
		"question": "Which option should we take?",
		"options":  opts,
	})
	if err != nil {
		t.Fatalf("marshal choices: %v", err)
	}
	return string(raw)
}

func TestChoicesPromptAndParserShareSingleBoundsConstants(t *testing.T) {
	if MinChoices != 2 || MaxChoices != 6 {
		t.Fatalf("unexpected choices bounds: min=%d max=%d", MinChoices, MaxChoices)
	}
	wantRange := fmt.Sprintf("%d to %d", MinChoices, MaxChoices)
	if !strings.Contains(ChoicesPrompt, wantRange) {
		t.Fatalf("ChoicesPrompt must advertise %q options from shared constants, got:\n%s", wantRange, ChoicesPrompt)
	}
	if strings.Contains(ChoicesPrompt, "2 to 4") {
		t.Fatalf("ChoicesPrompt still contains stale '2 to 4' range:\n%s", ChoicesPrompt)
	}
	if !strings.Contains(ChoicesPrompt, ":followup[") || !strings.Contains(strings.ToLower(ChoicesPrompt), "mutually exclusive") {
		t.Fatalf("ChoicesPrompt must explicitly declare mutual exclusion with :followup[...]:\n%s", ChoicesPrompt)
	}

	// 低于 MinChoices 或高于 MaxChoices 必须拒绝。
	if _, ok := ParseChoicesBlock(buildChoicesJSON(t, MinChoices-1)); ok {
		t.Fatalf("ParseChoicesBlock must reject %d options (< MinChoices)", MinChoices-1)
	}
	if _, ok := ParseChoicesBlock(buildChoicesJSON(t, MaxChoices+1)); ok {
		t.Fatalf("ParseChoicesBlock must reject %d options (> MaxChoices)", MaxChoices+1)
	}

	// MinChoices..MaxChoices 范围内全部合法。
	for n := MinChoices; n <= MaxChoices; n++ {
		blk, ok := ParseChoicesBlock(buildChoicesJSON(t, n))
		if !ok || len(blk.Items) != n {
			t.Fatalf("ParseChoicesBlock failed for %d options: ok=%v len=%d", n, ok, len(blk.Items))
		}
	}
}

func TestResolveReplyTailEnforcesChoicesAndFollowupMutualExclusion(t *testing.T) {
	validChoices := "```choices\n" + buildChoicesJSON(t, 3) + "\n```"

	t.Run("choices_only", func(t *testing.T) {
		reply := "Compare the three approaches.\n\n" + validChoices
		res := ResolveReplyTail(reply)
		if res.Choices == nil || len(res.Choices.Items) != 3 {
			t.Fatalf("expected valid 3-option choices block, got %+v", res)
		}
		if res.Followup != "" || res.DisplayText != reply {
			t.Fatalf("choices-only reply should have empty followup and unchanged display text, got %+v", res)
		}
	})

	t.Run("followup_only", func(t *testing.T) {
		reply := "Analysis complete.\n\n:followup[Run targeted unit tests]"
		res := ResolveReplyTail(reply)
		if res.Choices != nil {
			t.Fatalf("followup-only reply must not produce choices, got %+v", res.Choices)
		}
		if res.Followup != "Run targeted unit tests" || res.DisplayText != "Analysis complete." {
			t.Fatalf("unexpected followup extraction: %+v", res)
		}
	})

	t.Run("choices_suppresses_stray_trailing_followup", func(t *testing.T) {
		reply := "Pick one path below.\n\n" + validChoices + "\n\n:followup[Should be suppressed]"
		res := ResolveReplyTail(reply)
		if res.Choices == nil || len(res.Choices.Items) != 3 {
			t.Fatalf("valid choices card must win when both choices and :followup appear, got %+v", res)
		}
		if res.Followup != "" {
			t.Fatalf(":followup must be suppressed when a valid choices card is present, got %q", res.Followup)
		}
		if strings.Contains(res.DisplayText, ":followup[") {
			t.Fatalf("stray trailing :followup line must be stripped from DisplayText, got %q", res.DisplayText)
		}
		if !strings.Contains(res.DisplayText, "```choices") {
			t.Fatalf("DisplayText must retain the choices block, got %q", res.DisplayText)
		}
	})

	t.Run("invalid_choices_falls_back_to_followup", func(t *testing.T) {
		reply := "Bad card:\n```choices\n{not json}\n```\n\n:followup[Inspect logs]"
		res := ResolveReplyTail(reply)
		if res.Choices != nil {
			t.Fatalf("malformed choices fence must not match, got %+v", res.Choices)
		}
		if res.Followup != "Inspect logs" {
			t.Fatalf("valid trailing :followup should still resolve when choices block is invalid, got %+v", res)
		}
	})

	t.Run("followup_inside_unclosed_code_fence_ignored", func(t *testing.T) {
		reply := "Example:\n```md\n:followup[Do not parse]"
		res := ResolveReplyTail(reply)
		if res.Choices != nil || res.Followup != "" || res.DisplayText != reply {
			t.Fatalf("unclosed fenced :followup must be ignored, got %+v", res)
		}
	})
}
