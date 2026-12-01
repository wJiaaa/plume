package chat

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

	"plume/internal/ui/design"
)

const (
	// 对齐旧 Plume RunningRow / RunningIndicator / live-rate / StreamTrace 的节奏与口径。
	runningRowStall        = 2 * time.Second
	runningStreamStall     = 4 * time.Second
	runningSilentThreshold = 15 * time.Second
	runningPhraseInterval  = 4200 * time.Millisecond
	runningLongPatience    = 45 * time.Second

	charsPerToken  = 3.5
	liveRateWindow = 4 * time.Second
	liveRateSettle = 1200 * time.Millisecond

	streamTraceWidth     = 36
	streamTraceHeight    = 14
	streamTracePxPerSec  = 9.0
	streamTraceSpan      = 4 * time.Second
	streamTraceBin       = 200 * time.Millisecond
	streamTraceFullChars = 60.0
)

var (
	// 对齐旧 Plume thinking-words.ts：挨着英文技术读数（42s · 12.3k tokens），闲话故意用英文轮换。
	thinkingPhrases = []string{"Thinking", "Mulling", "Turning it over", "Chewing on it", "Working it out", "Pondering"}
	writingPhrases  = []string{"Writing", "Drafting", "Putting it down", "Getting it on paper", "Laying down code"}
	longPhrases     = []string{"Still at it", "This one's stubborn", "Taking its time", "Nearly there", "Wrestling with it"}
)

type rateSample struct {
	at    time.Time
	chars int
}

type textArrival struct {
	at    time.Time
	chars int
}

// formatElapsed 对齐旧 Plume running-line.ts 的 formatElapsed：秒向下取整。
func formatElapsed(d time.Duration) string {
	total := max(0, int(d.Seconds()))
	minutes := total / 60
	if minutes >= 60 {
		return fmt.Sprintf("%dh %dm", minutes/60, minutes%60)
	}
	if minutes > 0 {
		return fmt.Sprintf("%dm %02ds", minutes, total%60)
	}
	return fmt.Sprintf("%ds", total)
}

// formatTokens 对齐旧 Plume 的 formatTokens：812、12.3k、4.1M。
func formatTokens(n int) string {
	switch {
	case n >= 1_000_000_000:
		return fmt.Sprintf("%.1fB", float64(n)/1_000_000_000)
	case n >= 1_000_000:
		return fmt.Sprintf("%.1fM", float64(n)/1_000_000)
	case n >= 1_000:
		return fmt.Sprintf("%.1fk", float64(n)/1_000)
	}
	return fmt.Sprintf("%d", n)
}

// estimateTokens 对齐旧 Plume live-rate.ts：服务商报用量之前按 3.5 字符/token 估算。
func estimateTokens(text string) int {
	return int(math.Round(float64(utf8.RuneCountInString(text)) / charsPerToken))
}

func observeReplyProgress(m *Message, now time.Time) {
	if m.runStartedAt.IsZero() {
		m.runStartedAt = now
	}
	chars := utf8.RuneCountInString(m.Text)
	if m.progressAt.IsZero() {
		m.progressAt = now
		m.progressLen = len(m.Text)
		m.traceChars = chars
	}
	if len(m.Text) != m.progressLen {
		m.progressLen = len(m.Text)
		m.progressAt = now
		if grew := chars - m.traceChars; grew > 0 {
			m.arrivals = appendTextArrival(m.arrivals, now, grew)
		}
		m.traceChars = chars
	}
	if chars > 0 {
		m.rateSamples = pushRateSample(m.rateSamples, now, chars)
		if rateTrustworthy(m.rateSamples) {
			m.liveRate = rateFrom(m.rateSamples)
		}
	}
}

func appendTextArrival(arrivals []textArrival, now time.Time, chars int) []textArrival {
	cutoff := now.Add(-(streamTraceSpan + streamTraceBin))
	kept := arrivals[:0]
	for _, a := range arrivals {
		if !a.at.Before(cutoff) {
			kept = append(kept, a)
		}
	}
	return append(kept, textArrival{at: now, chars: chars})
}

// pushRateSample 对齐旧 Plume live-rate.ts：维护 4 秒滑动窗口并剪掉开头静止段。
func pushRateSample(samples []rateSample, at time.Time, chars int) []rateSample {
	if n := len(samples); n > 0 {
		last := samples[n-1]
		if chars < last.chars {
			return []rateSample{{at: at, chars: chars}}
		}
		if !at.After(last.at) {
			samples[n-1] = rateSample{at: at, chars: chars}
			return trimIdleRateHead(samples)
		}
	}
	next := append(samples, rateSample{at: at, chars: chars})
	cutoff := at.Add(-liveRateWindow)
	firstInside := len(next)
	for i, s := range next {
		if !s.at.Before(cutoff) {
			firstInside = i
			break
		}
	}
	if len(next)-firstInside >= 2 {
		next = compactRateSamples(next[firstInside:])
	} else if len(next) > 2 {
		next = compactRateSamples(next[len(next)-2:])
	}
	return trimIdleRateHead(next)
}

func trimIdleRateHead(samples []rateSample) []rateSample {
	head := 0
	for head+1 < len(samples) && samples[head+1].chars == samples[head].chars {
		head++
	}
	if limit := len(samples) - 2; head > limit {
		head = limit
	}
	if head <= 0 {
		return samples
	}
	return compactRateSamples(samples[head:])
}

func compactRateSamples(samples []rateSample) []rateSample {
	out := make([]rateSample, len(samples))
	copy(out, samples)
	return out
}

func rateFrom(samples []rateSample) float64 {
	if len(samples) < 2 {
		return 0
	}
	first, last := samples[0], samples[len(samples)-1]
	seconds := last.at.Sub(first.at).Seconds()
	if seconds <= 0 {
		return 0
	}
	chars := last.chars - first.chars
	if chars <= 0 {
		return 0
	}
	return float64(chars) / charsPerToken / seconds
}

func rateTrustworthy(samples []rateSample) bool {
	if len(samples) < 2 {
		return false
	}
	span := samples[len(samples)-1].at.Sub(samples[0].at)
	return span >= liveRateSettle && rateFrom(samples) > 0
}

func runningPhrase(writing bool, elapsed time.Duration) string {
	tick := max(0, int(elapsed/runningPhraseInterval))
	pool := thinkingPhrases
	if elapsed >= runningLongPatience {
		pool = longPhrases
	} else if writing {
		pool = writingPhrases
	}
	return pool[tick%len(pool)] + "…"
}

func runningStageStatus(awaiting bool, quiet time.Duration) (text string, warn bool) {
	if awaiting {
		if quiet >= runningSilentThreshold {
			return "静候回音", true
		}
		return "", false
	}
	if quiet >= runningStreamStall {
		return fmt.Sprintf("静候下文 %d 秒", int(quiet.Seconds())), quiet >= runningSilentThreshold
	}
	return "", false
}

func nextRunningWake(elapsed, quietFor time.Duration, awaiting bool) time.Duration {
	wait := time.Second - elapsed%time.Second
	if nextPhrase := runningPhraseInterval - elapsed%runningPhraseInterval; nextPhrase < wait {
		wait = nextPhrase
	}
	if elapsed < runningLongPatience {
		if toLong := runningLongPatience - elapsed; toLong < wait {
			wait = toLong
		}
	}
	switch {
	case awaiting && quietFor < runningSilentThreshold:
		if toSilent := runningSilentThreshold - quietFor; toSilent < wait {
			wait = toSilent
		}
	case !awaiting && quietFor < runningStreamStall:
		if toStall := runningStreamStall - quietFor; toStall < wait {
			wait = toStall
		}
	case !awaiting:
		if nextQuietSec := time.Second - quietFor%time.Second; nextQuietSec < wait {
			wait = nextQuietSec
		}
	}
	return wait
}

// drawStreamTrace 对齐旧 Plume 的 StreamTrace：36×14 底对齐到达柱，宽 4 秒、每秒向左漂 9px、每 200ms 合并一格。
func drawStreamTrace(c *ui.Context, arrivals []textArrival, accent ui.Color) {
	snapshot := slices.Clone(arrivals)
	ui.Box(c).Size(streamTraceWidth, streamTraceHeight).Shrink(0).Clip().Draw(func(painter *ui.Painter, r ui.Rect) {
		if !painter.Preferences().ReduceMotion {
			painter.AnimationFrameRate(design.DecorativeFrameRate)
		}
		nowMs := painter.Now().UnixMilli()
		spanMs := streamTraceSpan.Milliseconds()
		binMs := streamTraceBin.Milliseconds()
		bins := make(map[int64]int, len(snapshot))
		for _, a := range snapshot {
			atMs := a.at.UnixMilli()
			if nowMs-atMs > spanMs+binMs {
				continue
			}
			bins[atMs/binMs] += a.chars
		}
		for bin, count := range bins {
			endMs := min(nowMs, (bin+1)*binMs)
			ageMs := max(int64(0), nowMs-endMs)
			if ageMs >= spanMs {
				continue
			}
			barH := float32(2) + min(float32(1), float32(count)/streamTraceFullChars)*9.5
			grow := min(float32(1), max(float32(0), float32(nowMs-bin*binMs))/250.0)
			alpha := max(float32(0), 1-float32(ageMs)/float32(spanMs)) * 0.95
			h := barH * grow
			x := r.X + r.W - (float32(ageMs)/1000.0)*streamTracePxPerSec - 1.5
			y := r.Y + r.H - 1.5 - h
			painter.Fill(ui.Rect{X: x, Y: y, W: 1.5, H: h}, accent.Alpha(alpha), 0)
		}
	})
}

// buildRunningIndicator 对齐旧 Plume 的 RunningRow + RunningIndicator：
// 首次调工具前的正文一旦出字就当帧隐去（保留 24px 占位不抖动），断流满 2 秒再淡入回来；
// 显出时画思考球 · 轮换短语 · 耗时 · ↓ N tokens · 滑动窗口 tok/s · 真实到达心电图 · 断流状态扫光。
func buildRunningIndicator(c *ui.Context, m *Message, p design.Palette) {
	now := c.Now()
	if !m.Done {
		observeReplyProgress(m, now)
	}
	answering := strings.TrimSpace(m.Text) != ""
	quietFor := time.Duration(0)
	if !m.progressAt.IsZero() {
		quietFor = max(now.Sub(m.progressAt), 0)
	}
	// 回复已结束（只在等最后几个字淡入）或正文正在流且未断流满 2 秒：保持隐去，只留 24px 占位。
	stalled := !m.Done && answering && quietFor >= runningRowStall
	if m.Done || (answering && !stalled) {
		if !m.Done {
			c.After(runningRowStall - quietFor)
		}
		ui.Box(c.Key(fmt.Sprintf("run-slot-%d", m.ID))).Height(24)
		return
	}

	elapsed := max(now.Sub(m.runStartedAt), 0)
	awaiting := !answering
	c.After(nextRunningWake(elapsed, quietFor, awaiting))

	phrase := runningPhrase(answering, elapsed)
	tokens := estimateTokens(m.Text)
	streamStalled := !awaiting && quietFor >= runningStreamStall
	streaming := !awaiting && !streamStalled
	statusText, statusWarn := runningStageStatus(awaiting, quietFor)

	readout := func(text string) {
		ui.Text(c, "·").FontSize(13).TextColor(p.InkFaint)
		ui.Text(c, text).FontSize(13).TextColor(p.InkFaint).FontFeatures("tnum").SingleLine()
	}

	row := ui.Row(c.Key(fmt.Sprintf("run-%d", m.ID))).Height(24).Gap(8).AlignItems(ui.Center).Clip()
	design.AnimateFrom(c, row, ui.Pose{Fade: 1}, ui.Pose{}, ui.Animation{Duration: motion.DurationSmall, Ease: motion.EaseOut})
	row.Children(func() {
		design.DrawThinkingOrb(c, 20, p)
		ui.Text(c, phrase).FontSize(13).TextColor(p.InkMuted).SingleLine()
		readout(formatElapsed(elapsed))
		if !awaiting && tokens > 0 {
			readout("↓ " + formatTokens(tokens) + " tokens")
		}
		if streaming && m.liveRate >= 0.05 {
			readout(fmt.Sprintf("%.1f tok/s", m.liveRate))
		}
		if streaming && len(m.arrivals) > 0 {
			ui.Text(c, "·").FontSize(13).TextColor(p.InkFaint)
			drawStreamTrace(c, m.arrivals, p.Accent)
		}
		if statusText != "" {
			ui.Text(c, "·").FontSize(13).TextColor(p.InkFaint)
			baseCol, litCol := p.InkFaint, p.InkMuted
			if statusWarn {
				baseCol = p.Warning
				litCol = p.Warning.Mix(p.Ink, 0.45)
			}
			design.PlumeGlideText(c, statusText, 13, baseCol, litCol)
		}
	})
}
