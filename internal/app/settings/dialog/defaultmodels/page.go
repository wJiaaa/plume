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
func BuildPage(m locales.Messages, st *State, host Host) {
	if st == nil {
		return
	}
	r := theme.Reader()
	readMsg := reactiveMessages(m)

	ui.Column().Key("default-models-page").Style(s.Width(s.Fill), s.Gap(theme.Space20)).Children(func() {
		table.PageHeader(table.PageHeaderSpec{
			Key:      "default-models-header",
			Icon:     icons.Sliders,
			Title:    func() string { return readMsg().SettingsNavDefaultModels() },
			Subtitle: func() string { return readMsg().SettingsDefaultModelsSubtitle() },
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

		table.SectionBlock(func() string { return readMsg().SettingsDefaultModelsCoreGroup() }, nil, func() {
			buildDefaultChatRow(r, readMsg, st, host)
			buildDefaultImageRow(r, readMsg, st, host)
		})

		table.SectionBlock(func() string { return readMsg().SettingsDefaultModelsFeaturesGroup() }, nil, func() {
			buildTitleModelRow(r, readMsg, st, host)
			buildMemoryModelRow(r, readMsg, st, host)
			buildSideChatModelRow(r, readMsg, st, host)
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

func buildDefaultChatRow(r ui.Reader[theme.Palette], readMsg func() locales.Messages, st *State, host Host) {
	chatOpts := func() []modelpicker.Option { return chatModelsOf(host) }
	readChatID := func() string { return defaultChatModelOf(host) }
	chatEffort := chatEffortSpecOf(host)
	buildReactiveRow(r, icons.MessageSquare,
		func() string { return readMsg().SettingsDefaultChatModelTitle() },
		func() string { return readMsg().SettingsDefaultChatModelDetail() },
		func() {
			ui.Show(func() bool {
				return len(chatOpts()) == 0 && readChatID() == ""
			}, func() {
				buildEmptyModelsAction(readMsg, "defmodel-chat-open-models", func() string {
					return readMsg().SettingsDefaultChatModelNone()
				}, host.OnOpenModelsSettings)
			}, func() {
				modelpicker.BuildTrigger(&st.Chat, modelpicker.TriggerSpec{
					Key:                "defmodel-chat-select",
					Label:              func() string { return readMsg().SettingsDefaultChatModelTitle() },
					SelectedID:         readChatID,
					Options:            chatOpts,
					FollowDefaultLabel: func() string { return readMsg().SettingsDefaultChatModelNone() },
					Effort:             chatEffort,
					Width:              pickerTriggerWidth,
					Disabled:           func() bool { return len(chatOpts()) == 0 },
					OnClick:            func() { st.ToggleSlot(SlotChat) },
				})
			})
		},
	)
}

func buildDefaultImageRow(r ui.Reader[theme.Palette], readMsg func() locales.Messages, st *State, host Host) {
	imageOpts := func() []modelpicker.Option { return imageModelsOf(host) }
	readImageID := func() string { return defaultImageModelOf(host) }
	buildReactiveRow(r, icons.Image,
		func() string { return readMsg().SettingsImageModelTitle() },
		func() string { return readMsg().SettingsImageModelDetail() },
		func() {
			ui.Show(func() bool {
				return len(imageOpts()) == 0 && readImageID() == ""
			}, func() {
				buildEmptyModelsAction(readMsg, "defmodel-image-open-models", func() string {
					return readMsg().SettingsImageModelNone()
				}, host.OnOpenModelsSettings)
			}, func() {
				modelpicker.BuildTrigger(&st.Image, modelpicker.TriggerSpec{
					Key:                "defmodel-image-select",
					Label:              func() string { return readMsg().SettingsImageModelTitle() },
					SelectedID:         readImageID,
					Options:            imageOpts,
					FollowDefaultLabel: func() string { return readMsg().SettingsImageModelAuto() },
					Width:              pickerTriggerWidth,
					OnClick:            func() { st.ToggleSlot(SlotImage) },
				})
			})
		},
	)
}

func buildTitleModelRow(r ui.Reader[theme.Palette], readMsg func() locales.Messages, st *State, host Host) {
	chatOpts := func() []modelpicker.Option { return chatModelsOf(host) }
	readTitleID := func() string { return titleModelOf(host) }
	buildReactiveRow(r, icons.Sparkles,
		func() string { return readMsg().SettingsTitleModel() },
		func() string {
			m := readMsg()
			detail := m.SettingsTitleModelDesc()
			if !autoTitleEnabledOf(host) {
				detail = appendDetailHint(detail, m.SettingsTitleModelDisabledHint())
			}
			return detail
		},
		func() {
			modelpicker.BuildTrigger(&st.Title, modelpicker.TriggerSpec{
				Key:                "defmodel-title-select",
				Label:              func() string { return readMsg().SettingsTitleModel() },
				SelectedID:         readTitleID,
				Options:            chatOpts,
				FollowDefaultLabel: func() string { return readMsg().SettingsTitleModelFollow() },
				Width:              pickerTriggerWidth,
				Disabled: func() bool {
					return len(chatOpts()) == 0 && readTitleID() == ""
				},
				OnClick: func() { st.ToggleSlot(SlotTitle) },
			})
		},
	)
}

func buildMemoryModelRow(r ui.Reader[theme.Palette], readMsg func() locales.Messages, st *State, host Host) {
	chatOpts := func() []modelpicker.Option { return chatModelsOf(host) }
	readMemoryID := func() string { return memoryModelOf(host) }
	buildReactiveRow(r, icons.Brain,
		func() string { return readMsg().SettingsMemoryModelTitle() },
		func() string {
			m := readMsg()
			detail := m.SettingsMemoryModelDetail()
			switch {
			case !memoryAvailableOf(host):
				detail = appendDetailHint(detail, m.SettingsMemoryModelUnavailable())
			case !memoryAutoEnabledOf(host):
				detail = appendDetailHint(detail, m.SettingsMemoryModelDisabledHint())
			}
			return detail
		},
		func() {
			modelpicker.BuildTrigger(&st.Memory, modelpicker.TriggerSpec{
				Key:                "defmodel-memory-select",
				Label:              func() string { return readMsg().SettingsMemoryModelTitle() },
				SelectedID:         readMemoryID,
				Options:            chatOpts,
				FollowDefaultLabel: func() string { return readMsg().SettingsMemoryModelFollow() },
				Width:              pickerTriggerWidth,
				Disabled: func() bool {
					return !memoryAvailableOf(host) || (len(chatOpts()) == 0 && readMemoryID() == "")
				},
				OnClick: func() { st.ToggleSlot(SlotMemory) },
			})
		},
	)
}

func buildSideChatModelRow(r ui.Reader[theme.Palette], readMsg func() locales.Messages, st *State, host Host) {
	chatOpts := func() []modelpicker.Option { return chatModelsOf(host) }
	readSideChatID := func() string { return sideChatModelOf(host) }
	buildReactiveRow(r, icons.Columns,
		func() string { return readMsg().SettingsSideChatModelTitle() },
		func() string {
			m := readMsg()
			detail := m.SettingsSideChatModelDetail()
			if !sideChatEnabledOf(host) {
				detail = appendDetailHint(detail, m.SettingsSideChatModelDisabledHint())
			}
			return detail
		},
		func() {
			modelpicker.BuildTrigger(&st.SideChat, modelpicker.TriggerSpec{
				Key:                "defmodel-sidechat-select",
				Label:              func() string { return readMsg().SettingsSideChatModelTitle() },
				SelectedID:         readSideChatID,
				Options:            chatOpts,
				FollowDefaultLabel: func() string { return readMsg().SettingsSideChatModelFollow() },
				Width:              pickerTriggerWidth,
				Disabled: func() bool {
					return len(chatOpts()) == 0 && readSideChatID() == ""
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
				Text:     func() string { return badgeText },
				Tone:     display.BadgeNeutral,
				FontSize: theme.FontMicro,
			})
		})
		if onOpen != nil {
			action.Button(action.ButtonSpec{
				Key:     btnKey,
				Label:   func() string { return readMsg().SettingsDefaultModelsOpenProviders() },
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
