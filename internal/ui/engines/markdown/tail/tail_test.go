package tail

import "testing"

func TestCompleteStreamTail(t *testing.T) {
	cases := []struct {
		name        string
		in          string
		wantDisplay string
		wantVisEnd  int
	}{
		{
			name:        "cjk_unclosed_bold",
			in:          "这是**中文加粗",
			wantDisplay: "这是**中文加粗**",
			wantVisEnd:  len("这是**中文加粗"),
		},
		{
			name:        "cjk_unclosed_bold_trailing_space",
			in:          "这是**中文加粗 ",
			wantDisplay: "这是**中文加粗** ",
			wantVisEnd:  len("这是**中文加粗"),
		},
		{
			name:        "bare_trailing_bold_markers_hidden",
			in:          "这是**",
			wantDisplay: "这是",
			wantVisEnd:  len("这是"),
		},
		{
			name:        "ascii_multiplication_not_italic",
			in:          "面积是 a*b",
			wantDisplay: "面积是 a*b",
			wantVisEnd:  len("面积是 a*b"),
		},
		{
			name:        "unclosed_inline_code_held",
			in:          "查看 `chat.go:42",
			wantDisplay: "查看 ",
			wantVisEnd:  len("查看 "),
		},
		{
			name:        "closed_inline_code_released",
			in:          "查看 `chat.go:42`",
			wantDisplay: "查看 `chat.go:42`",
			wantVisEnd:  len("查看 `chat.go:42`"),
		},
		{
			name:        "unclosed_link_href_held",
			in:          "参考 [流式文档](https://example.com/a",
			wantDisplay: "参考 ",
			wantVisEnd:  len("参考 "),
		},
		{
			name:        "closed_link_released",
			in:          "参考 [流式文档](https://example.com/a)",
			wantDisplay: "参考 [流式文档](https://example.com/a)",
			wantVisEnd:  len("参考 [流式文档](https://example.com/a)"),
		},
		{
			name:        "table_header_held_before_sep",
			in:          "说明：\n\n| 字段 | 含义 |",
			wantDisplay: "说明：\n\n",
			wantVisEnd:  len("说明：\n\n"),
		},
		{
			name:        "table_header_held_while_sep_incomplete",
			in:          "说明：\n\n| 字段 | 含义 |\n| --- | --",
			wantDisplay: "说明：\n\n",
			wantVisEnd:  len("说明：\n\n"),
		},
		{
			name:        "table_released_when_sep_complete",
			in:          "说明：\n\n| 字段 | 含义 |\n| --- | --- |",
			wantDisplay: "说明：\n\n| 字段 | 含义 |\n| --- | --- |",
			wantVisEnd:  len("说明：\n\n| 字段 | 含义 |\n| --- | --- |"),
		},
		{
			name:        "bare_heading_marker_held",
			in:          "段落\n\n### ",
			wantDisplay: "段落\n\n",
			wantVisEnd:  len("段落\n\n"),
		},
		{
			name:        "bare_list_marker_held",
			in:          "段落\n- ",
			wantDisplay: "段落\n",
			wantVisEnd:  len("段落\n"),
		},
		{
			name:        "incomplete_opening_fence_held",
			in:          "示例：\n\n```go",
			wantDisplay: "示例：\n\n",
			wantVisEnd:  len("示例：\n\n"),
		},
		{
			name:        "empty_opening_fence_after_newline_held",
			in:          "示例：\n\n```go\n",
			wantDisplay: "示例：\n\n",
			wantVisEnd:  len("示例：\n\n"),
		},
		{
			name:        "partial_closing_fence_line_held",
			in:          "```go\nfmt.Println(1)\n``",
			wantDisplay: "```go\nfmt.Println(1)",
			wantVisEnd:  len("```go\nfmt.Println(1)"),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotDisplay, gotVis := CompleteStreamTail(tc.in)
			if gotDisplay != tc.wantDisplay || gotVis != tc.wantVisEnd {
				t.Fatalf("CompleteStreamTail(%q) = (%q, %d), want (%q, %d)",
					tc.in, gotDisplay, gotVis, tc.wantDisplay, tc.wantVisEnd)
			}
		})
	}
}
