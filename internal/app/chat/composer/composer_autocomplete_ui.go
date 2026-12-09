// composer_autocomplete_ui.go 处理补全键盘/鼠标确认应用并渲染补全候选浮层。
package composer

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/egoist/mygo/i18n"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/core/commands"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (a *view) handleAutocompleteKeyFor(pc paneComposer, key ui.Key, mods ui.Modifiers) bool {
	ac := pc.ac
	if !ac.Open || mods != 0 {
		return false
	}
	switch key {
	case ui.KeyEscape:
		a.dismissAc(ac)
		return true
	case ui.KeyUp, ui.KeyDown:
		if n := len(ac.Items); n > 0 {
			delta := 1
			if key == ui.KeyUp {
				delta = n - 1
			}
			ac.Active = (ac.Active + delta) % n
			scrollAutocompleteActiveIntoViewFor(ac)
			a.Signals.Notify(kit.DomainOverlays)
			return true
		}
	case ui.KeyTab, ui.KeyEnter:
		if ac.Active >= 0 && ac.Active < len(ac.Items) {
			a.applyAutocompleteFromRichKeyFor(pc, key, ac.Items[ac.Active])
			return true
		}
	}
	return false
}
func (a *view) applyAutocompleteInsertRichFor(pc paneComposer, trig state.ComposerTrigger, item state.AcItem) {
	pc.draft.ComposerField.SyncExternal(&pc.draft.Input)
	plain := pc.draft.ComposerField.PlainText()
	n := utf8.RuneCountInString(plain)
	start, end := min(max(trig.StartRune, 0), n), min(max(trig.EndRune, min(max(trig.StartRune, 0), n)), n)
	insert := item.Insert
	if insert == "" && item.Kind == state.AcKindClear {
		insert = "/clear"
	} else if insert == "" && item.Kind == state.AcKindManage {
		insert = "/commands"
	}
	rep := completionInsertReplacement(plain, end, insert)
	cur := start + utf8.RuneCountInString(rep)
	pc.draft.ComposerField.ReplacePlainRange(start, end, rep, cur, &pc.draft.Input)
	a.syncDraftCrossWindow(pc)
	if nextTrig := ParseComposerTrigger(pc.draft.ComposerField.PlainText(), cur); nextTrig.Kind != state.TriggerNone {
		pc.ac.Dismissed = nextTrig
	}
	a.Signals.Notify(kit.DomainComposer, kit.DomainOverlays)
}
func (a *view) clearTriggerForPickFileFor(pc paneComposer, trig state.ComposerTrigger) {
	pc.draft.ComposerField.SyncExternal(&pc.draft.Input)
	n := utf8.RuneCountInString(pc.draft.ComposerField.PlainText())
	start := min(max(trig.StartRune, 0), n)
	pc.draft.ComposerField.ReplacePlainRange(start, min(max(trig.EndRune, start), n), "", start, &pc.draft.Input)
	a.syncDraftCrossWindow(pc)
	a.Signals.Notify(kit.DomainComposer, kit.DomainOverlays)
}
func (a *view) applyAutocompleteFromRichKeyFor(pc paneComposer, key ui.Key, item state.AcItem) {
	ac, trig := pc.ac, pc.ac.Trigger
	ac.Open, ac.Items, ac.SlashWasActive = false, nil, false
	a.ClearAnchorPane()
	a.Signals.Notify(kit.DomainOverlays)
	if item.Kind == state.AcKindPickFile {
		a.clearTriggerForPickFileFor(pc, trig)
		a.openAttachmentsDialogFor(pc)
		return
	}
	if key != ui.KeyTab && (item.Kind == state.AcKindClear || item.Kind == state.AcKindManage || item.Kind == state.AcKindCommand) {
		cmdName := item.CommandName
		if cmdName == "" && item.Kind == state.AcKindClear {
			cmdName = "clear"
		} else if cmdName == "" && item.Kind == state.AcKindManage {
			cmdName = "commands"
		}
		entries := a.slashCommandEntriesFor(pc.sid(), locales.In(i18n.Locale()), ac.Commands)
		if resolved, ok := commands.ResolveEntry(entries, trig.Query); ok && strings.EqualFold(resolved.Name, cmdName) {
			ac.Dismissed = trig
			pc.draft.ComposerField.SyncExternal(&pc.draft.Input)
			a.submitComposerForPane(pc, a.ViewForPane(pc.cp), false)
			return
		}
	}
	a.applyAutocompleteInsertRichFor(pc, trig, item)
}
func (a *view) applyAutocompleteFromClickFor(pc paneComposer, item state.AcItem) {
	ac, trig := pc.ac, pc.ac.Trigger
	ac.Open, ac.Items, ac.SlashWasActive = false, nil, false
	a.ClearAnchorPane()
	pc.draft.PendingFocus = true
	if item.Kind == state.AcKindPickFile {
		a.clearTriggerForPickFileFor(pc, trig)
		a.openAttachmentsDialogFor(pc)
	} else {
		a.applyAutocompleteInsertRichFor(pc, trig, item)
	}
	if pc.inputEl != nil && pc.inputEl.Valid() {
		pc.inputEl.Focus()
	}
	a.Signals.Notify(kit.DomainComposer, kit.DomainOverlays)
}
func (a *view) dismissAc(ac *state.ComposerAutocompleteState) {
	ac.Dismissed, ac.Open, ac.SlashWasActive = ac.Trigger, false, false
	a.ClearAnchorPane()
	a.Signals.Notify(kit.DomainOverlays)
}
func (a *view) resolveAcPopoverPane() paneComposer {
	if pc := a.composerBinding(state.AnchorPane(a.App)); pc.ac.Open || !a.Composer.Ac.Open {
		return pc
	}
	return a.composerBinding(a.ActivePane())
}
func (a *view) buildComposerAutocompletePopover() {
	kit.PopoverHostKeyed(func() string {
		a.watchDomains(kit.DomainOverlays, kit.DomainComposer)
		if ac := a.resolveAcPopoverPane().ac; ac.Open {
			return strconv.Itoa(int(ac.Trigger.Kind))
		}
		return ""
	}, kit.PopoverHostOptions{MotionPreset: kit.PopoverMotionCrisp}, func(kindKey string) {
		k, _ := strconv.Atoi(kindKey)
		a.buildComposerAutocompletePopoverOpen(state.ComposerTriggerKind(k))
	})
}

type acPopoverRow struct {
	idx                  int
	item                 state.AcItem
	groupLabel, groupKey string
	groupTopPad          float32
	groupDivider         bool
}
type acPopoverSnap struct {
	ids              []string
	byID             map[string]acPopoverRow
	emptyText, query string
	slashCmdColW     float32
}

func (a *view) buildComposerAutocompletePopoverOpen(kind state.ComposerTriggerKind) {
	c, pal, pc := ui.Current(), theme.Reader(), a.resolveAcPopoverPane()
	readMsgs, inkFaintCol, inkMutedCol := func() locales.Messages { return locales.In(c.Locale()) }, palFaint(pal), palMuted(pal)
	ac, anchorEl, pointerGate := pc.ac, a.Composer.ComposerHandle, kit.NewPointerHoverGate()
	if pc.compEl != nil && pc.compEl.Valid() {
		anchorEl = *pc.compEl
	}
	isSlash, trigInit, lastTrig := kind == state.TriggerSlash, false, state.ComposerTrigger{}
	activeMemo := ui.NewMemo(func() int { a.watchDomains(kit.DomainOverlays, kit.DomainComposer); return ac.Active })
	activeSel := ui.NewSelector(activeMemo)
	ui.Watch(activeMemo.Get, func(act, _ int) { pointerGate.SyncExternalActive(act) })
	initM := ui.Untrack(readMsgs)
	headerTitle, popWidth, maxH := initM.AcHeaderRefs(), float32(340), float32(280)
	if isSlash {
		headerTitle, popWidth, maxH = initM.AcGroupCommands(), kit.CommandMenuDefaultWidth, kit.CommandMenuMaxHeight
		if anchorEl.Valid() && anchorEl.Bounds().W > 0 {
			popWidth = min(anchorEl.Bounds().W, kit.CommandMenuMaxWidth)
		}
	} else if kind == state.TriggerDollar {
		headerTitle, maxH = initM.AcGroupSkills(), 340
		if anchorEl.Valid() && anchorEl.Bounds().W > 0 {
			popWidth = anchorEl.Bounds().W
		}
	}
	winSize := c.Size()
	widthMemo := ui.NewMemo(func() float32 { return min(popWidth, max(float32(160), winSize.Get().Width-kit.PopoverEdgeMargin*2)) })
	compactMemo := ui.NewMemo(func() bool { return isSlash && widthMemo.Get() < kit.CommandMenuCompactBreakpoint })
	var lastSnap acPopoverSnap
	itemsSnapMemo := ui.NewMemoFunc(func() acPopoverSnap {
		a.watchDomains(kit.DomainOverlays, kit.DomainComposer)
		if !ac.Open && len(lastSnap.ids) > 0 {
			return lastSnap
		}
		m, curW := readMsgs(), widthMemo.Get()
		if isSlash {
			ac.MenuWidth, ac.MenuViewH = curW, kit.CommandMenuMaxHeight-82
		}
		if !trigInit || lastTrig != ac.Trigger {
			trigInit, lastTrig = true, ac.Trigger
			pointerGate.LockKeyboard()
		}
		if len(ac.Items) == 0 {
			lastSnap = acPopoverSnap{emptyText: acEmptyText(m, kind, ac.FileCacheLoading), query: ac.Trigger.Query}
			return lastSnap
		}
		ids, byID, lastGrp, showGroups := make([]string, 0, len(ac.Items)), make(map[string]acPopoverRow, len(ac.Items)), "", !isSlash || ac.Trigger.Query == ""
		hdrCmd, widest := m.AcGroupCommands(), float32(0)
		cmdStyle, argStyle := s.Of(s.Font("monospace"), s.FontSize(theme.FontControl), s.FontWeight(theme.WeightMedium)), s.Of(s.Font("monospace"), s.FontSize(theme.FontLabel))
		for i, it := range ac.Items {
			row := acPopoverRow{idx: i, item: it}
			if showGroups && it.Group != "" {
				if gk := cmp.Or(it.GroupKey, it.Group); gk != lastGrp {
					lastGrp = gk
					if !(isSlash && i == 0 && it.Group == hdrCmd) {
						row.groupLabel, row.groupKey, row.groupTopPad, row.groupDivider = it.Group, gk, 4, isSlash && i > 0
						if !isSlash && i > 0 {
							row.groupTopPad = 8
						}
					}
				}
			}
			if isSlash {
				w := c.ShapeText("/"+strings.TrimPrefix(it.Title, "/"), cmdStyle, 0).Width
				if it.ArgHint != "" {
					w += c.ShapeText(" "+it.ArgHint, argStyle, 0).Width
				}
				widest = max(widest, w)
			}
			ids, byID[it.Id] = append(ids, it.Id), row
		}
		cmdColW := min(max(widest+8, float32(104)), max(float32(104), min(float32(280), curW*0.58)))
		lastSnap = acPopoverSnap{ids: ids, byID: byID, query: ac.Trigger.Query, slashCmdColW: cmdColW}
		return lastSnap
	}, func(x, y acPopoverSnap) bool {
		if x.emptyText != y.emptyText || x.query != y.query || x.slashCmdColW != y.slashCmdColW || !slices.Equal(x.ids, y.ids) {
			return false
		}
		for _, id := range x.ids {
			if x.byID[id] != y.byID[id] {
				return false
			}
		}
		return true
	})
	idsMemo := ui.NewMemoFunc(func() []string { return itemsSnapMemo.Get().ids }, slices.Equal)
	spec := kit.PopoverSpec{
		Key: pc.scoped("composer-autocomplete"), Anchor: anchorEl, Column: state.AnchorPaneHandle(a.App),
		Placement: kit.PopoverTop, Align: kit.PopoverAlignStart, Width: popWidth, MaxHeight: maxH,
		MotionPreset: kit.PopoverMotionCrisp, Role: ui.RoleMenu, Label: headerTitle, ScrollState: ac.EnsureScroll(), HandleEscape: true, OnClose: func() { a.dismissAc(ac) },
		OnCard: func(card ui.Element) {
			card.OnPointerMove(func(px, py float32) { pointerGate.ObserveMove(card, px, py) })
			ui.Show(func() bool { return !(pc.inputEl != nil && pc.inputEl.Valid() && pc.inputEl.Focused()) }, func() {
				card.OverlayShortcut(0, ui.KeyEscape, func() { a.dismissAc(ac) })
			})
		},
		Header: func() {
			if isSlash {
				ui.Row().Key(pc.scoped("ac-header")).Style(s.Width(s.Fill), s.Padding(7, 14), s.Align(s.Center), s.Gap(8)).Children(func() {
					ui.Text(func() string { return readMsgs().AcGroupCommands() }).Style(s.FontSize(theme.FontLabel), s.FontWeight(theme.WeightMedium), s.TextColor(inkMutedCol), s.SingleLine(true))
					ui.Show(func() bool { return itemsSnapMemo.Get().query != "" }, func() {
						ui.Box().Style(s.Padding(1, 6), s.NoShrink(true), theme.StyleOf(pal, func(cur theme.Palette) s.Attr { return s.Of(s.Radius(cur.RXS), s.Background(cur.AccentDim)) })).Children(func() {
							ui.Text(func() string { return "/" + itemsSnapMemo.Get().query }).Style(s.Font("monospace"), s.FontSize(theme.FontMicro), s.FontWeight(theme.WeightMedium), s.TextColor(palAccent(pal)), s.SingleLine(true))
						})
					})
					ui.Spacer()
					ui.Show(func() bool { return len(idsMemo.Get()) > 0 }, func() {
						ui.Text(func() string { return strconv.Itoa(len(idsMemo.Get())) }).Style(s.Font("monospace"), s.FontFeatures("tnum"), s.FontSize(theme.FontMicro), s.TextColor(inkFaintCol), s.SingleLine(true), s.NoShrink(true))
					})
				})
				return
			}
			ui.Row().Key(pc.scoped("ac-header")).Style(s.Width(s.Fill), s.Padding(8, 10, 6, 10), s.Align(s.Center), s.BorderWidth(0, 0, 1, 0), s.BorderColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.LineSoft }))).Children(func() {
				ui.Text(func() string {
					if kind == state.TriggerDollar {
						return readMsgs().AcGroupSkills()
					}
					return readMsgs().AcHeaderRefs()
				}).Style(s.FontSize(11.5), s.FontWeight(500), s.TextColor(inkFaintCol), s.SingleLine(true))
				ui.Spacer()
				ui.Text(func() string { return readMsgs().AcFooterHints() }).Style(s.FontSize(11), s.TextColor(inkFaintCol), s.SingleLine(true))
			})
		},
		Body: func(ui.Element) {
			ui.Show(func() bool { return len(idsMemo.Get()) == 0 }, func() {
				ui.Box().Style(s.Width(s.Fill), s.Padding(12, 10), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
					ui.Text(func() string { return itemsSnapMemo.Get().emptyText }).Style(s.FontSize(theme.FontSmall), s.TextColor(inkFaintCol), s.TextAlign(s.Center))
				})
			}, func() {
				ui.For(idsMemo, func(id string) string { return id }, func(itemID string) {
					a.buildAcPopoverItemRow(pc, ac, itemID, isSlash, compactMemo, itemsSnapMemo, activeSel, pointerGate, pal)
				})
			})
		},
	}
	if isSlash {
		spec.Surface, spec.ScrollEdgeFade = kit.PopoverSurfaceMenu, true
		spec.Footer = func() {
			ui.Row().Key(pc.scoped("ac-footer")).Style(s.Width(s.Fill), s.Height(28), s.Padding(0, 14), s.Align(s.Center), s.Gap(12), s.Background(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.Ink.Alpha(theme.Lerp(0.02, 0.03, cur.DarkMix)) }))).Children(func() {
				ui.Text(func() string { return readMsgs().AcFooterHints() }).Style(s.FontSize(theme.FontMicro), s.TextColor(inkFaintCol), s.SingleLine(true))
			})
		}
	}
	kit.Popover(spec)
}
func (a *view) buildAcPopoverItemRow(pc paneComposer, ac *state.ComposerAutocompleteState, itemID string, isSlash bool, compactMemo *ui.Memo[bool], snapMemo *ui.Memo[acPopoverSnap], activeSel *ui.Selector[int], pointerGate *kit.PointerHoverGate, pal ui.Reader[theme.Palette]) {
	rowMemo := ui.NewMemo(func() acPopoverRow { return snapMemo.Get().byID[itemID] })
	initRow, isActive := ui.Untrack(rowMemo.Get), func() bool { return activeSel.Is(rowMemo.Get().idx) }
	inkCol, inkMutedCol, inkFaintCol := palInk(pal), palMuted(pal), palFaint(pal)
	selectThis := func() {
		if idx := rowMemo.Peek().idx; ac.Active != idx {
			pointerGate.MarkPointerSelect(idx)
			ac.Active = idx
			a.Signals.Notify(kit.DomainOverlays)
		}
	}
	ui.Show(func() bool { return rowMemo.Get().groupDivider }, func() {
		ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Margin(5, 8, 3, 8), s.Background(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.LineSoft })))
	})
	ui.Show(func() bool { return rowMemo.Get().groupLabel != "" }, func() {
		ui.Box().Key(pc.scoped("ac-grp-"+initRow.groupKey)).Style(s.Width(s.Fill), s.Dynamic(func() s.Attr { return s.Padding(rowMemo.Get().groupTopPad, 8, 2, 8) })).Children(func() {
			ui.Text(func() string { return rowMemo.Get().groupLabel }).Style(s.FontSize(11), s.FontWeight(500), s.TextColor(inkFaintCol), s.SingleLine(true))
		})
	})
	rowBg := func() s.Color {
		if isActive() {
			return pal.Get().CardHover
		}
		return s.Transparent
	}
	rowAttrs := []s.Attr{s.Width(s.Fill), s.Align(s.Center), s.Cursor(s.CursorPointer), s.Radius(kit.PopoverRowRadius()), s.Background(rowBg), theme.StyleOf(pal, func(cur theme.Palette) s.Attr { return s.Pressed(s.Background(cur.Elevated)) })}
	if isSlash {
		rowAttrs = append(rowAttrs, s.Padding(0, 10), s.Gap(10), s.Height(func() s.Length {
			if compactMemo.Get() {
				return s.Px(48)
			}
			return s.Px(34)
		}))
	} else {
		rowAttrs = append(rowAttrs, s.Padding(5, 8), s.Gap(8))
	}
	btn := ui.ButtonBase().Key(pc.scoped("ac-item-" + itemID)).Role(ui.RoleMenuItem).Style(rowAttrs...).Label(func() string { return rowMemo.Get().item.Title })
	btn.OnHover(func(in bool) {
		if in && pointerGate.CanHoverSelect() {
			selectThis()
		}
	}).OnPointerMove(func(lx, ly float32) {
		if pointerGate.OnPointerMove(btn, lx, ly) {
			selectThis()
		}
	}).OnClick(func() { a.applyAutocompleteFromClickFor(pc, rowMemo.Peek().item) }).Children(func() {
		ic := initRow.item.Icon
		if isSlash && ic == nil {
			ic = icons.Terminal
		}
		if ic != nil {
			ui.Icon(ic).Style(s.Width(14), s.Height(14), s.NoShrink(true), s.TextColor(func() s.Color {
				if isActive() {
					return pal.Get().Accent
				}
				return pal.Get().IconMuted
			}))
		}
		subText := func() string { return rowMemo.Get().item.Subtitle }
		if isSlash {
			cmdText := func() string {
				it := rowMemo.Get().item
				if it.ArgHint != "" {
					return "/" + strings.TrimPrefix(it.Title, "/") + " " + it.ArgHint
				}
				return "/" + strings.TrimPrefix(it.Title, "/")
			}
			descCol := func() s.Color {
				if isActive() {
					return inkMutedCol()
				}
				return inkFaintCol()
			}
			ui.Show(compactMemo, func() {
				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(1)).Children(func() {
					ui.Text(cmdText).Style(s.Font("monospace"), s.FontSize(theme.FontControl), s.FontWeight(theme.WeightMedium), s.TextColor(inkCol), s.SingleLine(true))
					ui.Show(func() bool { return subText() != "" }, func() { ui.Text(subText).Style(s.FontSize(theme.FontLabel), s.TextColor(descCol), s.SingleLine(true)) })
				})
			}, func() {
				ui.Box().Style(s.Width(func() s.Length { return s.Px(snapMemo.Get().slashCmdColW) }), s.NoShrink(true), s.Overflow(s.Clip)).Children(func() {
					ui.Text(cmdText).Style(s.Font("monospace"), s.FontSize(theme.FontControl), s.FontWeight(theme.WeightMedium), s.TextColor(inkCol), s.SingleLine(true))
				})
				ui.Text(subText).Style(s.Grow(1), s.MinWidth(0), s.FontSize(theme.FontLabel), s.TextColor(descCol), s.SingleLine(true))
			})
		} else {
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(1)).Children(func() {
				ui.Text(func() string { return rowMemo.Get().item.Title }).Style(s.FontSize(13), s.FontWeight(500), s.TextColor(inkCol), s.SingleLine(true))
				ui.Show(func() bool { return subText() != "" }, func() { ui.Text(subText).Style(s.FontSize(11.5), s.TextColor(inkFaintCol), s.SingleLine(true)) })
			})
		}
		ui.Show(func() bool { return rowMemo.Get().item.Badge != "" }, func() {
			ui.Box().Style(s.NoShrink(true), s.Padding(1, 5), theme.StyleOf(pal, func(cur theme.Palette) s.Attr { return s.Of(s.Radius(cur.RXS), s.Background(cur.CardHover)) })).Children(func() {
				ui.Text(func() string { return rowMemo.Get().item.Badge }).Style(s.FontSize(10.5), s.TextColor(inkFaintCol), s.SingleLine(true))
			})
		})
	})
}
