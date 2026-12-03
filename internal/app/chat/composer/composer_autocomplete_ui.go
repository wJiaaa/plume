// composer_autocomplete_ui.go 处理补全键盘/鼠标确认应用并渲染补全候选浮层。
package composer

import (
	"strings"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/core/commands"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

func (a *view) handleAutocompleteTextKey(key ui.TextKey) bool {
	if !a.Ac.Open {
		return false
	}
	switch key.Key {
	case ui.KeyEscape:
		if key.Mods == 0 {
			a.Ac.Dismissed = a.Ac.Trigger
			a.Ac.Open = false
			a.Ac.SlashWasActive = false
			return true
		}
	case ui.KeyUp:
		if key.Mods == 0 && len(a.Ac.Items) > 0 {
			a.Ac.Active--
			if a.Ac.Active < 0 {
				a.Ac.Active = len(a.Ac.Items) - 1
			}
			a.scrollAutocompleteActiveIntoView()
			return true
		}
	case ui.KeyDown:
		if key.Mods == 0 && len(a.Ac.Items) > 0 {
			a.Ac.Active = (a.Ac.Active + 1) % len(a.Ac.Items)
			a.scrollAutocompleteActiveIntoView()
			return true
		}
	case ui.KeyTab, ui.KeyEnter:
		if key.Mods == 0 && len(a.Ac.Items) > 0 && a.Ac.Active >= 0 && a.Ac.Active < len(a.Ac.Items) {
			item := a.Ac.Items[a.Ac.Active]
			a.applyAutocompleteFromKey(key, item)
			return true
		}
	}
	return false
}

func completionInsertText(item state.AcItem) string {
	if item.Insert != "" {
		return item.Insert
	}
	switch item.Kind {
	case state.AcKindClear:
		return "/clear"
	case state.AcKindManage:
		return "/commands"
	}
	return ""
}

func itemCommandName(item state.AcItem) string {
	if item.CommandName != "" {
		return item.CommandName
	}
	switch item.Kind {
	case state.AcKindClear:
		return "clear"
	case state.AcKindManage:
		return "commands"
	}
	return ""
}

func (a *view) applyAutocompleteKeyInsert(key ui.TextKey, trig state.ComposerTrigger, item state.AcItem) {
	next, cur := applyCompletionInsert(key.Text(), trig.StartRune, trig.EndRune, completionInsertText(item))
	key.SetText(next)
	a.Ac.PendingCursor = cur
	if nextTrig := ParseComposerTrigger(next, cur); nextTrig.Kind != state.TriggerNone {
		a.Ac.Dismissed = nextTrig
	}
}

func (a *view) applyAutocompleteFromKey(key ui.TextKey, item state.AcItem) {
	trig := a.Ac.Trigger
	a.Ac.Open = false
	a.Ac.Items = nil
	a.Ac.SlashWasActive = false

	// Tab 始终仅补全填词（除本机文件选择动作外），不直接触发发送或内置命令动作。
	if key.Key == ui.KeyTab {
		if item.Kind == state.AcKindPickFile {
			next, cur := replaceRuneRange(key.Text(), trig.StartRune, trig.EndRune, "")
			key.SetText(next)
			a.Ac.PendingCursor = cur
			a.Bus.AddAttachmentsFromDialog()
			return
		}
		a.applyAutocompleteKeyInsert(key, trig, item)
		return
	}

	switch item.Kind {
	case state.AcKindClear, state.AcKindManage, state.AcKindCommand:
		entries := kit.SlashCommandEntries(locales.In(i18n.Locale()), a.Ac.Commands)
		if resolved, ok := commands.ResolveEntry(entries, trig.Query); ok &&
			strings.EqualFold(resolved.Name, itemCommandName(item)) {
			a.Ac.Dismissed = trig
			a.Bus.SubmitComposer(key.Text(), false, key.SetText)
			return
		}
		a.applyAutocompleteKeyInsert(key, trig, item)
	case state.AcKindPickFile:
		next, cur := replaceRuneRange(key.Text(), trig.StartRune, trig.EndRune, "")
		key.SetText(next)
		a.Ac.PendingCursor = cur
		a.Bus.AddAttachmentsFromDialog()
	default:
		a.applyAutocompleteKeyInsert(key, trig, item)
	}
}

func (a *view) applyAutocompleteFromClick(c *ui.Context, item state.AcItem) {
	trig := a.Ac.Trigger
	a.Ac.Open = false
	a.Ac.Items = nil
	a.Ac.SlashWasActive = false
	switch item.Kind {
	case state.AcKindPickFile:
		next, cur := replaceRuneRange(a.Input, trig.StartRune, trig.EndRune, "")
		a.Input = next
		a.PendingDraft = next
		a.PendingDraftSet = true
		a.Ac.PendingCursor = cur
		a.PendingFocus = true
		a.Bus.AddAttachmentsFromDialog()
	default:
		next, cur := applyCompletionInsert(a.Input, trig.StartRune, trig.EndRune, completionInsertText(item))
		a.Input = next
		a.PendingDraft = next
		a.PendingDraftSet = true
		a.Ac.PendingCursor = cur
		a.PendingFocus = true
		if nextTrig := ParseComposerTrigger(next, cur); nextTrig.Kind != state.TriggerNone {
			a.Ac.Dismissed = nextTrig
		}
	}
	if c != nil {
		a.InputHandle.Focus(c)
	}
}

func (a *view) buildComposerAutocompletePopover(c *ui.Context, p theme.Palette) {
	if !a.Ac.Open {
		return
	}
	m := locales.In(c.Locale())
	headerTitle := m.AcHeaderRefs()
	emptyText := m.AcEmptyRefs()
	popWidth := float32(340)
	maxH := float32(280)
	switch a.Ac.Trigger.Kind {
	case state.TriggerSlash:
		headerTitle = m.AcGroupCommands()
		emptyText = m.AcEmptyCommands()
		maxH = 340
		if bw := a.ComposerHandle.Bounds(c).W; bw > 0 {
			popWidth = bw
		}
	case state.TriggerDollar:
		headerTitle = m.AcGroupSkills()
		emptyText = m.AcEmptySkills()
		maxH = 340
		if bw := a.ComposerHandle.Bounds(c).W; bw > 0 {
			popWidth = bw
		}
	case state.TriggerAt:
		if a.Ac.FileCacheLoading && len(a.Ac.Items) == 0 {
			emptyText = m.AcScanningWorkspace()
		}
	}
	showGroups := a.Ac.Trigger.Kind != state.TriggerSlash || a.Ac.Trigger.Query == ""

	kit.Popover(c, p, kit.PopoverSpec{
		Key:          "composer-autocomplete",
		AnchorHandle: a.ComposerHandle,
		ColumnHandle: a.ChatPaneHandle,
		Placement:    kit.PopoverTop,
		Align:        kit.PopoverAlignStart,
		Width:        popWidth,
		MaxHeight:    maxH,
		Role:         ui.RoleMenu,
		Label:        headerTitle,
		ScrollState:  &a.Ac.Scroll,
		HandleEscape: a.InputHandle.Focused(c),
		OnClose: func() {
			a.Ac.Dismissed = a.Ac.Trigger
			a.Ac.Open = false
			a.Ac.SlashWasActive = false
		},
		Header: func() {
			ui.Row(c.Key("ac-header")).FillWidth().Padding(8, 10, 6, 10).AlignItems(ui.Center).
				BorderWidth(0, 0, 1, 0).BorderColor(p.LineSoft).Children(func() {
				ui.Text(c, headerTitle).FontSize(11.5).FontWeight(500).TextColor(p.InkFaint).SingleLine()
				ui.Spacer(c)
				ui.Text(c, m.AcFooterHints()).FontSize(11).TextColor(p.InkFaint).SingleLine()
			})
		},
		Body: func(card ui.Element) {
			if len(a.Ac.Items) == 0 {
				kit.PopoverMenuEmpty(c, emptyText, p)
				return
			}
			type acPtrState struct {
				init    bool
				trigger state.ComposerTrigger
				last    ui.Point
			}
			ptrSt := ui.Local(card, "ac-ptr-state", func() acPtrState { return acPtrState{} })
			if ptrSt.trigger != a.Ac.Trigger {
				ptrSt.init = false
				ptrSt.trigger = a.Ac.Trigger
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
			for i, item := range a.Ac.Items {
				idx := i
				it := item
				if showGroups && it.Group != "" && it.GroupKey != lastGroupKey {
					lastGroupKey = it.GroupKey
					topPad := float32(4)
					if i > 0 {
						topPad = 8
					}
					kit.PopoverMenuSectionLabel(c, "ac-grp-"+it.GroupKey, it.Group, topPad, p)
				}
				kit.PopoverMenuItem(c, p, kit.PopoverMenuItemSpec{
					Key:                   "ac-item-" + it.Id,
					Icon:                  it.Icon,
					IconSize:              14,
					IconSlotWidth:         -1,
					Title:                 it.Title,
					Subtitle:              it.Subtitle,
					TitleSize:             13,
					TitleWeight:           500,
					Badge:                 it.Badge,
					Active:                idx == a.Ac.Active,
					DisableHoverHighlight: true,
					AccentIconActive:      true,
					OnHover: func() {
						if pointerMoved && a.Ac.Active != idx {
							a.Ac.Active = idx
							c.Invalidate()
						}
					},
					OnClick: func() { a.applyAutocompleteFromClick(c, it) },
				})
			}
		},
	})
}

func (a *view) scrollAutocompleteActiveIntoView() {
	const estRowH float32 = 34
	viewH := float32(224)
	if a.Ac.Trigger.Kind == state.TriggerSlash || a.Ac.Trigger.Kind == state.TriggerDollar {
		viewH = 270
	}
	top := float32(a.Ac.Active) * estRowH
	bot := top + estRowH
	if top < a.Ac.Scroll.Y {
		a.Ac.Scroll.Y = top
	} else if bot > a.Ac.Scroll.Y+viewH {
		a.Ac.Scroll.Y = max(float32(0), bot-viewH)
	}
}
