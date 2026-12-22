// reveal_phrase_rush_test.go 覆盖流式短语窗口合并与收尾加速（Rush）淡入逻辑。
package markdown

import (
	"math"
	"strings"
	"testing"
	"time"
)

func TestRevealPhraseMergesWithinWindow(t *testing.T) {
	t.Run("merges inside phrase window and splits past it", func(t *testing.T) {
		m, tt := newRevealChat("abc", false, &Options{Reveal: &Reveal{
			Unit:    ByCharacter,
			CatchUp: time.Millisecond,
			Fade:    400 * time.Millisecond,
			Phrase:  100 * time.Millisecond,
		}}, 600, 300)
		if got := len(m.st().reveal.Marks); got != 1 {
			t.Fatalf("first burst marks = %d, want 1", got)
		}

		// 40ms < Phrase(100ms)：合并进同一个 mark，前后字节共享同一透明度。
		tt.Advance(40 * time.Millisecond)
		m.text.Set("abcdef")
		tt.Frame()
		if got := len(m.st().reveal.Marks); got != 1 {
			t.Fatalf("within phrase window marks = %d, want 1", got)
		}
		if m.st().fade == nil {
			t.Fatal("fade func is nil while fading")
		}
		if a0, a3 := m.st().fade(0), m.st().fade(3); a0 != a3 {
			t.Fatalf("same phrase bytes should share alpha: off0=%v off3=%v", a0, a3)
		}

		// 累计 100ms >= Phrase(100ms)：新开一个 mark，后到字节更透明。
		tt.Advance(60 * time.Millisecond)
		m.text.Set("abcdefghi")
		tt.Frame()
		if got := len(m.st().reveal.Marks); got != 2 {
			t.Fatalf("past phrase window marks = %d, want 2", got)
		}
		if a0, a6 := m.st().fade(0), m.st().fade(6); !(a0 > a6) {
			t.Fatalf("new phrase should be more transparent: off0=%v off6=%v", a0, a6)
		}
		assertCleanTester(t, tt)
	})

	t.Run("zero phrase keeps per-step marks", func(t *testing.T) {
		m, tt := newRevealChat("abc", false, &Options{Reveal: &Reveal{
			Unit:    ByCharacter,
			CatchUp: time.Millisecond,
			Fade:    400 * time.Millisecond,
		}}, 600, 300)
		tt.Advance(40 * time.Millisecond)
		m.text.Set("abcdef")
		tt.Frame()
		if got := len(m.st().reveal.Marks); got != 2 {
			t.Fatalf("with Phrase=0 marks = %d, want 2", got)
		}
		assertCleanTester(t, tt)
	})
}

func TestRevealRushMathAndCompatibility(t *testing.T) {
	base := time.Unix(2000, 0)
	const fade = 400 * time.Millisecond
	const rush = 120 * time.Millisecond

	endAt := base.Add(320 * time.Millisecond)
	makeState := func() revealState {
		return revealState{
			EndAt: endAt,
			Marks: []revealMark{
				{At: 0, T: base},
				{At: 10, T: base.Add(300 * time.Millisecond)},
			},
		}
	}

	rRush := &Reveal{Fade: fade, Rush: rush}

	rs := makeState()
	f := rs.FadeAt(base.Add(380*time.Millisecond), false, rRush)
	if f == nil {
		t.Fatal("expected active fade at base+380ms")
	}
	if got := f(0); math.Abs(float64(got-0.95)) > 1e-6 {
		t.Errorf("mark0 alpha at +380ms = %v, want 0.95", got)
	}
	if got := f(10); math.Abs(float64(got-0.53)) > 1e-6 {
		t.Errorf("mark1 alpha at +380ms = %v, want 0.53", got)
	}

	rs = makeState()
	f = rs.FadeAt(base.Add(400*time.Millisecond), false, rRush)
	if f == nil {
		t.Fatal("expected mark1 still fading at base+400ms")
	}
	if got := len(rs.Marks); got != 1 || rs.Marks[0].At != 10 {
		t.Fatalf("marks at +400ms = %+v, want only mark1", rs.Marks)
	}
	if got := f(0); got != 1 {
		t.Errorf("expired mark0 alpha = %v, want 1", got)
	}

	rs = makeState()
	if f := rs.FadeAt(base.Add(440*time.Millisecond), false, rRush); f != nil {
		t.Fatalf("expected nil fade at endAt+rush, got alpha=%v", f(10))
	}
	if !rs.EndAt.IsZero() || len(rs.Marks) != 0 {
		t.Fatalf("expected marks and endAt cleared, got marks=%d endAt=%v", len(rs.Marks), rs.EndAt)
	}

	rs = makeState()
	fNoRush := rs.FadeAt(base.Add(440*time.Millisecond), false, &Reveal{Fade: fade})
	if fNoRush == nil {
		t.Fatal("with Rush=0 mark1 should still fade at base+440ms")
	}
	if got := fNoRush(10); math.Abs(float64(got-0.35)) > 1e-6 {
		t.Errorf("with Rush=0 mark1 alpha = %v, want 0.35", got)
	}
}

func TestRevealRushStreamToViewAndResume(t *testing.T) {
	const fade = 400 * time.Millisecond
	const rush = 120 * time.Millisecond
	src := strings.Repeat("Quick brown fox jumps over the lazy dog. ", 6)
	m, tt := newRevealChat("", false, &Options{Reveal: &Reveal{
		Unit:    ByWord,
		CatchUp: 50 * time.Millisecond,
		Fade:    fade,
		Phrase:  100 * time.Millisecond,
		Rush:    rush,
	}}, 600, 600)
	for i := 0; i < len(src); {
		i = min(i+30, len(src))
		m.text.Set(src[:i])
		tt.Frame()
	}
	m.done.Set(true)
	tt.Frame()

	want := strings.TrimSpace(src)
	var allAt time.Time
	if shows(tt) == want {
		allAt = m.st().c.Now()
	}
	for range 200 {
		tt.Frame()
		if shows(tt) == want && allAt.IsZero() {
			allAt = m.st().c.Now()
		}
		if m.revealed() {
			break
		}
	}
	if !m.revealed() {
		t.Fatalf("never revealed with Rush enabled")
	}
	if d := m.st().c.Now().Sub(allAt); d < rush-20*time.Millisecond || d > rush+40*time.Millisecond {
		t.Errorf("rush finished in %v after all text shown, want about %v (not full fade %v)", d, rush, fade)
	}
	if tt.Timers() > 0 {
		t.Errorf("still has %d timers after rush revealed", tt.Timers())
	}
	assertCleanTester(t, tt)

	// 验证在 Rush 期间重新切回 streaming 并追加字节时，endAt 清零，不再沿用旧的收尾加速。
	m2, tt2 := newRevealChat("Hello world", false, &Options{Reveal: &Reveal{
		Unit:    ByCharacter,
		CatchUp: time.Millisecond,
		Fade:    fade,
		Rush:    rush,
	}}, 600, 300)
	m2.done.Set(true)
	tt2.Advance(20 * time.Millisecond)
	if m2.st().reveal.EndAt.IsZero() {
		t.Fatal("expected endAt set once stream finishes with active marks")
	}
	m2.done.Set(false)
	m2.text.Set(m2.text.Peek() + " again!")
	tt2.Advance(30 * time.Millisecond)
	if !m2.st().reveal.EndAt.IsZero() {
		t.Fatalf("expected endAt cleared on resumed streaming, got %v", m2.st().reveal.EndAt)
	}
	assertCleanTester(t, tt2)
}
