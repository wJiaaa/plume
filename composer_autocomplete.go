// 输入框自动补全状态模型、@/$/斜杠触发器解析与候选项打分匹配算法。
package main

import (
	"path/filepath"
	"strings"
	"time"
	"unicode"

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
