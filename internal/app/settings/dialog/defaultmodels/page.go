// page.go 渲染「设置 › 默认模型」主页面：页头、错误横幅、对话与生成分组、功能与后台分组。
package defaultmodels

import (
	"strings"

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
func BuildPage(c *ui.Context, p theme.Palette, m locales.Messages, st *State, host Host) {
	if st == nil {
		return
	}
	ui.Column(c.Key("default-models-page")).FillWidth().Gap(theme.Space20).Children(func() {
		ui.Column(c.Key("default-models-header")).FillWidth().Gap(theme.Space4).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(theme.Space8).Children(func() {
				ui.Icon(c, icons.Sliders).Size(17, 17).TextColor(p.InkMuted).Shrink(0)
				ui.Text(c, m.SettingsNavDefaultModels()).FontSize(theme.FontH2).FontWeight(theme.WeightSemibold).TextColor(p.Ink)
			})
			ui.Text(c, m.SettingsDefaultModelsSubtitle()).FontSize(theme.FontCaption).LineHeight(1.45).TextColor(p.InkMuted)
		})

		if st.ActionError != "" {
			feedback.Banner(c, p, feedback.BannerSpec{
				Key:    "default-models-error",
				Tone:   feedback.BannerDanger,
				Icon:   icons.CircleAlert,
				Detail: st.ActionError,
			})
		}

		table.SectionBlock(c, p, m.SettingsDefaultModelsCoreGroup(), func() {
			buildDefaultChatRow(c, p, m, st, host)
			buildDefaultImageRow(c, p, m, st, host)
		})

		table.SectionBlock(c, p, m.SettingsDefaultModelsFeaturesGroup(), func() {
			buildTitleModelRow(c, p, m, st, host)
			buildMemoryModelRow(c, p, m, st, host)
			buildSideChatModelRow(c, p, m, st, host)
		})
	})
}

func buildDefaultChatRow(c *ui.Context, p theme.Palette, m locales.Messages, st *State, host Host) {
	table.SettingRow(c, p, m.SettingsDefaultChatModelTitle(), m.SettingsDefaultChatModelDetail(), func() {
		if len(host.ChatModels) == 0 && strings.TrimSpace(host.DefaultChatModel) == "" {
			buildEmptyModelsAction(c, p, m, "defmodel-chat-open-models", m.SettingsDefaultChatModelNone(), host.OnOpenModelsSettings)
			return
		}
		modelpicker.BuildTrigger(c, p, &st.Chat, modelpicker.TriggerSpec{
			Key:                "defmodel-chat-select",
			Label:              m.SettingsDefaultChatModelTitle(),
			SelectedID:         strings.TrimSpace(host.DefaultChatModel),
			Options:            host.ChatModels,
			FollowDefaultLabel: m.SettingsDefaultChatModelNone(),
			Width:              pickerTriggerWidth,
			Disabled:           len(host.ChatModels) == 0,
			OnClick:            func() { st.ToggleSlot(SlotChat) },
		})
	})
}

func buildDefaultImageRow(c *ui.Context, p theme.Palette, m locales.Messages, st *State, host Host) {
	table.SettingRow(c, p, m.SettingsImageModelTitle(), m.SettingsImageModelDetail(), func() {
		if len(host.ImageModels) == 0 && strings.TrimSpace(host.DefaultImageModel) == "" {
			buildEmptyModelsAction(c, p, m, "defmodel-image-open-models", m.SettingsImageModelNone(), host.OnOpenModelsSettings)
			return
		}
		modelpicker.BuildTrigger(c, p, &st.Image, modelpicker.TriggerSpec{
			Key:                "defmodel-image-select",
			Label:              m.SettingsImageModelTitle(),
			SelectedID:         strings.TrimSpace(host.DefaultImageModel),
			Options:            host.ImageModels,
			FollowDefaultLabel: m.SettingsImageModelAuto(),
			Width:              pickerTriggerWidth,
			OnClick:            func() { st.ToggleSlot(SlotImage) },
		})
	})
}

func buildTitleModelRow(c *ui.Context, p theme.Palette, m locales.Messages, st *State, host Host) {
	detail := m.SettingsTitleModelDesc()
	if !host.AutoTitleEnabled {
		detail = appendDetailHint(detail, m.SettingsTitleModelDisabledHint())
	}
	chosen := strings.TrimSpace(host.TitleModel)
	table.SettingRow(c, p, m.SettingsTitleModel(), detail, func() {
		modelpicker.BuildTrigger(c, p, &st.Title, modelpicker.TriggerSpec{
			Key:                "defmodel-title-select",
			Label:              m.SettingsTitleModel(),
			SelectedID:         chosen,
			Options:            host.ChatModels,
			FollowDefaultLabel: m.SettingsTitleModelFollow(),
			Width:              pickerTriggerWidth,
			Disabled:           len(host.ChatModels) == 0 && chosen == "",
			OnClick:            func() { st.ToggleSlot(SlotTitle) },
		})
	})
}

func buildMemoryModelRow(c *ui.Context, p theme.Palette, m locales.Messages, st *State, host Host) {
	detail := m.SettingsMemoryModelDetail()
	switch {
	case !host.MemoryAvailable:
		detail = appendDetailHint(detail, m.SettingsMemoryModelUnavailable())
	case !host.MemoryAutoEnabled:
		detail = appendDetailHint(detail, m.SettingsMemoryModelDisabledHint())
	}
	chosen := strings.TrimSpace(host.MemoryModel)
	table.SettingRow(c, p, m.SettingsMemoryModelTitle(), detail, func() {
		modelpicker.BuildTrigger(c, p, &st.Memory, modelpicker.TriggerSpec{
			Key:                "defmodel-memory-select",
			Label:              m.SettingsMemoryModelTitle(),
			SelectedID:         chosen,
			Options:            host.ChatModels,
			FollowDefaultLabel: m.SettingsMemoryModelFollow(),
			Width:              pickerTriggerWidth,
			Disabled:           !host.MemoryAvailable || (len(host.ChatModels) == 0 && chosen == ""),
			OnClick:            func() { st.ToggleSlot(SlotMemory) },
		})
	})
}

func buildSideChatModelRow(c *ui.Context, p theme.Palette, m locales.Messages, st *State, host Host) {
	detail := m.SettingsSideChatModelDetail()
	if !host.SideChatEnabled {
		detail = appendDetailHint(detail, m.SettingsSideChatModelDisabledHint())
	}
	chosen := strings.TrimSpace(host.SideChatModel)
	table.SettingRow(c, p, m.SettingsSideChatModelTitle(), detail, func() {
		modelpicker.BuildTrigger(c, p, &st.SideChat, modelpicker.TriggerSpec{
			Key:                "defmodel-sidechat-select",
			Label:              m.SettingsSideChatModelTitle(),
			SelectedID:         chosen,
			Options:            host.ChatModels,
			FollowDefaultLabel: m.SettingsSideChatModelFollow(),
			Width:              pickerTriggerWidth,
			Disabled:           len(host.ChatModels) == 0 && chosen == "",
			OnClick:            func() { st.ToggleSlot(SlotSideChat) },
		})
	})
}

func buildEmptyModelsAction(c *ui.Context, p theme.Palette, m locales.Messages, btnKey, badgeText string, onOpen func()) {
	ui.Row(c).Gap(theme.Space8).Wrap().AlignItems(ui.Center).Children(func() {
		display.Badge(c, p, display.BadgeSpec{
			Text:     badgeText,
			Tone:     display.BadgeNeutral,
			FontSize: theme.FontMicro,
		})
		if onOpen != nil {
			action.Button(c, p, action.ButtonSpec{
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
