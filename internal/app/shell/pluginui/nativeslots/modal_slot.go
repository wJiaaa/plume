// modal_slot.go 实现外置插件 TSX 居中原生模态窗（支持半透明/标准暗幕、退场动画防闪烁保活、子浮层 Esc/遮罩隔离与停用即时释放）。
package nativeslots

import (
	"math"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/theme"
)

const (
	defaultModalMaxW float32 = 660
	defaultModalMaxH float32 = 760
)

func (c *Controller) resolveModalLook(m *activeModalState) (maxW, maxH float32, translucent bool) {
	maxW, maxH = defaultModalMaxW, defaultModalMaxH
	if c == nil || m == nil || c.host.TSXModalStyle == nil {
		return maxW, maxH, false
	}
	if w, h, bs, ok := c.host.TSXModalStyle(m.surfaceID); ok {
		if w > 0 {
			maxW = w
		}
		if h > 0 {
			maxH = h
		}
		translucent = bs == "translucent"
	}
	return maxW, maxH, translucent
}

func (c *Controller) flushClosingModal() {
	if c == nil || c.closingModal == nil {
		return
	}
	cm := c.closingModal
	c.closingModal = nil
	if cm.pendingTSXEnd && cm.state != nil && c.host.UnmountTSXModal != nil {
		c.host.UnmountTSXModal(cm.state.surfaceID, cm.reason)
	}
}

func (c *Controller) closeActiveModalInternal(reason string) {
	m := c.activeModal
	if m == nil {
		return
	}
	maxW, maxH, translucent := c.resolveModalLook(m)
	preserveDuringExit := reason == "modal_closed" && c.modalMounted && !(c.host.ReduceMotion != nil && c.host.ReduceMotion())

	c.activeModal = nil
	c.suppressBackdropPress = false

	c.flushClosingModal()
	if preserveDuringExit {
		// 退场动画期间保活内容键、宽高与半透明暗幕快照，避免关闭首帧变空白空壳或暗幕跳暗；动画结束后再真正卸载 TSX 实例。
		ck := modalContentKey{surfaceID: m.surfaceID, gen: m.Generation, entry: m.Entry, sessionID: m.SessionID, open: true}
		c.closingModal = &closingModalSnapshot{
			state:         m,
			reason:        reason,
			contentKey:    ck,
			maxW:          maxW,
			maxH:          maxH,
			translucent:   translucent,
			pendingTSXEnd: true,
		}
		return
	}
	if c.host.UnmountTSXModal != nil {
		c.host.UnmountTSXModal(m.surfaceID, reason)
	}
}

func resolveModalSize(winW, winH, maxW, maxH float32) (width, height float32) {
	if maxW <= 0 {
		maxW = defaultModalMaxW
	}
	if maxH <= 0 {
		maxH = defaultModalMaxH
	}
	margin := float32(64)
	switch {
	case winW < 520:
		margin = 16
	case winW < 760:
		margin = 24
	}
	width = min(winW-margin, maxW)
	if minW := min(winW, float32(320)); width < minW {
		width = minW
	}
	maxAvailH := max(float32(0), winH-32)
	if maxAvailH <= 0 {
		maxAvailH = winH
	}
	height = min(winH*0.86, maxH)
	if height > maxAvailH {
		height = maxAvailH
	}
	if minH := min(maxAvailH, float32(280)); height < minH {
		height = minH
	}
	return width, height
}

// BuildModalOverlay 挂载外置插件 TSX 居中原生模态窗（支持半透明预览暗幕、退场动画保活与子浮层 Esc 隔离）。
func (c *Controller) BuildModalOverlay() {
	if c == nil {
		return
	}
	ctx := ui.Current()
	pal := theme.Reader()
	winSize := ctx.Size()
	reducedOfPal := theme.ReducedOf(pal)
	reducedFn := func() bool {
		return (c.host.ReduceMotion != nil && c.host.ReduceMotion()) || reducedOfPal()
	}

	openReader := func() bool {
		_ = c.rev.Get()
		return c.activeModal != nil
	}

	dialog := overlay.BindDialogHost(&c.modalTrack, openReader, reducedFn)
	c.modalMounted = dialog.Mounted.Peek()
	ui.Watch(dialog.Mounted.Get, func(isMounted, prevMounted bool) {
		c.modalMounted = isMounted
		if prevMounted && !isMounted && c.activeModal == nil {
			c.flushClosingModal()
		}
	})
	ui.OnCleanup(func() {
		c.modalMounted = false
		c.flushClosingModal()
	})
	ui.Show(dialog.Mounted.Get, func() {
		c.renderMainModalLayer(dialog, pal, winSize, openReader)
	})
}

func (c *Controller) renderMainModalLayer(
	dialog *overlay.DialogHost,
	pal ui.Reader[theme.Palette],
	winSize ui.Reader[ui.Size],
	openReader func() bool,
) {
	modalDims := func() (float32, float32) {
		sz := winSize.Get()
		_ = c.rev.Get()
		if c.activeModal == nil {
			if cm := c.closingModal; cm != nil {
				return resolveModalSize(sz.Width, sz.Height, cm.maxW, cm.maxH)
			}
			return resolveModalSize(sz.Width, sz.Height, defaultModalMaxW, defaultModalMaxH)
		}
		maxW, maxH, _ := c.resolveModalLook(c.activeModal)
		return resolveModalSize(sz.Width, sz.Height, maxW, maxH)
	}

	dialog.Build(overlay.DialogHostSpec{
		BackdropKey: "plugin-modal-backdrop",
		HostKey:     "plugin-modal-host",
		DrawBackdrop: func(p *ui.Painter, rect ui.Rect, progress float32) {
			translucent := false
			if m := c.activeModal; m != nil {
				_, _, translucent = c.resolveModalLook(m)
			} else if cm := c.closingModal; cm != nil {
				translucent = cm.translucent
			}
			dm := pal.Peek().DarkMix
			alpha := theme.Lerp(0.40, 0.50, dm)
			if translucent {
				alpha = theme.Lerp(0.18, 0.28, dm)
			}
			p.Fill(rect, s.RGBA(0, 0, 0, alpha*progress), 0)
		},
		OnBackdropPress: func(down bool) {
			if !down {
				c.suppressBackdropPress = false
				return
			}
			if c.activeModal == nil || c.hasBlockingModalChildOverlay() {
				c.suppressBackdropPress = true
				return
			}
			if !c.suppressBackdropPress {
				c.CloseModal("", "")
			}
		},
	}, func() {
		card := ui.Column().Key("plugin-modal-card").Style(
			s.Position(s.Absolute),
			s.Left(func() s.Length {
				w, _ := modalDims()
				return s.Px(float32(math.Round(float64((winSize.Get().Width - w) / 2))))
			}),
			s.Top(func() s.Length {
				_, h := modalDims()
				return s.Px(float32(math.Round(float64((winSize.Get().Height - h) / 2))))
			}),
			s.Width(func() s.Length {
				w, _ := modalDims()
				return s.Px(w)
			}),
			s.Height(func() s.Length {
				_, h := modalDims()
				return s.Px(h)
			}),
			s.BorderWidth(1), s.Overflow(s.Clip),
			theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
				return s.Of(s.Radius(cur.RDialog), s.Background(cur.Shell), s.BorderColor(cur.LineSoft), theme.DialogShadowAttr(cur.DarkMix))
			}),
		).Role(ui.RoleDialog).Label(func() string {
			_ = c.rev.Get()
			if m := c.activeModal; m != nil {
				return m.Title
			}
			return ""
		})
		dialog.BindCard(card)

		ui.Show(openReader, func() {
			card.OverlayShortcut(0, ui.KeyEscape, func() {
				if c.hasBlockingModalChildOverlay() {
					return
				}
				c.CloseModal("", "")
			})
		})

		keyMemo := ui.NewMemo(func() modalContentKey {
			_ = c.rev.Get()
			m := c.activeModal
			if m == nil {
				if cm := c.closingModal; cm != nil {
					return cm.contentKey
				}
				return modalContentKey{}
			}
			next := modalContentKey{surfaceID: m.surfaceID, gen: m.Generation, entry: m.Entry, sessionID: m.SessionID, open: true}
			c.lastModalContentKey = next
			return next
		})

		card.Children(func() {
			ui.DynamicOn(keyMemo.Get, func(k modalContentKey) {
				m := c.activeModal
				if m == nil && c.closingModal != nil {
					m = c.closingModal.state
				}
				if m == nil || !k.open || c.host.RenderTSXModal == nil {
					return
				}
				c.host.RenderTSXModal(m.ModalSlotItem)
			})
		})
	})
}

func (c *Controller) hasBlockingModalChildOverlay() bool {
	if m := c.activeModal; m != nil && c.host.HasTSXOverlay != nil {
		return c.host.HasTSXOverlay(m.surfaceID)
	}
	return false
}
