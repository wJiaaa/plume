// divider.go 渲染双分屏 9px 拖拽热区、指针跟随 3×30px 握把、双击复位及键盘微调（严格遵守 MyGo v0.10.0 拖拽清态契约）。
package splitview

import (
	"math"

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
// 完整遵守 MyGo v0.10.0 Dragged() 0px 单击防误触、!held 与 PressCanceled() 双路径清态契约。
func (p *Plugin) buildDividerHitZone(
	c *ui.Context,
	pal theme.Palette,
	m locales.Messages,
	lay splitdomain.Layout,
	stageW float32,
	reduced bool,
) {
	hitLeft := max(float32(0), lay.DividerX-splitdomain.DragHitLeft)
	hit := ui.Box(c.Key("split-divider-hit")).Absolute().Left(hitLeft).Top(0).Bottom(0).
		Width(splitdomain.DragHitWidth).ZIndex(25).Cursor(ui.CursorResizeColumn).
		Focusable().Role(ui.RoleSplitter).Label(m.SplitDividerLabel()).Tooltip(m.SplitDividerTooltip()).
		Bind(&p.drag.handle)

	hovered := hit.Hovered()
	focused := hit.Focused()
	doubleClicked := hit.DoubleClicked()
	canceled := hit.PressCanceled()
	dx, _, held := hit.Dragged()

	if _, py, ok := hit.PointerPosition(); ok {
		p.drag.pointerY = py
		p.drag.hasPointerY = true
	}

	dragSuppressed := false
	switch {
	case canceled:
		if p.drag.active && p.drag.dirty {
			// 被失焦或弹窗打断的拖拽回滚至起点比例，不落盘脏值。
			restored := p.ctrl.SetShare(p.drag.startShare)
			if p.app != nil {
				p.app.Prefs.ChatSplitRatio = restored
			}
		}
		p.drag.reset()
		dragSuppressed = true
	case doubleClicked:
		p.drag.reset()
		p.persistShare(splitdomain.DefaultShare)
		dragSuppressed = true
	case held:
		if !p.drag.active {
			p.drag.active = true
			p.drag.started = false
			p.drag.dirty = false
			p.drag.startLeftW = lay.LeftWidth
			p.drag.startShare = lay.Share
			p.drag.deltaX = 0
		}
		p.drag.deltaX += dx
		if !p.drag.started && math.Abs(float64(p.drag.deltaX)) > 1 {
			p.drag.started = true
		}
		if p.drag.started {
			next := p.ctrl.ApplyDrag(p.drag.startLeftW, p.drag.deltaX, stageW)
			p.drag.dirty = true
			if p.app != nil {
				p.app.Prefs.ChatSplitRatio = next
			}
		}
	default:
		// !held 是 MyGo v0.10.0 0px 单击与正常拖拽松手的必经清态路径。
		if p.drag.active {
			wasStarted := p.drag.started
			wasDirty := p.drag.dirty
			p.drag.reset()
			if wasStarted {
				dragSuppressed = true
			}
			if wasDirty {
				p.persistShare(p.ctrl.Share())
			}
		}
	}

	if !dragSuppressed && hit.Clicked() {
		p.drag.handle.Focus(c)
	}

	if focused {
		switch {
		case hit.Shortcut(ui.Shift, ui.KeyLeft):
			p.stepAndPersistShare(stageW, -splitdomain.KeyboardFastStepPx)
		case hit.Shortcut(0, ui.KeyLeft):
			p.stepAndPersistShare(stageW, -splitdomain.KeyboardStepPx)
		case hit.Shortcut(ui.Shift, ui.KeyRight):
			p.stepAndPersistShare(stageW, splitdomain.KeyboardFastStepPx)
		case hit.Shortcut(0, ui.KeyRight):
			p.stepAndPersistShare(stageW, splitdomain.KeyboardStepPx)
		case hit.Shortcut(0, ui.KeyHome):
			p.persistShare(splitdomain.DefaultShare)
		}
	}

	dragging := p.drag.active && p.drag.started
	gripTarget := float32(0)
	if hovered || dragging || focused {
		gripTarget = 1
	}
	gripAlpha := theme.AnimateToOrJump(hit, "split-grip-alpha", gripTarget, anim.HoverFadeAnimation(), reduced)
	if gripAlpha > 0.005 {
		gripColor := pal.InkFaint.Alpha(theme.Lerp(0.42, 0.52, pal.DarkMix) * gripAlpha)
		if dragging || focused {
			gripColor = pal.Accent.Alpha(gripAlpha)
		}
		hasPtrY := p.drag.hasPointerY
		ptrY := p.drag.pointerY
		hit.DrawOver(func(painter *ui.Painter, r ui.Rect) {
			centerY := r.Y + r.H/2
			if hasPtrY {
				centerY = r.Y + ptrY
			}
			minY := r.Y + splitGripHeight/2 + 8
			maxY := r.Y + r.H - splitGripHeight/2 - 8
			if maxY >= minY {
				centerY = min(max(centerY, minY), maxY)
			}
			gripX := r.X + splitdomain.DragHitLeft + (splitdomain.DividerWidth-splitGripWidth)/2
			gripRect := ui.Rect{
				X: gripX,
				Y: centerY - splitGripHeight/2,
				W: splitGripWidth,
				H: splitGripHeight,
			}
			painter.Fill(gripRect, gripColor, splitGripWidth/2)
		})
	}
}

func (p *Plugin) stepAndPersistShare(stageW, deltaPx float32) {
	next := p.ctrl.StepKeyboard(stageW, deltaPx)
	p.persistShare(next)
}
