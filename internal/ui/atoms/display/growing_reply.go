// growing_reply.go 提供流式回复高度平滑释放容器（GrowingReply）：
// 按两级阻尼（释放层 + 临界阻尼弹簧）追向内容真实高度，支持裁切防遮挡、离底立即释放停钟与减弱动效直跳。
package display

import (
	"math"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

const (
	// FollowReleaseMs 是高速吐字或大积压时释放层追向自然高度的时间常数（毫秒）。
	FollowReleaseMs = 40.0
	// followReleaseFastRate 是快慢释放分支切换阈值（像素/毫秒）。
	followReleaseFastRate = 0.5
	// followReleaseTailMs 是流结束收尾期释放层的时间常数（毫秒）。
	followReleaseTailMs = 80.0
	followGapMaxMs      = 300.0
	followGapResetMs    = 1500.0
	followGapAlpha      = 0.3
	followTail          = time.Second
	followJumpMax       = 600.0
	followFlowTauMs     = 800.0
	followChaseLag      = 36.0
	followChaseMax      = 200.0
	followTauMinMs      = 11.0
	followTauMaxMs      = 60.0
	// shrinkHoldMaxPx 是流式输出期 Markdown 临时块重排回缩时维持单调高水位的上限（像素）。
	shrinkHoldMaxPx = 48.0
)

// GrowingReplySpec 描述一段需要平滑增高的实时回复容器。
type GrowingReplySpec struct {
	Key string
	// Live 报告这段回复是否仍在输出（流式写入或尚未放完）。
	Live func() bool
	// Follow 报告外层滚动区是否仍跟随底部；nil 表示始终跟随。
	// 变为 false 时立即释放成自然高度并停掉逐帧循环，回到 true 时恢复平滑追高。
	Follow func() bool
	// Reduced 报告是否减弱动效；nil 时回落至 theme.Reduced()。
	Reduced func() bool
	// ClipOverflow 为真时裁切超出当前平滑高度的内容，避免盖住下方兄弟行（如「等着接话」）。
	ClipOverflow bool
	// WatchWhenIdle 为真时即使挂载瞬态 Live 为 false 仍监听 Live，待首次变真再按需启动帧循环（稳态零空转）。
	WatchWhenIdle bool
	// StartFromZero 为真时新挂载的行首帧以 0 高度起步并经同一套阻尼弹簧平滑长高（避免外层 RevealEntrance 叠加扣高与双重裁切）。
	StartFromZero bool
	// OnPinWrite 可选：观测平滑固定高度写入（用于回归测试核验离底零每帧改写）。
	OnPinWrite func(key string, h float32)
	// OnSpill 可选：正文画出容器底边多少（像素），追平后为 0；下方内容据此让位，不会压在正在出现的字上。
	OnSpill func(px float32)
	// FadeBg 可选：ClipOverflow 底边柔化渐隐条的底色（默认 cur.Shell，与主区滚动渐隐一致，零离屏层以防长回复超纹理上限）。
	FadeBg func(theme.Palette) s.Color
	// FadeTopOffset 可选：渐隐可用高度从该顶部偏移（如头部下沿）开始算起，避免盖住头像和名字行。
	FadeTopOffset float32
	// FadeInsetLeft 可选：渐隐条左侧缩进（如头像宽度加间距），避免盖住左侧头像列。
	FadeInsetLeft float32
	// MaxReleasePxPerMs 可选：释放层推进速率上限（像素/毫秒；<=0 不限速），
	// 用于在流尾突发多行集中到达时经临界阻尼弹簧平抑单帧位移尖峰。
	MaxReleasePxPerMs float64
	// Body 构建实际内容并返回其根元素。
	Body func() ui.Element
}

type replyGrowth struct {
	natural, release, flow, gap                           float64
	enterTarget                                           float64
	measured, seenLive, catching, waitingHeight, entering bool
	stage1, ramp                                          Spring
	at, flowAt, since, lastGrow, endedAt                  time.Time
}

func followStiffness(rate float64) float64 {
	return min(1/followTauMinMs, max(1/followTauMaxMs, 3*rate/followChaseLag))
}

// FollowReleaseSpeed 返回释放层此刻的放出速率（像素/毫秒）。
func FollowReleaseSpeed(rate, buffered, gap float64, live bool) float64 {
	if rate >= followReleaseFastRate {
		return rate + buffered/FollowReleaseMs
	}
	if !live {
		return rate + buffered/followReleaseTailMs
	}
	window := max(FollowReleaseMs, min(followGapMaxMs, gap))
	return max(rate, min(buffered, min(followChaseLag, rate*window))/window) + max(0.0, buffered-min(followChaseLag, rate*window))/FollowReleaseMs
}

func setBoolIfChanged(sig *ui.Signal[bool], v bool) {
	if sig.Peek() != v {
		sig.Set(v)
	}
}

// watchSpill 持续报告正文画出容器底边多少；裁切溢出时没有内容露在外面，无需报告。
func watchSpill(spec GrowingReplySpec, bodySize ui.Reader[ui.Size], pinnedH ui.Reader[float32]) {
	if spec.OnSpill == nil || spec.ClipOverflow {
		return
	}
	ui.Watch(func() float32 {
		if h := pinnedH.Get(); h >= 0 {
			return max(0, bodySize.Get().Height-h)
		}
		return 0
	}, func(px, _ float32) { spec.OnSpill(px) })
	ui.OnCleanup(func() { spec.OnSpill(0) })
}

// GrowingReply 渲染一段平滑增高的回复容器，返回「高度已追平（settled）」的响应式只读信号。
// 挂载时若 Live 为 false 且未开启 WatchWhenIdle 或 StartFromZero，立即返回已就绪信号且零帧循环开销。
func GrowingReply(spec GrowingReplySpec) ui.Reader[bool] {
	isFollowing := func() bool { return spec.Follow == nil || ui.Untrack(spec.Follow) }
	reducedReader := spec.Reduced
	if reducedReader == nil {
		// 挂载期缓存 theme.Reduced() 读取器，避免 OnFrame 逐帧重取并分配闭包。
		reducedReader = theme.Reduced()
	}
	isReduced := func() bool {
		return ui.Untrack(reducedReader)
	}
	initLive := spec.Live != nil && ui.Untrack(spec.Live)
	enterZero := spec.StartFromZero && isFollowing() && !isReduced()
	initPin := float32(-1)
	if enterZero {
		initPin = 0
	}
	settledSig, pinnedHSig := ui.NewSignal(!initLive && !enterZero), ui.NewSignal(initPin)
	setPinnedH := func(v float32) {
		if pinnedHSig.Peek() != v {
			pinnedHSig.Set(v)
			if spec.OnPinWrite != nil {
				spec.OnPinWrite(spec.Key, v)
			}
		}
	}
	wrap := ui.Column().Key(spec.Key).Style(s.Width(s.Fill), s.Dynamic(func() s.Attr {
		h := pinnedHSig.Get()
		if h < 0 {
			return s.Attr{}
		}
		if spec.ClipOverflow {
			return s.Of(s.Height(s.Px(h)), s.Overflow(s.ClipY))
		}
		return s.Height(s.Px(h))
	}))
	var host ui.Element
	wrap.Children(func() {
		host = ui.Column().Key(spec.Key+"-body").Style(s.Width(s.Fill), s.NoShrink(true))
		host.Children(func() {
			if spec.Body != nil {
				if el := spec.Body(); el.Valid() {
					el.Style(s.NoShrink(true))
				}
			}
		})
		if spec.ClipOverflow {
			pal := theme.Reader()
			hostSize := host.Size()
			fadeH := ui.NewMemo(func() float32 {
				h := pinnedHSig.Get()
				avail := h - spec.FadeTopOffset
				if h <= 8 || avail <= 2 {
					return 0
				}
				rem := hostSize.Get().Height - h
				if rem <= 0.5 {
					return 0
				}
				// 底缘渐隐随剩余未展开高度平滑收敛到 0，且仅作用在正文高度内，避免盖住头像名字行与尾帧突变。
				return min(float32(22), avail*0.42, rem)
			})
			ui.Show(func() bool { return fadeH.Get() > 0.5 }, func() {
				fadeBox := ui.Box().Key(spec.Key+"-fade").Style(
					s.Position(s.Absolute), s.Bottom(0), s.Left(spec.FadeInsetLeft), s.Right(0), s.ZIndex(20),
					s.Height(func() s.Length { return s.Px(fadeH.Get()) }),
				).IgnoreInput(true)
				fadeBox.Draw(func(painter *ui.Painter, r ui.Rect) {
					cur := pal.Peek()
					bg := cur.Shell
					if spec.FadeBg != nil {
						bg = spec.FadeBg(cur)
					}
					if bg.A > 0 {
						painter.FillGradient(r, growingReplyFadeGrad(bg), 0)
					}
				})
				theme.RepaintOn(fadeBox, pal)
			})
		}
	})
	if !initLive && !spec.WatchWhenIdle && !enterZero {
		return settledSig
	}
	watchSpill(spec, host.Size(), pinnedHSig)
	st := &replyGrowth{seenLive: initLive || enterZero, measured: enterZero, catching: enterZero, waitingHeight: enterZero, entering: enterZero}
	resetGrowth := func(clearSeen bool) {
		st.stage1 = Spring{At: st.natural}
		st.ramp = Spring{At: st.natural}
		st.release = st.natural
		st.catching = false
		st.seenLive = st.seenLive && !clearSeen
	}
	var step func(time.Time) bool
	loop := ui.OnFrame(func(f ui.Frame) bool { return step != nil && step(f.Now) })
	loop.Stop()
	step = func(now time.Time) bool {
		live := spec.Live != nil && ui.Untrack(spec.Live)
		if live {
			st.seenLive, st.endedAt = true, time.Time{}
		} else if st.seenLive && st.endedAt.IsZero() {
			st.endedAt = now
		}
		output := live || (st.seenLive && now.Sub(st.endedAt) < followTail)
		if host.Valid() && host.LayoutBounds().H > 0 {
			measured := float64(host.LayoutBounds().H)
			if st.measured {
				st.addFlow(now, measured-st.natural)
			} else {
				st.stage1 = Spring{At: measured}
				st.ramp = Spring{At: measured}
				st.release = measured
			}
			st.natural, st.measured, st.waitingHeight = measured, true, false
		}
		if st.waitingHeight {
			if !isFollowing() || isReduced() {
				st.waitingHeight = false
				setPinnedH(-1)
				setBoolIfChanged(settledSig, !live)
				return false
			}
			setPinnedH(0)
			setBoolIfChanged(settledSig, false)
			return true
		}
		natural, dt := st.natural, 16.0
		if !st.at.IsZero() {
			dt = min(50, max(0, float64(now.Sub(st.at))/float64(time.Millisecond)))
		}
		st.at = now
		if !isFollowing() {
			resetGrowth(!output)
			setPinnedH(-1)
			setBoolIfChanged(settledSig, !live)
			return false
		}
		settled, pinned, pending := true, false, natural-st.ramp.At
		active := output || (st.catching && pending >= 0.5 && pending <= followJumpMax)
		// 新行首高与首段初始内容（<=180px）复用 RevealRowsTauMs 双级临界阻尼，柔和起步且避免碰底瞬间加速度突跳。
		if st.entering && natural > 0 {
			if st.enterTarget == 0 {
				st.enterTarget = natural
			} else if natural > 180 {
				st.entering = false
			}
		}
		// 流式输出期间临时块重排导致高度小幅回缩（<=48px）时维持单调高水位防整屏下坠抖动，待输出结束再贴合真实高。
		if st.measured && live && !isReduced() && pending < 0 && -pending <= shrinkHoldMaxPx {
			pinned = true
		} else if !st.measured || !active || isReduced() || pending < 0 || pending > followJumpMax {
			st.entering = false
			resetGrowth(!output)
		} else if st.entering && natural > 0 && pending >= 0.5 {
			omega := 1.0 / RevealRowsTauMs
			AdvanceSpring(&st.stage1, natural, omega, dt)
			AdvanceSpring(&st.ramp, st.stage1.At, 2*omega, dt)
			if st.ramp.At > natural {
				st.ramp = Spring{At: natural}
			}
			st.release = st.ramp.At
			if natural-st.ramp.At < 0.5 {
				st.entering = false
				resetGrowth(!output)
				pinned = live
			} else {
				settled, pinned, st.catching = false, true, true
			}
		} else {
			rate := st.outputRate(now)
			omega := followStiffness(rate)
			if natural > st.release {
				buffered, adv := natural-st.release, 0.0
				switch {
				case rate >= followReleaseFastRate:
					adv = (buffered + rate*FollowReleaseMs) * (1 - math.Exp(-dt/FollowReleaseMs))
				case !live:
					adv = (buffered + rate*followReleaseTailMs) * (1 - math.Exp(-dt/followReleaseTailMs))
				default:
					adv = FollowReleaseSpeed(rate, buffered, st.gap, live) * dt
				}
				if spec.MaxReleasePxPerMs > 0 && dt > 0 {
					// 在释放层而非弹簧位置直接限速，既压住尾段突发尖峰，又保持临界阻尼弹簧速度连续无硬折点。
					adv = min(adv, spec.MaxReleasePxPerMs*dt)
				}
				st.release += min(buffered, adv)
			} else {
				st.release = natural
			}
			// 两级临界阻尼串联（stage1@omega -> ramp@2*omega）全部收敛在容器内部，
			// 兼具 C2 连续平滑度与零外层滚动下压（绝不把新行压进底部输入区背面）。
			if st.release > st.stage1.At || st.stage1.Speed > 0 {
				AdvanceSpring(&st.stage1, st.release, omega, dt)
			}
			if st.stage1.At > natural {
				st.stage1 = Spring{At: natural}
			}
			if st.stage1.At > st.ramp.At || st.ramp.Speed > 0 {
				AdvanceSpring(&st.ramp, st.stage1.At, 2*omega, dt)
			}
			if st.ramp.At > natural {
				st.ramp = Spring{At: natural}
			}
			pinned = true
			if natural-st.ramp.At >= 0.5 {
				settled, st.catching = false, true
			} else {
				resetGrowth(!output)
				pinned = live
			}
		}
		nextPin := float32(-1)
		if pinned {
			// 保留亚像素浮点高度，消除 1px 整数取整在匀速慢流下制造的 2-2-2-1 台阶抖动与高频变向。
			nextPin = float32(st.ramp.At)
		}
		setPinnedH(nextPin)
		setBoolIfChanged(settledSig, settled)
		return !settled || live
	}
	ensureLoop := func() {
		if host.Valid() && !loop.Running() && isFollowing() {
			loop.Start()
		}
	}
	if initLive || enterZero {
		ensureLoop()
	}
	// 仅在仍在输出或高度尚未追平时挂载 AfterFrame 与 Follow 监听，确保已落定历史行零每帧回调。
	watchActive := ui.NewSignal(initLive || enterZero)
	syncWatchActive := func(live bool) {
		setBoolIfChanged(watchActive, live || !settledSig.Peek())
	}
	ui.Show(watchActive.Get, func() {
		ui.AfterFrame(func() {
			if !host.Valid() {
				return
			}
			if h := host.LayoutBounds().H; isFollowing() && st.seenLive && !loop.Running() && h > 0 && math.Abs(float64(h)-st.natural) >= 0.5 {
				ensureLoop()
			}
		})
		if spec.Follow != nil {
			ui.Watch(spec.Follow, func(follow, _ bool) {
				if !follow {
					loop.Stop()
					resetGrowth(false)
					setPinnedH(-1)
					if spec.Live == nil || !ui.Untrack(spec.Live) {
						setBoolIfChanged(settledSig, true)
						syncWatchActive(false)
					}
					return
				}
				if host.Valid() && host.LayoutBounds().H > 0 {
					st.natural, st.measured = float64(host.LayoutBounds().H), true
				}
				resetGrowth(false)
				st.at = time.Time{}
				if st.seenLive || (spec.Live != nil && ui.Untrack(spec.Live)) {
					ensureLoop()
				}
			})
		}
	})
	if spec.Live != nil {
		ui.Watch(spec.Live, func(live, prev bool) {
			if live && !prev && isFollowing() && host.Valid() {
				if h := float64(host.LayoutBounds().H); h > 0 && (!st.seenLive || pinnedHSig.Peek() < 0) {
					// 从等待态切入实时输出的那一拍立刻锁定旧高度，防止切换首帧直接画出增高后的自然高度。
					st.natural = h
					st.release = h
					st.stage1 = Spring{At: h}
					st.ramp = Spring{At: h}
					st.measured = true
					st.seenLive = true
					st.waitingHeight = false
					st.at = time.Time{}
					setPinnedH(float32(h))
				}
			}
			if live {
				syncWatchActive(true)
			}
			if live || st.seenLive {
				ensureLoop()
			}
		})
	}
	ui.Watch(settledSig.Get, func(settled, _ bool) {
		if settled && (spec.Live == nil || !ui.Untrack(spec.Live)) {
			syncWatchActive(false)
		}
	})
	ui.OnCleanup(loop.Stop)
	return settledSig
}

func growingReplyFadeGrad(base s.Color) ui.LinearGradient {
	return ui.LinearGradient{
		Angle: 0,
		Stops: []ui.GradientStop{
			{Color: base.Alpha(1.00), At: 0.00},
			{Color: base.Alpha(0.58), At: 0.52},
			{Color: base.Alpha(0.00), At: 1.00},
		},
	}
}

func (st *replyGrowth) addFlow(now time.Time, grew float64) {
	kept, added := 0.0, 0.0
	if !st.flowAt.IsZero() {
		kept = st.flow * math.Exp(-float64(now.Sub(st.flowAt))/float64(time.Millisecond)/followFlowTauMs)
	}
	if grew >= 1 {
		added = min(grew, followChaseMax)
	}
	if added > 0 {
		if kept < 1 {
			st.since, st.gap, st.lastGrow = now, 0, time.Time{}
		}
		if !st.lastGrow.IsZero() {
			if iv := float64(now.Sub(st.lastGrow)) / float64(time.Millisecond); iv > followGapResetMs {
				st.gap = 0
			} else if iv > 0 && st.gap == 0 {
				st.gap = min(followGapMaxMs, iv)
			} else if iv > 0 {
				st.gap += followGapAlpha * (min(followGapMaxMs, iv) - st.gap)
			}
		}
		st.lastGrow = now
	}
	st.flow, st.flowAt = kept+added, now
}

func (st *replyGrowth) outputRate(now time.Time) float64 {
	if st.flowAt.IsZero() {
		return 0
	}
	elapsed := max(150, float64(now.Sub(st.since))/float64(time.Millisecond))
	return st.flow * math.Exp(-float64(now.Sub(st.flowAt))/float64(time.Millisecond)/followFlowTauMs) / (followFlowTauMs * (1 - math.Exp(-elapsed/followFlowTauMs)))
}
