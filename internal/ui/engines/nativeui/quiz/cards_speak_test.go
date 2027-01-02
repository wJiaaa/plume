// cards_speak_test.go 校验单词卡片外置发音按钮的可见性、点击防翻卡、播放态切换、切卡/卸载自动停播与明暗多主题排版。
package quiz

import (
	"image"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

type recordedSpeakCall struct {
	itemID string
	text   string
	kind   SpeakKind
}

func sampleExamDeck() Deck {
	d, _ := NewDeck("考研英语高频词 · 第一组", []Card{
		{
			Front:       "undermine",
			Sub:         "/ˌʌndəˈmaɪn/",
			Class:       "v.",
			Back:        "逐渐削弱；暗中破坏",
			Example:     "Overreliance on machines may undermine children's creativity.",
			Translation: "过度依赖机器可能会削弱孩子们的创造力。",
		},
		{
			Front:       "inevitable",
			Sub:         "/ɪnˈevɪtəbl/",
			Class:       "adj.",
			Back:        "不可避免的；必然发生的",
			Example:     "Technological change is inevitable in modern society.",
			Translation: "技术变革在现代社会是不可避免的。",
		},
	})
	return d
}

func diffCardPixels(a, b *image.RGBA) int {
	rect := a.Bounds().Intersect(b.Bounds())
	diffs := 0
	for y := rect.Min.Y; y < rect.Max.Y; y++ {
		for x := rect.Min.X; x < rect.Max.X; x++ {
			if a.RGBAAt(x, y) != b.RGBAAt(x, y) {
				diffs++
			}
		}
	}
	return diffs
}

func cloneCardRGBA(src *image.RGBA) *image.RGBA {
	cp := image.NewRGBA(src.Bounds())
	copy(cp.Pix, src.Pix)
	return cp
}

func assertCardCleanReactive(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("出现未追踪读取 Untracked: %v", u)
	}
	if w := tt.OwnedWrites(); len(w) > 0 {
		t.Fatalf("出现非法构建体写入 OwnedWrites: %v", w)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("出现静态 Effect StaticEffects: %v", se)
	}
}

type deckProgressHolder struct {
	val DeckProgress
	rev *ui.Signal[int]
}

func (h *deckProgressHolder) Get() DeckProgress {
	_ = h.rev.Get()
	return h.val
}

func (h *deckProgressHolder) Peek() DeckProgress {
	return h.val
}

func (h *deckProgressHolder) Set(p DeckProgress) {
	h.val = p
	h.rev.Set(h.rev.Peek() + 1)
}

func mountSpeechDeck(
	t *testing.T,
	pal theme.Palette,
	width, height float32,
	deck Deck,
	speech *DeckSpeech,
	speechPrefix string,
) (*ui.Tester, *deckProgressHolder) {
	t.Helper()
	prog := &deckProgressHolder{rev: ui.NewSignal(0)}
	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(pal))
		ui.Column().Style(s.Width(s.Fill), s.Padding(16), s.Background(pal.Shell)).Children(func() {
			DeckView(DeckSpec{
				Key:          "fc-test",
				Deck:         func() Deck { return deck },
				Progress:     prog.Get,
				SetProgress:  prog.Set,
				Interactive:  func() bool { return true },
				Speech:       speech,
				SpeechPrefix: speechPrefix,
			})
		})
	}, width, height)
	t.Cleanup(tt.Close)
	tt.Frame()
	return tt, prog
}

func TestDeckSpeechVisibilityAndHotToggle(t *testing.T) {
	pal := theme.Compute(false, s.RGB(51, 156, 255), 0.5)
	pal.Reduced = true
	deck := sampleExamDeck()

	// 1. Speech == nil 时单词卡完全纯净无任何播放按钮。
	ttNil, progNil := mountSpeechDeck(t, pal, 640, 520, deck, nil, "")
	if _, ok := ttNil.Find("Pronounce word"); ok {
		t.Fatal("未注入 Speech 时正面不应渲染播放按钮")
	}
	progNil.Set(DeckProgress{Flipped: true})
	ttNil.Frame()
	if _, ok := ttNil.Find("Pronounce word"); ok {
		t.Fatal("未注入 Speech 时背面不应渲染单词播放按钮")
	}
	if _, ok := ttNil.Find("Pronounce example"); ok {
		t.Fatal("未注入 Speech 时背面不应渲染例句播放按钮")
	}
	assertCardCleanReactive(t, ttNil)

	// 2. 插件热启停时响应式显现与隐藏播放按钮。
	enabled := ui.NewSignal(false)
	sp := &DeckSpeech{
		Enabled:  enabled.Get,
		ActiveID: func() string { return "" },
	}
	tt, prog := mountSpeechDeck(t, pal, 640, 520, deck, sp, "fc:hot:")
	if _, ok := tt.Find("Pronounce word"); ok {
		t.Fatal("外置语音插件未启用时正面不应出现播放按钮")
	}
	enabled.Set(true)
	tt.Frame()
	if _, ok := tt.Find("Pronounce word"); !ok {
		t.Fatal("外置语音插件热启用后正面应立即出现单词播放按钮")
	}
	prog.Set(DeckProgress{Flipped: true})
	tt.Frame()
	if _, ok := tt.Find("Pronounce word"); !ok {
		t.Fatal("背面应渲染单词播放按钮")
	}
	if _, ok := tt.Find("Pronounce example"); !ok {
		t.Fatal("背面应渲染例句播放按钮")
	}
	enabled.Set(false)
	tt.Frame()
	if _, ok := tt.Find("Pronounce word"); ok {
		t.Fatal("外置语音插件停用后背面单词播放按钮应立即隐藏")
	}
	if _, ok := tt.Find("Pronounce example"); ok {
		t.Fatal("外置语音插件停用后背面例句播放按钮应立即隐藏")
	}
	assertCardCleanReactive(t, tt)
}

func TestDeckSpeechClickNeverFlipsCard(t *testing.T) {
	pal := theme.Compute(false, s.RGB(51, 156, 255), 0.5)
	pal.Reduced = true
	deck := sampleExamDeck()

	var calls []recordedSpeakCall
	active := ui.NewSignal("")
	sp := &DeckSpeech{
		Enabled:  func() bool { return true },
		ActiveID: active.Get,
		Toggle: func(itemID, text string, kind SpeakKind) {
			calls = append(calls, recordedSpeakCall{itemID: itemID, text: text, kind: kind})
			if active.Peek() == itemID {
				active.Set("")
			} else {
				active.Set(itemID)
			}
		},
	}
	tt, prog := mountSpeechDeck(t, pal, 640, 520, deck, sp, "fc:flip:")

	// 1. 点击正面播放按钮（按坐标点击按钮中心）：触发单词发音，绝对不翻卡！
	frontBtnRect, ok := tt.Find("Pronounce word")
	if !ok {
		t.Fatal("正面应找到 Pronounce word 按钮")
	}
	tt.ClickAt(ui.Point{X: frontBtnRect.X + frontBtnRect.W/2, Y: frontBtnRect.Y + frontBtnRect.H/2})
	tt.Frame()
	if prog.Peek().Flipped {
		t.Fatal("点击正面播放按钮误触发了翻卡")
	}
	if len(calls) != 1 || calls[0].itemID != "fc:flip:0:w" || calls[0].text != "undermine" || calls[0].kind != SpeakWord {
		t.Fatalf("正面播放参数异常: %+v", calls)
	}
	if _, ok := tt.Find("Stop speaking"); !ok {
		t.Fatal("播放态下正面播放按钮标签应切换为 Stop speaking")
	}

	// 2. 再次点击同一正在播放的按钮：停止播放，仍然不翻卡！
	tt.ClickAt(ui.Point{X: frontBtnRect.X + frontBtnRect.W/2, Y: frontBtnRect.Y + frontBtnRect.H/2})
	tt.Frame()
	if prog.Peek().Flipped {
		t.Fatal("再次点击停止播放按钮误触发了翻卡")
	}
	if active.Peek() != "" || len(calls) != 2 {
		t.Fatalf("再次点击应触发停止，active=%q calls=%+v", active.Peek(), calls)
	}

	// 3. 点击正面单词文本区域：应正常穿透翻到背面！
	wordRect, ok := tt.Find("undermine")
	if !ok {
		t.Fatal("正面应找到单词文本 undermine")
	}
	tt.ClickAt(ui.Point{X: wordRect.X + wordRect.W/2, Y: wordRect.Y + wordRect.H/2})
	tt.Frame()
	if !prog.Peek().Flipped {
		t.Fatal("点击正面单词文本应正常翻到背面")
	}
	if len(calls) != 2 {
		t.Fatalf("点击正面单词文本翻卡不应误触发朗读，calls=%+v", calls)
	}

	// 4. 背面点击单词播放按钮：触发单词发音，绝对不翻回正面！
	backWordBtn, ok := tt.Find("Pronounce word")
	if !ok {
		t.Fatal("背面应找到 Pronounce word 按钮")
	}
	tt.ClickAt(ui.Point{X: backWordBtn.X + backWordBtn.W/2, Y: backWordBtn.Y + backWordBtn.H/2})
	tt.Frame()
	if !prog.Peek().Flipped {
		t.Fatal("点击背面单词播放按钮误触发了翻回正面")
	}
	if len(calls) != 3 || calls[2].itemID != "fc:flip:0:w" || calls[2].kind != SpeakWord {
		t.Fatalf("背面单词播放参数异常: %+v", calls)
	}

	// 5. 背面点击例句播放按钮：无缝切换为例句发音，绝对不翻回正面！
	exBtn, ok := tt.Find("Pronounce example")
	if !ok {
		t.Fatal("背面应找到 Pronounce example 按钮")
	}
	tt.ClickAt(ui.Point{X: exBtn.X + exBtn.W/2, Y: exBtn.Y + exBtn.H/2})
	tt.Frame()
	if !prog.Peek().Flipped {
		t.Fatal("点击背面例句播放按钮误触发了翻回正面")
	}
	if len(calls) != 4 || calls[3].itemID != "fc:flip:0:e" || calls[3].kind != SpeakExample || !strings.Contains(calls[3].text, "Overreliance on machines") {
		t.Fatalf("背面例句播放参数异常: %+v", calls)
	}

	// 6. 点击背面释义文本区域：应正常翻回正面！
	meaningRect, ok := tt.Find("v. 逐渐削弱；暗中破坏")
	if !ok {
		// 词性与释义分片在 RichText 时按释义查找。
		meaningRect, ok = tt.Find("逐渐削弱；暗中破坏")
	}
	if !ok {
		t.Fatalf("背面应找到释义文本，texts=%q", tt.Texts())
	}
	tt.ClickAt(ui.Point{X: meaningRect.X + meaningRect.W/2, Y: meaningRect.Y + meaningRect.H/2})
	tt.Frame()
	if prog.Peek().Flipped {
		t.Fatal("点击背面释义文本应正常翻回正面")
	}
	assertCardCleanReactive(t, tt)
}

func TestDeckSpeechNextCardAndUnmountStopOnlyOwnPrefix(t *testing.T) {
	pal := theme.Compute(false, s.RGB(51, 156, 255), 0.5)
	pal.Reduced = true
	deck := sampleExamDeck()

	active := ui.NewSignal("seq:9")
	var stoppedPrefixes []string
	sp := &DeckSpeech{
		Enabled:    func() bool { return true },
		ActiveID:   active.Get,
		StopPrefix: func(prefix string) { stoppedPrefixes = append(stoppedPrefixes, prefix) },
	}
	tt, _ := mountSpeechDeck(t, pal, 640, 520, deck, sp, "fc:own:")

	// 1. 当前播放的是其他回复（seq:9），切到下一张卡绝不应误停！
	if err := tt.Click("I know it"); err != nil {
		t.Fatalf("点击认识按钮失败: %v", err)
	}
	tt.Frame()
	if len(stoppedPrefixes) != 0 {
		t.Fatalf("切卡不应误停无关朗读，got=%v", stoppedPrefixes)
	}

	// 2. 当前播放属于本卡片组（fc:own:1:w），再切卡（进入小结）应精确停止本组前缀。
	active.Set("fc:own:1:w")
	tt.Frame()
	if err := tt.Click("Don't know"); err != nil {
		t.Fatalf("点击不认识按钮失败: %v", err)
	}
	tt.Frame()
	if len(stoppedPrefixes) != 1 || stoppedPrefixes[0] != "fc:own:" {
		t.Fatalf("切卡应停止本卡片组前缀 fc:own:，got=%v", stoppedPrefixes)
	}

	// 3. 卸载组件时若本组正在播，OnCleanup 应自动停止。
	tt.Close()
	if len(stoppedPrefixes) != 2 || stoppedPrefixes[1] != "fc:own:" {
		t.Fatalf("卸载时应触发本卡片组停止，got=%v", stoppedPrefixes)
	}
}

func TestDeckSpeechMultiThemeMotionAndNoOverlap(t *testing.T) {
	deck := sampleExamDeck()
	themes := []struct {
		name   string
		dark   bool
		accent s.Color
	}{
		{"light-blue", false, s.RGB(51, 156, 255)},
		{"dark-blue", true, s.RGB(51, 156, 255)},
		{"light-warm", false, s.RGB(234, 88, 12)},
		{"dark-emerald", true, s.RGB(16, 185, 129)},
	}
	for _, tc := range themes {
		t.Run(tc.name, func(t *testing.T) {
			pal := theme.Compute(tc.dark, tc.accent, 0.5)
			active := ui.NewSignal("")
			sp := &DeckSpeech{
				Enabled:  func() bool { return true },
				ActiveID: active.Get,
			}
			tt, prog := mountSpeechDeck(t, pal, 640, 520, deck, sp, "fc:theme:")
			prog.Set(DeckProgress{Flipped: true})
			tt.Advance(500 * time.Millisecond)
			tt.Frame()

			idleImg := cloneCardRGBA(tt.Image())
			wordBtn, okW := tt.Find("Pronounce word")
			exBtn, okE := tt.Find("Pronounce example")
			if !okW || !okE {
				t.Fatalf("%s 背面缺失播放按钮: word=%v example=%v", tc.name, okW, okE)
			}
			if wordBtn.W < 24 || exBtn.W < 24 {
				t.Fatalf("%s 播放按钮尺寸异常: word=%+v example=%+v", tc.name, wordBtn, exBtn)
			}
			// 两个按钮右边缘应对齐在同一垂直列。
			if dx := (wordBtn.X + wordBtn.W) - (exBtn.X + exBtn.W); dx < -1.5 || dx > 1.5 {
				t.Fatalf("%s 背面单词与例句播放按钮右边缘未对齐: word=%+v example=%+v", tc.name, wordBtn, exBtn)
			}
			// 例句播放按钮不能与例句高亮词相交遮挡。
			if exText, ok := tt.Find("Overreliance on machines may undermine children's creativity."); ok {
				if exText.X+exText.W > exBtn.X+1 {
					t.Fatalf("%s 例句文本与播放按钮重叠: text=%+v btn=%+v", tc.name, exText, exBtn)
				}
			}

			// 激活例句播放态并推进动效帧：确认按钮高亮与声波动效真实产生像素变化。
			active.Set("fc:theme:0:e")
			tt.Frame()
			tt.Advance(220 * time.Millisecond)
			tt.Frame()
			playingImg := cloneCardRGBA(tt.Image())
			if diffCardPixels(idleImg, playingImg) == 0 {
				t.Fatalf("%s 播放态与静息态像素完全一致，未产生视觉反馈", tc.name)
			}
			assertCardCleanReactive(t, tt)
		})
	}
}
