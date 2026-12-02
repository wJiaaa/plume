// motion_reveal.go 实现分段切换器、平滑折叠块、临界阻尼弹簧与流式行露出动画容器。
package main

import (
	"fmt"
	"math"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

	"plume/internal/ui/theme"
)

// segmentedState 是分段器指示块的状态：satin 的双沿差速液态指示器。
type segmentedState struct {
	edge motion.EdgeTrack
}

// plumeSegmented 是 Plume 的分段器：无外描边，2px 同心内衬，compact（24px）与常规（30px）两档。
// 选中块用 satin 的 EdgeTrack：前缘先伸向目标，后缘稍后跟上，落定时轻压一下；途中再点会从当前位置续接。
// 指示块在 Draw 里按 painter.Now() 推进，动画帧只重绘。
func plumeSegmented(c *ui.Context, key string, selected *int, labels []string, compact, reduced bool, p palette) (changed bool) {
	n := len(labels)
	if n == 0 {
		return false
	}
	if *selected < 0 || *selected >= n {
		*selected = 0
	}

	outerR := p.rBtn
	trackH := float32(30)
	cellH := float32(26)
	padX := float32(12)
	fontSize := float32(12.5)
	if compact {
		trackH = 24
		cellH = 20
		padX = 8
		fontSize = 11.5
		outerR = p.rSM
	}
	railR := max(float32(0), outerR-2)

	track := ui.Row(c.Key(key)).Height(trackH).Padding(2).Gap(2).Radius(outerR).Background(p.ink.Alpha(0.06)).AlignItems(ui.Center)
	st := ui.Local(track, "plume-seg", func() segmentedState { return segmentedState{} })
	trackRect := track.Bounds()

	itemRects := make([]ui.Rect, n)
	track.Children(func() {
		for i, label := range labels {
			act := *selected == i
			btn := ui.ButtonBase(c.Key(fmt.Sprintf("%s-opt-%d", key, i))).Height(cellH).Padding(0, padX).Radius(railR).
				Center().Cursor(ui.CursorPointer).Label(label)
			fg := p.inkMuted
			if act || btn.Hovered() {
				fg = p.ink
			}
			btn.Children(func() {
				ui.Text(c, label).FontSize(fontSize).FontWeight(500).TextColor(fg).SingleLine()
			})
			itemRects[i] = btn.Bounds()
			if btn.Clicked() && *selected != i {
				*selected = i
				changed = true
			}
		}
	})

	current := *selected
	target := itemRects[current]
	if target.W <= 0 || trackRect.W <= 0 {
		// 第一次构建还没有布局，下一帧再画指示块。
		return changed
	}
	left := target.X - trackRect.X
	right := left + target.W
	// 点击当帧就起跑，不等到 Draw。
	st.edge.Sync(c.Now(), current, left, right, reduced, true)
	track.Draw(func(painter *ui.Painter, tr ui.Rect) {
		now := painter.Now()
		st.edge.Sync(now, current, left, right, reduced, true)
		l, r, scaleY, moving := st.edge.Sample(now)
		if moving {
			painter.AnimationFrame()
		}
		if r-l < 2 {
			return
		}
		h := (tr.H - 4) * scaleY
		kr := ui.Rect{X: tr.X + l, Y: tr.Y + (tr.H-h)/2, W: r - l, H: h}
		d := p.darkMix
		if shadowAlpha := 0.14 * (1 - d); shadowAlpha > 0.005 {
			painter.Shadow(kr, railR, 0, 1, 2.5, 0, ui.RGBA(0, 0, 0, shadowAlpha))
		}
		painter.Fill(kr, p.shell.MixOklab(p.elevated, d), railR)
		if strokeAlpha := 0.06 * (1 - d); strokeAlpha > 0.005 {
			painter.Stroke(kr, p.ink.Alpha(strokeAlpha), railR, 0.5)
		}
	})
	return changed
}

// plumeCollapseTransition 对齐旧 Plume Collapse：展开 220ms 柔和淡入上浮；
// 正常流中收起/移除不做退出残影，避免下方兄弟容器上移时重叠。
func plumeCollapseTransition() ui.ElementTransition {
	return ui.ElementTransition{
		Duration: 220 * time.Millisecond,
		Ease:     easePlumeOut,
		Enter:    &ui.Motion{Y: -4, Opacity: 0},
	}
}

// plumeCollapsibleBlock 用 satin 的折叠过渡做常规分组/说明块的展开收起（高度同步过渡）。
func plumeCollapsibleBlock(c *ui.Context, key string, open, reduced bool, body func()) {
	ui.Column(c.Key(key)).FillWidth().Clip().Children(func() {
		if !open {
			return
		}
		inner := ui.Column(c.Key(key + "-inner")).FillWidth()
		if !reduced {
			transition := motion.Collapse()
			transition.Height = true
			theme.ApplyMotion(inner, transition)
		}
		inner.Children(body)
	})
}

// plumeCollapse 对齐旧 Plume Collapse（scroll.css .plume-reveal）：展开、收起时高度在 300ms 里长出、收回
// （--plume-t-slow），透明度 200ms（--plume-t-base），同用 --plume-e-out；下面的行跟着平滑推开、收拢。
// 收起时内容留到高度归零才放掉。外层在收起时也一直构建：动画从它记着的 0 起步，第一次点开才有过程；
// 打开着第一次构建（翻回来看历史）时原样出现，不演。
// 返回上一帧露出的高度：开关收起时用它给转录末尾垫空白（见 sessionView.holdTranscript）。
func plumeCollapse(c *ui.Context, key string, open, reduced bool, fn func()) float32 {
	target := float32(0)
	if open {
		target = 1
	}
	clip := ui.Column(c.Key(key)).FillWidth().Shrink(0)
	grow := clip.AnimateTo("collapse-grow", target, animOrInstant(ui.Animation{Duration: plumeDurationSlow, Ease: easePlumeOut}, reduced))
	fade := clip.AnimateTo("collapse-fade", target, animOrInstant(ui.Animation{Duration: plumeDurationBase, Ease: easePlumeOut}, reduced))
	if !open && grow == 0 {
		return 0
	}
	shown := clip.Bounds().H
	clip.Opacity(fade)
	var body ui.Element
	clip.Children(func() {
		body = ui.Column(c.Key(key + "-body")).FillWidth().Shrink(0)
		body.Children(fn)
	})
	if grow < 1 {
		// 过渡中内容脱离文档流按自身高度排（同旧版 grid 行里 min-height: 0 的内容不被压扁），
		// 外层只裁切；不然里面定高的块（读文件的编辑器框）会跟着被压扁、还自己滚动。
		// 内容上一帧的高度：刚展开时是 0，下一帧量到真高再随进度长出来。
		body.Absolute().Top(0).Left(0).Right(0)
		clip.ClipY().Height(grow * body.Bounds().H)
	}
	return shown
}

type critSpring struct {
	at    float64
	speed float64
}

// advanceCritSpring 对齐 Electron packages/client/ui/src/scroll/spring.ts：
// 临界阻尼弹簧朝 target 推进 dtMs 毫秒的精确解析解，步长再大也不会过冲或发散。
func advanceCritSpring(s *critSpring, target, omega, dtMs float64) {
	offset := s.at - target
	decay := math.Exp(-omega * dtMs)
	pull := s.speed + omega*offset
	s.at = target + (offset+pull*dtMs)*decay
	s.speed = (s.speed - omega*pull*dtMs) * decay
}

type revealRowsState struct {
	initialized bool
	seenRows    int
	pendingRows int
	lastTotalH  float64
	ramp        critSpring
	shown       critSpring
	lastAt      time.Time
	active      bool
}

const (
	// revealRowsTauMs 对齐 Electron scroll/reveal.ts REVEAL_TAU（70ms）：
	// 前一级弹簧时间常数 70ms，后一级 35ms（2*omega），连续来行时速度无缝衔接不落零。
	revealRowsTauMs = 70.0
)

// plumeRevealRows 对齐 Electron packages/client/ui/src/scroll/reveal.ts（useRevealRows）：
// 整张工具卡片共用同一个负底裁切露出量 + 双级串联临界阻尼弹簧（ramp → shown），
// 而不是每行独立起停的高度曲线：连续工具调用到来时把新增高度直接叠加到两级弹簧上，
// 位置、速度与加速度全程连续，消除“来一行顶一下、停一下”；打开历史卡片或减少动态效果时首帧满高显示。
func plumeRevealRows(c *ui.Context, key string, rowCount int, live, reduced bool, fn func()) {
	clip := ui.Column(c.Key(key)).FillWidth().Shrink(0)
	st := ui.Local(clip, "reveal-rows", func() revealRowsState { return revealRowsState{} })

	var inner ui.Element
	clip.Children(func() {
		inner = ui.Column(c.Key(key + "-inner")).FillWidth().Shrink(0)
		inner.Children(fn)
	})

	now := c.Now()
	innerH := float64(inner.Bounds().H)

	if reduced {
		st.initialized = true
		st.seenRows = rowCount
		st.pendingRows = 0
		st.lastTotalH = innerH
		st.ramp = critSpring{}
		st.shown = critSpring{}
		st.lastAt = now
		st.active = false
		return
	}

	if !st.initialized {
		st.initialized = true
		st.seenRows = rowCount
		st.lastTotalH = innerH
		st.lastAt = now
		return
	}

	// 新行刚追加的那一帧，inner.Bounds().H 仍是上一帧的旧高：先标记待吸收并按旧高度锁住外框，
	// 下一帧量到真实新高后把增量无缝叠加到两级弹簧里（对齐 Electron useLayoutEffect 先藏新行）。
	if rowCount > st.seenRows {
		if live && st.lastTotalH > 0 {
			st.pendingRows += rowCount - st.seenRows
			st.active = true
			if st.lastAt.IsZero() {
				st.lastAt = now
			}
			c.AnimationFrame()
		} else {
			st.lastTotalH = innerH
		}
		st.seenRows = rowCount
	} else if rowCount < st.seenRows {
		st.seenRows = rowCount
		st.pendingRows = 0
		st.lastTotalH = innerH
		st.ramp = critSpring{}
		st.shown = critSpring{}
		st.active = false
		st.lastAt = now
		return
	}

	if !st.active {
		if innerH > 0 {
			st.lastTotalH = innerH
		}
		st.lastAt = now
		return
	}

	// 下一帧量到 inner 新高度后，把多出来的高度加进两级弹簧（不破坏当前速度）。
	if st.pendingRows > 0 && innerH > st.lastTotalH+0.5 {
		added := innerH - st.lastTotalH
		st.ramp.at += added
		st.shown.at += added
		st.lastTotalH = innerH
		st.pendingRows = 0
	}

	dtMs := float64(now.Sub(st.lastAt)) / float64(time.Millisecond)
	if dtMs > 50 {
		dtMs = 50
	}
	st.lastAt = now

	if st.pendingRows == 0 && dtMs > 0 {
		omega := 1.0 / revealRowsTauMs
		advanceCritSpring(&st.ramp, 0, omega, dtMs)
		advanceCritSpring(&st.shown, st.ramp.at, 2*omega, dtMs)
		if st.shown.at < 0.5 && st.ramp.at < 0.5 {
			st.ramp = critSpring{}
			st.shown = critSpring{}
			st.active = false
			st.lastTotalH = innerH
			return
		}
	}

	visibleH := max(0.0, st.lastTotalH-st.shown.at)
	inner.Absolute().Top(0).Left(0).Right(0)
	clip.ClipY().Height(float32(visibleH))
	c.AnimationFrame()
}
