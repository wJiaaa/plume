// page.go 渲染「设置 › 个性化」三段主体：全局自定义指令（带 2s 已保存反馈）、身份与准则预设列表、以及 5 档语气偏好。
package personalization

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

	"plume/internal/core/agent/prompt"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const savedFeedbackDuration = 2 * time.Second

// BuildPage 渲染「设置 › 个性化」主内容区（浮层弹窗由 BuildOverlays 挂载）。
func BuildPage(p theme.Palette, m locales.Messages, st *State, host Host) {
	if st == nil {
		return
	}
	if !st.InstructionsLoaded {
		st.InstructionsDraft = host.GlobalInstructions
		st.InstructionsLoaded = true
	}
	if !st.PresetsLoaded && host.LoadPresets != nil {
		st.PresetsView = host.LoadPresets()
		st.PresetsLoaded = true
	}
	st.ensureSignals(host)
	ui.OnCleanup(st.cancelSavedFeedback)

	ui.Column().Key("pers-page").Style(s.Width(s.Fill), s.Gap(theme.Space24)).Children(func() {
		buildInstructionsSection(p, m, st, host)
		buildPresetsSection(p, m, st, host)
		buildToneSection(p, m, st, host)
	})
}

func buildInstructionsSection(p theme.Palette, m locales.Messages, st *State, host Host) {
	c := ui.Current()
	dirtyMemo := ui.NewMemo(func() bool {
		return st.instDraftSig.Get() != st.instCommittedSig.Get()
	})
	showSavedMemo := ui.NewMemo(func() bool {
		return !dirtyMemo.Get() && st.instSavedSig.Get()
	})

	type headerBtnState struct {
		showSaved bool
		dirty     bool
	}
	headerState := ui.NewMemo(func() headerBtnState {
		return headerBtnState{showSaved: showSavedMemo.Get(), dirty: dirtyMemo.Get()}
	})

	ui.Column().Key("pers-inst-sec").Style(s.Width(s.Fill), s.Gap(theme.Space10)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space12)).Children(func() {
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
				ui.Text(m.PersonalizationInstructionsTitle()).Style(s.FontSize(theme.FontH2), s.FontWeight(theme.WeightSemibold), s.TextColor(p.Ink))
				ui.Text(m.PersonalizationGlobalRules()).Style(s.FontSize(theme.FontCaption), s.TextColor(p.InkMuted))
			})
			ui.DynamicOn(headerState.Get, func(hs headerBtnState) {
				if hs.showSaved {
					ui.Row().Key("pers-inst-saved").Style(
						s.Height(theme.HeightMD), s.Padding(0, theme.Space10), s.Gap(theme.Space4),
						s.Align(s.Center), s.Radius(p.RBtn), s.Background(p.Ok.Alpha(0.12)),
					).Children(func() {
						ui.Icon(icons.Check).Style(s.Width(13), s.Height(13), s.TextColor(p.Ok))
						ui.Text(m.CommonSaved()).Style(s.FontSize(theme.FontControl), s.FontWeight(theme.WeightMedium), s.TextColor(p.Ok))
					})
					return
				}
				action.Button(p, action.ButtonSpec{
					Key:      "pers-inst-save",
					Label:    m.CommonSave(),
					Tone:     action.TonePrimary,
					Size:     action.SizeMD,
					Disabled: !hs.dirty,
					OnClick: func() {
						draft := st.instDraftSig.Peek()
						st.InstructionsDraft = draft
						st.InstructionsError = ""
						st.instErrSig.Set("")
						if host.SaveInstructions != nil {
							if err := host.SaveInstructions(draft); err != nil {
								st.InstructionsError = err.Error()
								st.instErrSig.Set(st.InstructionsError)
								return
							}
						}
						st.InstructionsSavedAt = c.Now()
						st.instCommittedSig.Set(draft)
						st.cancelSavedFeedback()
						st.instSavedSig.Set(true)
						st.cancelSavedTimer = c.After(savedFeedbackDuration, func() {
							st.cancelSavedTimer = nil
							st.instSavedSig.Set(false)
						})
					},
				})
			})
		})

		hasErr := func() bool { return st.instErrSig.Get() != "" }
		box := ui.Box().Key("pers-inst-box").Style(
			s.Width(s.Fill), s.Padding(theme.Space10, theme.Space12),
			s.Radius(p.RCard), s.Background(p.Card),
			s.BorderWidth(1), s.BorderColor(p.LineSoft),
			s.Hover(s.BorderColor(p.InkFaint.Alpha(0.55))),
			s.FocusWithin(s.BorderColor(p.InkFaint.Alpha(0.55))),
			s.When(hasErr, s.BorderColor(p.Danger)),
			theme.HoverWithAttr(motion.FieldFocusSpec(), p.Animating),
		)
		box.Children(func() {
			ta := ui.TextAreaBase(st.instDraftSig).
				Placeholder(m.PersonalizationSampleRules()).
				OnChange(func() {
					st.InstructionsDraft = st.instDraftSig.Peek()
					st.InstructionsSavedAt = time.Time{}
					st.cancelSavedFeedback()
					if st.InstructionsError != "" {
						st.InstructionsError = ""
						st.instErrSig.Set("")
					}
				})
			el := ta.Key("pers-inst-input").
				Style(
					s.Width(s.Fill), s.MinHeight(140), s.MaxHeight(280),
					s.Font("monospace"), s.FontSize(theme.FontControl), s.LineHeight(1.5),
					s.TextColor(p.Ink),
				).
				Ref(&st.InstructionsHandle).
				ContextMenu(func(menu *ui.Menu) { menu.EditItems() })
			layout.ProtectInnerScroll(el)
		})

		ui.Show(hasErr, func() {
			ui.Text(st.instErrSig).Style(s.FontSize(theme.FontCaption), s.TextColor(p.Danger))
		})

		ui.Row().Style(s.Width(s.Fill), s.Align(s.Start), s.Gap(theme.Space6)).Children(func() {
			ui.Icon(icons.Info).Style(s.Width(13), s.Height(13), s.TextColor(p.InkFaint), s.Margin(2, 0, 0, 0), s.NoShrink(true))
			ui.Text(m.PersonalizationCustomDetail()).Style(s.FontSize(theme.FontCaption), s.LineHeight(1.45), s.TextColor(p.InkMuted), s.Grow(1), s.MinWidth(0))
		})
	})
}

func buildPresetsSection(p theme.Palette, m locales.Messages, st *State, host Host) {
	ui.Column().Key("pers-presets-sec").Style(s.Width(s.Fill), s.Gap(theme.Space10)).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
			ui.Text(m.PromptPresetsTitle()).Style(s.FontSize(theme.FontH2), s.FontWeight(theme.WeightSemibold), s.TextColor(p.Ink))
			ui.Text(m.PromptPresetsIntro()).Style(s.FontSize(theme.FontCaption), s.LineHeight(1.45), s.TextColor(p.InkMuted))
		})

		ui.Dynamic(func() {
			_ = st.presetsRev.Get()
			view := st.PresetsView

			if view.Problem != nil {
				msg := m.PromptPresetProblemMissing()
				if view.Problem.Reason == "invalid" {
					msg = m.PromptPresetProblemInvalid()
				}
				feedback.Banner(p, feedback.BannerSpec{
					Key:    "pers-preset-problem",
					Tone:   feedback.BannerInfo,
					Detail: msg,
				})
			}
			if st.PresetsError != "" {
				feedback.Banner(p, feedback.BannerSpec{
					Key:    "pers-preset-err",
					Tone:   feedback.BannerDanger,
					Detail: st.PresetsError,
				})
			}

			ui.Column().Key("pers-presets-card").Style(
				s.Width(s.Fill), s.Radius(p.RCard), s.Background(p.Card),
				s.BorderWidth(1), s.BorderColor(p.LineSoft), s.Overflow(s.Clip),
			).Children(func() {
				for idx, rawItem := range view.Presets {
					item := rawItem
					buildPresetRow(p, m, st, host, item, item.ID == view.Selected, idx > 0)
				}

				addBtn := ui.ButtonBase().Key("pers-preset-create").Style(
					s.Width(s.Fill), s.Height(theme.HeightLG), s.Padding(0, theme.Space16),
					s.Align(s.Center), s.Cursor(s.CursorPointer),
					s.BorderColor(p.LineSoft), s.BorderWidth(1, 0, 0, 0),
					s.Background(s.Transparent),
					s.Hover(s.Background(p.CardHover)),
					theme.HoverAttr(p.Animating),
				).Label(m.PromptPresetCreate())
				addBtn.Children(func() {
					ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space6)).Children(func() {
						ui.Icon(icons.Plus).Style(s.Width(14), s.Height(14), s.TextColor(p.InkMuted))
						ui.Text(m.PromptPresetCreate()).Style(s.FontSize(theme.FontControl), s.FontWeight(theme.WeightMedium), s.TextColor(p.Ink))
					})
				})
				addBtn.OnClick(func() {
					if st.PresetsError != "" {
						st.PresetsError = ""
						st.notifyPresets()
					}
					st.OpenNewEditor(m.PromptPresetNewTitle())
				})
			})
		})
	})
}

func buildPresetRow(p theme.Palette, m locales.Messages, st *State, host Host, item prompt.PresetItem, selected, topDivider bool) {
	rowAttrs := []s.Attr{
		s.Width(s.Fill), s.Padding(theme.Space12, theme.Space16),
		s.Align(s.Center), s.Gap(theme.Space12),
		s.Background(s.Transparent),
		s.Hover(s.Background(p.CardHover.Alpha(0.6))),
		theme.HoverAttr(p.Animating),
	}
	if topDivider {
		rowAttrs = append(rowAttrs, s.BorderWidth(1, 0, 0, 0), s.BorderColor(p.LineSoft))
	}
	row := ui.Row().Key("pers-preset-row-" + item.ID).Style(rowAttrs...)

	row.Children(func() {
		pick := ui.ButtonBase().Key("pers-preset-pick-"+item.ID).Style(
			s.Grow(1), s.MinWidth(0), s.Overflow(s.Clip), s.Align(s.Start), s.Cursor(s.CursorPointer),
		).Label(presetDisplayName(item, m))
		pick.Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Start), s.Gap(theme.Space10)).Children(func() {
				// 单选圆点指示器
				dotBorder := p.Line
				if selected {
					dotBorder = p.Accent
				}
				dotOuter := ui.Box().Style(
					s.Width(16), s.Height(16), s.Margin(2, 0, 0, 0), s.Radius(8),
					s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center),
					s.BorderWidth(1.5), s.BorderColor(dotBorder),
				)
				if selected {
					dotOuter.Children(func() {
						ui.Box().Style(s.Width(8), s.Height(8), s.Radius(4), s.Background(p.Accent))
					})
				}

				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(3)).Children(func() {
					ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space6), s.Wrap(true)).Children(func() {
						ui.Text(presetDisplayName(item, m)).Style(s.FontSize(theme.FontControl), s.FontWeight(theme.WeightMedium), s.TextColor(p.Ink))
						kindLabel := m.PromptPresetCustom()
						if item.Builtin {
							kindLabel = m.PromptPresetBuiltin()
						}
						display.Badge(p, display.BadgeSpec{Text: kindLabel, Tone: display.BadgeNeutral})
						if item.Modified {
							display.Badge(p, display.BadgeSpec{Text: m.PromptPresetModified(), Tone: display.BadgeInfo})
						}
						if selected {
							display.Badge(p, display.BadgeSpec{Text: m.PromptPresetInUse(), Tone: display.BadgeSuccess})
						}
					})
					ui.Text(presetDetailLine(item, m)).Style(s.FontSize(theme.FontCaption), s.TextColor(p.InkMuted), s.SingleLine(true))
				})
			})
		})
		pick.OnClick(func() {
			if selected || host.SelectPreset == nil {
				return
			}
			st.PresetsError = ""
			if err := host.SelectPreset(item.ID); err != nil {
				st.PresetsError = m.PromptPresetActionFailed(err.Error())
				st.notifyPresets()
				return
			}
			if host.LoadPresets != nil {
				st.PresetsView = host.LoadPresets()
			}
			st.notifyPresets()
		})

		// 右侧操作按钮：编辑 / 复制 / 恢复默认(已修改内置) / 删除(自定义)
		buildPresetRowActions(p, m, st, item)
	})
}

func buildPresetRowActions(p theme.Palette, m locales.Messages, st *State, item prompt.PresetItem) {
	ui.Row().Key("pers-preset-acts-"+item.ID).Style(s.Align(s.Center), s.Gap(theme.Space4), s.NoShrink(true)).Children(func() {
		action.IconButton(p, action.IconSpec{
			Key:      "pers-preset-edit-" + item.ID,
			Icon:     icons.Pencil,
			Label:    m.PromptPresetEdit(),
			Tooltip:  m.PromptPresetEdit(),
			Size:     26,
			IconSize: 13,
			Tone:     action.IconToneMuted,
			OnClick: func() {
				if st.PresetsError != "" {
					st.PresetsError = ""
					st.notifyPresets()
				}
				st.OpenEditEditor(item, m.PromptPresetEditTitle(presetDisplayName(item, m)))
			},
		})
		action.IconButton(p, action.IconSpec{
			Key:      "pers-preset-copy-" + item.ID,
			Icon:     icons.Copy,
			Label:    m.PromptPresetCopy(),
			Tooltip:  m.PromptPresetCopy(),
			Size:     26,
			IconSize: 13,
			Tone:     action.IconToneMuted,
			OnClick: func() {
				if st.PresetsError != "" {
					st.PresetsError = ""
					st.notifyPresets()
				}
				st.OpenCopyEditor(item, m.PromptPresetCopyName(presetDisplayName(item, m)), m.PromptPresetNewTitle())
			},
		})
		if item.Builtin && item.Modified {
			action.IconButton(p, action.IconSpec{
				Key:      "pers-preset-reset-" + item.ID,
				Icon:     icons.RotateCcw,
				Label:    m.PromptPresetReset(),
				Tooltip:  m.PromptPresetReset(),
				Size:     26,
				IconSize: 13,
				Tone:     action.IconToneMuted,
				OnClick: func() {
					cp := item
					st.setResetTarget(&cp)
				},
			})
		}
		if !item.Builtin {
			action.IconButton(p, action.IconSpec{
				Key:      "pers-preset-del-" + item.ID,
				Icon:     icons.Trash2,
				Label:    m.PromptPresetRemove(),
				Tooltip:  m.PromptPresetRemove(),
				Size:     26,
				IconSize: 13,
				Tone:     action.IconToneDangerHover,
				OnClick: func() {
					cp := item
					st.setDeleteTarget(&cp)
				},
			})
		}
	})
}

func buildToneSection(p theme.Palette, m locales.Messages, st *State, _ Host) {
	ui.Column().Key("pers-tone-sec").Style(s.Width(s.Fill), s.Gap(theme.Space10)).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
			ui.Text(m.PersonalizationToneSection()).Style(s.FontSize(theme.FontH2), s.FontWeight(theme.WeightSemibold), s.TextColor(p.Ink))
			ui.Text(m.PersonalizationToneIntro()).Style(s.FontSize(theme.FontCaption), s.TextColor(p.InkMuted))
		})

		ui.Row().Key("pers-tone-card").Style(
			s.Width(s.Fill), s.Wrap(true), s.Padding(theme.Space12, theme.Space16),
			s.Align(s.Center), s.GapX(theme.Space12), s.GapY(theme.Space10),
			s.Radius(p.RCard), s.Background(p.Card), s.BorderWidth(1), s.BorderColor(p.LineSoft),
		).Children(func() {
			ui.Column().Style(s.Grow(1), s.Basis(180), s.MinWidth(0), s.MaxWidth(s.Percent(100)), s.Gap(2)).Children(func() {
				ui.Text(m.PersonalizationToneTitle()).Style(s.FontSize(theme.FontControl), s.FontWeight(theme.WeightMedium), s.TextColor(p.Ink))
				ui.Text(m.PersonalizationToneDetail()).Style(s.FontSize(theme.FontCaption), s.TextColor(p.InkMuted))
			})
			form.Select(p, form.SelectSpec{
				Key:       "pers-tone-select",
				Label:     m.PersonalizationToneTitle(),
				ValueFunc: func() string { return toneLabel(st.toneSig.Get(), m) },
				Width:     210,
				Open:      st.toneMenuOpenSig,
				Ref:       &st.ToneAnchor,
				OnClick: func() {
					st.setToneMenuOpen(!st.ToneMenuOpen)
				},
			})
		})
	})
}
