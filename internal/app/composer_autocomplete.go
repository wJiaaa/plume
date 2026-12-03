// composer_autocomplete.go 定义输入框 @/#// 自动补全类型、光标触发词解析与缓存失效。
package app

import (
	"strings"
	"time"
	"unicode"

	"github.com/egoist/mygo/ui"

	"plume/internal/commands"
	"plume/internal/locales"
)

// composer_autocomplete.go 实现输入框的 @ 引用（工作区文件/目录、历史会话、本机文件选择）、
// / 命令（内置 /clear、/commands 与本地 Markdown 命令展开）和 $ 技能补全浮层。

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
	acKindManage
	acKindFile
	acKindDir
	acKindSession
	acKindPickFile
	acKindSkill
)

type acItem struct {
	id          string
	groupKey    string
	group       string
	kind        acItemKind
	title       string
	subtitle    string
	badge       string
	insert      string
	commandName string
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

const (
	acSourceProject  = "project"
	acSourcePersonal = "personal"
)

type localSkill struct {
	name        string
	description string
	path        string
	sourceKind  string
}

type acItemsCacheKey struct {
	trig         composerTrigger
	fileCacheGen int
	extCacheGen  int
	locale       string
	currentID    string
	sessionsSig  uint64
	touchedSig   uint64
	nowMin       int64
	filesLen     int
	commandsLen  int
	skillsLen    int
}

type composerAutocompleteState struct {
	open           bool
	slashWasActive bool
	expanding      bool
	trigger        composerTrigger
	dismissed      composerTrigger
	items          []acItem
	active         int
	lastTriggerKey string
	scroll         ui.ScrollState
	pendingCursor  int

	// 帧间触发词与候选列表缓存：输入、光标与数据源版本号不变时直接复用，避免每帧对 2500 文件重排。
	cachedTrigValid  bool
	cachedTrigInput  string
	cachedTrigCursor int
	cachedTrig       composerTrigger
	cachedItemsValid bool
	cachedItemsKey   acItemsCacheKey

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
	commands        []commands.DiskCommand
	skills          []localSkill
}

const (
	acCacheTTL   = 8 * time.Second
	acMaxFiles   = 2500
	acMaxResults = 40
)

func isCommandTokenRune(r rune) bool {
	return (r >= 'a' && r <= 'z') ||
		(r >= 'A' && r <= 'Z') ||
		(r >= '0' && r <= '9') ||
		r == ':' || r == '_' || r == '-'
}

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
	// 光标紧贴后续非空白字符时不弹补全，避免在词中编辑时误弹。
	if cursorRunes < len(runes) && !unicode.IsSpace(runes[cursorRunes]) {
		return composerTrigger{}
	}

	backticks := 0
	for i := 0; i < cursorRunes; i++ {
		if runes[i] == '`' {
			backticks++
		}
	}
	inInlineCode := backticks%2 == 1

	// 1. 行首（允许前导空白）的 / 命令：反引号行内代码中不触发，/ 后仅允许 [a-zA-Z0-9:_-]。
	leading := 0
	for leading < cursorRunes && unicode.IsSpace(runes[leading]) {
		leading++
	}
	if !inInlineCode && leading < cursorRunes && runes[leading] == '/' {
		valid := true
		for i := leading + 1; i < cursorRunes; i++ {
			if !isCommandTokenRune(runes[i]) {
				valid = false
				break
			}
		}
		if valid {
			return composerTrigger{
				kind:      triggerSlash,
				startRune: leading,
				endRune:   cursorRunes,
				query:     string(runes[leading+1 : cursorRunes]),
			}
		}
	}

	// 2. 光标所在词元开头的 @ 或 $（其前必须是行首或空白，避免 email 等误触发；行内代码中不触发 $）。
	wordStart := cursorRunes
	for wordStart > 0 && !unicode.IsSpace(runes[wordStart-1]) {
		wordStart--
	}
	if wordStart < cursorRunes {
		ch := runes[wordStart]
		if ch == '@' || (ch == '$' && !inInlineCode) {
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

// applyCompletionInsert 替换补全区间：若被替换段之后紧跟空白字符则不重复追加空格，否则追加一个空格。
func applyCompletionInsert(text string, startRune, endRune int, baseInsert string) (next string, cursorRunes int) {
	runes := []rune(text)
	end := min(max(endRune, 0), len(runes))
	rep := baseInsert
	if end >= len(runes) || !unicode.IsSpace(runes[end]) {
		rep += " "
	}
	return replaceRuneRange(text, startRune, endRune, rep)
}

func (a *app) invalidateAutocompleteCaches() {
	a.ac.fileCacheKey = ""
	a.ac.fileCacheAt = time.Time{}
	a.ac.fileCacheLoading = false
	a.ac.fileCacheGen++
	a.ac.files = nil
	a.ac.extCacheKey = ""
	a.ac.extCacheAt = time.Time{}
	a.ac.extCacheLoading = false
	a.ac.extCacheGen++
	a.ac.commands = nil
	a.ac.skills = nil
	a.ac.cachedItemsValid = false
	for _, sw := range a.sessionWindows {
		if sw != nil {
			sw.argHint = sessionWindowArgHintCache{}
		}
	}
}

// builtinCommandEntries 返回应用内置的斜杠命令条目清单（唯一事实源）。
func builtinCommandEntries(m locales.Messages) []commands.Entry {
	return []commands.Entry{
		{
			Name:        "clear",
			Description: m.CmdClearDesc(),
			Action:      commands.ActionClear,
		},
		{
			Name:        "commands",
			Description: m.CmdManageDesc(),
			Action:      commands.ActionManage,
		},
	}
}

// commandSourceLabel 根据作用域与来源规范返回 4 种精准来源标签。
func commandSourceLabel(m locales.Messages, scope commands.Scope, origin commands.Origin) string {
	switch {
	case origin == commands.OriginClaude && scope == commands.ScopeWorkspace:
		return m.CmdSourceClaudeProject()
	case origin == commands.OriginClaude:
		return m.CmdSourceClaudePersonal()
	case scope == commands.ScopeWorkspace:
		return m.CmdSourceProject()
	default:
		return m.CmdSourcePersonal()
	}
}

func slashCommandEntries(m locales.Messages, disk []commands.DiskCommand) []commands.Entry {
	diskEntries := make([]commands.Entry, 0, len(disk))
	for i := range disk {
		cmd := disk[i]
		diskCopy := cmd
		diskEntries = append(diskEntries, commands.Entry{
			Name:         cmd.Name,
			Description:  cmd.Description,
			ArgumentHint: cmd.ArgumentHint,
			Source:       commandSourceLabel(m, cmd.Scope, cmd.Origin),
			Action:       commands.ActionNone,
			Disk:         &diskCopy,
		})
	}
	return commands.DedupeEntries(builtinCommandEntries(m), diskEntries)
}

// openCommandsSettings 关闭瞬态浮层与命令面板并打开设置的斜杠命令管理页。
func (a *app) openCommandsSettings() {
	a.closeTransientPopovers()
	a.cmdKOpen = false
	a.settingsCommands.ResetOverlays()
	a.settingsCommandsActive = false
	a.settingsSection = secCommands
	a.settingsOpen = true
}

func isLocalBuiltinSlashCommand(text string) bool {
	inv, ok := commands.ParseInvocation(strings.TrimSpace(text))
	return ok && inv.Trigger == '/' && (inv.Name == "clear" || inv.Name == "commands")
}

// clearComposerTextOnly 仅清空输入文本、历史游标与补全浮层，保留当前已挂接的附件与引文。
func (a *app) clearComposerTextOnly(setText func(string)) {
	if setText != nil {
		setText("")
	} else {
		a.pendingDraft = ""
		a.pendingDraftSet = true
	}
	a.input = ""
	a.ac.open = false
	a.ac.items = nil
	a.ac.slashWasActive = false
	a.inputHistoryCursor = -1
	a.inputHistoryBackup = ""
	if len(a.attachments) > 0 || len(a.quotes) > 0 {
		if a.drafts == nil {
			a.drafts = map[string]sessionDraft{}
		}
		atts := make([]pendingAttachment, len(a.attachments))
		copy(atts, a.attachments)
		qs := make([]draftQuote, len(a.quotes))
		copy(qs, a.quotes)
		draft := sessionDraft{attachments: atts, quotes: qs}
		a.drafts[a.currentID] = draft
		a.sessionUIEntryFor(a.currentID).draft = draft
	} else {
		delete(a.drafts, a.currentID)
		if entry := a.sessionUIStore[a.currentID]; entry != nil {
			entry.draft = sessionDraft{}
		}
	}
	if a.currentID != "" {
		a.pushDraftToSessionWindow(a.currentID, "")
	}
}

func (a *app) clearComposerDraft(setText func(string)) {
	a.attachments = nil
	a.quotes = nil
	a.quotePreviewID = ""
	a.clearComposerTextOnly(setText)
}
