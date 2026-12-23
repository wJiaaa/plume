package llm

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestLearnDroppedParam_SignalsAndSentGuard(t *testing.T) {
	ResetCompatForTest()
	defer ResetCompatForTest()

	// 未发送 reasoning_effort:"none" 时不得误学 reasoning-off。
	if LearnDroppedParam("p1", "m1", "Unsupported value: 'none' is not supported", &SentParams{ReasoningOff: false}) {
		t.Fatalf("must not learn reasoning-off when ReasoningOff was not sent")
	}
	if !LearnDroppedParam("p1", "m1", "Unsupported value: 'none' is not supported", &SentParams{ReasoningOff: true}) {
		t.Fatalf("expected reasoning-off learned when sent")
	}
	if !IsParamDropped("p1", "m1", ParamReasoningOff) {
		t.Fatalf("expected ParamReasoningOff dropped")
	}
	// 重复学习应返回 false 避免无限重试。
	if LearnDroppedParam("p1", "m1", "Unsupported value: 'none' is not supported", &SentParams{ReasoningOff: true}) {
		t.Fatalf("duplicate drop should return false")
	}

	cases := []struct {
		err  string
		want DroppedParam
	}{
		{"Your organization must be verified to generate reasoning summaries.", ParamReasoningSummary},
		{"Unknown parameter: 'prompt_cache_key'", ParamCacheKey},
		{"include value reasoning.encrypted_content is not supported", ParamIncludeEncrypted},
		{"Unsupported value: 'temperature' does not support 0.7 with this model", ParamSampling},
	}
	for _, tc := range cases {
		if !LearnDroppedParam("p2", "m2", tc.err, nil) || !IsParamDropped("p2", "m2", tc.want) {
			t.Fatalf("expected %q learned from %q", tc.want, tc.err)
		}
	}
}

func TestLearnReasoningCompat_LadderAndPadding(t *testing.T) {
	ResetCompatForTest()
	defer ResetCompatForTest()

	// 严格网关报 extra_forbidden -> 直接退到 omit。
	if !LearnReasoningCompat("strict", "m1", `{"type":"extra_forbidden","loc":["body","messages",1,"assistant","reasoning_content"]}`) {
		t.Fatalf("expected direct jump to omit")
	}
	if got := GetReasoningReplay("strict", "m1"); got != ReasoningReplayOmit {
		t.Fatalf("got %q, want omit", got)
	}

	// 梯子逐步降级: replay -> handled -> omit。
	if !LearnReasoningCompat("relay", "m2", "messages.1.content.0.thinking.signature: Field required") {
		t.Fatalf("expected step down to handled")
	}
	if got := GetReasoningReplay("relay", "m2"); got != ReasoningReplayHandled {
		t.Fatalf("got %q, want handled", got)
	}
	if !LearnReasoningCompat("relay", "m2", "maximum length 0") {
		t.Fatalf("expected step down to omit")
	}
	if got := GetReasoningReplay("relay", "m2"); got != ReasoningReplayOmit {
		t.Fatalf("got %q, want omit", got)
	}

	// DeepSeek 报 must be passed back -> 学会补空串。
	if !LearnReasoningPadding("ds", "deepseek-reasoner", "The reasoning_content in the thinking mode must be passed back to the API.") {
		t.Fatalf("expected reasoning padding learned")
	}
	if !PadsMissingReasoning("ds", "deepseek-reasoner") {
		t.Fatalf("expected PadsMissingReasoning true")
	}
}

func TestThinkTagSplitter_ChunkBoundariesAndMidTextIgnored(t *testing.T) {
	sp := NewThinkTagSplitter()
	chunks := []string{"  \n<thi", "nk>plan A", " + plan B</thi", "nk>\n\nFinal ", "answer <think>literal</think>"}
	var think, text strings.Builder
	for _, ch := range chunks {
		for _, seg := range sp.Push(ch) {
			if seg.Thinking {
				think.WriteString(seg.Text)
			} else {
				text.WriteString(seg.Text)
			}
		}
	}
	for _, seg := range sp.End() {
		if seg.Thinking {
			think.WriteString(seg.Text)
		} else {
			text.WriteString(seg.Text)
		}
	}
	if think.String() != "plan A + plan B" {
		t.Fatalf("thinking = %q, want %q", think.String(), "plan A + plan B")
	}
	if text.String() != "Final answer <think>literal</think>" {
		t.Fatalf("text = %q, want %q", text.String(), "Final answer <think>literal</think>")
	}

	// 正文中间的 <think> 不得切为思考。
	sp2 := NewThinkTagSplitter()
	var midThink, midText strings.Builder
	for _, seg := range append(sp2.Push("We discuss <think>tags</think> here."), sp2.End()...) {
		if seg.Thinking {
			midThink.WriteString(seg.Text)
		} else {
			midText.WriteString(seg.Text)
		}
	}
	if midThink.Len() != 0 || midText.String() != "We discuss <think>tags</think> here." {
		t.Fatalf("mid-text <think> misclassified: think=%q text=%q", midThink.String(), midText.String())
	}
}

func TestContentUnmarshalJSON_EncryptedContentOnly(t *testing.T) {
	raw := []byte(`{"type":"thinking","signature":"rs_std","encryptedContent":"enc_standard"}`)
	var c Content
	if err := json.Unmarshal(raw, &c); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if c.EncryptedContent != "enc_standard" || c.Signature != "rs_std" {
		t.Fatalf("expected standard encryptedContent mapped to EncryptedContent, got %+v", c)
	}
	sanitized := SanitizeHistory([]Message{
		{Role: RoleUser, Content: []Content{{Type: "text", Text: "hi"}}},
		{Role: RoleAssistant, Content: []Content{c, {Type: "text", Text: "ok"}}},
	})
	if len(sanitized) != 2 || len(sanitized[1].Content) != 2 || sanitized[1].Content[0].EncryptedContent != "enc_standard" {
		t.Fatalf("expected encrypted thinking block to survive SanitizeHistory, got %+v", sanitized)
	}

	// 旧版 Electron 键名 "encrypted" 不再兼容映射。
	legacyRaw := []byte(`{"type":"thinking","signature":"rs_legacy","encrypted":"enc_from_electron"}`)
	var legacy Content
	if err := json.Unmarshal(legacyRaw, &legacy); err != nil {
		t.Fatalf("Unmarshal legacy: %v", err)
	}
	if legacy.EncryptedContent != "" {
		t.Fatalf("expected legacy encrypted key to be ignored, got %+v", legacy)
	}
}
