// stream_pace.go 实现流式文本按时间线平滑放出的节拍器（StreamPace），吸收网络突发放字并保证可见前缀单调递增。
package anim

import (
	"math"
	"time"
	"unicode"
	"unicode/utf8"
)

// streamPace 对齐旧 Plume markdown/stream-pace.ts 的 Pace：一条正在输出的回复，每个字什么时候放出来。
//
// 字到达的节奏是服务商的：有的每个 token 一帧，有的攒几百毫秒一次倒出一两百字（DeepSeek 经中转的流每
// 0.5s 左右停 200–400ms）。照原样画、或者像 markdown.Reveal 那样每批按积压量追，都是停住、整句蹦出来、
// 再停住。这里把到了的字排进一条时间线：每一批按上游最近一秒的平均速度匀着放，夹在一条缓冲带里——不早于
// 到达后 hold，不晚于到达后 paceMaxLag。hold 按最近观察到的最长停顿定：按 token 流的服务商几乎不落后，
// 一阵一停的停多久留多久。
//
// 时间线按字（rune）记，时刻是距 origin 的毫秒数；births 只增不减。
type StreamPace struct {
	origin time.Time
	// births[i] 是第 i 个字的放出时刻，offsets[i] 是它在原文里的字节起点。
	births  []float64
	offsets []int
	// seenBytes 是已经排进时间线的原文字节数，maxShown 记录已放出过的最大字节前缀（绝不回退，对齐 useSmoothText.ts），
	// seenAt 是最近一次来字的时刻。
	seenBytes int
	maxShown  int
	seenAt    float64
	// startedAt 是这条流开始的时刻，recent 是按 paceRateTau 衰减的最近字数（除以时间窗就是平均速度）。
	startedAt float64
	recent    float64
	// gapMax 是最近观察到的最长停顿，按 paceGapTau 衰减。
	gapMax float64
}

const (
	// paceFade：一段字淡入要多久，交给 markdown.Reveal 的 Fade。几段相邻的字叠着淡，读起来是一句一句浮现。
	PaceFade = 400 * time.Millisecond
	// paceRateTau：上游的平均速度按多长的时间窗来估，要比上游一次「流一阵、停一下」长才平得掉它。
	paceRateTau = 1000.0
	// paceWindowMin：这条流刚开始时，时间窗最少按这么长算。
	paceWindowMin = 300.0
	// pacePull：落后比余量多出来的部分，每一批收回几成。
	pacePull = 0.25
	// paceGapTau：最近的最长停顿按多久衰减，停顿的模式变了一两秒后就不再按老样子留余量。
	paceGapTau = 2000.0
	// paceMaxLag：屏幕最多落后模型多久，每一批字不晚于到达后这么久出完。
	paceMaxLag = 700.0
	// paceHoldMin、paceHoldMax：给上游停顿留的余量的上下限。
	paceHoldMin = 60.0
	paceHoldMax = paceMaxLag
	// paceCatchUp：头一批字（还不知道上游多快）最多在这么多毫秒内放完，短回复从左到右出来、不整句浮现。
	paceCatchUp = 400.0
	// paceFirstRate：头一批字按这个速度估（字/毫秒）。
	paceFirstRate = 0.2
	// paceSlowest：积压很少时相邻两个字最多隔多久（最慢 60 字/秒），要摊满余量时例外。
	paceSlowest = 1000.0 / 60
	// paceReset：上游停了这么久再来的字按一条新的流算。
	paceReset = 1500.0
	// paceJump：一次进来这么多字就不是在「输出」了（重连、补发），直接全放。
	paceJump = 2000
	// paceHoldRelease：上游停下超过这么久，正在打的半个词也放出来（可能是写完了、后面没跟空格的词）。
	paceHoldRelease = 250 * time.Millisecond
	// paceHoldChars：半个词最多扣多少个字，再长的不是词（哈希、base64），照常放。
	paceHoldChars = 24
)

func (sp *StreamPace) ms(now time.Time) float64 {
	return float64(now.Sub(sp.origin)) / float64(time.Millisecond)
}

// MaxShown 返回该时间线已稳定放出过的最大原文字节前缀（不可逆高水位）。
func (sp *StreamPace) MaxShown() int {
	if sp == nil {
		return 0
	}
	return sp.maxShown
}

// advanceReplyPrefix 返回本帧已放出的字节数和下次需要刷新正文的时间。静态历史不建逐字时间线，
// 正在收尾的回复仍放完最后一批再释放；之后的淡入由 Markdown 视图自己持有。
func AdvanceReplyPrefix(pace **StreamPace, text string, done bool, now time.Time, reduced bool) (int, time.Time) {
	if *pace != nil && len(text) < (*pace).seenBytes {
		*pace = nil
	}
	if done && (*pace == nil || reduced) {
		*pace = nil
		return len(text), time.Time{}
	}
	if *pace == nil {
		*pace = &StreamPace{}
	}
	sp := *pace
	if reduced {
		// 只留字节边界，偏好切回动效时从新到的一批开始，不重播全文。
		*sp = StreamPace{seenBytes: len(text), maxShown: len(text)}
		return len(text), time.Time{}
	}
	sp.Plan(text, now)
	hold := sp.HoldsWord(now, !done)
	shown := sp.ShownBytes(text, now, hold)
	if shown == len(text) {
		if done {
			*pace = nil
		}
		return shown, time.Time{}
	}
	wake := sp.nextBirth(sp.cut(now))
	if release := sp.releaseAt(); hold && (wake.IsZero() || release.Before(wake)) {
		wake = release
	}
	return shown, wake
}

// Plan 在原文长到 text 时把新到的这一批字排进时间线；长度没变什么也不做。
func (sp *StreamPace) Plan(text string, now time.Time) {
	if sp.origin.IsZero() {
		sp.origin = now
		sp.seenAt = math.Inf(-1)
	}
	if len(text) <= sp.seenBytes {
		return
	}
	arriving := utf8.RuneCountInString(text[sp.seenBytes:])
	t := sp.ms(now)
	since := t - sp.seenAt
	fresh := since > paceReset
	sp.seenAt = t
	last := math.Inf(-1)
	if n := len(sp.births); n > 0 {
		last = sp.births[n-1]
	}
	if arriving > paceJump {
		sp.startedAt, sp.recent, sp.gapMax = t, 0, 0
		sp.appendRunes(text, func() float64 { return t })
		return
	}
	from := max(t, last)
	var end float64
	slowest := paceSlowest
	if fresh {
		sp.startedAt = t
		sp.recent = float64(arriving)
		sp.gapMax = 0
		end = t + min(paceCatchUp, max(paceHoldMin, float64(arriving)/paceFirstRate))
	} else {
		sp.gapMax = max(since, sp.gapMax*math.Exp(-since/paceGapTau))
		// 衰减的总量而不是「这批字数 / 离上一批多久」：后者在两批挨得很近时大得离谱，队伍在上游停顿前就放空。
		// 时间窗按这条流实际跑了多久归一，但最少按 paceWindowMin 算，不然开头倒进来一大段会被当成每秒几千字。
		sp.recent = sp.recent*math.Exp(-since/paceRateTau) + float64(arriving)
		window := paceRateTau * (1 - math.Exp(-max(paceWindowMin, t-sp.startedAt)/paceRateTau))
		rate := sp.recent / window
		hold := min(paceHoldMax, max(paceHoldMin, sp.gapMax))
		// 按平均速度放，落后就一直是那么多；比余量多出来的那截每批收回 pacePull，几批之后回到余量上。
		excess := max(0, from-t-hold)
		end = min(t+paceMaxLag, max(t+hold, from+float64(arriving)/rate-excess*pacePull))
		// 慢的上游一批只有几个字，按 paceSlowest 几帧就放完、余下的停顿屏幕干等，所以往余量的末尾摊，
		// 但不慢过上游平均间隔的 1.5 倍（rate 把刚到的这一批算了全额，一阵一停的上游会被估快两三成）。
		slowest = max(paceSlowest, min((t+hold-from)/float64(arriving), 1.5/rate))
	}
	pace := min(slowest, max(0, (end-from)/float64(arriving)))
	at := last
	sp.appendRunes(text, func() float64 {
		at = max(t, at+pace)
		return at
	})
}

// appendRunes 把 text 里 seenBytes 之后的字逐个排上 next 给的时刻。
func (sp *StreamPace) appendRunes(text string, next func() float64) {
	for i := sp.seenBytes; i < len(text); {
		_, size := utf8.DecodeRuneInString(text[i:])
		sp.births = append(sp.births, next())
		sp.offsets = append(sp.offsets, i)
		i += size
	}
	sp.seenBytes = len(text)
}

// cut 返回到 now 为止可以放出来的字数。放出时刻递增，二分。
func (sp *StreamPace) cut(now time.Time) int {
	t := sp.ms(now)
	lo, hi := 0, len(sp.births)
	for lo < hi {
		mid := (lo + hi) / 2
		if sp.births[mid] <= t {
			lo = mid + 1
		} else {
			hi = mid
		}
	}
	return lo
}

// nextBirth 返回第 n 个字放出的时刻；n 已经放完时返回零值。
func (sp *StreamPace) nextBirth(n int) time.Time {
	if n >= len(sp.births) {
		return time.Time{}
	}
	return sp.origin.Add(time.Duration(sp.births[n] * float64(time.Millisecond)))
}

// shownBytes 返回 now 时 text 该画出的字节前缀长度。holdWord 时不切在一个拉丁词的中间：
// 正在打的半个词不放出来（对齐旧 Plume wordCut），HOLD_CHARS 以内找不到词的边界就照常放；
// 放出来的字节位置只增不减（对齐 useSmoothText.ts Math.max(here.cut, ...)），避免停顿后 holdsWord 翻回 true 导致前缀倒退闪实。
// ShownBytes 返回当前时刻可见的字节前缀长度，保证单调不倒退。
func (sp *StreamPace) ShownBytes(text string, now time.Time, holdWord bool) int {
	n := sp.cut(now)
	end := sp.seenBytes
	if n < len(sp.offsets) {
		end = sp.offsets[n]
	}
	if holdWord && n > 0 {
		// 正好切在已到原文末尾也一样：末尾那个词多半还没打完，后面的字还在来。
		if paceWordRuneAt(text, sp.offsets[n-1]) && (end >= len(text) || paceWordRuneAt(text, end)) {
			for k := n - 1; k > 0 && k > n-paceHoldChars; k-- {
				if !paceWordRuneAt(text, sp.offsets[k-1]) || !paceWordRuneAt(text, sp.offsets[k]) {
					end = sp.offsets[k]
					break
				}
			}
		}
	}
	if sp.maxShown > len(text) {
		sp.maxShown = len(text)
	}
	if end < sp.maxShown {
		end = sp.maxShown
	}
	sp.maxShown = end
	return end
}

// holdsWord 报告上游是不是还在打这个词：还在流，且最近一次来字不到 paceHoldRelease。
// HoldsWord 判断流式输出末词是否仍处于暂缓释放窗口。
func (sp *StreamPace) HoldsWord(now time.Time, live bool) bool {
	if !live || math.IsInf(sp.seenAt, -1) {
		return false
	}
	return sp.ms(now)-sp.seenAt < float64(paceHoldRelease/time.Millisecond)
}

// releaseAt 返回扣着的半个词放出来的时刻。
func (sp *StreamPace) releaseAt() time.Time {
	return sp.origin.Add(time.Duration(sp.seenAt*float64(time.Millisecond)) + paceHoldRelease)
}

// paceWordRuneAt 判断 text 在字节 i 处的字是不是拉丁词里的字。中日韩的字各自成词，照字放。
func paceWordRuneAt(text string, i int) bool {
	r, _ := utf8.DecodeRuneInString(text[i:])
	if unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul) {
		return false
	}
	return unicode.IsLetter(r) || unicode.IsNumber(r) || r == '_' || r == '\''
}
