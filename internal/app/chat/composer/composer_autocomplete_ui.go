// composer_autocomplete_ui.go 处理补全键盘/鼠标确认应用并渲染补全候选浮层。
package composer

import (
	"cmp"
	"strings"
	"unicode/utf8"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/core/commands"
	"plume/internal/core/llm"
	"plume/internal/infra/locales"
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
			return true
		}
	case ui.KeyUp:
		if mods == 0 && len(ac.Items) > 0 {
			ac.Active = (ac.Active - 1 + len(ac.Items)) % len(ac.Items)
			scrollAutocompleteActiveIntoViewFor(ac)
			return true
		}
	case ui.KeyDown:
		if mods == 0 && len(ac.Items) > 0 {
			ac.Active = (ac.Active + 1) % len(ac.Items)
			scrollAutocompleteActiveIntoViewFor(ac)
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

func (a *view) handleAutocompleteTextKey(key ui.TextKey) bool {
	return a.handleAutocompleteKeyFor(a.composerBinding(a.ActivePane()), key.Key, key.Mods)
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
}

func (a *view) clearTriggerForPickFileFor(pc paneComposer, trig state.ComposerTrigger) {
	pc.draft.ComposerField.SyncExternal(&pc.draft.Input)
	n := utf8.RuneCountInString(pc.draft.ComposerField.PlainText())
	start := min(max(trig.StartRune, 0), n)
	end := min(max(trig.EndRune, start), n)
	pc.draft.ComposerField.ReplacePlainRange(start, end, "", start, &pc.draft.Input)
	a.syncDraftCrossWindow(pc)
}

func (a *view) applyAutocompleteFromRichKeyFor(pc paneComposer, key ui.Key, item state.AcItem) {
	ac := pc.ac
	trig := ac.Trigger
	ac.Open = false
	ac.Items = nil
	ac.SlashWasActive = false
	a.ClearAnchorPane()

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

func (a *view) applyAutocompleteFromClick(c *ui.Context, item state.AcItem) {
	a.applyAutocompleteFromClickFor(c, a.composerBinding(state.AnchorPane(a.App)), item)
}

func (a *view) applyAutocompleteFromClickFor(c *ui.Context, pc paneComposer, item state.AcItem) {
	ac := pc.ac
	trig := ac.Trigger
	ac.Open = false
	ac.Items = nil
	ac.SlashWasActive = false
	a.ClearAnchorPane()
	switch item.Kind {
	case state.AcKindPickFile:
		a.clearTriggerForPickFileFor(pc, trig)
		pc.draft.PendingFocus = true
		a.openAttachmentsDialogFor(pc)
	default:
		a.applyAutocompleteInsertRichFor(pc, trig, item)
		pc.draft.PendingFocus = true
	}
	if c != nil {
		pc.inputHandle.Focus(c)
	}
}

func (a *view) buildComposerAutocompletePopover(c *ui.Context, p theme.Palette) {
	pc := a.composerBinding(state.AnchorPane(a.App))
	if !pc.ac.Open && a.Composer.Ac.Open {
		pc = a.composerBinding(a.ActivePane())
	}
	ac := pc.ac
	if !ac.Open {
		return
	}
	m := locales.In(c.Locale())
	anchorHandle := cmp.Or(*pc.compHandle, a.Composer.ComposerHandle)
	onClose := func() {
		ac.Dismissed = ac.Trigger
		ac.Open = false
		ac.SlashWasActive = false
		a.ClearAnchorPane()
	}
	if ac.Trigger.Kind == state.TriggerSlash {
		popWidth := kit.CommandMenuDefaultWidth
		if bw := anchorHandle.Bounds(c).W; bw > 0 {
			popWidth = min(bw, kit.CommandMenuMaxWidth)
		}
		winW, _ := c.Size()
		ac.MenuWidth = min(popWidth, max(float32(160), winW-kit.PopoverEdgeMargin*2))
		if vh := ac.Scroll.Bounds(c).H; vh > 0 {
			ac.MenuViewH = vh
		}
		kit.CommandMenu(c, p, kit.CommandMenuSpec{
			Key:          pc.scoped("composer-autocomplete"),
			AnchorHandle: anchorHandle,
			ColumnHandle: state.AnchorPaneHandle(a.App),
			Width:        popWidth,
			MaxHeight:    kit.CommandMenuMaxHeight,
			Label:        m.AcGroupCommands(),
			HeaderTitle:  m.AcGroupCommands(),
			Query:        ac.Trigger.Query,
			EmptyText:    m.AcEmptyCommands(),
			FooterHints:  m.AcFooterHints(),
			ShowGroups:   ac.Trigger.Query == "",
			Items:        ac.SlashCommandMenuItems(func(id string) string { return pc.scoped("ac-item-" + id) }),
			Active:       ac.Active,
			ScrollState:  &ac.Scroll,
			HandleEscape: pc.inputHandle.Focused(c),
			OnClose:      onClose,
			OnHover: func(idx int) {
				if idx >= 0 && idx < len(ac.Items) {
					ac.Active = idx
					c.Invalidate()
				}
			},
			OnSelect: func(idx int) {
				if idx >= 0 && idx < len(ac.Items) {
					a.applyAutocompleteFromClickFor(c, pc, ac.Items[idx])
				}
			},
		})
		return
	}

	headerTitle := m.AcHeaderRefs()
	emptyText := m.AcEmptyRefs()
	popWidth := float32(340)
	maxH := float32(280)
	if ac.Trigger.Kind == state.TriggerDollar {
		headerTitle = m.AcGroupSkills()
		emptyText = m.AcEmptySkills()
		maxH = 340
		if bw := anchorHandle.Bounds(c).W; bw > 0 {
			popWidth = bw
		}
	} else if ac.FileCacheLoading && len(ac.Items) == 0 {
		emptyText = m.AcScanningWorkspace()
	}

	kit.Popover(c, p, kit.PopoverSpec{
		Key:          pc.scoped("composer-autocomplete"),
		AnchorHandle: anchorHandle,
		ColumnHandle: state.AnchorPaneHandle(a.App),
		Placement:    kit.PopoverTop,
		Align:        kit.PopoverAlignStart,
		Width:        popWidth,
		MaxHeight:    maxH,
		Role:         ui.RoleMenu,
		Label:        headerTitle,
		ScrollState:  &ac.Scroll,
		HandleEscape: pc.inputHandle.Focused(c),
		OnClose:      onClose,
		Header: func() {
			ui.Row(pc.key(c, "ac-header")).FillWidth().Padding(8, 10, 6, 10).AlignItems(ui.Center).Children(func() {
				ui.Text(c, headerTitle).FontSize(11.5).FontWeight(500).TextColor(p.InkFaint).SingleLine()
				ui.Spacer(c)
				ui.Text(c, m.AcFooterHints()).FontSize(11).TextColor(p.InkFaint).SingleLine()
			})
		},
		Body: func(card ui.Element) {
			if len(ac.Items) == 0 {
				kit.PopoverMenuEmpty(c, emptyText, p)
				return
			}
			type acPtrState struct {
				init    bool
				trigger state.ComposerTrigger
				last    ui.Point
			}
			ptrSt := ui.Local(card, "ac-ptr-state", func() acPtrState { return acPtrState{} })
			if ptrSt.trigger != ac.Trigger {
				ptrSt.init, ptrSt.trigger = false, ac.Trigger
			}
			pointerMoved := false
			if px, py, over := card.PointerPosition(); over {
				if !ptrSt.init {
					ptrSt.last, ptrSt.init = ui.Point{X: px, Y: py}, true
				} else if dx, dy := px-ptrSt.last.X, py-ptrSt.last.Y; dx > 0.5 || dx < -0.5 || dy > 0.5 || dy < -0.5 {
					ptrSt.last, pointerMoved = ui.Point{X: px, Y: py}, true
				}
			}
			lastGroupKey := ""
			for i, item := range ac.Items {
				idx, it := i, item
				if it.Group != "" && it.GroupKey != lastGroupKey {
					lastGroupKey = it.GroupKey
					if i > 0 || it.Group != headerTitle {
						topPad := float32(4)
						if i > 0 {
							topPad = 8
						}
						kit.PopoverMenuSectionLabel(c, pc.scoped("ac-grp-"+it.GroupKey), it.Group, topPad, p)
					}
				}
				kit.PopoverMenuItem(c, p, kit.PopoverMenuItemSpec{
					Key:                   pc.scoped("ac-item-" + it.Id),
					Icon:                  it.Icon,
					IconSize:              14,
					IconSlotWidth:         -1,
					Title:                 it.Title,
					Subtitle:              it.Subtitle,
					TitleSize:             13,
					TitleWeight:           500,
					Badge:                 it.Badge,
					Active:                idx == ac.Active,
					DisableHoverHighlight: true,
					AccentIconActive:      true,
					OnHover: func() {
						if pointerMoved && ac.Active != idx {
							ac.Active = idx
							c.Invalidate()
						}
					},
					OnClick: func() { a.applyAutocompleteFromClickFor(c, pc, it) },
				})
			}
		},
	})
}

func scrollAutocompleteActiveIntoViewFor(ac *state.ComposerAutocompleteState) {
	if ac.Trigger.Kind == state.TriggerSlash {
		viewH := cmp.Or(ac.MenuViewH, float32(290))
		compact := ac.MenuWidth > 0 && ac.MenuWidth < kit.CommandMenuCompactBreakpoint
		ac.Scroll.Y = kit.CommandMenuActiveScrollY(
			ac.SlashCommandMenuItems(nil), ac.Active, ac.Trigger.Query == "",
			compact, locales.In(i18n.Locale()).AcGroupCommands(), viewH, ac.Scroll.Y,
		)
		return
	}
	const estRowH float32 = 34
	viewH := float32(224)
	if ac.Trigger.Kind == state.TriggerDollar {
		viewH = 270
	}
	top := float32(ac.Active) * estRowH
	bot := top + estRowH
	if top < ac.Scroll.Y {
		ac.Scroll.Y = top
	} else if bot > ac.Scroll.Y+viewH {
		ac.Scroll.Y = max(float32(0), bot-viewH)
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
