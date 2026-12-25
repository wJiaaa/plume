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
	"plume/internal/core/llm"
	"plume/internal/infra/locales"
)

func (a *view) defaultModelsState() *defaultmodels.State {
	return a.host.defaultModelsState()
}

func (a *view) deactivateDefaultModelsSettings() {
	if a.host != nil {
		a.host.defaultModelsMemPending = false
		if a.host.defaultModels != nil {
			a.host.defaultModels.ResetOverlays()
		}
	}
}

// loadDefaultModelsMemorySync 在切页等主线程事件回调中同步载入记忆设置并刷新细粒度信号，绝不在构建期直接调用。
func (a *view) loadDefaultModelsMemorySync(st *defaultmodels.State) {
	if st == nil || st.MemoryLoaded || a.app.RT == nil || a.app.RT.Ext == nil || a.app.RT.Ext.ExtBundle == nil || a.app.RT.Ext.ExtBundle.Memory == nil {
		return
	}
	if cfg, err := a.app.RT.Ext.ExtBundle.Memory.Settings(); err == nil {
		st.MemoryModel = strings.TrimSpace(cfg.SummarizeModel)
		st.MemoryAutoEnabled = cfg.ProjectEnabled && cfg.AutoSummarizeEnabled
		st.MemoryLoaded = true
		if a.host != nil {
			a.host.defaultModelsMemPending = false
		}
		a.app.SyncMemorySettingsSignal(st.MemoryModel, st.MemoryAutoEnabled)
	} else {
		st.SetActionError(err.Error())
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
	if a.host.SideChatDefaultModel == nil {
		return "", false
	}
	id, enabled := a.host.SideChatDefaultModel()
	return strings.TrimSpace(id), enabled
}

func (a *view) saveSideChatDefaultModel(modelID string) error {
	trimmed := strings.TrimSpace(modelID)
	if a.host.SetSideChatDefaultModel == nil {
		return nil
	}
	if err := a.host.SetSideChatDefaultModel(trimmed); err != nil {
		return err
	}
	_, enabled := a.sideChatDefaultModelValue()
	a.app.SyncSideChatSettingsSignal(trimmed, enabled)
	a.app.Signals.Notify(kit.DomainSettings)
	return nil
}

func (a *view) defaultModelsHost(st *defaultmodels.State) defaultmodels.Host {
	c := ui.Current()
	ss := a.app.SettingsSignals()
	resolveChatModel := func() (state.ComposerModel, bool) {
		_ = ss.DefaultModelsRev.Get()
		_ = ss.DefaultChatModel.Get()
		_ = a.app.Signals.Watch(kit.DomainComposer)
		id := strings.TrimSpace(a.app.Prefs.Model)
		if idx := a.app.ModelIndexByID(id); idx >= 0 {
			return a.app.Models[idx], true
		}
		return a.app.ActiveModel()
	}
	// 构建期严禁直接写信号（防 OwnedWrites）：先读盘缓存至非信号快照并经 c.Post 异步同步至细粒度信号。
	if a.app.RT != nil && a.app.RT.Ext != nil && a.app.RT.Ext.ExtBundle != nil && a.app.RT.Ext.ExtBundle.Memory != nil && !st.MemoryLoaded {
		if cfg, err := a.app.RT.Ext.ExtBundle.Memory.Settings(); err == nil {
			st.MemoryModel = strings.TrimSpace(cfg.SummarizeModel)
			st.MemoryAutoEnabled = cfg.ProjectEnabled && cfg.AutoSummarizeEnabled
			st.MemoryLoaded = true
			if a.host != nil {
				a.host.defaultModelsMemPending = true
			}
			baseRev := ss.DefaultModelsRev.Peek()
			modelVal, autoVal := st.MemoryModel, st.MemoryAutoEnabled
			c.Post(func() {
				pending := a.host == nil || a.host.defaultModelsMemPending
				if a.host != nil {
					a.host.defaultModelsMemPending = false
				}
				if st.MemoryLoaded && pending && ss.DefaultModelsRev.Peek() == baseRev {
					a.app.SyncMemorySettingsSignal(modelVal, autoVal)
				}
			})
		} else {
			errMsg := err.Error()
			c.Post(func() {
				st.SetActionError(errMsg)
			})
		}
	}
	memPending := func() bool {
		return a.host != nil && a.host.defaultModelsMemPending
	}
	return defaultmodels.Host{
		DefaultChatModel: func() string {
			_ = ss.DefaultModelsRev.Get()
			_ = ss.DefaultChatModel.Get()
			_ = a.app.Signals.Watch(kit.DomainComposer)
			id := strings.TrimSpace(a.app.Prefs.Model)
			if id == "" || a.app.ModelIndexByID(id) < 0 {
				if active, ok := a.app.ActiveModel(); ok {
					return strings.TrimSpace(active.Id)
				}
			}
			return id
		},
		DefaultImageModel: func() string {
			_ = ss.DefaultModelsRev.Get()
			_ = ss.DefaultImageModel.Get()
			return strings.TrimSpace(a.app.Prefs.ImageModel)
		},
		TitleModel: func() string {
			_ = ss.DefaultModelsRev.Get()
			_ = ss.TitleModel.Get()
			return strings.TrimSpace(a.app.Prefs.TitleModel)
		},
		MemoryModel: func() string {
			sigVal := strings.TrimSpace(ss.MemoryModel.Get())
			_ = ss.DefaultModelsRev.Get()
			if memPending() {
				return st.MemoryModel
			}
			return sigVal
		},
		SideChatModel: func() string {
			_ = ss.SideChatModel.Get()
			_ = ss.DefaultModelsRev.Get()
			_ = a.app.Signals.Watch(kit.DomainPlugins)
			id, _ := a.sideChatDefaultModelValue()
			return id
		},
		ChatModels: func() []modelpicker.Option {
			_ = ss.DefaultModelsRev.Get()
			_ = a.app.Signals.Watch(kit.DomainComposer)
			return composerModelPickerOptions(a.app.Models)
		},
		ImageModels: func() []modelpicker.Option {
			_ = ss.DefaultModelsRev.Get()
			_ = a.app.Signals.Watch(kit.DomainComposer)
			return composerModelPickerOptions(setproviders.ImageModels(a.app))
		},
		EffectiveImageHint: func() string {
			_ = ss.DefaultModelsRev.Get()
			_ = a.app.Signals.Watch(kit.DomainComposer)
			imgs := setproviders.ImageModels(a.app)
			if len(imgs) > 0 {
				return strings.TrimSpace(imgs[0].Name)
			}
			return ""
		},
		AutoTitleEnabled: ss.AutoTitle.Get,
		MemoryAvailable: func() bool {
			_ = ss.DefaultModelsRev.Get()
			return a.app.RT != nil && a.app.RT.Ext != nil && a.app.RT.Ext.ExtBundle != nil && a.app.RT.Ext.ExtBundle.Memory != nil
		},
		MemoryAutoEnabled: func() bool {
			sigVal := ss.MemoryAutoEnabled.Get()
			_ = ss.DefaultModelsRev.Get()
			if memPending() {
				return st.MemoryAutoEnabled
			}
			return sigVal
		},
		SideChatEnabled: func() bool {
			_ = ss.SideChatEnabled.Get()
			_ = a.app.Signals.Watch(kit.DomainPlugins)
			_, enabled := a.sideChatDefaultModelValue()
			return enabled
		},
		Reduced: func() bool {
			_ = ss.ReduceMotion.Get()
			return a.app.WatchReduceMotion()
		},
		ChatThinkingOptions: func() []modelpicker.EffortOption {
			mdl, ok := resolveChatModel()
			if !ok || !kit.ModelHasAdjustableThinking(mdl.SupportsThinking, mdl.ThinkingOptions) {
				return nil
			}
			src := kit.ThinkingOptionsForModel(mdl.SupportsThinking, mdl.ThinkingOptions)
			out := make([]modelpicker.EffortOption, len(src))
			for i, item := range src {
				opt := item
				out[i] = modelpicker.EffortOption{
					ID:    string(opt.Value),
					Label: func() string { return opt.Label(locales.In(c.Locale())) },
					IsOff: opt.Value == llm.ThinkingOff,
				}
			}
			return out
		},
		ChatThinkingEffort: func() string {
			_ = ss.ThinkingEffort.Get()
			mdl, ok := resolveChatModel()
			if !ok || !kit.ModelHasAdjustableThinking(mdl.SupportsThinking, mdl.ThinkingOptions) {
				return ""
			}
			src := kit.ThinkingOptionsForModel(mdl.SupportsThinking, mdl.ThinkingOptions)
			if cur := a.app.Prefs.ResolvedThinkingEffort(); cur != "" {
				return string(src[kit.ThinkingOptionIndex(cur, src)].Value)
			}
			for _, raw := range mdl.ThinkingOptions {
				if raw.IsDefault {
					return string(raw.ID)
				}
			}
			return string(src[0].Value)
		},
		OnSelectChatEffort: func(effortID string) {
			a.app.Prefs.ThinkingEffort = strings.TrimSpace(effortID)
			a.app.LastChosenThinkingEffort = ""
			a.app.SavePreferences()
			a.app.SyncSessionModelAndEffortOnSwitch()
			if a.host.NotifyPopoutWindows != nil {
				a.host.NotifyPopoutWindows()
			}
			a.app.Signals.Notify(kit.DomainSettings)
		},
		OnSelectChatModel: func(modelID string) {
			setproviders.SetDefaultModelID(a.app, a.host.Providers, modelID)
		},
		OnSelectImageModel: func(modelID string) {
			setproviders.SetImageModelID(a.app, modelID)
		},
		OnSelectTitleModel: func(modelID string) {
			a.app.Prefs.TitleModel = strings.TrimSpace(modelID)
			a.app.SavePreferences()
			a.app.Signals.Notify(kit.DomainSettings)
		},
		OnSelectMemoryModel: func(modelID string) error {
			if a.app.RT == nil || a.app.RT.Ext == nil || a.app.RT.Ext.ExtBundle == nil || a.app.RT.Ext.ExtBundle.Memory == nil {
				return nil
			}
			store := a.app.RT.Ext.ExtBundle.Memory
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
			if a.host != nil {
				a.host.defaultModelsMemPending = false
			}
			a.memorySettingsState().Invalidate()
			a.app.SyncMemorySettingsSignal(st.MemoryModel, st.MemoryAutoEnabled)
			a.app.Signals.Notify(kit.DomainSettings)
			return nil
		},
		OnSelectSideChatModel: a.saveSideChatDefaultModel,
		OnOpenModelsSettings:  func() { a.switchSettingsSection(state.SecModels) },
	}
}

func (a *view) buildDefaultModelsSettingsPage(m locales.Messages) {
	st := a.defaultModelsState()
	defaultmodels.BuildPage(m, st, a.defaultModelsHost(st))
}

func (a *view) buildDefaultModelsSettingsOverlays() {
	ui.DynamicOn(func() bool {
		_ = a.app.Signals.Watch(kit.DomainSettings)
		_ = a.app.Signals.Watch(kit.DomainOverlays)
		return a.app.Settings.SettingsOpen && a.app.Settings.SettingsSection == state.SecDefaultModels
	}, func(active bool) {
		if !active {
			return
		}
		st := a.defaultModelsState()
		// 浮层文案经 reactiveMessages 响应式取语言，m 仅在窗口语言为空时兜底，与 locales.In("") 等价；
		// 构建体内不读语言，避免切语言整窗重建或重挂浮层。
		defaultmodels.BuildOverlays(locales.In(""), st, a.defaultModelsHost(st))
	})
}
