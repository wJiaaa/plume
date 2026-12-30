// followup_test.go 验证流式与静态 :followup[…] 剥离的快速路径、CRLF 兼容与代码围栏边界。
package followup

import (
	"strings"
	"testing"
)

func TestStripStreamingFastPathAndFences(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "plain_prose_unchanged",
			in:   "普通正文第一行\n普通正文第二行",
			want: "普通正文第一行\n普通正文第二行",
		},
		{
			name: "short_colon_prefix_unchanged",
			in:   "正文\n\n:f",
			want: "正文\n\n:f",
		},
		{
			name: "partial_followup_prefix_stripped",
			in:   "正文\n\n:fo",
			want: "正文",
		},
		{
			name: "partial_followup_bracket_stripped",
			in:   "正文\n\n:followup[正在写",
			want: "正文",
		},
		{
			name: "complete_followup_stripped_with_crlf",
			in:   "第一行\r\n第二行\r\n\r\n:followup[继续检查]\r\n",
			want: "第一行\n第二行",
		},
		{
			name: "only_followup_line_yields_empty",
			in:   "\n\n:followup[唯一建议]",
			want: "",
		},
		{
			name: "inside_unclosed_backtick_fence_kept",
			in:   "示例：\n```md\n:followup[代码块内",
			want: "示例：\n```md\n:followup[代码块内",
		},
		{
			name: "inside_unclosed_tilde_fence_kept",
			in:   "示例：\n~~~\n:fol",
			want: "示例：\n~~~\n:fol",
		},
		{
			name: "after_closed_fence_stripped",
			in:   "```go\nx := 1\n```\n\n:followup[收尾建议]",
			want: "```go\nx := 1\n```",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := StripStreaming(tc.in); got != tc.want {
				t.Fatalf("StripStreaming(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}

	// 普通长正文快速路径必须保持零分配。
	longText := strings.Repeat("这是一段普通的长正文输出，不包含追问指令。\n", 200)
	allocs := testing.AllocsPerRun(20, func() {
		if got := StripStreaming(longText); got != longText {
			t.Fatalf("unexpected mutation on plain text")
		}
	})
	if allocs != 0 {
		t.Fatalf("普通正文快速路径不应产生堆分配，实际 allocs=%.1f", allocs)
	}
}

func TestExtractAndHide(t *testing.T) {
	raw := "这是主要回答。\n\n:followup[帮我运行全量测试并总结差异]\n"
	stripped, sug, ok := Extract(raw)
	if !ok || sug != "帮我运行全量测试并总结差异" || stripped != "这是主要回答。" {
		t.Fatalf("Extract mismatch: ok=%v sug=%q stripped=%q", ok, sug, stripped)
	}

	// 位于未闭合代码块内的 :followup[...] 不得误判
	inCode := "示例：\n```md\n:followup[不应被吞掉]\n"
	if _, _, ok := Extract(inCode); ok {
		t.Fatal("followup inside unclosed code fence must not match")
	}

	// 流式尚未写完 :followup[ 时提前隐藏不闪现源码
	streaming := "回答结束。\n\n:followup[正在输出"
	if got := StripStreaming(streaming); got != "回答结束。" {
		t.Fatalf("StripStreaming = %q, want %q", got, "回答结束。")
	}
}
