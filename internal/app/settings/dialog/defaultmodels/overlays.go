// overlays.go 挂载「设置 › 默认模型」5 个共享模型选择弹层，并响应动态模型列表、语言切换与回退模型提示。
package defaultmodels

import (
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit/modelpicker"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

// BuildOverlays 挂载全部 5 个模型选择弹层的响应式浮层入口（各自按 modelpicker.State 的 1.0 信号显隐，同一时刻至多展开一个）。
func BuildOverlays(m locales.Messages, st *State, host Host) {
	if st == nil {
		return
	}

	r := theme.Reader()
	readMsg := reactiveMessages(m)
	reduced := ui.Untrack(reducedOf(host, r))
	chatOpts := func() []modelpicker.Option { return chatModelsOf(host) }
	imageOpts := func() []modelpicker.Option { return imageModelsOf(host) }
	readChatID := func() string { return defaultChatModelOf(host) }
	readImageID := func() string { return defaultImageModelOf(host) }
	readTitleID := func() string { return titleModelOf(host) }
	readMemoryID := func() string { return memoryModelOf(host) }
	readSideChatID := func() string { return sideChatModelOf(host) }

	modelpicker.BuildPopover(&st.Chat, modelpicker.Spec{
		Key:        "defmodel-chat-popover",
		Label:      func() string { return readMsg().SettingsDefaultChatModelTitle() },
		SelectedID: readChatID,
		Options:    chatOpts,
		Effort:     chatEffortSpecOf(host),
		Reduced:    reduced,
		OnSelect: func(modelID string) {
			st.SetActionError("")
			picked := strings.TrimSpace(modelID)
			if picked == "" {
				return
			}
			if host.OnSelectChatModel != nil {
				host.OnSelectChatModel(picked)
			}
		},
	})

	modelpicker.BuildPopover(&st.Image, modelpicker.Spec{
		Key:                "defmodel-image-popover",
		Label:              func() string { return readMsg().SettingsImageModelTitle() },
		SelectedID:         readImageID,
		Options:            imageOpts,
		FollowDefaultLabel: func() string { return readMsg().SettingsImageModelAuto() },
		FollowDefaultHint:  func() string { return effectiveImageHintOf(host) },
		Reduced:            reduced,
		OnSelect: func(modelID string) {
			st.SetActionError("")
			picked := strings.TrimSpace(modelID)
			if host.OnSelectImageModel != nil {
				host.OnSelectImageModel(picked)
			}
		},
	})

	modelpicker.BuildPopover(&st.Title, modelpicker.Spec{
		Key:                "defmodel-title-popover",
		Label:              func() string { return readMsg().SettingsTitleModel() },
		SelectedID:         readTitleID,
		Options:            chatOpts,
		FollowDefaultLabel: func() string { return readMsg().SettingsTitleModelFollow() },
		FollowDefaultHint: func() string {
			return optionDisplayName(readChatID(), chatOpts())
		},
		Reduced: reduced,
		OnSelect: func(modelID string) {
			st.SetActionError("")
			picked := strings.TrimSpace(modelID)
			if host.OnSelectTitleModel != nil {
				host.OnSelectTitleModel(picked)
			}
		},
	})

	modelpicker.BuildPopover(&st.Memory, modelpicker.Spec{
		Key:                "defmodel-memory-popover",
		Label:              func() string { return readMsg().SettingsMemoryModelTitle() },
		SelectedID:         readMemoryID,
		Options:            chatOpts,
		FollowDefaultLabel: func() string { return readMsg().SettingsMemoryModelFollow() },
		FollowDefaultHint: func() string {
			fallbackID := readTitleID()
			if fallbackID == "" {
				fallbackID = readChatID()
			}
			return optionDisplayName(fallbackID, chatOpts())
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
		},
	})

	modelpicker.BuildPopover(&st.SideChat, modelpicker.Spec{
		Key:                "defmodel-sidechat-popover",
		Label:              func() string { return readMsg().SettingsSideChatModelTitle() },
		SelectedID:         readSideChatID,
		Options:            chatOpts,
		FollowDefaultLabel: func() string { return readMsg().SettingsSideChatModelFollow() },
		FollowDefaultHint: func() string {
			return optionDisplayName(readChatID(), chatOpts())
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
