// session_title_offer.go 渲染顶栏动态标题更新建议芯片与锚点轻浮层，并处理采纳、保留原名与单会话静音动作。
package sessionctl

import (
	"context"
	"log"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	deskwin "plume/internal/app/desktop/windows"
	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const (
	titleOfferChipHeight   float32 = 24
	titleOfferPopoverWidth float32 = 304
)

type titleOfferViewKey struct {
	sid           string
	ordinal       int
	proposedTitle string
	titleAtOffer  string
}

func (c *Controller) buildChatTitleOfferControl(
	r ui.Reader[theme.Palette],
	readMsgs func() locales.Messages,
	cp *state.ChatPane,
	keyPrefix, sessionID string,
) {
	a := c.App
	ui.DynamicOn(func() titleOfferViewKey {
		_ = a.Signals.Watch(kit.DomainSidebar)
		_ = a.Signals.Watch(kit.DomainChat)
		sum, ok := a.FindSession(sessionID)
		if !ok || sum.Archived || sum.TitleEdited {
			return titleOfferViewKey{}
		}
		offer := sum.PendingTitleOffer()
		if offer == nil {
			return titleOfferViewKey{}
		}
		return titleOfferViewKey{
			sid:           sessionID,
			ordinal:       offer.Ordinal,
			proposedTitle: offer.ProposedTitle,
			titleAtOffer:  offer.TitleAtOffer,
		}
	}, func(key titleOfferViewKey) {
		if key.ordinal <= 0 || key.proposedTitle == "" {
			return
		}
		var anchorHandle ui.Element
		openFn := func() bool {
			_ = a.Signals.Watch(kit.DomainOverlays)
			return c.titleOfferOpen != nil && c.titleOfferOpen[keyPrefix]
		}
		accentCol := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Accent })
		primitive.ClickableBox(primitive.ClickableBoxSpec{
			Key:   keyPrefix + "-title-offer-chip",
			Label: locales.TitleOfferChipLabel,
			Tooltip: func() string {
				if openFn() {
					return ""
				}
				return readMsgs().TitleOfferChipTooltip(key.proposedTitle)
			},
			TooltipPlacement: theme.TooltipBottom,
			Tone:             primitive.ToneGhost,
			Radius:           primitive.RadiusSM,
			Height:           titleOfferChipHeight,
			Padding:          s.Padding(0, 7),
			Align:            s.Center,
			Active:           openFn,
			Expanded:         openFn,
			HasExpanded:      true,
			Ref:              &anchorHandle,
			ExtraStyle: []s.Attr{
				s.NoShrink(true),
				s.BorderWidth(1),
				theme.StyleOf(r, func(cur theme.Palette) s.Attr {
					return s.Of(
						s.Background(cur.Accent.Alpha(theme.Lerp(0.08, 0.14, cur.DarkMix))),
						s.BorderColor(cur.Accent.Alpha(theme.Lerp(0.24, 0.34, cur.DarkMix))),
						s.Hover(s.Background(cur.Accent.Alpha(theme.Lerp(0.14, 0.22, cur.DarkMix)))),
						theme.HoverAttr(cur.Animating),
					)
				}),
			},
			OnClick: func() {
				c.toggleTitleOfferPopover(cp, keyPrefix)
			},
			Children: func(_ primitive.InteractiveState) {
				ui.Row().Style(s.Align(s.Center), s.Gap(4)).Children(func() {
					ui.Icon(icons.Sparkles).Style(
						s.Width(12), s.Height(12), s.TextColor(accentCol), s.NoShrink(true),
					)
					ui.Text(locales.TitleOfferChipLabel).Style(
						s.FontSize(theme.FontCaption), s.FontWeight(theme.WeightMedium),
						s.TextColor(accentCol), s.SingleLine(true),
					)
				})
			},
		})

		c.buildTitleOfferPopover(r, readMsgs, keyPrefix, key, openFn, &anchorHandle)
	})
}

func (c *Controller) buildTitleOfferPopover(
	r ui.Reader[theme.Palette],
	readMsgs func() locales.Messages,
	keyPrefix string,
	key titleOfferViewKey,
	openFn func() bool,
	anchorHandle *ui.Element,
) {
	a := c.App
	overlay.Popover(overlay.PopoverSpec{
		Key:  keyPrefix + "-title-offer-popover",
		Open: openFn,
		AnchorRect: func() ui.Rect {
			if anchorHandle != nil && anchorHandle.Valid() {
				return anchorHandle.Bounds()
			}
			return ui.Rect{}
		},
		Placement:    overlay.PlacementBottom,
		Align:        overlay.AlignStart,
		Width:        titleOfferPopoverWidth,
		Surface:      overlay.SurfacePanel,
		ClosePolicy:  overlay.KeepOpen,
		HandleEscape: true,
		Role:         ui.RoleDialog,
		Label:        locales.TitleOfferPopoverTitle,
		OnClose: func() {
			c.closeTitleOfferPopover(keyPrefix)
		},
		Body: func(_ ui.Element) {
			ui.Column().Style(s.Width(s.Fill), s.Padding(12, 14, 12, 14), s.Gap(10)).Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6)).Children(func() {
					ui.Icon(icons.Sparkles).Style(
						s.Width(13), s.Height(13), s.NoShrink(true),
						s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Accent })),
					)
					primitive.Text(primitive.TextSpec{
						Key:        keyPrefix + "-title-offer-head",
						Size:       primitive.SizeCaption,
						Weight:     theme.WeightMedium,
						Tone:       primitive.TextMuted,
						SingleLine: true,
						Value:      locales.TitleOfferPopoverTitle,
					})
				})

				ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
					primitive.Text(primitive.TextSpec{
						Key:    keyPrefix + "-title-offer-proposed",
						Size:   primitive.SizeTitle,
						Weight: theme.WeightSemibold,
						Tone:   primitive.TextInk,
						Value:  func() string { return key.proposedTitle },
					})
					primitive.Text(primitive.TextSpec{
						Key:        keyPrefix + "-title-offer-current",
						Size:       primitive.SizeCaption,
						Tone:       primitive.TextFaint,
						SingleLine: true,
						Value: func() string {
							_ = a.Signals.Watch(kit.DomainSidebar)
							curTitle := key.titleAtOffer
							if sum, ok := a.FindSession(key.sid); ok && strings.TrimSpace(sum.Title) != "" {
								curTitle = sum.Title
							}
							return readMsgs().TitleOfferCurrentLabel(curTitle)
						},
					})
				})

				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6)).Children(func() {
					action.Button(action.ButtonSpec{
						Key:   keyPrefix + "-title-offer-accept",
						Label: locales.TitleOfferAccept,
						Icon:  icons.Check,
						Tone:  action.TonePrimary,
						Size:  action.SizeSM,
						OnClick: func() {
							c.AcceptTitleOffer(key.sid, key.ordinal)
						},
					})
					action.Button(action.ButtonSpec{
						Key:   keyPrefix + "-title-offer-keep",
						Label: locales.TitleOfferKeep,
						Tone:  action.ToneGhost,
						Size:  action.SizeSM,
						OnClick: func() {
							c.DismissTitleOffer(key.sid, key.ordinal, false)
						},
					})
					ui.Spacer()
					action.Button(action.ButtonSpec{
						Key:   keyPrefix + "-title-offer-suppress",
						Label: locales.TitleOfferSuppress,
						Icon:  icons.BellOff,
						Tone:  action.ToneGhost,
						Size:  action.SizeSM,
						OnClick: func() {
							c.DismissTitleOffer(key.sid, key.ordinal, true)
						},
					})
				})
			})
		},
	})
}

func (c *Controller) toggleTitleOfferPopover(cp *state.ChatPane, keyPrefix string) {
	if c == nil || c.App == nil {
		return
	}
	wasOpen := c.titleOfferOpen != nil && c.titleOfferOpen[keyPrefix]
	c.closeAllTitleOfferPopoversQuiet()
	if !wasOpen {
		c.App.CloseSessionMenu()
		c.App.WindowForPane(cp).CloseTransientPopovers()
		if c.titleOfferOpen == nil {
			c.titleOfferOpen = map[string]bool{}
		}
		c.titleOfferOpen[keyPrefix] = true
	}
	c.App.Signals.Notify(kit.DomainOverlays)
}

func (c *Controller) closeTitleOfferPopover(keyPrefix string) {
	if c == nil || c.App == nil || c.titleOfferOpen == nil || !c.titleOfferOpen[keyPrefix] {
		return
	}
	delete(c.titleOfferOpen, keyPrefix)
	c.App.Signals.Notify(kit.DomainOverlays)
}

func (c *Controller) closeAllTitleOfferPopoversQuiet() {
	if c == nil || len(c.titleOfferOpen) == 0 {
		return
	}
	clear(c.titleOfferOpen)
}

func (c *Controller) nextTitleOfferGen(sessionID string) uint64 {
	if c.titleOfferGen == nil {
		c.titleOfferGen = map[string]uint64{}
	}
	next := c.titleOfferGen[sessionID] + 1
	c.titleOfferGen[sessionID] = next
	return next
}

// AcceptTitleOffer 采纳指定会话的挂起标题更新建议，原子落盘并刷新侧栏、顶栏、托盘与独立副窗。
func (c *Controller) AcceptTitleOffer(sessionID string, ordinal int) {
	if c == nil || c.App == nil || sessionID == "" || ordinal <= 0 {
		return
	}
	a := c.App
	c.closeAllTitleOfferPopoversQuiet()
	sum, ok := a.FindSession(sessionID)
	if !ok {
		a.Signals.Notify(kit.DomainOverlays)
		return
	}
	offer := sum.PendingTitleOffer()
	if offer == nil || offer.Ordinal != ordinal {
		a.Signals.Notify(kit.DomainOverlays)
		return
	}
	completedTurns := countCompletedSessionTurns(a.Views[sessionID])

	applyOnUI := func(updated session.Summary) {
		if a.PatchSessionSummary(sessionID, func(cur *session.Summary) {
			cur.Title = updated.Title
			cur.TitleRefresh = updated.TitleRefresh.Clone()
		}) {
			if a.Host.RefreshTray != nil {
				a.Host.RefreshTray()
			}
			deskwin.NotifyPopoutWindows(a)
			a.Signals.Notify(kit.DomainSidebar, kit.DomainChat, kit.DomainOverlays)
		}
	}

	if a.RT == nil || a.RT.Data == nil || a.RT.Data.Store == nil {
		next := sum
		next.Title = offer.ProposedTitle
		st := sum.TitleRefresh.Clone()
		if st == nil {
			st = &session.TitleRefreshState{}
		}
		st.TitleTurn = completedTurns
		st.PendingOffer = nil
		next.TitleRefresh = st
		applyOnUI(next)
		return
	}

	gen := c.nextTitleOfferGen(sessionID)
	store := a.RT.Data.Store
	accepted := state.SubmitSessionWrite(a.RT, func() (session.Summary, error) {
		updated, applied, err := store.AcceptTitleOffer(context.Background(), sessionID, ordinal, completedTurns)
		if err != nil || !applied {
			return session.Summary{}, err
		}
		return updated, nil
	}, func(updated session.Summary, err error) {
		if c.titleOfferGen[sessionID] != gen {
			return
		}
		if err != nil {
			log.Printf("plume: accept title offer failed for session %q: %v", sessionID, err)
			a.PushToast(ui.Toast{Title: locales.AppHistoryUpdateFailedToast(err.Error()), Type: "error"})
			a.Signals.Notify(kit.DomainOverlays)
			return
		}
		if updated.ID == "" {
			a.Signals.Notify(kit.DomainOverlays)
			return
		}
		applyOnUI(updated)
	})
	if !accepted {
		log.Printf("plume: accept title offer queue closed for session %q", sessionID)
		a.Signals.Notify(kit.DomainOverlays)
	}
}

// DismissTitleOffer 忽略当前挂起标题建议；suppress 为 true 时同时永久静音该会话后续标题提议。
func (c *Controller) DismissTitleOffer(sessionID string, ordinal int, suppress bool) {
	if c == nil || c.App == nil || sessionID == "" {
		return
	}
	a := c.App
	c.closeAllTitleOfferPopoversQuiet()
	sum, ok := a.FindSession(sessionID)
	if !ok {
		a.Signals.Notify(kit.DomainOverlays)
		return
	}

	applyOnUI := func(updated session.Summary) {
		if a.PatchSessionSummary(sessionID, func(cur *session.Summary) {
			cur.TitleRefresh = updated.TitleRefresh.Clone()
		}) {
			deskwin.NotifyPopoutWindows(a)
			a.Signals.Notify(kit.DomainSidebar, kit.DomainChat, kit.DomainOverlays)
		}
	}

	if a.RT == nil || a.RT.Data == nil || a.RT.Data.Store == nil {
		next := sum
		st := sum.TitleRefresh.Clone()
		if st == nil {
			st = &session.TitleRefreshState{}
		}
		if st.PendingOffer != nil && (ordinal <= 0 || st.PendingOffer.Ordinal == ordinal) {
			st.PendingOffer = nil
		}
		if suppress {
			st.SuggestionsOff = true
			st.PendingOffer = nil
		}
		next.TitleRefresh = st
		applyOnUI(next)
		return
	}

	gen := c.nextTitleOfferGen(sessionID)
	store := a.RT.Data.Store
	accepted := state.SubmitSessionWrite(a.RT, func() (session.Summary, error) {
		updated, changed, err := store.DismissTitleOffer(context.Background(), sessionID, ordinal, suppress)
		if err != nil || !changed {
			return session.Summary{}, err
		}
		return updated, nil
	}, func(updated session.Summary, err error) {
		if c.titleOfferGen[sessionID] != gen {
			return
		}
		if err != nil {
			log.Printf("plume: dismiss title offer failed for session %q: %v", sessionID, err)
			a.PushToast(ui.Toast{Title: locales.AppHistoryUpdateFailedToast(err.Error()), Type: "error"})
			a.Signals.Notify(kit.DomainOverlays)
			return
		}
		if updated.ID == "" {
			a.Signals.Notify(kit.DomainOverlays)
			return
		}
		applyOnUI(updated)
	})
	if !accepted {
		log.Printf("plume: dismiss title offer queue closed for session %q", sessionID)
		a.Signals.Notify(kit.DomainOverlays)
	}
}

func countCompletedSessionTurns(view *state.SessionView) int {
	if view == nil {
		return 0
	}
	turns := 0
	for _, msg := range view.Messages {
		if msg == nil || msg.Mine || strings.TrimSpace(msg.FromPlugin) != "" || strings.TrimSpace(msg.Origin) != "" {
			continue
		}
		if msg.Done && !msg.Stopped && strings.TrimSpace(msg.Failed) == "" {
			turns++
		}
	}
	return turns
}
