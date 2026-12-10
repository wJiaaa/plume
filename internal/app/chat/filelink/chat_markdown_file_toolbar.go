// chat_markdown_file_toolbar.go 负责文件签出口条的悬停宽限、键盘焦点和原生图标按钮（MyGo 1.0 Retained Mode）。
package filelink

import (
	"strconv"
	"time"

	s "github.com/egoist/mygo/style"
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

type fileActionKey struct{ start int }
type fileActionMode struct{ visible, below bool }
type fileActionGeom struct{ left, top float32 }

type fileActionBar struct {
	c       *ui.Context
	link    ui.Element
	actions []markdown.FileLinkAction
	start   int
	lineH   float32
	width   float32
	pal     ui.Reader[theme.Palette]
	reduced bool

	triggerSig, probeSig *ui.Signal[bool]
	modeSig              *ui.Signal[fileActionMode]
	geomSig              *ui.Signal[fileActionGeom]
	alphaSig             *ui.Signal[float32]

	linkActive, barHover, linkKeyFocus, hasPtr, wrapped, below, showing, fadingOut, disposed, repositionQueued bool
	btnKeyFocus                                                                                                int
	ptrX, ptrY, rowTop, rowBot, offset, anchorX                                                                float32
	settleCancel, lingerCancel                                                                                 func()
	fadeLoop                                                                                                   *ui.FrameLoop
}

// MarkdownFileActionBar 在 Retained Mode 链接元素挂载时绑定悬停/键盘聚焦出口条，并返回可供路径提示查询的避让定位器。
func MarkdownFileActionBar(link ui.Element, actions []markdown.FileLinkAction, start int, lineH float32, reduced bool) markdown.FileActionPlacement {
	if len(actions) == 0 {
		return markdown.FileActionPlacement{}
	}
	pal := theme.Reader()
	ctrl := &fileActionBar{
		c: ui.Current(), link: link, actions: actions, start: start, lineH: lineH,
		width: float32(24*len(actions) + 4), pal: pal, reduced: reduced,
		triggerSig: ui.NewSignal(false), probeSig: ui.NewSignal(false),
		modeSig: ui.NewSignal(fileActionMode{}), geomSig: ui.NewSignal(fileActionGeom{}),
		alphaSig: ui.NewSignal[float32](0),
	}
	ctrl.bind()
	return markdown.FileActionPlacement{Resolve: ctrl.placement}
}

func (b *fileActionBar) isReduced() bool { return b.reduced || b.pal.Peek().Reduced }

func (b *fileActionBar) placement() markdown.FileActionPlacement {
	below := b.below
	wrapped := b.wrapped
	rowTop := b.rowTop
	rowBot := b.rowBot
	anchorX := b.anchorX
	if !b.showing {
		// RichText 键盘聚焦时 tips.update() 先于 cards.moved() 触发，此处纯计算即将展开的操作条位置供路径提示避让。
		below, wrapped, rowTop, rowBot, _, anchorX, _ = b.calcGeom(b.hasPtr, b.ptrX, b.ptrY)
	}
	return markdown.FileActionPlacement{
		Below: below, Clearance: fileActionHeight + fileActionGap,
		Wrapped: wrapped, RowTop: rowTop, RowBottom: rowBot, AnchorX: anchorX,
	}
}

func (b *fileActionBar) active() bool {
	return b.linkActive || b.barHover || b.linkKeyFocus || b.btnKeyFocus > 0
}
func cancelFn(fn *func()) {
	if *fn != nil {
		(*fn)()
		*fn = nil
	}
}

func (b *fileActionBar) stopTimers(settle, linger, fade bool) {
	if settle {
		cancelFn(&b.settleCancel)
	}
	if linger {
		cancelFn(&b.lingerCancel)
	}
	if fade && b.fadeLoop != nil {
		b.fadeLoop.Stop()
		b.fadeLoop = nil
	}
}

func (b *fileActionBar) calcGeom(usePtr bool, x, y float32) (below, wrapped bool, rowTop, rowBot, offset, anchorX, top float32) {
	const clearance = float32(fileActionHeight + fileActionGap)
	bounds := b.link.Bounds()
	win := b.c.Size().Peek()
	localY := float32(0)
	if usePtr {
		localY = y
	}
	rowTop, rowBot, wrapped = markdown.LinkRowBounds(bounds, b.lineH, localY)
	winTop, winBot := bounds.Y+rowTop, bounds.Y+rowBot
	below = winTop < clearance && winTop < win.Height-winBot
	offset = max(float32(0), bounds.W-b.width)
	if usePtr {
		offset = min(offset, max(float32(0), x-b.width/2))
	}
	offset = max(-bounds.X, min(offset, win.Width-bounds.X-b.width))
	if usePtr {
		anchorX = x
	} else {
		anchorX = offset + b.width/2
	}
	top = bounds.Y + rowTop - clearance
	if below {
		top = bounds.Y + rowBot
	}
	return below, wrapped, rowTop, rowBot, offset, anchorX, top
}

func (b *fileActionBar) computeGeom(usePtr bool, x, y float32) {
	below, wrapped, rowTop, rowBot, offset, anchorX, top := b.calcGeom(usePtr, x, y)
	b.below = below
	b.wrapped = wrapped
	b.rowTop = rowTop
	b.rowBot = rowBot
	b.offset = offset
	b.anchorX = anchorX
	b.geomSig.Set(fileActionGeom{left: b.link.Bounds().X + offset, top: top})
}

func (b *fileActionBar) show(instant bool) {
	if b.disposed {
		return
	}
	b.stopTimers(true, true, false)
	b.fadingOut = false
	b.showing = true
	b.modeSig.Set(fileActionMode{visible: true, below: b.below})
	if instant || b.isReduced() {
		b.stopTimers(false, false, true)
		b.alphaSig.Set(1)
		return
	}
	b.fade(true)
}

func (b *fileActionBar) hide() {
	b.stopTimers(true, true, true)
	b.showing, b.fadingOut, b.hasPtr = false, false, false
	b.alphaSig.Set(0)
	b.modeSig.Set(fileActionMode{})
}

func (b *fileActionBar) fade(in bool) {
	b.stopTimers(false, false, true)
	startAlpha := b.alphaSig.Peek()
	if in && startAlpha >= 1 {
		b.alphaSig.Set(1)
		return
	}
	if !in && startAlpha <= 0 {
		b.hide()
		return
	}
	startAt := b.c.Now()
	b.fadeLoop = ui.OnFrame(func(f ui.Frame) bool {
		if b.disposed || (in && (!b.showing || b.fadingOut)) || (!in && !b.fadingOut) {
			return false
		}
		elapsed := f.Now.Sub(startAt)
		if in {
			next := min(float32(1), startAlpha+float32(elapsed)/float32(fileActionFade))
			b.alphaSig.Set(next)
			if next >= 1 {
				b.fadeLoop = nil
				return false
			}
			return true
		}
		if elapsed >= fileActionFade {
			b.fadeLoop = nil
			b.hide()
			return false
		}
		b.alphaSig.Set(min(startAlpha, max(float32(0), 1-float32(elapsed)/float32(fileActionFade))))
		return true
	})
}

func (b *fileActionBar) scheduleSettle() {
	if b.showing || b.settleCancel != nil {
		return
	}
	b.settleCancel = b.c.After(fileActionSettle, func() {
		b.settleCancel = nil
		if b.disposed || !b.active() {
			return
		}
		b.computeGeom(b.hasPtr, b.ptrX, b.ptrY)
		b.show(b.linkKeyFocus || b.btnKeyFocus > 0)
	})
}

func (b *fileActionBar) maybeLinger() {
	if b.active() {
		return
	}
	b.stopTimers(true, false, false)
	if !b.showing {
		b.hasPtr = false
		return
	}
	if b.lingerCancel != nil || b.fadingOut {
		return
	}
	b.lingerCancel = b.c.After(fileActionLinger, func() {
		b.lingerCancel = nil
		if b.disposed || b.active() {
			return
		}
		if b.isReduced() {
			b.hide()
			return
		}
		b.fadingOut = true
		b.fade(false)
	})
}

func (b *fileActionBar) resumeIfFading() {
	b.stopTimers(false, true, false)
	if !b.showing || !b.fadingOut {
		return
	}
	b.fadingOut = false
	if b.isReduced() {
		b.stopTimers(false, false, true)
		b.alphaSig.Set(1)
	} else {
		b.fade(true)
	}
}

func (b *fileActionBar) onProbeHit(lx, ly float32) {
	b.hasPtr, b.ptrX, b.ptrY = true, lx, ly
	if !b.linkActive || !b.showing || !b.wrapped || (ly >= b.rowTop && ly < b.rowBot) || b.repositionQueued {
		return
	}
	b.repositionQueued = true
	b.c.Post(func() {
		b.repositionQueued = false
		if b.disposed || !b.linkActive || !b.showing || !b.wrapped || (b.ptrY >= b.rowTop && b.ptrY < b.rowBot) {
			return
		}
		px, py := b.ptrX, b.ptrY
		b.hide()
		b.hasPtr, b.ptrX, b.ptrY = true, px, py
		b.computeGeom(true, px, py)
		b.scheduleSettle()
	})
}

func (b *fileActionBar) bind() {
	_ = ui.Untrack(b.c.KeysDown)
	ui.OnCleanup(func() {
		b.disposed = true
		b.stopTimers(true, true, true)
	})

	ui.PreviewCardBase(b.link, func(panel ui.Element) {
		panel.Style(s.Width(0), s.Height(0)).PassThrough(true)
	}, ui.PreviewCardOptions{Delay: -1, CloseDelay: -1, Open: b.triggerSig})

	ui.Watch(b.triggerSig.Get, func(on, _ bool) {
		b.linkActive = on
		if !on {
			b.linkKeyFocus = false
			b.probeSig.Set(false)
			b.maybeLinger()
			return
		}
		b.resumeIfFading()
		if len(b.c.KeysDown()) > 0 {
			b.linkKeyFocus = true
			if !b.showing {
				b.computeGeom(false, 0, 0)
				b.show(true)
			}
			return
		}
		b.probeSig.Set(true)
		if !b.showing {
			b.computeGeom(b.hasPtr, b.ptrX, b.ptrY)
			b.scheduleSettle()
		}
	})

	ui.Show(b.probeSig, func() {
		bounds := b.link.Bounds()
		if bounds.W <= 0 || bounds.H <= 0 {
			return
		}
		ui.Overlay(func() {
			ui.Box().Style(
				s.Position(s.Absolute), s.Left(bounds.X), s.Top(bounds.Y), s.Width(bounds.W), s.Height(bounds.H),
			).AccessHidden(true).HitTest(func(x, y float32, r ui.Rect) bool {
				b.onProbeHit(x-r.X, y-r.Y)
				return false
			})
		})
	})

	ui.DynamicOn(b.modeSig.Get, func(mode fileActionMode) {
		if mode.visible {
			ui.Overlay(func() { b.buildBar(mode) })
		}
	})
}

func (b *fileActionBar) buildBar(mode fileActionMode) {
	const clearance = float32(fileActionHeight + fileActionGap)
	pad := s.Edges{Bottom: fileActionGap}
	if mode.below {
		pad = s.Edges{Top: fileActionGap}
	}
	wrap := ui.Column().Key(fileActionKey{b.start}).Style(
		s.Position(s.Absolute),
		s.Left(func() s.Length { return s.Px(b.geomSig.Get().left) }),
		s.Top(func() s.Length { return s.Px(b.geomSig.Get().top) }),
		s.Width(b.width), s.Height(clearance), s.Padding(pad), ui.LiveOpacity(b.alphaSig),
		ui.LivePose(func() s.Transform {
			delta := 3 * (1 - b.alphaSig.Get())
			if mode.below {
				delta = -delta
			}
			return s.Transform{Y: delta}
		}),
	).OnHover(func(in bool) {
		b.barHover = in
		if in {
			b.resumeIfFading()
		} else {
			b.maybeLinger()
		}
	})
	ui.OnCleanup(func() { b.barHover, b.btnKeyFocus = false, 0 })
	wrap.Children(func() {
		bar := ui.Row().Style(
			s.Width(b.width), s.Height(fileActionHeight), s.Padding(2), s.Gap(2),
			s.Align(s.Center), s.Justify(s.Center), s.Radius(8), s.BorderWidth(1),
			theme.StyleOf(b.pal, func(cur theme.Palette) s.Attr {
				return s.Of(s.Background(cur.Float), s.BorderColor(cur.LineFloat), theme.PopoverShadowAttr(cur.DarkMix))
			}),
		)
		bar.Children(func() {
			for i, item := range b.actions {
				btn := action.IconButton(action.IconSpec{
					Key:       strconv.Itoa(i),
					Icon:      item.Icon,
					Label:     func() string { return item.Label },
					NoTooltip: mode.below,
					Size:      22,
					IconSize:  14,
					Radius:    6,
					OnClick:   item.OnClick,
				})
				if mode.below {
					attachBelowTooltip(btn, item.Label)
				}
				focused := false
				btn.OnFocus(func(in bool) {
					if in && btn.FocusVisible() {
						if !focused {
							focused, b.btnKeyFocus = true, b.btnKeyFocus+1
						}
						b.resumeIfFading()
					} else if !in && focused {
						focused, b.btnKeyFocus = false, max(0, b.btnKeyFocus-1)
						b.maybeLinger()
					}
				})
			}
		})
	})
}

// attachBelowTooltip 用 MyGo 原生 TooltipBase 同时承接悬停与键盘聚焦，并将气泡固定锚定在按钮正下方。
func attachBelowTooltip(anchor ui.Element, label string) {
	if label == "" {
		return
	}
	ui.TooltipBase(anchor, label, func(tip ui.Element) {
		tip.Style(s.Width(0), s.Height(0)).AccessHidden(true)
		ui.Box()
		ui.AttachTo(anchor, ui.Placement{Side: ui.SideBottom, Align: s.Center, Offset: 6, EdgeMargin: 6}, func(below ui.Element) {
			below.Role(ui.RoleTooltip).IgnoreInput(true).Style(
				s.MaxWidth(320), s.Padding(5, 8), s.Radius(5),
				s.Background(s.Palette.Inverse), s.TextColor(s.Palette.InverseText),
				s.FontSize(12),
				s.Shadow(s.BoxShadow{Y: 2, Blur: 8, Color: s.RGBA(0, 0, 0, 0.2)}),
			).Children(func() {
				ui.Text(label)
			})
		})
	})
}
