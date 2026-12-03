// composer_autocomplete.go 定义输入框 @/#// 自动补全类型、光标触发词解析与缓存失效。
package composer

import (
	"plume/internal/app/state"
	"time"
	"unicode"
)

// composer_autocomplete.go 实现输入框的 @ 引用（工作区文件/目录、历史会话、本机文件选择）、
// / 命令（内置 /clear 与本地 Markdown 命令展开）和 $ 技能补全浮层。

const (
	acSourceProject  = "project"
	acSourcePersonal = "personal"
)

const (
	acCacheTTL   = 8 * time.Second
	acMaxFiles   = 2500
	acMaxResults = 40
)

// parseComposerTrigger 检查光标前的词元是否处于 / 命令、@ 引用或 $ 技能补全上下文中。
// cursorRunes 为 rune 偏移；若 < 0 则默认位于文本末尾。
func ParseComposerTrigger(text string, cursorRunes int) state.ComposerTrigger {
	runes := []rune(text)
	if cursorRunes < 0 || cursorRunes > len(runes) {
		cursorRunes = len(runes)
	}
	if cursorRunes == 0 {
		return state.ComposerTrigger{}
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
			return state.ComposerTrigger{
				Kind:      state.TriggerSlash,
				StartRune: leading,
				EndRune:   cursorRunes,
				Query:     string(runes[leading+1 : cursorRunes]),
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
			kind := state.TriggerAt
			if ch == '$' {
				kind = state.TriggerDollar
			}
			return state.ComposerTrigger{
				Kind:      kind,
				StartRune: wordStart,
				EndRune:   cursorRunes,
				Query:     string(runes[wordStart+1 : cursorRunes]),
			}
		}
	}
	return state.ComposerTrigger{}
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

func (a *view) invalidateAutocompleteCaches() {
	a.Ac.FileCacheKey = ""
	a.Ac.FileCacheAt = time.Time{}
	a.Ac.ExtCacheKey = ""
	a.Ac.ExtCacheAt = time.Time{}
	a.Ac.CachedItemsValid = false
}
