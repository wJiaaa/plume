package markdown

import (
	"bytes"
	"encoding/json"
	"image/png"
	"slices"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	statetranscript "plume/internal/app/state/interaction/transcript"
	"plume/internal/core/session"
	uimd "plume/internal/ui/engines/markdown"
	"plume/internal/ui/engines/nativeui"
	"plume/internal/ui/tokens/theme"
)

const quizReply = "先做两题：\n\n```ui\n" + `<Quiz title="函数小测" name="q">
  <Question prompt="下面的代码输出什么？\n\n~~~js\nconsole.log(typeof null)\n~~~" options={["null","object"]} answer="object" explain="历史原因，得到 object。" />
  <Question prompt="$\\sin(\\pi/2)$ 等于几？" options={["零","壹"]} answer="壹" />
</Quiz>` + "\n```\n\n做完告诉我。"

type blockHarness struct {
	sent []string
	*ui.Tester
	app        *state.App
	image      []byte
	text       string
	saves      int
	panelTitle string
	panelID    string
	panelBuild func()
}

func mountBlockReply(t *testing.T, reply string, later ...*statetranscript.ChatMessage) *blockHarness {
	t.Helper()
	return mountBlockView(t, &state.SessionView{}, reply, later...)
}

func mountBlockView(t *testing.T, view *state.SessionView, reply string, later ...*statetranscript.ChatMessage) *blockHarness {
	t.Helper()
	h := &blockHarness{}
	view.Id, view.Messages = "sess", append([]*statetranscript.ChatMessage{{Id: 2, Seq: 5, Text: reply, Done: true}}, later...)
	h.app = &state.App{CurrentID: "sess", Sessions: []session.Summary{{ID: "sess"}}, Views: map[string]*state.SessionView{"sess": view}}
	h.app.Host.WriteClipboardImage = func(raw []byte) error { h.image = raw; return nil }
	h.app.Host.WriteClipboardText = func(text string) { h.text = text }
	host := &Host{Deps: Deps{
		SaveNativeUIState: func(string, string, json.RawMessage) { h.saves++ },
		SendNativeUIMessage: func(_, _, shown, sent string, _ uint64) bool {
			h.sent = append(h.sent, shown+"|"+sent)
			return true
		},
		OpenBlockInPanel: func(_, id, title string, build func()) {
			h.panelID, h.panelTitle, h.panelBuild = id, title, build
		},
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

// menu 在内容上点右键并选一项；item 为空时只返回菜单文字。
func (h *blockHarness) menu(t *testing.T, on, item string) []string {
	t.Helper()
	if err := h.RightClick(on); err != nil {
		t.Fatalf("右键 %q 失败：%v", on, err)
	}
	h.Advance(300 * time.Millisecond)
	h.Frame()
	items := h.Texts()
	if item == "" {
		h.Key(0, ui.KeyEscape)
	} else if err := h.Click(item); err != nil {
		t.Fatalf("选择 %q 失败：%v，菜单=%q", item, err, items)
	}
	h.Advance(300 * time.Millisecond)
	h.Frame()
	return items
}

// 正文里的智能界面不带任何悬停按钮，上方也不留空白；操作都在右键菜单里。
func TestInlineBlockHasNoFloatingButtons(t *testing.T) {
	h := mountBlockReply(t, quizReply)
	title, ok := h.Find("函数小测")
	lead, ok2 := h.Find("先做两题：")
	if !ok || !ok2 {
		t.Fatalf("内容没有画出来：%q", h.Texts())
	}
	h.MoveTo(ui.Point{X: title.X + 40, Y: title.Y + 60})
	h.Advance(600 * time.Millisecond)
	h.Frame()
	for _, label := range []string{"复制图片", "在侧栏打开", "更多"} {
		if _, found := h.AccessByRole(ui.RoleButton, label); found {
			t.Fatalf("悬停后不应出现按钮 %q", label)
		}
	}
	if gap := title.Y - (lead.Y + lead.H); gap > 30 {
		t.Fatalf("标题与上一段正文相距 %.0f，不应再预留按钮的位置", gap)
	}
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
	h.menu(t, "函数小测", "复制图片")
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
	h.menu(t, "函数小测", "复制文字")
	if !strings.Contains(h.text, "- [x] B. object") {
		t.Fatalf("复制的文字应带上作答：%q", h.text)
	}
}

func TestInlineBlockStartOverOnlyAfterTouched(t *testing.T) {
	h := mountBlockReply(t, quizReply)
	if items := h.menu(t, "函数小测", ""); !slices.Contains(items, "复制图片") || slices.Contains(items, "重新开始") {
		t.Fatalf("右键菜单应能复制图片，没有操作过时不应出现「重新开始」：%q", items)
	}
	h.click(t, "object")
	h.menu(t, "函数小测", "重新开始")
	if h.HasText("历史原因，得到 object。") {
		t.Fatalf("重新开始后应清空作答：%q", h.Texts())
	}
}

func TestInlineBlockSharesProgressWithPanel(t *testing.T) {
	h := mountBlockReply(t, quizReply)
	h.click(t, "object")
	h.menu(t, "函数小测", "在侧栏打开")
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

// 写错的内容在重写好之前一直留着，写好后在原位置换成新的；两处共用同一份作答。
func TestInlineBlockKeepsDraftUntilRedrawnInPlace(t *testing.T) {
	broken := strings.Replace(strings.Replace(quizReply, `answer="object"`, `answer="string"`, 1), "函数小测", "旧版小测", 1)
	redrawn := &statetranscript.ChatMessage{Id: 3, Seq: 6, Text: quizReply, Done: true}
	cases := []struct {
		name  string
		reply string
		later []*statetranscript.ChatMessage
		title string
	}{
		{"已重写", broken, []*statetranscript.ChatMessage{redrawn}, "函数小测"},
		{"正在重写", broken, []*statetranscript.ChatMessage{{Id: 3, Seq: -1, Text: quizReply[:strings.Index(quizReply, "</Quiz>")]}}, "旧版小测"},
		{"没有重写", broken, []*statetranscript.ChatMessage{{Id: 3, Seq: 6, Text: "好的", Done: true}}, "旧版小测"},
		{"重写到一半停下", broken, []*statetranscript.ChatMessage{{Id: 3, Seq: 6, Text: "```ui\n<Quiz title=\"", Done: true, Stopped: true}}, "旧版小测"},
		{"用户已发下一句", broken, []*statetranscript.ChatMessage{{Id: 3, Seq: 6, Mine: true, Done: true}, redrawn}, "旧版小测"},
		{"没有写错", strings.Replace(quizReply, "函数小测", "旧版小测", 1), []*statetranscript.ChatMessage{redrawn}, "旧版小测"},
	}
	for _, tc := range cases {
		h := mountBlockReply(t, tc.reply, tc.later...)
		if !h.HasText(tc.title) || !h.HasText("做完告诉我。") {
			t.Errorf("%s：原位置应显示 %q，texts=%q", tc.name, tc.title, h.Texts())
		}
	}
}

func TestInlineBlockSwapsWithoutRebuildingUnchangedParts(t *testing.T) {
	old := "```ui\n<State a={2}/>\n<Slider name=\"a\" label=\"系数\" min={0} max={9}/>\n<Gauge value={3}/>\n<Stat label=\"平方\" value={a*a}/>\n```"
	h := mountBlockReply(t, old)
	if h.HasText("说明") || !h.HasText("平方") {
		t.Fatalf("前置：写错的那一处不显示，其余照常：%q", h.Texts())
	}
	var built []string
	defer nativeui.SetNodeBuildObserverForTest(func(kind, path string) { built = append(built, kind+":"+path) })()
	view := h.app.Views["sess"]
	view.Messages = append(view.Messages, &statetranscript.ChatMessage{
		Id: 3, Seq: 6, Done: true, Text: strings.Replace(old, "<Gauge value={3}/>", "<Text>说明</Text>", 1),
	})
	h.app.ViewSignal("sess", view).BumpMessages()
	h.Advance(400 * time.Millisecond)
	h.Frame()
	if !h.HasText("说明") {
		t.Fatalf("重写好的内容应出现在原位置：%q", h.Texts())
	}
	for _, b := range built {
		if !strings.HasPrefix(b, "text:") {
			t.Errorf("没有改动的部分不应重建：%v", built)
			break
		}
	}
	if view.NativeUI.Live["seq:6:idx:1"] == nil {
		t.Fatal("换成重写稿后，作答与参数应记在重写稿名下")
	}
}

func TestStripRedrawsHidesOnlyTheCorrection(t *testing.T) {
	broken := &statetranscript.ChatMessage{Id: 1, Done: true, Text: "说明\n\n```ui\n<Text>好</Text>\n```\n\n```ui\n<Gauge value={3}/>\n```"}
	const fixed = "```ui\n<Text>改好了</Text>\n```"
	for _, tc := range []struct {
		name, text, want string
		done             bool
	}{
		{"只重写错的那块", fixed, "", true},
		{"多出来的内容留在原处", fixed + "\n\n补充\n\n" + fixed + "\n\n" + fixed, "补充\n\n" + fixed + "\n\n" + fixed, true},
		{"正在写", "```ui\n<Text>改", "", false},
		{"刚写出围栏开头", "``", "", false},
		{"刚写出围栏名字", "```u", "", false},
		{"别的代码块不受影响", "```go\nx := 1\n```", "```go\nx := 1\n```", true},
	} {
		m := &statetranscript.ChatMessage{Id: 2, Done: tc.done, Text: tc.text}
		if got := strings.TrimSpace(StripRedraws([]*statetranscript.ChatMessage{broken, m}, m, tc.text)); got != tc.want {
			t.Errorf("%s：得到 %q，期望 %q", tc.name, got, tc.want)
		}
	}
	good := &statetranscript.ChatMessage{Id: 1, Done: true, Text: "```ui\n<Text>好</Text>\n```"}
	next := &statetranscript.ChatMessage{Id: 2, Done: true, Text: fixed}
	if got := StripRedraws([]*statetranscript.ChatMessage{good, next}, next, fixed); got != fixed {
		t.Errorf("前面没有写错时，新内容应照常显示：%q", got)
	}
}

// tooManyLines 是循环嵌套后总数超限、本机画不出来的内容。
const tooManyLines = "先看一个李萨如曲线。\n\n```ui\n<Card title=\"李萨如曲线 · Lissajous\">\n<Figure label=\"双向简谐振动合成\">\n<Each items={range(0,300)} as=\"i\"><Each items={range(0,20)} as=\"j\"><Point at={[0,0]}/></Each></Each>\n</Figure>\n<Slider name=\"a\" label=\"水平振动频率\"/>\n<Button do=\"a = 1\">蝴蝶结</Button>\n</Card>\n```"

func TestBrokenBlockOffersRedrawInLatestReplyOnly(t *testing.T) {
	h := mountBlockReply(t, tooManyLines)
	for _, loose := range []string{"李萨如曲线 · Lissajous", "双向简谐振动合成", "水平振动频率", "蝴蝶结"} {
		if h.HasText(loose) {
			t.Errorf("画不出来时不应散落 %q：%q", loose, h.Texts())
		}
	}
	if !h.HasText("先看一个李萨如曲线。") || !h.HasText("这部分没画出来") {
		t.Fatalf("应保留正文并只提示一行：%q", h.Texts())
	}
	h.click(t, "重新画")
	const ask = "刚才那部分没画出来，重新画一下"
	if len(h.sent) != 1 || h.sent[0] != ask+"|"+ask {
		t.Fatalf("应像用户自己说的一样发出一句话：%q", h.sent)
	}

	// 用户的消息进来以后，这已经不是最后一段回复。
	view := h.app.Views["sess"]
	view.Messages = append(view.Messages, &statetranscript.ChatMessage{Id: 3, Seq: 6, Mine: true, Done: true, Text: ask})
	h.app.ViewSignal("sess", view).BumpMessages()
	h.Frame()
	if h.HasText("重新画") || !h.HasText("这部分没画出来") {
		t.Fatalf("后面已经有新消息时应收起按钮：%q", h.Texts())
	}
	assertCleanReactive(t, h.Tester)
}

// 回合还没结束就说明模型正在重写：保持生成中的样子，写好后直接换上，中间不露出失败提示。
func TestBrokenBlockStaysGeneratingWhileTurnRuns(t *testing.T) {
	view := &state.SessionView{Cancel: func() {}}
	h := mountBlockView(t, view, tooManyLines)
	sig := h.app.ViewSignal("sess", view)
	seen := func(step string) {
		t.Helper()
		h.Frame()
		if h.HasText("这部分没画出来") || h.HasText("重新画") || !h.HasText("先看一个李萨如曲线。") {
			t.Fatalf("%s时不应露出失败提示：%q", step, h.Texts())
		}
	}
	seen("刚写完")
	redo := &statetranscript.ChatMessage{Id: 3, Seq: -1, Text: "```ui\n<Card title=\"新画好的曲线\"><Fig"}
	view.Messages = append(view.Messages, redo)
	sig.BumpMessages()
	seen("正在重写")
	redo.Text, redo.Done, redo.Seq = "```ui\n<Card title=\"新画好的曲线\"><Text>画好了</Text></Card>\n```", true, 6
	sig.BumpMessages()
	seen("重写完成")
	view.Cancel = nil
	sig.BumpRunning()
	h.Advance(400 * time.Millisecond)
	seen("回合结束")
	if !h.HasText("新画好的曲线") || !h.HasText("画好了") {
		t.Fatalf("重写稿应出现在原位置：%q", h.Texts())
	}
}

func TestNativeUIBlockFlashcardSpeechBridgeAndPurity(t *testing.T) {
	flashReply := "```ui\n" + `<Flashcards title="考研英语高频词 · 第一组">
  <Flashcard front="undermine" sub="/ˌʌndəˈmaɪn/" pos="v." back="逐渐削弱；暗中破坏" example="Overreliance on machines may undermine children's creativity." translation="过度依赖机器可能会削弱孩子们的创造力。" />
</Flashcards>` + "\n```"

	// 1. 未接入外部语音插件（HasReplySpeech 为 nil）时，单词卡完全纯净不显示任何发音按钮。
	hPlain := mountBlockReply(t, flashReply)
	if _, ok := hPlain.Find("朗读单词"); ok {
		t.Fatal("未挂载外置发音回调时单词卡不应渲染朗读按钮")
	}

	// 2. 接入外部语音插件回调后，正面出现「朗读单词」且点击不翻卡；翻面后出现「朗读单词」与「朗读例句」。
	enabled := ui.NewSignal(true)
	active := ui.NewSignal("")
	var spoken []string
	view := &state.SessionView{
		Id:       "sess-fc",
		Messages: []*statetranscript.ChatMessage{{Id: 2, Seq: 5, Text: flashReply, Done: true}},
	}
	app := &state.App{
		CurrentID: "sess-fc",
		Sessions:  []session.Summary{{ID: "sess-fc"}},
		Views:     map[string]*state.SessionView{"sess-fc": view},
	}
	host := &Host{Deps: Deps{
		HasReplySpeech:          enabled.Get,
		ActiveReplySpeechTarget: func(string) string { return active.Get() },
		SpeakReplyText: func(_, targetID, text, kind string) {
			spoken = append(spoken, kind+"|"+targetID+"|"+text)
			if active.Peek() == targetID {
				active.Set("")
			} else {
				active.Set(targetID)
			}
		},
		StopReplySpeech: func(_, _, _ string) { active.Set("") },
	}}
	pal := theme.Compute(false, s.RGB(51, 156, 255), 0.5)
	pal.Reduced = true
	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(pal))
		opts := OptionsForSession(app, host, pal, "", "sess-fc", 2, KindReply)
		ui.Column().Style(s.Width(760), s.Padding(16)).Children(func() { uimd.View(flashReply, opts).Key("fc-reply") })
	}, 800, 700)
	t.Cleanup(tt.Close)
	tt.SetLocale("zh-Hans")
	tt.Frame()
	tt.Frame()

	btnRect, ok := tt.Find("朗读单词")
	if !ok {
		t.Fatalf("启用语音插件后正面应显示「朗读单词」按钮，texts=%q", tt.Texts())
	}
	tt.ClickAt(ui.Point{X: btnRect.X + btnRect.W/2, Y: btnRect.Y + btnRect.H/2})
	tt.Frame()
	if tt.HasText("逐渐削弱；暗中破坏") {
		t.Fatal("点击单词卡正面播放按钮不应触发翻卡")
	}
	if len(spoken) != 1 || !strings.HasPrefix(spoken[0], "word|fc:") || !strings.HasSuffix(spoken[0], "|undermine") {
		t.Fatalf("正面朗读回调载荷异常: %v", spoken)
	}
	if _, ok := tt.Find("停止朗读"); !ok {
		t.Fatal("播放态下按钮提示应切换为「停止朗读」")
	}

	// 禁用外置语音插件后立即恢复纯净。
	enabled.Set(false)
	tt.Frame()
	if _, ok := tt.Find("停止朗读"); ok {
		t.Fatal("禁用外置语音插件后按钮应立即隐藏")
	}
	if _, ok := tt.Find("朗读单词"); ok {
		t.Fatal("禁用外置语音插件后按钮应立即隐藏")
	}
	assertCleanReactive(t, tt)
}
