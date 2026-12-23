// stream_pace_fence_test.go 验证 StreamPace 增量代码围栏状态机与全量扫描的逐字节等价性。
package anim

import (
	"strings"
	"testing"
	"time"
)

func referenceInUnclosedCodeFence(prefix string) bool {
	open := false
	lineStart := 0
	for i := 0; i <= len(prefix); i++ {
		if i == len(prefix) || prefix[i] == '\n' {
			line := prefix[lineStart:i]
			j := 0
			for j < len(line) && (line[j] == ' ' || line[j] == '\t') {
				j++
			}
			if len(line)-j >= 3 && line[j] == '`' && line[j+1] == '`' && line[j+2] == '`' {
				open = !open
			}
			lineStart = i + 1
		}
	}
	return open
}

func TestStreamPaceIncrementalCodeFenceMatchesFullScan(t *testing.T) {
	sample := strings.Join([]string{
		"Intro paragraph with inline ``` not at start",
		"  ``not a fence```",
		"\t```go",
		"func main() {",
		"    // nested `tick` and ``two``",
		"}",
		"  ```",
		"Between blocks 中文说明",
		"```python",
		"print('hello')",
		"```",
		"  ```unclosed",
		"tail line without newline",
	}, "\n")

	for _, step := range []int{1, 2, 3, 5, 7, 13, 32} {
		var sp StreamPace
		for pos := 0; pos <= len(sample); pos += step {
			got := sp.inUnclosedCodeFenceIncremental(sample, pos)
			want := referenceInUnclosedCodeFence(sample[:pos])
			if got != want {
				t.Fatalf("step=%d pos=%d (%q): got=%v want=%v", step, pos, sample[max(0, pos-12):pos], got, want)
			}
		}
		if got, want := sp.inUnclosedCodeFenceIncremental(sample, len(sample)), referenceInUnclosedCodeFence(sample); got != want {
			t.Fatalf("step=%d final: got=%v want=%v", step, got, want)
		}
	}

	// 验证缩短重置（如流重建）后仍能回到精确状态。
	var sp StreamPace
	_ = sp.inUnclosedCodeFenceIncremental(sample, len(sample))
	if got, want := sp.inUnclosedCodeFenceIncremental(sample, 10), referenceInUnclosedCodeFence(sample[:10]); got != want {
		t.Fatalf("缩短重置后围栏状态不一致：got=%v want=%v", got, want)
	}

	// 验证含代码块长文本经 AdvanceReplyPrefixFor 逐片推进至收尾全量放出且单调递增。
	var pace *StreamPace
	now := time.Unix(1_700_000_000, 0)
	prev := 0
	for pos := 1; pos <= len(sample); pos += 5 {
		now = now.Add(8 * time.Millisecond)
		shown, _ := AdvanceReplyPrefixFor(&pace, sample[:pos], false, now, false, "letter", 110)
		if shown < prev {
			t.Fatalf("流式前缀倒退：pos=%d prev=%d shown=%d", pos, prev, shown)
		}
		prev = shown
	}
	shownDone, _ := AdvanceReplyPrefixFor(&pace, sample, true, now.Add(5*time.Second), false, "letter", 110)
	if shownDone != len(sample) || pace != nil {
		t.Fatalf("收尾后应放完全文并释放 pace：shown=%d/%d pace=%v", shownDone, len(sample), pace)
	}
}
