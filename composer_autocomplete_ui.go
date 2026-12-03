// composer_autocomplete_ui.go 处理补全键盘/鼠标确认应用并渲染补全候选浮层。
package main

import (
	"github.com/egoist/mygo/ui"

	"plume/internal/locales"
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
			a.scrollAutocompleteActiveIntoView()
			return true
		}
	case ui.KeyDown:
		if key.Mods == 0 && len(a.ac.items) > 0 {
			a.ac.active = (a.ac.active + 1) % len(a.ac.items)
			a.scrollAutocompleteActiveIntoView()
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
		wasNew := a.currentID == ""
		key.SetText("")
		a.input = ""
		delete(a.drafts, a.currentID)
		if entry := a.sessionUIStore[a.currentID]; entry != nil {
			entry.draft = sessionDraft{}
		}
		a.openSession("")
		if wasNew {
			a.pendingDraft = ""
			a.pendingDraftSet = true
		}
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
		wasNew := a.currentID == ""
		a.input = ""
		delete(a.drafts, a.currentID)
		if entry := a.sessionUIStore[a.currentID]; entry != nil {
			entry.draft = sessionDraft{}
		}
		a.openSession("")
		if wasNew {
			a.pendingDraft = ""
			a.pendingDraftSet = true
		}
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
	m := locales.In(c.Locale())
	headerTitle := m.AcHeaderRefs()
	emptyText := m.AcEmptyRefs()
	switch a.ac.trigger.kind {
	case triggerSlash:
		headerTitle = m.AcGroupCommands()
		emptyText = m.AcEmptyCommands()
	case triggerDollar:
		headerTitle = m.AcGroupSkills()
		emptyText = m.AcEmptySkills()
	case triggerAt:
		if a.ac.fileCacheLoading && len(a.ac.items) == 0 {
			emptyText = m.AcScanningWorkspace()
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
				ui.Text(c, m.AcFooterHints()).FontSize(11).TextColor(p.inkFaint).SingleLine()
			})
		},
		body: func(card ui.Element) {
			if len(a.ac.items) == 0 {
				popoverMenuEmpty(c, emptyText, p)
				return
			}
			type acPtrState struct {
				init    bool
				trigger composerTrigger
				last    ui.Point
			}
			ptrSt := ui.Local(card, "ac-ptr-state", func() acPtrState { return acPtrState{} })
			if ptrSt.trigger != a.ac.trigger {
				ptrSt.init = false
				ptrSt.trigger = a.ac.trigger
			}
			pointerMoved := false
			if px, py, over := card.PointerPosition(); over {
				if !ptrSt.init {
					ptrSt.last = ui.Point{X: px, Y: py}
					ptrSt.init = true
				} else if dx, dy := px-ptrSt.last.X, py-ptrSt.last.Y; dx > 0.5 || dx < -0.5 || dy > 0.5 || dy < -0.5 {
					ptrSt.last = ui.Point{X: px, Y: py}
					pointerMoved = true
				}
			}
			lastGroupKey := ""
			for i, item := range a.ac.items {
				idx := i
				it := item
				if it.group != "" && it.groupKey != lastGroupKey {
					lastGroupKey = it.groupKey
					topPad := float32(4)
					if i > 0 {
						topPad = 8
					}
					popoverMenuSectionLabel(c, "ac-grp-"+it.groupKey, it.group, topPad, p)
				}
				popoverMenuItem(c, p, popoverMenuItemSpec{
					key:                   "ac-item-" + it.id,
					icon:                  it.icon,
					iconSize:              14,
					iconSlotWidth:         -1,
					title:                 it.title,
					subtitle:              it.subtitle,
					titleSize:             13,
					titleWeight:           500,
					badge:                 it.badge,
					active:                idx == a.ac.active,
					disableHoverHighlight: true,
					accentIconActive:      true,
					onHover: func() {
						if pointerMoved && a.ac.active != idx {
							a.ac.active = idx
							c.Invalidate()
						}
					},
					onClick: func() { a.applyAutocompleteFromClick(c, it) },
				})
			}
		},
	})
}

func (a *app) scrollAutocompleteActiveIntoView() {
	const estRowH float32 = 34
	const viewH float32 = 224
	top := float32(a.ac.active) * estRowH
	bot := top + estRowH
	if top < a.ac.scroll.Y {
		a.ac.scroll.Y = top
	} else if bot > a.ac.scroll.Y+viewH {
		a.ac.scroll.Y = max(float32(0), bot-viewH)
	}
}
