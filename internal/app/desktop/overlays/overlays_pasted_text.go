// overlays_pasted_text.go 渲染主输入框内联粘贴文本芯片的锚点预览与就地编辑弹层（支持展开为纯文本、复制与移除）。
package overlays

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/pane"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/primitive"
	uicomposer "plume/internal/ui/engines/richinput/composer"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const pastedTextPopoverWidth float32 = 420

// buildPastedTextPreviewPopoverFor 在点击输入框内联粘贴文本芯片后弹出锚点预览/编辑浮层。
func (a *view) buildPastedTextPreviewPopoverFor(win *state.WindowScope, ps *state.PaneScope) {
	if win == nil {
		win = a.app.MainWindow()
	}
	if ps == nil {
		ps = win.ActivePaneScope()
	}
	r := theme.Reader()
	overlay.PopoverHostKeyed(func() string {
		_ = ps.WatchTransientComposerPopoverOpen()
		if ps != nil && ps.Pane != nil {
			comp := ps.Pane.EnsureComposer()
			_ = comp.ComposerSignals().WatchDraftRev()
			return comp.PastePreviewID
		}
		_ = a.app.Composer.ComposerSignals().WatchDraftRev()
		return a.app.Composer.PastePreviewID
	}, func(attID string) {
		comp := &a.app.Composer.ComposerUIState
		if ps != nil && ps.Pane != nil {
			comp = ps.Pane.EnsureComposer()
		}
		draft := &comp.ComposerDraftState
		notifyPasteChanged := func() {
			if ps != nil && win.AnchorPaneID == ps.PaneID {
				win.ClearAnchorPane()
			}
			comp.ComposerSignals().BumpDraft()
			if ps != nil {
				ps.SyncTransientComposerPopovers()
			}
		}
		current, ok := draft.FindAttachmentByID(attID)
		if !ok || !current.IsPastedText() {
			// 因为视图构建期内严禁同步修改响应信号或触发 ClearAnchorPane，所以延至 Post 收口并复核 ID 防止误关新弹层。
			staleID := attID
			ui.Current().Post(func() {
				if draft.PastePreviewID != staleID {
					return
				}
				if att, stillOK := draft.FindAttachmentByID(staleID); stillOK && att.IsPastedText() {
					return
				}
				draft.PastePreviewID = ""
				draft.AttachmentChips.AnchorRect = ui.Rect{}
				notifyPasteChanged()
			})
			return
		}
		closePreview := func() {
			draft.PastePreviewID = ""
			draft.AttachmentChips.AnchorRect = ui.Rect{}
			draft.AttachmentChips.Version++
			notifyPasteChanged()
		}
		lastAnchorRect := draft.AttachmentChipRect(current.Id)
		spec := overlay.PopoverSpec{
			Key:       ps.ScopedOverlayKey("paste-preview-popover"),
			Anchor:    draft.InputHandle,
			Column:    ps.PaneHandle(),
			Placement: overlay.PlacementTop,
			Align:     overlay.AlignStart,
			Width:     pastedTextPopoverWidth,
			MaxHeight: 380,
			Surface:   overlay.SurfacePanel,
			Role:      ui.RoleDialog,
			Label:     locales.ChatPastedTextPopoverLabel,
			OnClose:   closePreview,
			Body: func(_ ui.Element) {
				a.buildPastedTextPopoverContent(win, ps, comp, draft, current, r, closePreview, notifyPasteChanged)
			},
		}
		if lastAnchorRect.W > 0 && lastAnchorRect.H > 0 {
			c := ui.Current()
			winSize := c.Size()
			spec.AnchorRect = func() ui.Rect {
				_ = winSize.Get()
				_ = comp.ComposerSignals().WatchDraftRev()
				if draft.InputHandle.Valid() {
					_ = draft.InputHandle.Bounds()
				}
				if rect := draft.ComposerField.ChipRect(current.Id); rect.W > 0 && rect.H > 0 {
					lastAnchorRect = rect
					return rect
				}
				return lastAnchorRect
			}
		}
		overlay.Popover(spec)
	})
}

func (a *view) buildPastedTextPopoverContent(
	win *state.WindowScope,
	ps *state.PaneScope,
	comp *pane.ComposerUIState,
	draft *pane.ComposerDraftState,
	current pane.PendingAttachment,
	r ui.Reader[theme.Palette],
	closePreview func(),
	notifyPasteChanged func(),
) {
	c := ui.Current()
	valSig := ui.NewSignal(current.TextBody)
	metrics := func() (fontSize, lineH float32) {
		fontSize = ui.Untrack(a.app.Prefs.FontSizeValue)
		if fontSize <= 0 {
			fontSize = uicomposer.DefaultFontSize
		}
		return fontSize, uicomposer.DefaultLineHeight
	}
	focusInput := func() {
		if draft.InputHandle.Valid() {
			draft.InputHandle.Focus()
		}
	}
	syncCrossWindow := func() {
		a.app.NotifyPopoutWindows()
		if a.host.SyncDraftCrossWindow == nil {
			return
		}
		sid := ""
		if ps != nil && ps.Pane != nil {
			sid = ps.Pane.SessionID
		}
		if sid == "" {
			sid = a.app.ActiveSessionID()
		}
		isPopout := (win != nil && win.Popout) || (ps != nil && ps.Pane != nil && ps.Pane.IsPopout())
		a.host.SyncDraftCrossWindow(sid, isPopout, draft.Input)
	}

	ui.Column().Style(s.Width(s.Fill), s.Padding(10, 12), s.Gap(8)).Children(func() {
		buildPastedTextPopoverHeader(c, r, valSig, closePreview)
		form.TextArea(form.TextAreaSpec{
			InputKey:    ps.ScopedOverlayKey("paste-preview-editor-" + current.Id),
			Value:       valSig,
			Label:       locales.ChatPastedTextEditLabel,
			Height:      176,
			FontSize:    12,
			LineHeight:  1.5,
			PadX:        10,
			PadY:        8,
			CardBg:      true,
			Monospace:   true,
			FocusAccent: true,
			OnChange: func(next string) {
				fontSize, lineH := metrics()
				m := locales.In(ui.Untrack(c.Locale))
				if draft.UpdatePastedAttachmentText(current.Id, next, m, 0, fontSize, lineH) {
					comp.ComposerSignals().BumpDraft()
					syncCrossWindow()
				}
			},
		})
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6)).Children(func() {
			buildPastedTextActionBtn(r, "paste-preview-unfold", icons.WrapText, locales.ChatPastedTextUnfold, false, func() {
				fontSize, lineH := metrics()
				m := locales.In(ui.Untrack(c.Locale))
				if unfolded, _ := draft.UnfoldPastedAttachment(current.Id, m, 0, fontSize, lineH); unfolded {
					notifyPasteChanged()
					syncCrossWindow()
					focusInput()
				}
			})
			buildPastedTextActionBtn(r, "paste-preview-copy", icons.Copy, locales.CommonCopy, false, func() {
				text := valSig.Peek()
				if strings.TrimSpace(text) == "" {
					if att, ok := draft.FindAttachmentByID(current.Id); ok {
						text = att.TextBody
					}
				}
				c.WriteClipboard(text)
				a.app.PushToast(ui.Toast{Title: ui.Untrack(locales.ChatPastedTextCopiedToast), Type: "success"})
			})
			ui.Box().Style(s.Grow(1))
			buildPastedTextActionBtn(r, "paste-preview-remove", icons.Trash2, locales.CommonRemove, true, func() {
				fontSize, lineH := metrics()
				m := locales.In(ui.Untrack(c.Locale))
				if removed, _ := draft.RemoveAttachmentChipByID(current.Id, m, 0, fontSize, lineH); removed {
					notifyPasteChanged()
					syncCrossWindow()
					focusInput()
				}
			})
		})
	})
}

func buildPastedTextPopoverHeader(c *ui.Context, r ui.Reader[theme.Palette], valSig *ui.Signal[string], onClose func()) {
	ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6)).Children(func() {
		ui.Icon(icons.FileText).Style(
			s.Width(13), s.Height(13), s.NoShrink(true),
			s.TextColor(func() s.Color { return r.Get().InkMuted }),
		)
		ui.Text(locales.ChatPastedTextTitle).Style(
			s.FontSize(12.5), s.FontWeight(theme.WeightMedium), s.SingleLine(true), s.NoShrink(true),
			s.TextColor(s.Palette.Text),
		)
		ui.Text(func() string {
			return kit.FormatPastedTextStatsLine(valSig.Get(), locales.In(c.Locale()))
		}).Style(
			s.FontSize(11.5), s.FontFeatures("tnum"), s.SingleLine(true), s.Shrink(1), s.MinWidth(0),
			s.TextColor(s.Palette.TextMuted),
		)
		ui.Box().Style(s.Grow(1))
		primitive.ClickableBox(primitive.ClickableBoxSpec{
			Key:              "paste-preview-close",
			Label:            locales.ExtClose,
			Tooltip:          locales.ExtClose,
			TooltipPlacement: theme.TooltipTop,
			Tone:             primitive.ToneBare,
			Radius:           primitive.RadiusXS,
			Width:            22,
			Height:           22,
			Justify:          s.Center,
			ShrinkZero:       true,
			ExtraStyle: []s.Attr{
				theme.StyleOf(r, func(cur theme.Palette) s.Attr {
					return s.Of(
						s.TextColor(cur.InkFaint),
						s.Hover(s.Background(cur.CardHover), s.TextColor(cur.Ink)),
						theme.HoverAttr(cur.Animating),
					)
				}),
			},
			OnClick: onClose,
			Children: func(_ primitive.InteractiveState) {
				action.AnimatedIconGroup("paste-preview-close-ic", icons.Close, 12, s.Color{})
			},
		})
	})
}

func buildPastedTextActionBtn(
	r ui.Reader[theme.Palette],
	key string,
	icon *ui.SVG,
	label func() string,
	danger bool,
	onClick func(),
) {
	primitive.ClickableBox(primitive.ClickableBoxSpec{
		Key:        key,
		Label:      label,
		Tone:       primitive.ToneGhost,
		Radius:     primitive.RadiusSM,
		Height:     26,
		Padding:    s.Padding(0, 8),
		Gap:        5,
		ShrinkZero: true,
		OnClick:    onClick,
		Children: func(st primitive.InteractiveState) {
			fgFn := func() s.Color {
				cur := r.Get()
				if danger {
					return cur.Danger
				}
				if st.Hovered() {
					return cur.Ink
				}
				return cur.InkMuted
			}
			ui.Icon(icon).Style(s.Width(12), s.Height(12), s.NoShrink(true), s.TextColor(fgFn))
			ui.Text(label).Style(s.FontSize(12), s.FontWeight(theme.WeightMedium), s.SingleLine(true), s.TextColor(fgFn))
		},
	})
}
