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

const pickerTriggerWidth = float32(220)

// BuildPage 渲染「设置 › 默认模型」页面主体（下拉弹层由 BuildOverlays 挂载至顶层 Overlay）。
func BuildPage(p theme.Palette, m locales.Messages, st *State, host Host) {
	if st == nil {
		return
	}
	st.mount(host)

	ui.Column().Key("default-models-page").Style(s.Width(s.Fill), s.Gap(theme.Space20)).Children(func() {
		ui.Column().Key("default-models-header").Style(s.Width(s.Fill), s.Gap(theme.Space4)).Children(func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space8)).Children(func() {
				ui.Icon(icons.Sliders).Style(s.Width(17), s.Height(17), s.TextColor(p.InkMuted), s.NoShrink(true))
				ui.Text(m.SettingsNavDefaultModels()).Style(s.FontSize(theme.FontH2), s.FontWeight(theme.WeightSemibold), s.TextColor(p.Ink))
			})
			ui.Text(m.SettingsDefaultModelsSubtitle()).Style(s.FontSize(theme.FontCaption), s.LineHeight(1.45), s.TextColor(p.InkMuted))
		})

		ui.DynamicOn(st.actionErrSig.Get, func(errMsg string) {
			if errMsg == "" {
				return
			}
			feedback.Banner(p, feedback.BannerSpec{
				Key:    "default-models-error",
				Tone:   feedback.BannerDanger,
				Icon:   icons.CircleAlert,
				Detail: errMsg,
			})
		})

		table.SectionBlock(p, m.SettingsDefaultModelsCoreGroup(), func() {
			buildDefaultChatRow(p, m, st, host)
			buildDefaultImageRow(p, m, st, host)
		})

		table.SectionBlock(p, m.SettingsDefaultModelsFeaturesGroup(), func() {
			buildTitleModelRow(p, m, st, host)
			buildMemoryModelRow(p, m, st, host)
			buildSideChatModelRow(p, m, st, host)
		})
	})
}

func buildDefaultChatRow(p theme.Palette, m locales.Messages, st *State, host Host) {
	table.SettingRow(p, m.SettingsDefaultChatModelTitle(), m.SettingsDefaultChatModelDetail(), func() {
		ui.Show(func() bool {
			return len(host.ChatModels) == 0 && st.chatModelSig.Get() == ""
		}, func() {
			buildEmptyModelsAction(p, m, "defmodel-chat-open-models", m.SettingsDefaultChatModelNone(), host.OnOpenModelsSettings)
		}, func() {
			modelpicker.BuildTrigger(p, &st.Chat, modelpicker.TriggerSpec{
				Key:                "defmodel-chat-select",
				Label:              m.SettingsDefaultChatModelTitle(),
				SelectedFunc:       st.chatModelSig.Get,
				Options:            host.ChatModels,
				FollowDefaultLabel: m.SettingsDefaultChatModelNone(),
				Width:              pickerTriggerWidth,
				Disabled:           len(host.ChatModels) == 0,
				OnClick:            func() { st.ToggleSlot(SlotChat) },
			})
		})
	})
}

func buildDefaultImageRow(p theme.Palette, m locales.Messages, st *State, host Host) {
	table.SettingRow(p, m.SettingsImageModelTitle(), m.SettingsImageModelDetail(), func() {
		ui.Show(func() bool {
			return len(host.ImageModels) == 0 && st.imageModelSig.Get() == ""
		}, func() {
			buildEmptyModelsAction(p, m, "defmodel-image-open-models", m.SettingsImageModelNone(), host.OnOpenModelsSettings)
		}, func() {
			modelpicker.BuildTrigger(p, &st.Image, modelpicker.TriggerSpec{
				Key:                "defmodel-image-select",
				Label:              m.SettingsImageModelTitle(),
				SelectedFunc:       st.imageModelSig.Get,
				Options:            host.ImageModels,
				FollowDefaultLabel: m.SettingsImageModelAuto(),
				Width:              pickerTriggerWidth,
				OnClick:            func() { st.ToggleSlot(SlotImage) },
			})
		})
	})
}

func buildTitleModelRow(p theme.Palette, m locales.Messages, st *State, host Host) {
	detail := m.SettingsTitleModelDesc()
	if !host.AutoTitleEnabled {
		detail = appendDetailHint(detail, m.SettingsTitleModelDisabledHint())
	}
	table.SettingRow(p, m.SettingsTitleModel(), detail, func() {
		modelpicker.BuildTrigger(p, &st.Title, modelpicker.TriggerSpec{
			Key:                "defmodel-title-select",
			Label:              m.SettingsTitleModel(),
			SelectedFunc:       st.titleModelSig.Get,
			Options:            host.ChatModels,
			FollowDefaultLabel: m.SettingsTitleModelFollow(),
			Width:              pickerTriggerWidth,
			DisabledFunc: func() bool {
				return len(host.ChatModels) == 0 && st.titleModelSig.Get() == ""
			},
			OnClick: func() { st.ToggleSlot(SlotTitle) },
		})
	})
}

func buildMemoryModelRow(p theme.Palette, m locales.Messages, st *State, host Host) {
	detail := m.SettingsMemoryModelDetail()
	switch {
	case !host.MemoryAvailable:
		detail = appendDetailHint(detail, m.SettingsMemoryModelUnavailable())
	case !host.MemoryAutoEnabled:
		detail = appendDetailHint(detail, m.SettingsMemoryModelDisabledHint())
	}
	table.SettingRow(p, m.SettingsMemoryModelTitle(), detail, func() {
		modelpicker.BuildTrigger(p, &st.Memory, modelpicker.TriggerSpec{
			Key:                "defmodel-memory-select",
			Label:              m.SettingsMemoryModelTitle(),
			SelectedFunc:       st.memoryModelSig.Get,
			Options:            host.ChatModels,
			FollowDefaultLabel: m.SettingsMemoryModelFollow(),
			Width:              pickerTriggerWidth,
			DisabledFunc: func() bool {
				return !host.MemoryAvailable || (len(host.ChatModels) == 0 && st.memoryModelSig.Get() == "")
			},
			OnClick: func() { st.ToggleSlot(SlotMemory) },
		})
	})
}

func buildSideChatModelRow(p theme.Palette, m locales.Messages, st *State, host Host) {
	detail := m.SettingsSideChatModelDetail()
	if !host.SideChatEnabled {
		detail = appendDetailHint(detail, m.SettingsSideChatModelDisabledHint())
	}
	table.SettingRow(p, m.SettingsSideChatModelTitle(), detail, func() {
		modelpicker.BuildTrigger(p, &st.SideChat, modelpicker.TriggerSpec{
			Key:                "defmodel-sidechat-select",
			Label:              m.SettingsSideChatModelTitle(),
			SelectedFunc:       st.sideChatModelSig.Get,
			Options:            host.ChatModels,
			FollowDefaultLabel: m.SettingsSideChatModelFollow(),
			Width:              pickerTriggerWidth,
			DisabledFunc: func() bool {
				return len(host.ChatModels) == 0 && st.sideChatModelSig.Get() == ""
			},
			OnClick: func() { st.ToggleSlot(SlotSideChat) },
		})
	})
}

func buildEmptyModelsAction(p theme.Palette, m locales.Messages, btnKey, badgeText string, onOpen func()) {
	ui.Row().Style(s.Gap(theme.Space8), s.Wrap(true), s.Align(s.Center)).Children(func() {
		display.Badge(p, display.BadgeSpec{
			Text:     badgeText,
			Tone:     display.BadgeNeutral,
			FontSize: theme.FontMicro,
		})
		if onOpen != nil {
			action.Button(p, action.ButtonSpec{
				Key:     btnKey,
				Label:   m.SettingsDefaultModelsOpenProviders(),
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
