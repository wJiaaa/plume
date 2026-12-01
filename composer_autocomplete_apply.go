// 自动补全键盘导航与选中项回填输入框处理。
package main

import (
	"github.com/egoist/mygo/ui"
)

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
