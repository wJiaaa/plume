// page.go 渲染「设置 › 默认模型」主页面：页头、响应式错误横幅、对话与生成分组、功能与后台分组。
package defaultmodels

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit/modelpicker"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const pickerTriggerWidth = float32(220)

// BuildPage 渲染「设置 › 默认模型」页面主体（下拉弹层由 BuildOverlays 挂载至顶层 Overlay）。
func BuildPage(m locales.Messages, st *State, host Host) {
	if st == nil {
		return
	}
	st.mount(host)
	r := theme.Reader()
	readMsg := reactiveMessages(m)
	ink := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })
	inkMuted := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted })

	ui.Column().Key("default-models-page").Style(s.Width(s.Fill), s.Gap(theme.Space20)).Children(func() {
		ui.Column().Key("default-models-header").Style(s.Width(s.Fill), s.Gap(theme.Space4)).Children(func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space8)).Children(func() {
				ui.Icon(icons.Sliders).Style(s.Width(17), s.Height(17), s.TextColor(inkMuted), s.NoShrink(true))
				ui.Text(func() string { return readMsg().SettingsNavDefaultModels() }).Style(
					s.FontSize(theme.FontH2), s.FontWeight(theme.WeightSemibold), s.TextColor(ink),
				)
			})
			ui.Text(func() string { return readMsg().SettingsDefaultModelsSubtitle() }).Style(
				s.FontSize(theme.FontCaption), s.LineHeight(1.45), s.TextColor(inkMuted),
			)
		})

		ui.DynamicOn(st.actionErrSig.Get, func(errMsg string) {
			if errMsg == "" {
				return
			}
			feedback.Banner(feedback.BannerSpec{
				Key:    "default-models-error",
				Tone:   feedback.BannerDanger,
				Icon:   icons.CircleAlert,
				Detail: errMsg,
			})
		})

		buildReactiveSection(r, func() string { return readMsg().SettingsDefaultModelsCoreGroup() }, func() {
			buildDefaultChatRow(r, readMsg, st, host)
			buildDefaultImageRow(r, readMsg, st, host)
		})

		buildReactiveSection(r, func() string { return readMsg().SettingsDefaultModelsFeaturesGroup() }, func() {
			buildTitleModelRow(r, readMsg, st, host)
			buildMemoryModelRow(r, readMsg, st, host)
			buildSideChatModelRow(r, readMsg, st, host)
		})
	})
}

func buildReactiveSection(r ui.Reader[theme.Palette], titleFn func() string, rows func()) {
	inkMuted := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted })
	ui.Column().Style(s.Width(s.Fill), s.Gap(theme.Space8)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Padding(0, theme.Space2), s.Gap(theme.Space8)).Children(func() {
			ui.Text(titleFn).Style(s.FontSize(theme.FontSmall), s.FontWeight(theme.WeightMedium), s.Grow(1), s.MinWidth(0), s.TextColor(inkMuted))
		})
		ui.Column().Style(
			s.Width(s.Fill), s.BorderWidth(1), s.Gap(1), s.Overflow(s.Clip),
			theme.StyleOf(r, func(cur theme.Palette) s.Attr {
				return s.Of(s.Radius(cur.RCard), s.Background(cur.Card), s.BorderColor(cur.LineSoft))
			}),
		).Dividers(s.Rule{Width: 1, Color: s.Palette.Border}).Children(rows)
	})
}

func buildReactiveRow(r ui.Reader[theme.Palette], titleFn, detailFn func() string, control func()) {
	ink := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })
	inkFaint := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })
	ui.Row().Style(
		s.Width(s.Fill), s.Wrap(true), s.Padding(14, theme.Space16),
		s.GapX(theme.Space16), s.GapY(theme.Space10), s.Align(s.Center),
	).Children(func() {
		ui.Column().Style(s.Grow(1), s.Basis(180), s.MinWidth(0), s.MaxWidth(s.Percent(100)), s.Gap(3)).Children(func() {
			ui.Text(titleFn).Style(s.FontSize(theme.FontBody), s.FontWeight(theme.WeightMedium), s.TextColor(ink))
			if detailFn != nil {
				ui.Text(detailFn).Style(s.FontSize(theme.FontCaption), s.TextColor(inkFaint)).Selectable()
			}
		})
		if control != nil {
			ui.Box().Style(s.NoShrink(true), s.MaxWidth(s.Percent(100))).Children(control)
		}
	})
}

func buildDefaultChatRow(r ui.Reader[theme.Palette], readMsg func() locales.Messages, st *State, host Host) {
	chatOpts := func() []modelpicker.Option { return st.chatModelsOf(host) }
	buildReactiveRow(r,
		func() string { return readMsg().SettingsDefaultChatModelTitle() },
		func() string { return readMsg().SettingsDefaultChatModelDetail() },
		func() {
			ui.Show(func() bool {
				return len(chatOpts()) == 0 && st.chatModelSig.Get() == ""
			}, func() {
				buildEmptyModelsAction(readMsg, "defmodel-chat-open-models", func() string {
					return readMsg().SettingsDefaultChatModelNone()
				}, host.OnOpenModelsSettings)
			}, func() {
				modelpicker.BuildTrigger(&st.Chat, modelpicker.TriggerSpec{
					Key:                    "defmodel-chat-select",
					LabelFunc:              func() string { return readMsg().SettingsDefaultChatModelTitle() },
					SelectedFunc:           st.chatModelSig.Get,
					OptionsFunc:            chatOpts,
					FollowDefaultLabelFunc: func() string { return readMsg().SettingsDefaultChatModelNone() },
					Width:                  pickerTriggerWidth,
					DisabledFunc:           func() bool { return len(chatOpts()) == 0 },
					OnClick:                func() { st.ToggleSlot(SlotChat) },
				})
			})
		},
	)
}

func buildDefaultImageRow(r ui.Reader[theme.Palette], readMsg func() locales.Messages, st *State, host Host) {
	imageOpts := func() []modelpicker.Option { return st.imageModelsOf(host) }
	buildReactiveRow(r,
		func() string { return readMsg().SettingsImageModelTitle() },
		func() string { return readMsg().SettingsImageModelDetail() },
		func() {
			ui.Show(func() bool {
				return len(imageOpts()) == 0 && st.imageModelSig.Get() == ""
			}, func() {
				buildEmptyModelsAction(readMsg, "defmodel-image-open-models", func() string {
					return readMsg().SettingsImageModelNone()
				}, host.OnOpenModelsSettings)
			}, func() {
				modelpicker.BuildTrigger(&st.Image, modelpicker.TriggerSpec{
					Key:                    "defmodel-image-select",
					LabelFunc:              func() string { return readMsg().SettingsImageModelTitle() },
					SelectedFunc:           st.imageModelSig.Get,
					OptionsFunc:            imageOpts,
					FollowDefaultLabelFunc: func() string { return readMsg().SettingsImageModelAuto() },
					Width:                  pickerTriggerWidth,
					OnClick:                func() { st.ToggleSlot(SlotImage) },
				})
			})
		},
	)
}

func buildTitleModelRow(r ui.Reader[theme.Palette], readMsg func() locales.Messages, st *State, host Host) {
	chatOpts := func() []modelpicker.Option { return st.chatModelsOf(host) }
	buildReactiveRow(r,
		func() string { return readMsg().SettingsTitleModel() },
		func() string {
			m := readMsg()
			detail := m.SettingsTitleModelDesc()
			if !st.autoTitleEnabledOf(host) {
				detail = appendDetailHint(detail, m.SettingsTitleModelDisabledHint())
			}
			return detail
		},
		func() {
			modelpicker.BuildTrigger(&st.Title, modelpicker.TriggerSpec{
				Key:                    "defmodel-title-select",
				LabelFunc:              func() string { return readMsg().SettingsTitleModel() },
				SelectedFunc:           st.titleModelSig.Get,
				OptionsFunc:            chatOpts,
				FollowDefaultLabelFunc: func() string { return readMsg().SettingsTitleModelFollow() },
				Width:                  pickerTriggerWidth,
				DisabledFunc: func() bool {
					return len(chatOpts()) == 0 && st.titleModelSig.Get() == ""
				},
				OnClick: func() { st.ToggleSlot(SlotTitle) },
			})
		},
	)
}

func buildMemoryModelRow(r ui.Reader[theme.Palette], readMsg func() locales.Messages, st *State, host Host) {
	chatOpts := func() []modelpicker.Option { return st.chatModelsOf(host) }
	buildReactiveRow(r,
		func() string { return readMsg().SettingsMemoryModelTitle() },
		func() string {
			m := readMsg()
			detail := m.SettingsMemoryModelDetail()
			switch {
			case !st.memoryAvailableOf(host):
				detail = appendDetailHint(detail, m.SettingsMemoryModelUnavailable())
			case !st.memoryAutoEnabledOf(host):
				detail = appendDetailHint(detail, m.SettingsMemoryModelDisabledHint())
			}
			return detail
		},
		func() {
			modelpicker.BuildTrigger(&st.Memory, modelpicker.TriggerSpec{
				Key:                    "defmodel-memory-select",
				LabelFunc:              func() string { return readMsg().SettingsMemoryModelTitle() },
				SelectedFunc:           st.memoryModelSig.Get,
				OptionsFunc:            chatOpts,
				FollowDefaultLabelFunc: func() string { return readMsg().SettingsMemoryModelFollow() },
				Width:                  pickerTriggerWidth,
				DisabledFunc: func() bool {
					return !st.memoryAvailableOf(host) || (len(chatOpts()) == 0 && st.memoryModelSig.Get() == "")
				},
				OnClick: func() { st.ToggleSlot(SlotMemory) },
			})
		},
	)
}

func buildSideChatModelRow(r ui.Reader[theme.Palette], readMsg func() locales.Messages, st *State, host Host) {
	chatOpts := func() []modelpicker.Option { return st.chatModelsOf(host) }
	buildReactiveRow(r,
		func() string { return readMsg().SettingsSideChatModelTitle() },
		func() string {
			m := readMsg()
			detail := m.SettingsSideChatModelDetail()
			if !st.sideChatEnabledOf(host) {
				detail = appendDetailHint(detail, m.SettingsSideChatModelDisabledHint())
			}
			return detail
		},
		func() {
			modelpicker.BuildTrigger(&st.SideChat, modelpicker.TriggerSpec{
				Key:                    "defmodel-sidechat-select",
				LabelFunc:              func() string { return readMsg().SettingsSideChatModelTitle() },
				SelectedFunc:           st.sideChatModelSig.Get,
				OptionsFunc:            chatOpts,
				FollowDefaultLabelFunc: func() string { return readMsg().SettingsSideChatModelFollow() },
				Width:                  pickerTriggerWidth,
				DisabledFunc: func() bool {
					return len(chatOpts()) == 0 && st.sideChatModelSig.Get() == ""
				},
				OnClick: func() { st.ToggleSlot(SlotSideChat) },
			})
		},
	)
}

func buildEmptyModelsAction(readMsg func() locales.Messages, btnKey string, badgeTextFn func() string, onOpen func()) {
	ui.Row().Style(s.Gap(theme.Space8), s.Wrap(true), s.Align(s.Center)).Children(func() {
		ui.DynamicOn(badgeTextFn, func(badgeText string) {
			display.Badge(display.BadgeSpec{
				Text:     badgeText,
				Tone:     display.BadgeNeutral,
				FontSize: theme.FontMicro,
			})
		})
		if onOpen != nil {
			action.Button(action.ButtonSpec{
				Key:       btnKey,
				LabelFunc: func() string { return readMsg().SettingsDefaultModelsOpenProviders() },
				Tone:      action.ToneOutline,
				Size:      action.SizeSM,
				OnClick:   onOpen,
			})
		}
	})
}

func appendDetailHint(detail, hint string) string {
	d := strings.TrimSpace(detail)
	h := strings.TrimSpace(hint)
	if h == "" {
		return d
	}
	if d == "" {
		return h
	}
	return d + " · " + h
}
