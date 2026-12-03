// providers_actions.go 负责供应商连接测试、拉取端点模型列表与导入导出文件的异步执行。
package main

import (
	"context"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"plume/internal/llm"
	"plume/internal/locales"
	"plume/internal/providers"
)

func (a *app) runProviderTest(providerID, targetModelID string) {
	if providerID == providers.ChatGPTProviderID && a.settingsModels.chatgptDeleting {
		return
	}
	p := a.findDisplayProvider(providerID)
	if p == nil {
		return
	}
	st := &a.settingsModels
	if targetModelID == "" {
		if st.testingProviders == nil {
			st.testingProviders = map[string]bool{}
		}
		if st.testingProviders[providerID] {
			return
		}
		st.testingProviders[providerID] = true
	} else {
		fullKey := providerID + "/" + targetModelID
		if st.testingModels == nil {
			st.testingModels = map[string]bool{}
		}
		if st.testingModels[fullKey] {
			return
		}
		st.testingModels[fullKey] = true
	}

	snap := *p
	if snap.ID == providers.ChatGPTProviderID && snap.ManagedBy == providers.ChatGPTPluginID &&
		snap.Route == llm.ProviderRouteChatGPTPlan && strings.TrimRight(strings.TrimSpace(snap.BaseURL), "/") == providers.ChatGPTBaseURL {
		if src := a.ensureChatGPTSource(); src != nil {
			snap.TokenSource = src.OAuth().EnsureAccessToken
		}
	}
	client := a.providerHTTPClient
	if client == nil {
		client = http.DefaultClient
	}
	update := a.update
	go func() {
		res := llm.TestProviderConnection(context.Background(), snap, targetModelID, client)
		update(func() {
			if providerID == providers.ChatGPTProviderID {
				a.refreshChatGPTProviders()
				a.rebuildModels()
			}
			if targetModelID == "" {
				delete(a.settingsModels.testingProviders, providerID)
				if a.settingsModels.providerTestResults == nil {
					a.settingsModels.providerTestResults = map[string]llm.ProviderTestResult{}
				}
				a.settingsModels.providerTestResults[providerID] = res
			} else {
				fullKey := providerID + "/" + targetModelID
				delete(a.settingsModels.testingModels, fullKey)
				if a.settingsModels.modelTestResults == nil {
					a.settingsModels.modelTestResults = map[string]llm.ProviderTestResult{}
				}
				a.settingsModels.modelTestResults[fullKey] = res
			}
		})
	}()
}

func (a *app) runProviderFetchModels(providerID string) {
	p := a.findDisplayProvider(providerID)
	if p == nil || p.ManagedBy != "" {
		return
	}
	st := &a.settingsModels
	if st.fetchingProviders == nil {
		st.fetchingProviders = map[string]bool{}
	}
	if st.fetchingProviders[providerID] {
		return
	}
	st.fetchingProviders[providerID] = true
	st.fetchError = ""

	snap := *p
	client := a.providerHTTPClient
	if client == nil {
		client = http.DefaultClient
	}
	update := a.update
	go func() {
		res := llm.FetchProviderModels(context.Background(), snap, client)
		update(func() {
			delete(a.settingsModels.fetchingProviders, providerID)
			if !res.OK {
				if a.settingsModels.selectedID == providerID {
					a.settingsModels.fetchError = res.Error
				}
				return
			}
			if a.settingsOpen && a.settingsSection == secModels && a.settingsModels.selectedID == providerID {
				a.settingsModels.openFetchModal(providerID, res.Models)
			}
		})
	}()
}

func (a *app) exportProvidersFile() {
	if a.saveFileDialog == nil || len(a.providers) == 0 {
		return
	}
	body, containsSecrets, err := llm.SerializeProviderBundle(a.providers)
	if err != nil {
		a.pushToast(ui.Toast{Title: err.Error(), Type: "error"})
		return
	}
	saveFn, update := a.saveFileDialog, a.update
	count := len(a.providers)
	go func() {
		path, err := saveFn(mygo.SaveDialogOptions{
			Title: locales.ProviderTransferExportTitle(),
			// 文件夹里按眼睛排序的名字，所以用本地时间。
			DefaultPath: "plume-providers-" + time.Now().Format("20060102-1504") + ".json",
			Filters:     []mygo.FileFilter{{Name: "JSON", Extensions: []string{"json"}}},
		})
		if err != nil || path == "" {
			return
		}
		writeErr := llm.WriteProviderBundle(path, body)
		update(func() {
			if writeErr != nil {
				a.pushToast(ui.Toast{Title: writeErr.Error(), Type: "error"})
				return
			}
			if containsSecrets {
				a.pushToast(ui.Toast{Title: locales.ProviderTransferExportedWithKeys(count), Type: "warning"})
				return
			}
			a.pushToast(ui.Toast{Title: locales.ProviderTransferExported(count), Type: "success"})
		})
	}()
}

func (a *app) openProviderImportPicker() {
	if a.openFileDialog == nil {
		return
	}
	openFn, update := a.openFileDialog, a.update
	existing := append([]llm.ProviderConfig(nil), a.providers...)
	go func() {
		paths, err := openFn(mygo.OpenDialogOptions{
			Title:   locales.ProviderTransferImportTitle(),
			Filters: []mygo.FileFilter{{Name: "JSON", Extensions: []string{"json"}}},
		})
		if err != nil || len(paths) == 0 {
			return
		}
		raw, readErr := os.ReadFile(paths[0])
		update(func() {
			if readErr != nil {
				a.pushToast(ui.Toast{Title: readErr.Error(), Type: "error"})
				return
			}
			preview := llm.PreviewProviderImport(string(raw), existing)
			if !preview.OK {
				a.pushToast(ui.Toast{Title: providerImportProblemText(preview.Problem), Type: "error"})
				return
			}
			if a.settingsOpen && a.settingsSection == secModels {
				a.settingsModels.openImportModal(preview)
			}
		})
	}()
}

func (a *app) confirmProviderImport(chosen []llm.ProviderConfig) {
	if len(chosen) == 0 {
		return
	}
	providers := llm.ApplyProviderImport(a.providers, chosen)
	if err := a.persistProviders(providers); err != nil {
		a.pushToast(ui.Toast{Title: err.Error(), Type: "error"})
		return
	}
	a.providers = providers
	a.rebuildModels()
	a.settingsModels.importModal = nil
	if cur := a.findDisplayProvider(a.settingsModels.selectedID); cur != nil {
		a.settingsModels.syncEditorDraft(cur)
	} else if len(a.providers) > 0 {
		a.selectSettingsProvider(a.providers[0].ID)
	}
	a.pushToast(ui.Toast{Title: locales.ProviderTransferImported(len(chosen)), Type: "success"})
}

// providerImportProblemText 把导入预览的问题类别翻成给人看的话（对齐 Electron PROBLEM_MESSAGE）。
func providerImportProblemText(problem string) string {
	switch problem {
	case "not-json":
		return locales.ProviderTransferErrorNotJson()
	case "too-new":
		return locales.ProviderTransferErrorTooNew()
	case "no-providers":
		return locales.ProviderTransferErrorNoProviders()
	default:
		return locales.ProviderTransferErrorNotBundle()
	}
}
