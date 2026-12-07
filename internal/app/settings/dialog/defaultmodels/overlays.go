// overlays.go 挂载「设置 › 默认模型」5 个共享模型选择弹层，并响应动态回退模型提示与互斥开关。
package defaultmodels

import (
	"strings"

	"plume/internal/app/state/kit/modelpicker"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

// BuildOverlays 挂载全部 5 个模型选择弹层的响应式浮层入口（各自按 modelpicker.State 的 1.0 信号显隐，同一时刻至多展开一个）。
func BuildOverlays(p theme.Palette, m locales.Messages, st *State, host Host) {
	if st == nil {
		return
	}
	st.mount(host)

	reduced := host.Reduced || p.Reduced

	modelpicker.BuildPopover(p, &st.Chat, modelpicker.Spec{
		Key:          "defmodel-chat-popover",
		Label:        m.SettingsDefaultChatModelTitle(),
		SelectedFunc: st.chatModelSig.Get,
		Options:      host.ChatModels,
		Reduced:      reduced,
		OnSelect: func(modelID string) {
			st.SetActionError("")
			picked := strings.TrimSpace(modelID)
			if picked == "" {
				return
			}
			if host.OnSelectChatModel != nil {
				host.OnSelectChatModel(picked)
			}
			st.setChatModel(picked)
		},
	})

	modelpicker.BuildPopover(p, &st.Image, modelpicker.Spec{
		Key:                "defmodel-image-popover",
		Label:              m.SettingsImageModelTitle(),
		SelectedFunc:       st.imageModelSig.Get,
		Options:            host.ImageModels,
		FollowDefaultLabel: m.SettingsImageModelAuto(),
		FollowDefaultHint:  strings.TrimSpace(host.EffectiveImageHint),
		Reduced:            reduced,
		OnSelect: func(modelID string) {
			st.SetActionError("")
			picked := strings.TrimSpace(modelID)
			if host.OnSelectImageModel != nil {
				host.OnSelectImageModel(picked)
			}
			st.setImageModel(picked)
		},
	})

	modelpicker.BuildPopover(p, &st.Title, modelpicker.Spec{
		Key:                "defmodel-title-popover",
		Label:              m.SettingsTitleModel(),
		SelectedFunc:       st.titleModelSig.Get,
		Options:            host.ChatModels,
		FollowDefaultLabel: m.SettingsTitleModelFollow(),
		FollowDefaultHintFunc: func() string {
			return optionDisplayName(st.chatModelSig.Get(), host.ChatModels)
		},
		Reduced: reduced,
		OnSelect: func(modelID string) {
			st.SetActionError("")
			picked := strings.TrimSpace(modelID)
			if host.OnSelectTitleModel != nil {
				host.OnSelectTitleModel(picked)
			}
			st.setTitleModel(picked)
		},
	})

	modelpicker.BuildPopover(p, &st.Memory, modelpicker.Spec{
		Key:                "defmodel-memory-popover",
		Label:              m.SettingsMemoryModelTitle(),
		SelectedFunc:       st.memoryModelSig.Get,
		Options:            host.ChatModels,
		FollowDefaultLabel: m.SettingsMemoryModelFollow(),
		FollowDefaultHintFunc: func() string {
			fallbackID := st.titleModelSig.Get()
			if fallbackID == "" {
				fallbackID = st.chatModelSig.Get()
			}
			return optionDisplayName(fallbackID, host.ChatModels)
		},
		Reduced: reduced,
		OnSelect: func(modelID string) {
			st.SetActionError("")
			picked := strings.TrimSpace(modelID)
			if host.OnSelectMemoryModel != nil {
				if err := host.OnSelectMemoryModel(picked); err != nil {
					st.SetActionError(err.Error())
					return
				}
			}
			st.setMemoryModel(picked)
		},
	})

	modelpicker.BuildPopover(p, &st.SideChat, modelpicker.Spec{
		Key:                "defmodel-sidechat-popover",
		Label:              m.SettingsSideChatModelTitle(),
		SelectedFunc:       st.sideChatModelSig.Get,
		Options:            host.ChatModels,
		FollowDefaultLabel: m.SettingsSideChatModelFollow(),
		FollowDefaultHintFunc: func() string {
			return optionDisplayName(st.chatModelSig.Get(), host.ChatModels)
		},
		Reduced: reduced,
		OnSelect: func(modelID string) {
			st.SetActionError("")
			picked := strings.TrimSpace(modelID)
			if host.OnSelectSideChatModel != nil {
				if err := host.OnSelectSideChatModel(picked); err != nil {
					st.SetActionError(err.Error())
					return
				}
			}
			st.setSideChatModel(picked)
		},
	})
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
