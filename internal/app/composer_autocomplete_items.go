// composer_autocomplete_items.go 同步自动补全弹出状态并组装排序后的候选项列表。
package app

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"

	"plume/internal/commands"
	"plume/internal/locales"
)

func (a *app) syncComposerAutocomplete(c *ui.Context, input ui.Element) {
	if !a.inputHandle.Focused(c) {
		// 点击补全弹层条目时指针按下会让输入框先失焦；保留已打开的弹层让本次 OnClick 完成，
		// 点击弹层与输入框外部时由 Popover 自身的 PressedOutside 关闭。
		if !a.ac.open {
			a.ac.items = nil
			a.ac.slashWasActive = false
		}
		return
	}
	selStart, selEnd := input.TextSelection()
	cursor := selEnd
	if selStart != selEnd {
		a.ac.open = false
		a.ac.items = nil
		a.ac.slashWasActive = false
		return
	}
	totalRunes := utf8.RuneCountInString(a.input)
	if cursor < 0 || cursor > totalRunes {
		cursor = totalRunes
	}
	var trig composerTrigger
	if a.ac.cachedTrigValid && a.ac.cachedTrigInput == a.input && a.ac.cachedTrigCursor == cursor {
		trig = a.ac.cachedTrig
	} else {
		trig = parseComposerTrigger(a.input, cursor)
		a.ac.cachedTrigValid = true
		a.ac.cachedTrigInput = a.input
		a.ac.cachedTrigCursor = cursor
		a.ac.cachedTrig = trig
	}
	if trig.kind == triggerNone {
		a.ac.open = false
		a.ac.items = nil
		a.ac.slashWasActive = false
		a.ac.dismissed = composerTrigger{}
		a.ac.lastTriggerKey = ""
		a.ac.cachedItemsValid = false
		return
	}
	if a.ac.dismissed == trig {
		a.ac.open = false
		a.ac.slashWasActive = false
		return
	}
	a.ac.dismissed = composerTrigger{}

	switch trig.kind {
	case triggerSlash:
		if !a.ac.slashWasActive {
			a.ac.slashWasActive = true
			a.refreshLocalExtensions(true)
		} else {
			a.ensureLocalExtensionsLoaded()
		}
	case triggerAt:
		a.ac.slashWasActive = false
		a.ensureWorkspaceFilesLoaded()
	case triggerDollar:
		a.ac.slashWasActive = false
		a.ensureLocalExtensionsLoaded()
	}

	var sessionsSig, touchedSig uint64
	var nowMin int64
	if trig.kind == triggerAt {
		sessionsSig = 14695981039346656037
		for _, s := range a.sessions {
			if s.Archived || s.ID == a.currentID {
				continue
			}
			sessionsSig = fnvMixString(sessionsSig, s.ID)
			sessionsSig = fnvMixString(sessionsSig, s.Title)
			sessionsSig = fnvMixUint64(sessionsSig, uint64(s.UpdatedAt))
		}
		if view := a.currentView(); view != nil {
			for p := range view.touchedFiles {
				touchedSig ^= fnvMixString(14695981039346656037, p)
			}
		}
		nowMin = c.Now().Unix() / 60
	}
	cacheKey := acItemsCacheKey{
		trig:         trig,
		fileCacheGen: a.ac.fileCacheGen,
		extCacheGen:  a.ac.extCacheGen,
		locale:       c.Locale(),
		currentID:    a.currentID,
		sessionsSig:  sessionsSig,
		touchedSig:   touchedSig,
		nowMin:       nowMin,
		filesLen:     len(a.ac.files),
		commandsLen:  len(a.ac.commands),
		skillsLen:    len(a.ac.skills),
	}
	var items []acItem
	if a.ac.cachedItemsValid && a.ac.cachedItemsKey == cacheKey {
		items = a.ac.items
	} else {
		items = a.buildAutocompleteItems(locales.In(c.Locale()), trig, c.Now())
		a.ac.cachedItemsKey = cacheKey
		a.ac.cachedItemsValid = true
	}
	trigKey := fmt.Sprintf("%d:%d:%s", trig.kind, trig.startRune, trig.query)
	if a.ac.lastTriggerKey != trigKey {
		a.ac.lastTriggerKey = trigKey
		a.ac.active = 0
		a.ac.scroll = ui.ScrollState{}
	}
	a.ac.trigger = trig
	a.ac.items = items
	if trig.kind == triggerSlash && len(items) == 0 {
		a.ac.open = false
		a.ac.active = 0
		return
	}
	if len(items) == 0 {
		a.ac.active = 0
	} else if a.ac.active >= len(items) {
		a.ac.active = len(items) - 1
	} else if a.ac.active < 0 {
		a.ac.active = 0
	}
	a.ac.open = true
}

func acSourceLabel(m locales.Messages, sourceKind string) string {
	if sourceKind == acSourceProject {
		return m.SidebarSectionProjects()
	}
	return m.AcSourcePersonal()
}

func (a *app) buildAutocompleteItems(m locales.Messages, trig composerTrigger, now time.Time) []acItem {
	q := trig.query
	switch trig.kind {
	case triggerSlash:
		all := slashCommandEntries(m, a.ac.commands)
		ranked := commands.RankEntries(all, q)
		out := make([]acItem, 0, len(ranked))
		for _, entry := range ranked {
			switch entry.Action {
			case commands.ActionClear:
				out = append(out, acItem{
					id:          "cmd-clear",
					groupKey:    "builtin",
					group:       m.AcGroupCommands(),
					kind:        acKindClear,
					title:       "/clear",
					subtitle:    entry.Description,
					badge:       m.AcBadgeBuiltin(),
					insert:      "/clear",
					commandName: entry.Name,
					icon:        iconEraser,
				})
			case commands.ActionManage:
				out = append(out, acItem{
					id:          "cmd-commands",
					groupKey:    "builtin",
					group:       m.AcGroupCommands(),
					kind:        acKindManage,
					title:       "/commands",
					subtitle:    entry.Description,
					badge:       m.AcBadgeBuiltin(),
					insert:      "/commands",
					commandName: entry.Name,
					icon:        iconSquareTerminal,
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
				out = append(out, acItem{
					id:          "cmd-" + entry.Name,
					groupKey:    "custom",
					group:       m.CmdGroupCustom(),
					kind:        acKindCommand,
					title:       "/" + entry.Name,
					subtitle:    subtitle,
					badge:       entry.Source,
					insert:      "/" + entry.Name,
					commandName: entry.Name,
					commandPath: cmdPath,
					icon:        iconSquareTerminal,
				})
			}
		}
		return out

	case triggerDollar:
		var out []acItem
		for _, sk := range a.ac.skills {
			sourceLabel := acSourceLabel(m, sk.sourceKind)
			desc := sk.description
			if desc == "" {
				desc = m.AcSkillDesc(sourceLabel)
			}
			if _, ok := acMatchScore(q, sk.name); !ok {
				if _, ok2 := acMatchScore(q, desc); !ok2 {
					continue
				}
			}
			out = append(out, acItem{
				id:        "skill-" + sk.name,
				groupKey:  "skills",
				group:     m.AcGroupSkills(),
				kind:      acKindSkill,
				title:     "$" + sk.name,
				subtitle:  desc,
				badge:     sourceLabel,
				insert:    "$" + sk.name,
				skillPath: sk.path,
				icon:      iconSparkles,
			})
		}
		return out

	case triggerAt:
		type scoredFile struct {
			idx   int
			score int
		}
		fileHits := make([]scoredFile, 0, min(len(a.ac.files), 64))
		view := a.currentView()
		for idx, f := range a.ac.files {
			sc, ok := acMatchScore(q, f.rel)
			if !ok {
				continue
			}
			if view != nil && view.touchedFiles[f.abs] {
				sc += 40
			}
			if !f.isDir {
				sc += 5
			}
			fileHits = append(fileHits, scoredFile{idx: idx, score: sc})
		}
		sort.SliceStable(fileHits, func(i, j int) bool {
			if fileHits[i].score != fileHits[j].score {
				return fileHits[i].score > fileHits[j].score
			}
			return a.ac.files[fileHits[i].idx].rel < a.ac.files[fileHits[j].idx].rel
		})
		limit := min(len(fileHits), 28)
		out := make([]acItem, 0, limit+10)
		groupLabel := m.AcGroupFilesDirs()
		for i := 0; i < limit; i++ {
			f := a.ac.files[fileHits[i].idx]
			kind := acKindFile
			base := filepath.Base(f.rel)
			icon := fileIconForName(base)
			insert := "@" + f.rel
			if f.isDir {
				kind = acKindDir
				icon = iconFolder
				insert = "@" + f.rel + "/"
			}
			dirPart := filepath.Dir(f.rel)
			if dirPart == "." {
				dirPart = ""
			}
			out = append(out, acItem{
				id:       "file-" + f.rel,
				groupKey: "files",
				group:    groupLabel,
				kind:     kind,
				title:    base,
				subtitle: dirPart,
				insert:   insert,
				icon:     icon,
			})
		}

		// 历史会话引用（排除归档与当前会话）。
		sessCount := 0
		for _, s := range a.sessions {
			if s.Archived || s.ID == a.currentID {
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
			out = append(out, acItem{
				id:        "sess-" + s.ID,
				groupKey:  "history",
				group:     m.AcGroupHistory(),
				kind:      acKindSession,
				title:     title,
				subtitle:  sessionAgeIfValid(m, s.UpdatedAt, now),
				badge:     m.CmdKGroupSession(),
				insert:    "@session:" + s.ID,
				sessionID: s.ID,
				icon:      iconMessagesSquare,
			})
			sessCount++
			if sessCount >= 8 {
				break
			}
		}

		lq := strings.ToLower(q)
		if q == "" || strings.Contains("浏览本机文件browse local files file", lq) || strings.Contains(strings.ToLower(m.AcBrowseFilesTitle()), lq) {
			out = append(out, acItem{
				id:       "pick-local-file",
				groupKey: "action",
				group:    m.CmdKGroupAction(),
				kind:     acKindPickFile,
				title:    m.AcBrowseFilesTitle(),
				subtitle: m.AcBrowseFilesSubtitle(),
				icon:     iconPaperclip,
			})
		}
		return out
	}
	return nil
}
