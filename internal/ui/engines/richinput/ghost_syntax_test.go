package richinput

import (
	"testing"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/richtext"

	"plume/internal/ui/tokens/theme"
)

func TestGhostSuggestionDisplayAndTabAccept(t *testing.T) {
	pal := ui.NewSignal(theme.Compute(false, theme.AccentBlue, 0.5))
	st := &State{}
	val := ui.NewSignal("")
	var ed ui.Element

	tt := ui.NewTester(func() {
		View(st, val, pal, Options{
			Key:             "ghost-test",
			Placeholder:     func() string { return "默认占位" },
			GhostSuggestion: func() string { return "运行测试并汇报差异" },
			GhostHint:       func() string { return "Tab 填入" },
			Ref:             &ed,
			AutoFocus:       true,
			PadTop:          12,
			PadLeft:         16,
			PadRight:        16,
			PadBottom:       12,
		})
	}, 600, 200)
	tt.Frame()

	if !tt.HasText("运行测试并汇报差异") || !tt.HasText("Tab 填入") {
		t.Fatalf("expected ghost suggestion and Tab badge in %q", tt.Texts())
	}

	// 按 Tab 一键填入幽灵建议
	tt.Key(0, ui.KeyTab)
	tt.Frame()

	if got := val.Peek(); got != "运行测试并汇报差异" {
		t.Fatalf("after Tab val=%q, want %q", got, "运行测试并汇报差异")
	}
	if tt.HasText("Tab 填入") {
		t.Fatalf("ghost hint should disappear once filled, texts=%q", tt.Texts())
	}
	assertCleanReactive(t, tt)
}

func TestActiveMarkdownSyntaxHintPreservesChineseIME(t *testing.T) {
	st := &State{}
	val := "## 标题内容\n\n包含 **中文加粗** 与 `code`"
	st.SetMarkdown(val, &val)

	// 光标位于第 0 段标题内
	st.SetCaret(2)
	if hint := ActiveMarkdownSyntaxHint(st.EnsureDoc()); hint != "##" {
		t.Fatalf("heading caret hint = %q, want %q", hint, "##")
	}

	// 光标移到加粗词内，应提示 **text**，且不修改原文档任何字符
	plain := st.PlainText()
	boldIdx := 0
	for i, r := range []rune(plain) {
		if r == '中' {
			boldIdx = i + 1
			break
		}
	}
	st.SetCaret(boldIdx)
	if hint := ActiveMarkdownSyntaxHint(st.EnsureDoc()); hint != "**text**" {
		t.Fatalf("bold caret hint = %q, want %q", hint, "**text**")
	}
	if st.Markdown() != val {
		t.Fatalf("syntax hint must never mutate document: got %q want %q", st.Markdown(), val)
	}

	// 验证多行代码块各行均通过原生 CodeInfo 提示语言标记。
	codeVal := "```go\nx := 1\ny := 2\n```"
	st.SetMarkdown(codeVal, &codeVal)
	st.SetCaret(len([]rune("x := 1\ny")))
	if hint := ActiveMarkdownSyntaxHint(st.EnsureDoc()); hint != "```go" {
		t.Fatalf("code block line 2 caret hint = %q, want %q", hint, "```go")
	}

	// 验证行内未转换标记字节扫描不越界、保 UTF-8 边界
	spans := FindMarkdownSyntaxByteRanges("## **中文** `x`")
	if len(spans) < 4 {
		t.Fatalf("expected markdown syntax token spans, got %+v", spans)
	}
}

func TestGhostSuggestionHiddenAndTabIgnoredDuringIMEComposition(t *testing.T) {
	// L3-10: IME 组字（preedit）期间必须隐藏幽灵提示且忽略 Tab 接受建议
	pal := ui.NewSignal(theme.Compute(false, theme.AccentBlue, 0.5))
	st := &State{}
	val := ui.NewSignal("")
	var ed ui.Element

	tt := ui.NewTester(func() {
		View(st, val, pal, Options{
			Key:             "ghost-ime-test",
			Placeholder:     func() string { return "默认占位" },
			GhostSuggestion: func() string { return "后续建议内容" },
			GhostHint:       func() string { return "Tab 填入" },
			Ref:             &ed,
			AutoFocus:       true,
			PadTop:          12,
			PadLeft:         16,
			PadRight:        16,
			PadBottom:       12,
		})
	}, 600, 200)
	tt.Frame()
	if !tt.HasText("后续建议内容") {
		t.Fatalf("expected ghost suggestion before IME compose, got %q", tt.Texts())
	}

	// 进入中文拼音 IME 预编辑态
	tt.Compose("zhongwen", 8)
	tt.Frame()
	if tt.HasText("后续建议内容") || tt.HasText("Tab 填入") {
		t.Fatalf("ghost suggestion must hide during IME composition, got %q", tt.Texts())
	}

	// 组字期间按 Tab 不得吞掉输入并填入建议
	tt.Key(0, ui.KeyTab)
	tt.Frame()
	if got := val.Peek(); got != "" {
		t.Fatalf("Tab during IME composition must not accept ghost suggestion, got val=%q", got)
	}

	// 退出预编辑态后幽灵提示恢复可见
	tt.Compose("", 0)
	tt.Frame()
	if !tt.HasText("后续建议内容") {
		t.Fatalf("ghost suggestion should reappear after IME composition ends, got %q", tt.Texts())
	}
	assertCleanReactive(t, tt)
}

func TestNonEmptyDocIMECompositionDetectionKeyYieldAndNoGap(t *testing.T) {
	// P0 Bug #020B 核心防回归：非空文档输入 `/` 后进入 IME 组合态 `tt.Compose("plan", 4)`：
	// 1) st.Composing()==true 且 st.PreeditText()=="plan" 且触发 OnComposeChange；
	// 2) `/` 与 `plan` 之间不被施加胶囊 Padding 拆分（无 `/ plan` 假空格裂隙）；
	// 3) 组合态下按 Enter/Tab/↑/↓/Esc 100% 礼让 IME（0 次触发 OnKey/OnSubmit，不破坏文档）；
	// 4) 上屏定稿 `"plan"` 后恢复非组合态、文档为 `"/plan"` 且无裂隙渲染命令胶囊。
	pal := ui.NewSignal(theme.Compute(false, theme.AccentBlue, 0.5))
	st := &State{}
	val := ui.NewSignal("")
	var ed ui.Element
	onKeyCalls, onSubmitCalls := 0, 0
	var composeEvents []string

	tt := ui.NewTester(func() {
		View(st, val, pal, Options{
			Key:         "ime-slash-test",
			Placeholder: func() string { return "消息" },
			Ref:         &ed,
			AutoFocus:   true,
			PadTop:      12,
			PadLeft:     16,
			PadRight:    16,
			PadBottom:   12,
			TokenMatcher: func(paraIndex int, _ richtext.ParagraphStyle, text string) []TokenSpan {
				if paraIndex == 0 && len(text) > 1 && text[0] == '/' {
					return []TokenSpan{{StartByte: 0, EndByte: len(text), Kind: TokenCommand}}
				}
				return nil
			},
			OnComposeChange: func(preedit string) {
				composeEvents = append(composeEvents, preedit)
			},
			OnKey: func(ui.Key, ui.Modifiers) bool {
				onKeyCalls++
				return true
			},
			OnSubmit: func(bool) {
				onSubmitCalls++
			},
		})
	}, 600, 200)
	tt.Frame()

	// 先在文档中输入 `/`（非空文档 len=1），再进入中文 IME 拼音组合态 `"plan"`。
	tt.Type("/")
	tt.Frame()
	if got := st.PlainText(); got != "/" {
		t.Fatalf("expected plain text \"/\", got %q", got)
	}

	tt.Compose("plan", 4)
	tt.Frame()
	if !st.Composing() || st.PreeditText() != "plan" {
		t.Fatalf("非空文档 IME 组合态应实时感知：composing=%v preedit=%q", st.Composing(), st.PreeditText())
	}
	if len(composeEvents) == 0 || composeEvents[len(composeEvents)-1] != "plan" {
		t.Fatalf("OnComposeChange 应收到 \"plan\"，got %v", composeEvents)
	}

	// 验证 styleEditorSpans 在组合态下不会给 `/` 施加 Padding(0, 2) 撑出假空格。
	styled := styleEditorSpans(
		nil,
		st.EnsureDoc(),
		st,
		pal.Peek(),
		pal.Peek(),
		false,
		"monospace",
		func(paraIndex int, _ richtext.ParagraphStyle, text string) []TokenSpan {
			if paraIndex == 0 && text == "/plan" {
				return []TokenSpan{{StartByte: 0, EndByte: 5, Kind: TokenCommand}}
			}
			return nil
		},
		0,
		richtext.ParagraphStyle{},
		[]ui.Span{{Text: "/"}, {Text: "plan"}},
	)
	for _, sp := range styled {
		rs := style.Resolve(sp.Style)
		if pad := rs.Padding(); pad.Left > 0 || pad.Right > 0 {
			t.Fatalf("非空文档 IME 组合态 span %q 不应带水平 Padding，got pad=%+v", sp.Text, pad)
		}
		if rs.Background().A != 0 {
			t.Fatalf("非空文档 IME 组合态 span %q 不应拆成胶囊背景，got bg=%+v", sp.Text, rs.Background())
		}
	}

	// 组合态下按 Enter / Tab / ↑ / ↓ / Esc 必须 100% 礼让，0 误触发 OnKey 或 OnSubmit。
	for _, k := range []ui.Key{ui.KeyEnter, ui.KeyTab, ui.KeyUp, ui.KeyDown, ui.KeyEscape} {
		tt.Key(0, k)
		tt.Frame()
	}
	tt.Key(ui.Cmd, ui.KeyEnter)
	tt.Frame()
	if onKeyCalls != 0 || onSubmitCalls != 0 {
		t.Fatalf("IME 组合态按导航/确认键不得触发 OnKey(%d) 或 OnSubmit(%d)", onKeyCalls, onSubmitCalls)
	}
	if got := st.PlainText(); got != "/" {
		t.Fatalf("IME 组合态按键不应污染或换行文档，got %q", got)
	}

	// 上屏定稿 `"plan"`：恢复非组合态，文档为 `"/plan"`，且定稿后命令胶囊正常高亮。
	tt.Compose("", 0)
	tt.Type("plan")
	tt.Frame()
	if st.Composing() || st.PreeditText() != "" {
		t.Fatalf("上屏后应退出 IME 组合态：composing=%v preedit=%q", st.Composing(), st.PreeditText())
	}
	if got := st.PlainText(); got != "/plan" {
		t.Fatalf("上屏后文本应为 \"/plan\"，got %q", got)
	}
	committedSpans := styleEditorSpans(
		nil,
		st.EnsureDoc(),
		st,
		pal.Peek(),
		pal.Peek(),
		false,
		"monospace",
		func(paraIndex int, _ richtext.ParagraphStyle, text string) []TokenSpan {
			if paraIndex == 0 && text == "/plan" {
				return []TokenSpan{{StartByte: 0, EndByte: 5, Kind: TokenCommand}}
			}
			return nil
		},
		0,
		richtext.ParagraphStyle{},
		[]ui.Span{{Text: "/plan"}},
	)
	if len(committedSpans) != 1 || style.Resolve(committedSpans[0].Style).TextColor() != pal.Peek().Accent {
		t.Fatalf("上屏定稿后的 /plan 应正常渲染主题色胶囊，got %+v", committedSpans)
	}
	assertCleanReactive(t, tt)
}

func TestDetectParagraphIMEComposeWithSelectionAndStalePostGuard(t *testing.T) {
	st := &State{}
	val := "hello long selected text"
	st.SetMarkdown(val, &val)
	doc := st.EnsureDoc()
	// 选中 "long selected text" 后启动 IME 输入短预编辑 "ni"：展示串短于原段，仍应精准检出 preedit="ni"。
	doc.SetSelection(6, len(val))
	preedit, start, end, inPara := detectParagraphIMECompose(doc, 0, "hello ni")
	if !inPara || preedit != "ni" || start != 6 || end != 8 {
		t.Fatalf("带选区起拼应检出 preedit=\"ni\" [6,8)，got inPara=%v preedit=%q [%d,%d)", inPara, preedit, start, end)
	}

	// 验证 imeGen 单调守卫：同步 InputCompose 更新后，旧 gen 不得倒退覆盖新预编辑态。
	st.setIMEPreedit("")
	oldGen := st.imeGen
	st.setIMEPreedit("zhong")
	if st.imeGen == oldGen || !st.Composing() || st.PreeditText() != "zhong" {
		t.Fatalf("setIMEPreedit 应递增 imeGen 并置位组合态: gen=%d composing=%v preedit=%q", st.imeGen, st.Composing(), st.PreeditText())
	}
}
