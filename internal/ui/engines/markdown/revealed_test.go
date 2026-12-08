package markdown

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// revealChat is a chat's reply streamed, its time stamp shown below it
// once it is done and Revealed.
type revealChat struct {
	text *ui.Signal[string]
	done *ui.Signal[bool]
	md   *ViewElement
}

func newRevealChat(text string, done bool, o *Options, w, h float32) (*revealChat, *ui.Tester) {
	m := &revealChat{text: ui.NewSignal(text), done: ui.NewSignal(done)}
	tt := ui.NewTester(func() {
		ui.Column().Children(func() {
			m.md = Stream(m.text, m.done, o)
			ui.Show(func() bool { return m.done.Get() && m.md.Revealed().Get() }, func() { ui.Text("12:04") })
		})
	}, w, h)
	return m, tt
}

func (m *revealChat) revealed() bool { return m.md.Revealed().Peek() }
func (m *revealChat) st() *viewState { return m.md.st }

// shows returns the text of the reply the view shows, without the time.
func shows(tt *ui.Tester) string {
	return strings.TrimSuffix(strings.Join(tt.Texts(), ""), "12:04")
}

// TestRevealedChat streams a reply in bursts, as a model's come, and
// checks that its time shows only once all of the reply shows and has
// faded in, after the stream is done, on frames the view asks for.
func TestRevealedChat(t *testing.T) {
	const fade = 300 * time.Millisecond
	src := strings.Repeat("Some words of a reply, and **more** of them. ", 12) + "\n\n- an item\n- another"
	m, tt := newRevealChat("", false, &Options{}, 600, 800)
	for i := 0; i < len(src); {
		i = min(i+40, len(src))
		m.text.Set(src[:i])
		tt.Frame()
		if tt.HasText("12:04") {
			t.Fatal("the time shows while the reply streams")
		}
		tt.Advance(16 * time.Millisecond)
	}
	// The last bytes came: the stream is done, with most of it still to show.
	m.done.Set(true)
	tt.Frame()
	if m.revealed() || tt.HasText("12:04") {
		t.Fatalf("revealed as the stream completes, showing %d of %d bytes", len(shows(tt)), len(src))
	}
	whole := ui.NewTester(func() { View(src, nil) }, 600, 800)
	want := strings.Join(whole.Texts(), "")
	var allAt time.Time
	for range 300 {
		// Only the clock moves: the view asks for the frames.
		tt.Advance(10 * time.Millisecond)
		all := shows(tt) == want
		if all && allAt.IsZero() {
			allAt = m.st().c.Now()
		}
		if m.revealed() != (all && !m.st().reveal.Fading()) {
			t.Fatalf("Revealed is %v, with all shown %v and fading %v", m.revealed(), all, m.st().reveal.Fading())
		}
		if m.revealed() {
			break
		}
	}
	if !tt.HasText("12:04") {
		t.Fatalf("the time never showed: %d of %d bytes show", len(shows(tt)), len(want))
	}
	// The last unit faded in before the time showed.
	if d := m.st().c.Now().Sub(allAt); d < fade-20*time.Millisecond || d > fade+50*time.Millisecond {
		t.Errorf("the time showed %v after the whole reply did, want about the fade's %v", d, fade)
	}
	if tt.Timers() > 0 {
		t.Errorf("the view still has %d timers once revealed", tt.Timers())
	}
	assertCleanTester(t, tt)
}

// TestRevealedGrows checks that a Stream revealed turns unrevealed as
// more text comes, and revealed again once that shows.
func TestRevealedGrows(t *testing.T) {
	m, tt := newRevealChat("First words. ", false, &Options{}, 600, 400)
	settle := func(what string) {
		t.Helper()
		for range 100 {
			if m.revealed() {
				return
			}
			tt.Advance(16 * time.Millisecond)
		}
		t.Fatalf("%s: never revealed", what)
	}
	settle("the first words")
	m.text.Set(m.text.Peek() + strings.Repeat("and more words ", 20))
	tt.Frame()
	if m.revealed() {
		t.Fatal("still revealed as more text came")
	}
	settle("more text")
	if got, want := shows(tt), strings.TrimSpace(m.text.Peek()); got != want {
		t.Errorf("revealed, showing %q, want %q", got, want)
	}
	m.done.Set(true)
	tt.Frame()
	if !m.revealed() || !tt.HasText("12:04") {
		t.Error("done with all shown, not revealed")
	}
	assertCleanTester(t, tt)
}

// TestRevealedAtOnce checks text that shows at once: revealed in the
// frame it comes, as is no text.
func TestRevealedAtOnce(t *testing.T) {
	for _, c := range []struct {
		name   string
		text   string
		stream bool
		o      *Options
	}{
		{"empty view", "", false, nil},
		{"empty stream", "", true, nil},
		{"view", sample, false, nil},
		{"view, revealed by word", sample, false, &Options{Reveal: &Reveal{}}},
		{"stream at once", sample, true, &Options{Reveal: &Reveal{Unit: AtOnce}}},
	} {
		m, tt := newRevealChat(c.text, !c.stream, c.o, 600, 800)
		if !m.revealed() {
			t.Errorf("%s: not revealed", c.name)
		}
		assertCleanTester(t, tt)
	}
	// Nor is an edit, which shows at once.
	m, tt := newRevealChat("Some words that come in.", false, &Options{}, 600, 400)
	for range 100 {
		tt.Advance(16 * time.Millisecond)
	}
	m.text.Set("Other words.")
	tt.Frame()
	if !m.revealed() {
		t.Error("an edit: not revealed")
	}
	assertCleanTester(t, tt)
}

// TestRevealedWithoutFade checks that without a fade, by Reveal.Fade or
// the desktop's Reduce Motion, text is revealed once its last word shows.
func TestRevealedWithoutFade(t *testing.T) {
	text := strings.Repeat("word ", 100)
	for _, c := range []struct {
		name   string
		o      *Options
		reduce bool
	}{
		{"negative fade", &Options{Reveal: &Reveal{Fade: -1}}, false},
		{"reduce motion", &Options{}, true},
	} {
		m, tt := newRevealChat("", false, c.o, 600, 800)
		if c.reduce {
			tt.SetPreferences(ui.Preferences{ReduceMotion: true, TextScale: 1})
		}
		m.text.Set(text)
		tt.Frame()
		for range 200 {
			all := shows(tt) == strings.TrimSpace(text)
			if m.revealed() != all {
				t.Fatalf("%s: Revealed is %v with all shown %v", c.name, m.revealed(), all)
			}
			if all {
				break
			}
			tt.Advance(16 * time.Millisecond)
		}
		if !m.revealed() {
			t.Errorf("%s: never revealed", c.name)
		}
		if tt.Timers() > 0 {
			t.Errorf("%s: the view still has %d timers once revealed", c.name, tt.Timers())
		}
		assertCleanTester(t, tt)
	}
}

// TestRevealedBySentence checks that a sentence Stream holds back keeps
// the view unrevealed, without frames, until done turns true.
func TestRevealedBySentence(t *testing.T) {
	m, tt := newRevealChat("A whole sentence. And half of", false, &Options{Reveal: &Reveal{Unit: BySentence, Fade: -1}}, 600, 400)
	tt.Advance(time.Second)
	if m.revealed() {
		t.Error("revealed with a sentence held back")
	}
	if tt.Timers() > 0 {
		t.Errorf("the view keeps %d timers while a sentence waits for its end", tt.Timers())
	}
	m.done.Set(true)
	tt.Frame()
	tt.Advance(time.Second)
	if !m.revealed() || !tt.HasText("12:04") {
		t.Errorf("done: not revealed, showing %q", shows(tt))
	}
	assertCleanTester(t, tt)
}

// TestRevealedOtherElement checks zero/nil ViewElement.Revealed safety.
func TestRevealedOtherElement(t *testing.T) {
	var zero *ViewElement
	if zero.Revealed() != nil {
		t.Errorf("Revealed of nil ViewElement should be nil")
	}
	var empty ViewElement
	if empty.Revealed() != nil {
		t.Errorf("Revealed of zero ViewElement should be nil")
	}
}

// TestFadeNoTailStallOrStepJump 校验淡入末尾不会像 16 级向下截断+三次缓出那样长时间卡在 15/16 后一帧跳亮。
func TestFadeNoTailStallOrStepJump(t *testing.T) {
	const fade = 400 * time.Millisecond
	r := &Reveal{Fade: fade}
	born := time.Unix(1000, 0)
	alphaAt := func(elapsed time.Duration) float32 {
		rs := revealState{Marks: []revealMark{{At: 0, T: born}}}
		f := rs.FadeAt(born.Add(elapsed), false, r)
		if f == nil {
			return 1
		}
		return f(0)
	}

	a260 := alphaAt(260 * time.Millisecond)
	a380 := alphaAt(380 * time.Millisecond)
	if a380 <= a260+0.15 {
		t.Fatalf("淡入尾段出现停滞：260ms=%v 380ms=%v", a260, a380)
	}
	a390 := alphaAt(390 * time.Millisecond)
	a400 := alphaAt(400 * time.Millisecond)
	if jump := a400 - a390; jump > 0.035 {
		t.Fatalf("淡入收尾单步跳变过大（闪烁）：390ms=%v 400ms=%v jump=%v", a390, a400, jump)
	}
}

// TestStreamToViewTailBytesFadeIn 校验 Stream 切到 done 同帧追加末尾字符时，新字符仍打上独立 revealMark 从透明淡入。
func TestStreamToViewTailBytesFadeIn(t *testing.T) {
	const fade = 400 * time.Millisecond
	prefix := "好的！有需要随时说"
	full := prefix + "。"
	m, tt := newRevealChat(prefix, false, &Options{Reveal: &Reveal{
		Unit:    ByCharacter,
		CatchUp: time.Millisecond,
		Fade:    fade,
	}}, 600, 400)
	// 先推进到前缀全部放出且已经淡过 150ms，此时 rs.shown == len(rs.src)。
	tt.Advance(150 * time.Millisecond)

	// 下一帧切到 done 同时追加末尾字符「。」。
	m.text.Set(full)
	m.done.Set(true)
	tt.Advance(20 * time.Millisecond)
	if got := shows(tt); got != full {
		t.Fatalf("切到 done 后末尾字符应已放出：got=%q want=%q", got, full)
	}
	if m.revealed() {
		t.Fatal("切到 done 同帧追加末尾字符后不应立刻 revealed")
	}
	if m.st().fade == nil {
		t.Fatal("追加末尾字符后 fade 函数为空，跳过了淡入")
	}
	tailAlpha := m.st().fade(len(prefix))
	if tailAlpha > 0.15 {
		t.Fatalf("新追加末尾字符应从透明开始淡入，实际 alpha=%v（漏打 revealMark）", tailAlpha)
	}

	// 推进完整淡入时长后应自然完成并停止请求新帧。
	for range 45 {
		tt.Advance(10 * time.Millisecond)
		if m.revealed() {
			break
		}
	}
	if !m.revealed() {
		t.Fatalf("推进 450ms 后仍未 revealed，marks=%d", len(m.st().reveal.Marks))
	}
	if tt.Timers() > 0 {
		t.Errorf("完全淡入后不应保留定时器：%d", tt.Timers())
	}
	assertCleanTester(t, tt)
}
