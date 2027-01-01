// chat_markdown_search_test.go 验证会话内查找扫描在短回复 ExtDollarMath、行内公式占位与自定义块排除上与渲染视图严格对齐。
package markdown

import (
	"strings"
	"testing"

	statetranscript "plume/internal/app/state/interaction/transcript"
)

func TestScanSessionMessagesForFindAlignsMathAndCustomBlocks(t *testing.T) {
	replySrc := strings.Join([]string{
		"Formula $needle + x$ then needle.",
		"",
		"```mermaid",
		"graph TD; needle --> end",
		"```",
		"",
		"```ui",
		`{"title":"needle"}`,
		"```",
		"",
		"```choices",
		"needle choice",
		"```",
		"",
		"```go",
		"const needle = 1",
		"```",
	}, "\n")

	userSrc := "Question $needle$ and needle\n```choices\nneedle in bubble\n```"

	msgs := []*statetranscript.ChatMessage{
		{Id: 1, Mine: true, Text: userSrc, Done: true},
		{Id: 2, Mine: false, Text: replySrc, Done: true},
	}

	hits := ScanSessionMessagesForFind(FindScanSpec{
		Messages: msgs,
		Query:    "needle",
	})

	// 用户气泡：段落正文 1 处（忽略 $needle$）+ choices 气泡按普通代码块展示 1 处 = 2 处；
	// 短回复（无 SettledReplyDoc）：段落正文 1 处（启用 ExtDollarMath 忽略 $needle$）+ go 代码块 1 处（排除 mermaid/ui/choices）= 2 处。
	if len(hits) != 4 {
		t.Fatalf("期望 4 处命中（用户 2 + 回复 2），实际 %d: %+v", len(hits), hits)
	}
	if hits[0].MsgID != 1 || hits[0].OccInBlock != 0 || hits[1].MsgID != 1 || hits[1].OccInBlock != 0 {
		t.Fatalf("用户气泡命中对齐异常：%+v", hits[:2])
	}
	if hits[2].MsgID != 2 || hits[2].OccInBlock != 0 || hits[3].MsgID != 2 || hits[3].OccInBlock != 0 {
		t.Fatalf("短回复命中对齐异常（应启用 ExtDollarMath 且排除 mermaid/ui/choices）：%+v", hits[2:])
	}
}
