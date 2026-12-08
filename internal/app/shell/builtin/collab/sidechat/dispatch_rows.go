// dispatch_rows.go 提供交办提案卡的通用去处行、已选定收束过程行与模型选择弹层辅助渲染。
package sidechat

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/modelpicker"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func buildDispatchDestRow(
	pal theme.Palette,
	key string,
	icon *ui.SVG,
	label, tip string,
	busyFn, disabledFn func() bool,
	reduced bool,
	trailing func(),
	onPick func(),
) {
	enabledFn := func() bool { return !disabledFn() }
	row := ui.Row().Key(key).Group().Style(
		s.Width(s.Fill), s.Height(34), s.Align(s.Center),
		s.Padding(0, theme.Space4, 0, theme.Space10), s.Gap(theme.Space8), s.Radius(pal.RBtn),
		s.Background(pal.Card),
		s.When(enabledFn,
			s.Hover(s.Background(pal.CardHover)),
			s.Pressed(s.Background(pal.Elevated)),
		),
	)
	pal.Hover(row)

	row.Children(func() {
		pick := ui.ButtonBase().Key(key+"-pick").Style(
			s.Grow(1), s.MinWidth(0), s.Height(s.Fill), s.Align(s.Center),
			s.When(enabledFn, s.Cursor(s.CursorPointer)),
		).Label(label).Tooltip(tip).Disabled(disabledFn)
		pick.Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space8)).Children(func() {
				ui.Show(busyFn, func() {
					anim.DrawStatusSpinner(15, pal.InkMuted, reduced)
				}, func() {
					ui.Icon(icon).Style(s.Width(15), s.Height(15), s.TextColor(pal.InkMuted), s.NoShrink(true))
				})
				ui.Text(label).Style(
					s.FontSize(theme.FontSmall), s.TextColor(pal.Ink),
					s.SingleLine(true), s.Grow(1), s.MinWidth(0),
				)
			})
		})
		pick.OnClick(func() {
			if !disabledFn() && onPick != nil {
				onPick()
			}
		})

		if trailing != nil {
			trailing()
			return
		}

		goWrap := ui.Box().Style(
			s.Margin(0, theme.Space4, 0, 0), s.NoShrink(true),
			s.Opacity(0),
			s.When(enabledFn, s.GroupHover(s.Opacity(1)), s.GroupFocusWithin(s.Opacity(1))),
		)
		pal.Hover(goWrap).Children(func() {
			ui.Icon(icons.Chevron).Style(s.Width(13), s.Height(13), s.TextColor(pal.InkFaint))
		})
	})
}

func (p *Plugin) buildResolvedDispatchRow(
	pal theme.Palette,
	tr sideMessages,
	cardKey, title string,
	st *dispatchCardUIState,
	ph dispatchViewPhase,
) {
	ic := icons.Forward
	chosenTitle := tr.DispatchDoneMain()
	switch ph.dest {
	case "existing":
		ic = icons.Repeat
		targetName := strings.TrimSpace(ph.targetTitle)
		if targetName == "" {
			if sum, ok := p.lookupSessionUI(ph.targetID); ok && strings.TrimSpace(sum.Title) != "" {
				targetName = sum.Title
			} else {
				targetName = ph.targetID
			}
		}
		chosenTitle = tr.DispatchDoneExisting(targetName)
	case "new":
		ic = icons.SquarePen
		chosenTitle = tr.DispatchDoneNew()
	case "here":
		ic = icons.MessageCircle
		chosenTitle = tr.DispatchDoneHere()
	}

	reduced := pal.Reduced || (p.app != nil && p.app.ReduceMotion())
	trailing := ""
	if ph.failed {
		trailing = tr.DispatchStatusFailed()
	}
	canJump := ph.targetID != "" && (ph.dest == "new" || ph.dest == "existing")

	renderInner := func(interactive bool) {
		fgAttr := func(base, hover s.Color) s.Attr {
			if !interactive {
				return s.TextColor(base)
			}
			return s.Of(
				s.TextColor(base),
				s.GroupHover(s.TextColor(hover)),
				s.GroupFocusWithin(s.TextColor(hover)),
				theme.HoverAttr(pal.Animating),
			)
		}
		ui.Row().Style(s.Align(s.Center), s.Gap(6), s.MaxWidth(s.Percent(100))).Children(func() {
			ui.Icon(ic).Style(s.Width(13), s.Height(13), fgAttr(pal.InkFaint, pal.InkMuted), s.NoShrink(true))
			ui.Text(chosenTitle).Style(s.FontSize(13), fgAttr(pal.InkFaint, pal.InkMuted), s.SingleLine(true), s.NoShrink(true))
			if title != "" {
				dotAttrs := []s.Attr{s.Width(2), s.Height(2), s.Radius(1), s.Background(pal.InkFaint.Alpha(0.45)), s.NoShrink(true)}
				if interactive {
					dotAttrs = append(dotAttrs, s.GroupHover(s.Background(pal.InkMuted.Alpha(0.45))))
				}
				ui.Box().Style(dotAttrs...)
				if ph.running {
					ui.Box().Style(s.Shrink(1), s.MinWidth(0), s.Overflow(s.Clip)).Children(func() {
						anim.PlumeGlideText(title, 13, pal.InkFaint, pal.Ink, reduced)
					})
				} else {
					ui.Text(title).Style(
						s.FontSize(13), fgAttr(pal.InkFaint, pal.InkMuted),
						s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0),
					)
				}
			}
			if trailing != "" {
				ui.Text(trailing).Style(
					s.FontSize(13), s.TextColor(pal.Danger),
					s.Margin(0, 0, 0, 2), s.SingleLine(true), s.NoShrink(true),
				)
			}
			if canJump {
				ui.Icon(icons.Chevron).Style(
					s.Width(12), s.Height(12),
					fgAttr(pal.InkFaint.Alpha(0.80), pal.InkMuted.Alpha(0.80)),
					s.NoShrink(true),
				)
			}
		})
	}

	if canJump {
		targetID := ph.targetID
		targetLabel := strings.TrimSpace(st.TargetTitle)
		if targetLabel == "" {
			targetLabel = title
		}
		btn := ui.ButtonBase().Key(cardKey+"-jump-"+targetID).Group().Style(
			s.AlignSelf(s.Start), s.MaxWidth(s.Percent(100)), s.Height(24),
			s.Padding(0), s.Radius(pal.RSM), s.Align(s.Center), s.Cursor(s.CursorPointer),
		).Label(tr.DispatchOpenSessionTip() + ": " + targetLabel)
		if ph.errText != "" {
			btn.Tooltip(ph.errText)
		}
		pal.Hover(btn).Children(func() {
			renderInner(true)
		})
		btn.OnClick(func() { p.openSession(targetID) })
		return
	}

	row := ui.Row().Key(cardKey+"-done").Style(
		s.AlignSelf(s.Start), s.MaxWidth(s.Percent(100)), s.Height(24), s.Align(s.Center),
	)
	if ph.errText != "" {
		row.Tooltip(ph.errText)
	}
	row.Children(func() {
		renderInner(false)
	})
}

func (p *Plugin) resolveDispatchModelInfo(modelID string) (state.ComposerModel, bool) {
	if p.app == nil {
		return state.ComposerModel{}, false
	}
	if id := strings.TrimSpace(modelID); id != "" {
		for _, m := range p.app.Models {
			if m.Id == id || m.ModelID == id {
				return m, true
			}
		}
	}
	return p.app.ActiveModel()
}

func (p *Plugin) modelDisplayLabel(modelID, fallback string) string {
	id := strings.TrimSpace(modelID)
	if id == "" {
		return fallback
	}
	if p.app != nil {
		for _, m := range p.app.Models {
			if m.Id == id && strings.TrimSpace(m.Name) != "" {
				return m.Name
			}
		}
	}
	return id
}

func (p *Plugin) buildModelPickerPopover(
	pal theme.Palette,
	key string,
	mp *modelpicker.State,
	selectedFunc func() string,
	followLabel string,
	onPick func(modelID string),
	onClose func(),
) {
	modelpicker.BuildPopover(pal, mp, modelpicker.Spec{
		Key:           key,
		Label:         followLabel,
		PlainRowLabel: true,
		SelectedFunc:  selectedFunc,
		OptionsFunc: func() []modelpicker.Option {
			if p.app == nil || len(p.app.Models) == 0 {
				return nil
			}
			opts := make([]modelpicker.Option, 0, len(p.app.Models))
			for _, mdl := range p.app.Models {
				id := strings.TrimSpace(mdl.Id)
				if id == "" {
					continue
				}
				opts = append(opts, modelpicker.Option{
					ID:       id,
					ModelID:  strings.TrimSpace(mdl.ModelID),
					Name:     strings.TrimSpace(mdl.Name),
					Provider: strings.TrimSpace(mdl.Provider),
					Window:   strings.TrimSpace(mdl.Window),
				})
			}
			return opts
		},
		FollowDefaultLabel: followLabel,
		Placement:          kit.PopoverBottom,
		Align:              kit.PopoverAlignEnd,
		Reduced:            pal.Reduced,
		OnSelect:           onPick,
		OnClose:            onClose,
	})
}
