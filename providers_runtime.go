// providers_runtime.go 管理多协议模型供应商的持久化读写、模型目录聚合、多协议客户端路由与增删改操作。
package main

import (
	"strings"

	"plume/internal/agent"
	"plume/internal/llm"
	"plume/internal/locales"
	"plume/internal/providers"
)

const magpieVirtualProviderID = "magpie"

// loadProviders 从数据目录经 Vault 加密加载自有供应商（绝不信任文件中的明文 apiKey）并刷新全局可用模型列表。
func (a *app) loadProviders() error {
	store := a.ensureProviderStore()
	if store == nil {
		return nil
	}
	a.refreshChatGPTProviders()
	loaded, err := store.Load()
	if loaded != nil || err == nil {
		a.providers = loaded
		a.rebuildModels()
	}
	return err
}

func (a *app) persistProviders(list []llm.ProviderConfig) error {
	if store := a.ensureProviderStore(); store != nil {
		return store.Save(list)
	}
	return nil
}

// allDisplayProviders 返回设置页左侧展示的全部供应商：用户自有供应商 + ChatGPT 订阅通道 + 已连接/报错的 Magpie 托管供应商。
func (a *app) allDisplayProviders() []llm.ProviderConfig {
	chatgptList := a.chatgptDisplayProviders()
	out := make([]llm.ProviderConfig, 0, len(a.providers)+len(chatgptList)+1)
	out = append(out, a.providers...)
	out = append(out, chatgptList...)
	if a.gateway.Connected || a.gatewayError != "" || a.settingsModels.setupExpanded {
		models := make([]llm.ProviderModel, 0, len(a.gateway.Models))
		for _, m := range a.gateway.Models {
			ctxWin := m.Context
			if ctxWin <= 0 {
				ctxWin = llm.DefaultContextWindow
			}
			models = append(models, llm.ProviderModel{
				ModelID:          m.ID,
				Name:             m.Name,
				ContextWindow:    ctxWin,
				MaxOutputTokens:  llm.DefaultMaxOutputTokens,
				SupportsThinking: true,
				SupportsImages:   true,
				SupportsTools:    true,
			})
		}
		name := strings.TrimSpace(a.gateway.Name)
		if name == "" {
			name = "Magpie"
		}
		api := llm.APIFormat(strings.TrimSpace(a.gateway.API))
		if !llm.IsValidAPIFormat(api) {
			api = llm.APIAnthropicMessages
		}
		out = append(out, llm.ProviderConfig{
			ID:        magpieVirtualProviderID,
			Name:      name,
			API:       api,
			BaseURL:   a.gateway.BaseURL,
			APIKey:    a.gateway.APIKey,
			Enabled:   a.gateway.Connected && a.gateway.IsEnabled(),
			Models:    models,
			ManagedBy: "Magpie",
		})
	}
	return out
}

// rebuildModels 合并已启用的用户供应商模型、ChatGPT 订阅通道模型与已连接且启用的 Magpie 网关模型到全局 a.models。
func (a *app) rebuildModels() {
	a.models = nil
	appendProviderModels := func(list []llm.ProviderConfig) {
		for _, p := range list {
			if !p.Enabled {
				continue
			}
			for _, m := range p.Models {
				if llm.IsImageModel(m) {
					continue
				}
				display := m.Name
				if display == "" {
					display = m.ModelID
				}
				a.models = append(a.models, composerModel{
					id:               p.ID + "/" + m.ModelID,
					providerID:       p.ID,
					modelID:          m.ModelID,
					name:             display,
					provider:         p.Name,
					window:           formatWindow(m.ContextWindow),
					contextTokens:    m.ContextWindow,
					api:              p.API,
					baseURL:          p.BaseURL,
					apiKey:           p.APIKey,
					maxOutputTokens:  m.MaxOutputTokens,
					supportsThinking: m.SupportsThinking,
					thinkingOptions:  llm.ModelThinkingOptions(m.SupportsThinking, m.ThinkingOptions),
					supportsImages:   m.SupportsImages,
					supportsTools:    m.SupportsTools,
					route:            p.Route,
					managedBy:        p.ManagedBy,
				})
			}
		}
	}
	appendProviderModels(a.providers)
	appendProviderModels(a.chatgptDisplayProviders())

	if a.gateway.Connected && a.gateway.IsEnabled() {
		name := strings.TrimSpace(a.gateway.Name)
		if name == "" {
			name = "Magpie"
		}
		magpieAPI := llm.APIFormat(strings.TrimSpace(a.gateway.API))
		if !llm.IsValidAPIFormat(magpieAPI) {
			magpieAPI = llm.APIAnthropicMessages
		}
		for _, model := range a.gateway.Models {
			if llm.IsImageModel(llm.ProviderModel{ModelID: model.ID}) {
				continue
			}
			a.models = append(a.models, composerModel{
				id:               "magpie/" + model.ID,
				providerID:       magpieVirtualProviderID,
				modelID:          model.ID,
				name:             model.Name,
				provider:         name,
				window:           formatWindow(model.Context),
				contextTokens:    model.Context,
				api:              magpieAPI,
				baseURL:          a.gateway.BaseURL,
				apiKey:           a.gateway.APIKey,
				maxOutputTokens:  llm.DefaultMaxOutputTokens,
				supportsThinking: true,
				thinkingOptions:  llm.DefaultThinkingOptions(),
				supportsImages:   true,
				supportsTools:    true,
				managedBy:        "Magpie",
			})
		}
	}

	a.modelIdx = a.modelIndexByID(a.prefs.Model)
	if a.modelIdx < 0 && a.gateway.DefaultModel != "" && a.gateway.IsEnabled() {
		a.modelIdx = a.modelIndexByID("magpie/" + a.gateway.DefaultModel)
	}
	if a.modelIdx < 0 {
		a.modelIdx = 0
	}
	if len(a.models) > 0 && a.prefs.Model != "" && a.prefs.Model != a.models[a.modelIdx].id {
		a.prefs.Model = a.models[a.modelIdx].id
	}
	a.modelsGen++
	a.notifyPopoutWindows()
}

// createTurnModel 根据当前模型所属供应商与协议构造对应的 agent.Model 客户端。
// Magpie 网关模型继续走 a.newModel，保证已有测试替身与行为完全兼容。
func (a *app) createTurnModel(model composerModel) agent.Model {
	if model.providerID == magpieVirtualProviderID || model.managedBy == "Magpie" {
		return a.newModel(a.gateway, model.modelID)
	}
	if a.newProviderModel != nil {
		return a.newProviderModel(model)
	}
	cfg := llm.ProviderConfig{
		ID:      model.providerID,
		Name:    model.provider,
		API:     model.api,
		BaseURL: model.baseURL,
		APIKey:  model.apiKey,
		Route:   model.route,
		Enabled: true,
	}
	if model.providerID == providers.ChatGPTProviderID && model.managedBy == providers.ChatGPTPluginID &&
		model.route == llm.ProviderRouteChatGPTPlan && strings.TrimRight(strings.TrimSpace(model.baseURL), "/") == providers.ChatGPTBaseURL {
		if src := a.ensureChatGPTSource(); src != nil {
			cfg.TokenSource = src.OAuth().EnsureAccessToken
		}
	}
	return llm.NewProviderClient(cfg, model.modelID, model.maxOutputTokens, a.providerHTTPClient)
}

func (a *app) findUserProviderIndex(id string) int {
	for i := range a.providers {
		if a.providers[i].ID == id {
			return i
		}
	}
	return -1
}

func (a *app) findDisplayProvider(id string) *llm.ProviderConfig {
	all := a.allDisplayProviders()
	for i := range all {
		if all[i].ID == id {
			p := all[i]
			return &p
		}
	}
	return nil
}

func (a *app) selectSettingsProvider(id string) {
	if a.settingsModels.selectedID == id {
		return
	}
	st := &a.settingsModels
	st.selectedID, st.renaming, st.saveError, st.fetchError = id, false, "", ""
	st.selectingModels, st.selectedModels, st.rowMenuModelID = false, nil, ""
	st.syncEditorDraft(a.findDisplayProvider(id))
}

func (a *app) addProvider(name, baseURL string, api llm.APIFormat, apiKey string, autoFetch bool) error {
	takenNames := make([]string, 0, len(a.providers))
	for _, existing := range a.providers {
		takenNames = append(takenNames, existing.Name)
	}
	p := llm.ProviderConfig{
		ID:      llm.MakeProviderID(name, a.providers),
		Name:    llm.UniqueProviderName(takenNames, strings.TrimSpace(name)),
		API:     api,
		BaseURL: strings.TrimSpace(baseURL),
		APIKey:  strings.TrimSpace(apiKey),
		Enabled: true,
		Models:  []llm.ProviderModel{},
	}
	clean, err := llm.ValidateProvider(p)
	if err != nil {
		return err
	}
	providers := append(append([]llm.ProviderConfig(nil), a.providers...), clean)
	if err := a.persistProviders(providers); err != nil {
		return err
	}
	a.providers = providers
	a.rebuildModels()
	a.selectSettingsProvider(clean.ID)
	if autoFetch {
		a.runProviderFetchModels(clean.ID)
	}
	return nil
}

func (a *app) updateProvider(id string, mutate func(*llm.ProviderConfig)) {
	if id == providers.ChatGPTProviderID {
		a.updateChatGPTProvider(mutate)
		return
	}
	idx := a.findUserProviderIndex(id)
	if idx < 0 {
		return
	}
	cand := a.providers[idx]
	mutate(&cand)
	clean, err := llm.ValidateProvider(cand)
	if err != nil {
		a.settingsModels.saveError = err.Error()
		return
	}
	providers := append([]llm.ProviderConfig(nil), a.providers...)
	providers[idx] = clean
	if err := a.persistProviders(providers); err != nil {
		a.settingsModels.saveError = err.Error()
		return
	}
	a.providers = providers
	a.settingsModels.saveError = ""
	a.rebuildModels()
}

func (a *app) deleteProvider(id string) {
	if id == providers.ChatGPTProviderID {
		a.deleteChatGPTProvider()
		return
	}
	idx := a.findUserProviderIndex(id)
	if idx < 0 {
		return
	}
	providers := append([]llm.ProviderConfig(nil), a.providers[:idx]...)
	providers = append(providers, a.providers[idx+1:]...)
	if err := a.persistProviders(providers); err != nil {
		a.settingsModels.saveError = err.Error()
		return
	}
	a.providers = providers
	delete(a.settingsModels.providerTestResults, id)
	a.rebuildModels()
	next := ""
	if all := a.allDisplayProviders(); len(all) > 0 {
		next = all[0].ID
	}
	a.selectSettingsProvider(next)
}

func (a *app) saveProviderModel(providerID string, next llm.ProviderModel, origModelID string) string {
	if providerID == providers.ChatGPTProviderID {
		return a.saveChatGPTModel(next, origModelID)
	}
	idx := a.findUserProviderIndex(providerID)
	if idx < 0 {
		return locales.ProviderNotFound()
	}
	cand := a.providers[idx]
	models := append([]llm.ProviderModel(nil), cand.Models...)
	replaced := false
	if origModelID != "" {
		for i := range models {
			if models[i].ModelID == origModelID {
				models[i] = next
				replaced = true
				break
			}
		}
	}
	if !replaced {
		models = append(models, next)
	}
	cand.Models = models
	clean, err := llm.ValidateProvider(cand)
	if err != nil {
		return err.Error()
	}
	providers := append([]llm.ProviderConfig(nil), a.providers...)
	providers[idx] = clean
	if err := a.persistProviders(providers); err != nil {
		return err.Error()
	}
	a.providers = providers
	if origModelID != "" && origModelID != next.ModelID {
		oldFull, newFull := providerID+"/"+origModelID, providerID+"/"+next.ModelID
		if a.prefs.Model == oldFull || a.prefs.ImageModel == oldFull {
			if a.prefs.Model == oldFull {
				a.prefs.Model = newFull
			}
			if a.prefs.ImageModel == oldFull {
				a.prefs.ImageModel = newFull
			}
			a.savePreferences()
		}
	}
	a.rebuildModels()
	if a.prefs.Model == "" && len(a.models) > 0 {
		a.setDefaultModelID(providerID + "/" + next.ModelID)
	}
	return ""
}

func (a *app) deleteProviderModels(providerID string, modelIDs []string) {
	if providerID == providers.ChatGPTProviderID {
		a.deleteChatGPTModels(modelIDs)
		return
	}
	idx := a.findUserProviderIndex(providerID)
	if idx < 0 || len(modelIDs) == 0 {
		return
	}
	drop := make(map[string]bool, len(modelIDs))
	for _, id := range modelIDs {
		drop[id] = true
	}
	cand := a.providers[idx]
	kept := make([]llm.ProviderModel, 0, len(cand.Models))
	for _, m := range cand.Models {
		if !drop[m.ModelID] {
			kept = append(kept, m)
		}
	}
	cand.Models = kept
	clean, err := llm.ValidateProvider(cand)
	if err != nil {
		a.settingsModels.saveError = err.Error()
		return
	}
	providers := append([]llm.ProviderConfig(nil), a.providers...)
	providers[idx] = clean
	if err := a.persistProviders(providers); err != nil {
		a.settingsModels.saveError = err.Error()
		return
	}
	a.providers = providers
	a.rebuildModels()
}
