// provider_transfer.go 实现与 Electron 版 Plume 兼容的供应商导出/导入包（kind="plume.providers", version=1）。
package transfer

import (
	"encoding/json"
	"net/url"
	"path/filepath"
	"strings"
	"time"

	"plume/internal/core/llm"
	"plume/internal/infra/storage/atomicfile"
)

func isReservedProviderID(id string) bool {
	switch strings.ToLower(strings.TrimSpace(id)) {
	case "magpie", "chatgpt":
		return true
	default:
		return false
	}
}

func sameProviderOrigin(a, b string) bool {
	ua, ea := url.Parse(strings.TrimSpace(a))
	ub, eb := url.Parse(strings.TrimSpace(b))
	if ea == nil && eb == nil && ua.Scheme != "" && ua.Host != "" && ub.Scheme != "" && ub.Host != "" {
		return strings.EqualFold(ua.Scheme, ub.Scheme) && strings.EqualFold(ua.Host, ub.Host)
	}
	return strings.EqualFold(strings.TrimRight(strings.TrimSpace(a), "/"), strings.TrimRight(strings.TrimSpace(b), "/"))
}

const (
	providerBundleKind    = "plume.providers"
	providerBundleVersion = 1
)

type providerBundle struct {
	Kind            string               `json:"kind"`
	Version         int                  `json:"version"`
	ExportedAt      string               `json:"exportedAt"`
	ContainsSecrets bool                 `json:"containsSecrets"`
	Providers       []llm.ProviderConfig `json:"providers"`
}

// ProviderImportEntry 描述导入预览中的单个供应商动作（新增或覆盖已有 ID）。
// KeepsLocalKey 表示文件里没有 key、但本机同 ID 的供应商有：导入后沿用本机的 key。
// HostChanged 表示覆盖同 ID 时导入包的 BaseURL 与本机供应商不同源，提醒用户在弹窗复核端点变更。
type ProviderImportEntry struct {
	Provider      llm.ProviderConfig
	Action        string // "add" | "replace"
	HasAPIKey     bool
	KeepsLocalKey bool
	HostChanged   bool
	ModelCount    int
}

// ProviderImportPreview 描述导入文件的解析与对比预览结果。
type ProviderImportPreview struct {
	OK      bool
	Problem string // "not-json" | "not-a-bundle" | "too-new" | "no-providers"
	Entries []ProviderImportEntry
	Dropped int
}

// SerializeProviderBundle 将自有供应商列表序列化为与 Electron 版兼容的 JSON 文本。
func SerializeProviderBundle(providers []llm.ProviderConfig) (text string, containsSecrets bool, err error) {
	own := make([]llm.ProviderConfig, 0, len(providers))
	for _, p := range providers {
		if p.ManagedBy != "" {
			continue
		}
		if strings.TrimSpace(p.APIKey) != "" {
			containsSecrets = true
		}
		own = append(own, p)
	}
	b := providerBundle{
		Kind:            providerBundleKind,
		Version:         providerBundleVersion,
		ExportedAt:      time.Now().UTC().Format(time.RFC3339),
		ContainsSecrets: containsSecrets,
		Providers:       own,
	}
	raw, err := json.MarshalIndent(b, "", "\t")
	if err != nil {
		return "", false, err
	}
	return string(raw) + "\n", containsSecrets, nil
}

// WriteProviderBundle 原子替换导出文件；即使覆盖的是共享文件，写入过程也不暴露密钥或损坏原件。
func WriteProviderBundle(path, text string) error {
	if err := atomicfile.EnsurePrivateDir(filepath.Dir(path)); err != nil {
		return err
	}
	return atomicfile.WriteFile(path, []byte(text), 0o600)
}

// PreviewProviderImport 解析供应商导出文件并与现有列表对比，逐条标注新增/覆盖及密钥状态；读不懂的条目计入 Dropped。
func PreviewProviderImport(rawText string, existing []llm.ProviderConfig) ProviderImportPreview {
	var envelope struct {
		Kind      string            `json:"kind"`
		Version   int               `json:"version"`
		Providers []json.RawMessage `json:"providers"`
	}
	var probe any
	if err := json.Unmarshal([]byte(rawText), &probe); err != nil {
		return ProviderImportPreview{Problem: "not-json"}
	}
	if err := json.Unmarshal([]byte(rawText), &envelope); err != nil || envelope.Kind != providerBundleKind || envelope.Providers == nil {
		return ProviderImportPreview{Problem: "not-a-bundle"}
	}
	// 更新的版本整份拒绝：版本只在旧读法变错时才升，读一部分会得到看着配好、其实没配好的供应商。
	if envelope.Version > providerBundleVersion {
		return ProviderImportPreview{Problem: "too-new"}
	}

	existingByID := make(map[string]llm.ProviderConfig, len(existing))
	for _, p := range existing {
		if p.ManagedBy == "" {
			existingByID[p.ID] = p
		}
	}

	seen := map[string]bool{}
	entries := make([]ProviderImportEntry, 0, len(envelope.Providers))
	dropped := 0
	for _, rawItem := range envelope.Providers {
		clean, ok := readBundleProvider(rawItem)
		if !ok || seen[clean.ID] || isReservedProviderID(clean.ID) {
			dropped++
			continue
		}
		seen[clean.ID] = true
		current, exists := existingByID[clean.ID]
		action := "add"
		if exists {
			action = "replace"
		}
		hasKey := clean.APIKey != ""
		keepsLocal := !hasKey && exists && (current.HasKey || strings.TrimSpace(current.APIKey) != "")
		entries = append(entries, ProviderImportEntry{
			Provider:      clean,
			Action:        action,
			HasAPIKey:     hasKey,
			KeepsLocalKey: keepsLocal,
			HostChanged:   exists && !sameProviderOrigin(current.BaseURL, clean.BaseURL),
			ModelCount:    len(clean.Models),
		})
	}
	if len(entries) == 0 {
		return ProviderImportPreview{Problem: "no-providers", Dropped: dropped}
	}
	return ProviderImportPreview{OK: true, Entries: entries, Dropped: dropped}
}

// ApplyProviderImport 按选中的供应商合并到现有列表：同 ID 原地替换（保留本机名称，文件没带 key 时沿用本机 key），
// 新 ID 追加在末尾并避开重名。
func ApplyProviderImport(existing []llm.ProviderConfig, chosen []llm.ProviderConfig) []llm.ProviderConfig {
	byID := make(map[string]int, len(existing))
	names := make([]string, 0, len(existing)+len(chosen))
	for i, p := range existing {
		byID[p.ID] = i
		names = append(names, p.Name)
	}
	out := append([]llm.ProviderConfig(nil), existing...)
	for _, p := range chosen {
		if isReservedProviderID(p.ID) {
			continue
		}
		if i, ok := byID[p.ID]; ok {
			current := out[i]
			// 文件里 key 为空表示「没导出」，从不表示「清掉我已有的」（与 Electron 迁移契约一致，由预览弹窗提示端点变化）。
			if strings.TrimSpace(p.APIKey) == "" {
				p.APIKey = current.APIKey
				p.HasKey = current.HasKey
			}
			p.Name = current.Name
			out[i] = p
			continue
		}
		p.Name = llm.UniqueProviderName(names, p.Name)
		names = append(names, p.Name)
		byID[p.ID] = len(out)
		out = append(out, p)
	}
	return out
}
