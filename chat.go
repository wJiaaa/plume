package main

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/kittors/satin-mygo/motion"

	"plume/internal/ui/design"
)

// freshWindow 内发生的变化才播入场：消息流是 List，行滚出再滚回来会重新构建，不能每次都重播。
const freshWindow = 400 * time.Millisecond

const (
	// backToLatestThreshold 对齐旧 Plume follow.ts 的 AWAY_THRESHOLD：距底超过 160px 才显按钮，避免贴底轻滚闪烁。
	backToLatestThreshold float32 = 160
	// transcriptBottomInset 对齐旧 Plume scroll.css 的 --plume-bottom-inset（32px 按钮 + 12px 底距），不压最后一行消息。
	transcriptBottomInset float32 = 44
)

// 对话区：欢迎页、消息流和输入框，取自 go-motion 验证 demo 的 chat.go（对齐旧 Plume 的 Transcript.tsx、composer.css）。

// buildChatPane 画右边的对话卡片：没有消息时是欢迎页，有了是消息流加底部输入框。
func (a *app) buildChatPane(c *ui.Context, p design.Palette) {
	view := a.currentView()
	ui.Column(c.Key("chat-pane")).Grow(1).MinWidth(0).FillHeight().Background(p.Shell).Children(func() {
		if a.errorText != "" {
			ui.Row(c.Key("error-banner")).FillWidth().Padding(8, 16).Gap(8).AlignItems(ui.Center).Background(p.Danger.Alpha(0.10)).
				Transition(motion.Collapse()).Children(func() {
				ui.Text(c, a.errorText).FontSize(12.5).TextColor(p.Danger).Selectable().Grow(1).MinWidth(0)
				dismiss := ui.ButtonBase(c.Key("error-dismiss")).Size(22, 22).Radius(p.RSM).Center().Cursor(ui.CursorPointer).Label("关闭提示")
				dismiss.Children(func() {
					ui.Icon(c, design.IconClose).Size(12, 12).TextColor(p.Danger)
				})
				dismiss.OnClick(func() { a.errorText = "" })
			})
		}
		switch {
		case view != nil && view.loading:
			ui.Box(c).Grow(1)
		case view == nil || len(view.messages) == 0:
			a.buildWelcome(c, p)
		default:
			a.buildTranscript(c, view, p)
			a.buildComposer(c, p, false)
		}
	})
}

// buildWelcome 画新对话的欢迎页：问候、副标题和居中的输入框，每次回到新对话按 satin 的错峰节奏依次浮入。
func (a *app) buildWelcome(c *ui.Context, p design.Palette) {
	subtitle := "今天想做点什么？"
	if _, ok := a.activeModel(); !ok {
		subtitle = "先在设置 › 模型里把 Plume 接到 Magpie"
	}
	enterFrom := ui.Pose{Y: 8, Fade: 1}

	screenKey := fmt.Sprintf("welcome-screen-%d", a.welcomeShown)
	ui.Column(c.Key(screenKey)).Grow(1).FillWidth().AlignItems(ui.Center).Justify(ui.Center).Padding(0, 28, 48, 28).Gap(24).Children(func() {
		ui.Column(c).AlignItems(ui.Center).Gap(12).Children(func() {
			brand := ui.Column(c.Key("welcome-brand")).AlignItems(ui.Center).Gap(8)
			design.AnimateFrom(c, brand, enterFrom, ui.Pose{}, design.StaggerAnimation(0))
			brand.Children(func() {
				plumeBrandLogo(c, "welcome-logo", 56)
				ui.Text(c, design.AppName).FontSize(13).FontWeight(500).TextColor(p.InkMuted).SingleLine()
			})
			ui.Column(c).AlignItems(ui.Center).Gap(6).Children(func() {
				title := ui.Text(c, greeting(c.Now())).FontSize(30).FontWeight(500).TextColor(p.Ink)
				design.AnimateFrom(c, title, enterFrom, ui.Pose{}, design.StaggerAnimation(1))
				line := ui.Text(c, subtitle).FontSize(13.5).TextColor(p.InkFaint)
				design.AnimateFrom(c, line, enterFrom, ui.Pose{}, design.StaggerAnimation(2))
			})
		})
		composer := ui.Box(c).FillWidth().MaxWidth(720)
		design.AnimateFrom(c, composer, enterFrom, ui.Pose{}, design.StaggerAnimation(3))
		composer.Children(func() {
			a.buildComposer(c, p, true)
		})
	})
}

func greeting(now time.Time) string {
	switch hour := now.Hour(); {
	case hour >= 5 && hour < 12:
		return "早上好"
	case hour >= 12 && hour < 18:
		return "下午好"
	}
	return "晚上好"
}

// buildTranscript 画消息流：跟着末尾走，人往上滚时停下，滚离底部时浮出「回到底部」。
// 左右留白对齐旧 Plume 的 .plume-transcript-view：栏窄于 520 时两边 28px；放得开时左边 48px，右边按剩余空间补到 48px。
func (a *app) buildTranscript(c *ui.Context, view *sessionView, p design.Palette) {
	a.md.Theme = a.replyMarkdownTheme(p)
	a.md.WrapCode = true
	a.md.ShareSelection = true
	a.md.Reveal = &markdown.Reveal{
		Unit:    markdown.ByWord,
		CatchUp: 360 * time.Millisecond,
		// 对齐旧 Plume stream-pace.ts 的 FADE。
		Fade: 400 * time.Millisecond,
	}
	messages := view.messages
	now := c.Now()
	a.syncReturnToBottom(view, now)
	view.listState.Key = func(i int) any { return messages[i].id }
	view.listState.FollowEnd = true
	view.listState.FollowAnimation = &ui.Smooth

	wrap := ui.Box(c.Key("transcript-wrap")).Grow(1).MinHeight(0).FillWidth()
	// 用上一帧的宽度算留白，等于旧 Plume 的容器查询。
	width := wrap.Bounds().W
	padLeft, padRight := float32(28), float32(28)
	if width >= 520 {
		padLeft = 48
		padRight = min(max(width-design.ContentMaxWidth-48, 24), 48)
	}
	wrap.Children(func() {
		ui.List(c.Key("transcript-"+view.id), &view.listState, len(messages), func(i int) {
			m := messages[i]
			// 回合之间 16px，同一回合里人和回复之间 10px（旧 Plume 的 gap-4、gap-2.5）。
			top := float32(10)
			if m.mine {
				top = 16
			}
			if i == 0 {
				top = 0
			}
			ui.Row(c).FillWidth().Justify(ui.Center).Padding(top, padRight, 0, padLeft).Children(func() {
				ui.Column(c).Grow(1).MaxWidth(design.ContentMaxWidth).Children(func() {
					if m.mine {
						a.buildUserBubble(c, m, p)
					} else {
						a.buildReply(c, m, i == len(messages)-1, p)
					}
				})
			})
		}).Fill().Padding(24, 0, transcriptBottomInset, 0).TrackScroll(&view.scrollState).Selectable()
		// TrackScroll 在本帧同步推进了 glide；若正好在这一帧自然滑完（glide 已清零），当帧直接落底恢复 FollowEnd，
		// 避免最后几帧流式输出或行高变化让列表停在差几十像素的位置。
		if view.returning && !view.scrollState.Scrolling() {
			view.returning = false
			view.listState.ScrollToEnd()
		}

		// 常驻透明居中容器并固定 32px 高度，保证按钮卸掉时父节点不塌陷下移，原地淡出 Exit 留在原像素播完。
		distanceToBottom := view.scrollState.MaxY - view.scrollState.Y
		showBack := !view.listState.AtEnd() && !view.returning && distanceToBottom > backToLatestThreshold
		ui.Row(c.Key("scroll-bottom-wrap")).Absolute().Left(0).Right(0).Bottom(12).Height(32).Justify(ui.Center).PassThrough().Children(func() {
			if !showBack {
				return
			}
			back := ui.ButtonBase(c.Key("scroll-bottom")).Size(32, 32).Radius(p.RBtn).
				Background(p.Float).Center().Cursor(ui.CursorPointer).
				Shadow(0, 4, 14, 0, ui.RGBA(0, 0, 0, 0.18)).Label("回到底部").Tooltip("回到底部").
				Transition(design.BackToLatestTransition())
			borderCol := p.LineFloat
			iconCol := p.InkMuted
			if back.Hovered() {
				borderCol = p.Ink.Alpha(0.15)
				iconCol = p.Ink
			}
			back.Border(1, borderCol)
			back.Children(func() {
				ui.Icon(c, design.IconArrowDown).Size(14, 14).TextColor(iconCol).Transition(motion.HoverColors())
			})
			reduced := c.Preferences().ReduceMotion
			back.OnClick(func() {
				a.returnToBottom(view, now, reduced)
			})
		})
	})
}

// returnToBottom 启动点「回到底部」后的 420ms 平滑滑行；减少动态效果或已在底部时一步到位。
func (a *app) returnToBottom(view *sessionView, now time.Time, reduced bool) {
	if reduced || view.listState.AtEnd() || view.scrollState.MaxY-view.scrollState.Y <= 1 {
		view.returning = false
		view.listState.ScrollToEnd()
		return
	}
	view.returning = true
	view.returnEndAt = now.Add(design.ReturnGlideDuration)
	view.returnGoal = view.scrollState.MaxY
	view.scrollState.ScrollTo(0, math.MaxFloat32, ui.Animation{
		Duration: design.ReturnGlideDuration,
		Ease:     design.EaseOutCubic,
	})
}

// syncReturnToBottom 在每帧构建列表前同步回底滑行：
// 帧间被用户手势打断（Scrolling 提前变假）则立即放手；切出会话超时回来则直接落底；
// 滑行途中流式输出或行高测量让末尾变动时，按剩余时长重定目标（最后 16ms 内不再重定，交由 TrackScroll 结束后落底）。
func (a *app) syncReturnToBottom(view *sessionView, now time.Time) {
	if !view.returning {
		return
	}
	if !view.scrollState.Scrolling() {
		if !now.Before(view.returnEndAt) || view.listState.AtEnd() {
			view.listState.ScrollToEnd()
		}
		view.returning = false
		return
	}
	if math.Abs(float64(view.scrollState.MaxY-view.returnGoal)) <= 1 {
		return
	}
	remaining := view.returnEndAt.Sub(now)
	if remaining <= 16*time.Millisecond {
		return
	}
	view.returnGoal = view.scrollState.MaxY
	view.scrollState.ScrollTo(0, math.MaxFloat32, ui.Animation{
		Duration: remaining,
		Ease:     design.EaseOutCubic,
	})
}

// buildUserBubble 对齐旧 Plume 的 UserBubble：靠右、最宽 75%、无描边。
// 刚发出的从右边中点轻轻放大上浮落定，字首帧就是实色。
func (a *app) buildUserBubble(c *ui.Context, m *chatMessage, p design.Palette) {
	row := ui.Column(c.Key(fmt.Sprintf("msg-%d", m.id))).FillWidth().AlignItems(ui.End)
	if !m.sentAt.IsZero() {
		from := ui.Pose{}
		if c.Now().Sub(m.sentAt) < freshWindow {
			from = ui.Pose{Y: 8, Scale: 0.96}
		}
		row.TransformOrigin(1, 0.5)
		design.AnimateFrom(c, row, from, ui.Pose{}, ui.Animation{Duration: motion.DurationMedium, Ease: motion.EaseOutStrong})
	}
	row.Children(func() {
		// 旧 Plume 是 rounded-2xl（16px）；按钮圆角固定 8px，正好 16。
		ui.Box(c).MaxWidthPercent(75).Padding(10, 16).Radius(min(2*p.RBtn, 16)).Background(p.BubbleUserBg).Children(func() {
			ui.Text(c, m.text).FontSize(14).LineHeight(24.0 / 14.0).TextColor(p.Ink).Selectable()
		})
		ui.Box(c).Padding(4, 4, 0, 0).Children(func() {
			a.buildMessageActions(c, m, row, "", p)
		})
	})
}

// buildReply 画回复：流式的 Markdown，在跑时下面是运行行，答完换成悬停才显出的操作行。
func (a *app) buildReply(c *ui.Context, m *chatMessage, isLast bool, p design.Palette) {
	col := ui.Column(c.Key(fmt.Sprintf("msg-%d", m.id))).FillWidth().Gap(10)
	col.Children(func() {
		var body ui.Element
		if m.text != "" {
			messageID := m.id
			a.md.CodeBlock = func(c *ui.Context, b *markdown.CodeBlockView) { a.buildCodeBlock(c, b, p, messageID) }
			key := c.Key(fmt.Sprintf("md-%d", m.id))
			if m.done {
				body = markdown.View(key, m.text, &a.md)
			} else {
				body = markdown.Stream(key, m.text, &a.md)
			}
		}
		revealed := m.done && (m.text == "" || markdown.Revealed(body))
		// 最后几个字还在淡入时仍留着运行行的 24px 占位，淡完的那一帧换成操作行，免得时间跑在正文前面、版面也不抖。
		if !m.done || (isLast && !revealed) {
			a.buildRunningIndicator(c, m, p)
			return
		}
		if m.failed != "" {
			ui.Text(c, "出错了："+m.failed).FontSize(12.5).TextColor(p.Danger).Selectable()
		} else if m.stopped {
			ui.Text(c, "已停止").FontSize(12.5).TextColor(p.InkFaint)
		}
		a.buildMessageActions(c, m, col, replyDurationBadge(m), p)
	})
}

// buildMessageActions 对齐旧 Plume 的 MessageActions：时间 · 耗时 · 复制。悬停整条消息才显出来，不显时也占着 24px。
func (a *app) buildMessageActions(c *ui.Context, m *chatMessage, hoverTarget ui.Element, badge string, p design.Palette) {
	reveal := ui.Pose{Fade: 1}
	if hoverTarget.Hovered() || c.Now().Before(m.copiedUntil) {
		reveal.Fade = 0
	}
	actions := ui.Row(c.Key(fmt.Sprintf("actions-%d", m.id))).Height(24).Gap(6).AlignItems(ui.Center).
		AnimatePose(reveal, ui.Animation{Duration: motion.DurationInstant, Ease: motion.EaseOut})
	actions.Children(func() {
		ui.Text(c, formatSentAt(m.createdAt, c.Now())).FontSize(12).TextColor(p.InkFaint).FontFeatures("tnum").
			Tooltip(m.createdAt.Format("2006/01/02 15:04:05"))
		if badge != "" {
			ui.Text(c, badge).Font("monospace").FontSize(12).TextColor(p.InkFaint).FontFeatures("tnum").Padding(2, 4)
		}
		a.copyMiniButton(c, m, p)
	})
}

// formatSentAt 对齐旧 Plume 的 formatSentAt：月、日、时刻，年份只在不是今年时才写。
func formatSentAt(at, now time.Time) string {
	if at.Year() != now.Year() {
		return fmt.Sprintf("%d年%d月%d日 %s", at.Year(), at.Month(), at.Day(), at.Format("15:04"))
	}
	return fmt.Sprintf("%d月%d日 %s", at.Month(), at.Day(), at.Format("15:04"))
}

// replyDurationBadge 对齐旧 Plume 的 formatDurationBadge：墙钟耗时 · 按纯出字时间算的 tok/s。
// 只有这次打开后跑的回复有：会话库里还没存计时。
func replyDurationBadge(m *chatMessage) string {
	if m.startedAt.IsZero() || m.finishedAt.IsZero() {
		return ""
	}
	total := m.finishedAt.Sub(m.startedAt)
	if total <= 0 {
		return ""
	}
	decode := total
	if !m.firstWordAt.IsZero() && m.finishedAt.After(m.firstWordAt) {
		decode = m.finishedAt.Sub(m.firstWordAt)
	}
	tokens := m.outputTokens
	if tokens == 0 {
		tokens = estimateTokens(m.text)
	}
	if tokens > 0 && decode > 0 {
		return fmt.Sprintf("%s · %.1f tok/s", formatSpan(total), float64(tokens)/decode.Seconds())
	}
	return formatSpan(total)
}

// formatSpan 对齐旧 Plume MessageActions 的 formatSpan：一分钟以内带一位小数。
func formatSpan(d time.Duration) string {
	seconds := d.Seconds()
	if seconds < 60 {
		return fmt.Sprintf("%.1fs", seconds)
	}
	whole := int(seconds)
	minutes := whole / 60
	if minutes >= 60 {
		return fmt.Sprintf("%dh %dm", minutes/60, minutes%60)
	}
	return fmt.Sprintf("%dm %02ds", minutes, whole%60)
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

// estimateTokens 对齐旧 Plume live-rate.ts：服务商报用量之前按 3.5 字符/token 估算。
func estimateTokens(text string) int {
	return int(math.Round(float64(utf8.RuneCountInString(text)) / charsPerToken))
}

func observeReplyProgress(m *chatMessage, now time.Time) {
	if m.runStartedAt.IsZero() {
		m.runStartedAt = now
	}
	chars := utf8.RuneCountInString(m.text)
	if m.progressAt.IsZero() {
		m.progressAt = now
		m.progressLen = len(m.text)
		m.traceChars = chars
	}
	if len(m.text) != m.progressLen {
		m.progressLen = len(m.text)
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
func (a *app) buildRunningIndicator(c *ui.Context, m *chatMessage, p design.Palette) {
	now := c.Now()
	if !m.done {
		observeReplyProgress(m, now)
	}
	answering := strings.TrimSpace(m.text) != ""
	quietFor := time.Duration(0)
	if !m.progressAt.IsZero() {
		quietFor = max(now.Sub(m.progressAt), 0)
	}
	// 回复已结束（只在等最后几个字淡入）或正文正在流且未断流满 2 秒：保持隐去，只留 24px 占位。
	stalled := !m.done && answering && quietFor >= runningRowStall
	if m.done || (answering && !stalled) {
		if !m.done {
			c.After(runningRowStall - quietFor)
		}
		ui.Box(c.Key(fmt.Sprintf("run-slot-%d", m.id))).Height(24)
		return
	}

	elapsed := max(now.Sub(m.runStartedAt), 0)
	awaiting := !answering
	c.After(nextRunningWake(elapsed, quietFor, awaiting))

	phrase := runningPhrase(answering, elapsed)
	tokens := estimateTokens(m.text)
	streamStalled := !awaiting && quietFor >= runningStreamStall
	streaming := !awaiting && !streamStalled
	statusText, statusWarn := runningStageStatus(awaiting, quietFor)

	readout := func(text string) {
		ui.Text(c, "·").FontSize(13).TextColor(p.InkFaint)
		ui.Text(c, text).FontSize(13).TextColor(p.InkFaint).FontFeatures("tnum").SingleLine()
	}

	row := ui.Row(c.Key(fmt.Sprintf("run-%d", m.id))).Height(24).Gap(8).AlignItems(ui.Center).Clip()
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

// copyMiniButton 对齐旧 Plume 的 IconButton（24px，图标 12.5）：复制这条消息，复制后 1.5s 显示对勾。
// 复制图标和对勾之间用内容过渡互换（只重绘），到点只重跑一次视图换回来。
func (a *app) copyMiniButton(c *ui.Context, m *chatMessage, p design.Palette) {
	button := ui.ButtonBase(c.Key(fmt.Sprintf("copy-%d", m.id))).Size(24, 24).Radius(p.RBtn).Center().Cursor(ui.CursorPointer).
		Label("复制").Tooltip("复制这条消息").Transition(motion.HoverColors())
	if button.Clicked() {
		mygo.Clipboard.WriteText(m.text)
		m.copiedUntil = c.Now().Add(1500 * time.Millisecond)
	}
	copied := c.Now().Before(m.copiedUntil)
	if copied {
		c.After(m.copiedUntil.Sub(c.Now()))
	}
	if button.Hovered() {
		button.Background(p.CardHover)
	}
	icon, color := design.IconCopy, p.InkFaint
	if copied {
		icon, color = design.IconCheck, p.Ok
	}
	button.Children(func() {
		ui.Icon(c, icon).Size(12.5, 12.5).TextColor(color).ContentTransition(ui.ContentTransition{})
	})
}

// buildComposer 画输入框（对齐旧 Plume 的 composer-tray）：Enter 发送，Shift+Enter 换行；在跑时发送键换成停止键。
// 从欢迎页发出第一句时播 .plume-composer-arrive（200ms 上浮淡入）。
func (a *app) buildComposer(c *ui.Context, p design.Palette, centered bool) {
	view := a.currentView()
	running := view != nil && view.cancel != nil
	_, hasModel := a.activeModel()
	canSend := hasModel && a.agent != nil && !running && strings.TrimSpace(a.input) != ""
	submit := func() {
		text := strings.TrimSpace(a.input)
		if !canSend {
			return
		}
		a.input = ""
		a.send(text)
	}

	outer := ui.Row(c.Key("composer-dock")).FillWidth().Justify(ui.Center)
	if !centered {
		outer.Padding(0, 24, 18, 24)
		// 从欢迎页发出第一句时，输入框落到底部：上浮淡入。
		if !a.composerArriveAt.IsZero() {
			from := ui.Pose{}
			if c.Now().Sub(a.composerArriveAt) < freshWindow {
				from = ui.Pose{Y: 16, Fade: 1}
			}
			design.AnimateFrom(c, outer, from, ui.Pose{}, ui.Animation{Duration: motion.DurationMedium, Ease: motion.EaseOutStrong})
		}
	}
	outer.Children(func() {
		tray := ui.Column(c.Key("composer-tray")).Grow(1).MaxWidth(design.ContentMaxWidth).Radius(p.RDialog).
			Background(p.Input).Border(1, p.LineFloat).
			Shadow(0, 10, 24, -6, ui.RGBA(0, 0, 0, 0.18))
		tray.Children(func() {
			input := ui.TextAreaBase(c.Key("composer-input"), &a.input).
				Label("消息").Placeholder("输入消息…（Enter 发送，Shift+Enter 换行）").
				PlaceholderColor(p.InkFaint).
				FontSize(14).LineHeight(1.5).TextColor(p.Ink).
				Padding(12, 16, 8, 16).Lines(2, 8).AutoFocus().
				Bind(&a.inputHandle)
			input.OnTextKey(func(key ui.TextKey) bool {
				if key.Key != ui.KeyEnter || key.Mods != 0 {
					return false
				}
				submit()
				return true
			})

			ui.Row(c).Padding(0, 12, 10, 12).AlignItems(ui.Center).Gap(6).Children(func() {
				if hasModel {
					a.picker.BuildTrigger(c, p, a.pickerProps())
				} else {
					a.buildConnectMagpieButton(c, p)
				}
				ui.Spacer(c)
				// 发送和停止是同一颗按钮：底色随状态过渡，图标用内容过渡缩放互换，都只重绘。
				action := ui.ButtonBase(c.Key("send-stop")).Size(30, 30).Radius(p.RBtn).Center().
					Transition(motion.ButtonTransition())
				icon, iconSize, iconColor := design.IconSend, float32(15), p.InkFaint
				switch {
				case running:
					action.Background(p.Ink).Cursor(ui.CursorPointer).Label("停止").Tooltip("停止生成 (Esc)")
					icon, iconSize, iconColor = design.IconStop, 13, p.Shell
					action.OnClick(a.stopCurrent)
				case canSend:
					action.Background(p.Accent).Cursor(ui.CursorPointer).Label("发送").Tooltip("发送 (Enter)")
					iconColor = ui.RGB(255, 255, 255)
					action.OnClick(submit)
				default:
					action.Background(p.CardHover).Disabled(true).Label("发送").Tooltip("发送 (Enter)")
				}
				action.Children(func() {
					ui.Icon(c, icon).Size(iconSize, iconSize).TextColor(iconColor).ContentTransition(ui.ContentTransition{})
				})
			})
		})
	})
}

// buildConnectMagpieButton 在还没有模型时占着模型按钮的位置，点开设置里的模型页。
func (a *app) buildConnectMagpieButton(c *ui.Context, p design.Palette) {
	button := ui.ButtonBase(c.Key("connect-magpie")).Height(28).Padding(0, 8).Radius(p.RBtn).Gap(5).
		AlignItems(ui.Center).Cursor(ui.CursorPointer).Label("连接 Magpie").Transition(motion.HoverColors())
	if button.Hovered() {
		button.Background(p.CardHover)
	}
	button.Children(func() {
		ui.Icon(c, design.IconLayers).Size(13, 13).TextColor(p.InkMuted)
		ui.Text(c, "连接 Magpie").FontSize(13).TextColor(p.InkMuted).SingleLine()
	})
	button.OnClick(func() {
		a.settingsSection = secModels
		a.settingsOpen = true
	})
}
