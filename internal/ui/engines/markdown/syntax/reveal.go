package syntax

import (
	"math"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"
)

// Reveal is how Stream shows text as it comes: rather than in the bursts
// a network delivers, at an even pace that catches up with what came
// within CatchUp, a unit at a time, each fading in, as the chat apps show
// replies.
type Reveal struct {
	// Unit is what shows at a time: a word by default.
	Unit RevealUnit
	// CatchUp is how long text that came waits at most before it shows:
	// 250 ms when zero. Text comes in faster the more there is waiting.
	CatchUp time.Duration
	// Fade is how long text takes to fade in: 300 ms when zero, none when
	// negative, nor when the desktop asks for less motion.
	Fade time.Duration
	// Phrase merges newly revealed text arriving within this window into a
	// single fade group (for example 100 ms), so text emerges phrase by
	// phrase rather than character jitter. Zero disables phrase merging.
	Phrase time.Duration
	// Rush accelerates any remaining fade to complete within this window
	// once a stream finishes and all text has shown (for example 120 ms).
	// Zero leaves Fade duration unchanged.
	Rush time.Duration
	// Direct releases all bytes passed into Stream immediately without running
	// a second CatchUp/carry rate limiter (for callers whose own pacer already
	// schedules release timing), while still driving per-span fade marks.
	Direct bool
	// CompleteTail heals or holds incomplete trailing Markdown syntax while
	// streaming (unclosed emphasis including next to CJK, inline code, links,
	// table headers, bare markers and fences) and defers fade marks until held
	// bytes actually become visible.
	CompleteTail bool
}

// RevealUnit is what Reveal shows at a time.
type RevealUnit uint8

const (
	// ByWord shows a word and the spaces after it at a time. In Chinese
	// and Japanese, written without spaces, each ideograph and kana is a
	// word.
	ByWord RevealUnit = iota
	// ByCharacter shows a character at a time.
	ByCharacter
	// BySentence shows a sentence at a time, once it is complete: up to
	// a period, a question or exclamation mark followed by a space, an
	// ideographic full stop, or the end of a line.
	BySentence
	// ByLine shows a line at a time, once it is complete.
	ByLine
	// ByParagraph shows a paragraph, a block between blank lines, at a
	// time, once it is complete.
	ByParagraph
	// AtOnce shows text as it comes, without pacing.
	AtOnce
)

// DefaultReveal is the Reveal of Stream without Options.Reveal.
var DefaultReveal = Reveal{}

// RevealState is how much of the source a view shows, and since when
// what it shows came in.
type RevealState struct {
	// revealing tells a stream being revealed, or done with text left to
	// reveal.
	revealing    bool
	src          string
	shown        int
	visibleShown int
	heldBack     bool
	carry        float64
	Last         time.Time
	EndAt        time.Time
	Marks        []RevealMark
	fade         time.Duration
}

// RevealMark notes that the source from At on showed at time T.
type RevealMark struct {
	At int
	T  time.Time
}

// Step returns how much of src shows this frame, and whether more is to
// come in.
func (rs *RevealState) Step(src string, streaming bool, r *Reveal) (int, bool) {
	c := ui.Current()
	if r == nil {
		r = &DefaultReveal
	}
	now := c.Now()
	// Text a stream left to reveal still comes in once it is done; other
	// text a finished view is given shows at once, as does an edit.
	// 用新传入的 len(src) 判断是否还有未放出的尾字，避免 Stream 切到 View 同帧追加末尾字符时漏打 revealMark。
	edited := rs.shown > len(src) || !strings.HasPrefix(src, rs.src[:rs.shown])
	pending := rs.revealing && (rs.shown < len(src) || (r.CompleteTail && rs.visibleShown < len(src))) && !edited
	rs.src = src
	if !streaming && !pending || r.Unit == AtOnce || edited {
		rs.shown, rs.visibleShown, rs.heldBack, rs.Last, rs.revealing = len(src), len(src), false, now, streaming
		if edited {
			rs.Marks = rs.Marks[:0]
		}
		if streaming || edited || r.Unit == AtOnce {
			rs.EndAt = time.Time{}
		} else if r.Rush > 0 && rs.EndAt.IsZero() && len(rs.Marks) > 0 {
			rs.EndAt = now
		}
		return rs.shown, false
	}
	rs.revealing = true
	rs.EndAt = time.Time{}
	if r.Direct {
		rs.Last = now
		next := len(src)
		if !r.CompleteTail {
			if next > rs.shown {
				rs.appendMark(now, rs.shown, r, false)
				rs.shown = next
				rs.visibleShown = next
			}
			if !streaming && rs.shown >= len(src) {
				rs.revealing = false
				if r.Rush > 0 && rs.EndAt.IsZero() && len(rs.Marks) > 0 {
					rs.EndAt = now
				}
			}
		} else {
			rs.shown = next
		}
		return rs.shown, false
	}
	target := len(src)
	if streaming && r.Unit != ByWord && r.Unit != ByCharacter {
		// Only complete sentences, lines or paragraphs, while more is
		// coming.
		target = rs.shown
		for i := rs.shown; ; {
			e := unitEnd(src, i, len(src), r.Unit)
			if e < 0 {
				break
			}
			target, i = e, e
		}
	}
	if rs.shown >= target {
		// Nothing to show until more text comes, which builds a frame.
		rs.Last = now
		return rs.shown, false
	}
	dt := now.Sub(rs.Last)
	if rs.Last.IsZero() || dt < 0 || dt > 100*time.Millisecond {
		dt = 16 * time.Millisecond
	}
	rs.Last = now
	catchUp := r.CatchUp
	if catchUp <= 0 {
		catchUp = 250 * time.Millisecond
	}
	backlog := target - rs.shown
	// As many bytes a second as show the backlog within catchUp, and at
	// least a few hundred, so that a trickle does not crawl.
	rate := max(float64(backlog)/catchUp.Seconds(), 240)
	rs.carry += rate * dt.Seconds()
	n := int(rs.carry)
	if n <= 0 {
		return rs.shown, true
	}
	rs.carry -= float64(n)
	next := min(rs.shown+n, target)
	next = snap(src, next, target, r.Unit)
	if next > rs.shown {
		if !r.CompleteTail {
			rs.appendMark(now, rs.shown, r, false)
			rs.visibleShown = next
		}
		rs.shown = next
	}
	if !streaming && rs.shown >= len(src) && !r.CompleteTail {
		rs.revealing = false
		if r.Rush > 0 && rs.EndAt.IsZero() && len(rs.Marks) > 0 {
			rs.EndAt = now
		}
	}
	return rs.shown, rs.shown < len(src)
}

func (rs *RevealState) appendMark(now time.Time, at int, r *Reveal, forceNew bool) {
	if forceNew || r.Phrase <= 0 || len(rs.Marks) == 0 || now.Sub(rs.Marks[len(rs.Marks)-1].T) >= r.Phrase {
		rs.Marks = append(rs.Marks, RevealMark{At: at, T: now})
	}
}

// MarkVisible 在启用 CompleteTail 时按实际露出到页面的源字节终点记录淡入标记，
// 使暂缓隐藏的行内代码、链接或表头在收口现身那一帧从 0 透明度起完整淡入。
func (rs *RevealState) MarkVisible(now time.Time, visibleEnd int, streaming bool, r *Reveal) {
	if r == nil {
		r = &DefaultReveal
	}
	if visibleEnd < rs.visibleShown {
		rs.visibleShown = visibleEnd
	}
	if visibleEnd > rs.visibleShown {
		rs.appendMark(now, rs.visibleShown, r, rs.heldBack)
		rs.visibleShown = visibleEnd
	}
	rs.heldBack = streaming && visibleEnd < rs.shown
	if !streaming && rs.shown >= len(rs.src) && rs.visibleShown >= len(rs.src) {
		rs.revealing = false
		if r.Rush > 0 && rs.EndAt.IsZero() && len(rs.Marks) > 0 {
			rs.EndAt = now
		}
	}
}

// snap moves offset i of src forward to the end of the unit it is in.
func snap(src string, i, target int, u RevealUnit) int {
	switch u {
	case ByWord:
		// Up to a space, or to an ideograph or a kana, each a word: past
		// the one i is at or inside, else up to the next.
		at := i
		for i > 0 && i < len(src) && !utf8.RuneStart(src[i]) {
			i--
		}
		for i < target && src[i] != ' ' && src[i] != '\n' {
			r, n := utf8.DecodeRuneInString(src[i:])
			if standsAloneRune(r) {
				if i <= at {
					i += n
				}
				break
			}
			i += n
		}
		i = min(i, target)
		for i < target && (src[i] == ' ' || src[i] == '\n') {
			i++
		}
	case BySentence, ByLine, ByParagraph:
		if e := unitEnd(src, i, target, u); e >= 0 {
			i = e
		} else {
			i = target
		}
	}
	for i < target && !utf8.RuneStart(src[i]) {
		i++
	}
	return i
}

// unitEnd returns where the first sentence, line or paragraph of src
// ending after i and by limit ends, or -1.
func unitEnd(src string, i, limit int, u RevealUnit) int {
	switch u {
	case ByLine:
		if k := strings.IndexByte(src[i:limit], '\n'); k >= 0 {
			return i + k + 1
		}
	case ByParagraph:
		if k := strings.Index(src[i:limit], "\n\n"); k >= 0 {
			return i + k + 2
		}
	case BySentence:
		for j := i; j < limit; {
			r, n := utf8.DecodeRuneInString(src[j:limit])
			j += n
			switch r {
			case '\n':
				return j
			case '.', '!', '?', '…':
				// Closing quotes and brackets go with it, then a space.
				for j < limit && strings.IndexByte(`"')]*_`, src[j]) >= 0 {
					j++
				}
				if j < limit && (src[j] == ' ' || src[j] == '\n') {
					return j + 1
				}
			case '。', '！', '？':
				return j
			}
		}
	}
	return -1
}

// Fader returns the opacity of text at a source offset as it fades in,
// or nil when nothing fades.
func (rs *RevealState) Fader(r *Reveal) func(src int) float32 {
	c := ui.Current()
	return rs.FadeAt(c.Now(), c.Preferences().ReduceMotion, r)
}

// FadeAt computes per-offset fade opacity at a specific timestamp.
func (rs *RevealState) FadeAt(now time.Time, reduceMotion bool, r *Reveal) func(src int) float32 {
	if r == nil {
		r = &DefaultReveal
	}
	fade := r.Fade
	if fade == 0 {
		fade = 300 * time.Millisecond
	}
	rush := r.Rush
	endAt := rs.EndAt
	// Marks done fading are gone.
	k := 0
	for k < len(rs.Marks) && (fade < 0 || !now.Before(markDoneAt(rs.Marks[k].T, fade, endAt, rush))) {
		k++
	}
	rs.Marks = append(rs.Marks[:0], rs.Marks[k:]...)
	if len(rs.Marks) == 0 || fade < 0 || reduceMotion {
		rs.Marks = rs.Marks[:0]
		rs.EndAt = time.Time{}
		return nil
	}
	rs.fade = fade
	marks := rs.Marks
	return func(src int) float32 {
		if src < marks[0].At {
			return 1
		}
		// The last mark at or before src.
		lo, hi := 0, len(marks)
		for lo < hi {
			m := (lo + hi) / 2
			if marks[m].At <= src {
				lo = m + 1
			} else {
				hi = m
			}
		}
		birth := marks[lo-1].T
		var a float64
		if rush > 0 && !endAt.IsZero() && now.After(endAt) && endAt.Add(rush).Before(birth.Add(fade)) {
			reached := min(max(float64(endAt.Sub(birth))/float64(fade), 0), 1)
			a = reached + (1-reached)*(float64(now.Sub(endAt))/float64(rush))
		} else {
			a = float64(now.Sub(birth)) / float64(fade)
		}
		a = min(max(a, 0), 1)
		// 线性 100 级四舍五入（对齐旧 Plume FadeText）：同批字仍合并为同一 span，
		// 避免三次缓出 + 16 级向下截断在最后 ~40% 时长停滞在 15/16 再终帧跳亮。
		return float32(math.Round(a*100) / 100)
	}
}

// markDoneAt 返回 birth 时刻出现的文本完成淡入的时刻；若流式收尾触发 Rush 且提前于原完成时刻，则提前到 max(endAt, birth)+rush。
func markDoneAt(birth time.Time, fade time.Duration, endAt time.Time, rush time.Duration) time.Time {
	done := birth.Add(fade)
	if rush > 0 && !endAt.IsZero() {
		base := endAt
		if birth.After(base) {
			base = birth
		}
		if rushed := base.Add(rush); rushed.Before(done) {
			done = rushed
		}
	}
	return done
}

// Fading reports whether text still fades in.
func (rs *RevealState) Fading() bool { return len(rs.Marks) > 0 }

// Active reports whether streaming reveal or fading is still in progress.
func (rs *RevealState) Active() bool { return rs.revealing || len(rs.Marks) > 0 }

// SnapTo resets reveal state to fully visible for a static prepared document.
func (rs *RevealState) SnapTo(src string) {
	rs.src, rs.shown, rs.visibleShown, rs.revealing, rs.Marks = src, len(src), len(src), false, rs.Marks[:0]
}

// Revealed reports whether all of the source shows, done fading in.
func (rs *RevealState) Revealed() bool {
	return rs.shown >= len(rs.src) && rs.visibleShown >= len(rs.src) && !rs.Fading()
}

// standsAloneRune 与 mygo/internal/text.StandsAlone 一致：判断中日韩表意文字与假名是否独立成词。
func standsAloneRune(r rune) bool {
	if r < 0x2e80 {
		return false
	}
	switch r {
	case 0x30fc, 0xff70: // ー 及半角片假名长音符
		return true
	}
	isWord := unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_'
	return isWord && (unicode.Is(unicode.Han, r) || unicode.Is(unicode.Hiragana, r) || unicode.Is(unicode.Katakana, r))
}
