package markdown

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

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
			gotDisplay, gotVis := completeStreamTail(tc.in)
			if gotDisplay != tc.wantDisplay || gotVis != tc.wantVisEnd {
				t.Fatalf("completeStreamTail(%q) = (%q, %d), want (%q, %d)",
					tc.in, gotDisplay, gotVis, tc.wantDisplay, tc.wantVisEnd)
			}
		})
	}
}

func TestCompleteTailHeldCodeFadesFromZeroOnRelease(t *testing.T) {
	opts := &Options{
		Theme: &Theme{
			FontSize: 15,
			Text:     ui.RGB(255, 255, 255),
			Code:     ui.RGB(255, 255, 255),
		},
		Reveal: &Reveal{
			Unit:         ByCharacter,
			Fade:         400 * time.Millisecond,
			Phrase:       32 * time.Millisecond,
			Rush:         120 * time.Millisecond,
			Direct:       true,
			CompleteTail: true,
		},
	}

	src := "前缀 "
	var revealed bool
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Box(c).Fill().Background(ui.RGB(0, 0, 0)).Padding(10).Children(func() {
			root := Stream(c.Key("md"), src, opts)
			revealed = Revealed(root)
		})
	}, 420, 80)

	// 等前缀完全淡完。
	tt.Advance(500 * time.Millisecond)

	// 逐字流式输入未闭合行内代码：期间一直暂缓不出现在画面上。
	for _, step := range []string{"`", "chat", ".go"} {
		src += step
		tt.Frame()
		tt.Advance(60 * time.Millisecond)
		if strings.Contains(strings.Join(tt.Texts(), " "), "chat") {
			t.Fatalf("未闭合行内代码 %q 不应提前露出，当前文本=%q", src, tt.Texts())
		}
	}

	// 收口反引号到达瞬间：芯片应立刻出现且刚出生时处于低透明度淡入起点（而非 100% 闪实）。
	src += "`"
	tt.Frame()
	if !strings.Contains(strings.Join(tt.Texts(), " "), "chat.go") {
		t.Fatalf("闭合后应露出行内代码 chat.go，当前文本=%q", tt.Texts())
	}
	if revealed {
		t.Fatal("刚闭合放出的行内代码应处于淡入期（Revealed 应为 false），不应瞬间实色蹦出")
	}

	// 推进穿过 400ms 淡入期后才完全落定。
	tt.Advance(450 * time.Millisecond)
	if !revealed {
		t.Fatal("推进 450ms 后行内代码应完成淡入")
	}
}

func TestCompleteTailNoRawStarsForCJKBold(t *testing.T) {
	opts := &Options{
		Reveal: &Reveal{
			Unit:         ByCharacter,
			Fade:         400 * time.Millisecond,
			Phrase:       32 * time.Millisecond,
			Rush:         120 * time.Millisecond,
			Direct:       true,
			CompleteTail: true,
		},
	}

	full := "这里演示**中文加粗语法**在流式过程中绝不露星号。"
	src := ""
	tt := ui.NewTester(func(c *ui.Context) {
		Stream(c.Key("md"), src, opts)
	}, 420, 120)

	for _, r := range full {
		src += string(r)
		tt.Frame()
		tt.Advance(20 * time.Millisecond)
		joined := strings.Join(tt.Texts(), " ")
		if strings.Contains(joined, "*") {
			t.Fatalf("流式输出到 %q 时泄露了原始星号：texts=%q", src, joined)
		}
	}
}
