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
	"plume/internal/ui/molecules/table"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const pickerTriggerWidth = float32(280)

// BuildPage 渲染「设置 › 默认模型」页面主体（下拉弹层由 BuildOverlays 挂载至顶层 Overlay）。
func BuildPage(st *State, host Host) {
	if st == nil {
		return
	}
	r := theme.Reader()

	ui.Column().Key("default-models-page").Style(s.Width(s.Fill), s.Gap(theme.Space20)).Children(func() {
		table.PageHeader(table.PageHeaderSpec{
			Key:      "default-models-header",
			Icon:     icons.Sliders,
			Title:    locales.SettingsNavDefaultModels,
			Subtitle: locales.SettingsDefaultModelsSubtitle,
		})

		ui.DynamicOn(st.WatchActionError, func(errMsg string) {
			if errMsg == "" {
				return
			}
			feedback.Banner(feedback.BannerSpec{
				Key:    "default-models-error",
				Tone:   feedback.BannerDanger,
				Icon:   icons.CircleAlert,
				Detail: func() string { return errMsg },
			})
		})

		table.SectionBlock(locales.SettingsDefaultModelsCoreGroup, nil, func() {
			buildDefaultChatRow(r, st, host)
			buildDefaultImageRow(r, st, host)
		})

		table.SectionBlock(locales.SettingsDefaultModelsFeaturesGroup, nil, func() {
			buildTitleModelRow(r, st, host)
			buildMemoryModelRow(r, st, host)
			buildSideChatModelRow(r, st, host)
		})
	})
}

func buildReactiveRow(_ ui.Reader[theme.Palette], icon *ui.SVG, titleFn, detailFn func() string, control func()) {
	table.SettingRow(icon, titleFn, detailFn, control)
}

func chatEffortSpecOf(host Host) *modelpicker.EffortSpec {
	if host.ChatThinkingOptions == nil {
		return nil
	}
	return &modelpicker.EffortSpec{
		Options:    host.ChatThinkingOptions,
		SelectedID: host.ChatThinkingEffort,
		OnSelect:   host.OnSelectChatEffort,
	}
}

func buildDefaultChatRow(r ui.Reader[theme.Palette], st *State, host Host) {
	chatOpts := func() []modelpicker.Option { return chatModelsOf(host) }
	readChatID := func() string { return defaultChatModelOf(host) }
	chatEffort := chatEffortSpecOf(host)
	buildReactiveRow(r, icons.MessageSquare,
		locales.SettingsDefaultChatModelTitle,
		locales.SettingsDefaultChatModelDetail,
		func() {
			ui.Show(func() bool {
				return len(chatOpts()) == 0 && readChatID() == ""
			}, func() {
				buildEmptyModelsAction("defmodel-chat-open-models", locales.SettingsDefaultChatModelNone, host.OnOpenModelsSettings)
			}, func() {
				modelpicker.BuildTrigger(&st.Chat, modelpicker.TriggerSpec{
					Key:                "defmodel-chat-select",
					Label:              locales.SettingsDefaultChatModelTitle,
					SelectedID:         readChatID,
					Options:            chatOpts,
					FollowDefaultLabel: locales.SettingsDefaultChatModelNone,
					Effort:             chatEffort,
					Width:              pickerTriggerWidth,
					Disabled:           func() bool { return len(chatOpts()) == 0 },
					OnClick:            func() { st.ToggleSlot(SlotChat) },
				})
			})
		},
	)
}

func buildDefaultImageRow(r ui.Reader[theme.Palette], st *State, host Host) {
	imageOpts := func() []modelpicker.Option { return imageModelsOf(host) }
	readImageID := func() string { return defaultImageModelOf(host) }
	buildReactiveRow(r, icons.Image,
		locales.SettingsImageModelTitle,
		locales.SettingsImageModelDetail,
		func() {
			ui.Show(func() bool {
				return len(imageOpts()) == 0 && readImageID() == ""
			}, func() {
				buildEmptyModelsAction("defmodel-image-open-models", locales.SettingsImageModelNone, host.OnOpenModelsSettings)
			}, func() {
				modelpicker.BuildTrigger(&st.Image, modelpicker.TriggerSpec{
					Key:                "defmodel-image-select",
					Label:              locales.SettingsImageModelTitle,
					SelectedID:         readImageID,
					Options:            imageOpts,
					FollowDefaultLabel: locales.SettingsImageModelAuto,
					Width:              pickerTriggerWidth,
					OnClick:            func() { st.ToggleSlot(SlotImage) },
				})
			})
		},
	)
}

func buildTitleModelRow(r ui.Reader[theme.Palette], st *State, host Host) {
	chatOpts := func() []modelpicker.Option { return chatModelsOf(host) }
	readTitleID := func() string { return titleModelOf(host) }
	buildReactiveRow(r, icons.Sparkles,
		locales.SettingsTitleModel,
		func() string {
			detail := locales.SettingsTitleModelDesc()
			if !autoTitleEnabledOf(host) {
				detail = appendDetailHint(detail, locales.SettingsTitleModelDisabledHint())
			}
			return detail
		},
		func() {
			modelpicker.BuildTrigger(&st.Title, modelpicker.TriggerSpec{
				Key:                "defmodel-title-select",
				Label:              locales.SettingsTitleModel,
				SelectedID:         readTitleID,
				Options:            chatOpts,
				FollowDefaultLabel: locales.SettingsTitleModelFollow,
				Width:              pickerTriggerWidth,
				Disabled: func() bool {
					return len(chatOpts()) == 0 && readTitleID() == ""
				},
				OnClick: func() { st.ToggleSlot(SlotTitle) },
			})
		},
	)
}

func buildMemoryModelRow(r ui.Reader[theme.Palette], st *State, host Host) {
	chatOpts := func() []modelpicker.Option { return chatModelsOf(host) }
	readMemoryID := func() string { return memoryModelOf(host) }
	buildReactiveRow(r, icons.Brain,
		locales.SettingsMemoryModelTitle,
		func() string {
			detail := locales.SettingsMemoryModelDetail()
			switch {
			case !memoryAvailableOf(host):
				detail = appendDetailHint(detail, locales.SettingsMemoryModelUnavailable())
			case !memoryAutoEnabledOf(host):
				detail = appendDetailHint(detail, locales.SettingsMemoryModelDisabledHint())
			}
			return detail
		},
		func() {
			modelpicker.BuildTrigger(&st.Memory, modelpicker.TriggerSpec{
				Key:                "defmodel-memory-select",
				Label:              locales.SettingsMemoryModelTitle,
				SelectedID:         readMemoryID,
				Options:            chatOpts,
				FollowDefaultLabel: locales.SettingsMemoryModelFollow,
				Width:              pickerTriggerWidth,
				Disabled: func() bool {
					return !memoryAvailableOf(host) || (len(chatOpts()) == 0 && readMemoryID() == "")
				},
				OnClick: func() { st.ToggleSlot(SlotMemory) },
			})
		},
	)
}

func buildSideChatModelRow(r ui.Reader[theme.Palette], st *State, host Host) {
	chatOpts := func() []modelpicker.Option { return chatModelsOf(host) }
	readSideChatID := func() string { return sideChatModelOf(host) }
	buildReactiveRow(r, icons.Columns,
		locales.SettingsSideChatModelTitle,
		func() string {
			detail := locales.SettingsSideChatModelDetail()
			if !sideChatEnabledOf(host) {
				detail = appendDetailHint(detail, locales.SettingsSideChatModelDisabledHint())
			}
			return detail
		},
		func() {
			modelpicker.BuildTrigger(&st.SideChat, modelpicker.TriggerSpec{
				Key:                "defmodel-sidechat-select",
				Label:              locales.SettingsSideChatModelTitle,
				SelectedID:         readSideChatID,
				Options:            chatOpts,
				FollowDefaultLabel: locales.SettingsSideChatModelFollow,
				Width:              pickerTriggerWidth,
				Disabled: func() bool {
					return len(chatOpts()) == 0 && readSideChatID() == ""
				},
				OnClick: func() { st.ToggleSlot(SlotSideChat) },
			})
		},
	)
}

func buildEmptyModelsAction(btnKey string, badgeTextFn func() string, onOpen func()) {
	ui.Row().Style(s.Gap(theme.Space8), s.Wrap(true), s.Align(s.Center)).Children(func() {
		display.Badge(display.BadgeSpec{
			Text:     badgeTextFn,
			Tone:     display.BadgeNeutral,
			FontSize: theme.FontMicro,
		})
		if onOpen != nil {
			action.Button(action.ButtonSpec{
				Key:     btnKey,
				Label:   locales.SettingsDefaultModelsOpenProviders,
				Tone:    action.ToneOutline,
				Size:    action.SizeSM,
				OnClick: onOpen,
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
