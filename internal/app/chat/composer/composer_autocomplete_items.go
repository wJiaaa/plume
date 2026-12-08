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
	"plume/internal/ui/tokens/icons"
)

func (a *view) syncComposerAutocompleteFor(c *ui.Context, pc paneComposer) {
	ac := pc.ac
	if !pc.inputHandle.Focused(c) {
		// 点击补全弹层条目时指针按下会让输入框先失焦；保留已打开的弹层让本次 OnClick 完成，
		// 点击弹层与输入框外部时由 Popover 自身的 PressedOutside 关闭。
		if !ac.Open {
			ac.Items = nil
			ac.SlashWasActive = false
		}
		return
	}
	anchor, caret := pc.draft.ComposerField.Selection()
	if anchor != caret {
		ac.Open = false
		ac.Items = nil
		ac.SlashWasActive = false
		return
	}
	if pc.draft.ComposerField.CaretInCode() {
		clearAutocompleteState(ac)
		return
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
		clearAutocompleteState(ac)
		return
	}
	if ac.Dismissed == trig {
		ac.Open = false
		ac.SlashWasActive = false
		return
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
		Locale:        c.Locale(),
		CurrentID:     pc.sid,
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
		items = a.buildAutocompleteItemsFor(pc, locales.In(c.Locale()), trig, c.Now())
		ac.CachedItemsKey = cacheKey
		ac.CachedItemsValid = true
	}
	trigKey := fmt.Sprintf("%d:%d:%s", trig.Kind, trig.StartRune, trig.Query)
	if ac.LastTriggerKey != trigKey {
		ac.LastTriggerKey = trigKey
		ac.Active = 0
		ac.Scroll = ui.ScrollState{}
	}
	ac.Trigger = trig
	ac.Items = items
	if trig.Kind == state.TriggerSlash && len(items) == 0 {
		ac.Open = false
		ac.Active = 0
		return
	}
	if len(items) == 0 {
		ac.Active = 0
	} else {
		ac.Active = min(max(ac.Active, 0), len(items)-1)
	}
	ac.Open = true
	a.SetAnchorPane(pc.cp)
}

func (a *view) buildAutocompleteItemsFor(pc paneComposer, m locales.Messages, trig state.ComposerTrigger, now time.Time) []state.AcItem {
	ac, q := pc.ac, trig.Query
	isSub, isSide := a.composerSessionRole(pc)
	switch trig.Kind {
	case state.TriggerSlash:
		if isSub && !isSide {
			return nil
		}
		all := a.slashCommandEntriesFor(pc.sid, m, ac.Commands)
		ranked := commands.RankEntries(all, q)
		out := make([]state.AcItem, 0, len(ranked))
		for _, entry := range ranked {
			if isSide && isSidechatBlockedSlashCommand(entry.Name, entry.Action) {
				continue
			}
			switch entry.Action {
			case commands.ActionClear, commands.ActionManage, commands.ActionCompact, commands.ActionPlan:
				kind, ic := state.AcKindCommand, icons.ListChecks
				switch entry.Action {
				case commands.ActionClear:
					kind, ic = state.AcKindClear, icons.Eraser
				case commands.ActionManage:
					kind, ic = state.AcKindManage, icons.Settings2
				case commands.ActionCompact:
					ic = icons.Minimize2
				}
				out = append(out, state.AcItem{
					Id:          "cmd-" + entry.Name,
					GroupKey:    "builtin",
					Group:       m.AcGroupCommands(),
					Kind:        kind,
					Title:       "/" + entry.Name,
					ArgHint:     entry.ArgumentHint,
					Subtitle:    entry.Description,
					Insert:      "/" + entry.Name,
					CommandName: entry.Name,
					Icon:        ic,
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
				out = append(out, state.AcItem{
					Id:          "cmd-" + entry.Name,
					GroupKey:    "custom",
					Group:       m.CmdGroupCustom(),
					Kind:        state.AcKindCommand,
					Title:       "/" + entry.Name,
					ArgHint:     entry.ArgumentHint,
					Subtitle:    subtitle,
					Badge:       entry.Source,
					Insert:      "/" + entry.Name,
					CommandName: entry.Name,
					CommandPath: cmdPath,
					Icon:        ic,
				})
			}
		}
		return a.appendMCPPromptAcItems(out, q)

	case state.TriggerDollar:
		if isSub && !isSide {
			return nil
		}
		var out []state.AcItem
		for _, sk := range ac.Skills {
			sourceLabel := acSourceLabel(m, sk.SourceKind)
			desc := sk.Description
			if desc == "" {
				desc = m.AcSkillDesc(sourceLabel)
			}
			if _, ok := acMatchScore(q, sk.Name); !ok {
				if _, ok2 := acMatchScore(q, desc); !ok2 {
					continue
				}
			}
			out = append(out, state.AcItem{
				Id:        "skill-" + sk.Name,
				GroupKey:  "skills",
				Group:     m.AcGroupSkills(),
				Kind:      state.AcKindSkill,
				Title:     "$" + sk.Name,
				Subtitle:  desc,
				Badge:     sourceLabel,
				Insert:    "$" + sk.Name,
				SkillPath: sk.Path,
				Icon:      icons.Sparkles,
			})
		}
		return a.appendPluginDollarCommandItems(out, m, q)

	case state.TriggerAt:
		type scoredFile struct {
			idx   int
			score int
		}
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
			fileHits = append(fileHits, scoredFile{idx: idx, score: sc})
		}
		sort.SliceStable(fileHits, func(i, j int) bool {
			if fileHits[i].score != fileHits[j].score {
				return fileHits[i].score > fileHits[j].score
			}
			return ac.Files[fileHits[i].idx].Rel < ac.Files[fileHits[j].idx].Rel
		})
		limit := min(len(fileHits), 28)
		out := make([]state.AcItem, 0, limit+10)
		out = a.appendPluginMentionItems(pc, m, q, out)
		groupLabel := m.AcGroupFilesDirs()
		for i := 0; i < limit; i++ {
			f := ac.Files[fileHits[i].idx]
			kind := state.AcKindFile
			base := filepath.Base(f.Rel)
			icon := kit.FileIconForName(base)
			insert := "@" + f.Rel
			if f.IsDir {
				kind = state.AcKindDir
				icon = icons.Folder
				insert = "@" + f.Rel + "/"
			}
			dirPart := filepath.Dir(f.Rel)
			if dirPart == "." {
				dirPart = ""
			}
			out = append(out, state.AcItem{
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

		// 历史会话引用（排除归档与当前窗格会话）。
		sessCount := 0
		for _, s := range a.Sessions {
			if s.Archived || s.ID == pc.sid {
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
			out = append(out, state.AcItem{
				Id:        "sess-" + s.ID,
				GroupKey:  "history",
				Group:     m.AcGroupHistory(),
				Kind:      state.AcKindSession,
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
			out = append(out, state.AcItem{
				Id:       "pick-local-file",
				GroupKey: "action",
				Group:    m.CmdKGroupAction(),
				Kind:     state.AcKindPickFile,
				Title:    m.AcBrowseFilesTitle(),
				Subtitle: m.AcBrowseFilesSubtitle(),
				Icon:     icons.Paperclip,
			})
		}
		out = appendAtCompactItem(out, m, q)
		out = a.appendAtSkillAcItems(ac, out, m, q)
		return out
	}
	return nil
}

func clearAutocompleteState(ac *state.ComposerAutocompleteState) {
	ac.Open = false
	ac.Items = nil
	ac.SlashWasActive = false
	ac.Dismissed = state.ComposerTrigger{}
	ac.LastTriggerKey = ""
	ac.CachedItemsValid = false
}

// isSidechatBlockedSlashCommand 侧边聊天保留大部分 / 与 $ 能力，但屏蔽 /clear、/btw、/plan。
func isSidechatBlockedSlashCommand(name string, action commands.BuiltinAction) bool {
	if action == commands.ActionClear || action == commands.ActionPlan {
		return true
	}
	n := strings.ToLower(strings.TrimSpace(name))
	return n == "clear" || n == "btw" || n == "plan"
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
		Id:          "at-compact",
		GroupKey:    "action",
		Group:       m.CmdKGroupAction(),
		Kind:        state.AcKindCommand,
		Title:       "@compact",
		Subtitle:    "压缩当前会话上下文",
		Badge:       m.AcBadgeBuiltin(),
		Insert:      "@compact",
		CommandName: "compact",
		Icon:        icons.Minimize2,
	})
}
