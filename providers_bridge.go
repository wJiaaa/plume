// providers_bridge.go 衔接根包 app 与 internal/providers：提供 Vault 加密存储懒初始化、
// ChatGPT 订阅通道接入/故障暂停、Magpie 双向启停/断开以及旧版 ~/.plume 只读重加密导入。
package main

import (
	"errors"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/llm"
	"plume/internal/locales"
	"plume/internal/magpie"
	"plume/internal/providers"
)

func (a *app) ensureProviderStore() *providers.Store {
	if a.dataDir == "" {
		return nil
	}
	if a.providerStore == nil || a.providerStore.DataDir() != a.dataDir {
		a.providerStore = providers.NewStore(a.dataDir)
		a.chatgptSource = nil
		a.chatgptProviders = nil
	}
	return a.providerStore
}

func (a *app) ensureChatGPTSource() *providers.ChatGPTSource {
	st := a.ensureProviderStore()
	if st == nil {
		return nil
	}
	if a.chatgptSource == nil {
		mgr := providers.NewChatGPTOAuthManager(providers.ChatGPTOAuthConfig{
			DataDir:    a.dataDir,
			Vault:      st.Vault(),
			HTTPClient: a.providerHTTPClient,
		})
		a.chatgptSource = providers.NewChatGPTSource(mgr)
	}
	return a.chatgptSource
}

// refreshChatGPTProviders 从加密盘面刷新内存态 ChatGPT 订阅供应商快照，避免 UI 每帧同步读盘解密。
func (a *app) refreshChatGPTProviders() {
	src := a.ensureChatGPTSource()
	if src == nil {
		a.chatgptProviders = nil
		return
	}
	list, err := src.List()
	if err != nil || len(list) == 0 {
		a.chatgptProviders = nil
		return
	}
	a.chatgptProviders = list
}

func (a *app) chatgptDisplayProviders() []llm.ProviderConfig {
	return a.chatgptProviders
}

func (a *app) updateChatGPTProvider(mutate func(*llm.ProviderConfig)) {
	src := a.ensureChatGPTSource()
	if src == nil {
		return
	}
	list, err := src.List()
	if err != nil || len(list) == 0 {
		return
	}
	cand := list[0]
	mutate(&cand)
	if err := src.Save(cand); err != nil {
		a.settingsModels.saveError = err.Error()
		return
	}
	a.settingsModels.saveError = ""
	a.refreshChatGPTProviders()
	a.rebuildModels()
}

func (a *app) saveChatGPTModel(next llm.ProviderModel, origModelID string) string {
	src := a.ensureChatGPTSource()
	if src == nil {
		return "provider not found"
	}
	list, err := src.List()
	if err != nil || len(list) == 0 {
		return "provider not found"
	}
	cand := list[0]
	next.Pricing = llm.ZeroPricing()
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
	if err := src.Save(cand); err != nil {
		return err.Error()
	}
	if origModelID != "" && origModelID != next.ModelID && a.prefs.Model == providers.ChatGPTProviderID+"/"+origModelID {
		a.prefs.Model = providers.ChatGPTProviderID + "/" + next.ModelID
		a.savePreferences()
	}
	a.refreshChatGPTProviders()
	a.rebuildModels()
	return ""
}

func (a *app) deleteChatGPTModels(modelIDs []string) {
	src := a.ensureChatGPTSource()
	if src == nil || len(modelIDs) == 0 {
		return
	}
	list, err := src.List()
	if err != nil || len(list) == 0 {
		return
	}
	drop := make(map[string]bool, len(modelIDs))
	for _, id := range modelIDs {
		drop[id] = true
	}
	cand := list[0]
	kept := make([]llm.ProviderModel, 0, len(cand.Models))
	for _, m := range cand.Models {
		if !drop[m.ModelID] {
			kept = append(kept, m)
		}
	}
	cand.Models = kept
	if err := src.Save(cand); err != nil {
		a.settingsModels.saveError = err.Error()
		return
	}
	a.settingsModels.saveError = ""
	a.refreshChatGPTProviders()
	a.rebuildModels()
}

func (a *app) deleteChatGPTProvider() {
	src := a.ensureChatGPTSource()
	if src == nil {
		return
	}
	if err := src.Remove(providers.ChatGPTProviderID); err != nil {
		a.settingsModels.saveError = err.Error()
		return
	}
	delete(a.settingsModels.providerTestResults, providers.ChatGPTProviderID)
	a.refreshChatGPTProviders()
	a.rebuildModels()
	next := ""
	if all := a.allDisplayProviders(); len(all) > 0 {
		next = all[0].ID
	}
	a.selectSettingsProvider(next)
}

func (a *app) clearProviderAPIKey(providerID string) {
	idx := a.findUserProviderIndex(providerID)
	if idx < 0 {
		return
	}
	if store := a.ensureProviderStore(); store != nil {
		if err := store.ClearProviderKey(providerID); err != nil {
			a.settingsModels.saveError = err.Error()
			return
		}
	}
	a.providers[idx].APIKey = ""
	a.providers[idx].HasKey = false
	if a.settingsModels.selectedID == providerID {
		a.settingsModels.draftAPIKey = ""
		a.settingsModels.keyDirty = false
		a.settingsModels.showAPIKey = false
	}
	a.settingsModels.saveError = ""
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
	list := append([]llm.ProviderConfig(nil), a.providers...)
	list[idx] = clean
	if err := a.persistProviders(list); err != nil {
		a.settingsModels.saveError = err.Error()
		return
	}
	a.providers = list
	a.rebuildModels()
	if lostDefault && len(added) > 0 {
		a.setDefaultModelID(providerID + "/" + added[0])
	}
}

func (a *app) handleTurnProviderFailure(providerID string, err error) {
	if err == nil || providerID != providers.ChatGPTProviderID {
		return
	}
	src := a.ensureChatGPTSource()
	if src == nil {
		return
	}
	var fail llm.Failure
	handled := false
	if errors.As(err, &fail) {
		var herr error
		handled, herr = src.OnFailure(providerID, fail)
		if herr != nil {
			handled = false
		}
	}
	// 无论是否由 OnFailure 暂停，还是由 EnsureAccessToken 遇到 invalid_grant/401 在盘面自动停用，均同步刷新内存快照与可用模型。
	prevEnabled := len(a.chatgptProviders) > 0 && a.chatgptProviders[0].Enabled
	prevLen := len(a.chatgptProviders)
	a.refreshChatGPTProviders()
	nowEnabled := len(a.chatgptProviders) > 0 && a.chatgptProviders[0].Enabled
	if handled || prevLen != len(a.chatgptProviders) || prevEnabled != nowEnabled {
		a.rebuildModels()
	}
}

// bootstrapProvidersAndGateway 按安全启动顺序先同步预读本地 Magpie 网关，再加载供应商并重建模型列表。
// 这样重启期间若 Magpie 仍连接则保留原选中模型不被覆写；若重启期间 Magpie 已断开则精确恢复 PreMagpieModel。
func (a *app) bootstrapProvidersAndGateway() error {
	wasMagpie := strings.HasPrefix(a.prefs.Model, "magpie/")
	if a.dataDir != "" {
		gw, err := magpie.Read(a.dataDir)
		if err != nil {
			a.gatewayError = err.Error()
		} else {
			a.gatewayError = ""
			a.gateway = gw
		}
	}
	loadErr := a.loadProviders()
	if !a.gateway.Connected && wasMagpie {
		a.restorePreMagpieModel()
	}
	return loadErr
}

func (a *app) restorePreMagpieModel() {
	avail := make([]providers.ModelRef, 0, len(a.models))
	for _, m := range a.models {
		avail = append(avail, providers.ModelRef{ProviderID: m.providerID, ModelID: m.modelID})
	}
	restored := false
	if prev, ok := a.magpieFallback.ResolveAfterDisconnect(avail); ok {
		prevID := prev.ProviderID + "/" + prev.ModelID
		if idx := a.modelIndexByID(prevID); idx >= 0 {
			a.modelIdx = idx
			a.prefs.Model = prevID
			restored = true
		}
	}
	if restored || a.prefs.PreMagpieModel != "" {
		a.prefs.PreMagpieModel = ""
		a.savePreferences()
	}
}

func (a *app) toggleMagpieEnabled(enabled bool) {
	if !a.gateway.Connected {
		return
	}
	wasMagpieModel := strings.HasPrefix(a.prefs.Model, "magpie/")
	v := enabled
	next := a.gateway
	next.Enabled = &v
	if a.dataDir != "" {
		if err := magpie.Write(a.dataDir, next); err != nil {
			a.pushToast(ui.Toast{Title: err.Error(), Type: "error"})
			return
		}
	}
	a.gateway = next
	a.rebuildModels()
	if !enabled && wasMagpieModel {
		a.restorePreMagpieModel()
		a.syncSessionModelAndEffortOnSwitch()
	}
}

func (a *app) disconnectMagpie() {
	if a.dataDir != "" {
		if err := magpie.Disconnect(a.dataDir); err != nil {
			a.pushToast(ui.Toast{Title: err.Error(), Type: "error"})
			return
		}
	}
	a.gatewayError = ""
	a.setGateway(magpie.Gateway{})
}

func (a *app) runLegacyPlumeImport() {
	store := a.ensureProviderStore()
	if store == nil {
		return
	}
	legacyDir := providers.DefaultLegacyHome()
	update := a.update
	go func() {
		scan, err := providers.ScanLegacyHome(legacyDir)
		if err != nil {
			update(func() { a.pushToast(ui.Toast{Title: err.Error(), Type: "error"}) })
			return
		}
		if !scan.Exists || scan.ProviderCount == 0 {
			update(func() { a.pushToast(ui.Toast{Title: locales.ProviderLegacyImportNone()}) })
			return
		}
		res, ierr := providers.ImportLegacy(legacyDir, store, providers.LegacyImportOptions{})
		update(func() {
			if ierr != nil {
				a.pushToast(ui.Toast{Title: ierr.Error(), Type: "error"})
				return
			}
			_ = a.loadProviders() // 刷新内存供应商列表与模型选择器
			if res.ImportedProviders == 0 && res.SkippedProviders > 0 {
				a.pushToast(ui.Toast{Title: locales.ProviderLegacyImportSkipped()})
				return
			}
			a.pushToast(ui.Toast{
				Title: locales.ProviderLegacyImportDone(res.ImportedProviders, res.ReencryptedKeys),
				Type:  "success",
			})
		})
	}()
}

func parseModelRefString(fullID string) providers.ModelRef {
	providerID, modelID, ok := strings.Cut(strings.TrimSpace(fullID), "/")
	if !ok || providerID == "" || modelID == "" {
		return providers.ModelRef{}
	}
	return providers.ModelRef{ProviderID: providerID, ModelID: modelID}
}
