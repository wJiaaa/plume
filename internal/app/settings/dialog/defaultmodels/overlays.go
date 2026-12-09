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
	st.mount(host)

	r := theme.Reader()
	readMsg := reactiveMessages(m)
	reduced := ui.Untrack(st.reducedOf(host, r))
	chatOpts := func() []modelpicker.Option { return st.chatModelsOf(host) }
	imageOpts := func() []modelpicker.Option { return st.imageModelsOf(host) }

	modelpicker.BuildPopover(&st.Chat, modelpicker.Spec{
		Key:          "defmodel-chat-popover",
		LabelFunc:    func() string { return readMsg().SettingsDefaultChatModelTitle() },
		SelectedFunc: st.chatModelSig.Get,
		OptionsFunc:  chatOpts,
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

	modelpicker.BuildPopover(&st.Image, modelpicker.Spec{
		Key:                    "defmodel-image-popover",
		LabelFunc:              func() string { return readMsg().SettingsImageModelTitle() },
		SelectedFunc:           st.imageModelSig.Get,
		OptionsFunc:            imageOpts,
		FollowDefaultLabelFunc: func() string { return readMsg().SettingsImageModelAuto() },
		FollowDefaultHintFunc:  func() string { return st.effectiveImageHintOf(host) },
		Reduced:                reduced,
		OnSelect: func(modelID string) {
			st.SetActionError("")
			picked := strings.TrimSpace(modelID)
			if host.OnSelectImageModel != nil {
				host.OnSelectImageModel(picked)
			}
			st.setImageModel(picked)
		},
	})

	modelpicker.BuildPopover(&st.Title, modelpicker.Spec{
		Key:                    "defmodel-title-popover",
		LabelFunc:              func() string { return readMsg().SettingsTitleModel() },
		SelectedFunc:           st.titleModelSig.Get,
		OptionsFunc:            chatOpts,
		FollowDefaultLabelFunc: func() string { return readMsg().SettingsTitleModelFollow() },
		FollowDefaultHintFunc: func() string {
			return optionDisplayName(st.chatModelSig.Get(), chatOpts())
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

	modelpicker.BuildPopover(&st.Memory, modelpicker.Spec{
		Key:                    "defmodel-memory-popover",
		LabelFunc:              func() string { return readMsg().SettingsMemoryModelTitle() },
		SelectedFunc:           st.memoryModelSig.Get,
		OptionsFunc:            chatOpts,
		FollowDefaultLabelFunc: func() string { return readMsg().SettingsMemoryModelFollow() },
		FollowDefaultHintFunc: func() string {
			fallbackID := st.titleModelSig.Get()
			if fallbackID == "" {
				fallbackID = st.chatModelSig.Get()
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
			st.setMemoryModel(picked)
		},
	})

	modelpicker.BuildPopover(&st.SideChat, modelpicker.Spec{
		Key:                    "defmodel-sidechat-popover",
		LabelFunc:              func() string { return readMsg().SettingsSideChatModelTitle() },
		SelectedFunc:           st.sideChatModelSig.Get,
		OptionsFunc:            chatOpts,
		FollowDefaultLabelFunc: func() string { return readMsg().SettingsSideChatModelFollow() },
		FollowDefaultHintFunc: func() string {
			return optionDisplayName(st.chatModelSig.Get(), chatOpts())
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
