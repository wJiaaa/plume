// composer_autocomplete_ui.go 处理补全键盘/鼠标确认应用并渲染补全候选浮层。
package app

import (
	"strings"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"

	"plume/internal/commands"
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
			a.ac.slashWasActive = false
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

func completionInsertText(item acItem) string {
	if item.insert != "" {
		return item.insert
	}
	switch item.kind {
	case acKindClear:
		return "/clear"
	case acKindManage:
		return "/commands"
	}
	return ""
}

func itemCommandName(item acItem) string {
	if item.commandName != "" {
		return item.commandName
	}
	switch item.kind {
	case acKindClear:
		return "clear"
	case acKindManage:
		return "commands"
	}
	return ""
}

func (a *app) applyAutocompleteKeyInsert(key ui.TextKey, trig composerTrigger, item acItem) {
	next, cur := applyCompletionInsert(key.Text(), trig.startRune, trig.endRune, completionInsertText(item))
	key.SetText(next)
	a.ac.pendingCursor = cur
	if nextTrig := parseComposerTrigger(next, cur); nextTrig.kind != triggerNone {
		a.ac.dismissed = nextTrig
	}
}

func (a *app) applyAutocompleteFromKey(key ui.TextKey, item acItem) {
	trig := a.ac.trigger
	a.ac.open = false
	a.ac.items = nil
	a.ac.slashWasActive = false

	// Tab 始终仅补全填词（除本机文件选择动作外），不直接触发发送或内置命令动作。
	if key.Key == ui.KeyTab {
		if item.kind == acKindPickFile {
			next, cur := replaceRuneRange(key.Text(), trig.startRune, trig.endRune, "")
			key.SetText(next)
			a.ac.pendingCursor = cur
			a.addAttachmentsFromDialog()
			return
		}
		a.applyAutocompleteKeyInsert(key, trig, item)
		return
	}

	switch item.kind {
	case acKindClear, acKindManage, acKindCommand:
		entries := slashCommandEntries(locales.In(i18n.Locale()), a.ac.commands)
		if resolved, ok := commands.ResolveEntry(entries, trig.query); ok &&
			strings.EqualFold(resolved.Name, itemCommandName(item)) {
			a.ac.dismissed = trig
			a.submitComposer(key.Text(), false, key.SetText)
			return
		}
		a.applyAutocompleteKeyInsert(key, trig, item)
	case acKindPickFile:
		next, cur := replaceRuneRange(key.Text(), trig.startRune, trig.endRune, "")
		key.SetText(next)
		a.ac.pendingCursor = cur
		a.addAttachmentsFromDialog()
	default:
		a.applyAutocompleteKeyInsert(key, trig, item)
	}
}

func (a *app) applyAutocompleteFromClick(c *ui.Context, item acItem) {
	trig := a.ac.trigger
	a.ac.open = false
	a.ac.items = nil
	a.ac.slashWasActive = false
	switch item.kind {
	case acKindPickFile:
		next, cur := replaceRuneRange(a.input, trig.startRune, trig.endRune, "")
		a.input = next
		a.pendingDraft = next
		a.pendingDraftSet = true
		a.ac.pendingCursor = cur
		a.pendingFocus = true
		a.addAttachmentsFromDialog()
	default:
		next, cur := applyCompletionInsert(a.input, trig.startRune, trig.endRune, completionInsertText(item))
		a.input = next
		a.pendingDraft = next
		a.pendingDraftSet = true
		a.ac.pendingCursor = cur
		a.pendingFocus = true
		if nextTrig := parseComposerTrigger(next, cur); nextTrig.kind != triggerNone {
			a.ac.dismissed = nextTrig
		}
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
	popWidth := float32(340)
	maxH := float32(280)
	switch a.ac.trigger.kind {
	case triggerSlash:
		headerTitle = m.AcGroupCommands()
		emptyText = m.AcEmptyCommands()
		maxH = 340
		if bw := a.composerHandle.Bounds(c).W; bw > 0 {
			popWidth = bw
		}
	case triggerDollar:
		headerTitle = m.AcGroupSkills()
		emptyText = m.AcEmptySkills()
		maxH = 340
		if bw := a.composerHandle.Bounds(c).W; bw > 0 {
			popWidth = bw
		}
	case triggerAt:
		if a.ac.fileCacheLoading && len(a.ac.items) == 0 {
			emptyText = m.AcScanningWorkspace()
		}
	}
	showGroups := a.ac.trigger.kind != triggerSlash || a.ac.trigger.query == ""

	a.buildPopover(c, p, popoverSpec{
		key:          "composer-autocomplete",
		anchorHandle: a.composerHandle,
		columnHandle: a.chatPaneHandle,
		placement:    popoverTop,
		align:        popoverAlignStart,
		width:        popWidth,
		maxHeight:    maxH,
		role:         ui.RoleMenu,
		label:        headerTitle,
		scrollState:  &a.ac.scroll,
		handleEscape: a.inputHandle.Focused(c),
		onClose: func() {
			a.ac.dismissed = a.ac.trigger
			a.ac.open = false
			a.ac.slashWasActive = false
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
				if showGroups && it.group != "" && it.groupKey != lastGroupKey {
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
	viewH := float32(224)
	if a.ac.trigger.kind == triggerSlash || a.ac.trigger.kind == triggerDollar {
		viewH = 270
	}
	top := float32(a.ac.active) * estRowH
	bot := top + estRowH
	if top < a.ac.scroll.Y {
		a.ac.scroll.Y = top
	} else if bot > a.ac.scroll.Y+viewH {
		a.ac.scroll.Y = max(float32(0), bot-viewH)
	}
}
