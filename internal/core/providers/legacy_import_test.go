package providers

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"plume/internal/core/llm"
	"plume/internal/infra/storage/vault"
)

func TestLegacyReadOnlyScanAndReencryptImport(t *testing.T) {
	legacyDir := t.TempDir()
	dstDir := t.TempDir()

	// 1. 构造模拟旧版 ~/.plume（独立 vault.key + credentials.json + settings.json 含明文陷阱与插件密文 + sessions/sessions.db）。
	legacyVault := vault.New(legacyDir)
	sealedOpenAI, err := legacyVault.Seal("sk-legacy-encrypted-openai")
	if err != nil {
		t.Fatal(err)
	}
	sealedPluginVal, err := legacyVault.PluginSecrets("old.plugin").Seal("plugin-secret-token")
	if err != nil {
		t.Fatal(err)
	}
	credBody, _ := json.MarshalIndent(map[string]any{
		"secrets": map[string]string{
			vault.ProviderSecretID("openai"): sealedOpenAI,
		},
	}, "", "  ")
	if err := os.WriteFile(filepath.Join(legacyDir, "credentials.json"), credBody, 0o600); err != nil {
		t.Fatal(err)
	}

	settingsDoc := map[string]any{
		"providers": []map[string]any{
			{
				"id":      "openai",
				"name":    "OpenAI",
				"api":     "openai-responses",
				"baseUrl": "https://api.openai.com/v1",
				"enabled": true,
				"models":  []map[string]any{{"modelId": "gpt-5.4", "name": "GPT-5.4"}},
			},
			{
				"id":      "plain-only",
				"name":    "Plain Only",
				"api":     "openai-chat-completions",
				"baseUrl": "https://plain.example/v1",
				"apiKey":  "sk-plaintext-must-be-dropped",
				"enabled": true,
				"models":  []map[string]any{{"modelId": "m1", "name": "M1"}},
			},
		},
		"plugins": map[string]any{
			"old.plugin": map[string]any{
				"token": sealedPluginVal,
				"nested": map[string]any{
					"apiSecret": sealedPluginVal,
				},
			},
		},
	}
	settingsRaw, _ := json.MarshalIndent(settingsDoc, "", "  ")
	if err := os.WriteFile(filepath.Join(legacyDir, "settings.json"), settingsRaw, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(legacyDir, "sessions"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(legacyDir, "sessions", "sessions.db"), []byte("dummy"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(legacyDir, "projects.json"), []byte("[]"), 0o600); err != nil {
		t.Fatal(err)
	}

	oldKeyBytes, err := os.ReadFile(filepath.Join(legacyDir, "vault.key"))
	if err != nil {
		t.Fatal(err)
	}

	// 2. 彻底锁死旧目录为只读（POSIX），强制证明扫描与导入零写入、零 -wal 生成。
	if runtime.GOOS != "windows" && os.Geteuid() != 0 {
		for _, p := range []string{
			filepath.Join(legacyDir, "vault.key"),
			filepath.Join(legacyDir, "credentials.json"),
			filepath.Join(legacyDir, "settings.json"),
			filepath.Join(legacyDir, "projects.json"),
			filepath.Join(legacyDir, "sessions", "sessions.db"),
		} {
			_ = os.Chmod(p, 0o400)
		}
		_ = os.Chmod(filepath.Join(legacyDir, "sessions"), 0o500)
		_ = os.Chmod(legacyDir, 0o500)
		t.Cleanup(func() {
			_ = os.Chmod(legacyDir, 0o700)
			_ = os.Chmod(filepath.Join(legacyDir, "sessions"), 0o700)
			for _, p := range []string{
				filepath.Join(legacyDir, "vault.key"),
				filepath.Join(legacyDir, "credentials.json"),
				filepath.Join(legacyDir, "settings.json"),
				filepath.Join(legacyDir, "projects.json"),
				filepath.Join(legacyDir, "sessions", "sessions.db"),
			} {
				_ = os.Chmod(p, 0o600)
			}
		})
	}

	scan, err := ScanLegacyHome(legacyDir)
	if err != nil {
		t.Fatalf("ScanLegacyHome failed: %v", err)
	}
	if !scan.Exists || !scan.HasVaultKey || !scan.HasSessionsDB || !scan.HasProjects ||
		scan.ProviderCount != 2 || scan.EncryptedKeyCount != 1 || scan.IgnoredPlainKeyCount != 1 || scan.PluginSecretCount != 2 {
		t.Fatalf("扫描摘要不符预期：%+v", scan)
	}

	dstStore := NewStore(dstDir)
	res, err := ImportLegacy(legacyDir, dstStore, LegacyImportOptions{
		PluginIDMap: map[string]string{"old.plugin": "new.plugin"},
	})
	if err != nil {
		t.Fatalf("ImportLegacy failed: %v", err)
	}
	if res.ImportedProviders != 2 || res.ReencryptedKeys != 1 || res.IgnoredPlainKeys != 1 {
		t.Fatalf("导入统计不符：%+v", res)
	}

	// 3. 验证新目录生成全新独立 vault.key，绝未拷贝旧钥匙。
	newKeyBytes, err := os.ReadFile(dstStore.Vault().KeyFile())
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(oldKeyBytes, newKeyBytes) {
		t.Fatalf("新目录绝不可拷贝旧 vault.key！")
	}

	// 4. 验证导入结果：openai 密钥用新钥匙重加密成功，plain-only 明文密钥被严格丢弃，providers.json 零明文。
	loaded, err := NewStore(dstDir).Load()
	if err != nil || len(loaded) != 2 {
		t.Fatalf("目标 Store Load 失败：len=%d err=%v", len(loaded), err)
	}
	byID := map[string]llm.ProviderConfig{}
	for _, p := range loaded {
		byID[p.ID] = p
	}
	if byID["openai"].APIKey != "sk-legacy-encrypted-openai" {
		t.Fatalf("openai 密文未正确重加密迁移：%+v", byID["openai"])
	}
	if byID["plain-only"].APIKey != "" || byID["plain-only"].HasKey {
		t.Fatalf("旧 settings.json 中的明文 apiKey 必须被严格丢弃：%+v", byID["plain-only"])
	}
	diskProviders, _ := os.ReadFile(llm.ProvidersPath(dstDir))
	if strings.Contains(string(diskProviders), "sk-legacy") || strings.Contains(string(diskProviders), "sk-plaintext") {
		t.Fatalf("新 providers.json 绝不应出现任何明文密钥：%s", string(diskProviders))
	}

	// 5. 验证插件 HKDF 密文用新插件 ID 成功重加密且旧钥匙无法解密。
	newSealed := res.ReencryptedPluginSecrets["new.plugin"]["nested.apiSecret"]
	if !vault.IsPluginSealed(newSealed) {
		t.Fatalf("重加密插件密文格式非法：%q", newSealed)
	}
	plainNew, ok, err := dstStore.Vault().PluginSecrets("new.plugin").Unseal(newSealed)
	if err != nil || !ok || plainNew != "plugin-secret-token" {
		t.Fatalf("新插件密钥无法解封：plain=%q ok=%v err=%v", plainNew, ok, err)
	}
	if _, wrongOK := vault.DecryptLegacyPlugin(oldKeyBytes, "new.plugin", newSealed); wrongOK {
		t.Fatalf("旧主密钥绝不应能解密新重加密后的插件密文")
	}

	// 6. 二次导入默认不覆盖已存在 ID，且跳过时绝不虚增 ReencryptedKeys。
	res2, err := ImportLegacy(legacyDir, dstStore, LegacyImportOptions{})
	if err != nil || res2.ImportedProviders != 0 || res2.SkippedProviders != 2 || res2.ReencryptedKeys != 0 {
		t.Fatalf("重复导入应跳过已存在供应商且 ReencryptedKeys=0：%+v err=%v", res2, err)
	}

	// 7. 同目录自导入必须拒绝。
	if _, err := ImportLegacy(dstDir, dstStore, LegacyImportOptions{}); err == nil {
		t.Fatal("禁止同目录自导入")
	}

	// 8. 容错解析与 OverwriteExisting 换 BaseURL 不跨主机沿用旧密钥。
	malformedLegacy := t.TempDir()
	rawMalformed := `{"providers":[{"id":"openai","name":"OpenAI New","api":"openai-responses","baseUrl":"https://other-host.example/v1","enabled":true,"models":[]},{"id":12345}],"plugins":{"p.arr":["plain",{"k":"not-sealed"}]}}`
	if err := os.WriteFile(filepath.Join(malformedLegacy, "settings.json"), []byte(rawMalformed), 0o600); err != nil {
		t.Fatal(err)
	}
	owRes, err := ImportLegacy(malformedLegacy, dstStore, LegacyImportOptions{OverwriteExisting: true})
	if err != nil || owRes.ImportedProviders != 1 {
		t.Fatalf("容错覆盖导入失败：%+v err=%v", owRes, err)
	}
	afterOW, err := NewStore(dstDir).Load()
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range afterOW {
		if p.ID == "openai" && p.APIKey != "" {
			t.Fatalf("覆盖不同 BaseURL 且旧目录无密文时绝不可沿用原主机的 APIKey：%+v", p)
		}
	}

	// 9. 顶层 providers 非数组 / plugins 非对象时跳过异常块，不得中断其余合法数据导入。
	badTopDir := t.TempDir()
	rawBadTop := `{"providers":[{"id":"good-p","name":"Good","api":"openai-responses","baseUrl":"https://good.example/v1","enabled":true,"models":[]}],"plugins":["not-a-map"]}`
	if err := os.WriteFile(filepath.Join(badTopDir, "settings.json"), []byte(rawBadTop), 0o600); err != nil {
		t.Fatal(err)
	}
	badTopRes, err := ImportLegacy(badTopDir, NewStore(t.TempDir()), LegacyImportOptions{})
	if err != nil || badTopRes.ImportedProviders != 1 {
		t.Fatalf("顶层 plugins 非对象时仍应成功导入合法 providers：%+v err=%v", badTopRes, err)
	}
}
