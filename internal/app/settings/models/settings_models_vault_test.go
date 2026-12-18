// settings_models_vault_test.go 验证已存 API Key 读不出来时的提示：主窗与模型设置页点名是哪家、不露英文原文，
// 占位不再说「已保存」，重新填写后提示自动撤掉；整个密钥库读不了时说清楚这次没加载、也不会改动。
package models

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	setproviders "plume/internal/app/settings/providers"
	"plume/internal/app/state"
	"plume/internal/core/llm"
	"plume/internal/core/providers"
	"plume/internal/infra/locales"
)

func vaultTestProvider(id, name, key string) llm.ProviderConfig {
	return llm.ProviderConfig{
		ID: id, Name: name, API: llm.APIOpenAIChat, BaseURL: "https://" + id + ".example.com/v1", Enabled: true, APIKey: key,
		Models: []llm.ProviderModel{{ModelID: "m-" + id, Name: "M " + id, ContextWindow: 128000, MaxOutputTokens: 8192}},
	}
}

// seedUnreadableKey 存两家供应商，再把第二家的密文换成别的主密钥加密的版本：盘上有、却解不开。返回那把别的主密钥。
func seedUnreadableKey(t *testing.T, dataDir string) []byte {
	t.Helper()
	if err := providers.NewStore(dataDir).Save([]llm.ProviderConfig{
		vaultTestProvider("prov-1", "OpenAI Custom", "sk-one"),
		vaultTestProvider("prov-2", "Anthropic Custom", "sk-two"),
	}); err != nil {
		t.Fatal(err)
	}
	other := t.TempDir()
	if err := providers.NewStore(other).Save([]llm.ProviderConfig{vaultTestProvider("prov-2", "Anthropic Custom", "sk-two")}); err != nil {
		t.Fatal(err)
	}
	read := func(dir string) map[string]map[string]string {
		raw, err := os.ReadFile(filepath.Join(dir, "credentials.json"))
		if err != nil {
			t.Fatal(err)
		}
		var doc map[string]map[string]string
		if err := json.Unmarshal(raw, &doc); err != nil {
			t.Fatal(err)
		}
		return doc
	}
	doc := read(dataDir)
	doc["secrets"]["provider:prov-2"] = read(other)["secrets"]["provider:prov-2"]
	raw, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dataDir, "credentials.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	key, err := os.ReadFile(filepath.Join(other, "vault.key"))
	if err != nil {
		t.Fatal(err)
	}
	return key
}

func bootVaultTestApp(t *testing.T, dataDir string) (*state.App, *Host) {
	t.Helper()
	a := &state.App{DataDir: dataDir, RT: &state.Runtime{}, Prefs: state.DefaultPreferences()}
	a.Settings.SettingsOpen = true
	a.Settings.SettingsSection = state.SecModels
	a.Settings.SettingsModels.SelectedID = "prov-2"
	a.RT.BindDispatch(func(fn func()) {})
	host := &Host{Providers: &setproviders.Host{NotifyPopoutWindows: func() {}}}
	a.ErrorText = setproviders.LoadErrorNotice(a, setproviders.BootstrapProvidersAndGateway(a, host.Providers))
	return a, host
}

func TestUnreadableProviderKeyIsNamedAndClearsAfterReentry(t *testing.T) {
	dataDir := t.TempDir()
	seedUnreadableKey(t, dataDir)
	a, host := bootVaultTestApp(t, dataDir)
	if a.ErrorText != locales.ProviderKeysUnreadableNotice() {
		t.Fatalf("启动时主窗应提示去「设置 › 模型」重填，got=%q", a.ErrorText)
	}

	m := locales.In("zh-Hans")
	tester := ui.NewTester(func() {
		BuildModelsPage(a, host, m)
		BuildSettingsModelsOverlays(a, host)
	}, 1024, 860)
	defer tester.Close()
	tester.Frame()
	want := m.ProviderKeysUnreadableBanner("Anthropic Custom")
	texts := tester.Texts()
	if !slices.Contains(texts, want) {
		t.Fatalf("设置页应点名读不出 Key 的供应商，want=%q texts=%q", want, texts)
	}
	for _, txt := range texts {
		if strings.Contains(txt, "vault:") {
			t.Fatalf("不应露英文原文：%q", txt)
		}
	}

	// 用户重新填写这家的 Key：横幅和主窗提示都自动撤掉。
	setproviders.UpdateProvider(a, host.Providers, "prov-2", func(cfg *llm.ProviderConfig) { cfg.APIKey = "sk-two-new" })
	tester.Frame()
	if a.ErrorText != "" {
		t.Fatalf("Key 都能读后主窗提示应撤掉，got=%q", a.ErrorText)
	}
	if slices.Contains(tester.Texts(), want) {
		t.Fatal("重填后设置页横幅应消失")
	}
}

func TestWholeVaultUnreadableSaysNothingLoadedOrChanged(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("chmod 0000 权限测试仅在非 root Unix 上执行")
	}
	dataDir := t.TempDir()
	if err := providers.NewStore(dataDir).Save([]llm.ProviderConfig{vaultTestProvider("prov-2", "Anthropic Custom", "sk-two")}); err != nil {
		t.Fatal(err)
	}
	keyPath := filepath.Join(dataDir, "vault.key")
	if err := os.Chmod(keyPath, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(keyPath, 0o600) })

	a, host := bootVaultTestApp(t, dataDir)
	if a.ErrorText != locales.ProviderVaultUnreadableNotice() {
		t.Fatalf("密钥库读不了时主窗应给本地化提示，got=%q", a.ErrorText)
	}
	m := locales.In("zh-Hans")
	tester := ui.NewTester(func() { BuildModelsPage(a, host, m) }, 1024, 860)
	defer tester.Close()
	tester.Frame()
	if !slices.Contains(tester.Texts(), m.ProviderVaultUnreadableBanner()) {
		t.Fatalf("设置页应说明这次没加载、也不会改动，texts=%q", tester.Texts())
	}
}

func TestProviderKeyPlaceholderNeverSaysSavedForUnreadableKey(t *testing.T) {
	for _, lang := range []string{"zh-Hans", "en"} {
		m := locales.In(lang)
		if got := providerKeyPlaceholder(m, true, true, true); got != m.ProviderKeyRecoverablePlaceholder() {
			t.Fatalf("[%s] 还能找回的 Key 占位应先指去「找回」，got=%q", lang, got)
		}
		if got := providerKeyPlaceholder(m, true, false, true); got != m.ProviderKeyUnreadablePlaceholder() {
			t.Fatalf("[%s] 找不回的 Key 占位应请用户重填，got=%q", lang, got)
		}
		if got := providerKeyPlaceholder(m, false, true, true); got != m.ProviderKeySavedPlaceholder() {
			t.Fatalf("[%s] 读得出的已存 Key 占位应为已保存，got=%q", lang, got)
		}
		if got := providerKeyPlaceholder(m, false, false, false); got != "sk-…" {
			t.Fatalf("[%s] 没存 Key 时占位应为示例，got=%q", lang, got)
		}
	}
}
