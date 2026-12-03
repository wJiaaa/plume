// legacy_import.go 实现旧版 Electron 数据目录（~/.plume）的严格只读扫描与单向重加密导入。
//
// 安全红线：
// 1. 绝不向旧版目录写入任何文件或临时文件；
// 2. 绝不拷贝旧版 vault.key，仅在内存中读取并立即 defer clear 清零；
// 3. 严格丢弃旧版 settings.json / providers.json 中的任何明文 apiKey，只迁移可经旧 vault.key 解封的密文。
package providers

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"plume/internal/core/llm"
	"plume/internal/infra/storage/vault"
)

// LegacyScanResult 描述对旧版 ~/.plume 目录只读扫描得到的摘要（供导入向导预览展示）。
type LegacyScanResult struct {
	Dir                  string
	Exists               bool
	HasVaultKey          bool
	HasSessionsDB        bool
	HasProjects          bool
	ProviderCount        int
	ProviderIDs          []string
	EncryptedKeyCount    int
	IgnoredPlainKeyCount int
	PluginSecretCount    int
}

// LegacyImportOptions 控制单向导入策略。
type LegacyImportOptions struct {
	// OverwriteExisting 为 true 时覆盖目标库中同 ID 供应商；默认 false 跳过已存在 ID。
	OverwriteExisting bool
	// PluginIDMap 可选将旧插件 ID 重映射为新插件 ID 再执行 HKDF 重加密。
	PluginIDMap map[string]string
}

// LegacyImportResult 记录单向重加密导入的统计与重加密后的插件密文。
type LegacyImportResult struct {
	ImportedProviders        int
	SkippedProviders         int
	ReencryptedKeys          int
	IgnoredPlainKeys         int
	ReencryptedPluginSecrets map[string]map[string]string
	Warnings                 []string
}

// DefaultLegacyHome 解析旧版 Electron Plume 数据目录：优先 PLUME_HOME，否则 ~/.plume。
func DefaultLegacyHome() string {
	if env := strings.TrimSpace(os.Getenv("PLUME_HOME")); env != "" {
		return env
	}
	home, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(home) == "" {
		return ""
	}
	return filepath.Join(home, ".plume")
}

// ScanLegacyHome 只读扫描旧版 ~/.plume 目录内容，不创建或修改任何文件。
func ScanLegacyHome(legacyDir string) (LegacyScanResult, error) {
	dir := strings.TrimSpace(legacyDir)
	res := LegacyScanResult{Dir: dir}
	if dir == "" {
		return res, nil
	}
	info, err := os.Stat(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return res, nil
		}
		return res, err
	}
	if !info.IsDir() {
		return res, nil
	}
	res.Exists = true

	legacyKey, hasKey := readLegacyVaultKey(dir)
	defer clear(legacyKey)
	res.HasVaultKey = hasKey

	res.HasSessionsDB = fileExists(filepath.Join(dir, "sessions", "sessions.db")) || fileExists(filepath.Join(dir, "sessions.db"))
	res.HasProjects = fileExists(filepath.Join(dir, "projects.json"))

	rawProviders, ignoredPlain, pluginMap, _, err := readLegacySettings(dir)
	if err != nil {
		return res, err
	}
	res.ProviderCount = len(rawProviders)
	res.IgnoredPlainKeyCount = ignoredPlain
	for _, p := range rawProviders {
		res.ProviderIDs = append(res.ProviderIDs, p.ID)
	}

	credSecrets := readLegacyCredentials(dir)
	if hasKey {
		for _, p := range rawProviders {
			if sealed, ok := credSecrets[vault.ProviderSecretID(p.ID)]; ok {
				if plain, decOK := vault.DecryptLegacyProvider(legacyKey, sealed); decOK && strings.TrimSpace(plain) != "" {
					res.EncryptedKeyCount++
				}
			}
		}
		for pluginID, kv := range pluginMap {
			for _, rawVal := range kv {
				if vault.IsPluginSealed(rawVal) {
					if _, decOK := vault.DecryptLegacyPlugin(legacyKey, pluginID, rawVal); decOK {
						res.PluginSecretCount++
					}
				}
			}
		}
	}
	return res, nil
}

// ImportLegacy 将旧版 ~/.plume 中的供应商配置、加密 API Key 与插件密文单向重加密导入至新 Store（~/.plume-mygo）。
// 全程对 legacyDir 严格只读，绝不拷贝旧 vault.key，严格丢弃旧配置文件里的明文 apiKey。
func ImportLegacy(legacyDir string, dstStore *Store, opts LegacyImportOptions) (LegacyImportResult, error) {
	var out LegacyImportResult
	dir := strings.TrimSpace(legacyDir)
	if dir == "" {
		return out, ErrLegacyHomeNotFound
	}
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() {
		return out, ErrLegacyHomeNotFound
	}
	if dstStore == nil {
		return out, errors.New("destination provider store is nil")
	}
	if sameDirPath(dir, dstStore.DataDir()) {
		return out, errors.New("legacy home cannot be the same directory as destination data dir")
	}

	legacyKey, hasKey := readLegacyVaultKey(dir)
	defer clear(legacyKey)

	legacyProviders, ignoredPlain, pluginMap, parseWarns, err := readLegacySettings(dir)
	if err != nil {
		return out, err
	}
	out.Warnings = append(out.Warnings, parseWarns...)
	out.IgnoredPlainKeys = ignoredPlain
	if ignoredPlain > 0 {
		out.Warnings = append(out.Warnings, fmt.Sprintf("ignored %d plaintext apiKey entries in legacy config", ignoredPlain))
	}

	credSecrets := readLegacyCredentials(dir)
	existing, loadErr := dstStore.Load()
	if loadErr != nil {
		return out, loadErr
	}
	existingIdx := make(map[string]int, len(existing))
	for i, p := range existing {
		existingIdx[p.ID] = i
	}

	merged := cloneProviders(existing)
	for _, p := range legacyProviders {
		p.APIKey = ""
		p.ManagedBy = ""
		if p.Route == llm.ProviderRouteChatGPTPlan {
			p.Route = ""
		}

		idx, exists := existingIdx[p.ID]
		if exists && !opts.OverwriteExisting {
			out.SkippedProviders++
			continue
		}

		decryptedKey := ""
		if hasKey {
			if sealed, ok := credSecrets[vault.ProviderSecretID(p.ID)]; ok {
				if plain, decOK := vault.DecryptLegacyProvider(legacyKey, sealed); decOK && strings.TrimSpace(plain) != "" {
					decryptedKey = strings.TrimSpace(plain)
				}
			}
		}

		if exists {
			if decryptedKey != "" {
				p.APIKey = decryptedKey
				out.ReencryptedKeys++
			} else if strings.EqualFold(merged[idx].BaseURL, p.BaseURL) {
				// 仅在端点未改变时沿用目标库原有密文，防止跨主机泄漏密钥。
				p.APIKey = merged[idx].APIKey
			}
			otherNames := make([]string, 0, len(merged))
			for j, cur := range merged {
				if j != idx {
					otherNames = append(otherNames, cur.Name)
				}
			}
			p.Name = llm.UniqueProviderName(otherNames, p.Name)
			merged[idx] = p
			out.ImportedProviders++
			continue
		}

		if decryptedKey != "" {
			p.APIKey = decryptedKey
			out.ReencryptedKeys++
		}
		allNames := make([]string, 0, len(merged))
		for _, cur := range merged {
			allNames = append(allNames, cur.Name)
		}
		p.Name = llm.UniqueProviderName(allNames, p.Name)
		existingIdx[p.ID] = len(merged)
		merged = append(merged, p)
		out.ImportedProviders++
	}

	if out.ImportedProviders > 0 {
		if err := dstStore.Save(merged); err != nil {
			return out, err
		}
	}

	if hasKey && len(pluginMap) > 0 {
		reenc, pwarns, perr := reencryptLegacyPlugins(legacyKey, pluginMap, dstStore.Vault(), opts.PluginIDMap)
		if perr != nil {
			return out, perr
		}
		out.Warnings = append(out.Warnings, pwarns...)
		if len(reenc) > 0 {
			out.ReencryptedPluginSecrets = reenc
		}
	}

	return out, nil
}

func reencryptLegacyPlugins(
	legacyKey []byte,
	pluginMap map[string]map[string]string,
	dstVault *vault.Vault,
	idMap map[string]string,
) (map[string]map[string]string, []string, error) {
	reenc := map[string]map[string]string{}
	var warnings []string
	pluginIDs := make([]string, 0, len(pluginMap))
	for pid := range pluginMap {
		pluginIDs = append(pluginIDs, pid)
	}
	sort.Strings(pluginIDs)
	for _, oldPID := range pluginIDs {
		newPID := oldPID
		if mapped := strings.TrimSpace(idMap[oldPID]); mapped != "" {
			newPID = mapped
		}
		dstPV := dstVault.PluginSecrets(newPID)
		for fieldKey, rawVal := range pluginMap[oldPID] {
			if !vault.IsPluginSealed(rawVal) {
				continue
			}
			plain, ok := vault.DecryptLegacyPlugin(legacyKey, oldPID, rawVal)
			if !ok {
				warnings = append(warnings, fmt.Sprintf("failed to decrypt legacy plugin secret %s.%s", oldPID, fieldKey))
				continue
			}
			sealedNew, serr := dstPV.Seal(plain)
			if serr != nil {
				return nil, warnings, serr
			}
			if reenc[newPID] == nil {
				reenc[newPID] = map[string]string{}
			}
			reenc[newPID][fieldKey] = sealedNew
		}
	}
	return reenc, warnings, nil
}
