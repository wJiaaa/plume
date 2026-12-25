package markdown

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestInlineTokensCoexistWithMarkdownAndCopy(t *testing.T) {
	var seenTexts []string
	opts := &Options{
		HardBreaks: true,
		InlineTokens: func(text string, docOffset int) []InlineToken {
			seenTexts = append(seenTexts, text)
			var out []InlineToken
			if docOffset == 0 && strings.HasPrefix(text, "/review") {
				out = append(out, InlineToken{Start: 0, End: len("/review"), Color: style.RGB(0, 122, 255)})
			}
			if idx := strings.Index(text, "$demo-skill"); idx >= 0 {
				out = append(out, InlineToken{
					Start:    idx,
					End:      idx + len("$demo-skill"),
					CopyText: "$demo-skill",
					Build: func() {
						ui.Box().Role(ui.RoleButton).Label("$demo-skill").Style(style.Width(72), style.Height(20))
					},
				})
			}
			if idx := strings.Index(text, "@alice"); idx >= 0 {
				out = append(out, InlineToken{
					Start:      idx,
					End:        idx + len("@alice"),
					Color:      style.RGB(0, 122, 255),
					Background: style.RGBA(0, 122, 255, 0.1),
					Radius:     4,
					PadX:       2,
				})
			}
			return out
		},
	}

	src := "> 引用一行\n\n/review 请用 $demo-skill 配合 @alice 检查 **重点** 与 `$demo-skill` 代码\n\n```\n$demo-skill @alice\n```"
	var viewEl *ViewElement
	tt := ui.NewTester(func() {
		viewEl = View(src, opts)
	}, 640, 420)
	tt.Frame()

	if _, ok := tt.AccessByRole(ui.RoleButton, "$demo-skill"); !ok {
		t.Fatalf("Markdown 段落内的自定义内联芯片应挂载为 RoleButton，画面=%q", tt.Texts())
	}
	joined := strings.Join(tt.Texts(), "\n")
	if strings.Contains(joined, "**重点**") || !strings.Contains(joined, "重点") || !strings.Contains(joined, "引用一行") {
		t.Fatalf("带内联芯片的气泡正文应保留 Markdown 引用与加粗排版，画面=%q", tt.Texts())
	}
	// 行内代码与围栏代码块中的 $demo-skill 不得进入 InlineTokens 扫描。
	btnCount := 0
	for _, acc := range tt.AccessAll() {
		if acc.Role == ui.RoleButton && acc.Name == "$demo-skill" {
			btnCount++
		}
	}
	if btnCount != 1 {
		t.Fatalf("仅普通正文里的 $demo-skill 应渲染为芯片，行内代码与围栏代码块不得触发；count=%d", btnCount)
	}
	// 选区纯文本复制应把内联芯片对象还原为 CopyText。
	if viewEl == nil || viewEl.st == nil {
		t.Fatal("未拿到 Markdown 视图状态")
	}
	var targetEl ui.Element
	var targetText string
	for _, note := range viewEl.st.elems {
		if note.row != nil && len(note.row.para.Objects) > 0 {
			targetEl = note.el
			targetText = paraPlainText(&note.row.para)
			break
		}
	}
	if !targetEl.Valid() || targetText == "" {
		t.Fatal("未找到包含内联对象的段落元素")
	}
	copied := viewEl.st.copyText([]ui.SelectedText{{
		Element: targetEl,
		Text:    targetText,
		Start:   0,
		End:     len([]rune(targetText)),
	}})
	if !strings.Contains(copied, "$demo-skill") || !strings.Contains(copied, "@alice") {
		t.Fatalf("复制含内联芯片的 Markdown 段落应还原词元文本，got=%q", copied)
	}
	assertCleanTester(t, tt)
}
