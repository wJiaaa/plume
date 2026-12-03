package shell

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/egoist/mygo"

	"plume/internal/core/llm"
	"plume/internal/core/llm/catalog"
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
			Models: []llm.ProviderModel{catalog.DefaultProviderModel("https://first.example.com/v1", "first-model")},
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
			return a.SettingsModels.SaveError
		}},
		{"保存模型", func(a *app) string {
			return a.saveProviderModel("first", catalog.DefaultProviderModel(initial[0].BaseURL, "added-model"), "")
		}},
		{"删除供应商", func(a *app) string {
			a.deleteProvider("first")
			return a.SettingsModels.SaveError
		}},
		{"删除模型", func(a *app) string {
			a.deleteProviderModels("first", []string{"first-model"})
			return a.SettingsModels.SaveError
		}},
		{"应用拉取结果", func(a *app) string {
			a.applyFetchedModels("first", []string{"fetched-model"}, []string{"first-model"})
			return a.SettingsModels.SaveError
		}},
		{"导入供应商", func(a *app) string {
			chosen := initial[0]
			chosen.BaseURL = "https://imported.example.com/v1"
			a.confirmProviderImport([]llm.ProviderConfig{chosen})
			if len(a.PendingToasts) == 0 {
				return ""
			}
			return a.PendingToasts[len(a.PendingToasts)-1].Title
		}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			providers := cloneProviderConfigs(initial)
			a := &app{}
			a.DataDir = blockedDataDir
			a.Providers = providers
			before := cloneProviderConfigs(providers)
			if failure := test.run(a); failure == "" {
				t.Fatal("预期持久化失败")
			}
			if !reflect.DeepEqual(a.Providers, before) {
				t.Fatalf("写入失败后运行时供应商被修改：\n got: %#v\nwant: %#v", a.Providers, before)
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
	a := &app{}
	a.Providers = []llm.ProviderConfig{{
		ID: "private", Name: "Private", API: llm.APIOpenAIChat,
		BaseURL: "https://private.example.com/v1", APIKey: "private-key", Enabled: true,
	}}
	a.SaveFileDialog = func(mygo.SaveDialogOptions) (string, error) { return path, nil }
	a.Update = func(update func()) { updates <- update }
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
