// 自动补全候选项构建与补全浮层 UI 渲染。
package main

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"
)

func (a *app) syncComposerAutocomplete(c *ui.Context, input ui.Element) {
	if !a.inputHandle.Focused(c) {
		// 点击补全弹层条目时指针按下会让输入框先失焦；保留已打开的弹层让本次 OnClick 完成，
		// 点击弹层与输入框外部时由 Popover 自身的 PressedOutside 关闭。
		if !a.ac.open {
			a.ac.items = nil
		}
		return
	}
	selStart, selEnd := input.TextSelection()
	cursor := selEnd
	if selStart != selEnd {
		a.ac.open = false
		a.ac.items = nil
		return
	}
	totalRunes := utf8.RuneCountInString(a.input)
	if cursor < 0 || cursor > totalRunes {
		cursor = totalRunes
	}
	trig := parseComposerTrigger(a.input, cursor)
	if trig.kind == triggerNone {
		a.ac.open = false
		a.ac.items = nil
		a.ac.dismissed = composerTrigger{}
		a.ac.lastTriggerKey = ""
		return
	}
	if a.ac.dismissed == trig {
		a.ac.open = false
		return
	}
	a.ac.dismissed = composerTrigger{}

	switch trig.kind {
	case triggerSlash:
		a.ensureLocalExtensionsLoaded()
	case triggerAt:
		a.ensureWorkspaceFilesLoaded()
	case triggerDollar:
		a.ensureLocalExtensionsLoaded()
	}

	items := a.buildAutocompleteItems(trig, c.Now())
	trigKey := fmt.Sprintf("%d:%d:%s", trig.kind, trig.startRune, trig.query)
	if a.ac.lastTriggerKey != trigKey {
		a.ac.lastTriggerKey = trigKey
		a.ac.active = 0
		a.ac.scroll = ui.ScrollState{}
	}
	a.ac.trigger = trig
	a.ac.items = items
	if len(items) == 0 {
		a.ac.active = 0
	} else if a.ac.active >= len(items) {
		a.ac.active = len(items) - 1
	} else if a.ac.active < 0 {
		a.ac.active = 0
	}
	a.ac.open = true
}

func (a *app) buildAutocompleteItems(trig composerTrigger, now time.Time) []acItem {
	q := trig.query
	switch trig.kind {
	case triggerSlash:
		var out []acItem
		if _, ok := acMatchScore(q, "clear"); ok || strings.Contains("新对话", strings.ToLower(q)) {
			out = append(out, acItem{
				id:       "cmd-clear",
				group:    "命令",
				kind:     acKindClear,
				title:    "/clear",
				subtitle: "开启一段新对话",
				badge:    "内置",
				insert:   "",
				icon:     iconSquarePen,
			})
		}
		for _, cmd := range a.ac.commands {
			if _, ok := acMatchScore(q, cmd.name); !ok {
				if _, ok2 := acMatchScore(q, cmd.description); !ok2 {
					continue
				}
			}
			out = append(out, acItem{
				id:          "cmd-" + cmd.name,
				group:       "命令",
				kind:        acKindCommand,
				title:       "/" + cmd.name,
				subtitle:    cmd.description,
				badge:       cmd.source,
				insert:      "/" + cmd.name + " ",
				commandPath: cmd.path,
				icon:        iconTerminal,
			})
		}
		return out

	case triggerDollar:
		var out []acItem
		for _, sk := range a.ac.skills {
			if _, ok := acMatchScore(q, sk.name); !ok {
				if _, ok2 := acMatchScore(q, sk.description); !ok2 {
					continue
				}
			}
			out = append(out, acItem{
				id:        "skill-" + sk.name,
				group:     "技能",
				kind:      acKindSkill,
				title:     "$" + sk.name,
				subtitle:  sk.description,
				badge:     sk.source,
				insert:    "$" + sk.name + " ",
				skillPath: sk.path,
				icon:      iconSparkles,
			})
		}
		return out

	case triggerAt:
		type scored struct {
			item  acItem
			score int
		}
		var fileHits []scored
		view := a.currentView()
		for _, f := range a.ac.files {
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
			kind := acKindFile
			icon := fileIconForName(filepath.Base(f.rel))
			insert := "@" + f.rel + " "
			if f.isDir {
				kind = acKindDir
				icon = iconFolder
				insert = "@" + f.rel + "/ "
			}
			dirPart := filepath.Dir(f.rel)
			if dirPart == "." {
				dirPart = ""
			}
			fileHits = append(fileHits, scored{
				score: sc,
				item: acItem{
					id:       "file-" + f.rel,
					group:    "文件与目录",
					kind:     kind,
					title:    filepath.Base(f.rel),
					subtitle: dirPart,
					insert:   insert,
					icon:     icon,
				},
			})
		}
		sort.SliceStable(fileHits, func(i, j int) bool {
			if fileHits[i].score != fileHits[j].score {
				return fileHits[i].score > fileHits[j].score
			}
			return fileHits[i].item.id < fileHits[j].item.id
		})
		out := make([]acItem, 0, min(len(fileHits), acMaxResults)+10)
		limit := min(len(fileHits), 28)
		for i := 0; i < limit; i++ {
			out = append(out, fileHits[i].item)
		}

		// 历史会话引用（排除归档与当前会话）。
		sessCount := 0
		for _, s := range a.sessions {
			if s.Archived || s.ID == a.currentID {
				continue
			}
			title := s.Title
			if title == "" {
				title = "新会话"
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
				group:     "历史会话",
				kind:      acKindSession,
				title:     title,
				subtitle:  sessionAge(time.UnixMilli(s.UpdatedAt), now),
				badge:     "会话",
				insert:    "@session:" + s.ID + " ",
				sessionID: s.ID,
				icon:      iconMessagesSquare,
			})
			sessCount++
			if sessCount >= 8 {
				break
			}
		}

		if q == "" || strings.Contains("浏览本机文件file", strings.ToLower(q)) {
			out = append(out, acItem{
				id:       "pick-local-file",
				group:    "操作",
				kind:     acKindPickFile,
				title:    "浏览本机文件…",
				subtitle: "通过系统文件选择器添加附件",
				icon:     iconPaperclip,
			})
		}
		return out
	}
	return nil
}

func (a *app) buildComposerAutocompletePopover(c *ui.Context, p palette) {
	if !a.ac.open {
		return
	}
	headerTitle := "引用文件或历史会话"
	emptyText := "没有匹配的引用"
	switch a.ac.trigger.kind {
	case triggerSlash:
		headerTitle = "命令"
		emptyText = "没有匹配的命令"
	case triggerDollar:
		headerTitle = "技能"
		emptyText = "未发现匹配的技能"
	case triggerAt:
		if a.ac.fileCacheLoading && len(a.ac.items) == 0 {
			emptyText = "正在扫描工作区文件…"
		}
	}

	a.buildPopover(c, p, popoverSpec{
		key:          "composer-autocomplete",
		anchorHandle: a.composerHandle,
		columnHandle: a.chatPaneHandle,
		placement:    popoverTop,
		align:        popoverAlignStart,
		width:        340,
		maxHeight:    280,
		role:         ui.RoleMenu,
		label:        headerTitle,
		scrollState:  &a.ac.scroll,
		handleEscape: true,
		onClose: func() {
			a.ac.dismissed = a.ac.trigger
			a.ac.open = false
		},
		header: func() {
			ui.Row(c.Key("ac-header")).FillWidth().Padding(8, 10, 6, 10).AlignItems(ui.Center).
				BorderWidth(0, 0, 1, 0).BorderColor(p.lineSoft).Children(func() {
				ui.Text(c, headerTitle).FontSize(11.5).FontWeight(500).TextColor(p.inkFaint).SingleLine()
				ui.Spacer(c)
				ui.Text(c, "↑↓ 选择 · Tab/Enter 确认").FontSize(11).TextColor(p.inkFaint).SingleLine()
			})
		},
		body: func(_ ui.Element) {
			if len(a.ac.items) == 0 {
				popoverMenuEmpty(c, emptyText, p)
				return
			}
			lastGroup := ""
			for i, item := range a.ac.items {
				idx := i
				it := item
				if it.group != "" && it.group != lastGroup {
					lastGroup = it.group
					topPad := float32(4)
					if i > 0 {
						topPad = 8
					}
					popoverMenuSectionLabel(c, "ac-grp-"+it.group, it.group, topPad, p)
				}
				popoverMenuItem(c, p, popoverMenuItemSpec{
					key:              "ac-item-" + it.id,
					icon:             it.icon,
					iconSize:         14,
					iconSlotWidth:    -1,
					title:            it.title,
					subtitle:         it.subtitle,
					titleSize:        13,
					titleWeight:      500,
					badge:            it.badge,
					active:           idx == a.ac.active,
					accentIconActive: true,
					onHover:          func() { a.ac.active = idx },
					onClick:          func() { a.applyAutocompleteFromClick(c, it) },
				})
			}
		},
	})
}
