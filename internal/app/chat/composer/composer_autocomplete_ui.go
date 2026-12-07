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
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (a *view) handleAutocompleteKeyFor(pc paneComposer, key ui.Key, mods ui.Modifiers) bool {
	ac := pc.ac
	if !ac.Open {
		return false
	}
	switch key {
	case ui.KeyEscape:
		if mods == 0 {
			ac.Dismissed = ac.Trigger
			ac.Open = false
			ac.SlashWasActive = false
			a.ClearAnchorPane()
			a.Signals.Notify(kit.DomainOverlays)
			return true
		}
	case ui.KeyUp:
		if mods == 0 && len(ac.Items) > 0 {
			ac.Active--
			if ac.Active < 0 {
				ac.Active = len(ac.Items) - 1
			}
			scrollAutocompleteActiveIntoViewFor(ac)
			a.Signals.Notify(kit.DomainOverlays)
			return true
		}
	case ui.KeyDown:
		if mods == 0 && len(ac.Items) > 0 {
			ac.Active = (ac.Active + 1) % len(ac.Items)
			scrollAutocompleteActiveIntoViewFor(ac)
			a.Signals.Notify(kit.DomainOverlays)
			return true
		}
	case ui.KeyTab, ui.KeyEnter:
		if mods == 0 && len(ac.Items) > 0 && ac.Active >= 0 && ac.Active < len(ac.Items) {
			item := ac.Items[ac.Active]
			a.applyAutocompleteFromRichKeyFor(pc, key, item)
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
	ac := pc.ac
	trig := ac.Trigger
	ac.Open = false
	ac.Items = nil
	ac.SlashWasActive = false
	a.ClearAnchorPane()
	a.Signals.Notify(kit.DomainOverlays)

	// Tab 始终仅补全填词（除本机文件选择动作外），不直接触发发送或内置命令动作。
	if key == ui.KeyTab {
		if item.Kind == state.AcKindPickFile {
			a.clearTriggerForPickFileFor(pc, trig)
			a.openAttachmentsDialogFor(pc)
			return
		}
		a.applyAutocompleteInsertRichFor(pc, trig, item)
		return
	}

	switch item.Kind {
	case state.AcKindClear, state.AcKindManage, state.AcKindCommand:
		entries := a.slashCommandEntriesFor(pc.sid, locales.In(i18n.Locale()), ac.Commands)
		if resolved, ok := commands.ResolveEntry(entries, trig.Query); ok && strings.EqualFold(resolved.Name, itemCommandName(item)) {
			ac.Dismissed = trig
			pc.draft.ComposerField.SyncExternal(&pc.draft.Input)
			a.submitComposerForPane(pc, a.ViewForPane(pc.cp), false)
			return
		}
		a.applyAutocompleteInsertRichFor(pc, trig, item)
	case state.AcKindPickFile:
		a.clearTriggerForPickFileFor(pc, trig)
		a.openAttachmentsDialogFor(pc)
	default:
		a.applyAutocompleteInsertRichFor(pc, trig, item)
	}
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
		if model, ok := a.contextTargetModel(cmp.Or(sessionID, a.CurrentID)); ok && model.Route == llm.ProviderRoutePluginEngine {
			raw := a.host.EngineSlashCommands(model.ProviderID, model.ManagedBy)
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
	if item.Kind == state.AcKindPickFile {
		a.clearTriggerForPickFileFor(pc, trig)
		pc.draft.PendingFocus = true
		a.openAttachmentsDialogFor(pc)
	} else {
		a.applyAutocompleteInsertRichFor(pc, trig, item)
		pc.draft.PendingFocus = true
	}
	if pc.inputEl != nil && pc.inputEl.Valid() {
		pc.inputEl.Focus()
	}
	a.Signals.Notify(kit.DomainComposer, kit.DomainOverlays)
}

func (a *view) resolveAcPopoverPane() paneComposer {
	pc := a.composerBinding(state.AnchorPane(a.App))
	if !pc.ac.Open && a.Composer.Ac.Open {
		pc = a.composerBinding(a.ActivePane())
	}
	return pc
}

func (a *view) buildComposerAutocompletePopover(p theme.Palette) {
	openMemo := ui.NewMemo(func() bool {
		a.watchDomains(kit.DomainOverlays, kit.DomainComposer)
		return a.resolveAcPopoverPane().ac.Open
	})
	ui.Show(openMemo, func() { a.buildComposerAutocompletePopoverOpen(p) })
}

func (a *view) buildComposerAutocompletePopoverOpen(p theme.Palette) {
	pc := a.resolveAcPopoverPane()
	ac, m := pc.ac, locales.In(ui.Current().Locale())
	headerTitle, popWidth, maxH := m.AcHeaderRefs(), float32(340), float32(280)
	if ac.Trigger.Kind == state.TriggerSlash || ac.Trigger.Kind == state.TriggerDollar {
		headerTitle, maxH = m.AcGroupSkills(), 340
		if ac.Trigger.Kind == state.TriggerSlash {
			headerTitle = m.AcGroupCommands()
		}
		if pc.compEl != nil && pc.compEl.Valid() {
			if bw := pc.compEl.Bounds().W; bw > 0 {
				popWidth = bw
			}
		}
	}
	var anchorEl ui.Element
	if pc.compEl != nil && pc.compEl.Valid() {
		anchorEl = *pc.compEl
	} else if a.Composer.ComposerHandle.Valid() {
		anchorEl = a.Composer.ComposerHandle
	}
	handleEsc := pc.inputEl != nil && pc.inputEl.Valid() && ui.Untrack(pc.inputEl.Focused)

	kit.Popover(p, kit.PopoverSpec{
		Key: pc.scoped("composer-autocomplete"), Anchor: anchorEl, Column: state.AnchorPaneHandle(a.App),
		Placement: kit.PopoverTop, Align: kit.PopoverAlignStart, Width: popWidth, MaxHeight: maxH,
		Role: ui.RoleMenu, Label: headerTitle, ScrollState: ac.EnsureScroll(), HandleEscape: handleEsc,
		OnClose: func() {
			ac.Dismissed, ac.Open, ac.SlashWasActive = ac.Trigger, false, false
			a.ClearAnchorPane()
			a.Signals.Notify(kit.DomainOverlays)
		},
		Header: func() {
			ui.Row().Key(pc.scoped("ac-header")).Style(
				s.Width(s.Fill), s.Padding(8, 10, 6, 10), s.Align(s.Center), s.BorderWidth(0, 0, 1, 0), s.BorderColor(p.LineSoft),
			).Children(func() {
				ui.Text(func() string {
					a.watchDomains(kit.DomainOverlays, kit.DomainComposer)
					switch ac.Trigger.Kind {
					case state.TriggerSlash:
						return m.AcGroupCommands()
					case state.TriggerDollar:
						return m.AcGroupSkills()
					default:
						return m.AcHeaderRefs()
					}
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
					switch ac.Trigger.Kind {
					case state.TriggerSlash:
						emptyText = m.AcEmptyCommands()
					case state.TriggerDollar:
						emptyText = m.AcEmptySkills()
					case state.TriggerAt:
						if ac.FileCacheLoading {
							emptyText = m.AcScanningWorkspace()
						}
					}
					kit.PopoverMenuEmpty(emptyText, p)
					return
				}
				showGroups, lastGroupKey := ac.Trigger.Kind != state.TriggerSlash || ac.Trigger.Query == "", ""
				for i, item := range ac.Items {
					idx, it := i, item
					if showGroups && it.Group != "" && it.GroupKey != lastGroupKey {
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
	const estRowH float32 = 34
	viewH := float32(224)
	if ac.Trigger.Kind == state.TriggerSlash || ac.Trigger.Kind == state.TriggerDollar {
		viewH = 270
	}
	scroll := ac.EnsureScroll()
	y := scroll.Y()
	top := float32(ac.Active) * estRowH
	bot := top + estRowH
	if top < y {
		scroll.ScrollTo(0, top)
	} else if bot > y+viewH {
		scroll.ScrollTo(0, max(float32(0), bot-viewH))
	}
}

// composerSessionRole 判断当前输入框归属是否为子会话以及是否为侧边聊天，供补全触发器与候选项按角色过滤。
func (a *view) composerSessionRole(pc paneComposer) (isSubsession, isSidechat bool) {
	if pc.sid != "" {
		if sum, ok := a.FindSession(pc.sid); ok {
			isSidechat = sum.Owner == "plume.side-chat" || strings.EqualFold(strings.TrimSpace(sum.Kind), "sidechat")
			isSubsession = sum.IsSubsession() || (pc.cp != nil && pc.cp.IsChild())
			return isSubsession, isSidechat
		}
	}
	if pc.cp != nil && pc.cp.IsChild() {
		isSidechat = strings.HasPrefix(strings.ToLower(pc.cp.ID), "sidechat")
		return true, isSidechat
	}
	return false, false
}

// isSidechatBlockedSlashCommand 侧边聊天保留大部分 / 与 $ 能力，但屏蔽 /clear、/btw、/plan。
func isSidechatBlockedSlashCommand(name string, action commands.BuiltinAction) bool {
	if action == commands.ActionClear || action == commands.ActionPlan {
		return true
	}
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "clear", "btw", "plan":
		return true
	}
	return false
}

// appendAtCompactItem 向 @ 自动补全候选追加 @compact 快捷压缩项。
func appendAtCompactItem(out []state.AcItem, m locales.Messages, q string) []state.AcItem {
	lq := strings.ToLower(strings.TrimSpace(q))
	if lq != "" {
		if _, ok := acMatchScore(lq, "compact"); !ok && !strings.Contains("压缩上下文compact", lq) {
			return out
		}
	}
	return append(out, state.AcItem{
		Id: "at-compact", GroupKey: "action", Group: m.CmdKGroupAction(), Kind: state.AcKindCommand,
		Title: "@compact", Subtitle: "压缩当前会话上下文", Badge: m.AcBadgeBuiltin(),
		Insert: "@compact", CommandName: "compact", Icon: icons.Minimize2,
	})
}
