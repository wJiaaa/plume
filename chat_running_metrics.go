// chat_running_metrics.go 追踪流式输出速率滑动窗口、运行阶段状态与思考球情绪短语。
package main

import (
	"math"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/i18n"

	"plume/internal/locales"
)

const (
	runningRowStall        = 2 * time.Second
	runningStreamStall     = 4 * time.Second
	runningSilentThreshold = 15 * time.Second
	runningPhraseInterval  = 4200 * time.Millisecond
	runningLongPatience    = 45 * time.Second
	runningToolHold        = 2 * time.Second
	runningAnswerChars     = 150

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
	moodPhrases = map[string][]string{
		"listening":  {"Reading up", "Skimming", "Digging in", "Getting the lay of it", "Poking around the source"},
		"composing":  {"Writing", "Drafting", "Putting it down", "Getting it on paper", "Laying down code"},
		"shaping":    {"Reworking", "Editing", "Reshaping it", "Moving things around", "Knocking it into shape"},
		"working":    {"Running it", "Kicking it off", "Letting it rip", "Waiting on the shell", "Turning the crank"},
		"searching":  {"Hunting", "Rummaging", "Casting about", "Following the thread", "Combing through"},
		"solving":    {"Proving it", "Running the gauntlet", "Making sure", "Putting it through its paces"},
		"connecting": {"Having a look", "Reaching out"},
		"weaving":    {"Plotting", "Lining it up", "Sketching the order", "Working out the steps"},
		"breathing":  {"Thinking", "Mulling", "Turning it over", "Chewing on it", "Working it out", "Pondering"},
	}
	longPhrases     = []string{"Still at it", "This one's stubborn", "Taking its time", "Nearly there", "Wrestling with it"}
	runningTestHint = regexp.MustCompile(`(?i)\b(test|jest|vitest|pytest|spec|coverage)\b`)
)

type rateSample struct {
	at    time.Time
	chars int
}

type textArrival struct {
	at    time.Time
	chars int
}

func estimateTokens(text string) int {
	return int(math.Round(float64(utf8.RuneCountInString(text)) / charsPerToken))
}

func replyActiveBytesAndChars(m *chatMessage) (totalBytes, producedChars, draftChars int) {
	if m == nil {
		return 0, 0, 0
	}
	if strings.TrimSpace(m.text) != "" {
		n := utf8.RuneCountInString(m.text)
		totalBytes += len(m.text)
		producedChars += n
		draftChars += n
	}
	if strings.TrimSpace(m.thinking) != "" {
		n := utf8.RuneCountInString(m.thinking)
		totalBytes += len(m.thinking)
		producedChars += n
		draftChars += n
	}
	for _, tc := range m.toolCalls {
		if tc.partialInput != "" {
			totalBytes += len(tc.partialInput)
			draftChars += utf8.RuneCountInString(tc.partialInput)
		} else if len(tc.input) > 0 {
			totalBytes += len(tc.input)
			draftChars += utf8.RuneCountInString(string(tc.input))
		}
	}
	return totalBytes, producedChars, draftChars
}

type latestCallInfo struct {
	name       string
	summary    string
	finishedAt time.Time
	running    bool
	ok         bool
}

func observeTurnProgress(run *turnRunMetrics, turnMsgs []*chatMessage, m *chatMessage, now time.Time) {
	if run == nil || m == nil {
		return
	}
	turnKey := m.id
	turnStart := m.runStartedAt
	if len(turnMsgs) > 0 && turnMsgs[0] != nil {
		turnKey = turnMsgs[0].id
		if !turnMsgs[0].runStartedAt.IsZero() {
			turnStart = turnMsgs[0].runStartedAt
		}
	}
	if run.turnKey != turnKey {
		*run = turnRunMetrics{turnKey: turnKey}
	}
	if !turnStart.IsZero() && (run.startedAt.IsZero() || turnStart.Before(run.startedAt)) {
		run.startedAt = turnStart
	}
	if run.startedAt.IsZero() {
		run.startedAt = now
	}
	if len(turnMsgs) > 0 && turnMsgs[0] != nil && turnMsgs[0].runStartedAt.IsZero() {
		turnMsgs[0].runStartedAt = run.startedAt
	}
	if m.runStartedAt.IsZero() {
		m.runStartedAt = now
	}

	totalBytes, producedChars, draftChars := replyActiveBytesAndChars(m)
	stepCount := len(turnMsgs)
	// 本轮进展：新增步骤消息或当前步草稿增长均重置静默计时（对齐 RunningIndicator useQuietFor）。
	if run.progressAt.IsZero() {
		run.progressAt = now
		run.progressStep = stepCount
		run.progressLen = totalBytes
		run.traceMsgID = m.id
		run.traceChars = draftChars
	} else if stepCount != run.progressStep || totalBytes != run.progressLen {
		run.progressAt = now
		run.progressStep = stepCount
		run.progressLen = totalBytes
		run.seenProgress = true
		if run.traceMsgID != m.id {
			run.traceMsgID = m.id
			run.traceChars = 0
		}
		if grew := draftChars - run.traceChars; grew > 0 {
			run.arrivals = appendTextArrival(run.arrivals, now, grew)
		}
		run.traceChars = draftChars
	}

	proseChars := utf8.RuneCountInString(m.text)
	if run.proseAt.IsZero() || run.proseMsgID != m.id || proseChars != run.proseLen {
		run.proseMsgID = m.id
		run.proseLen = proseChars
		run.proseAt = now
	}

	// 实时速率：跨步保持上一次可信读数；切步字数回落时仅重置采样窗，待 1.2s 攒稳后再替换（对齐 useLiveRate）。
	if producedChars > 0 {
		run.rateSamples = pushRateSample(run.rateSamples, now, producedChars)
		if rateTrustworthy(run.rateSamples) {
			run.liveRate = rateFrom(run.rateSamples)
		}
	} else if len(run.rateSamples) > 0 {
		run.rateSamples = pushRateSample(run.rateSamples, now, 0)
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
		// 字符数未增长时仅原地刷新尾部心跳时间戳，避免动画帧堆叠大量同字数样本把增长基线错移到新字到达前夕。
		if chars == last.chars && n >= 2 && samples[n-2].chars == chars {
			samples[n-1].at = at
			return trimRateWindow(samples, at)
		}
		// 新字到达时移除此前等待期间的冗余同字数尾点，保持真实字符到达时间戳参与速率计算。
		if chars > last.chars && n >= 2 && samples[n-2].chars == last.chars {
			samples = samples[:n-1]
		}
	}
	next := append(samples, rateSample{at: at, chars: chars})
	return trimRateWindow(next, at)
}

func trimRateWindow(next []rateSample, at time.Time) []rateSample {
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

func runningMood(toolName, summary string, retrying, writing bool) string {
	if retrying {
		return "connecting"
	}
	if summary != "" && runningTestHint.MatchString(summary) {
		return "solving"
	}
	name := strings.ToLower(strings.TrimSpace(toolName))
	if name != "" {
		if strings.Contains(name, "todo") || strings.Contains(name, "checklist") || name == "plan" || strings.HasSuffix(name, "_plan") {
			return "weaving"
		}
		switch name {
		case "read", "view":
			return "listening"
		case "write", "create":
			return "composing"
		case "edit", "modify":
			return "shaping"
		case "bash", "command", "watch":
			return "working"
		case "ls", "glob", "grep", "find", "search", "list":
			return "searching"
		case "job":
			return "breathing"
		}
		return "breathing"
	}
	if writing {
		return "composing"
	}
	return "breathing"
}

func runningPhraseForMood(mood string, elapsed time.Duration) string {
	tick := max(0, int(elapsed/runningPhraseInterval))
	if elapsed >= runningLongPatience {
		return longPhrases[tick%len(longPhrases)] + "…"
	}
	pool := moodPhrases[mood]
	if len(pool) == 0 {
		pool = moodPhrases["breathing"]
	}
	return pool[tick%len(pool)] + "…"
}

func runningStageStatus(awaiting bool, quiet time.Duration) (text string, warn bool) {
	return runningStageStatusFor(locales.In(i18n.Locale()), awaiting, quiet)
}

func runningStageStatusFor(m locales.Messages, awaiting bool, quiet time.Duration) (text string, warn bool) {
	if awaiting {
		if quiet >= runningSilentThreshold {
			return m.ChatRunningIdleInitial(), true
		}
		return "", false
	}
	if quiet >= runningStreamStall {
		return m.ChatRunningIdleQuiet(int(quiet.Seconds())), quiet >= runningSilentThreshold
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
