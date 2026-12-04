// composer_autocomplete.go 定义输入框 @/#// 自动补全类型、光标触发词解析与缓存失效。
package composer

import (
	"plume/internal/app/state"
	"time"
	"unicode"

	"github.com/egoist/mygo/ui/richtext"
)

// composer_autocomplete.go 实现输入框的 @ 引用（工作区文件/目录、历史会话、本机文件选择）、
// / 命令（内置 /clear、/commands 与本地 Markdown 命令展开）和 $ 技能补全浮层。

const (
	acSourceProject  = "project"
	acSourcePersonal = "personal"
)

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

func isAutocompleteBreakRune(r rune) bool {
	return unicode.IsSpace(r) || r == richtext.ObjectReplacement
}

// ParseComposerTrigger 检查光标前的词元是否处于 / 命令、@ 引用或 $ 技能补全上下文中。
// cursorRunes 为 rune 偏移；若 < 0 则默认位于文本末尾。
func ParseComposerTrigger(text string, cursorRunes int) state.ComposerTrigger {
	runes := []rune(text)
	if cursorRunes < 0 || cursorRunes > len(runes) {
		cursorRunes = len(runes)
	}
	if cursorRunes == 0 {
		return state.ComposerTrigger{}
	}
	// 光标紧贴后续非空白且非内联芯片字符时不弹补全，避免在词中编辑时误弹。
	if cursorRunes < len(runes) && !isAutocompleteBreakRune(runes[cursorRunes]) {
		return state.ComposerTrigger{}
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
			return state.ComposerTrigger{
				Kind:      state.TriggerSlash,
				StartRune: leading,
				EndRune:   cursorRunes,
				Query:     string(runes[leading+1 : cursorRunes]),
			}
		}
	}

	// 2. 光标所在词元开头的 @ 或 $（其前必须是行首、空白或内联芯片，避免 email 等误触发；行内代码中不触发 $）。
	wordStart := cursorRunes
	for wordStart > 0 && !isAutocompleteBreakRune(runes[wordStart-1]) {
		wordStart--
	}
	if wordStart < cursorRunes {
		ch := runes[wordStart]
		if ch == '@' || (ch == '$' && !inInlineCode) {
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

// completionInsertReplacement 根据被替换段后是否紧跟空白决定是否追加尾随空格。
func completionInsertReplacement(text string, endRune int, baseInsert string) string {
	runes := []rune(text)
	end := min(max(endRune, 0), len(runes))
	if end >= len(runes) || !unicode.IsSpace(runes[end]) {
		return baseInsert + " "
	}
	return baseInsert
}

// applyCompletionInsert 替换补全区间：若被替换段之后紧跟空白字符则不重复追加空格，否则追加一个空格。
func applyCompletionInsert(text string, startRune, endRune int, baseInsert string) (next string, cursorRunes int) {
	rep := completionInsertReplacement(text, endRune, baseInsert)
	return replaceRuneRange(text, startRune, endRune, rep)
}

func (a *view) invalidateAutocompleteCaches() {
	a.Ac.FileCacheKey = ""
	a.Ac.FileCacheAt = time.Time{}
	a.Ac.FileCacheLoading = false
	a.Ac.FileCacheGen++
	a.Ac.Files = nil
	a.Ac.ExtCacheKey = ""
	a.Ac.ExtCacheAt = time.Time{}
	a.Ac.ExtCacheLoading = false
	a.Ac.ExtCacheGen++
	a.Ac.Commands = nil
	a.Ac.Skills = nil
	a.Ac.CachedItemsValid = false
	for _, sw := range a.SessionWindows {
		if sw != nil {
			sw.ArgHint = state.SessionWindowArgHintCache{}
		}
	}
}

// clearComposerTextOnly 仅清空输入文本、历史游标与补全浮层，保留当前已挂接的附件与引文。
func (a *view) clearComposerTextOnly(setText func(string)) {
	if setText != nil {
		setText("")
	} else {
		a.PendingDraft = ""
		a.PendingDraftSet = true
	}
	a.Input = ""
	a.Ac.Open = false
	a.Ac.Items = nil
	a.Ac.SlashWasActive = false
	a.InputHistoryCursor = -1
	a.InputHistoryBackup = ""
	if len(a.Attachments) > 0 || len(a.Quotes) > 0 {
		if a.Drafts == nil {
			a.Drafts = map[string]state.SessionDraft{}
		}
		atts := make([]state.PendingAttachment, len(a.Attachments))
		copy(atts, a.Attachments)
		qs := make([]state.DraftQuote, len(a.Quotes))
		copy(qs, a.Quotes)
		draft := state.SessionDraft{Attachments: atts, Quotes: qs}
		a.Drafts[a.CurrentID] = draft
		a.SessionUIEntryFor(a.CurrentID).Draft = draft
	} else {
		delete(a.Drafts, a.CurrentID)
		if entry := a.SessionUIStore[a.CurrentID]; entry != nil {
			entry.Draft = state.SessionDraft{}
		}
	}
	if a.CurrentID != "" {
		a.Bus.PushDraftToSessionWindow(a.CurrentID, "")
	}
}

func (a *view) clearComposerDraft(setText func(string)) {
	a.Attachments = nil
	a.AttachmentChips.Reset()
	a.Quotes = nil
	a.QuotePreviewID = ""
	a.clearComposerTextOnly(setText)
}
