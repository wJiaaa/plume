// store.go 封装自有供应商元数据（providers.json，绝不落明文 apiKey）与 Vault 加密凭据的原子协调存储。
package providers

import (
	"errors"
	"fmt"
	"strings"
	"sync"

	"plume/internal/core/llm"
	"plume/internal/infra/storage/vault"
)

// Store 协调 providers.json（剥离明文密钥）与 Vault（credentials.json）的一致性读写。
type Store struct {
	dataDir string
	vault   *vault.Vault
	tracker *vault.ProviderKeyTracker

	ioMu              sync.Mutex
	mu                sync.Mutex
	unreadableErr     error
	strippedPlainKeys int
}

// NewStore 在指定数据目录下创建绑定独立 Vault 的供应商存储。
func NewStore(dataDir string) *Store {
	v := vault.New(dataDir)
	return NewStoreWithVault(dataDir, v)
}

// NewStoreWithVault 使用调用方注入的 Vault 实例创建供应商存储。
func NewStoreWithVault(dataDir string, v *vault.Vault) *Store {
	if v == nil {
		v = vault.New(dataDir)
	}
	return &Store{
		dataDir: dataDir,
		vault:   v,
		tracker: vault.NewProviderKeyTracker(v),
	}
}

// DataDir 返回数据根目录。
func (s *Store) DataDir() string {
	return s.dataDir
}

// Vault 返回底层加密凭据库实例。
func (s *Store) Vault() *vault.Vault {
	return s.vault
}

// UnreadableError 返回最近一次 Load 遇到的 Vault 不可读错误（nil 表示凭据库健康）。
func (s *Store) UnreadableError() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.unreadableErr
}

// KeyUnreadable 返回该供应商的 API Key 是否还在盘上、这次却没读出来（密钥库读不了，或这一条解不开）。
func (s *Store) KeyUnreadable(providerID string) bool {
	return s.tracker.Unreadable(providerID)
}

// VaultUnreadable 返回最近一次 Load 是否整个密钥库都读不了、一个 Key 都没加载，区别于只有个别 Key 解不开。
func (s *Store) VaultUnreadable() bool {
	err := s.UnreadableError()
	return err != nil && !errors.Is(err, vault.ErrSecretUndecryptable)
}

// StrippedPlainKeyCount 返回最近一次 Load 时从 providers.json 忽略并剥离的明文 apiKey 条数。
func (s *Store) StrippedPlainKeyCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.strippedPlainKeys
}

// Load 读取 providers.json（严格忽略文件中残留的任何明文 apiKey），并经 ProviderKeyTracker 从 Vault 解密注入密钥。
// 若 Vault 暂时不可读，返回降级后的供应商列表及对应错误，同时在 tracker 内标记 unreadable 防止后续保存误删旧密文。
func (s *Store) Load() ([]llm.ProviderConfig, error) {
	s.ioMu.Lock()
	defer s.ioMu.Unlock()

	list, stripped, err := llm.LoadProvidersStrippingSecrets(s.dataDir)
	if err != nil {
		return nil, err
	}
	filtered := list[:0]
	ids := make([]string, 0, len(list))
	for _, p := range list {
		// 跳过手工篡改写入 providers.json 的保留 ID，避免后续 Save 报错或冒充托管通道。
		if isReservedOwnProviderID(p.ID) {
			continue
		}
		// 自有供应商绝不允许伪造 chatgpt-plan 订阅通道路由。
		if p.Route == llm.ProviderRouteChatGPTPlan {
			p.Route = ""
		}
		filtered = append(filtered, p)
		ids = append(ids, p.ID)
	}
	list = filtered
	keys, hydrateErr := s.tracker.Hydrate(ids)

	s.mu.Lock()
	s.unreadableErr = hydrateErr
	s.strippedPlainKeys = stripped
	s.mu.Unlock()

	for i := range list {
		if k := strings.TrimSpace(keys[list[i].ID]); k != "" {
			list[i].APIKey = k
			list[i].HasKey = true
		} else {
			list[i].APIKey = ""
			// Vault 不可读或该条密文暂时解不开时磁盘上仍保留该供应商密文，保守标记 HasKey=true，
			// 使导入预览准确触发 KeepsLocalKey && HostChanged 跨源告警，防止静默密钥劫持。
			list[i].HasKey = s.tracker.Unreadable(list[i].ID)
		}
	}

	// 若 providers.json 中发现明文 apiKey 且当前读取成功，立即无损重写元数据文件清理残留明文（不将明文迁移进 Vault）。
	if stripped > 0 && hydrateErr == nil {
		_ = llm.SaveProvidersStrippingSecrets(s.dataDir, list) // 尽力清理磁盘残留明文，失败不阻塞本次加载
	}
	return list, hydrateErr
}

func isReservedOwnProviderID(id string) bool {
	switch strings.ToLower(strings.TrimSpace(id)) {
	case ChatGPTProviderID, "magpie":
		return true
	default:
		return false
	}
}

// Save 将自有供应商元数据剥离明文后原子写入 providers.json，再经 ProviderKeyTracker 加密更新 Vault。
// 托管源（ManagedBy != ""）会被自动过滤；重复 ID 按后写覆盖去重；绝不允许自有项占用保留 ID 或携带 chatgpt-plan 路由。
func (s *Store) Save(providers []llm.ProviderConfig) error {
	s.ioMu.Lock()
	defer s.ioMu.Unlock()

	own := make([]llm.ProviderConfig, 0, len(providers))
	idxByID := make(map[string]int, len(providers))
	providerKeys := make(map[string]string, len(providers))
	for _, p := range providers {
		if p.ManagedBy != "" {
			continue
		}
		if strings.TrimSpace(p.Route) == llm.ProviderRouteChatGPTPlan {
			return ErrInvalidChatGPTPlan
		}
		clean, err := llm.ValidateProvider(p)
		if err != nil {
			return err
		}
		if isReservedOwnProviderID(clean.ID) {
			return fmt.Errorf("reserved provider id: %s", clean.ID)
		}
		providerKeys[clean.ID] = strings.TrimSpace(clean.APIKey)
		clean.APIKey = ""
		if prevIdx, dup := idxByID[clean.ID]; dup {
			own[prevIdx] = clean
			continue
		}
		idxByID[clean.ID] = len(own)
		own = append(own, clean)
	}

	// 先落盘剥离明文的元数据，若目录不可写或写盘失败，绝不提前改动或删除 Vault 里的旧密文。
	if err := llm.SaveProvidersStrippingSecrets(s.dataDir, own); err != nil {
		return err
	}
	if err := s.tracker.Save(providerKeys); err != nil {
		return err
	}
	if !s.tracker.HasUnreadable() {
		s.mu.Lock()
		s.unreadableErr = nil
		s.mu.Unlock()
	}
	return nil
}

// ClearProviderKey 显式删除指定自有供应商在 Vault 中的密文，并同步解除该条目的 unreadable 保护。
func (s *Store) ClearProviderKey(providerID string) error {
	s.ioMu.Lock()
	defer s.ioMu.Unlock()

	if err := s.tracker.Clear(providerID); err != nil {
		return err
	}
	if !s.tracker.HasUnreadable() {
		s.mu.Lock()
		s.unreadableErr = nil
		s.mu.Unlock()
	}
	return nil
}
