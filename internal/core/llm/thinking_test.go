// thinking_test.go 验证思考档位双向匹配语义：不支持思考时返回空串、"off" 等价匹配且绝不向右升级。
package llm

import (
	"encoding/json"
	"testing"
)

func TestEffectiveThinkingUnsupportedReturnsEmpty(t *testing.T) {
	opts := DefaultThinkingOptions()
	for _, level := range []ThinkingEffort{"", ThinkingOff, ThinkingLow, ThinkingMedium, ThinkingHigh} {
		if got := EffectiveThinking(level, false, opts); got != "" {
			t.Fatalf("EffectiveThinking(%q, supports=false) = %q, want empty string", level, got)
		}
	}
}

func TestResolveThinkingOptionOffAliasesNeverUpgradeToLow(t *testing.T) {
	cases := []struct {
		name    string
		level   ThinkingEffort
		options []ThinkingOption
		want    ThinkingEffort
	}{
		{
			name:    "exact_off",
			level:   ThinkingOff,
			options: []ThinkingOption{{ID: ThinkingOff}, {ID: ThinkingLow}, {ID: ThinkingHigh}},
			want:    ThinkingOff,
		},
		{
			name:    "off_matches_none_instead_of_low",
			level:   ThinkingOff,
			options: []ThinkingOption{{ID: "none"}, {ID: ThinkingLow}, {ID: ThinkingMedium, IsDefault: true}},
			want:    "none",
		},
		{
			name:    "off_matches_disabled_instead_of_low",
			level:   ThinkingOff,
			options: []ThinkingOption{{ID: "disabled"}, {ID: ThinkingLow}, {ID: ThinkingHigh}},
			want:    "disabled",
		},
		{
			name:    "off_without_off_alias_never_upgrades_to_low_or_default",
			level:   ThinkingOff,
			options: []ThinkingOption{{ID: ThinkingLow}, {ID: ThinkingMedium, IsDefault: true}, {ID: ThinkingHigh}},
			want:    ThinkingOff,
		},
		{
			name:    "none_matches_off_alias",
			level:   "none",
			options: []ThinkingOption{{ID: ThinkingOff}, {ID: ThinkingLow}},
			want:    ThinkingOff,
		},
		{
			name:    "non_off_still_resolves_nearest_without_dropping_to_off",
			level:   ThinkingMinimal,
			options: []ThinkingOption{{ID: ThinkingOff}, {ID: ThinkingLow}, {ID: ThinkingHigh}},
			want:    ThinkingLow,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ResolveThinkingOption(tc.level, tc.options).ID
			if got != tc.want {
				t.Fatalf("ResolveThinkingOption(%q, %+v) = %q, want %q", tc.level, tc.options, got, tc.want)
			}
			eff := EffectiveThinking(tc.level, true, tc.options)
			if eff != tc.want {
				t.Fatalf("EffectiveThinking(%q, true) = %q, want %q", tc.level, eff, tc.want)
			}
		})
	}
}

func TestThinkingOptionsCompatibilityAndNearestFallback(t *testing.T) {
	legacy := json.RawMessage(`["off","low","medium","custom"]`)
	options := DecodeThinkingOptions(legacy)
	if len(options) != 4 || options[3].ID != ThinkingEffort("custom") {
		t.Fatalf("legacy thinking options = %+v", options)
	}
	if got := EffectiveThinking(ThinkingHigh, true, options); got != ThinkingMedium {
		t.Fatalf("missing high should fall back to medium, got %q", got)
	}
	if got := EffectiveThinking(ThinkingMedium, false, options); got != "" {
		t.Fatalf("unsupported model should omit thinking effort, got %q", got)
	}
	levels := ThinkingOptionsWithLevels(nil, []ThinkingEffort{ThinkingLow, ThinkingHigh})
	if len(levels) != 2 || !levels[1].IsDefault {
		t.Fatalf("default should choose the deeper nearest level: %+v", levels)
	}
}

func TestThinkingBudgets(t *testing.T) {
	cases := map[ThinkingEffort]int{
		ThinkingMinimal:    1024,
		ThinkingLow:        4096,
		ThinkingMedium:     12288,
		ThinkingHigh:       24576,
		ThinkingXHigh:      32768,
		ThinkingMax:        65536,
		ThinkingUltra:      131072,
		ThinkingPersistent: 262144,
	}
	for level, want := range cases {
		if got := ThinkingBudget(level); got != want {
			t.Errorf("ThinkingBudget(%q) = %d, want %d", level, got, want)
		}
	}
}

func TestThinkingPersistentStepDownAndAnthropicMapping(t *testing.T) {
	opts := []ThinkingOption{
		{ID: ThinkingLow},
		{ID: ThinkingMedium},
		{ID: ThinkingHigh},
		{ID: ThinkingXHigh},
		{ID: ThinkingMax},
		{ID: ThinkingUltra},
		{ID: ThinkingPersistent},
	}
	if got := StepDownThinkingEffort(ThinkingPersistent, opts); got != ThinkingUltra {
		t.Fatalf("StepDownThinkingEffort(persistent) = %q, want %q", got, ThinkingUltra)
	}
	if got := ResolveThinkingOption(ThinkingPersistent, opts[:5]).ID; got != ThinkingMax {
		t.Fatalf("ResolveThinkingOption(persistent on 5-stop) = %q, want %q", got, ThinkingMax)
	}
	if got := MapAnthropicEffort(ThinkingPersistent); got != "max" {
		t.Fatalf("MapAnthropicEffort(persistent) = %q, want max", got)
	}
}
