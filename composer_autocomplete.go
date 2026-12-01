package main

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"
)

// composer_autocomplete.go 实现输入框的 @ 引用（工作区文件/目录、历史会话、本机文件选择）、
// / 命令（内置 /clear 与本地 Markdown 命令展开）和 $ 技能补全浮层。

type composerTriggerKind uint8

const (
	triggerNone composerTriggerKind = iota
	triggerSlash
	triggerAt
	triggerDollar
)

type composerTrigger struct {
	kind      composerTriggerKind
	startRune int
	endRune   int
	query     string
}

type acItemKind uint8

const (
	acKindCommand acItemKind = iota
	acKindClear
	acKindFile
	acKindDir
	acKindSession
	acKindPickFile
	acKindSkill
)

type acItem struct {
	id          string
	group       string
	kind        acItemKind
	title       string
	subtitle    string
	badge       string
	insert      string
	sessionID   string
	commandPath string
	skillPath   string
	icon        *ui.SVG
}

type acFileEntry struct {
	rel       string
	abs       string
	isDir     bool
	rootLabel string
}

type localCommand struct {
	name        string
	description string
	path        string
	source      string
}

type localSkill struct {
	name        string
	description string
	path        string
	source      string
}

type composerAutocompleteState struct {
	open           bool
	trigger        composerTrigger
	dismissed      composerTrigger
	items          []acItem
	active         int
	lastTriggerKey string
	scroll         ui.ScrollState
	pendingCursor  int

	// 异步扫描缓存：按工作区和额外源目录键缓存，避免每帧触碰磁盘。
	fileCacheKey     string
	fileCacheAt      time.Time
	fileCacheLoading bool
	fileCacheGen     int
	files            []acFileEntry

	extCacheKey     string
	extCacheAt      time.Time
	extCacheLoading bool
	extCacheGen     int
	commands        []localCommand
	skills          []localSkill
}

const (
	acCacheTTL   = 8 * time.Second
	acMaxFiles   = 2500
	acMaxResults = 40
)

// parseComposerTrigger 检查光标前的词元是否处于 / 命令、@ 引用或 $ 技能补全上下文中。
// cursorRunes 为 rune 偏移；若 < 0 则默认位于文本末尾。
func parseComposerTrigger(text string, cursorRunes int) composerTrigger {
	runes := []rune(text)
	if cursorRunes < 0 || cursorRunes > len(runes) {
		cursorRunes = len(runes)
	}
	if cursorRunes == 0 {
		return composerTrigger{}
	}

	// 1. 行首（允许前导空白）的 / 命令：/ 后直到光标之间不能出现空白。
	leading := 0
	for leading < cursorRunes && unicode.IsSpace(runes[leading]) {
		leading++
	}
	if leading < cursorRunes && runes[leading] == '/' {
		hasSpace := false
		for i := leading + 1; i < cursorRunes; i++ {
			if unicode.IsSpace(runes[i]) {
				hasSpace = true
				break
			}
		}
		if !hasSpace {
			return composerTrigger{
				kind:      triggerSlash,
				startRune: leading,
				endRune:   cursorRunes,
				query:     string(runes[leading+1 : cursorRunes]),
			}
		}
	}

	// 2. 光标所在词元开头的 @ 或 $（其前必须是行首或空白，避免 email 等误触发）。
	wordStart := cursorRunes
	for wordStart > 0 && !unicode.IsSpace(runes[wordStart-1]) {
		wordStart--
	}
	if wordStart < cursorRunes {
		ch := runes[wordStart]
		if ch == '@' || ch == '$' {
			kind := triggerAt
			if ch == '$' {
				kind = triggerDollar
			}
			return composerTrigger{
				kind:      kind,
				startRune: wordStart,
				endRune:   cursorRunes,
				query:     string(runes[wordStart+1 : cursorRunes]),
			}
		}
	}
	return composerTrigger{}
}

func replaceRuneRange(text string, startRune, endRune int, replacement string) (next string, cursorRunes int) {
	runes := []rune(text)
	startRune = min(max(startRune, 0), len(runes))
	endRune = min(max(endRune, startRune), len(runes))
	rep := []rune(replacement)
	out := make([]rune, 0, len(runes)-(endRune-startRune)+len(rep))
	out = append(out, runes[:startRune]...)
	out = append(out, rep...)
	out = append(out, runes[endRune:]...)
	return string(out), startRune + len(rep)
}

func (a *app) invalidateAutocompleteCaches() {
	a.ac.fileCacheKey = ""
	a.ac.fileCacheAt = time.Time{}
	a.ac.extCacheKey = ""
	a.ac.extCacheAt = time.Time{}
}

func (a *app) ensureWorkspaceFilesLoaded() {
	scope := a.currentScope()
	roots := make([]string, 0, 1+len(scope.ExtraRoots))
	if scope.CWD != "" {
		roots = append(roots, scope.CWD)
	}
	for _, extra := range scope.ExtraRoots {
		if extra != "" && !slices.Contains(roots, extra) {
			roots = append(roots, extra)
		}
	}
	key := strings.Join(roots, "\x00")
	if key == "" {
		a.ac.fileCacheKey = ""
		a.ac.files = nil
		return
	}
	if a.ac.fileCacheKey == key && time.Since(a.ac.fileCacheAt) < acCacheTTL {
		return
	}
	if a.ac.fileCacheLoading && a.ac.fileCacheKey == key {
		return
	}
	a.ac.fileCacheKey = key
	a.ac.fileCacheLoading = true
	a.ac.fileCacheGen++
	gen := a.ac.fileCacheGen
	update := a.update
	go func() {
		entries := scanWorkspaceEntries(roots, acMaxFiles)
		update(func() {
			if a.ac.fileCacheGen != gen {
				return
			}
			a.ac.fileCacheLoading = false
			a.ac.fileCacheAt = time.Now()
			a.ac.files = entries
		})
	}()
}

func scanWorkspaceEntries(roots []string, limit int) []acFileEntry {
	var out []acFileEntry
	multi := len(roots) > 1
	for idx, root := range roots {
		root = filepath.Clean(root)
		rootLabel := ""
		if multi && idx > 0 {
			rootLabel = filepath.Base(root)
		}
		_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if p == root {
				return nil
			}
			name := d.Name()
			if d.IsDir() {
				switch name {
				case ".git", "node_modules", ".build", ".next", ".nuxt", "dist", "target", ".venv", "__pycache__", ".mygo":
					return filepath.SkipDir
				}
				if strings.HasPrefix(name, ".") && name != ".plume" && name != ".claude" && name != ".agents" && name != ".github" {
					return filepath.SkipDir
				}
			}
			rel, err := filepath.Rel(root, p)
			if err != nil {
				return nil
			}
			rel = filepath.ToSlash(rel)
			if rootLabel != "" {
				rel = rootLabel + "/" + rel
			}
			out = append(out, acFileEntry{
				rel:       rel,
				abs:       p,
				isDir:     d.IsDir(),
				rootLabel: rootLabel,
			})
			if len(out) >= limit {
				return fs.SkipAll
			}
			return nil
		})
		if len(out) >= limit {
			break
		}
	}
	return out
}

func (a *app) ensureLocalExtensionsLoaded() {
	cwd := a.currentSessionCWD()
	key := cwd + "\x00" + a.dataDir
	if a.ac.extCacheKey == key && time.Since(a.ac.extCacheAt) < acCacheTTL {
		return
	}
	if a.ac.extCacheLoading && a.ac.extCacheKey == key {
		return
	}
	a.ac.extCacheKey = key
	a.ac.extCacheLoading = true
	a.ac.extCacheGen++
	gen := a.ac.extCacheGen
	dataDir := a.dataDir
	update := a.update
	go func() {
		cmds := discoverLocalCommands(cwd, dataDir)
		skills := discoverLocalSkills(cwd, dataDir)
		update(func() {
			if a.ac.extCacheGen != gen {
				return
			}
			a.ac.extCacheLoading = false
			a.ac.extCacheAt = time.Now()
			a.ac.commands = cmds
			a.ac.skills = skills
		})
	}()
}

// discoverLocalCommands 扫描项目与个人目录下的 Markdown 自定义命令（.plume/commands、.claude/commands）。
func discoverLocalCommands(cwd, dataDir string) []localCommand {
	home, _ := os.UserHomeDir()
	type dirSource struct {
		dir    string
		source string
	}
	var dirs []dirSource
	if cwd != "" {
		dirs = append(dirs,
			dirSource{filepath.Join(cwd, ".plume", "commands"), "项目"},
			dirSource{filepath.Join(cwd, ".claude", "commands"), "项目"},
		)
	}
	if dataDir != "" {
		dirs = append(dirs, dirSource{filepath.Join(dataDir, "commands"), "个人"})
	}
	if home != "" {
		dirs = append(dirs, dirSource{filepath.Join(home, ".claude", "commands"), "个人"})
	}

	seen := map[string]bool{}
	var out []localCommand
	for _, ds := range dirs {
		info, err := os.Stat(ds.dir)
		if err != nil || !info.IsDir() {
			continue
		}
		_ = filepath.WalkDir(ds.dir, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return nil
			}
			if !strings.EqualFold(filepath.Ext(d.Name()), ".md") {
				return nil
			}
			rel, err := filepath.Rel(ds.dir, p)
			if err != nil {
				return nil
			}
			name := strings.TrimSuffix(filepath.ToSlash(rel), filepath.Ext(rel))
			name = strings.ReplaceAll(name, "/", ":")
			key := strings.ToLower(name)
			if name == "" || key == "clear" || seen[key] {
				return nil
			}
			seen[key] = true
			desc := extractMarkdownDescription(p)
			if desc == "" {
				desc = ds.source + "命令"
			}
			out = append(out, localCommand{
				name:        name,
				description: desc,
				path:        p,
				source:      ds.source,
			})
			return nil
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].name < out[j].name })
	return out
}

// discoverLocalSkills 扫描项目与个人技能目录中的 */SKILL.md。
func discoverLocalSkills(cwd, dataDir string) []localSkill {
	home, _ := os.UserHomeDir()
	type dirSource struct {
		dir    string
		source string
	}
	var dirs []dirSource
	if cwd != "" {
		dirs = append(dirs,
			dirSource{filepath.Join(cwd, ".plume", "skills"), "项目"},
			dirSource{filepath.Join(cwd, ".agents", "skills"), "项目"},
			dirSource{filepath.Join(cwd, ".claude", "skills"), "项目"},
		)
	}
	if dataDir != "" {
		dirs = append(dirs, dirSource{filepath.Join(dataDir, "skills"), "个人"})
	}
	if home != "" {
		dirs = append(dirs,
			dirSource{filepath.Join(home, ".agents", "skills"), "个人"},
			dirSource{filepath.Join(home, ".claude", "skills"), "个人"},
		)
	}

	seen := map[string]bool{}
	var out []localSkill
	for _, ds := range dirs {
		entries, err := os.ReadDir(ds.dir)
		if err != nil {
			continue
		}
		for _, ent := range entries {
			if !ent.IsDir() {
				continue
			}
			skillFile := filepath.Join(ds.dir, ent.Name(), "SKILL.md")
			if _, err := os.Stat(skillFile); err != nil {
				continue
			}
			fmName, fmDesc := parseSkillFrontmatter(skillFile)
			name := strings.TrimSpace(fmName)
			if name == "" {
				name = ent.Name()
			}
			key := strings.ToLower(name)
			if seen[key] {
				continue
			}
			seen[key] = true
			desc := strings.TrimSpace(fmDesc)
			if desc == "" {
				desc = ds.source + "技能"
			}
			out = append(out, localSkill{
				name:        name,
				description: desc,
				path:        skillFile,
				source:      ds.source,
			})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].name < out[j].name })
	return out
}

func parseSkillFrontmatter(path string) (name, desc string) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", ""
	}
	s := strings.ReplaceAll(string(raw), "\r\n", "\n")
	if !strings.HasPrefix(s, "---\n") {
		return "", firstNonEmptyLine(s)
	}
	rest := s[4:]
	end := strings.Index(rest, "\n---")
	if end < 0 {
		return "", firstNonEmptyLine(s)
	}
	header := rest[:end]
	for _, line := range strings.Split(header, "\n") {
		line = strings.TrimSpace(line)
		if k, v, ok := strings.Cut(line, ":"); ok {
			v = strings.Trim(strings.TrimSpace(v), `"'`)
			switch strings.ToLower(strings.TrimSpace(k)) {
			case "name":
				name = v
			case "description":
				desc = v
			}
		}
	}
	return name, desc
}

func extractMarkdownDescription(path string) string {
	_, desc := parseSkillFrontmatter(path)
	return desc
}

func firstNonEmptyLine(s string) string {
	for _, line := range strings.Split(s, "\n") {
		line = strings.TrimSpace(strings.TrimLeft(line, "#"))
		if line != "" {
			if r := []rune(line); len(r) > 80 {
				return string(r[:80]) + "…"
			}
			return line
		}
	}
	return ""
}

func stripMarkdownFrontmatter(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	if !strings.HasPrefix(s, "---\n") {
		return strings.TrimSpace(s)
	}
	rest := s[4:]
	end := strings.Index(rest, "\n---")
	if end < 0 {
		return strings.TrimSpace(s)
	}
	body := rest[end+4:]
	return strings.TrimSpace(body)
}

func acMatchScore(query, target string) (int, bool) {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return 1, true
	}
	t := strings.ToLower(target)
	base := strings.ToLower(filepath.Base(target))
	switch {
	case base == q || t == q:
		return 100, true
	case strings.HasPrefix(base, q):
		return 80, true
	case strings.HasPrefix(t, q):
		return 70, true
	case strings.Contains(base, q):
		return 50, true
	case strings.Contains(t, q):
		return 30, true
	default:
		// 简单子序列匹配（如 "cs" 匹配 "composer_state.go"）。
		qi := 0
		qRunes := []rune(q)
		for _, r := range t {
			if r == qRunes[qi] {
				qi++
				if qi == len(qRunes) {
					return 15, true
				}
			}
		}
		return 0, false
	}
}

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

func (a *app) handleAutocompleteTextKey(key ui.TextKey) bool {
	if !a.ac.open {
		return false
	}
	switch key.Key {
	case ui.KeyEscape:
		if key.Mods == 0 {
			a.ac.dismissed = a.ac.trigger
			a.ac.open = false
			return true
		}
	case ui.KeyUp:
		if key.Mods == 0 && len(a.ac.items) > 0 {
			a.ac.active--
			if a.ac.active < 0 {
				a.ac.active = len(a.ac.items) - 1
			}
			return true
		}
	case ui.KeyDown:
		if key.Mods == 0 && len(a.ac.items) > 0 {
			a.ac.active = (a.ac.active + 1) % len(a.ac.items)
			return true
		}
	case ui.KeyTab, ui.KeyEnter:
		if key.Mods == 0 && len(a.ac.items) > 0 && a.ac.active >= 0 && a.ac.active < len(a.ac.items) {
			item := a.ac.items[a.ac.active]
			a.applyAutocompleteFromKey(key, item)
			return true
		}
	}
	return false
}

func (a *app) applyAutocompleteFromKey(key ui.TextKey, item acItem) {
	trig := a.ac.trigger
	a.ac.open = false
	a.ac.items = nil
	switch item.kind {
	case acKindClear:
		key.SetText("")
		a.openSession("")
	case acKindPickFile:
		next, cur := replaceRuneRange(key.Text(), trig.startRune, trig.endRune, "")
		key.SetText(next)
		a.ac.pendingCursor = cur
		a.addAttachmentsFromDialog()
	default:
		next, cur := replaceRuneRange(key.Text(), trig.startRune, trig.endRune, item.insert)
		key.SetText(next)
		a.ac.pendingCursor = cur
	}
}

func (a *app) applyAutocompleteFromClick(c *ui.Context, item acItem) {
	trig := a.ac.trigger
	a.ac.open = false
	a.ac.items = nil
	switch item.kind {
	case acKindClear:
		a.input = ""
		a.pendingDraft = ""
		a.pendingDraftSet = true
		a.openSession("")
	case acKindPickFile:
		next, cur := replaceRuneRange(a.input, trig.startRune, trig.endRune, "")
		a.input = next
		a.pendingDraft = next
		a.pendingDraftSet = true
		a.ac.pendingCursor = cur
		a.pendingFocus = true
		a.addAttachmentsFromDialog()
	default:
		next, cur := replaceRuneRange(a.input, trig.startRune, trig.endRune, item.insert)
		a.input = next
		a.pendingDraft = next
		a.pendingDraftSet = true
		a.ac.pendingCursor = cur
		a.pendingFocus = true
	}
	if c != nil {
		a.inputHandle.Focus(c)
	}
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

// expandComposerText 在发送前展开自定义 /命令、附加 $技能路径提示与 @session: 会话摘要提示。
// 若是内建立即动作（如 /clear），返回 handled=true 表示已处理且不发给模型。
func (a *app) expandComposerText(raw string) (expanded string, handled bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", false
	}

	// 1. 内建 /clear。
	if trimmed == "/clear" {
		a.openSession("")
		return "", true
	}

	out := raw

	// 2. 自定义 /命令 展开。
	if strings.HasPrefix(trimmed, "/") {
		cmdToken := trimmed[1:]
		args := ""
		if idx := strings.IndexFunc(cmdToken, unicode.IsSpace); idx >= 0 {
			args = strings.TrimSpace(cmdToken[idx:])
			cmdToken = cmdToken[:idx]
		}
		if cmdToken != "" {
			cmds := a.ac.commands
			if len(cmds) == 0 {
				cmds = discoverLocalCommands(a.currentSessionCWD(), a.dataDir)
			}
			for _, cmd := range cmds {
				if strings.EqualFold(cmd.name, cmdToken) {
					if rawDoc, err := os.ReadFile(cmd.path); err == nil {
						body := stripMarkdownFrontmatter(string(rawDoc))
						if strings.Contains(body, "$ARGUMENTS") {
							out = strings.ReplaceAll(body, "$ARGUMENTS", args)
						} else if args != "" {
							out = body + "\n\n" + args
						} else {
							out = body
						}
					}
					break
				}
			}
		}
	}

	// 3. $技能引用：附带 SKILL.md 位置供模型读取。
	if strings.Contains(out, "$") {
		skills := a.ac.skills
		if len(skills) == 0 {
			skills = discoverLocalSkills(a.currentSessionCWD(), a.dataDir)
		}
		var skillNotes []string
		for _, sk := range skills {
			token := "$" + sk.name
			if containsWordToken(out, token) {
				skillNotes = append(skillNotes, fmt.Sprintf("- 技能 `%s`：%s", sk.name, sk.path))
			}
		}
		if len(skillNotes) > 0 {
			out += "\n\n<referenced_skills>\n以下为本次点名使用的本地技能文件，请先用 read 读取并遵循：\n" + strings.Join(skillNotes, "\n") + "\n</referenced_skills>"
		}
	}

	// 4. @session:<id> 历史会话引用：附带会话标题与近期摘要上下文。
	if strings.Contains(out, "@session:") {
		var sessNotes []string
		seen := map[string]bool{}
		for _, field := range strings.Fields(out) {
			if !strings.HasPrefix(field, "@session:") {
				continue
			}
			sid := strings.TrimRight(strings.TrimPrefix(field, "@session:"), ",.;:!?。，；：！？)")
			if sid == "" || seen[sid] {
				continue
			}
			seen[sid] = true
			if summary, ok := a.findSession(sid); ok {
				note := fmt.Sprintf("session://%s（标题：%s）", sid, summary.Title)
				if a.store != nil {
					if msgs, err := a.store.Messages(context.Background(), sid); err == nil && len(msgs) > 0 {
						start := max(0, len(msgs)-4)
						var lines []string
						for _, m := range msgs[start:] {
							if m.IsToolResultOnly() {
								continue
							}
							txt := strings.TrimSpace(m.Text())
							if txt == "" {
								continue
							}
							if r := []rune(txt); len(r) > 160 {
								txt = string(r[:160]) + "…"
							}
							lines = append(lines, fmt.Sprintf("  [%s] %s", m.Role, txt))
						}
						if len(lines) > 0 {
							note += "\n" + strings.Join(lines, "\n")
						}
					}
				}
				sessNotes = append(sessNotes, note)
			}
		}
		if len(sessNotes) > 0 {
			out += "\n\n<referenced_sessions>\n" + strings.Join(sessNotes, "\n\n") + "\n</referenced_sessions>"
		}
	}

	return out, false
}

func containsWordToken(text, token string) bool {
	idx := 0
	for {
		pos := strings.Index(text[idx:], token)
		if pos < 0 {
			return false
		}
		abs := idx + pos
		beforeOK := abs == 0
		if !beforeOK {
			r, _ := utf8.DecodeLastRuneInString(text[:abs])
			beforeOK = unicode.IsSpace(r)
		}
		afterIdx := abs + len(token)
		afterOK := afterIdx == len(text)
		if !afterOK {
			r, _ := utf8.DecodeRuneInString(text[afterIdx:])
			afterOK = unicode.IsSpace(r) || strings.ContainsRune(",.;:!?。，；：！？)", r)
		}
		if beforeOK && afterOK {
			return true
		}
		idx = abs + len(token)
	}
}
