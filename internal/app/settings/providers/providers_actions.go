// providers_actions.go 负责供应商连接测试、拉取端点模型列表与导入导出文件的异步执行。
package providers

import (
	"context"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/core/llm"
	"plume/internal/core/llm/ops"
	"plume/internal/core/llm/transfer"
	"plume/internal/core/providers"
	"plume/internal/infra/locales"
)

func (a *view) runProviderTest(providerID, targetModelID string) {
	if providerID == providers.ChatGPTProviderID && a.SettingsModels.ChatgptDeleting {
		return
	}
	p := a.findDisplayProvider(providerID)
	if p == nil {
		return
	}
	st := &a.SettingsModels
	if targetModelID == "" {
		if st.TestingProviders == nil {
			st.TestingProviders = map[string]bool{}
		}
		if st.TestingProviders[providerID] {
			return
		}
		st.TestingProviders[providerID] = true
	} else {
		fullKey := providerID + "/" + targetModelID
		if st.TestingModels == nil {
			st.TestingModels = map[string]bool{}
		}
		if st.TestingModels[fullKey] {
			return
		}
		st.TestingModels[fullKey] = true
	}

	snap := *p
	if snap.ID == providers.ChatGPTProviderID && snap.ManagedBy == providers.ChatGPTPluginID &&
		snap.Route == llm.ProviderRouteChatGPTPlan && strings.TrimRight(strings.TrimSpace(snap.BaseURL), "/") == providers.ChatGPTBaseURL {
		if src := a.ensureChatGPTSource(); src != nil {
			snap.TokenSource = src.OAuth().EnsureAccessToken
		}
	}
	client := a.ProviderHTTPClient
	if client == nil {
		client = http.DefaultClient
	}
	update := a.Update
	go func() {
		res := ops.TestProviderConnection(context.Background(), snap, targetModelID, client)
		update(func() {
			if providerID == providers.ChatGPTProviderID {
				a.refreshChatGPTProviders()
				a.rebuildModels()
			}
			if targetModelID == "" {
				delete(a.SettingsModels.TestingProviders, providerID)
				if a.SettingsModels.ProviderTestResults == nil {
					a.SettingsModels.ProviderTestResults = map[string]llm.ProviderTestResult{}
				}
				a.SettingsModels.ProviderTestResults[providerID] = res
			} else {
				fullKey := providerID + "/" + targetModelID
				delete(a.SettingsModels.TestingModels, fullKey)
				if a.SettingsModels.ModelTestResults == nil {
					a.SettingsModels.ModelTestResults = map[string]llm.ProviderTestResult{}
				}
				a.SettingsModels.ModelTestResults[fullKey] = res
			}
		})
	}()
}

func (a *view) runProviderFetchModels(providerID string) {
	p := a.findDisplayProvider(providerID)
	if p == nil || p.ManagedBy != "" {
		return
	}
	st := &a.SettingsModels
	if st.FetchingProviders == nil {
		st.FetchingProviders = map[string]bool{}
	}
	if st.FetchingProviders[providerID] {
		return
	}
	st.FetchingProviders[providerID] = true
	st.FetchError = ""

	snap := *p
	client := a.ProviderHTTPClient
	if client == nil {
		client = http.DefaultClient
	}
	update := a.Update
	go func() {
		res := ops.FetchProviderModels(context.Background(), snap, client)
		update(func() {
			delete(a.SettingsModels.FetchingProviders, providerID)
			if !res.OK {
				if a.SettingsModels.SelectedID == providerID {
					a.SettingsModels.FetchError = res.Error
				}
				return
			}
			if a.SettingsOpen && a.SettingsSection == state.SecModels && a.SettingsModels.SelectedID == providerID {
				a.SettingsModels.OpenFetchModal(providerID, res.Models)
			}
		})
	}()
}

func (a *view) exportProvidersFile() {
	if a.SaveFileDialog == nil || len(a.Providers) == 0 {
		return
	}
	body, containsSecrets, err := transfer.SerializeProviderBundle(a.Providers)
	if err != nil {
		a.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
		return
	}
	saveFn, update := a.SaveFileDialog, a.Update
	count := len(a.Providers)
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
		writeErr := transfer.WriteProviderBundle(path, body)
		update(func() {
			if writeErr != nil {
				a.PushToast(ui.Toast{Title: writeErr.Error(), Type: "error"})
				return
			}
			if containsSecrets {
				a.PushToast(ui.Toast{Title: locales.ProviderTransferExportedWithKeys(count), Type: "warning"})
				return
			}
			a.PushToast(ui.Toast{Title: locales.ProviderTransferExported(count), Type: "success"})
		})
	}()
}

func (a *view) openProviderImportPicker() {
	if a.OpenFileDialog == nil {
		return
	}
	openFn, update := a.OpenFileDialog, a.Update
	existing := append([]llm.ProviderConfig(nil), a.Providers...)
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
				a.PushToast(ui.Toast{Title: readErr.Error(), Type: "error"})
				return
			}
			preview := transfer.PreviewProviderImport(string(raw), existing)
			if !preview.OK {
				a.PushToast(ui.Toast{Title: ProviderImportProblemText(preview.Problem), Type: "error"})
				return
			}
			if a.SettingsOpen && a.SettingsSection == state.SecModels {
				a.SettingsModels.OpenImportModal(preview)
			}
		})
	}()
}

func (a *view) confirmProviderImport(chosen []llm.ProviderConfig) {
	if len(chosen) == 0 {
		return
	}
	providers := transfer.ApplyProviderImport(a.Providers, chosen)
	if err := a.persistProviders(providers); err != nil {
		a.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
		return
	}
	a.Providers = providers
	a.rebuildModels()
	a.SettingsModels.ImportModal = nil
	if cur := a.findDisplayProvider(a.SettingsModels.SelectedID); cur != nil {
		a.SettingsModels.SyncEditorDraft(cur)
	} else if len(a.Providers) > 0 {
		a.selectSettingsProvider(a.Providers[0].ID)
	}
	a.PushToast(ui.Toast{Title: locales.ProviderTransferImported(len(chosen)), Type: "success"})
}

// providerImportProblemText 把导入预览的问题类别翻成给人看的话（对齐 Electron PROBLEM_MESSAGE）。
func ProviderImportProblemText(problem string) string {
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
