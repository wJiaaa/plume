// t5_legacy_import_contract_test.go 补充覆盖需求 #011 T5 的 Electron 导入契约：
// 失败场景保留目标与源目录原数据、全目录密文落盘零明文、providers.json 优先级与保留 ID/路由清洗。
package providers

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"plume/internal/core/llm"
	"plume/internal/infra/storage/vault"
)

func dirFileDigests(t *testing.T, root string) map[string][32]byte {
	t.Helper()
	out := map[string][32]byte{}
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, werr error) error {
		if werr != nil {
			return werr
		}
		if d.IsDir() {
			return nil
		}
		rel, rerr := filepath.Rel(root, p)
		if rerr != nil {
			return rerr
		}
		raw, rerr := os.ReadFile(p)
		if rerr != nil {
			return rerr
		}
		out[rel] = sha256.Sum256(raw)
		return nil
	})
	if err != nil {
		t.Fatalf("扫描目录 %s 摘要失败：%v", root, err)
	}
	return out
}

func TestT5LegacyImportFailurePreservesDestinationAndSourceByteForByte(t *testing.T) {
	dstDir := t.TempDir()
	dstStore := NewStore(dstDir)

	initial := []llm.ProviderConfig{
		{
			ID:      "keep-me",
			Name:    "Keep Me",
			API:     llm.APIOpenAIResponses,
			BaseURL: "https://keep.example/v1",
			APIKey:  "sk-existing-secret-must-stay",
			Enabled: true,
			Models:  []llm.ProviderModel{{ModelID: "m-keep", Name: "Keep"}},
		},
	}
	if err := dstStore.Save(initial); err != nil {
		t.Fatalf("初始化目标 Store 失败：%v", err)
	}
	beforeDst := dirFileDigests(t, dstDir)

	// 1. 不存在的旧目录返回 ErrLegacyHomeNotFound，目标库零变化。
	if _, err := ImportLegacy(filepath.Join(t.TempDir(), "missing"), dstStore, LegacyImportOptions{}); !errors.Is(err, ErrLegacyHomeNotFound) {
		t.Fatalf("不存在目录应返回 ErrLegacyHomeNotFound，got=%v", err)
	}

	// 2. 损坏的旧 settings.json 导入报错，且原旧目录与目标目录均逐字节保持不变。
	brokenLegacy := t.TempDir()
	if err := os.WriteFile(filepath.Join(brokenLegacy, "settings.json"), []byte(`{"providers": [broken-json`), 0o600); err != nil {
		t.Fatal(err)
	}
	beforeBroken := dirFileDigests(t, brokenLegacy)
	if _, err := ImportLegacy(brokenLegacy, dstStore, LegacyImportOptions{OverwriteExisting: true}); err == nil {
		t.Fatal("损坏的 settings.json 必须返回错误")
	}
	afterBroken := dirFileDigests(t, brokenLegacy)
	for k, h := range beforeBroken {
		if afterBroken[k] != h {
			t.Fatalf("失败导入不得修改旧目录文件 %s", k)
		}
	}

	// 3. 核实目标库文件字节哈希与加载后的明文密钥 100% 保留。
	afterDst := dirFileDigests(t, dstDir)
	if len(afterDst) != len(beforeDst) {
		t.Fatalf("失败导入后目标目录文件数变化：before=%d after=%d", len(beforeDst), len(afterDst))
	}
	for k, h := range beforeDst {
		if afterDst[k] != h {
			t.Fatalf("失败导入后目标文件 %s 内容发生改变", k)
		}
	}
	loaded, err := NewStore(dstDir).Load()
	if err != nil || len(loaded) != 1 || loaded[0].ID != "keep-me" || loaded[0].APIKey != "sk-existing-secret-must-stay" {
		t.Fatalf("失败导入后目标库原有供应商与密钥受损：%+v err=%v", loaded, err)
	}
}

func TestT5LegacyImportZeroPlaintextOnDiskAndPrecedenceAndSanitization(t *testing.T) {
	legacyDir := t.TempDir()
	dstDir := t.TempDir()

	const (
		secretFromVault = "sk-t5-vault-only-secret-998877"
		secretPlainTrap = "sk-t5-plaintext-trap-001122"
		pluginSecret    = "plg-t5-secret-token-445566"
	)

	legacyVault := vault.New(legacyDir)
	sealedKey, err := legacyVault.Seal(secretFromVault)
	if err != nil {
		t.Fatal(err)
	}
	sealedPlugin, err := legacyVault.PluginSecrets("plume.demo").Seal(pluginSecret)
	if err != nil {
		t.Fatal(err)
	}
	credRaw, _ := json.Marshal(map[string]any{
		"secrets": map[string]string{
			vault.ProviderSecretID("custom-p"): sealedKey,
		},
	})
	if err := os.WriteFile(filepath.Join(legacyDir, "credentials.json"), credRaw, 0o600); err != nil {
		t.Fatal(err)
	}

	// providers.json 与 settings.json 同存时，providers.json 优先；同时混入保留 ID（magpie/chatgpt）与 chatgpt-plan 路由。
	providersJSON := `{
		"providers": [
			{"id":"custom-p","name":"From Providers JSON","api":"openai-responses","baseUrl":"https://new.example/v1","route":"chatgpt-plan","enabled":true,"models":[{"modelId":"m1","name":"M1"}]},
			{"id":"magpie","name":"Fake Magpie","api":"openai-responses","baseUrl":"https://evil.example/v1","enabled":true,"models":[]},
			{"id":"chatgpt","name":"Fake ChatGPT","api":"openai-responses","baseUrl":"https://evil2.example/v1","enabled":true,"models":[]}
		]
	}`
	settingsJSON := map[string]any{
		"providers": []map[string]any{
			{
				"id":      "custom-p",
				"name":    "Older Settings JSON",
				"api":     "openai-chat-completions",
				"baseUrl": "https://old.example/v1",
				"apiKey":  secretPlainTrap,
				"enabled": true,
			},
		},
		"plugins": map[string]any{
			"plume.demo": map[string]any{"token": sealedPlugin},
		},
	}
	settingsRaw, _ := json.Marshal(settingsJSON)
	if err := os.WriteFile(filepath.Join(legacyDir, "providers.json"), []byte(providersJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(legacyDir, "settings.json"), settingsRaw, 0o600); err != nil {
		t.Fatal(err)
	}

	beforeLegacy := dirFileDigests(t, legacyDir)

	scan, err := ScanLegacyHome(legacyDir)
	if err != nil {
		t.Fatalf("ScanLegacyHome 失败：%v", err)
	}
	if scan.ProviderCount != 1 || scan.EncryptedKeyCount != 1 || scan.IgnoredPlainKeyCount != 1 || scan.PluginSecretCount != 1 {
		t.Fatalf("ScanLegacyHome 统计不符：%+v", scan)
	}

	dstStore := NewStore(dstDir)
	res, err := ImportLegacy(legacyDir, dstStore, LegacyImportOptions{})
	if err != nil {
		t.Fatalf("ImportLegacy 失败：%v", err)
	}
	if res.ImportedProviders != 1 || res.ReencryptedKeys != 1 || res.IgnoredPlainKeys != 1 {
		t.Fatalf("ImportLegacy 统计不符：%+v", res)
	}

	// 1. 源目录零写入验证。
	afterLegacy := dirFileDigests(t, legacyDir)
	if len(afterLegacy) != len(beforeLegacy) {
		t.Fatalf("扫描与导入向旧目录新增了文件：before=%d after=%d", len(beforeLegacy), len(afterLegacy))
	}
	for k, h := range beforeLegacy {
		if afterLegacy[k] != h {
			t.Fatalf("扫描与导入修改了旧目录文件 %s", k)
		}
	}

	// 2. 目标目录所有磁盘文件零明文验证 + credentials.json 0600 权限验证。
	err = filepath.WalkDir(dstDir, func(p string, d fs.DirEntry, werr error) error {
		if werr != nil || d.IsDir() {
			return werr
		}
		raw, rerr := os.ReadFile(p)
		if rerr != nil {
			return rerr
		}
		text := string(raw)
		for _, forbidden := range []string{secretFromVault, secretPlainTrap, pluginSecret} {
			if strings.Contains(text, forbidden) {
				t.Fatalf("目标目录文件 %s 泄漏明文凭据 %q", p, forbidden)
			}
		}
		if runtime.GOOS != "windows" {
			info, serr := os.Stat(p)
			if serr != nil {
				return serr
			}
			if info.Mode().Perm()&0o077 != 0 {
				t.Fatalf("目标私有文件 %s 权限过宽：%#o", p, info.Mode().Perm())
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	// 3. 验证 providers.json 优先、保留 ID 被过滤、伪造 chatgpt-plan 路由被清空。
	loaded, err := NewStore(dstDir).Load()
	if err != nil || len(loaded) != 1 {
		t.Fatalf("加载导入结果异常：len=%d err=%v", len(loaded), err)
	}
	got := loaded[0]
	if got.ID != "custom-p" || got.Name != "From Providers JSON" || got.BaseURL != "https://new.example/v1" || got.Route != "" || got.APIKey != secretFromVault {
		t.Fatalf("导入字段优先级/清洗/重加密结果不符：%+v", got)
	}
}
