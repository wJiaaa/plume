// legacy_import_read.go 提供旧版 ~/.plume 目录的只读文件解析、逐条容错读取与同目录防护辅助。
package providers

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"plume/internal/core/llm"
	"plume/internal/infra/storage/vault"
)

func readLegacyVaultKey(legacyDir string) ([]byte, bool) {
	raw, err := os.ReadFile(filepath.Join(legacyDir, "vault.key"))
	if err != nil {
		return nil, false
	}
	if len(raw) != vault.KeyBytes {
		clear(raw)
		return nil, false
	}
	return raw, true
}

func readLegacyCredentials(legacyDir string) map[string]string {
	raw, err := os.ReadFile(filepath.Join(legacyDir, "credentials.json"))
	if err != nil {
		return map[string]string{}
	}
	var doc struct {
		Secrets map[string]string `json:"secrets"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil || doc.Secrets == nil {
		return map[string]string{}
	}
	return doc.Secrets
}

func readLegacySettings(legacyDir string) (providers []llm.ProviderConfig, ignoredPlain int, pluginSecrets map[string]map[string]string, warnings []string, err error) {
	pluginSecrets = map[string]map[string]string{}
	seen := map[string]bool{}

	// 优先读取较新的 providers.json，再补充读取旧版 settings.json；逐条容错解析避免单条脏数据中断整次导入。
	for _, candidate := range []string{"providers.json", "settings.json"} {
		path := filepath.Join(legacyDir, candidate)
		raw, rerr := os.ReadFile(path)
		if rerr != nil {
			if errors.Is(rerr, os.ErrNotExist) {
				continue
			}
			return nil, 0, nil, nil, rerr
		}
		if strings.TrimSpace(string(raw)) == "" {
			continue
		}
		var root map[string]json.RawMessage
		if jerr := json.Unmarshal(raw, &root); jerr != nil {
			return nil, 0, nil, nil, fmt.Errorf("parse legacy %s: %w", candidate, jerr)
		}
		if rawList, hasProv := root["providers"]; hasProv && len(rawList) > 0 && string(rawList) != "null" {
			var rawProviders []json.RawMessage
			if perr := json.Unmarshal(rawList, &rawProviders); perr != nil {
				warnings = append(warnings, fmt.Sprintf("skipped non-array providers block in %s", candidate))
			} else {
				for i, rawProv := range rawProviders {
					var p llm.ProviderConfig
					if perr := json.Unmarshal(rawProv, &p); perr != nil {
						warnings = append(warnings, fmt.Sprintf("skipped malformed provider #%d in %s", i, candidate))
						continue
					}
					if strings.TrimSpace(p.APIKey) != "" {
						ignoredPlain++
					}
					p.APIKey = ""
					p.ManagedBy = ""
					if strings.TrimSpace(p.Route) == llm.ProviderRouteChatGPTPlan {
						p.Route = ""
					}
					clean, verr := llm.ValidateProvider(p)
					if verr != nil || seen[clean.ID] || isReservedOwnProviderID(clean.ID) {
						continue
					}
					seen[clean.ID] = true
					providers = append(providers, clean)
				}
			}
		}
		if rawPlugins, hasPlug := root["plugins"]; hasPlug && len(rawPlugins) > 0 && string(rawPlugins) != "null" {
			var plugMap map[string]json.RawMessage
			if perr := json.Unmarshal(rawPlugins, &plugMap); perr != nil {
				warnings = append(warnings, fmt.Sprintf("skipped non-object plugins block in %s", candidate))
			} else {
				for pluginID, rawCfg := range plugMap {
					var anyVal any
					if json.Unmarshal(rawCfg, &anyVal) == nil {
						collectSealedPluginValues(pluginID, "", anyVal, pluginSecrets)
					}
				}
			}
		}
	}
	return providers, ignoredPlain, pluginSecrets, warnings, nil
}

func collectSealedPluginValues(pluginID, prefix string, val any, dst map[string]map[string]string) {
	switch node := val.(type) {
	case string:
		if vault.IsPluginSealed(node) {
			if dst[pluginID] == nil {
				dst[pluginID] = map[string]string{}
			}
			keyPath := prefix
			if keyPath == "" {
				keyPath = "value"
			}
			dst[pluginID][keyPath] = node
		}
	case map[string]any:
		for k, child := range node {
			next := k
			if prefix != "" {
				next = prefix + "." + k
			}
			collectSealedPluginValues(pluginID, next, child, dst)
		}
	case []any:
		for i, child := range node {
			next := fmt.Sprintf("[%d]", i)
			if prefix != "" {
				next = fmt.Sprintf("%s[%d]", prefix, i)
			}
			collectSealedPluginValues(pluginID, next, child, dst)
		}
	}
}

func sameDirPath(a, b string) bool {
	if strings.TrimSpace(a) == "" || strings.TrimSpace(b) == "" {
		return false
	}
	ca, err1 := filepath.Abs(a)
	cb, err2 := filepath.Abs(b)
	if err1 != nil || err2 != nil {
		return false
	}
	if ra, err := filepath.EvalSymlinks(ca); err == nil {
		ca = ra
	}
	if rb, err := filepath.EvalSymlinks(cb); err == nil {
		cb = rb
	}
	return filepath.Clean(ca) == filepath.Clean(cb)
}

func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}
