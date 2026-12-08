// composer_autocomplete_ui.go 处理补全键盘/鼠标确认应用并渲染补全候选浮层。
package composer

import (
	"cmp"
	"strings"
	"unicode/utf8"

	"github.com/egoist/mygo/i18n"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/core/commands"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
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

func completionInsertText(item state.AcItem) string {
	if item.Insert != "" {
		return item.Insert
	}
	switch item.Kind {
	case state.AcKindClear:
		return "/clear"
	case state.AcKindManage:
		return "/commands"
	}
	return ""
}

func itemCommandName(item state.AcItem) string {
	if item.CommandName != "" {
		return item.CommandName
	}
	switch item.Kind {
	case state.AcKindClear:
		return "clear"
	case state.AcKindManage:
		return "commands"
	}
	return ""
}

func (a *view) applyAutocompleteInsertRichFor(pc paneComposer, trig state.ComposerTrigger, item state.AcItem) {
	pc.draft.ComposerField.SyncExternal(&pc.draft.Input)
	plain := pc.draft.ComposerField.PlainText()
	n := utf8.RuneCountInString(plain)
	start := min(max(trig.StartRune, 0), n)
	end := min(max(trig.EndRune, start), n)
	rep := completionInsertReplacement(plain, end, completionInsertText(item))
	cur := start + utf8.RuneCountInString(rep)
	pc.draft.ComposerField.ReplacePlainRange(start, end, rep, cur, &pc.draft.Input)
	a.syncDraftCrossWindow(pc)
	nextPlain := pc.draft.ComposerField.PlainText()
	if nextTrig := ParseComposerTrigger(nextPlain, cur); nextTrig.Kind != state.TriggerNone {
		pc.ac.Dismissed = nextTrig
	}
	a.Signals.Notify(kit.DomainComposer, kit.DomainOverlays)
}

func (a *view) clearTriggerForPickFileFor(pc paneComposer, trig state.ComposerTrigger) {
	pc.draft.ComposerField.SyncExternal(&pc.draft.Input)
	n := utf8.RuneCountInString(pc.draft.ComposerField.PlainText())
	start := min(max(trig.StartRune, 0), n)
	end := min(max(trig.EndRune, start), n)
	pc.draft.ComposerField.ReplacePlainRange(start, end, "", start, &pc.draft.Input)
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
	// Tab 始终仅补全填词（除本机文件选择动作外），不直接触发发送或内置命令动作。
	if key != ui.KeyTab && (item.Kind == state.AcKindClear || item.Kind == state.AcKindManage || item.Kind == state.AcKindCommand) {
		entries := a.slashCommandEntriesFor(pc.sid(), locales.In(i18n.Locale()), ac.Commands)
		if resolved, ok := commands.ResolveEntry(entries, trig.Query); ok && strings.EqualFold(resolved.Name, itemCommandName(item)) {
			ac.Dismissed = trig
			pc.draft.ComposerField.SyncExternal(&pc.draft.Input)
			a.submitComposerForPane(pc, a.ViewForPane(pc.cp), false)
			return
		}
	}
	a.applyAutocompleteInsertRichFor(pc, trig, item)
}

// slashCommandEntriesFor 汇总内置、磁盘、内置插件与当前活动外部引擎暴露的斜杠命令（按小写名称去重）。
func (a *view) slashCommandEntriesFor(sessionID string, m locales.Messages, disk []commands.DiskCommand) []commands.Entry {
	all := kit.SlashCommandEntries(m, disk)
	if a.RT != nil && a.RT.Plugins != nil {
		if extra := a.RT.Plugins.SlashCommands(m); len(extra) > 0 {
			seen := make(map[string]struct{}, len(all))
			for _, e := range all {
				seen[strings.ToLower(strings.TrimSpace(e.Name))] = struct{}{}
			}
			for _, e := range extra {
				key := strings.ToLower(strings.TrimSpace(e.Name))
				if _, dup := seen[key]; key != "" && !dup {
					seen[key], all = struct{}{}, append(all, e)
				}
			}
		}
	}
	if a.host.EngineSlashCommands != nil {
		targetSID := cmp.Or(sessionID, a.CurrentID)
		if model, ok := a.contextTargetModel(targetSID); ok && model.Route == llm.ProviderRoutePluginEngine {
			raw := a.host.EngineSlashCommands(targetSID, model.ProviderID, model.ManagedBy)
			specs := make([]kit.EngineSlashCommandSpec, len(raw))
			for i, e := range raw {
				specs[i] = kit.EngineSlashCommandSpec{Name: e.Name, Description: e.Description, ArgumentHint: e.ArgumentHint}
			}
			all = kit.MergeEngineSlashCommands(all, model.Provider, specs)
		}
	}
	return all
}

func (a *view) applyAutocompleteFromClick(item state.AcItem) {
	a.applyAutocompleteFromClickFor(a.composerBinding(state.AnchorPane(a.App)), item)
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
	pc := a.composerBinding(state.AnchorPane(a.App))
	if !pc.ac.Open && a.Composer.Ac.Open {
		pc = a.composerBinding(a.ActivePane())
	}
	return pc
}

func (a *view) resolveAcAnchorEl(pc paneComposer) ui.Element {
	if pc.compEl != nil && pc.compEl.Valid() {
		return *pc.compEl
	}
	if a.Composer.ComposerHandle.Valid() {
		return a.Composer.ComposerHandle
	}
	return ui.Element{}
}

func (a *view) buildComposerAutocompletePopover(p theme.Palette) {
	openMemo := ui.NewMemo(func() bool {
		a.watchDomains(kit.DomainOverlays, kit.DomainComposer)
		return a.resolveAcPopoverPane().ac.Open
	})
	ui.Show(openMemo, func() {
		kindMemo := ui.NewMemo(func() state.ComposerTriggerKind {
			a.watchDomains(kit.DomainOverlays, kit.DomainComposer)
			return a.resolveAcPopoverPane().ac.Trigger.Kind
		})
		ui.DynamicOn(kindMemo.Get, func(kind state.ComposerTriggerKind) {
			if kind == state.TriggerSlash {
				a.buildSlashCommandMenuPopover(p)
				return
			}
			a.buildComposerAutocompletePopoverOpen(p)
		})
	})
}

func (a *view) buildSlashCommandMenuPopover(p theme.Palette) {
	c := ui.Current()
	winSize := c.Size()
	ui.Dynamic(func() {
		a.watchDomains(kit.DomainOverlays, kit.DomainComposer)
		pc := a.resolveAcPopoverPane()
		ac := pc.ac
		if !ac.Open || ac.Trigger.Kind != state.TriggerSlash {
			return
		}
		m, anchorEl, popWidth := locales.In(c.Locale()), a.resolveAcAnchorEl(pc), kit.CommandMenuDefaultWidth
		if anchorEl.Valid() {
			if bw := anchorEl.Bounds().W; bw > 0 {
				popWidth = min(bw, kit.CommandMenuMaxWidth)
			}
		}
		ac.MenuWidth = min(popWidth, max(float32(160), winSize.Get().Width-kit.PopoverEdgeMargin*2))
		ac.MenuViewH = kit.CommandMenuMaxHeight - 82
		kit.CommandMenu(p, kit.CommandMenuSpec{
			Key: pc.scoped("composer-autocomplete"), Anchor: anchorEl, Column: state.AnchorPaneHandle(a.App),
			Width: popWidth, MaxHeight: kit.CommandMenuMaxHeight,
			Label: m.AcGroupCommands(), HeaderTitle: m.AcGroupCommands(),
			Query: ac.Trigger.Query, EmptyText: m.AcEmptyCommands(), FooterHints: m.AcFooterHints(),
			ShowGroups: ac.Trigger.Query == "", Active: ac.Active, ScrollState: ac.EnsureScroll(), HandleEscape: true,
			Items:   ac.SlashCommandMenuItems(func(id string) string { return pc.scoped("ac-item-" + id) }),
			OnClose: func() { a.dismissAc(ac) },
			OnCard: func(card ui.Element) {
				ui.Show(func() bool { return !(pc.inputEl != nil && pc.inputEl.Valid() && pc.inputEl.Focused()) }, func() {
					card.OverlayShortcut(0, ui.KeyEscape, func() { a.dismissAc(ac) })
				})
			},
			OnHover: func(idx int) {
				if idx >= 0 && idx < len(ac.Items) && ac.Active != idx {
					ac.Active = idx
					a.Signals.Notify(kit.DomainOverlays)
				}
			},
			OnSelect: func(idx int) {
				if idx >= 0 && idx < len(ac.Items) {
					a.applyAutocompleteFromClickFor(pc, ac.Items[idx])
				}
			},
		})
	})
}

func (a *view) buildComposerAutocompletePopoverOpen(p theme.Palette) {
	pc := a.resolveAcPopoverPane()
	ac, m, anchorEl := pc.ac, locales.In(ui.Current().Locale()), a.resolveAcAnchorEl(pc)
	headerTitle, popWidth, maxH := m.AcHeaderRefs(), float32(340), float32(280)
	if ac.Trigger.Kind == state.TriggerDollar {
		headerTitle, maxH = m.AcGroupSkills(), 340
		if anchorEl.Valid() {
			if bw := anchorEl.Bounds().W; bw > 0 {
				popWidth = bw
			}
		}
	}
	kit.Popover(p, kit.PopoverSpec{
		Key: pc.scoped("composer-autocomplete"), Anchor: anchorEl, Column: state.AnchorPaneHandle(a.App),
		Placement: kit.PopoverTop, Align: kit.PopoverAlignStart, Width: popWidth, MaxHeight: maxH,
		Role: ui.RoleMenu, Label: headerTitle, ScrollState: ac.EnsureScroll(), HandleEscape: true,
		OnClose: func() { a.dismissAc(ac) },
		OnCard: func(card ui.Element) {
			ui.Show(func() bool { return !(pc.inputEl != nil && pc.inputEl.Valid() && pc.inputEl.Focused()) }, func() {
				card.OverlayShortcut(0, ui.KeyEscape, func() { a.dismissAc(ac) })
			})
		},
		Header: func() {
			ui.Row().Key(pc.scoped("ac-header")).Style(
				s.Width(s.Fill), s.Padding(8, 10, 6, 10), s.Align(s.Center), s.BorderWidth(0, 0, 1, 0), s.BorderColor(p.LineSoft),
			).Children(func() {
				ui.Text(func() string {
					a.watchDomains(kit.DomainOverlays, kit.DomainComposer)
					if ac.Trigger.Kind == state.TriggerDollar {
						return m.AcGroupSkills()
					}
					return m.AcHeaderRefs()
				}).Style(s.FontSize(11.5), s.FontWeight(500), s.TextColor(p.InkFaint), s.SingleLine(true))
				ui.Spacer()
				ui.Text(m.AcFooterHints()).Style(s.FontSize(11), s.TextColor(p.InkFaint), s.SingleLine(true))
			})
		},
		Body: func(card ui.Element) {
			var ptrInit, pointerMoved bool
			var lastTrig state.ComposerTrigger
			var lastPt ui.Point
			card.OnPointerMove(func(px, py float32) {
				if lastTrig != ac.Trigger {
					ptrInit, lastTrig = false, ac.Trigger
				}
				if !ptrInit {
					lastPt, ptrInit = ui.Point{X: px, Y: py}, true
					return
				}
				if dx, dy := px-lastPt.X, py-lastPt.Y; dx > 0.5 || dx < -0.5 || dy > 0.5 || dy < -0.5 {
					lastPt, pointerMoved = ui.Point{X: px, Y: py}, true
				}
			})
			ui.Dynamic(func() {
				a.watchDomains(kit.DomainOverlays, kit.DomainComposer)
				if lastTrig != ac.Trigger {
					ptrInit, pointerMoved, lastTrig = false, false, ac.Trigger
				}
				if len(ac.Items) == 0 {
					emptyText := m.AcEmptyRefs()
					if ac.Trigger.Kind == state.TriggerDollar {
						emptyText = m.AcEmptySkills()
					} else if ac.Trigger.Kind == state.TriggerAt && ac.FileCacheLoading {
						emptyText = m.AcScanningWorkspace()
					}
					kit.PopoverMenuEmpty(emptyText, p)
					return
				}
				lastGroupKey := ""
				for i, item := range ac.Items {
					idx, it := i, item
					if it.Group != "" && it.GroupKey != lastGroupKey {
						lastGroupKey = it.GroupKey
						topPad := float32(4)
						if i > 0 {
							topPad = 8
						}
						kit.PopoverMenuSectionLabel(pc.scoped("ac-grp-"+it.GroupKey), it.Group, topPad, p)
					}
					kit.PopoverMenuItem(p, kit.PopoverMenuItemSpec{
						Key: pc.scoped("ac-item-" + it.Id), Icon: it.Icon, IconSize: 14, IconSlotWidth: -1,
						Title: it.Title, Subtitle: it.Subtitle, TitleSize: 13, TitleWeight: 500, Badge: it.Badge,
						Active: idx == ac.Active, DisableHoverHighlight: true, AccentIconActive: true,
						OnHover: func() {
							if pointerMoved && ac.Active != idx {
								ac.Active = idx
								a.Signals.Notify(kit.DomainOverlays)
							}
						},
						OnClick: func() { a.applyAutocompleteFromClickFor(pc, it) },
					})
				}
			})
		},
	})
}

func scrollAutocompleteActiveIntoViewFor(ac *state.ComposerAutocompleteState) {
	scroll := ac.EnsureScroll()
	if ac.Trigger.Kind == state.TriggerSlash {
		viewH := cmp.Or(ac.MenuViewH, float32(290))
		compact := ac.MenuWidth > 0 && ac.MenuWidth < kit.CommandMenuCompactBreakpoint
		scroll.ScrollTo(0, kit.CommandMenuActiveScrollY(ac.SlashCommandMenuItems(nil), ac.Active, ac.Trigger.Query == "", compact, locales.In(i18n.Locale()).AcGroupCommands(), viewH, scroll.Y()))
		return
	}
	const estRowH float32 = 34
	viewH := float32(224)
	if ac.Trigger.Kind == state.TriggerDollar {
		viewH = 270
	}
	y, top := scroll.Y(), float32(ac.Active)*estRowH
	if top < y {
		scroll.ScrollTo(0, top)
	} else if bot := top + estRowH; bot > y+viewH {
		scroll.ScrollTo(0, max(float32(0), bot-viewH))
	}
}

// composerSessionRole 判断当前输入框归属是否为子会话以及是否为侧边聊天，供补全触发器与候选项按角色过滤。
func (a *view) composerSessionRole(pc paneComposer) (isSubsession, isSidechat bool) {
	if sid := pc.sid(); sid != "" {
		if sum, ok := a.FindSession(sid); ok {
			return sum.SessionKind() != session.SessionKindTop || (pc.cp != nil && pc.cp.IsChild()), strings.TrimSpace(sum.Owner) == "plume.side-chat"
		}
	}
	if pc.cp != nil && pc.cp.IsChild() {
		return true, strings.HasPrefix(strings.ToLower(pc.cp.ID), "sidechat")
	}
	return false, false
}
