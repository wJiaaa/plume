// composer_autocomplete_ui.go 处理补全键盘/鼠标确认应用、IME 虚拟筛选文本合成并渲染极简常驻零重建补全浮层。
package composer

import (
	"cmp"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/egoist/mygo/i18n"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/chat/composer/mentions"
	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/pane"
	"plume/internal/core/commands"
	"plume/internal/infra/locales"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/theme"
)

// effectiveAutocompleteInput 在 IME 组合输入期间将预编辑串虚拟拼入光标处以实时驱动命令筛选。
// 光标处于 `/` 命令前缀且预编辑串为纯 ASCII 拼音（含 macOS 分词撇号 '）时剥除撇号；汉字则原样拼接以自然收起菜单。
func effectiveAutocompleteInput(plain string, cursor int, preedit string) (string, int) {
	if preedit == "" {
		return plain, cursor
	}
	eff := preedit
	if isASCIIPinyinWithApostrophe(preedit) && ParseComposerTrigger(plain, cursor).Kind == pane.TriggerSlash {
		eff = strings.ReplaceAll(preedit, "'", "")
	}
	runes, pr := []rune(plain), []rune(eff)
	c := min(max(cursor, 0), len(runes))
	return string(runes[:c]) + eff + string(runes[c:]), c + len(pr)
}

func isASCIIPinyinWithApostrophe(str string) bool {
	has := false
	for _, r := range str {
		if r != '\'' && !isCommandTokenRune(r) {
			return false
		}
		has = has || r != '\''
	}
	return has
}

func (a *view) handleAutocompleteKeyFor(pc paneComposer, key ui.Key, mods ui.Modifiers) bool {
	ac := pc.ac
	composing := pc.draft.ComposerField.Composing()
	// IME 组合态期间 100% 礼让所有按键给系统输入法，杜绝误确认 `/clear` 或误切项。
	if !ac.Open || mods != 0 || composing {
		return false
	}
	if len(ac.Items) == 0 {
		if key == ui.KeyEscape {
			a.dismissAcFor(a.app.WindowForPane(pc.cp), a.app.PaneScopeFor(pc.cp), ac)
			return true
		}
		return false
	}
	nav := mentions.NewNavigator()
	nav.Sync(ac.Items, ac.Open, false)
	nav.SetActive(ac.Active)
	act := nav.HandleKey(key, mods, composing)
	if !act.Handled {
		return false
	}
	switch {
	case act.Dismissed:
		a.dismissAcFor(a.app.WindowForPane(pc.cp), a.app.PaneScopeFor(pc.cp), ac)
	case act.Accepted != nil:
		a.applyAutocompleteFromRichKeyFor(pc, key, *act.Accepted)
	default:
		ac.Active = act.Active
		scrollAutocompleteActiveIntoViewFor(ac)
		pc.cp.EnsureComposer().ComposerSignals().BumpAutocomplete()
	}
	return true
}

func (a *view) applyAutocompleteInsertRichFor(pc paneComposer, trig pane.ComposerTrigger, item pane.AcItem) {
	pc.draft.ComposerField.SyncExternal(&pc.draft.Input)
	plain := pc.draft.ComposerField.PlainText()
	n := utf8.RuneCountInString(plain)
	start, end := min(max(trig.StartRune, 0), n), min(max(trig.EndRune, min(max(trig.StartRune, 0), n)), n)
	compSig := pc.cp.EnsureComposer().ComposerSignals()
	if item.Kind == pane.AcKindSession && item.SessionID != "" {
		runes := []rune(plain)
		needSpace := end >= len(runes) || !unicode.IsSpace(runes[end])
		title := cmp.Or(strings.TrimSpace(item.Title), item.SessionID)
		_, fontSize, lineH := a.composerChipMetrics(0)
		pc.draft.ComposerField.ReplacePlainRangeWithChip(start, end, makeInlineSessionChip(item.SessionID, title), needSpace, 0, fontSize, lineH, &pc.draft.Input)
		a.syncDraftCrossWindow(pc)
		compSig.BumpDraft()
		compSig.BumpAutocomplete()
		return
	}
	if item.Kind == pane.AcKindSkill && item.SkillPath != "" && strings.HasPrefix(item.Insert, "$") {
		skillName := strings.TrimPrefix(item.Insert, "$")
		runes := []rune(plain)
		needSpace := end >= len(runes) || !unicode.IsSpace(runes[end])
		_, fontSize, lineH := a.composerChipMetrics(0)
		pc.draft.ComposerField.ReplacePlainRangeWithChip(start, end, makeInlineSkillChip(skillName), needSpace, 0, fontSize, lineH, &pc.draft.Input)
		a.syncDraftCrossWindow(pc)
		compSig.BumpDraft()
		compSig.BumpAutocomplete()
		return
	}
	insert := item.Insert
	if insert == "" && item.Kind == pane.AcKindClear {
		insert = "/clear"
	} else if insert == "" && item.Kind == pane.AcKindManage {
		insert = "/commands"
	}
	rep := completionInsertReplacement(plain, end, insert)
	cur := start + utf8.RuneCountInString(rep)
	pc.draft.ComposerField.ReplacePlainRange(start, end, rep, cur, &pc.draft.Input)
	a.syncDraftCrossWindow(pc)
	if nextTrig := ParseComposerTrigger(pc.draft.ComposerField.PlainText(), cur); nextTrig.Kind != pane.TriggerNone {
		pc.ac.Dismissed = nextTrig
	}
	compSig.BumpDraft()
	compSig.BumpAutocomplete()
}

func (a *view) clearTriggerForPickFileFor(pc paneComposer, trig pane.ComposerTrigger) {
	pc.draft.ComposerField.SyncExternal(&pc.draft.Input)
	n := utf8.RuneCountInString(pc.draft.ComposerField.PlainText())
	start := min(max(trig.StartRune, 0), n)
	pc.draft.ComposerField.ReplacePlainRange(start, min(max(trig.EndRune, start), n), "", start, &pc.draft.Input)
	a.syncDraftCrossWindow(pc)
	compSig := pc.cp.EnsureComposer().ComposerSignals()
	compSig.BumpDraft()
	compSig.BumpAutocomplete()
}

func (a *view) applyAutocompleteFromRichKeyFor(pc paneComposer, key ui.Key, item pane.AcItem) {
	ac, trig := pc.ac, pc.ac.Trigger
	ac.Open, ac.Items, ac.SlashWasActive = false, nil, false
	a.clearPaneAnchor(pc.cp)
	pc.cp.EnsureComposer().ComposerSignals().BumpAutocomplete()
	if item.Kind == pane.AcKindPickFile {
		a.clearTriggerForPickFileFor(pc, trig)
		a.openAttachmentsDialogFor(pc)
		return
	}
	if trig.Kind == pane.TriggerSlash && key != ui.KeyTab && (item.Kind == pane.AcKindClear || item.Kind == pane.AcKindManage || item.Kind == pane.AcKindCommand) {
		cmdName := item.CommandName
		if cmdName == "" && item.Kind == pane.AcKindClear {
			cmdName = "clear"
		} else if cmdName == "" && item.Kind == pane.AcKindManage {
			cmdName = "commands"
		}
		entries := a.slashCommandEntriesFor(pc.sid(), locales.In(i18n.Locale()), ac.Commands)
		if resolved, ok := commands.ResolveEntry(entries, trig.Query); ok && strings.EqualFold(resolved.Name, cmdName) {
			ac.Dismissed = trig
			pc.draft.ComposerField.SyncExternal(&pc.draft.Input)
			a.submitComposerForPane(pc, a.app.ViewForPane(pc.cp), false)
			return
		}
	}
	a.applyAutocompleteInsertRichFor(pc, trig, item)
}

// resolveLiveTriggerForClick 在点击补全项瞬间（焦点离开或系统输入法结束/提交 preedit 后）
// 基于真实文档文本与真实光标重新收敛替换区间，避免沿用 IME 组合态虚拟 EndRune 吞掉光标后正文或残留拼音尾字。
func resolveLiveTriggerForClick(pc paneComposer, fallback pane.ComposerTrigger) pane.ComposerTrigger {
	pc.draft.ComposerField.SyncExternal(&pc.draft.Input)
	plain := pc.draft.ComposerField.PlainText()
	runes := []rune(plain)
	n := len(runes)
	_, caret := pc.draft.ComposerField.Selection()
	caret = min(max(caret, 0), n)
	if live := ParseComposerTrigger(plain, caret); live.Kind == fallback.Kind && live.Kind != pane.TriggerNone {
		return live
	}
	start := min(max(fallback.StartRune, 0), n)
	// 处理 macOS 拼音提交含撇号（如 `/com'pact`）导致 ParseComposerTrigger 失配但前缀连续的情况：
	// 只要 [start, caret) 起始触发符一致且无空白打断，就以真实光标 caret 作为替换终点。
	if caret >= start && start < n {
		lead := runes[start]
		prefixMatches := (fallback.Kind == pane.TriggerSlash && lead == '/') ||
			(fallback.Kind == pane.TriggerAt && lead == '@') ||
			(fallback.Kind == pane.TriggerDollar && lead == '$')
		if prefixMatches {
			noSpace := true
			for i := start + 1; i < caret; i++ {
				if unicode.IsSpace(runes[i]) {
					noSpace = false
					break
				}
			}
			if noSpace {
				fallback.StartRune = start
				fallback.EndRune = caret
				return fallback
			}
		}
	}
	fallback.StartRune = start
	fallback.EndRune = max(start, min(fallback.EndRune, caret))
	return fallback
}

func (a *view) applyAutocompleteFromClickFor(pc paneComposer, item pane.AcItem) {
	ac, trig := pc.ac, pc.ac.Trigger
	ac.Open, ac.Items, ac.SlashWasActive = false, nil, false
	a.clearPaneAnchor(pc.cp)
	pc.draft.PendingFocus = true
	trig = resolveLiveTriggerForClick(pc, trig)
	if item.Kind == pane.AcKindPickFile {
		a.clearTriggerForPickFileFor(pc, trig)
		a.openAttachmentsDialogFor(pc)
	} else {
		a.applyAutocompleteInsertRichFor(pc, trig, item)
	}
	if pc.inputEl != nil && pc.inputEl.Valid() {
		pc.inputEl.Focus()
	}
	compSig := pc.cp.EnsureComposer().ComposerSignals()
	compSig.BumpDraft()
	compSig.BumpAutocomplete()
	if ps := a.app.PaneScopeFor(pc.cp); ps != nil {
		ps.SyncTransientComposerPopovers()
	}
}

func (a *view) dismissAcFor(win *state.WindowScope, ps *state.PaneScope, ac *pane.ComposerAutocompleteState) {
	ac.Dismissed, ac.Open, ac.SlashWasActive = ac.Trigger, false, false
	if win != nil && (ps == nil || win.AnchorPaneID == ps.PaneID) {
		win.ClearAnchorPane()
	}
	if ps != nil {
		if ps.Pane != nil {
			ps.Pane.EnsureComposer().ComposerSignals().BumpAutocomplete()
		}
		ps.SyncTransientComposerPopovers()
		return
	}
	if win != nil {
		if cp := win.AnchorPane(); cp != nil {
			cp.EnsureComposer().ComposerSignals().BumpAutocomplete()
		}
		win.RefreshPanePopoverState()
	}
}

func (a *view) resolveAcPopoverPaneFor(win *state.WindowScope, ps *state.PaneScope) paneComposer {
	if ps != nil && ps.Pane != nil {
		return a.composerBinding(ps.Pane)
	}
	if win != nil {
		if cp := win.AnchorPane(); cp != nil {
			return a.composerBinding(cp)
		}
	}
	return a.composerBinding(a.app.ActivePane())
}

func (a *view) resolveAcAnchorEl(pc paneComposer) ui.Element {
	if pc.compEl != nil && pc.compEl.Valid() {
		return *pc.compEl
	}
	return a.app.Composer.ComposerHandle
}

func (a *view) bindAcCardEscapeFor(win *state.WindowScope, ps *state.PaneScope, pc paneComposer, ac *pane.ComposerAutocompleteState) func(ui.Element) {
	return func(card ui.Element) {
		ui.Show(func() bool { return !(pc.inputEl != nil && pc.inputEl.Valid() && pc.inputEl.Focused()) }, func() {
			card.OverlayShortcut(0, ui.KeyEscape, func() { a.dismissAcFor(win, ps, ac) })
		})
	}
}

func (a *view) buildComposerAutocompletePopoverFor(win *state.WindowScope, ps *state.PaneScope) {
	if win == nil {
		win = a.app.MainWindow()
	}
	if ps == nil && win != nil {
		ps = win.ActivePaneScope()
	}
	if win == nil || ps == nil {
		return
	}
	overlay.PopoverHostKeyed(func() string {
		_ = ps.WatchTransientComposerPopoverOpen()
		pc := a.resolveAcPopoverPaneFor(win, ps)
		_ = pc.cp.EnsureComposer().ComposerSignals().WatchAutocompleteRev()
		if !pc.ac.Open {
			return ""
		}
		paneID := ps.PaneID
		if pc.cp != nil && pc.cp.ID != "" {
			paneID = pc.cp.ID
		}
		if pc.ac.Trigger.Kind == pane.TriggerSlash {
			return paneID + ":slash"
		}
		if pc.ac.Trigger.Kind == pane.TriggerDollar {
			return paneID + ":dollar"
		}
		return paneID + ":at"
	}, func(kindKey string) {
		kind := pane.TriggerAt
		if strings.HasSuffix(kindKey, ":slash") {
			kind = pane.TriggerSlash
		} else if strings.HasSuffix(kindKey, ":dollar") {
			kind = pane.TriggerDollar
		}
		a.buildAutocompleteMenuPopoverFor(win, ps, kind)
	})
}

func syncAcPointerGate(gate *overlay.PointerHoverGate, ac *pane.ComposerAutocompleteState, lastTrig *pane.ComposerTrigger, trigInit *bool) {
	if !*trigInit || *lastTrig != ac.Trigger {
		*trigInit, *lastTrig = true, ac.Trigger
		gate.LockKeyboard()
	}
	gate.SyncExternalActive(ac.Active)
}

func acMenuMeta(m locales.Messages, ac *pane.ComposerAutocompleteState, kind pane.ComposerTriggerKind) (label, empty string) {
	if kind == pane.TriggerSlash {
		return m.AcGroupCommands(), m.AcEmptyCommands()
	}
	if kind == pane.TriggerDollar {
		return m.AcGroupSkills(), m.AcEmptySkills()
	}
	if ac != nil && ac.FileCacheLoading {
		return m.AcHeaderRefs(), m.AcScanningWorkspace()
	}
	return m.AcHeaderRefs(), m.AcEmptyRefs()
}

func projectAutocompleteMenuItems(r ui.Reader[theme.Palette], pc paneComposer, ac *pane.ComposerAutocompleteState, kind pane.ComposerTriggerKind) []overlay.CommandMenuItem {
	if kind == pane.TriggerSlash {
		return ac.SlashCommandMenuItems(func(id string) string { return pc.scoped("ac-item-" + id) })
	}
	out := make([]overlay.CommandMenuItem, len(ac.Items))
	for i, it := range ac.Items {
		prefix, name := "", it.Title
		if kind == pane.TriggerDollar && strings.HasPrefix(it.Title, "$") {
			prefix, name = "$", strings.TrimPrefix(it.Title, "$")
		} else if kind == pane.TriggerAt && strings.HasPrefix(it.Title, "@") {
			prefix, name = "@", strings.TrimPrefix(it.Title, "@")
		}
		var iconColFn func() s.Color
		switch {
		case kind == pane.TriggerDollar || it.Kind == pane.AcKindSkill:
			iconColFn = theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Violet })
		case it.Kind == pane.AcKindDir:
			iconColFn = theme.ColorOf(r, func(cur theme.Palette) s.Color { return theme.FolderIconColor(cur.DarkMix) })
		case it.Kind == pane.AcKindFile:
			if ext := strings.ToLower(filepath.Ext(it.Title)); ext != "" {
				extCopy := ext
				iconColFn = theme.ColorOf(r, func(cur theme.Palette) s.Color { return theme.FileExtColor(extCopy, cur) })
			}
		}
		out[i] = overlay.CommandMenuItem{
			Key:          pc.scoped("ac-item-" + it.Id),
			Prefix:       prefix,
			Name:         name,
			Title:        it.Title,
			Description:  it.Subtitle,
			Source:       it.Badge,
			Icon:         it.Icon,
			IconColor:    iconColFn,
			AvatarKey:    it.AvatarKey,
			RenderAvatar: it.RenderAvatar,
		}
	}
	return out
}

// buildAutocompleteMenuPopoverFor 为指定窗口与窗格作用域常驻挂载极简 CommandMenu（Popover + NativeScroll 零重建），
// 统一服务 `/`、`@`、`$` 三类补全；Hover 与 ↑/↓ 仅原地更新 activeSig，彻底杜绝滚轮弹顶与闪烁。
func (a *view) buildAutocompleteMenuPopoverFor(win *state.WindowScope, ps *state.PaneScope, kind pane.ComposerTriggerKind) {
	c, r, pc := ui.Current(), theme.Reader(), a.resolveAcPopoverPaneFor(win, ps)
	ac, pointerGate, trigInit := pc.ac, overlay.NewPointerHoverGate(), false
	var lastTrig pane.ComposerTrigger
	syncAcPointerGate(pointerGate, ac, &lastTrig, &trigInit)

	_, initEmpty := acMenuMeta(locales.In(ui.Untrack(c.Locale)), ac, kind)
	itemsSig := ui.NewSignalFunc(projectAutocompleteMenuItems(r, pc, ac, kind), overlay.EqualCommandMenuItems)
	querySig, activeSig, emptySig := ui.NewSignal(ac.Trigger.Query), ui.NewSignal(ac.Active), ui.NewSignal(initEmpty)
	ac.MenuViewH = overlay.CommandMenuMaxHeight - overlay.CommandMenuPadY*2

	firstWatch := true
	ui.Watch(func() [3]uint64 {
		curPC := a.resolveAcPopoverPaneFor(win, ps)
		compSig := curPC.cp.EnsureComposer().ComposerSignals()
		return [3]uint64{
			compSig.WatchAutocompleteRev(),
			compSig.WatchDraftRev(),
			kit.FnvMixString(kit.FnvMixBool(0, ps.WatchTransientComposerPopoverOpen()), c.Locale()),
		}
	}, func(_, _ [3]uint64) {
		if firstWatch {
			firstWatch = false
			return
		}
		curPC := a.resolveAcPopoverPaneFor(win, ps)
		curAC := curPC.ac
		if !curAC.Open || curAC.Trigger.Kind != kind {
			return
		}
		syncAcPointerGate(pointerGate, curAC, &lastTrig, &trigInit)
		activeSig.Set(curAC.Active)
		querySig.Set(curAC.Trigger.Query)
		_, nextEmpty := acMenuMeta(locales.In(ui.Untrack(c.Locale)), curAC, kind)
		emptySig.Set(nextEmpty)
		itemsSig.Set(projectAutocompleteMenuItems(r, curPC, curAC, kind))
	})

	overlay.CommandMenu(overlay.CommandMenuSpec{
		Key:       ps.ScopedOverlayKey("composer-ac"),
		Anchor:    a.resolveAcAnchorEl(pc),
		Column:    ps.PaneHandle(),
		WidthMode: overlay.WidthMatchAnchor,
		MaxHeight: overlay.CommandMenuMaxHeight,
		Label: func() string {
			lbl, _ := acMenuMeta(locales.In(c.Locale()), a.resolveAcPopoverPaneFor(win, ps).ac, kind)
			return lbl
		},
		Items:                itemsSig.Get,
		Query:                querySig.Get,
		Active:               activeSig.Get,
		EmptyText:            emptySig.Get,
		ScrollState:          ac.EnsureScroll(),
		PointerGate:          pointerGate,
		DisableDefaultEscape: true,
		OnClose:              func() { a.dismissAcFor(win, ps, a.resolveAcPopoverPaneFor(win, ps).ac) },
		OnCard:               a.bindAcCardEscapeFor(win, ps, pc, ac),
		OnHover: func(idx int) {
			if curAC := a.resolveAcPopoverPaneFor(win, ps).ac; idx >= 0 && idx < len(curAC.Items) && curAC.Active != idx {
				pointerGate.MarkPointerSelect(idx)
				curAC.Active = idx
				activeSig.Set(idx)
			}
		},
		OnSelect: func(idx int) {
			if curPC := a.resolveAcPopoverPaneFor(win, ps); idx >= 0 && idx < len(curPC.ac.Items) {
				a.applyAutocompleteFromClickFor(curPC, curPC.ac.Items[idx])
			}
		},
	})
}
