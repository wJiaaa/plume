// composer_autocomplete_ui.go 处理补全键盘/鼠标确认应用并渲染补全候选浮层。
package composer

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/egoist/mygo/i18n"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/enginecaps"
	"plume/internal/core/commands"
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
	// Tab 始终仅补全填词（除本机文件选择动作外），不直接触发发送或内置命令动作。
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

// slashCommandEntriesFor 汇总内置、磁盘、内置插件与当前活动外部引擎暴露的斜杠命令（按能力矩阵过滤并按小写名称去重）。
func (a *view) slashCommandEntriesFor(sessionID string, m locales.Messages, disk []commands.DiskCommand) []commands.Entry {
	targetSID := cmp.Or(sessionID, a.CurrentID)
	model, hasModel := a.contextTargetModel(targetSID)
	all := kit.SlashCommandEntries(m, disk)
	if hasModel && !enginecaps.SupportsCompact(model) {
		all = slices.DeleteFunc(all, func(e commands.Entry) bool {
			return e.Action == commands.ActionCompact || strings.EqualFold(strings.TrimSpace(e.Name), "compact")
		})
	}
	if a.RT != nil && a.RT.Plugins != nil {
		if extra := a.RT.Plugins.SlashCommands(m); len(extra) > 0 {
			seen := make(map[string]struct{}, len(all))
			for _, e := range all {
				seen[strings.ToLower(strings.TrimSpace(e.Name))] = struct{}{}
			}
			for _, e := range extra {
				if key := strings.ToLower(strings.TrimSpace(e.Name)); key != "" {
					if _, dup := seen[key]; !dup {
						seen[key], all = struct{}{}, append(all, e)
					}
				}
			}
		}
	}
	if a.host.EngineSlashCommands != nil && hasModel && enginecaps.IsExternalEngine(model) {
		cwd := ""
		if enginecaps.SupportsCWDCommands(model) {
			cwd = a.SessionCWD(targetSID)
		}
		raw := a.host.EngineSlashCommands(cmp.Or(strings.TrimSpace(model.AgentID), strings.TrimSpace(model.ProviderID)), cwd)
		specs := make([]kit.EngineSlashCommandSpec, len(raw))
		for i, e := range raw {
			specs[i] = kit.EngineSlashCommandSpec{Name: e.Name, Description: e.Description, ArgumentHint: e.ArgumentHint}
		}
		all = kit.MergeEngineSlashCommands(all, model.Provider, specs)
	}
	return all
}

// guardUnsupportedCompactFor 在当前目标模型不支持 Compact 能力时拦截手敲 /compact 或 @compact 并弹出明确提示。
func (a *view) guardUnsupportedCompactFor(sessionID, raw string) bool {
	trimmed := strings.TrimSpace(raw)
	inv, isSlash := commands.ParseInvocation(trimmed)
	_, isAt := commands.ParseAtCompactCommand(trimmed)
	if !(isSlash && inv.Trigger == '/' && inv.Name == "compact") && !isAt {
		return false
	}
	model, ok := a.contextTargetModel(cmp.Or(sessionID, a.CurrentID))
	if !ok || enginecaps.SupportsCompact(model) {
		return false
	}
	name := cmp.Or(strings.TrimSpace(model.Provider), strings.TrimSpace(model.Name), model.Id)
	msg := fmt.Sprintf("当前引擎 %s 不支持 /compact 上下文压缩", name)
	if loc := strings.ToLower(strings.TrimSpace(i18n.Locale())); loc != "" && !strings.HasPrefix(loc, "zh") {
		msg = fmt.Sprintf("Current engine %s does not support /compact", name)
	}
	a.PushToast(ui.Toast{Title: msg, Type: "warning"})
	return true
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
func (a *view) resolveAcAnchorEl(pc paneComposer) ui.Element {
	if pc.compEl != nil && pc.compEl.Valid() {
		return *pc.compEl
	}
	return a.Composer.ComposerHandle
}
func (a *view) bindAcCardEscape(pc paneComposer, ac *state.ComposerAutocompleteState) func(ui.Element) {
	return func(card ui.Element) {
		ui.Show(func() bool { return !(pc.inputEl != nil && pc.inputEl.Valid() && pc.inputEl.Focused()) }, func() {
			card.OverlayShortcut(0, ui.KeyEscape, func() { a.dismissAc(ac) })
		})
	}
}
func (a *view) buildComposerAutocompletePopover(p theme.Palette) {
	kit.PopoverHostKeyed(p, func() string {
		a.watchDomains(kit.DomainOverlays, kit.DomainComposer)
		if ac := a.resolveAcPopoverPane().ac; !ac.Open {
			return ""
		} else if ac.Trigger.Kind == state.TriggerSlash {
			return "slash"
		}
		return "ref"
	}, kit.PopoverHostOptions{MotionPreset: kit.PopoverMotionCrisp}, func(kindKey string) {
		if kindKey == "slash" {
			a.buildSlashCommandMenuPopover(p)
		} else {
			a.buildComposerAutocompletePopoverOpen(p)
		}
	})
}

func syncAcPointerGate(gate *kit.PointerHoverGate, ac *state.ComposerAutocompleteState, lastTrig *state.ComposerTrigger, trigInit *bool) {
	if !*trigInit || *lastTrig != ac.Trigger {
		*trigInit, *lastTrig = true, ac.Trigger
		gate.LockKeyboard()
	}
	gate.SyncExternalActive(ac.Active)
}

func (a *view) buildSlashCommandMenuPopover(p theme.Palette) {
	c, winSize, pointerGate, trigInit := ui.Current(), ui.Current().Size(), kit.NewPointerHoverGate(), false
	var lastTrig state.ComposerTrigger
	var lastOpenTick uint64
	ui.DynamicOn(func() uint64 {
		oRev, cRev, winW := a.Signals.Watch(kit.DomainOverlays), a.Signals.Watch(kit.DomainComposer), uint64(winSize.Get().Width)
		if ac := a.resolveAcPopoverPane().ac; ac.Open && ac.Trigger.Kind == state.TriggerSlash {
			lastOpenTick = oRev ^ (cRev << 1) ^ (winW << 16) ^ 1
		}
		return lastOpenTick
	}, func(uint64) {
		pc := a.resolveAcPopoverPane()
		ac := pc.ac
		if !ac.Open || ac.Trigger.Kind != state.TriggerSlash {
			return
		}
		syncAcPointerGate(pointerGate, ac, &lastTrig, &trigInit)
		m, anchorEl, popWidth := locales.In(c.Locale()), a.resolveAcAnchorEl(pc), kit.CommandMenuDefaultWidth
		if anchorEl.Valid() && anchorEl.Bounds().W > 0 {
			popWidth = min(anchorEl.Bounds().W, kit.CommandMenuMaxWidth)
		}
		ac.MenuWidth, ac.MenuViewH = min(popWidth, max(float32(160), winSize.Peek().Width-kit.PopoverEdgeMargin*2)), kit.CommandMenuMaxHeight-82
		kit.CommandMenu(p, kit.CommandMenuSpec{
			Key: pc.scoped("composer-autocomplete"), Anchor: anchorEl, Column: state.AnchorPaneHandle(a.App),
			Width: popWidth, MaxHeight: kit.CommandMenuMaxHeight, Label: m.AcGroupCommands(), HeaderTitle: m.AcGroupCommands(),
			Query: ac.Trigger.Query, EmptyText: m.AcEmptyCommands(), FooterHints: m.AcFooterHints(),
			ShowGroups: ac.Trigger.Query == "", Active: ac.Active, ScrollState: ac.EnsureScroll(), PointerGate: pointerGate, HandleEscape: true,
			Items:   ac.SlashCommandMenuItems(func(id string) string { return pc.scoped("ac-item-" + id) }),
			OnClose: func() { a.dismissAc(ac) }, OnCard: a.bindAcCardEscape(pc, ac),
			OnHover: func(idx int) {
				if idx >= 0 && idx < len(ac.Items) && ac.Active != idx {
					pointerGate.MarkPointerSelect(idx)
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
	ac, m, anchorEl, pointerGate, trigInit := pc.ac, locales.In(ui.Current().Locale()), a.resolveAcAnchorEl(pc), kit.NewPointerHoverGate(), false
	var lastTrig state.ComposerTrigger
	headerTitle, popWidth, maxH := m.AcHeaderRefs(), float32(340), float32(280)
	if ac.Trigger.Kind == state.TriggerDollar {
		headerTitle, maxH = m.AcGroupSkills(), 340
		if anchorEl.Valid() && anchorEl.Bounds().W > 0 {
			popWidth = anchorEl.Bounds().W
		}
	}
	kit.Popover(p, kit.PopoverSpec{
		Key: pc.scoped("composer-autocomplete"), Anchor: anchorEl, Column: state.AnchorPaneHandle(a.App),
		Placement: kit.PopoverTop, Align: kit.PopoverAlignStart, Width: popWidth, MaxHeight: maxH,
		MotionPreset: kit.PopoverMotionCrisp, Role: ui.RoleMenu, Label: headerTitle, ScrollState: ac.EnsureScroll(), HandleEscape: true,
		OnClose: func() { a.dismissAc(ac) },
		OnCard: func(card ui.Element) {
			card.OnPointerMove(func(px, py float32) { pointerGate.ObserveMove(card, px, py) })
			a.bindAcCardEscape(pc, ac)(card)
		},
		Header: func() {
			ui.Row().Key(pc.scoped("ac-header")).Style(s.Width(s.Fill), s.Padding(8, 10, 6, 10), s.Align(s.Center), s.BorderWidth(0, 0, 1, 0), s.BorderColor(p.LineSoft)).Children(func() {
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
		Body: func(ui.Element) {
			var lastTick uint64
			ui.DynamicOn(func() uint64 {
				oRev, cRev := a.Signals.Watch(kit.DomainOverlays), a.Signals.Watch(kit.DomainComposer)
				if ac.Open {
					lastTick = oRev ^ (cRev << 1) ^ 1
				}
				return lastTick
			}, func(uint64) {
				syncAcPointerGate(pointerGate, ac, &lastTrig, &trigInit)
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
						Active: idx == ac.Active, DisableHoverHighlight: true, AccentIconActive: true, PointerGate: pointerGate,
						OnHover: func() {
							if ac.Active != idx {
								pointerGate.MarkPointerSelect(idx)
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
	if y, top := scroll.Y(), float32(ac.Active)*estRowH; top < y {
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
