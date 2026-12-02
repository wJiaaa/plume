package main

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/egoist/mygo"

	"plume/internal/llm"
)

func TestProviderPersistenceFailureKeepsRuntimeState(t *testing.T) {
	blockedDataDir := filepath.Join(t.TempDir(), "not-a-directory")
	if err := os.WriteFile(blockedDataDir, []byte("block writes"), 0o600); err != nil {
		t.Fatal(err)
	}
	initial := []llm.ProviderConfig{
		{
			ID: "first", Name: "First", API: llm.APIOpenAIChat,
			BaseURL: "https://first.example.com/v1", APIKey: "first-key", Enabled: true,
			Models: []llm.ProviderModel{llm.DefaultProviderModel("https://first.example.com/v1", "first-model")},
		},
		{
			ID: "second", Name: "Second", API: llm.APIAnthropicMessages,
			BaseURL: "https://second.example.com", Enabled: true,
		},
	}
	tests := []struct {
		name string
		run  func(*app) string
	}{
		{"保存供应商", func(a *app) string {
			a.updateProvider("first", func(provider *llm.ProviderConfig) { provider.Name = "Changed" })
			return a.settingsModels.saveError
		}},
		{"保存模型", func(a *app) string {
			return a.saveProviderModel("first", llm.DefaultProviderModel(initial[0].BaseURL, "added-model"), "")
		}},
		{"删除供应商", func(a *app) string {
			a.deleteProvider("first")
			return a.settingsModels.saveError
		}},
		{"删除模型", func(a *app) string {
			a.deleteProviderModels("first", []string{"first-model"})
			return a.settingsModels.saveError
		}},
		{"应用拉取结果", func(a *app) string {
			a.applyFetchedModels("first", []string{"fetched-model"}, []string{"first-model"})
			return a.settingsModels.saveError
		}},
		{"导入供应商", func(a *app) string {
			chosen := initial[0]
			chosen.BaseURL = "https://imported.example.com/v1"
			a.confirmProviderImport([]llm.ProviderConfig{chosen})
			if len(a.pendingToasts) == 0 {
				return ""
			}
			return a.pendingToasts[len(a.pendingToasts)-1].Title
		}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			providers := cloneProviderConfigs(initial)
			a := &app{dataDir: blockedDataDir, providers: providers}
			before := cloneProviderConfigs(providers)
			if failure := test.run(a); failure == "" {
				t.Fatal("预期持久化失败")
			}
			if !reflect.DeepEqual(a.providers, before) {
				t.Fatalf("写入失败后运行时供应商被修改：\n got: %#v\nwant: %#v", a.providers, before)
			}
		})
	}
}

func TestProviderExportWithKeyRestrictsExistingFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "providers.json")
	if err := os.WriteFile(path, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	updates := make(chan func(), 1)
	a := &app{
		providers: []llm.ProviderConfig{{
			ID: "private", Name: "Private", API: llm.APIOpenAIChat,
			BaseURL: "https://private.example.com/v1", APIKey: "private-key", Enabled: true,
		}},
		saveFileDialog: func(mygo.SaveDialogOptions) (string, error) { return path, nil },
		update:         func(update func()) { updates <- update },
	}
	a.exportProvidersFile()
	select {
	case update := <-updates:
		update()
	case <-time.After(5 * time.Second):
		t.Fatal("等不到供应商导出完成")
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != 0o600 {
		t.Fatalf("含密钥导出文件权限 = %04o，期望 0600", got)
	}
}

func cloneProviderConfigs(providers []llm.ProviderConfig) []llm.ProviderConfig {
	cloned := append([]llm.ProviderConfig(nil), providers...)
	for i := range cloned {
		cloned[i].Models = append([]llm.ProviderModel(nil), cloned[i].Models...)
	}
	return cloned
}
