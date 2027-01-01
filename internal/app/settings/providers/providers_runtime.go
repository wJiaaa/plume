// providers_runtime.go 管理多协议模型供应商的持久化读写、模型目录聚合、多协议客户端路由与增删改操作。
package providers

import (
	"strings"

	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/app/state/kit/pane"
	"plume/internal/core/agent"
	"plume/internal/core/llm"
	"plume/internal/core/llm/ops"
)

// loadProviders 从数据目录经 Vault 加密加载自有供应商（绝不信任文件中的明文 apiKey）并刷新全局可用模型列表。
func (a *view) loadProviders() error {
	store := a.ensureProviderStore()
	if store == nil {
		return nil
	}
	loaded, err := store.Load()
	if loaded != nil || err == nil {
		a.app.Providers = loaded
		a.rebuildModels()
	}
	return err
}
func (a *view) persistProviders(list []llm.ProviderConfig) error {
	if store := a.ensureProviderStore(); store != nil {
		return store.Save(list)
	}
	return nil
}

// allDisplayProviders 返回设置页左侧展示的全部供应商：用户自有供应商 + 外部插件托管供应商。
func (a *view) allDisplayProviders() []llm.ProviderConfig {
	pluginList := a.uniquePluginProviders()
	out := make([]llm.ProviderConfig, 0, len(a.app.Providers)+len(pluginList))
	out = append(out, a.app.Providers...)
	out = append(out, pluginList...)
	return out
}

// rebuildModels 单向合成直连真 API 供应商模型（含外部插件供应商）及 AgentRegistry 外部引擎模型到全局模型目录。
func (a *view) rebuildModels() {
	var next []pane.ComposerModel
	seen := make(map[string]struct{})
	hostCaps := pluginapi.DefaultHarnessCapabilities()
	hostTools := pluginapi.AllNativeToolGroups()
	appendAll := func(items []pane.ComposerModel) {
		for _, m := range items {
			if m.Id == "" {
				continue
			}
			if _, dup := seen[m.Id]; dup {
				continue
			}
			seen[m.Id] = struct{}{}
			next = append(next, m)
		}
	}
	appendAll(buildDirectProviderComposerModels(a.app.Providers, hostCaps, hostTools))
	appendAll(buildDirectProviderComposerModels(a.uniquePluginProviders(), hostCaps, hostTools))
	extModels, extPending := a.collectExternalEngineModels()
	appendAll(extModels)
	a.app.ReplaceModels(next)
	providerPending := a.app.ProviderRegistry != nil && a.app.ProviderRegistry.HasFailedSources()

	curModel := a.app.Prefs.Model()
	idx := a.app.ModelIndexByID(curModel)
	if idx < 0 {
		idx = 0
	}
	// 当外部引擎或外部插件供应商源尚未完成冷启动或暂处于拉取失败态时，仅临时回落展示下标，
	// 严禁覆写用户持久化的默认模型偏好，待插件恢复上报后自动重新命中。
	if !extPending && !providerPending && len(next) > 0 && curModel != "" && curModel != next[idx].Id {
		a.app.Prefs.SetModel(next[idx].Id)
	}
	if explicit := a.app.ExplicitSessionModelIDFor(a.app.CurrentID); explicit != "" {
		if explicitIdx := a.app.ModelIndexByID(explicit); explicitIdx >= 0 {
			idx = explicitIdx
		}
	}
	a.app.SetModelIdx(idx)
	a.modelsState().BumpPageRev()
	for _, cp := range a.app.DraftPanes() {
		if cp != nil {
			cp.EnsureComposer().ComposerSignals().BumpDraft()
		}
	}
	a.notifyPopoutWindows()
}

// createTurnModel 根据当前模型所属供应商与协议构造对应的直连真 API agent.Model 客户端。
// 非直连模型（如外部 own_models CLI 引擎）直接返回 nil，绝不误建 HTTP 客户端。
func (a *view) createTurnModel(model pane.ComposerModel) agent.Model {
	if !model.EngineMeta().CanDirectAPI() {
		return nil
	}
	if npm := a.app.NewProviderModel; npm != nil {
		return npm(model)
	}
	cfg := llm.ProviderConfig{
		ID:      model.ProviderID,
		Name:    model.Provider,
		API:     model.Api,
		BaseURL: model.BaseURL,
		APIKey:  model.ApiKey,
		Route:   model.Route,
		Enabled: true,
		Models: []llm.ProviderModel{{
			ModelID:         model.ModelID,
			ContextWindow:   model.ContextTokens,
			MaxOutputTokens: model.MaxOutputTokens,
		}},
	}
	a.attachManagedTokenSource(&cfg, model.ManagedBy)
	return ops.NewProviderClient(cfg, model.ModelID, model.MaxOutputTokens, a.app.ProviderHTTPClient)
}

func (a *view) findUserProviderIndex(id string) int {
	for i := range a.app.Providers {
		if a.app.Providers[i].ID == id {
			return i
		}
	}
	return -1
}

func (a *view) findDisplayProvider(id string) *llm.ProviderConfig {
	all := a.allDisplayProviders()
	for i := range all {
		if all[i].ID == id {
			p := all[i]
			return &p
		}
	}
	return nil
}

func (a *view) addProvider(name, baseURL string, api llm.APIFormat, apiKey string, autoFetch bool) error {
	takenNames := make([]string, 0, len(a.app.Providers))
	for _, existing := range a.app.Providers {
		takenNames = append(takenNames, existing.Name)
	}
	p := llm.ProviderConfig{
		ID: llm.MakeProviderID(name, a.app.Providers), Name: llm.UniqueProviderName(takenNames, strings.TrimSpace(name)),
		API: api, BaseURL: strings.TrimSpace(baseURL), APIKey: strings.TrimSpace(apiKey), Enabled: true, Models: []llm.ProviderModel{},
	}
	clean, err := llm.ValidateProvider(p)
	if err != nil {
		return err
	}
	providers := append(append([]llm.ProviderConfig(nil), a.app.Providers...), clean)
	if err := a.persistProviders(providers); err != nil {
		return err
	}
	a.app.Providers = providers
	a.rebuildModels()
	a.selectSettingsProvider(clean.ID)
	if autoFetch {
		a.runProviderFetchModels(clean.ID)
	}
	return nil
}

func (a *view) updateProvider(id string, mutate func(*llm.ProviderConfig)) {
	idx := a.findUserProviderIndex(id)
	if idx < 0 {
		a.updateManagedProvider(id, mutate)
		return
	}
	prev := a.app.Providers[idx]
	cand := prev
	mutate(&cand)
	clean, err := llm.ValidateProvider(cand)
	if err != nil {
		st := a.modelsState()
		st.SaveError = err.Error()
		st.BumpPageRev()
		return
	}
	providers := append([]llm.ProviderConfig(nil), a.app.Providers...)
	providers[idx] = clean
	if err := a.persistProviders(providers); err != nil {
		st := a.modelsState()
		st.SaveError = err.Error()
		st.BumpPageRev()
		return
	}
	a.app.Providers = providers
	a.modelsState().SaveError = ""
	if clean.BaseURL != prev.BaseURL || clean.API != prev.API || clean.APIKey != prev.APIKey {
		a.clearProviderTestResult(id)
	}
	a.rebuildModels()
}

func (a *view) deleteProvider(id string) {
	idx := a.findUserProviderIndex(id)
	if idx < 0 {
		a.deleteManagedProvider(id)
		return
	}
	providers := append([]llm.ProviderConfig(nil), a.app.Providers[:idx]...)
	providers = append(providers, a.app.Providers[idx+1:]...)
	if err := a.persistProviders(providers); err != nil {
		st := a.modelsState()
		st.SaveError = err.Error()
		st.BumpPageRev()
		return
	}
	a.app.Providers = providers
	a.clearProviderTestResult(id)
	a.rebuildModels()
	next := ""
	if all := a.allDisplayProviders(); len(all) > 0 {
		next = all[0].ID
	}
	a.selectSettingsProvider(next)
}

func (a *view) saveProviderModel(providerID string, next llm.ProviderModel, origModelID string) string {
	idx := a.findUserProviderIndex(providerID)
	if idx < 0 {
		return a.saveManagedProviderModel(providerID, next, origModelID)
	}
	cand := a.app.Providers[idx]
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
	providers := append([]llm.ProviderConfig(nil), a.app.Providers...)
	providers[idx] = clean
	if err := a.persistProviders(providers); err != nil {
		return err.Error()
	}
	a.app.Providers = providers
	a.migrateRenamedModelPrefs(providerID, origModelID, next.ModelID)
	a.rebuildModels()
	if a.app.Prefs.Model() == "" && len(a.app.Models()) > 0 {
		a.setDefaultModelID(providerID + "/" + next.ModelID)
	}
	return ""
}

// migrateRenamedModelPrefs 在模型 ID 重命名成功后同步更新全部 5 项偏好引用，并对星标列表去重。
func (a *view) migrateRenamedModelPrefs(providerID, origModelID, nextModelID string) {
	if origModelID == "" || origModelID == nextModelID {
		return
	}
	oldFull, newFull := providerID+"/"+origModelID, providerID+"/"+nextModelID
	changedPref := false
	if a.app.Prefs.Model() == oldFull {
		a.app.Prefs.SetModel(newFull)
		changedPref = true
	}
	if a.app.Prefs.ImageModel() == oldFull {
		a.app.Prefs.SetImageModel(newFull)
		changedPref = true
	}
	if a.app.Prefs.TitleModel() == oldFull {
		a.app.Prefs.SetTitleModel(newFull)
		changedPref = true
	}
	if a.app.Prefs.SideChatDefaultModel() == oldFull {
		a.app.Prefs.SetSideChatDefaultModel(newFull)
		changedPref = true
	}
	if starred := a.app.Prefs.StarredModels(); len(starred) > 0 {
		nextStarred := make([]string, 0, len(starred))
		seen := make(map[string]struct{}, len(starred))
		updated := false
		for _, id := range starred {
			if id == oldFull {
				id = newFull
				updated = true
			}
			if _, dup := seen[id]; dup {
				continue
			}
			seen[id] = struct{}{}
			nextStarred = append(nextStarred, id)
		}
		if updated {
			a.app.Prefs.SetStarredModels(nextStarred)
			changedPref = true
		}
	}
	if changedPref {
		a.app.SavePreferences()
	}
}

func (a *view) deleteProviderModels(providerID string, modelIDs []string) {
	idx := a.findUserProviderIndex(providerID)
	if idx < 0 {
		a.deleteManagedProviderModels(providerID, modelIDs)
		return
	}
	if len(modelIDs) == 0 {
		return
	}
	drop := make(map[string]bool, len(modelIDs))
	for _, id := range modelIDs {
		drop[id] = true
	}
	cand, kept := a.app.Providers[idx], make([]llm.ProviderModel, 0, len(a.app.Providers[idx].Models))
	for _, m := range cand.Models {
		if !drop[m.ModelID] {
			kept = append(kept, m)
		}
	}
	cand.Models = kept
	clean, err := llm.ValidateProvider(cand)
	if err == nil {
		nextList := append([]llm.ProviderConfig(nil), a.app.Providers...)
		nextList[idx] = clean
		if err = a.persistProviders(nextList); err == nil {
			a.app.Providers = nextList
			a.rebuildModels()
			return
		}
	}
	st := a.modelsState()
	st.SaveError = err.Error()
	st.BumpPageRev()
}
