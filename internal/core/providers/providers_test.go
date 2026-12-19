package providers

import (
	"bytes"
	"os"
	"runtime"
	"strings"
	"testing"

	"plume/internal/core/llm"
	"plume/internal/core/providers/magpie"
	"plume/internal/infra/storage/vault"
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

func TestMagpieSourceWritableAndDisconnectFallback(t *testing.T) {
	dir := t.TempDir()
	if err := magpie.Setup(dir); err != nil {
		t.Fatal(err)
	}
	if err := magpie.Write(dir, magpie.Gateway{
		BaseURL:      "http://127.0.0.1:4310",
		APIKey:       "mg-secret",
		Models:       []magpie.Model{{ID: "company/gpt-5.4", Name: "GPT-5.4", Context: 256000}},
		DefaultModel: "company/gpt-5.4",
	}); err != nil {
		t.Fatal(err)
	}

	store := NewStore(dir)
	reg := NewRegistry(store)
	if err := reg.RegisterSource(NewMagpieSource(dir)); err != nil {
		t.Fatalf("RegisterSource magpie failed: %v", err)
	}
	list := reg.Providers()
	if len(list) != 1 || list[0].ID != MagpieProviderID || list[0].ManagedBy != MagpieSourceID || !list[0].Enabled {
		t.Fatalf("Magpie 列表加载不符：%+v", list)
	}

	// 修改名称、停用、新增模型（故意不传 apiKey）→ 应写回 magpie/credentials.json 且保留原 apiKey，绝不写主 providers.json。
	edited := list[0]
	edited.Name = "Work Magpie"
	edited.Enabled = false
	edited.APIKey = ""
	edited.Models = append(edited.Models, llm.ProviderModel{ModelID: "company/claude-4", Name: "Claude 4", ContextWindow: 200000})
	if err := reg.SaveProvider(edited); err != nil {
		t.Fatalf("SaveProvider magpie failed: %v", err)
	}
	if _, err := os.Stat(llm.ProvidersPath(dir)); !os.IsNotExist(err) {
		t.Fatalf("托管源修改不应创建主 providers.json")
	}
	gw, err := magpie.Read(dir)
	if err != nil || gw.Name != "Work Magpie" || gw.IsEnabled() || gw.APIKey != "mg-secret" || len(gw.Models) != 2 {
		t.Fatalf("magpie/credentials.json 未正确写回：%+v err=%v", gw, err)
	}

	// 断开回退原默认模型追踪。
	tracker := &MagpieFallbackTracker{}
	tracker.RememberBeforeMagpie(ModelRef{ProviderID: "anthropic", ModelID: "claude-sonnet-4-5"})
	if err := reg.RemoveProvider(MagpieProviderID); err != nil {
		t.Fatalf("RemoveProvider magpie failed: %v", err)
	}
	if len(reg.Providers()) != 0 {
		t.Fatalf("断开后 Magpie 应从列表消失：%+v", reg.Providers())
	}
	ref, ok := tracker.ResolveAfterDisconnect([]ModelRef{
		{ProviderID: "openai", ModelID: "gpt-5.4"},
		{ProviderID: "anthropic", ModelID: "claude-sonnet-4-5"},
	})
	if !ok || ref.ProviderID != "anthropic" || ref.ModelID != "claude-sonnet-4-5" {
		t.Fatalf("断开应恢复进入 Magpie 前的原默认模型，而非首项：ok=%v ref=%+v", ok, ref)
	}
}

// v0.3.11 期间用另一把主密钥存下的 Key 解不开：只按不可读保护，Load 不报错、设置页不出横幅；重新填写后照常读出。
func TestStoreLoadKeepsUndecryptableKeySilent(t *testing.T) {
	dir := t.TempDir()
	stale := llm.ProviderConfig{
		ID:      "openai",
		Name:    "OpenAI",
		API:     llm.APIOpenAIResponses,
		BaseURL: "https://api.openai.com/v1",
		APIKey:  "sk-old",
		Enabled: true,
		Models:  []llm.ProviderModel{{ModelID: "gpt-5.4", Name: "GPT-5.4"}},
	}
	seed := NewStore(dir)
	if err := seed.Save([]llm.ProviderConfig{stale}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(seed.Vault().KeyFile(), bytes.Repeat([]byte{7}, vault.KeyBytes), 0o600); err != nil {
		t.Fatal(err)
	}
	// 与界面一致：同一个 Store 先 Load 再 Save，tracker 才知道哪些旧密文要保留。
	load := func() (*Store, map[string]llm.ProviderConfig) {
		t.Helper()
		st := NewStore(dir)
		list, err := st.Load()
		if err != nil || st.UnreadableError() != nil {
			t.Fatalf("个别 Key 解不开不应报错，err=%v unreadable=%v", err, st.UnreadableError())
		}
		out := map[string]llm.ProviderConfig{}
		for _, p := range list {
			out[p.ID] = p
		}
		return st, out
	}

	st, got := load()
	if p := got["openai"]; p.APIKey != "" || !p.HasKey {
		t.Fatalf("解不开的 Key 应读不出但仍按已有密文保护：%+v", p)
	}
	fresh := stale
	fresh.ID, fresh.Name, fresh.APIKey = "openai-2", "OpenAI 2", "sk-new"
	if err := st.Save([]llm.ProviderConfig{got["openai"], fresh}); err != nil {
		t.Fatalf("保存其他供应商不应失败：%v", err)
	}
	st, got = load()
	if got["openai"].APIKey != "" || !got["openai"].HasKey || got["openai-2"].APIKey != "sk-new" {
		t.Fatalf("保存其他供应商后旧密文应原样保留、新 Key 照常读出：%+v", got)
	}

	refilled := got["openai"]
	refilled.APIKey = "sk-again"
	if err := st.Save([]llm.ProviderConfig{refilled, got["openai-2"]}); err != nil {
		t.Fatal(err)
	}
	if _, got = load(); got["openai"].APIKey != "sk-again" {
		t.Fatalf("重新填写后应读出新 Key：%+v", got["openai"])
	}
}
