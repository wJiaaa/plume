// composer_autocomplete_ui.go 处理补全键盘/鼠标确认应用并渲染补全候选浮层。
package composer

import (
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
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

func (a *view) applyAutocompleteFromKey(key ui.TextKey, item state.AcItem) {
	trig := a.Ac.Trigger
	a.Ac.Open = false
	a.Ac.Items = nil
	switch item.Kind {
	case state.AcKindClear:
		wasNew := a.CurrentID == ""
		key.SetText("")
		a.Input = ""
		delete(a.Drafts, a.CurrentID)
		if entry := a.SessionUIStore[a.CurrentID]; entry != nil {
			entry.Draft = state.SessionDraft{}
		}
		a.Bus.OpenSession("")
		if wasNew {
			a.PendingDraft = ""
			a.PendingDraftSet = true
		}
	case state.AcKindPickFile:
		next, cur := replaceRuneRange(key.Text(), trig.StartRune, trig.EndRune, "")
		key.SetText(next)
		a.Ac.PendingCursor = cur
		a.Bus.AddAttachmentsFromDialog()
	default:
		next, cur := replaceRuneRange(key.Text(), trig.StartRune, trig.EndRune, item.Insert)
		key.SetText(next)
		a.Ac.PendingCursor = cur
	}
}

func (a *view) applyAutocompleteFromClick(c *ui.Context, item state.AcItem) {
	trig := a.Ac.Trigger
	a.Ac.Open = false
	a.Ac.Items = nil
	switch item.Kind {
	case state.AcKindClear:
		wasNew := a.CurrentID == ""
		a.Input = ""
		delete(a.Drafts, a.CurrentID)
		if entry := a.SessionUIStore[a.CurrentID]; entry != nil {
			entry.Draft = state.SessionDraft{}
		}
		a.Bus.OpenSession("")
		if wasNew {
			a.PendingDraft = ""
			a.PendingDraftSet = true
		}
	case state.AcKindPickFile:
		next, cur := replaceRuneRange(a.Input, trig.StartRune, trig.EndRune, "")
		a.Input = next
		a.PendingDraft = next
		a.PendingDraftSet = true
		a.Ac.PendingCursor = cur
		a.PendingFocus = true
		a.Bus.AddAttachmentsFromDialog()
	default:
		next, cur := replaceRuneRange(a.Input, trig.StartRune, trig.EndRune, item.Insert)
		a.Input = next
		a.PendingDraft = next
		a.PendingDraftSet = true
		a.Ac.PendingCursor = cur
		a.PendingFocus = true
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
	switch a.Ac.Trigger.Kind {
	case state.TriggerSlash:
		headerTitle = m.AcGroupCommands()
		emptyText = m.AcEmptyCommands()
	case state.TriggerDollar:
		headerTitle = m.AcGroupSkills()
		emptyText = m.AcEmptySkills()
	case state.TriggerAt:
		if a.Ac.FileCacheLoading && len(a.Ac.Items) == 0 {
			emptyText = m.AcScanningWorkspace()
		}
	}

	kit.Popover(c, p, kit.PopoverSpec{
		Key:          "composer-autocomplete",
		AnchorHandle: a.ComposerHandle,
		ColumnHandle: a.ChatPaneHandle,
		Placement:    kit.PopoverTop,
		Align:        kit.PopoverAlignStart,
		Width:        340,
		MaxHeight:    280,
		Role:         ui.RoleMenu,
		Label:        headerTitle,
		ScrollState:  &a.Ac.Scroll,
		HandleEscape: true,
		OnClose: func() {
			a.Ac.Dismissed = a.Ac.Trigger
			a.Ac.Open = false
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
				if it.Group != "" && it.GroupKey != lastGroupKey {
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
	const viewH float32 = 224
	top := float32(a.Ac.Active) * estRowH
	bot := top + estRowH
	if top < a.Ac.Scroll.Y {
		a.Ac.Scroll.Y = top
	} else if bot > a.Ac.Scroll.Y+viewH {
		a.Ac.Scroll.Y = max(float32(0), bot-viewH)
	}
}
