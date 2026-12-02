// providers_runtime.go 管理多协议模型供应商的持久化读写、模型目录聚合、多协议客户端路由与增删改操作。
package main

import (
	"strings"

	"plume/internal/agent"
	"plume/internal/llm"
)

const magpieVirtualProviderID = "magpie"

// loadProviders 从数据目录读取 providers.json 并刷新全局可用模型列表。
func (a *app) loadProviders() error {
	loaded, err := llm.LoadProviders(a.dataDir)
	if err != nil {
		return err
	}
	a.providers = loaded
	a.rebuildModels()
	return nil
}

func (a *app) persistProviders(providers []llm.ProviderConfig) error {
	if a.dataDir == "" {
		return nil
	}
	return llm.SaveProviders(a.dataDir, providers)
}

// allDisplayProviders 返回设置页左侧展示的全部供应商：用户自有供应商 + 已连接/报错的 Magpie 托管供应商。
func (a *app) allDisplayProviders() []llm.ProviderConfig {
	out := make([]llm.ProviderConfig, 0, len(a.providers)+1)
	out = append(out, a.providers...)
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
		out = append(out, llm.ProviderConfig{
			ID:        magpieVirtualProviderID,
			Name:      "Magpie",
			API:       llm.APIAnthropicMessages,
			BaseURL:   a.gateway.BaseURL,
			APIKey:    a.gateway.APIKey,
			Enabled:   a.gateway.Connected,
			Models:    models,
			ManagedBy: "Magpie",
		})
	}
	return out
}

// rebuildModels 合并已启用的用户供应商模型与已连接 Magpie 网关模型到全局 a.models，并维护当前选中下标。
func (a *app) rebuildModels() {
	a.models = nil
	for _, p := range a.providers {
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
			})
		}
	}
	if a.gateway.Connected {
		for _, model := range a.gateway.Models {
			if llm.IsImageModel(llm.ProviderModel{ModelID: model.ID}) {
				continue
			}
			a.models = append(a.models, composerModel{
				id:               "magpie/" + model.ID,
				providerID:       magpieVirtualProviderID,
				modelID:          model.ID,
				name:             model.Name,
				provider:         "Magpie",
				window:           formatWindow(model.Context),
				contextTokens:    model.Context,
				api:              llm.APIAnthropicMessages,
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
	if a.modelIdx < 0 && a.gateway.DefaultModel != "" {
		a.modelIdx = a.modelIndexByID("magpie/" + a.gateway.DefaultModel)
	}
	if a.modelIdx < 0 {
		a.modelIdx = 0
	}
	if len(a.models) > 0 && a.prefs.Model != "" && a.prefs.Model != a.models[a.modelIdx].id {
		a.prefs.Model = a.models[a.modelIdx].id
	}
	a.modelsGen++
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
		Enabled: true,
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
	a.settingsModels.selectedID = id
	a.settingsModels.renaming = false
	a.settingsModels.saveError = ""
	a.settingsModels.fetchError = ""
	a.settingsModels.selectingModels = false
	a.settingsModels.selectedModels = nil
	a.settingsModels.rowMenuModelID = ""
	a.settingsModels.syncEditorDraft(a.findDisplayProvider(id))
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
	idx := a.findUserProviderIndex(providerID)
	if idx < 0 {
		return "provider not found"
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
	if origModelID != "" && origModelID != next.ModelID && a.prefs.Model == providerID+"/"+origModelID {
		a.prefs.Model = providerID + "/" + next.ModelID
		a.savePreferences()
	}
	a.rebuildModels()
	if a.prefs.Model == "" && len(a.models) > 0 {
		a.setDefaultModelID(providerID + "/" + next.ModelID)
	}
	return ""
}

func (a *app) deleteProviderModels(providerID string, modelIDs []string) {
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

// applyFetchedModels 应用拉取弹窗的改动。被删的若是默认模型、又加了新的，默认换成新加的第一个（对齐 Electron applyChange）；
// 只删不加时由 rebuildModels 落到下一个可用的。
func (a *app) applyFetchedModels(providerID string, addIDs, removeIDs []string) {
	idx := a.findUserProviderIndex(providerID)
	if idx < 0 {
		return
	}
	removeSet := make(map[string]bool, len(removeIDs))
	for _, id := range removeIDs {
		removeSet[id] = true
	}
	lostDefault := a.prefs.Model == ""
	cand := a.providers[idx]
	kept := make([]llm.ProviderModel, 0, len(cand.Models)+len(addIDs))
	seen := map[string]bool{}
	for _, m := range cand.Models {
		if removeSet[m.ModelID] {
			if a.prefs.Model == providerID+"/"+m.ModelID {
				lostDefault = true
			}
			continue
		}
		seen[m.ModelID] = true
		kept = append(kept, m)
	}
	added := []string{}
	for _, id := range addIDs {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] || removeSet[id] {
			continue
		}
		seen[id] = true
		added = append(added, id)
		kept = append(kept, llm.ApplyImageModelDefaults(llm.DefaultProviderModel(cand.BaseURL, id)))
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
	if lostDefault && len(added) > 0 {
		a.setDefaultModelID(providerID + "/" + added[0])
	}
}
