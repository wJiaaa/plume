// composer_autocomplete_items.go 同步自动补全弹出状态并组装排序后的候选项列表。
package composer

import (
	"fmt"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/chat/composer/mentions"
	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/pane"
	"plume/internal/core/agent/workflow"
	"plume/internal/core/commands"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
)

func acItemEqual(a, b pane.AcItem) bool {
	return a.Id == b.Id &&
		a.GroupKey == b.GroupKey &&
		a.Group == b.Group &&
		a.Kind == b.Kind &&
		a.Title == b.Title &&
		a.ArgHint == b.ArgHint &&
		a.Subtitle == b.Subtitle &&
		a.Badge == b.Badge &&
		a.Insert == b.Insert &&
		a.CommandName == b.CommandName &&
		a.SessionID == b.SessionID &&
		a.CommandPath == b.CommandPath &&
		a.SkillPath == b.SkillPath &&
		a.Icon == b.Icon &&
		a.AvatarKey == b.AvatarKey &&
		(a.RenderAvatar == nil) == (b.RenderAvatar == nil)
}

func (a *view) syncComposerAutocompleteFor(pc paneComposer) bool {
	c := ui.Current()
	ac := pc.ac
	prevOpen, prevTrig, prevActive := ac.Open, ac.Trigger, ac.Active
	prevItems := ac.Items
	changed := func() bool {
		return ac.Open != prevOpen || ac.Trigger != prevTrig || ac.Active != prevActive || !slices.EqualFunc(prevItems, ac.Items, acItemEqual)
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
		clearAutocompleteState(ac)
		return changed()
	}
	plain := pc.draft.ComposerField.PlainText()
	totalRunes := utf8.RuneCountInString(plain)
	cursor := caret
	if cursor < 0 || cursor > totalRunes {
		cursor = totalRunes
	}
	effPlain, effCursor := effectiveAutocompleteInput(plain, cursor, pc.draft.ComposerField.PreeditText())
	var trig pane.ComposerTrigger
	if ac.CachedTrigValid && ac.CachedTrigInput == effPlain && ac.CachedTrigCursor == effCursor {
		trig = ac.CachedTrig
	} else {
		trig = ParseComposerTrigger(effPlain, effCursor)
		ac.CachedTrigValid = true
		ac.CachedTrigInput = effPlain
		ac.CachedTrigCursor = effCursor
		ac.CachedTrig = trig
	}
	if trig.Kind == pane.TriggerSlash && !pc.draft.ComposerField.CaretInPlainFirstPara() {
		trig = pane.ComposerTrigger{}
	}
	if isSub, isSide := a.composerSessionRole(pc); isSub && !isSide && (trig.Kind == pane.TriggerSlash || trig.Kind == pane.TriggerDollar) {
		trig = pane.ComposerTrigger{}
	}
	if trig.Kind == pane.TriggerNone {
		clearAutocompleteState(ac)
		return changed()
	}
	if ac.Dismissed == trig {
		ac.Open = false
		ac.SlashWasActive = false
		return changed()
	}
	ac.Dismissed = pane.ComposerTrigger{}

	switch trig.Kind {
	case pane.TriggerSlash:
		if !ac.SlashWasActive {
			ac.SlashWasActive = true
			a.refreshLocalExtensionsFor(pc, true)
		} else {
			a.ensureLocalExtensionsLoadedFor(pc)
		}
	case pane.TriggerAt:
		ac.SlashWasActive = false
		a.ensureWorkspaceFilesLoadedFor(pc)
		a.ensureLocalExtensionsLoadedFor(pc)
	case pane.TriggerDollar:
		ac.SlashWasActive = false
		a.ensureLocalExtensionsLoadedFor(pc)
	}

	loc := ui.Untrack(c.Locale)
	var sessionsSig, touchedSig uint64
	var nowMin int64
	if trig.Kind == pane.TriggerAt {
		sessionsSig, touchedSig = a.computeAtAutocompleteSigs(pc)
		nowMin = c.Now().Unix() / 60
	}
	cacheKey := pane.AcItemsCacheKey{
		Trig:          trig,
		FileCacheGen:  ac.FileCacheGen,
		ExtCacheGen:   ac.ExtCacheGen,
		Locale:        loc,
		CurrentID:     pc.sid(),
		CWD:           pc.cwd(),
		SessionsSig:   sessionsSig,
		TouchedSig:    touchedSig,
		MCPPromptsSig: a.mcpPromptsSignature(trig.Kind),
		NowMin:        nowMin,
		FilesLen:      len(ac.Files),
		CommandsLen:   len(ac.Commands),
		SkillsLen:     len(ac.Skills),
	}
	var items []pane.AcItem
	// MentionAggregator 的原生子智能体角色与外部版本号均已纳入 cacheKey（CWD + SessionsSig），
	// 仅在真实存在外部插件 @ 提及提供者时才绕过帧间缓存，避免空插件常态下每帧重排全部工作区文件。
	hasMentions := a.host.HasMentionProviders != nil && a.host.HasMentionProviders()
	if !hasMentions && a.host.HasMentionProviders == nil && a.host.MentionItems != nil {
		hasMentions = true
	}
	hasCommands := a.host.HasCommandProviders != nil && a.host.HasCommandProviders()
	if !hasCommands && a.host.HasCommandProviders == nil && (a.host.SlashCommands != nil || a.host.DollarCommands != nil) {
		hasCommands = true
	}
	hasDynamicPlugins := (trig.Kind == pane.TriggerSlash && a.host.EngineSlashCommands != nil) ||
		(trig.Kind == pane.TriggerAt && hasMentions) ||
		((trig.Kind == pane.TriggerSlash || trig.Kind == pane.TriggerDollar) && hasCommands)
	if !hasDynamicPlugins && ac.CachedItemsValid && ac.CachedItemsKey == cacheKey {
		items = ac.Items
	} else {
		items = a.buildAutocompleteItemsWithSigFor(pc, locales.In(loc), trig, c.Now(), touchedSig, trig.Kind == pane.TriggerAt)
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
	if trig.Kind == pane.TriggerSlash && len(items) == 0 {
		ac.Open = false
		ac.Active = 0
		return changed()
	}
	if len(items) == 0 {
		ac.Active = 0
	} else {
		ac.Active = min(max(ac.Active, 0), len(items)-1)
	}
	ac.Open = true
	win := a.app.WindowForPane(pc.cp)
	win.SetAnchorPane(pc.cp)
	return changed()
}

func (a *view) buildAutocompleteItemsFor(pc paneComposer, m locales.Messages, trig pane.ComposerTrigger, now time.Time) []pane.AcItem {
	return a.buildAutocompleteItemsWithSigFor(pc, m, trig, now, 0, false)
}

func (a *view) atFileAcItemsFor(pc paneComposer, m locales.Messages, q string, qm acQueryMatcher, touchedSig uint64, hasTouchedSig bool) []pane.AcItem {
	ac := pc.ac
	if len(ac.Files) == 0 {
		return nil
	}
	groupLabel := m.AcGroupFilesDirs()
	sv := a.app.ViewForPane(pc.cp)
	if pc.fileCache != nil {
		if !hasTouchedSig && sv != nil {
			for p := range sv.TouchedFiles {
				touchedSig ^= kit.FnvMixString(14695981039346656037, p)
			}
		}
		lowerFiles := pc.fileCache.ensureLowerIndex(ac.FileCacheGen, ac.Files)
		itemsKey := acFileItemsKey{
			fileCacheGen: ac.FileCacheGen,
			query:        q,
			touchedSig:   touchedSig,
			groupLabel:   groupLabel,
		}
		if pc.fileCache.itemsValid && ac.FileCacheGen > 0 && pc.fileCache.itemsKey == itemsKey {
			return pc.fileCache.items
		}
		built := scoreAndBuildAtFileItems(ac.Files, lowerFiles, qm, sv, groupLabel)
		if ac.FileCacheGen > 0 {
			pc.fileCache.itemsValid = true
			pc.fileCache.itemsKey = itemsKey
			pc.fileCache.items = built
		} else {
			pc.fileCache.itemsValid = false
			pc.fileCache.items = nil
		}
		return built
	}
	return scoreAndBuildAtFileItems(ac.Files, nil, qm, sv, groupLabel)
}

func scoreAndBuildAtFileItems(
	files []pane.AcFileEntry,
	lowerFiles []acLowerFileEntry,
	qm acQueryMatcher,
	sv *state.SessionView,
	groupLabel string,
) []pane.AcItem {
	type scoredFile struct{ idx, score int }
	fileHits := make([]scoredFile, 0, min(len(files), 64))
	for idx, f := range files {
		var sc int
		var ok bool
		if lowerFiles != nil {
			sc, ok = acMatchScorePrepped(qm, lowerFiles[idx].relLower, lowerFiles[idx].baseLower)
		} else {
			sc, ok = acMatchScoreTarget(qm, f.Rel)
		}
		if !ok {
			continue
		}
		if sv != nil && sv.TouchedFiles[f.Abs] {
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
		return files[fileHits[i].idx].Rel < files[fileHits[j].idx].Rel
	})
	limit := min(len(fileHits), 28)
	items := make([]pane.AcItem, 0, limit)
	for i := 0; i < limit; i++ {
		f := files[fileHits[i].idx]
		kind, base := pane.AcKindFile, filepath.Base(f.Rel)
		icon, insert := kit.FileIconForName(base), "@"+f.Rel
		if f.IsDir {
			kind, icon, insert = pane.AcKindDir, icons.Folder, "@"+f.Rel+"/"
		}
		dirPart := filepath.Dir(f.Rel)
		if dirPart == "." {
			dirPart = ""
		}
		items = append(items, pane.AcItem{
			Id:       "file-" + f.Rel,
			GroupKey: "files",
			Group:    groupLabel,
			Kind:     kind,
			Title:    base,
			Subtitle: dirPart,
			Insert:   insert,
			Icon:     icon,
		})
	}
	return items
}

func (a *view) buildAutocompleteItemsWithSigFor(
	pc paneComposer,
	m locales.Messages,
	trig pane.ComposerTrigger,
	now time.Time,
	touchedSig uint64,
	hasTouchedSig bool,
) []pane.AcItem {
	ac, q := pc.ac, trig.Query
	qm := prepAcQuery(q)
	isSub, isSide := a.composerSessionRole(pc)
	switch trig.Kind {
	case pane.TriggerSlash:
		if isSub && !isSide {
			return nil
		}
		ranked := commands.RankEntries(a.slashCommandEntriesFor(pc.sid(), m, ac.Commands), q)
		out := make([]pane.AcItem, 0, len(ranked))
		for _, entry := range ranked {
			if isSide && isSidechatBlockedSlashCommand(entry.Name, entry.Action) {
				continue
			}
			switch entry.Action {
			case commands.ActionClear, commands.ActionManage, commands.ActionCompact, commands.ActionPlan:
				kind, ic := pane.AcKindCommand, icons.ListChecks
				switch entry.Action {
				case commands.ActionClear:
					kind, ic = pane.AcKindClear, icons.Eraser
				case commands.ActionManage:
					kind, ic = pane.AcKindManage, icons.Settings2
				case commands.ActionCompact:
					ic = icons.Minimize2
				}
				out = append(out, pane.AcItem{
					Id: "cmd-" + entry.Name, GroupKey: "builtin", Group: m.AcGroupCommands(),
					Kind: kind, Title: "/" + entry.Name, ArgHint: entry.ArgumentHint,
					Subtitle: entry.Description, Insert: "/" + entry.Name, CommandName: entry.Name, Icon: ic,
				})
			default:
				subtitle := entry.Description
				if subtitle == "" && entry.ArgumentHint == "" {
					subtitle = m.AcCommandDesc(entry.Source)
				}
				cmdPath := ""
				if entry.Disk != nil {
					cmdPath = entry.Disk.Path
				}
				ic := icons.Terminal
				switch strings.ToLower(entry.Name) {
				case "btw":
					ic = icons.MessagesSquare
				case "review":
					ic = icons.FileSearch
				}
				out = append(out, pane.AcItem{
					Id: "cmd-" + entry.Name, GroupKey: "custom", Group: m.CmdGroupCustom(),
					Kind: pane.AcKindCommand, Title: "/" + entry.Name, ArgHint: entry.ArgumentHint,
					Subtitle: subtitle, Badge: entry.Source, Insert: "/" + entry.Name,
					CommandName: entry.Name, CommandPath: cmdPath, Icon: ic,
				})
			}
		}
		return a.appendMCPPromptAcItems(out, q)

	case pane.TriggerDollar:
		if isSub && !isSide {
			return nil
		}
		scored := make([]scoredAcItem, 0, len(ac.Skills))
		for _, sk := range ac.Skills {
			item := newSkillAcItem("skill-", sk, m)
			if rank, ok := acSkillMatchRank(qm, sk.Name, item.Subtitle); ok {
				scored = append(scored, scoredAcItem{item: item, rank: rank})
			}
		}
		scored = a.appendPluginDollarCommandItemsScored(scored, m, qm)
		return rankScoredAcItems(scored, qm.lower != "")

	case pane.TriggerAt:
		fileItems := a.atFileAcItemsFor(pc, m, q, qm, touchedSig, hasTouchedSig)
		out := a.mergeAtMentionItems(pc, m, q, fileItems)
		sessCount := 0
		sid := pc.sid()
		for _, s := range a.app.Sessions {
			if s.Archived || s.ID == sid || s.SessionKind() != session.SessionKindTop {
				continue
			}
			title := s.Title
			if title == "" {
				title = m.TrayNewSessionFallback()
			}
			if qm.lower != "" {
				if _, ok := acMatchScoreTarget(qm, title); !ok {
					if _, ok2 := acMatchScoreTarget(qm, "session:"+s.ID); !ok2 {
						continue
					}
				}
			}
			out = append(out, pane.AcItem{
				Id:        "sess-" + s.ID,
				GroupKey:  "history",
				Group:     m.AcGroupHistory(),
				Kind:      pane.AcKindSession,
				Title:     title,
				Subtitle:  kit.SessionAgeIfValid(m, s.UpdatedAt, now),
				Badge:     m.CmdKGroupSession(),
				Insert:    "@session:" + s.ID,
				SessionID: s.ID,
				Icon:      icons.MessagesSquare,
			})
			sessCount++
			if sessCount >= 8 {
				break
			}
		}
		lq := strings.ToLower(q)
		if q == "" || strings.Contains("浏览本机文件browse local files file", lq) || strings.Contains(strings.ToLower(m.AcBrowseFilesTitle()), lq) {
			out = append(out, pane.AcItem{
				Id:       "pick-local-file",
				GroupKey: "action",
				Group:    m.CmdKGroupAction(),
				Kind:     pane.AcKindPickFile,
				Title:    m.AcBrowseFilesTitle(),
				Subtitle: m.AcBrowseFilesSubtitle(),
				Icon:     icons.Paperclip,
			})
		}
		if model, ok := a.contextTargetModel(sid); !ok || model.EngineMeta().SupportsCompact() {
			out = appendAtCompactItem(out, m, q)
		}
		return a.appendAtSkillAcItems(ac, out, m, q)
	}
	return nil
}

func clearAutocompleteState(ac *pane.ComposerAutocompleteState) {
	ac.Open, ac.Items, ac.SlashWasActive = false, nil, false
	ac.Dismissed, ac.LastTriggerKey, ac.CachedItemsValid = pane.ComposerTrigger{}, "", false
}

// clearPaneTextOnly 清空指定窗格输入文本、历史游标与补全浮层，同步草稿池与独立会话窗，保留附件与引文。
func (a *view) clearPaneTextOnly(pc paneComposer, setText func(string)) {
	pc.cp.EnsureComposer().ClearText(setText)
	a.app.SavePaneDraft(pc.cp)
	a.syncDraftCrossWindow(pc)
	if ps := a.app.PaneScopeFor(pc.cp); ps != nil {
		ps.SyncTransientComposerPopovers()
	}
}

// clearPaneDraft 清空指定窗格的全部草稿内容并同步清零会话草稿池与独立会话窗。
func (a *view) clearPaneDraft(pc paneComposer, setText func(string)) {
	pc.draft.ClearMedia()
	a.clearPaneTextOnly(pc, setText)
}

// clearComposerTextOnly 仅清空当前激活窗格输入文本、历史游标与补全浮层，保留当前已挂接的附件与引文。
func (a *view) clearComposerTextOnly(setText func(string)) {
	a.clearPaneTextOnly(a.composerBinding(a.app.ActivePane()), setText)
}

func (a *view) clearComposerDraft(setText func(string)) {
	a.clearPaneDraft(a.composerBinding(a.app.ActivePane()), setText)
}

// activeFollowupSuggestionFor 提取当前顶层会话末条已完成且非工具调用助手回复的 :followup[…] 幽灵建议。
func (a *view) activeFollowupSuggestionFor(view *state.SessionView, pc *paneComposer, running bool) string {
	if pc == nil || view == nil || running || pc.cp == nil || pc.cp.IsChild() {
		return ""
	}
	if !a.app.NativeUIEnabled() || len(view.Messages) == 0 {
		return ""
	}
	if pc.draft.Input != "" || len(pc.draft.Attachments) > 0 || len(pc.draft.Quotes) > 0 {
		return ""
	}
	if sid := pc.sid(); sid != "" {
		if sum, ok := a.app.FindSession(sid); ok && sum.IsChild() {
			return ""
		}
	}
	last := view.Messages[len(view.Messages)-1]
	if last == nil || last.Mine || !last.Done || last.Stopped || last.Failed != "" || len(last.ToolCalls) > 0 || last.InteractionCard != nil {
		return ""
	}
	return workflow.ResolveReplyTail(last.Text).Followup
}

// isSidechatBlockedSlashCommand 侧边聊天保留大部分 / 与 $ 能力，但屏蔽 /clear、/plan 与侧聊自身命令。
func isSidechatBlockedSlashCommand(name string, action commands.BuiltinAction) bool {
	if action == commands.ActionClear || action == commands.ActionPlan {
		return true
	}
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "clear", "btw", "side", "sidechat-toggle", "sidechat-new-tab", "plan":
		return true
	}
	return false
}

// appendAtCompactItem 向 @ 自动补全候选追加 @compact 快捷压缩项。
func appendAtCompactItem(out []pane.AcItem, m locales.Messages, q string) []pane.AcItem {
	sub := m.AcCompactSubtitle()
	lq := strings.ToLower(strings.TrimSpace(q))
	if lq != "" {
		if _, ok := acMatchScore(lq, "compact"); !ok && !strings.Contains(strings.ToLower(sub), lq) && !strings.Contains("压缩上下文compact", lq) {
			return out
		}
	}
	return append(out, pane.AcItem{
		Id: "at-compact", GroupKey: "action", Group: m.CmdKGroupAction(), Kind: pane.AcKindCommand,
		Title: "@compact", Subtitle: sub, Badge: m.AcBadgeBuiltin(),
		Insert: "@compact", CommandName: "compact", Icon: icons.Minimize2,
	})
}

type scoredAcItem struct {
	item pane.AcItem
	rank int
}

// acSkillMatchRank 对 $ 技能与插件命令执行 6 档相关性打分（数值越小越靠前）：
// 0 精确名、1 名前缀、2 名称分段前缀（-/:/_）、3 名称包含、4 名称子序列、5 说明连续子串；
// 说明字段仅匹配连续子串，避免长英文描述因散落字母子序列压过真实技能名。
func acSkillMatchRank(qm acQueryMatcher, name, description string) (int, bool) {
	if qm.lower == "" {
		return 0, true
	}
	nameLower := strings.ToLower(name)
	switch {
	case nameLower == qm.lower:
		return 0, true
	case strings.HasPrefix(nameLower, qm.lower):
		return 1, true
	}
	for _, seg := range strings.FieldsFunc(nameLower, func(r rune) bool {
		return r == '-' || r == ':' || r == '_'
	}) {
		if strings.HasPrefix(seg, qm.lower) {
			return 2, true
		}
	}
	if strings.Contains(nameLower, qm.lower) {
		return 3, true
	}
	if _, ok := acMatchScorePrepped(qm, nameLower, nameLower); ok {
		return 4, true
	}
	if strings.Contains(strings.ToLower(description), qm.lower) {
		return 5, true
	}
	return -1, false
}

func rankScoredAcItems(scored []scoredAcItem, hasQuery bool) []pane.AcItem {
	if len(scored) == 0 {
		return nil
	}
	if hasQuery {
		sort.SliceStable(scored, func(i, j int) bool {
			return scored[i].rank < scored[j].rank
		})
	}
	out := make([]pane.AcItem, len(scored))
	for i, sc := range scored {
		out[i] = sc.item
	}
	return out
}

func (a *view) mergeAtMentionItems(pc paneComposer, m locales.Messages, q string, fileItems []pane.AcItem) []pane.AcItem {
	if a.host.MentionAggregator == nil {
		out := a.appendPluginMentionItems(pc, m, q, make([]pane.AcItem, 0, len(fileItems)+10))
		return append(out, fileItems...)
	}
	res := a.host.MentionAggregator.Query(mentions.Query{
		PaneID:    pc.cp.ID,
		SessionID: pc.sid(),
		CWD:       pc.cwd(),
		Query:     q,
		Locale:    locales.ActiveLocale(),
	}, m)
	out := make([]pane.AcItem, 0, len(fileItems)+len(res.Items)+10)
	for _, sec := range res.Sections {
		if sec.Kind == mentions.SectionSubagents {
			out = append(out, sec.Items...)
		}
	}
	out = append(out, fileItems...)
	for _, sec := range res.Sections {
		if sec.Kind != mentions.SectionSubagents {
			out = append(out, sec.Items...)
		}
	}
	return out
}
