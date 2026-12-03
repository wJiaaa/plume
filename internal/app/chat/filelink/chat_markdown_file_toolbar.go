// file_actions.go 负责文件签出口条的悬停宽限、键盘焦点和原生图标按钮。
package filelink

import (
	"strconv"
	"time"

	"github.com/egoist/mygo/ui"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/engines/markdown"
	"plume/internal/ui/tokens/theme"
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
	since, left, shown       time.Time
	offset, anchorX          float32
	rowTop, rowBottom        float32
	below, keyboard, wrapped bool
}

func MarkdownFileActionBar(c *ui.Context, link ui.Element, actions []markdown.FileLinkAction, start int, lineH float32, p theme.Palette, reduced bool) markdown.FileActionPlacement {
	s := ui.Local(link, fileActionStateKey{start}, func() fileActionState { return fileActionState{} })
	now := c.Now()
	bounds := link.Bounds()
	linkHovered := link.Hovered()
	keyFocus := link.FocusVisible() || s.keyboard
	// 仅在链接正被悬停或浮条处于展示/宽限期时读取 PointerPosition，避免给页内全部静止文件签永久挂上 flagTrackPointer。
	var x, y float32
	var over bool
	if linkHovered || !s.shown.IsZero() || !s.since.IsZero() {
		x, y, over = link.PointerPosition()
	}
	// 跨行链接的 PointerPosition 覆盖整个联合包围盒；结合 Hovered 确保只在真实文字碎片上触发。
	hovered := over && linkHovered
	width := float32(24*len(actions) + 4)
	const clearance = fileActionHeight + fileActionGap
	if hovered && !s.since.IsZero() && s.wrapped && (y < s.rowTop || y >= s.rowBottom) {
		s.since = time.Time{}
		s.shown = time.Time{}
	}
	bridgeY := s.rowTop - clearance
	if s.below {
		bridgeY = s.rowBottom
	}
	// PointerPosition 包含子按钮的实际位置；不能用父行 Hovered 与可点击子节点争抢命中。
	bridge := ui.Rect{X: s.offset, Y: bridgeY, W: width, H: clearance}
	inside := hovered || keyFocus || !s.shown.IsZero() && bridge.Contains(x, y)
	if inside {
		s.left = time.Time{}
		if s.since.IsZero() {
			s.since = now
			winW, winH := c.Size()
			localY := float32(0)
			if hovered {
				localY = y
			}
			s.rowTop, s.rowBottom, s.wrapped = markdown.LinkRowBounds(bounds, lineH, localY)
			winRowTop := bounds.Y + s.rowTop
			winRowBottom := bounds.Y + s.rowBottom
			s.below = winRowTop < clearance && winRowTop < winH-winRowBottom
			s.offset = max(0, bounds.W-width)
			if hovered {
				s.offset = min(s.offset, max(0, x-width/2))
			}
			s.offset = max(-bounds.X, min(s.offset, winW-bounds.X-width))
			if hovered {
				s.anchorX = x
			} else {
				s.anchorX = s.offset + width/2
			}
		}
		if s.shown.IsZero() {
			if wait := fileActionSettle - now.Sub(s.since); wait > 0 && !keyFocus {
				c.After(wait)
				return markdown.FileActionPlacement{}
			}
			s.shown = now
		}
	} else {
		if s.shown.IsZero() {
			s.since = time.Time{}
			return markdown.FileActionPlacement{}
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
			return markdown.FileActionPlacement{}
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
		if s.wrapped {
			if s.below {
				barWrap.Absolute().Left(bounds.X+s.offset).Top(bounds.Y+s.rowBottom).Padding(fileActionGap, 0, 0, 0)
				delta = -delta
			} else {
				barWrap.Absolute().Left(bounds.X+s.offset).Top(bounds.Y+s.rowTop-clearance).Padding(0, 0, fileActionGap, 0)
			}
			barWrap.Translate(0, delta)
		} else {
			if s.below {
				barWrap.AttachTo(link, ui.AnchorBottomLeft, ui.AnchorTopLeft).Padding(fileActionGap, 0, 0, 0)
				delta = -delta
			} else {
				barWrap.AttachTo(link, ui.AnchorTopLeft, ui.AnchorBottomLeft).Padding(0, 0, fileActionGap, 0)
			}
			barWrap.Margin(0, 0, 0, s.offset).Translate(0, delta)
		}
		s.keyboard = false
		barWrap.Children(func() {
			bar := ui.Row(c).Size(width, fileActionHeight).Padding(2).Gap(2).AlignItems(ui.Center).Justify(ui.Center).Radius(8).Background(p.Float).Border(1, p.LineFloat)
			p.ApplyPopoverShadow(bar).Children(func() {
				for i, item := range actions {
					btn := action.IconButton(c, p, action.IconSpec{Key: strconv.Itoa(i), Icon: item.Icon, Label: item.Label, TooltipBelow: s.below, Size: 22, IconSize: 14, Radius: 6, OnClick: item.OnClick})
					if btn.FocusVisible() {
						s.keyboard = true
					}
				}
			})
		})
	})
	return markdown.FileActionPlacement{
		Below:     s.below,
		Clearance: clearance,
		Wrapped:   s.wrapped,
		RowTop:    s.rowTop,
		RowBottom: s.rowBottom,
		AnchorX:   s.anchorX,
	}
}
