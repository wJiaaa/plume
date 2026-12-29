package markdown

import (
	"bytes"
	"encoding/json"
	"image/png"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/core/session"
	uimd "plume/internal/ui/engines/markdown"
	"plume/internal/ui/tokens/theme"
)

const quizReply = "先做两题：\n\n```ui\n" + `<Quiz title="函数小测" name="q">
  <Question prompt="下面的代码输出什么？\n\n~~~js\nconsole.log(typeof null)\n~~~" options={["null","object"]} answer="object" explain="历史原因，得到 object。" />
  <Question prompt="$\\sin(\\pi/2)$ 等于几？" options={["零","壹"]} answer="壹" />
</Quiz>` + "\n```\n\n做完告诉我。"

type blockHarness struct {
	*ui.Tester
	app        *state.App
	image      []byte
	text       string
	saves      int
	panelTitle string
	panelID    string
	panelBuild func()
}

func mountBlockReply(t *testing.T, reply string, later ...*state.ChatMessage) *blockHarness {
	t.Helper()
	h := &blockHarness{}
	view := &state.SessionView{Id: "sess", Messages: append([]*state.ChatMessage{{Id: 2, Seq: 5, Text: reply, Done: true}}, later...)}
	h.app = &state.App{CurrentID: "sess", Sessions: []session.Summary{{ID: "sess"}}, Views: map[string]*state.SessionView{"sess": view}}
	h.app.Host.WriteClipboardImage = func(raw []byte) error { h.image = raw; return nil }
	h.app.Host.WriteClipboardText = func(text string) { h.text = text }
	host := &Host{
		SaveNativeUIState: func(string, string, json.RawMessage) { h.saves++ },
		OpenBlockInPanel: func(_, id, title string, build func()) {
			h.panelID, h.panelTitle, h.panelBuild = id, title, build
		},
	}
	pal := theme.Compute(false, s.RGB(51, 156, 255), 0.5)
	h.Tester = ui.NewTester(func() {
		theme.Bind(theme.StaticReader(pal))
		opts := OptionsForSession(h.app, host, pal, "", "sess", 2, KindReply)
		ui.Column().Style(s.Width(760), s.Padding(16)).Children(func() { uimd.View(reply, opts).Key("reply") })
	}, 800, 900)
	t.Cleanup(h.Close)
	h.Frame()
	h.Frame()
	return h
}

func (h *blockHarness) click(t *testing.T, label string) {
	t.Helper()
	if err := h.Click(label); err != nil {
		t.Fatalf("点击 %q 失败：%v，texts=%q", label, err, h.Texts())
	}
	h.Advance(300 * time.Millisecond)
	h.Frame()
}

func TestInlineBlockRendersCodeAndFormulaInQuiz(t *testing.T) {
	h := mountBlockReply(t, quizReply)
	for _, txt := range h.Texts() {
		if strings.Contains(txt, "~~~") || strings.Contains(txt, "$") {
			t.Fatalf("题干里的代码和公式应正常显示，而不是露出标记：%q", txt)
		}
	}
	h.click(t, "object")
	h.click(t, "零")
	if !h.HasText("50 分") || h.saves == 0 {
		t.Fatalf("作答后应计分并保存：saves=%d texts=%q", h.saves, h.Texts())
	}
}

func TestInlineBlockCopiesImageAndText(t *testing.T) {
	h := mountBlockReply(t, quizReply)
	h.click(t, "object")
	h.click(t, "复制图片")
	for deadline := time.Now().Add(5 * time.Second); h.image == nil && time.Now().Before(deadline); {
		h.Advance(10 * time.Millisecond)
		h.Frame()
	}
	img, err := png.Decode(bytes.NewReader(h.image))
	if err != nil {
		t.Fatalf("剪贴板里应是一张 PNG：%v", err)
	}
	if b := img.Bounds(); b.Dx() < 1400 || b.Dy() < 400 {
		t.Fatalf("图片应包含完整内容并保持清晰：%v", b)
	}
	h.click(t, "更多")
	h.click(t, "复制文字")
	if !strings.Contains(h.text, "- [x] B. object") {
		t.Fatalf("复制的文字应带上作答：%q", h.text)
	}
}

func TestInlineBlockStartOverOnlyAfterTouched(t *testing.T) {
	h := mountBlockReply(t, quizReply)
	h.click(t, "更多")
	if h.HasText("重新开始") {
		t.Fatal("没有操作过时不应出现「重新开始」")
	}
	h.click(t, "更多")
	h.click(t, "object")
	h.click(t, "更多")
	h.click(t, "重新开始")
	if h.HasText("历史原因，得到 object。") {
		t.Fatalf("重新开始后应清空作答：%q", h.Texts())
	}
}

func TestInlineBlockSharesProgressWithPanel(t *testing.T) {
	h := mountBlockReply(t, quizReply)
	h.click(t, "object")
	h.click(t, "在侧栏打开")
	if h.panelBuild == nil || h.panelTitle != "函数小测" || h.panelID == "" {
		t.Fatalf("应带标题在侧栏打开：id=%q title=%q", h.panelID, h.panelTitle)
	}
	pal := theme.Compute(false, s.RGB(51, 156, 255), 0.5)
	panel := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(pal))
		ui.Column().Style(s.Width(420), s.Padding(16)).Children(h.panelBuild)
	}, 460, 900)
	defer panel.Close()
	panel.Frame()
	if !panel.HasText("历史原因，得到 object。") {
		t.Fatalf("侧栏应带上已有作答：%q", panel.Texts())
	}
	if err := panel.Click("壹"); err != nil {
		t.Fatal(err)
	}
	panel.Frame()
	h.Frame()
	if !panel.HasText("100 分") || !h.HasText("100 分") {
		t.Fatalf("侧栏里的作答应同步回对话：panel=%q chat=%q", panel.Texts(), h.Texts())
	}
}

func TestInlineBlockHidesBrokenDraftOnceRedrawn(t *testing.T) {
	broken := strings.Replace(quizReply, `answer="object"`, `answer="string"`, 1)
	redrawn := &state.ChatMessage{Id: 3, Seq: 6, Text: quizReply, Done: true}
	cases := []struct {
		name   string
		reply  string
		later  []*state.ChatMessage
		hidden bool
	}{
		{"写错且已重画", broken, []*state.ChatMessage{redrawn}, true},
		{"写错且正在重画", broken, []*state.ChatMessage{{Id: 3, Seq: -1}}, true},
		{"写错但没有重画", broken, []*state.ChatMessage{{Id: 3, Seq: 6, Text: "好的", Done: true}}, false},
		{"用户已发下一句", broken, []*state.ChatMessage{{Id: 3, Seq: 6, Mine: true, Done: true}, redrawn}, false},
		{"没有写错", quizReply, []*state.ChatMessage{redrawn}, false},
	}
	for _, tc := range cases {
		h := mountBlockReply(t, tc.reply, tc.later...)
		if got := !h.HasText("函数小测"); got != tc.hidden {
			t.Errorf("%s：隐藏=%v，期望 %v，texts=%q", tc.name, got, tc.hidden, h.Texts())
		}
		if !h.HasText("做完告诉我。") {
			t.Errorf("%s：正文不应受影响：%q", tc.name, h.Texts())
		}
	}
}
