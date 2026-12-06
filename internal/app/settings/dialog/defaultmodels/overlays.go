// overlays.go 挂载「设置 › 默认模型」当前展开的共享模型选择弹层，并附带真实回退模型提示。
package defaultmodels

import (
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit/modelpicker"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

// BuildOverlays 渲染当前处于展开态的模型选择弹层（同一时刻至多一个槽位展开）。
func BuildOverlays(c *ui.Context, p theme.Palette, m locales.Messages, st *State, host Host) {
	if st == nil {
		return
	}
	reduced := host.Reduced || p.Reduced
	switch st.ActiveSlot() {
	case SlotChat:
		modelpicker.BuildPopover(c, p, &st.Chat, modelpicker.Spec{
			Key:        "defmodel-chat-popover",
			Label:      m.SettingsDefaultChatModelTitle(),
			SelectedID: strings.TrimSpace(host.DefaultChatModel),
			Options:    host.ChatModels,
			Reduced:    reduced,
			OnSelect: func(modelID string) {
				st.ActionError = ""
				if host.OnSelectChatModel != nil && strings.TrimSpace(modelID) != "" {
					host.OnSelectChatModel(strings.TrimSpace(modelID))
				}
			},
		})
	case SlotImage:
		modelpicker.BuildPopover(c, p, &st.Image, modelpicker.Spec{
			Key:                "defmodel-image-popover",
			Label:              m.SettingsImageModelTitle(),
			SelectedID:         strings.TrimSpace(host.DefaultImageModel),
			Options:            host.ImageModels,
			FollowDefaultLabel: m.SettingsImageModelAuto(),
			FollowDefaultHint:  strings.TrimSpace(host.EffectiveImageHint),
			Reduced:            reduced,
			OnSelect: func(modelID string) {
				st.ActionError = ""
				if host.OnSelectImageModel != nil {
					host.OnSelectImageModel(strings.TrimSpace(modelID))
				}
			},
		})
	case SlotTitle:
		modelpicker.BuildPopover(c, p, &st.Title, modelpicker.Spec{
			Key:                "defmodel-title-popover",
			Label:              m.SettingsTitleModel(),
			SelectedID:         strings.TrimSpace(host.TitleModel),
			Options:            host.ChatModels,
			FollowDefaultLabel: m.SettingsTitleModelFollow(),
			FollowDefaultHint:  optionDisplayName(host.DefaultChatModel, host.ChatModels),
			Reduced:            reduced,
			OnSelect: func(modelID string) {
				st.ActionError = ""
				if host.OnSelectTitleModel != nil {
					host.OnSelectTitleModel(strings.TrimSpace(modelID))
				}
			},
		})
	case SlotMemory:
		fallbackID := strings.TrimSpace(host.TitleModel)
		if fallbackID == "" {
			fallbackID = strings.TrimSpace(host.DefaultChatModel)
		}
		modelpicker.BuildPopover(c, p, &st.Memory, modelpicker.Spec{
			Key:                "defmodel-memory-popover",
			Label:              m.SettingsMemoryModelTitle(),
			SelectedID:         strings.TrimSpace(host.MemoryModel),
			Options:            host.ChatModels,
			FollowDefaultLabel: m.SettingsMemoryModelFollow(),
			FollowDefaultHint:  optionDisplayName(fallbackID, host.ChatModels),
			Reduced:            reduced,
			OnSelect: func(modelID string) {
				st.ActionError = ""
				if host.OnSelectMemoryModel != nil {
					if err := host.OnSelectMemoryModel(strings.TrimSpace(modelID)); err != nil {
						st.ActionError = err.Error()
					}
				}
			},
		})
	case SlotSideChat:
		modelpicker.BuildPopover(c, p, &st.SideChat, modelpicker.Spec{
			Key:                "defmodel-sidechat-popover",
			Label:              m.SettingsSideChatModelTitle(),
			SelectedID:         strings.TrimSpace(host.SideChatModel),
			Options:            host.ChatModels,
			FollowDefaultLabel: m.SettingsSideChatModelFollow(),
			FollowDefaultHint:  optionDisplayName(host.DefaultChatModel, host.ChatModels),
			Reduced:            reduced,
			OnSelect: func(modelID string) {
				st.ActionError = ""
				if host.OnSelectSideChatModel != nil {
					if err := host.OnSelectSideChatModel(strings.TrimSpace(modelID)); err != nil {
						st.ActionError = err.Error()
					}
				}
			},
		})
	}
}

func optionDisplayName(id string, opts []modelpicker.Option) string {
	want := strings.TrimSpace(id)
	if want == "" {
		return ""
	}
	for _, opt := range opts {
		if strings.TrimSpace(opt.ID) == want {
			if name := strings.TrimSpace(opt.Name); name != "" {
				return name
			}
			return want
		}
	}
	return ""
}
