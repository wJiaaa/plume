// file_actions.go 负责文件签出口条的悬停宽限、键盘焦点和原生图标按钮。
package main

import (
	"strconv"
	"time"

	"github.com/egoist/mygo/ui"
	"plume/internal/markdown"
	"plume/internal/ui/action"
)

const (
	fileActionSettle = 48 * time.Millisecond
	fileActionLinger = 80 * time.Millisecond
	fileActionFade   = 120 * time.Millisecond
	fileActionGap    = 4
	fileActionHeight = 28
)

type fileActionStateKey struct{ start int }
type fileActionState struct {
	since, left, shown time.Time
	offset             float32
	below, keyboard    bool
}

func markdownFileActionBar(c *ui.Context, link ui.Element, actions []markdown.FileLinkAction, start int, p palette, reduced bool) {
	s := ui.Local(link, fileActionStateKey{start}, func() fileActionState { return fileActionState{} })
	now := c.Now()
	bounds := link.Bounds()
	x, y, over := link.PointerPosition()
	keyFocus := link.FocusVisible() || s.keyboard
	width := float32(24*len(actions) + 4)
	const clearance = fileActionHeight + fileActionGap
	bridgeY := float32(-clearance)
	if s.below {
		bridgeY = bounds.H
	}
	// PointerPosition 包含子按钮的实际位置；不能用父行 Hovered 与可点击子节点争抢命中。
	bridge := ui.Rect{X: s.offset, Y: bridgeY, W: width, H: clearance}
	inside := over || keyFocus || !s.shown.IsZero() && bridge.Contains(x, y)
	if inside {
		s.left = time.Time{}
		if s.since.IsZero() {
			s.since = now
			winW, winH := c.Size()
			s.below = bounds.Y < clearance && bounds.Y < winH-bounds.Y-bounds.H
			s.offset = max(0, bounds.W-width)
			if over {
				s.offset = min(s.offset, max(0, x-width/2))
			}
			s.offset = max(-bounds.X, min(s.offset, winW-bounds.X-width))
		}
		if s.shown.IsZero() {
			if wait := fileActionSettle - now.Sub(s.since); wait > 0 && !keyFocus {
				c.After(wait)
				return
			}
			s.shown = now
		}
	} else {
		if s.shown.IsZero() {
			s.since = time.Time{}
			return
		}
		if s.left.IsZero() {
			s.left = now
		}
	}
	alpha := float32(1)
	if !reduced && !keyFocus {
		alpha = min(1, float32(now.Sub(s.shown))/float32(fileActionFade))
	}
	if !s.left.IsZero() {
		age := now.Sub(s.left) - fileActionLinger
		if age < 0 {
			c.After(-age)
		} else if reduced || age >= fileActionFade {
			*s = fileActionState{}
			return
		} else {
			alpha = min(alpha, 1-float32(age)/float32(fileActionFade))
		}
	}
	if alpha < 1 {
		c.AnimationFrame()
	}
	ui.Overlay(c, func() {
		barWrap := ui.Column(c.Key(fileActionStateKey{start})).Width(width).Height(clearance).Opacity(alpha)
		delta := 3 * (1 - alpha)
		if s.below {
			barWrap.AttachTo(link, ui.AnchorBottomLeft, ui.AnchorTopLeft).Padding(fileActionGap, 0, 0, 0)
			delta = -delta
		} else {
			barWrap.AttachTo(link, ui.AnchorTopLeft, ui.AnchorBottomLeft).Padding(0, 0, fileActionGap, 0)
		}
		barWrap.Margin(0, 0, 0, s.offset).Translate(0, delta)
		s.keyboard = false
		barWrap.Children(func() {
			bar := ui.Row(c).Size(width, fileActionHeight).Padding(2).Gap(2).AlignItems(ui.Center).Justify(ui.Center).Radius(8).Background(p.core.Float).Border(1, p.core.LineFloat)
			p.core.ApplyPopoverShadow(bar).Children(func() {
				for i, item := range actions {
					btn := action.IconButton(c, p.core, action.IconSpec{Key: strconv.Itoa(i), Icon: item.Icon, Label: item.Label, Size: 22, IconSize: 14, Radius: 6, OnClick: item.OnClick})
					if btn.FocusVisible() {
						s.keyboard = true
					}
				}
			})
		})
	})
}
