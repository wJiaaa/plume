// composer_autocomplete_items.go 同步自动补全弹出状态并组装排序后的候选项列表。
package composer

import (
	"fmt"
	"path/filepath"
	"plume/internal/app/state/kit"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/core/commands"
	"plume/internal/infra/locales"
	"plume/internal/ui/engines/nativeui"
	"plume/internal/ui/engines/richinput"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (a *view) syncComposerAutocompleteFor(pc paneComposer) bool {
	c := ui.Current()
	ac := pc.ac
	prevOpen, prevTrig, prevCount, prevActive := ac.Open, ac.Trigger, len(ac.Items), ac.Active
	changed := func() bool {
		return ac.Open != prevOpen || ac.Trigger != prevTrig || len(ac.Items) != prevCount || ac.Active != prevActive
	}
	focused := pc.inputEl != nil && pc.inputEl.Valid() && ui.Untrack(pc.inputEl.Focused)
	if !focused {
		// 点击补全弹层条目时指针按下会让输入框先失焦；保留已打开的弹层让本次 OnClick 完成，
		// 点击弹层与输入框外部时由 Popover 自身的外部关闭处理。
		if !ac.Open {
			ac.Items = nil
			ac.SlashWasActive = false
		}
		return changed()
	}
	anchor, caret := pc.draft.ComposerField.Selection()
	if anchor != caret {
		ac.Open = false
		ac.Items = nil
		ac.SlashWasActive = false
		return changed()
	}
	if pc.draft.ComposerField.CaretInCode() {
		ac.Open = false
		ac.Items = nil
		ac.SlashWasActive = false
		ac.Dismissed = state.ComposerTrigger{}
		ac.LastTriggerKey = ""
		ac.CachedItemsValid = false
		return changed()
	}
	plain := pc.draft.ComposerField.PlainText()
	totalRunes := utf8.RuneCountInString(plain)
	cursor := caret
	if cursor < 0 || cursor > totalRunes {
		cursor = totalRunes
	}
	var trig state.ComposerTrigger
	if ac.CachedTrigValid && ac.CachedTrigInput == plain && ac.CachedTrigCursor == cursor {
		trig = ac.CachedTrig
	} else {
		trig = ParseComposerTrigger(plain, cursor)
		ac.CachedTrigValid = true
		ac.CachedTrigInput = plain
		ac.CachedTrigCursor = cursor
		ac.CachedTrig = trig
	}
	if trig.Kind == state.TriggerSlash && !pc.draft.ComposerField.CaretInPlainFirstPara() {
		trig = state.ComposerTrigger{}
	}
	if isSub, isSide := a.composerSessionRole(pc); isSub && !isSide && (trig.Kind == state.TriggerSlash || trig.Kind == state.TriggerDollar) {
		trig = state.ComposerTrigger{}
	}
	if trig.Kind == state.TriggerNone {
		ac.Open = false
		ac.Items = nil
		ac.SlashWasActive = false
		ac.Dismissed = state.ComposerTrigger{}
		ac.LastTriggerKey = ""
		ac.CachedItemsValid = false
		return changed()
	}
	if ac.Dismissed == trig {
		ac.Open = false
		ac.SlashWasActive = false
		return changed()
	}
	ac.Dismissed = state.ComposerTrigger{}

	switch trig.Kind {
	case state.TriggerSlash:
		if !ac.SlashWasActive {
			ac.SlashWasActive = true
			a.refreshLocalExtensionsFor(pc, true)
		} else {
			a.ensureLocalExtensionsLoadedFor(pc)
		}
	case state.TriggerAt:
		ac.SlashWasActive = false
		a.ensureWorkspaceFilesLoadedFor(pc)
		a.ensureLocalExtensionsLoadedFor(pc)
	case state.TriggerDollar:
		ac.SlashWasActive = false
		a.ensureLocalExtensionsLoadedFor(pc)
	}

	loc := ui.Untrack(c.Locale)
	var sessionsSig, touchedSig uint64
	var nowMin int64
	if trig.Kind == state.TriggerAt {
		sessionsSig, touchedSig = a.computeAtAutocompleteSigs(pc)
		nowMin = c.Now().Unix() / 60
	}
	cacheKey := state.AcItemsCacheKey{
		Trig:          trig,
		FileCacheGen:  ac.FileCacheGen,
		ExtCacheGen:   ac.ExtCacheGen,
		Locale:        loc,
		CurrentID:     pc.sid(),
		SessionsSig:   sessionsSig,
		TouchedSig:    touchedSig,
		MCPPromptsSig: a.mcpPromptsSignature(trig.Kind),
		NowMin:        nowMin,
		FilesLen:      len(ac.Files),
		CommandsLen:   len(ac.Commands),
		SkillsLen:     len(ac.Skills),
	}
	var items []state.AcItem
	hasDynamicPlugins := (trig.Kind == state.TriggerSlash && a.host.EngineSlashCommands != nil) ||
		(a.RT != nil && a.RT.Plugins != nil &&
			((trig.Kind == state.TriggerAt && len(a.RT.Plugins.MentionContributors()) > 0) ||
				((trig.Kind == state.TriggerSlash || trig.Kind == state.TriggerDollar) && len(a.RT.Plugins.CommandContributors()) > 0)))
	if !hasDynamicPlugins && ac.CachedItemsValid && ac.CachedItemsKey == cacheKey {
		items = ac.Items
	} else {
		items = a.buildAutocompleteItemsFor(pc, locales.In(loc), trig, c.Now())
		ac.CachedItemsKey = cacheKey
		ac.CachedItemsValid = true
	}
	trigKey := fmt.Sprintf("%d:%d:%s", trig.Kind, trig.StartRune, trig.Query)
	if ac.LastTriggerKey != trigKey {
		ac.LastTriggerKey = trigKey
		ac.Active = 0
		ac.EnsureScroll().ScrollTo(0, 0)
	}
	ac.Trigger = trig
	ac.Items = items
	if trig.Kind == state.TriggerSlash && len(items) == 0 {
		ac.Open = false
		ac.Active = 0
		return changed()
	}
	if len(items) == 0 {
		ac.Active = 0
	} else if ac.Active >= len(items) {
		ac.Active = len(items) - 1
	} else if ac.Active < 0 {
		ac.Active = 0
	}
	ac.Open = true
	a.SetAnchorPane(pc.cp)
	return changed()
}

func (a *view) buildAutocompleteItemsFor(pc paneComposer, m locales.Messages, trig state.ComposerTrigger, now time.Time) []state.AcItem {
	ac, q := pc.ac, trig.Query
	isSub, isSide := a.composerSessionRole(pc)
	switch trig.Kind {
	case state.TriggerSlash:
		if isSub && !isSide {
			return nil
		}
		ranked := commands.RankEntries(a.slashCommandEntriesFor(pc.sid(), m, ac.Commands), q)
		out := make([]state.AcItem, 0, len(ranked))
		for _, entry := range ranked {
			if isSide && isSidechatBlockedSlashCommand(entry.Name, entry.Action) {
				continue
			}
			switch entry.Action {
			case commands.ActionClear:
				out = append(out, state.AcItem{Id: "cmd-clear", GroupKey: "builtin", Group: m.AcGroupCommands(), Kind: state.AcKindClear, Title: "/clear", Subtitle: entry.Description, Badge: m.AcBadgeBuiltin(), Insert: "/clear", CommandName: entry.Name, Icon: icons.Eraser})
			case commands.ActionManage:
				out = append(out, state.AcItem{Id: "cmd-commands", GroupKey: "builtin", Group: m.AcGroupCommands(), Kind: state.AcKindManage, Title: "/commands", Subtitle: entry.Description, Badge: m.AcBadgeBuiltin(), Insert: "/commands", CommandName: entry.Name, Icon: icons.SquareTerminal})
			case commands.ActionCompact:
				out = append(out, state.AcItem{Id: "cmd-compact", GroupKey: "builtin", Group: m.AcGroupCommands(), Kind: state.AcKindCommand, Title: "/compact", Subtitle: entry.Description, Badge: m.AcBadgeBuiltin(), Insert: "/compact", CommandName: entry.Name, Icon: icons.Minimize2})
			case commands.ActionPlan:
				out = append(out, state.AcItem{Id: "cmd-plan", GroupKey: "builtin", Group: m.AcGroupCommands(), Kind: state.AcKindCommand, Title: "/plan", Subtitle: entry.Description, Badge: m.AcBadgeBuiltin(), Insert: "/plan", CommandName: entry.Name, Icon: icons.FileText})
			default:
				subtitle := entry.Description
				if entry.ArgumentHint != "" {
					if subtitle != "" {
						subtitle = entry.ArgumentHint + " · " + subtitle
					} else {
						subtitle = entry.ArgumentHint
					}
				} else if subtitle == "" {
					subtitle = m.AcCommandDesc(entry.Source)
				}
				cmdPath := ""
				if entry.Disk != nil {
					cmdPath = entry.Disk.Path
				}
				out = append(out, state.AcItem{Id: "cmd-" + entry.Name, GroupKey: "custom", Group: m.CmdGroupCustom(), Kind: state.AcKindCommand, Title: "/" + entry.Name, Subtitle: subtitle, Badge: entry.Source, Insert: "/" + entry.Name, CommandName: entry.Name, CommandPath: cmdPath, Icon: icons.SquareTerminal})
			}
		}
		return a.appendMCPPromptAcItems(out, q)

	case state.TriggerDollar:
		if isSub && !isSide {
			return nil
		}
		var out []state.AcItem
		for _, sk := range ac.Skills {
			sourceLabel, desc := acSourceLabel(m, sk.SourceKind), sk.Description
			if desc == "" {
				desc = m.AcSkillDesc(sourceLabel)
			}
			if _, ok := acMatchScore(q, sk.Name); !ok {
				if _, ok2 := acMatchScore(q, desc); !ok2 {
					continue
				}
			}
			out = append(out, state.AcItem{Id: "skill-" + sk.Name, GroupKey: "skills", Group: m.AcGroupSkills(), Kind: state.AcKindSkill, Title: "$" + sk.Name, Subtitle: desc, Badge: sourceLabel, Insert: "$" + sk.Name, SkillPath: sk.Path, Icon: icons.Sparkles})
		}
		return a.appendPluginDollarCommandItems(out, m, q)

	case state.TriggerAt:
		type scoredFile struct{ idx, score int }
		fileHits := make([]scoredFile, 0, min(len(ac.Files), 64))
		view := a.ViewForPane(pc.cp)
		for idx, f := range ac.Files {
			sc, ok := acMatchScore(q, f.Rel)
			if !ok {
				continue
			}
			if view != nil && view.TouchedFiles[f.Abs] {
				sc += 40
			}
			if !f.IsDir {
				sc += 5
			}
			fileHits = append(fileHits, scoredFile{idx, sc})
		}
		sort.SliceStable(fileHits, func(i, j int) bool {
			if fileHits[i].score != fileHits[j].score {
				return fileHits[i].score > fileHits[j].score
			}
			return ac.Files[fileHits[i].idx].Rel < ac.Files[fileHits[j].idx].Rel
		})
		limit := min(len(fileHits), 28)
		out := a.appendPluginMentionItems(pc, m, q, make([]state.AcItem, 0, limit+10))
		groupLabel := m.AcGroupFilesDirs()
		for i := 0; i < limit; i++ {
			f := ac.Files[fileHits[i].idx]
			kind, base := state.AcKindFile, filepath.Base(f.Rel)
			icon, insert := kit.FileIconForName(base), "@"+f.Rel
			if f.IsDir {
				kind, icon, insert = state.AcKindDir, icons.Folder, "@"+f.Rel+"/"
			}
			dirPart := filepath.Dir(f.Rel)
			if dirPart == "." {
				dirPart = ""
			}
			out = append(out, state.AcItem{Id: "file-" + f.Rel, GroupKey: "files", Group: groupLabel, Kind: kind, Title: base, Subtitle: dirPart, Insert: insert, Icon: icon})
		}
		sessCount := 0
		sid := pc.sid()
		for _, s := range a.Sessions {
			if s.Archived || s.ID == sid {
				continue
			}
			title := s.Title
			if title == "" {
				title = m.TrayNewSessionFallback()
			}
			if q != "" {
				if _, ok := acMatchScore(q, title); !ok {
					if _, ok2 := acMatchScore(q, "session:"+s.ID); !ok2 {
						continue
					}
				}
			}
			out = append(out, state.AcItem{Id: "sess-" + s.ID, GroupKey: "history", Group: m.AcGroupHistory(), Kind: state.AcKindSession, Title: title, Subtitle: kit.SessionAgeIfValid(m, s.UpdatedAt, now), Badge: m.CmdKGroupSession(), Insert: "@session:" + s.ID, SessionID: s.ID, Icon: icons.MessagesSquare})
			sessCount++
			if sessCount >= 8 {
				break
			}
		}
		lq := strings.ToLower(q)
		if q == "" || strings.Contains("浏览本机文件browse local files file", lq) || strings.Contains(strings.ToLower(m.AcBrowseFilesTitle()), lq) {
			out = append(out, state.AcItem{Id: "pick-local-file", GroupKey: "action", Group: m.CmdKGroupAction(), Kind: state.AcKindPickFile, Title: m.AcBrowseFilesTitle(), Subtitle: m.AcBrowseFilesSubtitle(), Icon: icons.Paperclip})
		}
		out = appendAtCompactItem(out, m, q)
		return a.appendAtSkillAcItems(ac, out, m, q)
	}
	return nil
}

func (a *view) applyPendingDraftAndQuotes(loc string, pc paneComposer, cardW float32, p theme.Palette, isPopout, userTyped bool, chips []richinput.InlineChip) {
	availW, fontSize, lineH := a.composerChipMetrics(cardW)
	if pc.draft.PendingDraft != "" || pc.draft.PendingDraftSet {
		appliedDraft, fromPeer := pc.draft.PendingDraft, pc.draft.PendingDraftFromPopout
		if isPopout {
			fromPeer = pc.draft.PendingDraftFromMain
		}
		pc.draft.PendingDraft, pc.draft.PendingDraftSet, pc.draft.PendingDraftFromPopout, pc.draft.PendingDraftFromMain = "", false, false, false
		if fromPeer && userTyped {
			a.syncDraftCrossWindow(pc)
		} else {
			pc.draft.ComposerField.ReplaceMarkdownWithChips(appliedDraft, &pc.draft.Input, chips, availW, fontSize, lineH)
			syncInsertedChipSetFor(pc.draft)
			if !fromPeer {
				a.syncDraftCrossWindow(pc)
			}
		}
	} else if userTyped {
		a.syncDraftCrossWindow(pc)
	}
	_ = a.materializePendingQuotesFor(pc, cardW) || (!userTyped && a.pruneRemovedQuoteChipsFor(pc, cardW, locales.In(loc), p))
	if pc.ac.PendingCursor >= 0 {
		pc.draft.ComposerField.SetCaret(pc.ac.PendingCursor)
		pc.ac.PendingCursor = -1
	} else if pc.draft.PendingFocusEnd {
		pc.draft.ComposerField.SetCaretEnd()
		pc.draft.PendingFocusEnd = false
	}
}

// clearComposerTextOnly 仅清空当前激活窗格输入文本、历史游标与补全浮层，保留当前已挂接的附件与引文。
func (a *view) clearComposerTextOnly(setText func(string)) {
	pc := a.composerBinding(a.ActivePane())
	if setText != nil {
		setText("")
	} else {
		pc.draft.PendingDraft, pc.draft.PendingDraftSet = "", true
	}
	pc.draft.Input, pc.ac.Open, pc.ac.Items, pc.ac.SlashWasActive = "", false, nil, false
	*pc.histCursor, pc.draft.InputHistoryBackup = -1, ""
	draftKey := a.CurrentID
	if draftKey == "" {
		draftKey = "blank:" + a.Prefs.SelectedProjectID
	}
	if len(pc.draft.Attachments) > 0 || len(pc.draft.Quotes) > 0 {
		if a.Drafts == nil {
			a.Drafts = map[string]state.SessionDraft{}
		}
		draft := state.SessionDraft{Attachments: append([]state.PendingAttachment(nil), pc.draft.Attachments...), Quotes: append([]state.DraftQuote(nil), pc.draft.Quotes...)}
		a.Drafts[draftKey] = draft
		a.SessionUIEntryFor(draftKey).Draft = draft
	} else {
		delete(a.Drafts, draftKey)
		if entry := a.Composer.SessionUIStore[draftKey]; entry != nil {
			entry.Draft = state.SessionDraft{}
		}
	}
	if a.CurrentID != "" && a.host.PushDraftToSessionWindow != nil {
		a.host.PushDraftToSessionWindow(a.CurrentID, "")
	}
	a.Signals.Notify(kit.DomainComposer, kit.DomainOverlays)
}

func (a *view) clearComposerDraft(setText func(string)) {
	pc := a.composerBinding(a.ActivePane())
	pc.draft.Attachments, pc.draft.Quotes, pc.draft.QuotePreviewID = nil, nil, ""
	pc.draft.AttachmentChips.Reset()
	pc.draft.QuoteChips.Reset()
	a.clearComposerTextOnly(setText)
}

// activeFollowupSuggestionFor 提取当前顶层会话末条已完成且非工具调用助手回复的 :followup[…] 幽灵建议。
func (a *view) activeFollowupSuggestionFor(view *state.SessionView, pc *paneComposer, running bool) string {
	if pc == nil || view == nil || running || pc.cp == nil || pc.cp.IsChild() || !a.IsNativeUIPluginEnabled() || pc.draft.Input != "" || len(pc.draft.Attachments) > 0 || len(pc.draft.Quotes) > 0 || len(view.Messages) == 0 {
		return ""
	}
	if sid := pc.sid(); sid != "" {
		if sum, ok := a.FindSession(sid); ok && (sum.IsSubsession() || sum.IsChild()) {
			return ""
		}
	}
	last := view.Messages[len(view.Messages)-1]
	if last == nil || last.Mine || !last.Done || last.Stopped || last.Failed != "" || len(last.ToolCalls) > 0 {
		return ""
	}
	_, sug, ok := nativeui.ExtractFollowup(last.Text)
	if !ok {
		return ""
	}
	return sug
}
