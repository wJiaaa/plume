// modal_slot.go 实现 v2.5 居中原生模态窗（支持半透明/标准暗幕、首帧骨架与超时反馈、内嵌子弹窗双层 Esc 隔离与停用即时释放）。
package nativeslots

import (
	"math"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/uischema"

	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/engines/pluginsurface"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const (
	defaultModalMaxW float32 = 660
	defaultModalMaxH float32 = 760
)

func (c *Controller) mountModalSlot(m *activeModalState) {
	if c == nil || m == nil || c.host.MountSlot == nil {
		return
	}
	c.host.MountSlot(m.PluginID, m.Generation, m.SlotID, m.SurfaceID, pluginapi.UISlotModal)
}

func (c *Controller) resolveModalLook(m *activeModalState) (maxW, maxH float32, translucent bool) {
	maxW, maxH = defaultModalMaxW, defaultModalMaxH
	if c == nil || m == nil {
		return maxW, maxH, false
	}
	if m.Presentation == pluginapi.PresentationTSX {
		if c.host.TSXModalStyle != nil {
			if w, h, bs, ok := c.host.TSXModalStyle(m.SurfaceID); ok {
				if w > 0 {
					maxW = w
				}
				if h > 0 {
					maxH = h
				}
				translucent = bs == "translucent"
			}
		}
		return maxW, maxH, translucent
	}
	if c.host.Surfaces != nil {
		if surf, ok := c.host.Surfaces.ModalSurface(m.PluginID, m.SlotID); ok && surf.Document.Modal != nil {
			if surf.Document.Modal.MaxWidth > 0 {
				maxW = float32(surf.Document.Modal.MaxWidth)
			}
			if surf.Document.Modal.MaxHeight > 0 {
				maxH = float32(surf.Document.Modal.MaxHeight)
			}
			translucent = surf.Document.Modal.BackdropStyle == "translucent"
		}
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
		c.host.UnmountTSXModal(cm.state.SurfaceID, cm.reason)
	}
}

func (c *Controller) closeActiveModalInternal(reason string) {
	m := c.activeModal
	if m == nil {
		return
	}
	c.stopSkeletonTimer()
	isTSX := m.Presentation == pluginapi.PresentationTSX
	maxW, maxH, translucent := c.resolveModalLook(m)
	preserveDuringExit := reason == "modal_closed" && c.modalMounted && !(c.host.ReduceMotion != nil && c.host.ReduceMotion())

	if !isTSX && c.host.Surfaces != nil {
		if surf, ok := c.host.Surfaces.ModalSurface(m.PluginID, m.SlotID); ok {
			if surf.Document.Modal != nil && surf.Document.Modal.DismissActionID != "" {
				_ = c.host.Surfaces.SubmitDismissAction(surf, surf.Document.Modal.DismissActionID)
			}
		}
		c.host.Surfaces.ClearDraftsForSurface(m.PluginID, m.Generation, m.SurfaceID)
	}
	c.activeModal = nil
	c.dismissedSubDialogKey = ""
	c.suppressBackdropPress = false

	c.flushClosingModal()
	if preserveDuringExit {
		// 退场动画期间保活内容键、宽高与半透明暗幕快照，避免关闭首帧变空白空壳或暗幕跳暗；动画结束后再真正卸载 TSX 实例。
		ck := c.lastModalContentKey
		if isTSX {
			ck = modalContentKey{surfaceID: m.SurfaceID, gen: m.Generation, entry: m.Entry, sessionID: m.SessionID, isTSX: true}
		}
		c.closingModal = &closingModalSnapshot{
			state:         m,
			reason:        reason,
			contentKey:    ck,
			maxW:          maxW,
			maxH:          maxH,
			translucent:   translucent,
			pendingTSXEnd: isTSX,
		}
		if !isTSX && c.host.UnmountSlot != nil {
			c.host.UnmountSlot(m.PluginID, m.SurfaceID, reason)
		}
		return
	}
	if isTSX {
		if c.host.UnmountTSXModal != nil {
			c.host.UnmountTSXModal(m.SurfaceID, reason)
		}
		return
	}
	if c.host.UnmountSlot != nil {
		c.host.UnmountSlot(m.PluginID, m.SurfaceID, reason)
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

// BuildModalOverlay 挂载声明式插件原生模态窗与内嵌子弹窗（同一表面两层浮层，支持半透明预览暗幕与按层 Esc 关闭）。
func (c *Controller) BuildModalOverlay() {
	if c == nil || c.host.Surfaces == nil {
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

	// 模态打开但首帧未抵达时启动 5s 超时反馈计时器，首帧抵达或关闭时自动取消。
	firstOpenWatch := true
	ui.Watch(func() [2]uint64 {
		return [2]uint64{c.rev.Get(), c.host.Surfaces.Rev()}
	}, func(_, _ [2]uint64) {
		if firstOpenWatch {
			firstOpenWatch = false
		}
		m := c.activeModal
		if m == nil || m.Presentation == pluginapi.PresentationTSX {
			c.stopSkeletonTimer()
			return
		}
		surf, hasDoc := c.host.Surfaces.ModalSurface(m.PluginID, m.SlotID)
		if hasDoc {
			c.stopSkeletonTimer()
			m.TimedOut = false
			if surf.Document.SubDialog == nil {
				c.dismissedSubDialogKey = ""
			} else if subKey := subDialogIdentity(surf); c.dismissedSubDialogKey != "" && c.dismissedSubDialogKey != subKey {
				c.dismissedSubDialogKey = ""
			}
			return
		}
		if !m.TimedOut && c.skeletonCancel == nil {
			targetSurf := m.SurfaceID
			c.skeletonCancel = ctx.After(ModalSkeletonTimeout, func() {
				c.skeletonCancel = nil
				if c.activeModal != nil && c.activeModal.SurfaceID == targetSurf {
					if _, ok := c.host.Surfaces.ModalSurface(c.activeModal.PluginID, c.activeModal.SlotID); !ok {
						c.activeModal.TimedOut = true
						c.bump()
					}
				}
			})
		}
	})
	ui.OnCleanup(c.stopSkeletonTimer)

	activeSubDialog := func() (pluginsurface.Surface, bool) {
		m := c.activeModal
		if m == nil {
			return pluginsurface.Surface{}, false
		}
		surf, ok := c.host.Surfaces.ModalSurface(m.PluginID, m.SlotID)
		if !ok || surf.Document.SubDialog == nil {
			return pluginsurface.Surface{}, false
		}
		if subDialogIdentity(surf) == c.dismissedSubDialogKey {
			return pluginsurface.Surface{}, false
		}
		return surf, true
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
		c.renderMainModalLayer(dialog, pal, winSize, openReader, activeSubDialog)
	})

	subOpenReader := func() bool {
		_ = c.rev.Get()
		_ = c.host.Surfaces.Rev()
		_, ok := activeSubDialog()
		return ok
	}
	subDialog := overlay.BindDialogHost(&c.subDialogTrack, subOpenReader, reducedFn)
	ui.Show(subDialog.Mounted.Get, func() {
		c.renderSubDialogLayer(subDialog, pal, winSize, subOpenReader, activeSubDialog)
	})
}

func (c *Controller) renderMainModalLayer(
	dialog *overlay.DialogHost,
	pal ui.Reader[theme.Palette],
	winSize ui.Reader[ui.Size],
	openReader func() bool,
	activeSubDialog func() (pluginsurface.Surface, bool),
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
		if c.activeModal.Presentation != pluginapi.PresentationTSX {
			_ = c.host.Surfaces.Rev()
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
			if c.activeModal == nil || c.hasBlockingModalChildOverlay(activeSubDialog) {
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
				if c.hasBlockingModalChildOverlay(activeSubDialog) {
					return
				}
				c.CloseModal("", "")
			})
		})

		keyMemo := ui.NewMemo(func() modalContentKey {
			_ = c.rev.Get()
			_ = c.host.Surfaces.Rev()
			m := c.activeModal
			if m == nil {
				if cm := c.closingModal; cm != nil {
					return cm.contentKey
				}
				return modalContentKey{}
			}
			var next modalContentKey
			if m.Presentation == pluginapi.PresentationTSX {
				next = modalContentKey{surfaceID: m.SurfaceID, gen: m.Generation, entry: m.Entry, sessionID: m.SessionID, isTSX: true}
			} else if surf, ok := c.host.Surfaces.ModalSurface(m.PluginID, m.SlotID); ok {
				next = modalContentKey{surfaceID: surf.SurfaceID, docID: surf.Document.ID, gen: surf.Generation, hasDoc: true}
			} else {
				next = modalContentKey{surfaceID: m.SurfaceID, timedOut: m.TimedOut}
			}
			c.lastModalContentKey = next
			return next
		})

		card.Children(func() {
			ui.DynamicOn(keyMemo.Get, func(k modalContentKey) {
				m := c.activeModal
				if m == nil && c.closingModal != nil {
					m = c.closingModal.state
				}
				if m == nil {
					return
				}
				if k.isTSX && c.host.RenderTSXModal != nil {
					c.host.RenderTSXModal(m.toSlotItem())
					return
				}
				if k.hasDoc {
					if surf, ok := c.host.Surfaces.ModalSurface(m.PluginID, m.SlotID); ok {
						c.host.Surfaces.BuildModalBody(surf, func() { c.CloseModal(m.PluginID, m.SlotID) })
						return
					}
				}
				c.renderModalLoadingFallback(pal, m, k.timedOut)
			})
		})
	})
}

func (c *Controller) renderModalLoadingFallback(pal ui.Reader[theme.Palette], m *activeModalState, timedOut bool) {
	loc := locales.In(ui.Current().Locale())
	ui.Column().Key("plugin-modal-loading").Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		ui.Row().Style(
			s.Height(48), s.NoShrink(true), s.Width(s.Fill),
			s.Align(s.Center), s.Padding(0, 10, 0, 16), s.Gap(8),
			s.BorderWidth(0, 0, 1, 0), s.BorderColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.Line })),
		).Children(func() {
			if m.Icon != "" {
				ui.Icon(icons.ByName(m.Icon)).Style(
					s.Width(16), s.Height(16), s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkMuted })), s.NoShrink(true),
				)
			}
			ui.Text(m.Title).Style(
				s.FontSize(theme.FontH3), s.FontWeight(theme.WeightSemibold),
				s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.Ink })), s.Grow(1), s.MinWidth(0),
			)
			action.IconButton(action.IconSpec{
				Key:      "plugin-modal-loading-close",
				Icon:     icons.Close,
				Label:    loc.ExtClose,
				Tooltip:  loc.ExtClose,
				Size:     30,
				IconSize: 15,
				Tone:     action.IconToneMuted,
				OnClick:  func() { c.CloseModal(m.PluginID, m.SlotID) },
			})
		})
		ui.Column().Style(s.Grow(1), s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Gap(12), s.Padding(24)).Children(func() {
			msg := loc.CommonLoading()
			if timedOut {
				msg = loc.ExtMarketStatusLoadFailed() + " · " + loc.CommonTimeout()
			}
			ui.Text(msg).Style(
				s.FontSize(theme.FontControl),
				s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkMuted })),
			)
			if timedOut {
				ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
					action.Button(action.ButtonSpec{
						Key:   "plugin-modal-retry",
						Label: loc.CommonRetry,
						Tone:  action.ToneSecondary,
						Size:  action.SizeMD,
						OnClick: func() {
							if c.activeModal != nil {
								c.activeModal.TimedOut = false
								c.mountModalSlot(c.activeModal)
								c.bump()
							}
						},
					})
					action.Button(action.ButtonSpec{
						Key:     "plugin-modal-close-timeout",
						Label:   loc.ExtClose,
						Tone:    action.ToneGhost,
						Size:    action.SizeMD,
						OnClick: func() { c.CloseModal(m.PluginID, m.SlotID) },
					})
				})
			}
		})
	})
}

func (c *Controller) renderSubDialogLayer(
	dialog *overlay.DialogHost,
	pal ui.Reader[theme.Palette],
	winSize ui.Reader[ui.Size],
	openReader func() bool,
	activeSubDialog func() (pluginsurface.Surface, bool),
) {
	c.renderSubDialogOverlay("plugin-subdialog", dialog, pal, winSize, openReader, activeSubDialog, func(sk string) {
		c.dismissedSubDialogKey = sk
		c.suppressBackdropPress = true
		c.bump()
	})
}

// BuildSurfaceSubDialog 为声明式大表面（page/panel/settings 等）挂载独立的原生 SubDialog 浮层，
// 随所属表面生命周期自动启停，点击遮罩或按 Esc 先走独立取消通道并立即释放浮层。
func (c *Controller) BuildSurfaceSubDialog(owner, slotID, surfaceID string, slot uischema.SlotKind, sessionID string) {
	if c == nil || c.host.Surfaces == nil || !slot.IsDeclarativeSurface() {
		return
	}
	ctx := ui.Current()
	pal := theme.Reader()
	winSize := ctx.Size()
	reducedOfPal := theme.ReducedOf(pal)
	reducedFn := func() bool {
		return (c.host.ReduceMotion != nil && c.host.ReduceMotion()) || reducedOfPal()
	}

	localRev := ui.NewSignal(uint64(0))
	dismissedKey := ""
	var track theme.DialogMotionTrack

	ui.Watch(c.host.Surfaces.Rev, func(_, _ uint64) {
		surf, ok := c.host.Surfaces.DeclarativeSurface(owner, slotID, surfaceID, slot, sessionID)
		if !ok || surf.Document.SubDialog == nil {
			dismissedKey = ""
			return
		}
		if sk := subDialogIdentity(surf); dismissedKey != "" && dismissedKey != sk {
			dismissedKey = ""
		}
	})

	activeSubDialog := func() (pluginsurface.Surface, bool) {
		surf, ok := c.host.Surfaces.DeclarativeSurface(owner, slotID, surfaceID, slot, sessionID)
		if !ok || surf.Document.SubDialog == nil {
			return pluginsurface.Surface{}, false
		}
		if subDialogIdentity(surf) == dismissedKey {
			return pluginsurface.Surface{}, false
		}
		return surf, true
	}
	subOpenReader := func() bool {
		_ = localRev.Get()
		_ = c.host.Surfaces.Rev()
		_, ok := activeSubDialog()
		return ok
	}

	subDialog := overlay.BindDialogHost(&track, subOpenReader, reducedFn)
	keyPrefix := "plugin-surf-subdialog-" + slotID
	if surfaceID != "" {
		keyPrefix = "plugin-surf-subdialog-" + surfaceID
	}
	ui.Show(subDialog.Mounted.Get, func() {
		c.renderSubDialogOverlay(keyPrefix, subDialog, pal, winSize, subOpenReader, activeSubDialog, func(sk string) {
			dismissedKey = sk
			localRev.Set(localRev.Peek() + 1)
		})
	})
}

func (c *Controller) renderSubDialogOverlay(
	keyPrefix string,
	dialog *overlay.DialogHost,
	pal ui.Reader[theme.Palette],
	winSize ui.Reader[ui.Size],
	openReader func() bool,
	activeSubDialog func() (pluginsurface.Surface, bool),
	markDismissed func(subKey string),
) {
	dismissSub := func() {
		if surf, ok := activeSubDialog(); ok {
			sk := subDialogIdentity(surf)
			if surf.Document.SubDialog != nil && surf.Document.SubDialog.DismissActionID != "" {
				_ = c.host.Surfaces.SubmitDismissAction(surf, surf.Document.SubDialog.DismissActionID)
			}
			markDismissed(sk)
		}
	}

	dialog.Build(overlay.DialogHostSpec{
		BackdropKey: keyPrefix + "-backdrop",
		HostKey:     keyPrefix + "-host",
		OnBackdropPress: func(down bool) {
			if down {
				dismissSub()
			}
		},
	}, func() {
		subCard := ui.Column().Key(keyPrefix+"-card").Style(
			s.Width(func() s.Length {
				return s.Px(min(float32(420), max(float32(300), winSize.Get().Width-32)))
			}),
			s.MaxHeight(func() s.Length {
				return s.Px(max(float32(200), winSize.Get().Height-48))
			}),
			s.BorderWidth(1), s.Overflow(s.Clip),
			theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
				return s.Of(s.Radius(cur.RDialog), s.Background(cur.Float), s.BorderColor(cur.Line), theme.DialogShadowAttr(cur.DarkMix))
			}),
		).Role(ui.RoleDialog)
		dialog.BindCard(subCard)

		ui.Show(openReader, func() {
			subCard.OverlayShortcut(0, ui.KeyEscape, dismissSub)
		})

		subKeyMemo := ui.NewMemo(func() string {
			_ = openReader()
			if surf, ok := activeSubDialog(); ok {
				return subDialogIdentity(surf)
			}
			return ""
		})
		subCard.Children(func() {
			ui.DynamicOn(subKeyMemo.Get, func(sk string) {
				if sk == "" {
					return
				}
				if surf, ok := activeSubDialog(); ok {
					c.host.Surfaces.BuildSubDialogBody(surf, func() {
						markDismissed(sk)
					})
				}
			})
		})
	})
}

func (c *Controller) hasBlockingModalChildOverlay(activeSubDialog func() (pluginsurface.Surface, bool)) bool {
	if _, hasSub := activeSubDialog(); hasSub {
		return true
	}
	if m := c.activeModal; m != nil && m.Presentation == pluginapi.PresentationTSX && c.host.HasTSXOverlay != nil {
		return c.host.HasTSXOverlay(m.SurfaceID)
	}
	return false
}

func subDialogIdentity(surf pluginsurface.Surface) string {
	if surf.Document.SubDialog == nil {
		return ""
	}
	return strings.Join([]string{surf.Owner, surf.Generation, surf.SurfaceID, surf.Document.SubDialog.ID}, "\x00")
}
