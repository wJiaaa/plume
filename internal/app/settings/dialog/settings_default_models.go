// settings_default_models.go 承载「设置 › 默认模型」页的宿主接线：聚合 5 类场景默认模型读写与子浮层生命周期。
package dialog

import (
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/settings/dialog/defaultmodels"
	setproviders "plume/internal/app/settings/providers"
	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/modelpicker"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

func (a *view) defaultModelsState() *defaultmodels.State {
	return defaultmodels.StateFor(&a.Settings.SettingsDefaultModels)
}

func (a *view) deactivateDefaultModelsSettings() {
	if a.Settings.SettingsDefaultModels != nil {
		a.defaultModelsState().ResetOverlays()
	}
}

func composerModelPickerOptions(models []state.ComposerModel) []modelpicker.Option {
	opts := make([]modelpicker.Option, 0, len(models))
	for _, mdl := range models {
		id := strings.TrimSpace(mdl.Id)
		if id == "" {
			continue
		}
		opts = append(opts, modelpicker.Option{
			ID:       id,
			ModelID:  strings.TrimSpace(mdl.ModelID),
			Name:     strings.TrimSpace(mdl.Name),
			Provider: strings.TrimSpace(mdl.Provider),
			Window:   strings.TrimSpace(mdl.Window),
		})
	}
	return opts
}

func (a *view) sideChatDefaultModelValue() (string, bool) {
	if a.host.SideChatDefaultModel != nil {
		return a.host.SideChatDefaultModel()
	}
	var raw map[string]any
	_ = a.Prefs.LoadPluginSettings("plume.side-chat", &raw)
	id, _ := raw["defaultModelId"].(string)
	enabled := a.Prefs.PluginEnabled("plume.side-chat", true)
	if a.RT != nil && a.RT.Plugins != nil {
		enabled = a.RT.Plugins.IsEnabled("plume.side-chat")
	}
	return strings.TrimSpace(id), enabled
}

func (a *view) saveSideChatDefaultModel(modelID string) error {
	trimmed := strings.TrimSpace(modelID)
	if a.host.SetSideChatDefaultModel != nil {
		return a.host.SetSideChatDefaultModel(trimmed)
	}
	raw := map[string]any{}
	_ = a.Prefs.LoadPluginSettings("plume.side-chat", &raw)
	if trimmed == "" {
		delete(raw, "defaultModelId")
	} else {
		raw["defaultModelId"] = trimmed
	}
	if err := a.Prefs.SavePluginSettings("plume.side-chat", raw); err != nil {
		return err
	}
	a.SavePreferences()
	a.Signals.Notify(kit.DomainSettings)
	return nil
}

func (a *view) defaultModelsHost(st *defaultmodels.State) defaultmodels.Host {
	chatID := strings.TrimSpace(a.Prefs.Model)
	if chatID == "" || a.ModelIndexByID(chatID) < 0 {
		if active, ok := a.ActiveModel(); ok {
			chatID = strings.TrimSpace(active.Id)
		}
	}
	imgModels := setproviders.ImageModels(a.App)
	imgHint := ""
	if len(imgModels) > 0 {
		imgHint = strings.TrimSpace(imgModels[0].Name)
	}
	var memAvailable bool
	if a.RT != nil && a.RT.ExtBundle != nil && a.RT.ExtBundle.Memory != nil {
		memAvailable = true
		if !st.MemoryLoaded {
			if cfg, err := a.RT.ExtBundle.Memory.Settings(); err == nil {
				st.MemoryModel = strings.TrimSpace(cfg.SummarizeModel)
				st.MemoryAutoEnabled = cfg.ProjectEnabled && cfg.AutoSummarizeEnabled
				st.MemoryLoaded = true
			} else {
				st.ActionError = err.Error()
			}
		}
	}
	sideModel, sideEnabled := a.sideChatDefaultModelValue()
	return defaultmodels.Host{
		ChatModels:         composerModelPickerOptions(a.Models),
		ImageModels:        composerModelPickerOptions(imgModels),
		DefaultChatModel:   chatID,
		DefaultImageModel:  strings.TrimSpace(a.Prefs.ImageModel),
		EffectiveImageHint: imgHint,
		TitleModel:         strings.TrimSpace(a.Prefs.TitleModel),
		AutoTitleEnabled:   a.Prefs.AutoTitleEnabled(),
		MemoryModel:        st.MemoryModel,
		MemoryAvailable:    memAvailable,
		MemoryAutoEnabled:  st.MemoryAutoEnabled,
		SideChatModel:      sideModel,
		SideChatEnabled:    sideEnabled,
		Reduced:            a.ReduceMotion(),
		OnSelectChatModel: func(modelID string) {
			setproviders.SetDefaultModelID(a.App, a.host.Providers, modelID)
		},
		OnSelectImageModel: func(modelID string) {
			setproviders.SetImageModelID(a.App, modelID)
		},
		OnSelectTitleModel: func(modelID string) {
			a.Prefs.TitleModel = strings.TrimSpace(modelID)
			a.SavePreferences()
			a.Signals.Notify(kit.DomainSettings)
		},
		OnSelectMemoryModel: func(modelID string) error {
			if a.RT == nil || a.RT.ExtBundle == nil || a.RT.ExtBundle.Memory == nil {
				return nil
			}
			store := a.RT.ExtBundle.Memory
			cfg, err := store.Settings()
			if err != nil {
				return err
			}
			cfg.SummarizeModel = strings.TrimSpace(modelID)
			if err := store.SaveSettings(cfg); err != nil {
				return err
			}
			st.MemoryModel = cfg.SummarizeModel
			st.MemoryAutoEnabled = cfg.ProjectEnabled && cfg.AutoSummarizeEnabled
			st.MemoryLoaded = true
			a.memorySettingsState().Invalidate()
			a.Signals.Notify(kit.DomainSettings)
			return nil
		},
		OnSelectSideChatModel: a.saveSideChatDefaultModel,
		OnOpenModelsSettings:  func() { a.switchSettingsSection(state.SecModels) },
	}
}

func (a *view) buildDefaultModelsSettingsPage(p theme.Palette, m locales.Messages) {
	st := a.defaultModelsState()
	ui.Watch(func() uint64 { return a.Signals.Watch(kit.DomainSettings) }, func(_, _ uint64) {
		st.SyncHost(a.defaultModelsHost(st))
	})
	defaultmodels.BuildPage(p, m, st, a.defaultModelsHost(st))
}

func (a *view) buildDefaultModelsSettingsOverlays(p theme.Palette) {
	st := a.defaultModelsState()
	defaultmodels.BuildOverlays(p, locales.In(ui.Current().Locale()), st, a.defaultModelsHost(st))
}
