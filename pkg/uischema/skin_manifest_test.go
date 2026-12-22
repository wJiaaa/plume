// skin_manifest_test.go 验证 SkinManifest.Markdown 与 SkinManifest.Motion 的 strictjson 严格解码、白名单约束与旧清单向后兼容。
package uischema

import "testing"

func TestDecodeSkinManifestMarkdownStrictValidation(t *testing.T) {
	validCases := []string{
		`{"id":"legacy-skin","name":"Legacy","light":{"bg":"#FFFFFF","fg":"#111111"}}`,
		`{"id":"airy-skin","name":"Airy","light":{"bg":"#FFFFFF","fg":"#111111"},"markdown":{"preset":"airy"}}`,
		`{"id":"codex-skin","name":"Codex","dark":{"bg":"#111111","fg":"#EEEEEE"},"markdown":{"preset":"codex","inlineStyle":"pill","inlineTintPct":6,"codeStyle":"card","lineHeightPct":162}}`,
		`{"id":"min-skin","name":"Minimal","light":{"bg":"#FFFFFF","fg":"#111111"},"markdown":{"preset":"minimal","inlineStyle":"none","inlineTintPct":0}}`,
	}
	for _, raw := range validCases {
		sm, err := DecodeSkinManifest([]byte(raw))
		if err != nil {
			t.Fatalf("期望合法清单通过解码，raw=%s err=%v", raw, err)
		}
		if sm.Markdown != nil {
			if cp := sm.Markdown.Clone(); cp.Preset != sm.Markdown.Preset {
				t.Fatalf("Clone 失败")
			}
		}
	}

	invalidCases := []struct {
		name string
		raw  string
	}{
		{"null markdown", `{"id":"s1","name":"S1","light":{"bg":"#FFFFFF"},"markdown":null}`},
		{"case variant", `{"id":"s1","name":"S1","light":{"bg":"#FFFFFF"},"Markdown":{"preset":"airy"}}`},
		{"missing preset", `{"id":"s1","name":"S1","light":{"bg":"#FFFFFF"},"markdown":{"inlineStyle":"tint"}}`},
		{"unknown field", `{"id":"s1","name":"S1","light":{"bg":"#FFFFFF"},"markdown":{"preset":"airy","extra":1}}`},
		{"bad preset", `{"id":"s1","name":"S1","light":{"bg":"#FFFFFF"},"markdown":{"preset":"fancy"}}`},
		{"float tint", `{"id":"s1","name":"S1","light":{"bg":"#FFFFFF"},"markdown":{"preset":"airy","inlineTintPct":4.5}}`},
		{"tint out of range", `{"id":"s1","name":"S1","light":{"bg":"#FFFFFF"},"markdown":{"preset":"airy","inlineTintPct":20}}`},
		{"none with nonzero tint", `{"id":"s1","name":"S1","light":{"bg":"#FFFFFF"},"markdown":{"preset":"minimal","inlineStyle":"none","inlineTintPct":4}}`},
		{"bad codeStyle", `{"id":"s1","name":"S1","light":{"bg":"#FFFFFF"},"markdown":{"preset":"airy","codeStyle":"glass"}}`},
		{"lineHeight out of range", `{"id":"s1","name":"S1","light":{"bg":"#FFFFFF"},"markdown":{"preset":"airy","lineHeightPct":120}}`},
	}
	for _, tc := range invalidCases {
		if _, err := DecodeSkinManifest([]byte(tc.raw)); err == nil {
			t.Fatalf("[%s] 期望非法清单被拒绝，raw=%s", tc.name, tc.raw)
		}
	}
}

func TestDecodeSkinManifestMotionStrictValidation(t *testing.T) {
	validCases := []struct {
		name       string
		raw        string
		wantPreset string
		wantSpeed  int
		wantRhythm string
	}{
		{
			name:       "legacy skin without motion",
			raw:        `{"id":"paper","name":"Paper","light":{"accent":"#3B82F6"}}`,
			wantPreset: "",
		},
		{
			name:       "clear with custom speed and rhythm",
			raw:        `{"id":"paper","name":"Paper","light":{"accent":"#3B82F6"},"motion":{"preset":"clear","speedPercent":110,"surfaceRhythm":"quick"}}`,
			wantPreset: "clear",
			wantSpeed:  110,
			wantRhythm: "quick",
		},
		{
			name:       "focus with defaults",
			raw:        `{"id":"mist","name":"Mist","dark":{"accent":"#6366F1"},"motion":{"preset":"focus"}}`,
			wantPreset: "focus",
			wantSpeed:  100,
			wantRhythm: "",
		},
		{
			name:       "instant bare",
			raw:        `{"id":"mono","name":"Mono","light":{"accent":"#111827"},"motion":{"preset":"instant"}}`,
			wantPreset: "instant",
			wantSpeed:  100,
			wantRhythm: "",
		},
	}

	for _, tc := range validCases {
		t.Run(tc.name, func(t *testing.T) {
			sm, err := DecodeSkinManifest([]byte(tc.raw))
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if tc.wantPreset == "" {
				if sm.Motion != nil {
					t.Fatalf("expected nil motion, got %+v", sm.Motion)
				}
				return
			}
			if sm.Motion == nil {
				t.Fatalf("expected non-nil motion")
			}
			if sm.Motion.Preset != tc.wantPreset || sm.Motion.EffectiveSpeedPercent() != tc.wantSpeed || sm.Motion.SurfaceRhythm != tc.wantRhythm {
				t.Fatalf("got %+v, want preset=%q speed=%d rhythm=%q", sm.Motion, tc.wantPreset, tc.wantSpeed, tc.wantRhythm)
			}
		})
	}

	invalidCases := []struct {
		name string
		raw  string
	}{
		{"null motion", `{"id":"a","name":"A","light":{"accent":"#3B82F6"},"motion":null}`},
		{"case variant Motion key", `{"id":"a","name":"A","light":{"accent":"#3B82F6"},"Motion":{"preset":"clear"}}`},
		{"unknown field inside motion", `{"id":"a","name":"A","light":{"accent":"#3B82F6"},"motion":{"preset":"clear","curve":"spring"}}`},
		{"case variant preset field", `{"id":"a","name":"A","light":{"accent":"#3B82F6"},"motion":{"Preset":"clear"}}`},
		{"duplicate key inside motion", `{"id":"a","name":"A","light":{"accent":"#3B82F6"},"motion":{"preset":"clear","preset":"focus"}}`},
		{"missing preset", `{"id":"a","name":"A","light":{"accent":"#3B82F6"},"motion":{"speedPercent":100}}`},
		{"invalid preset", `{"id":"a","name":"A","light":{"accent":"#3B82F6"},"motion":{"preset":"bouncy"}}`},
		{"explicit zero speed", `{"id":"a","name":"A","light":{"accent":"#3B82F6"},"motion":{"preset":"clear","speedPercent":0}}`},
		{"float speed", `{"id":"a","name":"A","light":{"accent":"#3B82F6"},"motion":{"preset":"clear","speedPercent":100.5}}`},
		{"out of range speed low", `{"id":"a","name":"A","light":{"accent":"#3B82F6"},"motion":{"preset":"clear","speedPercent":84}}`},
		{"out of range speed high", `{"id":"a","name":"A","light":{"accent":"#3B82F6"},"motion":{"preset":"clear","speedPercent":121}}`},
		{"invalid rhythm", `{"id":"a","name":"A","light":{"accent":"#3B82F6"},"motion":{"preset":"clear","surfaceRhythm":"ultra"}}`},
		{"instant with speed", `{"id":"a","name":"A","light":{"accent":"#3B82F6"},"motion":{"preset":"instant","speedPercent":100}}`},
		{"instant with rhythm", `{"id":"a","name":"A","light":{"accent":"#3B82F6"},"motion":{"preset":"instant","surfaceRhythm":"quick"}}`},
	}

	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := DecodeSkinManifest([]byte(tc.raw)); err == nil {
				t.Fatalf("expected error for %s, got nil", tc.name)
			}
		})
	}
}
