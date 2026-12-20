package providers

import (
	"os"
	"runtime"
	"strings"
	"testing"

	"plume/internal/core/llm"
)

func TestStoreVaultEncryptionStripsPlaintextAndProtectsUnreadable(t *testing.T) {
	dir := t.TempDir()
	store := NewStore(dir)

	p1 := llm.ProviderConfig{
		ID:      "openai",
		Name:    "OpenAI",
		API:     llm.APIOpenAIResponses,
		BaseURL: "https://api.openai.com/v1",
		APIKey:  "sk-live-secret-1",
		Enabled: true,
		Models:  []llm.ProviderModel{{ModelID: "gpt-5.4", Name: "GPT-5.4"}},
	}
	p2 := llm.ProviderConfig{
		ID:      "anthropic",
		Name:    "Anthropic",
		API:     llm.APIAnthropicMessages,
		BaseURL: "https://api.anthropic.com",
		APIKey:  "sk-ant-secret-2",
		Enabled: true,
		Models:  []llm.ProviderModel{{ModelID: "claude-sonnet-4-5", Name: "Claude"}},
	}
	if err := store.Save([]llm.ProviderConfig{p1, p2}); err != nil {
		t.Fatalf("Save failed: %v", err)
	}

	// 验证 providers.json 零明文，credentials.json 仅含 v1: 密文。
	provDisk, err := os.ReadFile(llm.ProvidersPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(provDisk), "sk-live-secret-1") || strings.Contains(string(provDisk), "sk-ant-secret-2") {
		t.Fatalf("providers.json 绝不应含明文密钥：%s", string(provDisk))
	}
	credDisk, err := os.ReadFile(store.Vault().CredentialsFile())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(credDisk), "sk-live-secret-1") || !strings.Contains(string(credDisk), `"v1:`) {
		t.Fatalf("credentials.json 应只存 v1: 密文：%s", string(credDisk))
	}

	// 新建 Store 重载，验证正确解密注入。
	store2 := NewStore(dir)
	loaded, err := store2.Load()
	if err != nil || len(loaded) != 2 {
		t.Fatalf("Load failed: len=%d err=%v", len(loaded), err)
	}
	if loaded[0].APIKey != "sk-live-secret-1" || !loaded[0].HasKey || loaded[1].APIKey != "sk-ant-secret-2" {
		t.Fatalf("解密注入结果不匹配：%+v", loaded)
	}

	// 模拟有人篡改 providers.json 塞入明文 apiKey，验证严格忽略且自动剥离。
	rawTampered := strings.Replace(string(provDisk), `"id": "openai"`, `"id": "openai", "apiKey": "sk-plaintext-trap"`, 1)
	if err := os.WriteFile(llm.ProvidersPath(dir), []byte(rawTampered), 0o600); err != nil {
		t.Fatal(err)
	}
	store3 := NewStore(dir)
	loaded3, err := store3.Load()
	if err != nil || store3.StrippedPlainKeyCount() != 1 || loaded3[0].APIKey != "sk-live-secret-1" {
		t.Fatalf("应忽略明文陷阱并仍使用 Vault 密钥：stripped=%d got=%+v err=%v", store3.StrippedPlainKeyCount(), loaded3, err)
	}
	cleanedDisk, _ := os.ReadFile(llm.ProvidersPath(dir))
	if strings.Contains(string(cleanedDisk), "sk-plaintext-trap") {
		t.Fatalf("Load 后应清理残留明文陷阱：%s", string(cleanedDisk))
	}

	// 验证 unreadable 防误删保护（POSIX 权限测试）。
	if runtime.GOOS != "windows" && os.Geteuid() != 0 {
		keyPath := store3.Vault().KeyFile()
		if err := os.Chmod(keyPath, 0o000); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(keyPath, 0o600) })

		storeLocked := NewStore(dir)
		degraded, loadErr := storeLocked.Load()
		if loadErr == nil || len(degraded) != 2 || degraded[0].APIKey != "" {
			t.Fatalf("vault.key 不可读时应降级返回列表且报错：len=%d err=%v", len(degraded), loadErr)
		}
		// 此时修改 openai 名称并保存（APIKey 仍空），不应误删盘上密文，且 UnreadableError 仍非空。
		degraded[0].Name = "OpenAI Renamed"
		if err := storeLocked.Save(degraded); err != nil {
			t.Fatalf("保存降级列表不应失败（因为无密钥变动不写密文）：%v", err)
		}
		if storeLocked.UnreadableError() == nil {
			t.Fatal("存在受保护的 unreadable 条目时，Save 后不应过早清空 UnreadableError")
		}

		// 恢复权限，验证两个旧密钥均完好无损。
		if err := os.Chmod(keyPath, 0o600); err != nil {
			t.Fatal(err)
		}
		storeRecovered := NewStore(dir)
		recovered, err := storeRecovered.Load()
		if err != nil || recovered[0].APIKey != "sk-live-secret-1" || recovered[1].APIKey != "sk-ant-secret-2" {
			t.Fatalf("恢复权限后旧密钥必须完好：%+v err=%v", recovered, err)
		}
	}

	// ClearProviderKey 显式清空单个密钥。
	if err := store2.ClearProviderKey("anthropic"); err != nil {
		t.Fatalf("ClearProviderKey failed: %v", err)
	}
	afterClear, err := NewStore(dir).Load()
	if err != nil || afterClear[0].APIKey != "sk-live-secret-1" || afterClear[1].APIKey != "" || afterClear[1].HasKey {
		t.Fatalf("ClearProviderKey 后状态不符：%+v err=%v", afterClear, err)
	}
}

type stubManagedMagpieSource struct {
	providers []llm.ProviderConfig
}

func (s *stubManagedMagpieSource) ID() string { return "com.plumeai.magpie" }

func (s *stubManagedMagpieSource) List() ([]llm.ProviderConfig, error) {
	return append([]llm.ProviderConfig(nil), s.providers...), nil
}

func (s *stubManagedMagpieSource) Save(p llm.ProviderConfig) error {
	s.providers = []llm.ProviderConfig{p}
	return nil
}

func (s *stubManagedMagpieSource) Remove(providerID string) error {
	if len(s.providers) > 0 && s.providers[0].ID == providerID {
		s.providers = nil
	}
	return nil
}

func (s *stubManagedMagpieSource) OnFailure(string, llm.Failure) (bool, error) { return false, nil }

func TestExternalManagedSourceCanRegisterReservedMagpieID(t *testing.T) {
	dir := t.TempDir()
	store := NewStore(dir)
	reg := NewRegistry(store)

	// 自有供应商严禁占用保留 ID "magpie"。
	if err := store.Save([]llm.ProviderConfig{{
		ID:      MagpieProviderID,
		Name:    "Fake Magpie",
		API:     llm.APIAnthropicMessages,
		BaseURL: "https://example.invalid/v1",
		Enabled: true,
	}}); err == nil || !strings.Contains(err.Error(), "reserved provider id") {
		t.Fatalf("Store.Save must reject reserved own id magpie, got err=%v", err)
	}
	if loaded, err := store.Load(); err != nil || len(loaded) != 0 {
		t.Fatalf("reserved own id magpie must not persist in providers.json: loaded=%+v err=%v", loaded, err)
	}

	// 外部插件托管源可以正常注册 ID="magpie" 并保持 ReadOnlyConnection。
	src := &stubManagedMagpieSource{
		providers: []llm.ProviderConfig{{
			ID:                 MagpieProviderID,
			Name:               "Magpie",
			API:                llm.APIAnthropicMessages,
			BaseURL:            "http://127.0.0.1:4310",
			Enabled:            true,
			ManagedBy:          "com.plumeai.magpie",
			ReadOnlyConnection: true,
			Models:             []llm.ProviderModel{{ModelID: "claude-sonnet", Name: "Claude Sonnet"}},
		}},
	}
	if err := reg.RegisterSource(src); err != nil {
		t.Fatalf("RegisterSource external magpie failed: %v", err)
	}
	list := reg.Providers()
	if len(list) != 1 || list[0].ID != MagpieProviderID || list[0].ManagedBy != "com.plumeai.magpie" || !list[0].ReadOnlyConnection {
		t.Fatalf("external magpie provider mismatch: %+v", list)
	}
}
