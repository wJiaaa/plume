// pasted_text_test.go 验证大段纯文本粘贴阈值判定、统计标签格式化与已发送消息正文提取契约。
package kit

import (
	"strings"
	"testing"

	"plume/internal/core/llm"
	"plume/internal/infra/locales"
)

func TestShouldFoldPastedTextThresholds(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want bool
	}{
		{name: "empty", raw: "", want: false},
		{name: "whitespace-many-lines", raw: strings.Repeat("  \n", 15), want: false},
		{name: "nine-lines-short", raw: strings.Repeat("line\n", 8) + "line", want: false},
		{name: "ten-lines-lf", raw: strings.Repeat("line\n", 9) + "line", want: true},
		{name: "ten-lines-crlf", raw: strings.Repeat("line\r\n", 9) + "line", want: true},
		{name: "single-line-399-cjk", raw: strings.Repeat("字", SmartPasteMinChars-1), want: false},
		{name: "single-line-400-cjk", raw: strings.Repeat("字", SmartPasteMinChars), want: true},
	}
	for _, tc := range cases {
		if got := ShouldFoldPastedText(tc.raw); got != tc.want {
			t.Errorf("%s: ShouldFoldPastedText=%v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestPastedTextLabelAndStatsFormatting(t *testing.T) {
	zh := locales.In("zh-Hans")
	en := locales.In("en")

	multi := strings.Repeat("row\n", 11) + "row"
	if got := PastedTextLabel(multi, 1, zh); got != "粘贴文本 · 12 行" {
		t.Fatalf("zh multi idx=1 label=%q", got)
	}
	if got := PastedTextLabel(multi, 2, zh); got != "粘贴文本 2 · 12 行" {
		t.Fatalf("zh multi idx=2 label=%q", got)
	}
	if got := PastedTextLabel(multi, 1, en); got != "Pasted text · 12 lines" {
		t.Fatalf("en multi idx=1 label=%q", got)
	}
	if got := PastedTextLabel(multi, 2, en); got != "Pasted text 2 · 12 lines" {
		t.Fatalf("en multi idx=2 label=%q", got)
	}

	single := strings.Repeat("a", 450)
	if got := PastedTextLabel(single, 1, zh); got != "粘贴文本 · 450 字" {
		t.Fatalf("zh single idx=1 label=%q", got)
	}
	if got := PastedTextLabel(single, 2, en); got != "Pasted text 2 · 450 chars" {
		t.Fatalf("en single idx=2 label=%q", got)
	}

	smallStats := FormatPastedTextStatsLine("a\nb", zh)
	if !strings.Contains(smallStats, "2 行") || !strings.Contains(smallStats, "3 B") {
		t.Fatalf("small stats=%q", smallStats)
	}
	largeStats := FormatPastedTextStatsLine(strings.Repeat("x", 2048), en)
	if !strings.Contains(largeStats, "2.0 KB") {
		t.Fatalf("large stats=%q", largeStats)
	}
}

func TestResolveSentAttachmentsExtractsPastedTextBodies(t *testing.T) {
	body1 := "part1\n```go\nfmt.Println(1)\n```\nend1"
	body2 := "second pasted block\nline 2"
	rawMsg := strings.Join([]string{
		"> quoted line",
		"````text\n// 附件：pasted-1.txt\n" + body1 + "\n````",
		"```text\n// 附件：pasted-2.txt\n" + body2 + "\n```",
		"```text\n// 附件：main.go (at \"/ws/main.go\")\npackage main\n```",
		"请看 【粘贴文本 · 5 行】 和 【粘贴文本 2 · 2 行】",
	}, "\n\n")
	refs := []llm.FileAttachment{
		{Name: "pasted-1.txt", Label: "粘贴文本 · 5 行", Kind: string(AttachmentKindText), MediaType: "text/plain"},
		{Name: "pasted-2.txt", Kind: string(AttachmentKindText), MediaType: "text/plain"},
		{Name: "main.go", Label: "main.go", Path: "/ws/main.go", Kind: string(AttachmentKindText)},
	}
	files := ResolveSentAttachments(nil, refs, rawMsg, locales.In("zh-Hans"))
	if len(files) != 3 {
		t.Fatalf("expected 3 files, got %d", len(files))
	}
	if files[0].TextBody != body1 || files[0].Label != "粘贴文本 · 5 行" {
		t.Fatalf("pasted-1 mismatch: %+v", files[0])
	}
	if files[1].TextBody != body2 || files[1].Label != "粘贴文本 2 · 2 行" {
		t.Fatalf("pasted-2 mismatch: %+v", files[1])
	}
	if files[2].TextBody != "" || files[2].Path != "/ws/main.go" {
		t.Fatalf("disk file should not populate pasted TextBody: %+v", files[2])
	}
}
