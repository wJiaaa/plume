// page.go 渲染「设置 › 个性化」三段主体：全局自定义指令（带 2s 已保存反馈）、身份与准则预设列表入口与 5 档语气偏好。
package personalization

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/core/agent/prompt"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/engines/markdown"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/molecules/table"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const savedFeedbackDuration = 2 * time.Second

var allToneChoices = []prompt.Tone{
	prompt.ToneFriendly,
	prompt.ToneProfessional,
	prompt.ToneConcise,
	prompt.ToneCandid,
	prompt.ToneHumorous,
}

// BuildPage 渲染「设置 › 个性化」主内容区（模态弹窗由 BuildOverlays 挂载）。
func BuildPage(st *State, host Host) {
	if st == nil {
		return
	}
	st.mount(host)
	ui.OnCleanup(st.cancelSavedFeedback)
	ui.Watch(st.toneMenuOpenSig.Get, func(open, _ bool) {
		st.ToneMenuOpen = open
	})

	ui.Column().Key("pers-page").Style(s.Width(s.Fill), s.Gap(22)).Children(func() {
		table.PageHeader(table.PageHeaderSpec{
			Key:      "pers-header",
			Icon:     icons.Sparkles,
			Title:    locales.SettingsNavPersonalization,
			Subtitle: locales.SettingsPersonalizationSubtitle,
		})
		buildInstructionsSection(st, host)
		buildPresetsSection(st, host)
		buildToneSection(st, host)
	})
}

const (
	instructionsMinHeight = float32(140)
	instructionsMaxHeight = float32(280)
)

func buildInstructionsSection(st *State, host Host) {
	c := ui.Current()
	r := theme.Reader()

	dirtyMemo := ui.NewMemo(func() bool {
		return st.instDraftSig.Get() != host.readGlobalInstructions()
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

	previewing := ui.NewSignal(false)
	ui.Column().Key("pers-inst-sec").Style(s.Width(s.Fill), s.Gap(theme.Space8)).Children(func() {
		table.SectionHeader(locales.PersonalizationInstructionsTitle, func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space6)).Children(func() {
				form.MarkdownPreviewToggle(form.MarkdownPreviewToggleSpec{
					Key: "pers-inst-preview", Previewing: previewing, Value: st.instDraftSig,
					PreviewLabel: locales.MdPreviewShow, EditLabel: locales.KnowEdit,
				})
				ui.DynamicOn(headerState.Get, func(hs headerBtnState) {
					if hs.showSaved {
						ui.Row().Key("pers-inst-saved").Style(
							s.Height(theme.HeightMD), s.Padding(0, theme.Space10), s.Gap(theme.Space4),
							s.Align(s.Center),
							theme.StyleOf(r, func(cur theme.Palette) s.Attr {
								return s.Of(s.Radius(cur.RBtn), s.Background(cur.Ok.Alpha(0.12)))
							}),
						).Children(func() {
							ui.Icon(icons.Check).Style(s.Width(13), s.Height(13), s.TextColor(s.Palette.Success))
							ui.Text(locales.CommonSaved).Style(s.FontSize(theme.FontControl), s.FontWeight(theme.WeightMedium), s.TextColor(s.Palette.Success))
						})
						return
					}
					action.Button(action.ButtonSpec{
						Key:      "pers-inst-save",
						Label:    locales.CommonSave,
						Tone:     action.TonePrimary,
						Size:     action.SizeMD,
						Disabled: func() bool { return !hs.dirty },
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
		})

		hasErr := func() bool { return st.instErrSig.Get() != "" }
		_, input := form.MarkdownArea(form.MarkdownAreaSpec{
			TextAreaSpec: form.TextAreaSpec{
				BoxKey:      "pers-inst-box",
				InputKey:    "pers-inst-input",
				Value:       st.instDraftSig,
				Placeholder: locales.PersonalizationSampleRules,
				MinLines:    6,
				MaxLines:    14,
				FontSize:    theme.FontControl,
				LineHeight:  1.5,
				PadX:        theme.Space12,
				PadY:        theme.Space10,
				Ref:         &st.InstructionsHandle,
				OnChange: func(draft string) {
					st.InstructionsDraft = draft
					st.InstructionsSavedAt = time.Time{}
					st.cancelSavedFeedback()
					if st.InstructionsError != "" {
						st.InstructionsError = ""
						st.instErrSig.Set("")
					}
				},
			},
			Previewing: previewing,
			Preview: func(progress float32) {
				ui.Column().Key("pers-inst-reading-box").Style(
					s.Width(s.Fill), s.MinHeight(instructionsMinHeight), s.BorderWidth(1), s.Overflow(s.Clip),
					theme.StyleOf(r, func(cur theme.Palette) s.Attr {
						return s.Of(s.Radius(cur.RCard), s.Background(cur.Input), s.BorderColor(cur.Line))
					}),
				).Children(func() {
					markdown.ReadingPane(markdown.ReadingPaneSpec{
						Key: "pers-inst-reading", Source: st.instDraftSig.Get, Padding: theme.Space12, Progress: progress,
						Height: instructionsMaxHeight, Surface: func(cur theme.Palette) s.Color { return cur.Input },
					})
				})
			},
		})
		input.Style(
			s.MinHeight(instructionsMinHeight), s.MaxHeight(instructionsMaxHeight), s.Font("monospace"),
			theme.StyleOf(r, func(cur theme.Palette) s.Attr {
				return s.Of(s.Radius(cur.RCard), s.When(hasErr, s.BorderColor(cur.Danger)))
			}),
		)

		ui.Show(hasErr, func() {
			ui.Text(st.instErrSig).Style(s.FontSize(theme.FontCaption), s.TextColor(s.Palette.Danger))
		})
	})
}

func buildToneSection(st *State, host Host) {
	r := theme.Reader()

	ui.Column().Key("pers-tone-sec").Style(s.Width(s.Fill), s.Gap(theme.Space8)).Children(func() {
		table.SectionHeader(locales.PersonalizationToneSection, nil)

		ui.Row().Key("pers-tone-card").Style(
			s.Width(s.Fill), s.Wrap(true), s.Padding(theme.Space12, theme.Space16),
			s.Align(s.Center), s.GapX(theme.Space12), s.GapY(theme.Space10), s.BorderWidth(1),
			table.SectionCardStyle(r),
		).Children(func() {
			ui.Column().Style(s.Grow(1), s.Basis(180), s.MinWidth(0), s.MaxWidth(s.Percent(100)), s.Gap(2)).Children(func() {
				ui.Text(locales.PersonalizationToneTitle).Style(s.FontSize(theme.FontControl), s.FontWeight(theme.WeightMedium), s.TextColor(s.Palette.Text))
				ui.Text(locales.PersonalizationToneDetail).Style(s.FontSize(theme.FontCaption), s.TextColor(s.Palette.TextMuted))
			})
			form.SelectMenu(form.SelectMenuSpec{
				Select: form.SelectSpec{
					Key:   "pers-tone-select",
					Value: func() string { return toneLabel(host.readTone()) },
					Width: 210,
				},
				Open:      st.toneMenuOpenSig,
				MenuWidth: 220,
				Align:     overlay.AlignEnd,
				Options: func() []form.SelectOption {
					cur := ui.Untrack(host.readTone)
					opts := make([]form.SelectOption, 0, len(allToneChoices))
					for _, tc := range allToneChoices {
						tone := tc
						opts = append(opts, form.SelectOption{
							Key:      "pers-tone-opt-" + string(tone),
							Title:    toneLabel(tone),
							Selected: cur == tone,
							OnClick: func() {
								st.ToneMenuOpen = false
								if host.SelectTone != nil {
									host.SelectTone(tone)
								}
							},
						})
					}
					return opts
				},
			}).Label(locales.PersonalizationToneTitle)
		})
	})
}
