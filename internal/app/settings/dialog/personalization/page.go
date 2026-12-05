// page.go 渲染「设置 › 个性化」三段主体：全局自定义指令（带 2s 已保存反馈）、身份与准则预设列表、以及 5 档语气偏好。
package personalization

import (
	"fmt"
	"strings"
	"time"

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
func BuildPage(c *ui.Context, p theme.Palette, m locales.Messages, st *State, host Host) {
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

	ui.Column(c.Key("pers-page")).FillWidth().Gap(theme.Space24).Children(func() {
		buildInstructionsSection(c, p, m, st, host)
		buildPresetsSection(c, p, m, st, host)
		buildToneSection(c, p, m, st, host)
	})
}

func buildInstructionsSection(c *ui.Context, p theme.Palette, m locales.Messages, st *State, host Host) {
	dirty := st.InstructionsDraft != host.GlobalInstructions
	now := c.Now()
	remaining := savedFeedbackDuration - now.Sub(st.InstructionsSavedAt)
	showSaved := !dirty && !st.InstructionsSavedAt.IsZero() && remaining > 0
	if showSaved {
		// 使用一次性定时器在 2s 结束时回切默认态，避免满帧空转重绘。
		c.After(remaining)
	}

	ui.Column(c.Key("pers-inst-sec")).FillWidth().Gap(theme.Space10).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space12).Children(func() {
			ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
				ui.Text(c, m.PersonalizationInstructionsTitle()).FontSize(theme.FontH2).FontWeight(theme.WeightSemibold).TextColor(p.Ink)
				ui.Text(c, m.PersonalizationGlobalRules()).FontSize(theme.FontCaption).TextColor(p.InkMuted)
			})
			if showSaved {
				ui.Row(c.Key("pers-inst-saved")).Height(theme.HeightMD).Padding(0, theme.Space10).Gap(theme.Space4).
					AlignItems(ui.Center).Radius(p.RBtn).Background(p.Ok.Alpha(0.12)).Children(func() {
					ui.Icon(c, icons.Check).Size(13, 13).TextColor(p.Ok)
					ui.Text(c, m.CommonSaved()).FontSize(theme.FontControl).FontWeight(theme.WeightMedium).TextColor(p.Ok)
				})
			} else {
				action.Button(c, p, action.ButtonSpec{
					Key:      "pers-inst-save",
					Label:    m.CommonSave(),
					Tone:     action.TonePrimary,
					Size:     action.SizeMD,
					Disabled: !dirty,
					OnClick: func() {
						st.InstructionsError = ""
						if host.SaveInstructions != nil {
							if err := host.SaveInstructions(st.InstructionsDraft); err != nil {
								st.InstructionsError = err.Error()
								return
							}
						}
						st.InstructionsSavedAt = c.Now()
					},
				})
			}
		})

		box := ui.Box(c.Key("pers-inst-box")).FillWidth().Padding(theme.Space10, theme.Space12).
			Radius(p.RCard).Background(p.Card)
		border := p.LineSoft
		if st.InstructionsError != "" {
			border = p.Danger
		} else if st.InstructionsHandle.Focused(c) || box.Hovered() {
			border = p.InkFaint.Alpha(0.55)
		}
		p.HoverWith(box.Border(1, border), motion.FieldFocus())
		box.Children(func() {
			ta := ui.TextAreaBase(c.Key("pers-inst-input"), &st.InstructionsDraft).
				FillWidth().MinHeight(140).MaxHeight(280).
				Font("monospace").FontSize(theme.FontControl).LineHeight(1.5).
				TextColor(p.Ink).Placeholder(m.PersonalizationSampleRules()).
				Bind(&st.InstructionsHandle).
				ContextMenu(func(menu *ui.Menu) { menu.EditItems() })
			layout.ProtectInnerScroll(c, ta)
			if ta.Changed() {
				st.InstructionsSavedAt = time.Time{}
				st.InstructionsError = ""
			}
		})

		if st.InstructionsError != "" {
			ui.Text(c, st.InstructionsError).FontSize(theme.FontCaption).TextColor(p.Danger)
		}

		ui.Row(c).FillWidth().AlignItems(ui.Start).Gap(theme.Space6).Children(func() {
			ui.Icon(c, icons.Info).Size(13, 13).TextColor(p.InkFaint).Margin(2, 0, 0, 0).Shrink(0)
			ui.Text(c, m.PersonalizationCustomDetail()).FontSize(theme.FontCaption).LineHeight(1.45).TextColor(p.InkMuted).Grow(1).MinWidth(0)
		})
	})
}

func buildPresetsSection(c *ui.Context, p theme.Palette, m locales.Messages, st *State, host Host) {
	view := st.PresetsView

	ui.Column(c.Key("pers-presets-sec")).FillWidth().Gap(theme.Space10).Children(func() {
		ui.Column(c).FillWidth().Gap(2).Children(func() {
			ui.Text(c, m.PromptPresetsTitle()).FontSize(theme.FontH2).FontWeight(theme.WeightSemibold).TextColor(p.Ink)
			ui.Text(c, m.PromptPresetsIntro()).FontSize(theme.FontCaption).LineHeight(1.45).TextColor(p.InkMuted)
		})

		if view.Problem != nil {
			msg := m.PromptPresetProblemMissing()
			if view.Problem.Reason == "invalid" {
				msg = m.PromptPresetProblemInvalid()
			}
			feedback.Banner(c, p, feedback.BannerSpec{
				Key:    "pers-preset-problem",
				Tone:   feedback.BannerInfo,
				Detail: msg,
			})
		}
		if st.PresetsError != "" {
			feedback.Banner(c, p, feedback.BannerSpec{
				Key:    "pers-preset-err",
				Tone:   feedback.BannerDanger,
				Detail: st.PresetsError,
			})
		}

		ui.Column(c.Key("pers-presets-card")).FillWidth().Radius(p.RCard).Background(p.Card).Border(1, p.LineSoft).Clip().Children(func() {
			for idx, rawItem := range view.Presets {
				item := rawItem
				buildPresetRow(c, p, m, st, host, item, item.ID == view.Selected, idx > 0)
			}

			addBtn := ui.ButtonBase(c.Key("pers-preset-create")).FillWidth().Height(theme.HeightLG).
				Padding(0, theme.Space16).AlignItems(ui.Center).Cursor(ui.CursorPointer).
				Label(m.PromptPresetCreate()).BorderWidth(1, 0, 0, 0).BorderColor(p.LineSoft)
			bg := ui.Transparent
			if addBtn.Hovered() {
				bg = p.CardHover
			}
			p.Hover(addBtn.Background(bg))
			addBtn.Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(theme.Space6).Children(func() {
					ui.Icon(c, icons.Plus).Size(14, 14).TextColor(p.InkMuted)
					ui.Text(c, m.PromptPresetCreate()).FontSize(theme.FontControl).FontWeight(theme.WeightMedium).TextColor(p.Ink)
				})
			})
			addBtn.OnClick(func() {
				st.PresetsError = ""
				st.OpenNewEditor(m.PromptPresetNewTitle())
			})
		})
	})
}

func buildPresetRow(c *ui.Context, p theme.Palette, m locales.Messages, st *State, host Host, item prompt.PresetItem, selected, topDivider bool) {
	row := ui.Row(c.Key("pers-preset-row-"+item.ID)).FillWidth().Padding(theme.Space12, theme.Space16).
		AlignItems(ui.Center).Gap(theme.Space12)
	if topDivider {
		row.BorderWidth(1, 0, 0, 0).BorderColor(p.LineSoft)
	}
	hovered := row.Hovered()
	bg := ui.Transparent
	if hovered {
		bg = p.CardHover.Alpha(0.6)
	}
	p.Hover(row.Background(bg))

	row.Children(func() {
		pick := ui.ButtonBase(c.Key("pers-preset-pick-" + item.ID)).Grow(1).MinWidth(0).Clip().
			AlignItems(ui.Start).Cursor(ui.CursorPointer).Label(presetDisplayName(item, m))
		pick.Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Start).Gap(theme.Space10).Children(func() {
				// 单选圆点指示器
				dotOuter := ui.Box(c).Size(16, 16).Margin(2, 0, 0, 0).Radius(8).Shrink(0).Center()
				if selected {
					dotOuter.Border(1.5, p.Accent).Children(func() {
						ui.Box(c).Size(8, 8).Radius(4).Background(p.Accent)
					})
				} else {
					dotOuter.Border(1.5, p.Line)
				}

				ui.Column(c).Grow(1).MinWidth(0).Gap(3).Children(func() {
					ui.Row(c).AlignItems(ui.Center).Gap(theme.Space6).Wrap().Children(func() {
						ui.Text(c, presetDisplayName(item, m)).FontSize(theme.FontControl).FontWeight(theme.WeightMedium).TextColor(p.Ink)
						kindLabel := m.PromptPresetCustom()
						if item.Builtin {
							kindLabel = m.PromptPresetBuiltin()
						}
						display.Badge(c, p, display.BadgeSpec{Text: kindLabel, Tone: display.BadgeNeutral})
						if item.Modified {
							display.Badge(c, p, display.BadgeSpec{Text: m.PromptPresetModified(), Tone: display.BadgeInfo})
						}
						if selected {
							display.Badge(c, p, display.BadgeSpec{Text: m.PromptPresetInUse(), Tone: display.BadgeSuccess})
						}
					})
					ui.Text(c, presetDetailLine(item, m)).FontSize(theme.FontCaption).TextColor(p.InkMuted).SingleLine()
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
				return
			}
			if host.LoadPresets != nil {
				st.PresetsView = host.LoadPresets()
			}
		})

		// 右侧操作按钮：编辑 / 复制 / 恢复默认(已修改内置) / 删除(自定义)
		buildPresetRowActions(c, p, m, st, item)
	})
}

func buildPresetRowActions(c *ui.Context, p theme.Palette, m locales.Messages, st *State, item prompt.PresetItem) {
	ui.Row(c.Key("pers-preset-acts-" + item.ID)).AlignItems(ui.Center).Gap(theme.Space4).Shrink(0).Children(func() {
		action.IconButton(c, p, action.IconSpec{
			Key:      "pers-preset-edit-" + item.ID,
			Icon:     icons.Pencil,
			Label:    m.PromptPresetEdit(),
			Tooltip:  m.PromptPresetEdit(),
			Size:     26,
			IconSize: 13,
			Tone:     action.IconToneMuted,
			OnClick: func() {
				st.PresetsError = ""
				st.OpenEditEditor(item, m.PromptPresetEditTitle(presetDisplayName(item, m)))
			},
		})
		action.IconButton(c, p, action.IconSpec{
			Key:      "pers-preset-copy-" + item.ID,
			Icon:     icons.Copy,
			Label:    m.PromptPresetCopy(),
			Tooltip:  m.PromptPresetCopy(),
			Size:     26,
			IconSize: 13,
			Tone:     action.IconToneMuted,
			OnClick: func() {
				st.PresetsError = ""
				st.OpenCopyEditor(item, m.PromptPresetCopyName(presetDisplayName(item, m)), m.PromptPresetNewTitle())
			},
		})
		if item.Builtin && item.Modified {
			action.IconButton(c, p, action.IconSpec{
				Key:      "pers-preset-reset-" + item.ID,
				Icon:     icons.RotateCcw,
				Label:    m.PromptPresetReset(),
				Tooltip:  m.PromptPresetReset(),
				Size:     26,
				IconSize: 13,
				Tone:     action.IconToneMuted,
				OnClick: func() {
					cp := item
					st.ResetTarget = &cp
				},
			})
		}
		if !item.Builtin {
			action.IconButton(c, p, action.IconSpec{
				Key:      "pers-preset-del-" + item.ID,
				Icon:     icons.Trash2,
				Label:    m.PromptPresetRemove(),
				Tooltip:  m.PromptPresetRemove(),
				Size:     26,
				IconSize: 13,
				Tone:     action.IconToneDangerHover,
				OnClick: func() {
					cp := item
					st.DeleteTarget = &cp
				},
			})
		}
	})
}

func buildToneSection(c *ui.Context, p theme.Palette, m locales.Messages, st *State, host Host) {
	curTone := host.Tone
	if curTone == "" {
		curTone = prompt.ToneFriendly
	}
	ui.Column(c.Key("pers-tone-sec")).FillWidth().Gap(theme.Space10).Children(func() {
		ui.Column(c).FillWidth().Gap(2).Children(func() {
			ui.Text(c, m.PersonalizationToneSection()).FontSize(theme.FontH2).FontWeight(theme.WeightSemibold).TextColor(p.Ink)
			ui.Text(c, m.PersonalizationToneIntro()).FontSize(theme.FontCaption).TextColor(p.InkMuted)
		})

		ui.Row(c.Key("pers-tone-card")).FillWidth().Wrap().Padding(theme.Space12, theme.Space16).
			AlignItems(ui.Center).GapX(theme.Space12).GapY(theme.Space10).Radius(p.RCard).Background(p.Card).Border(1, p.LineSoft).Children(func() {
			ui.Column(c).Grow(1).Basis(180).MinWidth(0).MaxWidthPercent(100).Gap(2).Children(func() {
				ui.Text(c, m.PersonalizationToneTitle()).FontSize(theme.FontControl).FontWeight(theme.WeightMedium).TextColor(p.Ink)
				ui.Text(c, m.PersonalizationToneDetail()).FontSize(theme.FontCaption).TextColor(p.InkMuted)
			})
			form.Select(c, p, form.SelectSpec{
				Key:    "pers-tone-select",
				Label:  m.PersonalizationToneTitle(),
				Value:  toneLabel(curTone, m),
				Width:  210,
				Open:   st.ToneMenuOpen,
				Anchor: &st.ToneAnchor,
				OnClick: func() {
					st.ToneMenuOpen = !st.ToneMenuOpen
				},
			})
		})
	})
}

func presetDisplayName(item prompt.PresetItem, m locales.Messages) string {
	switch item.ID {
	case "general":
		return m.PromptPresetGeneral()
	case "coding":
		return m.PromptPresetCoding()
	default:
		if strings.TrimSpace(item.Name) != "" {
			return item.Name
		}
		return fmt.Sprintf("Preset %s", item.ID)
	}
}

func presetDetailLine(item prompt.PresetItem, m locales.Messages) string {
	switch item.ID {
	case "general":
		return m.PromptPresetGeneralDetail()
	case "coding":
		return m.PromptPresetCodingDetail()
	default:
		line, _, _ := strings.Cut(strings.TrimSpace(item.Identity), "\n")
		return strings.TrimSpace(line)
	}
}

func toneLabel(t prompt.Tone, m locales.Messages) string {
	switch t {
	case prompt.ToneProfessional:
		return m.ToneProfessional()
	case prompt.ToneConcise:
		return m.ToneTerse()
	case prompt.ToneCandid:
		return m.ToneBlunt()
	case prompt.ToneHumorous:
		return m.TonePlayful()
	default:
		return m.ToneWarm()
	}
}
