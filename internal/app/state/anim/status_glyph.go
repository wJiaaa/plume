// status_glyph.go 提供状态图标槽位与只描一次的对勾，工具行和后台任务面板共用。跑完时转圈缩放淡换成对勾或叉，两处样子一致；
// 开了「减少动效」就直接换，对勾也直接画全。
package anim

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/motion"
	"plume/internal/ui/tokens/theme"
)

const (
	// glyphSwapDur 是换图标时新图标放大淡入的时长；旧图标用 glyphSwapExitDur 更快地缩小淡出，两者叠在一起不显得拖沓。
	glyphSwapDur     = 200 * time.Millisecond
	glyphSwapExitDur = 140 * time.Millisecond
	// glyphSwapScale 是换图标时缩到的大小：缩得够小才看得出是换了个图标，又不至于像整个消失。
	glyphSwapScale float32 = 0.5
	// CheckDrawDur 是对勾描一次的时长，与计划卡完成步骤的对勾一致。
	CheckDrawDur = 220 * time.Millisecond
	// checkSplit 是对勾短边占整笔的比例（Lucide check 两段长度 5√2 : 11√2）。
	checkSplit float32 = 5.0 / 16.0
)

// GlyphSlot 在 size×size 的槽位里画 read 给出的那个图标，render 负责按键画出图标。键变了，旧图标缩小淡出、新图标从小放大淡入，
// 两者叠在同一处，旁边的字不会被挤动；槽位刚建好时的第一个图标不动（列表从历史画出来时不闪）。render 的 entering 为真表示
// 这是中途换上来的图标，比如对勾这时要描一次。reduced 为真时直接换。
func GlyphSlot(key string, size float32, read func() string, reduced func() bool, render func(k string, entering bool)) {
	mounted := false
	ui.Box().Key(key).Style(s.Width(size), s.Height(size), s.NoShrink(true)).Children(func() {
		ui.DynamicOn(read, func(k string) {
			entering := mounted
			mounted = true
			if k == "" {
				return
			}
			ui.Box().Style(
				s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Bottom(0),
				s.Align(s.Center), s.Justify(s.Center),
				glyphSwapAttr(reduced != nil && ui.Untrack(reduced)),
			).Children(func() { render(k, entering) })
		})
	})
}

// glyphSwapAttr 是槽位里每个图标的出入场：入场 200ms 从 0.5 倍放大淡入，退场 140ms 缩小淡出；减少动效时不加任何过渡。
func glyphSwapAttr(reduced bool) s.Attr {
	if reduced {
		return ui.Animate(nil)
	}
	small := s.Of(s.Scale(glyphSwapScale), s.Opacity(0))
	return theme.MotionAttr(motion.Spec{
		Transition: ui.Transition{
			Animation: ui.Animation{Duration: glyphSwapDur, Ease: theme.EasePlumeOut},
			Opacity:   true, Pose: true,
			ExitDuration: glyphSwapExitDur, ExitEase: motion.EaseIn,
		},
		Enter: small, Exit: small, HasEnter: true, HasExit: true,
	})
}

// DrawCheck 画一个对勾，线宽与同尺寸的线性图标一致。draw 为真时从左下往右上描一次（220ms），否则直接画全；
// 减少动效时也直接画全。
func DrawCheck[C ColorValue](size float32, colVal C, draw, reduced bool) {
	readCol, _, _ := colorValueReader(colVal)
	animate := draw && !reduced && !theme.Peek().Reduced
	start := float32(1)
	if animate {
		start = 0
	}
	prog := ui.NewAnimated(start, ui.Animation{Duration: CheckDrawDur, Ease: theme.EasePlumeOut})
	box := ui.Box().Style(s.Width(size), s.Height(size), s.NoShrink(true))
	theme.RepaintOnTheme(box)
	ui.Watch(prog.Get, func(_, _ float32) { box.Repaint() })
	if animate {
		prog.Set(1)
	}
	box.Draw(func(painter *ui.Painter, r ui.Rect) {
		paintCheck(painter, r, ui.Untrack(readCol), prog.Peek())
	})
}

// paintCheck 按 Lucide check（24 格里 4,12 → 9,17 → 20,6）画对勾，prog 是描到的比例。
func paintCheck(painter *ui.Painter, r ui.Rect, col s.Color, prog float32) {
	prog = min(float32(1), max(float32(0), prog))
	if prog <= 0.01 {
		return
	}
	k := min(r.W, r.H) / 24
	ox, oy := r.X+(r.W-24*k)/2, r.Y+(r.H-24*k)/2
	p0x, p0y := ox+4*k, oy+12*k
	p1x, p1y := ox+9*k, oy+17*k
	p2x, p2y := ox+20*k, oy+6*k
	path := (&ui.Path{}).MoveTo(p0x, p0y).Cap(ui.RoundCap).Join(ui.RoundJoin)
	if prog <= checkSplit {
		t := prog / checkSplit
		path.LineTo(theme.Lerp(p0x, p1x, t), theme.Lerp(p0y, p1y, t))
	} else {
		t := (prog - checkSplit) / (1 - checkSplit)
		path.LineTo(p1x, p1y)
		path.LineTo(theme.Lerp(p1x, p2x, t), theme.Lerp(p1y, p2y, t))
	}
	painter.StrokePath(path, max(float32(1.2), 2*k), col)
}
