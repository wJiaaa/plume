// chat_follow_release.go 让正在输出的回复按「释放层 + 第一级弹簧」长高（对齐旧 Plume useFollowBottom.ts 的追赶），
// 列表跟底弹簧（updateFollowAnimation）当第二级，两级串起来把一行一行的台阶抹成连续的上移。
package main

import (
	"math"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/ui/data"
)

const (
	// followReleaseMs 对齐 RELEASE_MS：释放层里攒下的缓冲最迟这么多毫秒放空，把估速偏差吃掉。
	followReleaseMs = 40.0
	// followReleaseMinRate 对齐 RELEASE_MIN_RATE（像素/毫秒）：慢于它的一行一行输出不走释放层，
	// 行间空隙比弹簧的时间常数长，台阶各自被抹成小坡就够了。
	followReleaseMinRate = 0.5
	// followTail 对齐 TAIL_MS：写完以后还算输出的时长，最后几个字还在放出来、淡入。
	followTail = time.Second
	// followJumpMax：一次长高超过这么多（打开会话、一次倒进来一大篇）不追，一步到位；对齐 Electron 按视口高的门槛。
	followJumpMax = 600.0
)

// replyGrowth 是一条回复正文长高的平滑状态。natural 是内容上一帧排出来的真实高度，ramp 是交给布局的高度
// （第一级弹簧），release 是释放层已经放出来的目标。
type replyGrowth struct {
	natural  float64
	measured bool
	ramp     data.Spring
	release  float64
	at       time.Time
	// flow 是最近小幅长高的总量（按 followFlowTauMs 衰减），flowAt 是记下它的时刻，since 是这一阵输出开始的时刻。
	flow    float64
	flowAt  time.Time
	since   time.Time
	endedAt time.Time
}

// followStiffness 对齐 Electron stiffness 里随输出速度的那一项（1/ms）：慢的时候软、快的时候硬，稳定输出时落后约 followChaseLag。
// 不带「落后越多越硬」（BOOST）那一项：一张表格、一段代码一次长出一大块时它把两级都绷到二十毫秒上下，
// 视口一帧之内从慢移跳到每帧十几像素，量到过 2→11px/帧；不带它时同一块按 60ms 的时间常数平滑起步。
// 真正大的一截（followJumpMax 以上）本来就一步到位。
func followStiffness(rate float64) float64 {
	return min(1/followTauMinMs, max(1/followTauMaxMs, 3*rate/followChaseLag))
}

// buildGrowingReply 画一条回复正文：live（还在写、或写完后 followTail 内）时布局高度按释放层和第一级弹簧追向内容的真实高度，
// 内容本身不裁——追不上的那一截画在下面的透明占位槽和视口边缘之下，和 Electron 里滚动落后时一样从视口底边升上来。
// 返回长高是否已经追平：追平之前操作栏不出来，免得压在还没让出位置的正文上。
func (a *app) buildGrowingReply(c *ui.Context, view *sessionView, key string, live bool, body func() ui.Element) bool {
	wrap := ui.Column(c.Key(key)).FillWidth()
	st := ui.Local(wrap, "reply-growth", func() replyGrowth { return replyGrowth{} })
	now := c.Now()
	if live {
		st.endedAt = time.Time{}
	} else if st.endedAt.IsZero() {
		st.endedAt = now
	}
	output := live || now.Sub(st.endedAt) < followTail

	natural := st.natural
	dt := 16.0
	if !st.at.IsZero() {
		dt = min(50, max(0, float64(now.Sub(st.at))/float64(time.Millisecond)))
	}
	st.at = now

	settled := true
	pending := natural - st.ramp.At
	switch {
	case !st.measured || !output || a.reduceMotion(c) || pending < 0 || pending > followJumpMax:
		// 头一次量到（打开会话、切回来）、不在输出、要求少动效、内容变矮或一次长了一大截：一步到位。
		st.ramp = data.Spring{At: natural}
		st.release = natural
	default:
		rate := st.outputRate(now)
		omega := followStiffness(rate)
		if rate >= followReleaseMinRate {
			// 长高不直接进弹簧的目标，先进缓冲，按「输出速度 + 缓冲/40ms」放出来：目标从台阶变成连续的斜坡。
			if natural > st.release {
				buffered := natural - st.release
				st.release += min(buffered, (rate+buffered/followReleaseMs)*dt)
			} else {
				st.release = natural
			}
			if st.release > st.ramp.At {
				data.AdvanceSpring(&st.ramp, st.release, omega, dt)
			}
		} else {
			data.AdvanceSpring(&st.ramp, natural, omega, dt)
			st.release = natural
		}
		// 临界阻尼带着速度也可能越过目标一点：布局高度不超过内容。
		if st.ramp.At > natural {
			st.ramp = data.Spring{At: natural}
		}
		view.followFlow.chaseOmega, view.followFlow.chaseAt = omega, now
		if natural-st.ramp.At >= 0.5 {
			settled = false
			wrap.Height(float32(st.ramp.At))
			c.AnimationFrame()
		} else {
			st.ramp = data.Spring{At: natural}
		}
	}

	wrap.Children(func() {
		el := body().Shrink(0)
		measured := float64(el.Bounds().H)
		if measured > 0 {
			if st.measured {
				st.addFlow(now, measured-st.natural)
			} else {
				// 头一次量到：已有的内容原样占位，不从 0 长起来。
				st.ramp = data.Spring{At: measured}
				st.release = measured
			}
			st.natural, st.measured = measured, true
		}
	})
	if output && !st.measured {
		// 内容还没排过：要一帧量到它。
		c.AnimationFrame()
	}
	return settled
}

// addFlow 记下一次长高：一屏以内的小幅长高才算输出（对齐 CHASE_MAX），计进输出速度。
func (st *replyGrowth) addFlow(now time.Time, grew float64) {
	kept := 0.0
	if !st.flowAt.IsZero() {
		kept = st.flow * math.Exp(-float64(now.Sub(st.flowAt))/float64(time.Millisecond)/followFlowTauMs)
	}
	added := 0.0
	if grew >= 1 && grew <= followChaseMax {
		added = grew
	}
	if added > 0 && kept < 1 {
		st.since = now
	}
	st.flow, st.flowAt = kept+added, now
}

// outputRate 对齐 Electron outputRate（像素/毫秒）：一阵输出刚开始时按它实际跑了多久归一，最少按 150ms 算。
func (st *replyGrowth) outputRate(now time.Time) float64 {
	if st.flowAt.IsZero() {
		return 0
	}
	elapsed := max(150, float64(now.Sub(st.since))/float64(time.Millisecond))
	window := followFlowTauMs * (1 - math.Exp(-elapsed/followFlowTauMs))
	return st.flow * math.Exp(-float64(now.Sub(st.flowAt))/float64(time.Millisecond)/followFlowTauMs) / window
}
