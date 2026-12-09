// divider.go 渲染双分屏 9px 拖拽热区、指针跟随 3×30px 握把、双击复位及键盘微调（MyGo 1.0 OnPointer + Signals）。
package splitview

import (
	"math"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/anim"
	"plume/internal/infra/locales"
	splitdomain "plume/internal/plugin/builtin/splitview"
	"plume/internal/ui/tokens/theme"
)

const (
	splitGripWidth  float32 = 3
	splitGripHeight float32 = 30
)

// buildDividerHitZone 渲染 9px 分割线拖拽热区（左 1px + 右 8px 避让左屏滚动条），
// 使用 1.0 OnPointer 完整处理 0px 单击、拖拽改比例、双击复位 0.5 与 PointerCancel 回滚清态。
func (p *Plugin) buildDividerHitZone(
	r ui.Reader[theme.Palette],
	readMsgs func() locales.Messages,
	layMemo *ui.Memo[splitdomain.Layout],
	stageW func() float32,
	reducedFn func() bool,
) {
	hoveredSig := ui.NewSignal(false)
	focusedSig := ui.NewSignal(false)
	draggingSig := ui.NewSignal(false)

	hit := ui.Box().Key("split-divider-hit").Ref(&p.drag.handle).Style(
		s.Position(s.Absolute),
		s.Left(func() s.Length {
			return s.Offset(max(float32(0), layMemo.Get().DividerX-splitdomain.DragHitLeft))
		}),
		s.Top(0), s.Bottom(0),
		s.Width(splitdomain.DragHitWidth),
		s.ZIndex(25),
		s.Cursor(s.CursorResizeColumn),
	).Focusable().Role(ui.RoleSplitter).Label(func() string { return readMsgs().SplitDividerLabel() })
	theme.RepaintOn(hit, r)

	hit.OnHover(func(in bool) {
		hoveredSig.Set(in)
		hit.Repaint()
	})
	hit.OnFocus(func(in bool) {
		focusedSig.Set(in)
		hit.Repaint()
	})
	hit.OnPointerMove(func(_, py float32) {
		p.drag.pointerY = py
		p.drag.hasPointerY = true
		hit.Repaint()
	})
	hit.OnPointer(func(ev ui.PointerEvent) {
		switch ev.Kind {
		case ui.PointerPress:
			if ev.Button != 0 {
				return
			}
			p.drag.pointerY = ev.Y
			p.drag.hasPointerY = true
			if ev.Clicks >= 2 {
				p.drag.reset()
				draggingSig.Set(false)
				p.setMemoryShare(splitdomain.DefaultShare)
				return
			}
			curLay := ui.Untrack(layMemo.Get)
			p.drag.active = true
			p.drag.started = false
			p.drag.dirty = false
			p.drag.startWinX = ev.Window.X
			p.drag.startLeftW = curLay.LeftWidth
			p.drag.startShare = curLay.Share
			p.drag.deltaX = 0
		case ui.PointerMove:
			if !p.drag.active {
				return
			}
			p.drag.pointerY = ev.Y
			p.drag.hasPointerY = true
			p.drag.deltaX = ev.Window.X - p.drag.startWinX
			if !p.drag.started && math.Abs(float64(p.drag.deltaX)) > 1 {
				p.drag.started = true
				draggingSig.Set(true)
			}
			if p.drag.started {
				next := p.ctrl.ApplyDrag(p.drag.startLeftW, p.drag.deltaX, stageW())
				p.drag.dirty = true
				if p.app != nil {
					p.app.ChatSplit.Share = next
				}
				p.bumpUI()
				hit.Repaint()
			}
		case ui.PointerRelease:
			if !p.drag.active {
				return
			}
			wasStarted := p.drag.started
			wasDirty := p.drag.dirty
			p.drag.reset()
			draggingSig.Set(false)
			if wasDirty {
				p.setMemoryShare(p.ctrl.Share())
			}
			if !wasStarted {
				hit.Focus()
			}
			hit.Repaint()
		case ui.PointerCancel:
			if p.drag.active && p.drag.dirty {
				p.setMemoryShare(p.drag.startShare)
			}
			p.drag.reset()
			draggingSig.Set(false)
			hit.Repaint()
		}
	})
	ui.OnCleanup(func() {
		p.drag.reset()
	})

	hit.OnKey(func(ev ui.KeyEvent) bool {
		if !focusedSig.Peek() {
			return false
		}
		w := stageW()
		switch {
		case ev.Mods == ui.Shift && ev.Key == ui.KeyLeft:
			p.stepMemoryShare(w, -splitdomain.KeyboardFastStepPx)
			return true
		case ev.Mods == 0 && ev.Key == ui.KeyLeft:
			p.stepMemoryShare(w, -splitdomain.KeyboardStepPx)
			return true
		case ev.Mods == ui.Shift && ev.Key == ui.KeyRight:
			p.stepMemoryShare(w, splitdomain.KeyboardFastStepPx)
			return true
		case ev.Mods == 0 && ev.Key == ui.KeyRight:
			p.stepMemoryShare(w, splitdomain.KeyboardStepPx)
			return true
		case ev.Mods == 0 && ev.Key == ui.KeyHome:
			p.setMemoryShare(splitdomain.DefaultShare)
			return true
		default:
			return false
		}
	})

	gripAlpha := theme.AnimateToOrJump(func() float32 {
		if hoveredSig.Get() || draggingSig.Get() || focusedSig.Get() {
			return 1
		}
		return 0
	}, anim.HoverFadeAnimation(), reducedFn)
	ui.Watch(gripAlpha.Get, func(_, _ float32) {
		hit.Repaint()
	})

	hit.DrawOver(func(painter *ui.Painter, rect ui.Rect) {
		alpha := gripAlpha.Peek()
		if alpha <= 0.005 {
			return
		}
		curPal := r.Peek()
		gripColor := curPal.InkFaint.Alpha(theme.Lerp(0.42, 0.52, curPal.DarkMix) * alpha)
		if draggingSig.Peek() || focusedSig.Peek() {
			gripColor = curPal.Accent.Alpha(alpha)
		}
		centerY := rect.Y + rect.H/2
		if p.drag.hasPointerY {
			centerY = rect.Y + p.drag.pointerY
		}
		minY := rect.Y + splitGripHeight/2 + 8
		maxY := rect.Y + rect.H - splitGripHeight/2 - 8
		if maxY >= minY {
			centerY = min(max(centerY, minY), maxY)
		}
		gripX := rect.X + splitdomain.DragHitLeft + (splitdomain.DividerWidth-splitGripWidth)/2
		gripRect := ui.Rect{
			X: gripX,
			Y: centerY - splitGripHeight/2,
			W: splitGripWidth,
			H: splitGripHeight,
		}
		painter.Fill(gripRect, gripColor, splitGripWidth/2)
	})
}

func (p *Plugin) stepMemoryShare(stageW, deltaPx float32) {
	next := p.ctrl.StepKeyboard(stageW, deltaPx)
	p.setMemoryShare(next)
}
