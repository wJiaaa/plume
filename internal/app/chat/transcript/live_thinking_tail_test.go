// live_thinking_tail_test.go 验证思考尾窗零分配裁剪与流式正文常数时间 FNV 采样的语义等价性。
package transcript

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func referenceLiveThinkingTail(text string, keepRunes, stepRunes int) (string, int) {
	runes := []rune(text)
	if len(runes) <= keepRunes {
		return text, 0
	}
	cut := min(len(runes)-keepRunes, ((len(runes)-keepRunes+stepRunes-1)/stepRunes)*stepRunes)
	for i := cut; i < min(len(runes), cut+200); i++ {
		if runes[i] == '\n' {
			cut = i + 1
			break
		}
	}
	return string(runes[cut:]), cut
}

func TestLiveThinkingTailMatchesRuneSliceSemantics(t *testing.T) {
	cases := []struct {
		name      string
		text      string
		keepRunes int
		stepRunes int
	}{
		{
			name:      "short ascii",
			text:      "short thought",
			keepRunes: 100,
			stepRunes: 20,
		},
		{
			name:      "long ascii with newlines",
			text:      strings.Repeat("Checking streaming invariant across modules.\n", 80),
			keepRunes: 500,
			stepRunes: 100,
		},
		{
			name:      "long ascii without newlines",
			text:      strings.Repeat("abcdefghij", 120),
			keepRunes: 500,
			stepRunes: 100,
		},
		{
			name:      "mixed cjk emoji and ascii with newlines",
			text:      strings.Repeat("分析流式渲染管线🚀与内存分配效率：step=123。\n", 60),
			keepRunes: 300,
			stepRunes: 80,
		},
		{
			name:      "mixed cjk emoji without newlines",
			text:      strings.Repeat("中文思考💡abc", 100),
			keepRunes: 250,
			stepRunes: 50,
		},
		{
			name:      "newline just beyond 200 runes after cut",
			text:      strings.Repeat("文", 600) + "\n" + strings.Repeat("尾", 300),
			keepRunes: 500,
			stepRunes: 50,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			wantTail, wantOm := referenceLiveThinkingTail(tc.text, tc.keepRunes, tc.stepRunes)
			gotTail, gotOm := liveThinkingTail(tc.text, tc.keepRunes, tc.stepRunes)
			if gotTail != wantTail || gotOm != wantOm {
				t.Fatalf("liveThinkingTail 不一致：got=(len=%d,om=%d) want=(len=%d,om=%d)", len(gotTail), gotOm, len(wantTail), wantOm)
			}
			gotTail2, gotOm2 := liveThinkingTailWithCount(tc.text, utf8.RuneCountInString(tc.text), tc.keepRunes, tc.stepRunes)
			if gotTail2 != wantTail || gotOm2 != wantOm {
				t.Fatalf("liveThinkingTailWithCount 不一致：got=(len=%d,om=%d) want=(len=%d,om=%d)", len(gotTail2), gotOm2, len(wantTail), wantOm)
			}
		})
	}
}

func TestFnvMixStreamTextDetectsEdits(t *testing.T) {
	base := strings.Repeat("streaming output content ", 20)
	hBase := fnvMixStreamText(0, base)
	if fnvMixStreamText(0, base+"!") == hBase {
		t.Fatal("追加尾字符后哈希必须变化")
	}
	if fnvMixStreamText(0, "X"+base[1:]) == hBase {
		t.Fatal("替换首字符后哈希必须变化")
	}
	if fnvMixStreamText(0, base[:len(base)-1]+"X") == hBase {
		t.Fatal("替换尾字符后哈希必须变化")
	}
	mid := len(base) / 2
	if fnvMixStreamText(0, base[:mid]+"Z"+base[mid+1:]) == hBase {
		t.Fatal("替换中段采样点后哈希必须变化")
	}
	if fnvMixStreamText(0, "short") == fnvMixStreamText(0, "shorT") {
		t.Fatal("短文本变更后哈希必须变化")
	}
}
