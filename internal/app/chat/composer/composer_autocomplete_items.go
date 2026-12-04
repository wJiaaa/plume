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

func (a *view) syncComposerAutocomplete(c *ui.Context) {
	if !a.InputHandle.Focused(c) {
		// 点击补全弹层条目时指针按下会让输入框先失焦；保留已打开的弹层让本次 OnClick 完成，
		// 点击弹层与输入框外部时由 Popover 自身的 PressedOutside 关闭。
		if !a.Ac.Open {
			a.Ac.Items = nil
			a.Ac.SlashWasActive = false
		}
		return
	}
	anchor, caret := a.ComposerField.Selection()
	if anchor != caret {
		a.Ac.Open = false
		a.Ac.Items = nil
		a.Ac.SlashWasActive = false
		return
	}
	if a.ComposerField.CaretInCode() {
		a.Ac.Open = false
		a.Ac.Items = nil
		a.Ac.SlashWasActive = false
		a.Ac.Dismissed = state.ComposerTrigger{}
		a.Ac.LastTriggerKey = ""
		a.Ac.CachedItemsValid = false
		return
	}
	plain := a.ComposerField.PlainText()
	totalRunes := utf8.RuneCountInString(plain)
	cursor := caret
	if cursor < 0 || cursor > totalRunes {
		cursor = totalRunes
	}
	var trig state.ComposerTrigger
	if a.Ac.CachedTrigValid && a.Ac.CachedTrigInput == plain && a.Ac.CachedTrigCursor == cursor {
		trig = a.Ac.CachedTrig
	} else {
		trig = ParseComposerTrigger(plain, cursor)
		a.Ac.CachedTrigValid = true
		a.Ac.CachedTrigInput = plain
		a.Ac.CachedTrigCursor = cursor
		a.Ac.CachedTrig = trig
	}
	if trig.Kind == state.TriggerSlash && !a.ComposerField.CaretInPlainFirstPara() {
		trig = state.ComposerTrigger{}
	}
	if trig.Kind == state.TriggerNone {
		a.Ac.Open = false
		a.Ac.Items = nil
		a.Ac.SlashWasActive = false
		a.Ac.Dismissed = state.ComposerTrigger{}
		a.Ac.LastTriggerKey = ""
		a.Ac.CachedItemsValid = false
		return
	}
	if a.Ac.Dismissed == trig {
		a.Ac.Open = false
		a.Ac.SlashWasActive = false
		return
	}
	a.Ac.Dismissed = state.ComposerTrigger{}

	switch trig.Kind {
	case state.TriggerSlash:
		if !a.Ac.SlashWasActive {
			a.Ac.SlashWasActive = true
			a.refreshLocalExtensions(true)
		} else {
			a.ensureLocalExtensionsLoaded()
		}
	case state.TriggerAt:
		a.Ac.SlashWasActive = false
		a.ensureWorkspaceFilesLoaded()
		a.ensureLocalExtensionsLoaded()
	case state.TriggerDollar:
		a.Ac.SlashWasActive = false
		a.ensureLocalExtensionsLoaded()
	}

	var sessionsSig, touchedSig uint64
	var nowMin int64
	if trig.Kind == state.TriggerAt {
		sessionsSig = 14695981039346656037
		for _, s := range a.Sessions {
			if s.Archived || s.ID == a.CurrentID {
				continue
			}
			sessionsSig = kit.FnvMixString(sessionsSig, s.ID)
			sessionsSig = kit.FnvMixString(sessionsSig, s.Title)
			sessionsSig = kit.FnvMixUint64(sessionsSig, uint64(s.UpdatedAt))
		}
		if view := a.CurrentView(); view != nil {
			for p := range view.TouchedFiles {
				touchedSig ^= kit.FnvMixString(14695981039346656037, p)
			}
		}
		nowMin = c.Now().Unix() / 60
	}
	cacheKey := state.AcItemsCacheKey{
		Trig:          trig,
		FileCacheGen:  a.Ac.FileCacheGen,
		ExtCacheGen:   a.Ac.ExtCacheGen,
		Locale:        c.Locale(),
		CurrentID:     a.CurrentID,
		SessionsSig:   sessionsSig,
		TouchedSig:    touchedSig,
		MCPPromptsSig: a.mcpPromptsSignature(trig.Kind),
		NowMin:        nowMin,
		FilesLen:      len(a.Ac.Files),
		CommandsLen:   len(a.Ac.Commands),
		SkillsLen:     len(a.Ac.Skills),
	}
	var items []state.AcItem
	if a.Ac.CachedItemsValid && a.Ac.CachedItemsKey == cacheKey {
		items = a.Ac.Items
	} else {
		items = a.buildAutocompleteItems(locales.In(c.Locale()), trig, c.Now())
		a.Ac.CachedItemsKey = cacheKey
		a.Ac.CachedItemsValid = true
	}
	trigKey := fmt.Sprintf("%d:%d:%s", trig.Kind, trig.StartRune, trig.Query)
	if a.Ac.LastTriggerKey != trigKey {
		a.Ac.LastTriggerKey = trigKey
		a.Ac.Active = 0
		a.Ac.Scroll = ui.ScrollState{}
	}
	a.Ac.Trigger = trig
	a.Ac.Items = items
	if trig.Kind == state.TriggerSlash && len(items) == 0 {
		a.Ac.Open = false
		a.Ac.Active = 0
		return
	}
	if len(items) == 0 {
		a.Ac.Active = 0
	} else if a.Ac.Active >= len(items) {
		a.Ac.Active = len(items) - 1
	} else if a.Ac.Active < 0 {
		a.Ac.Active = 0
	}
	a.Ac.Open = true
}

func acSourceLabel(m locales.Messages, sourceKind string) string {
	if sourceKind == acSourceProject {
		return m.SidebarSectionProjects()
	}
	return m.AcSourcePersonal()
}

func (a *view) buildAutocompleteItems(m locales.Messages, trig state.ComposerTrigger, now time.Time) []state.AcItem {
	q := trig.Query
	switch trig.Kind {
	case state.TriggerSlash:
		all := kit.SlashCommandEntries(m, a.Ac.Commands)
		ranked := commands.RankEntries(all, q)
		out := make([]state.AcItem, 0, len(ranked))
		for _, entry := range ranked {
			switch entry.Action {
			case commands.ActionClear:
				out = append(out, state.AcItem{
					Id:          "cmd-clear",
					GroupKey:    "builtin",
					Group:       m.AcGroupCommands(),
					Kind:        state.AcKindClear,
					Title:       "/clear",
					Subtitle:    entry.Description,
					Badge:       m.AcBadgeBuiltin(),
					Insert:      "/clear",
					CommandName: entry.Name,
					Icon:        icons.Eraser,
				})
			case commands.ActionManage:
				out = append(out, state.AcItem{
					Id:          "cmd-commands",
					GroupKey:    "builtin",
					Group:       m.AcGroupCommands(),
					Kind:        state.AcKindManage,
					Title:       "/commands",
					Subtitle:    entry.Description,
					Badge:       m.AcBadgeBuiltin(),
					Insert:      "/commands",
					CommandName: entry.Name,
					Icon:        icons.SquareTerminal,
				})
			case commands.ActionCompact:
				out = append(out, state.AcItem{
					Id:          "cmd-compact",
					GroupKey:    "builtin",
					Group:       m.AcGroupCommands(),
					Kind:        state.AcKindCommand,
					Title:       "/compact",
					Subtitle:    entry.Description,
					Badge:       m.AcBadgeBuiltin(),
					Insert:      "/compact",
					CommandName: entry.Name,
					Icon:        icons.Minimize2,
				})
			case commands.ActionPlan:
				out = append(out, state.AcItem{
					Id:          "cmd-plan",
					GroupKey:    "builtin",
					Group:       m.AcGroupCommands(),
					Kind:        state.AcKindCommand,
					Title:       "/plan",
					Subtitle:    entry.Description,
					Badge:       m.AcBadgeBuiltin(),
					Insert:      "/plan",
					CommandName: entry.Name,
					Icon:        icons.FileText,
				})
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
				out = append(out, state.AcItem{
					Id:          "cmd-" + entry.Name,
					GroupKey:    "custom",
					Group:       m.CmdGroupCustom(),
					Kind:        state.AcKindCommand,
					Title:       "/" + entry.Name,
					Subtitle:    subtitle,
					Badge:       entry.Source,
					Insert:      "/" + entry.Name,
					CommandName: entry.Name,
					CommandPath: cmdPath,
					Icon:        icons.SquareTerminal,
				})
			}
		}
		return a.appendMCPPromptAcItems(out, q)

	case state.TriggerDollar:
		var out []state.AcItem
		for _, sk := range a.Ac.Skills {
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
		return out

	case state.TriggerAt:
		type scoredFile struct {
			idx   int
			score int
		}
		fileHits := make([]scoredFile, 0, min(len(a.Ac.Files), 64))
		view := a.CurrentView()
		for idx, f := range a.Ac.Files {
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
			return a.Ac.Files[fileHits[i].idx].Rel < a.Ac.Files[fileHits[j].idx].Rel
		})
		limit := min(len(fileHits), 28)
		out := make([]state.AcItem, 0, limit+10)
		groupLabel := m.AcGroupFilesDirs()
		for i := 0; i < limit; i++ {
			f := a.Ac.Files[fileHits[i].idx]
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

		// 历史会话引用（排除归档与当前会话）。
		sessCount := 0
		for _, s := range a.Sessions {
			if s.Archived || s.ID == a.CurrentID {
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
		out = a.appendAtSkillAcItems(out, m, q)
		return out
	}
	return nil
}
