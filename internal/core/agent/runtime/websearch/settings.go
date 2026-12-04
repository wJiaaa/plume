// settings.go 实现搜索配置的 0600 原子持久化、vault 插件子密钥加密与自动/点名/再次点击取消选源语义。
package websearch

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"plume/internal/infra/redact"
	"plume/internal/infra/storage/vault"
)

// SettingsStore 管理 search.json 的并发安全读写与 API Key 加密落盘。
type SettingsStore struct {
	path    string
	secrets *vault.PluginVault
	mu      sync.Mutex
}

type storedSettingsFile struct {
	Provider *string           `json:"provider"`
	Keys     map[string]string `json:"keys"`
}

// DefaultSettingsPath 返回 dataDir 下默认的搜索配置文件路径（<dataDir>/search.json）。
func DefaultSettingsPath(dataDir string) string {
	if strings.TrimSpace(dataDir) == "" {
		return ""
	}
	return filepath.Join(dataDir, "search.json")
}

// NewSettingsStore 创建绑定到指定文件路径与 Vault 的搜索配置存储器。
// v 必须非空，所有 API Key 均经 vault.PluginSecrets("plume.web") 加密后落盘，绝不明文写入磁盘。
func NewSettingsStore(path string, v *vault.Vault) (*SettingsStore, error) {
	clean := strings.TrimSpace(path)
	if clean == "" {
		return nil, errors.New("websearch: settings path is required")
	}
	if v == nil {
		return nil, errors.New("websearch: vault is required")
	}
	return &SettingsStore{
		path:    filepath.Clean(clean),
		secrets: v.PluginSecrets(PluginSecretNamespace),
	}, nil
}

// Path 返回底层配置文件路径。
func (s *SettingsStore) Path() string {
	return s.path
}

// Read 读取并解密当前搜索设置。
// 若文件不存在返回默认空配置（自动选源）；若 vault.key 不可读则原样返回错误，绝不静默吞错导致后续保存冲掉旧密文。
func (s *SettingsStore) Read() (SearchSettings, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.readLocked()
}

// View 返回供设置页消费的脱敏视图（仅标记各搜索源是否已配置 Key）。
func (s *SettingsStore) View() (SettingsView, error) {
	cfg, err := s.Read()
	if err != nil {
		return SettingsView{}, err
	}
	return ViewOf(cfg), nil
}

// SetProvider 设置默认搜索源；传入空串或 "auto" 表示取消固定选择回到自动选源。
func (s *SettingsStore) SetProvider(provider string) (SettingsView, error) {
	normalized, err := normalizeProviderChoice(provider)
	if err != nil {
		return SettingsView{}, err
	}
	cfg, err := s.Update(func(cur SearchSettings) SearchSettings {
		cur.Provider = normalized
		return cur
	})
	if err != nil {
		return SettingsView{}, err
	}
	return ViewOf(cfg), nil
}

// ToggleProvider 实现「再次点击已选源取消选择回到自动」语义：
// 若当前已选源与 id 相同则切回自动（空串），否则选中 id。
func (s *SettingsStore) ToggleProvider(id string) (SettingsView, error) {
	normalized, err := normalizeProviderChoice(id)
	if err != nil {
		return SettingsView{}, err
	}
	cfg, err := s.Update(func(cur SearchSettings) SearchSettings {
		if normalized == "" || cur.Provider == normalized {
			cur.Provider = ""
		} else {
			cur.Provider = normalized
		}
		return cur
	})
	if err != nil {
		return SettingsView{}, err
	}
	return ViewOf(cfg), nil
}

// SetKey 加密保存或清除指定搜索源的 API Key（自动裁去首尾粘贴空白；空串表示删除）。
func (s *SettingsStore) SetKey(which KeyID, rawKey string) (SettingsView, error) {
	if !IsValidKeyID(which) {
		return SettingsView{}, fmt.Errorf("websearch: unknown search key id %q", which)
	}
	cleaned := strings.TrimSpace(rawKey)
	cfg, err := s.Update(func(cur SearchSettings) SearchSettings {
		nextKeys := make(SearchKeys, len(cur.Keys)+1)
		for k, v := range cur.Keys {
			nextKeys[k] = v
		}
		if cleaned == "" {
			delete(nextKeys, which)
		} else {
			nextKeys[which] = cleaned
		}
		cur.Keys = nextKeys
		return cur
	})
	if err != nil {
		return SettingsView{}, err
	}
	return ViewOf(cfg), nil
}

// Update 串行化读取、变更并原子加密写回搜索设置，保证并发多次修改不互相覆盖。
func (s *SettingsStore) Update(change func(SearchSettings) SearchSettings) (SearchSettings, error) {
	if change == nil {
		return s.Read()
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	cur, err := s.readLocked()
	if err != nil {
		return SearchSettings{}, err
	}
	next := normalizeSettings(change(cur))
	if err := s.writeLocked(next); err != nil {
		return SearchSettings{}, err
	}
	return next, nil
}

// ViewOf 将内存中的 SearchSettings 投影为不含任何明文密钥的 SettingsView。
func ViewOf(cfg SearchSettings) SettingsView {
	keys := make(map[KeyID]bool, len(KeyIDs))
	for _, id := range KeyIDs {
		keys[id] = strings.TrimSpace(cfg.Keys[id]) != ""
	}
	return SettingsView{
		Provider: cfg.Provider,
		Keys:     keys,
	}
}

func (s *SettingsStore) readLocked() (SearchSettings, error) {
	raw, err := os.ReadFile(s.path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return SearchSettings{Keys: SearchKeys{}}, nil
		}
		return SearchSettings{}, fmt.Errorf("websearch: read settings: %s", redact.Text(err.Error()))
	}
	var doc storedSettingsFile
	if err := json.Unmarshal(raw, &doc); err != nil {
		return SearchSettings{}, fmt.Errorf("websearch: parse settings: %s", redact.Text(err.Error()))
	}

	out := SearchSettings{Keys: SearchKeys{}}
	if doc.Provider != nil {
		p := strings.TrimSpace(*doc.Provider)
		if p != "" && p != ProviderAuto && IsValidProviderID(p) {
			out.Provider = p
		}
	}
	for _, id := range KeyIDs {
		val := strings.TrimSpace(doc.Keys[string(id)])
		if val == "" {
			continue
		}
		if vault.IsPluginSealed(val) {
			plain, ok, uerr := s.secrets.Unseal(val)
			if uerr != nil {
				// 钥匙文件不可读时必须报错，绝不当成未填以免下次写入冲掉密文。
				return SearchSettings{}, fmt.Errorf("websearch: unseal %s key: %w", id, uerr)
			}
			if ok && strings.TrimSpace(plain) != "" {
				out.Keys[id] = strings.TrimSpace(plain)
			}
			// 若密文因换钥/损坏无法解开（ok==false, uerr==nil），按原版规格视作未填，要求用户重填。
			continue
		}
		// 兼容手写明文迁移：内存里照常使用，下次保存时自动加密落盘。
		out.Keys[id] = val
	}
	return out, nil
}

func (s *SettingsStore) writeLocked(cfg SearchSettings) error {
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return fmt.Errorf("websearch: create settings dir: %s", redact.Text(err.Error()))
	}
	sealedKeys := make(map[string]string, len(cfg.Keys))
	for _, id := range KeyIDs {
		val := strings.TrimSpace(cfg.Keys[id])
		if val == "" {
			continue
		}
		sealed, err := s.secrets.Seal(val)
		if err != nil {
			return fmt.Errorf("websearch: seal %s key: %w", id, err)
		}
		sealedKeys[string(id)] = sealed
	}
	var providerPtr *string
	if cfg.Provider != "" {
		p := cfg.Provider
		providerPtr = &p
	}
	payload, err := json.MarshalIndent(storedSettingsFile{
		Provider: providerPtr,
		Keys:     sealedKeys,
	}, "", "\t")
	if err != nil {
		return fmt.Errorf("websearch: marshal settings: %s", redact.Text(err.Error()))
	}
	payload = append(payload, '\n')
	if err := writeFileAtomic(s.path, payload, 0o600); err != nil {
		return fmt.Errorf("websearch: write settings: %s", redact.Text(err.Error()))
	}
	return nil
}

func normalizeProviderChoice(provider string) (string, error) {
	trimmed := strings.TrimSpace(provider)
	if trimmed == "" || strings.EqualFold(trimmed, ProviderAuto) {
		return "", nil
	}
	if !IsValidProviderID(trimmed) {
		return "", fmt.Errorf("websearch: unknown search provider: %s", trimmed)
	}
	return trimmed, nil
}

func normalizeSettings(in SearchSettings) SearchSettings {
	out := SearchSettings{Keys: SearchKeys{}}
	p := strings.TrimSpace(in.Provider)
	if p != "" && !strings.EqualFold(p, ProviderAuto) && IsValidProviderID(p) {
		out.Provider = p
	}
	for _, id := range KeyIDs {
		if v := strings.TrimSpace(in.Keys[id]); v != "" {
			out.Keys[id] = v
		}
	}
	return out
}

func writeFileAtomic(path string, data []byte, mode os.FileMode) error {
	var randBuf [6]byte
	if _, err := rand.Read(randBuf[:]); err != nil {
		return err
	}
	tmp := fmt.Sprintf("%s.%d.%s.tmp", path, os.Getpid(), hex.EncodeToString(randBuf[:]))
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	closed := false
	defer func() {
		if !closed {
			_ = f.Close()
		}
		_ = os.Remove(tmp)
	}()
	if err := f.Chmod(mode); err != nil && runtime.GOOS != "windows" {
		return err
	}
	if _, err := f.Write(data); err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	closed = true
	return renameFileWithRetry(tmp, path)
}

func renameFileWithRetry(src, dst string) error {
	attempts := 1
	if runtime.GOOS == "windows" {
		attempts = 8
	}
	var lastErr error
	for i := range attempts {
		if err := os.Rename(src, dst); err == nil {
			return nil
		} else {
			lastErr = err
		}
		if i+1 < attempts {
			time.Sleep(time.Duration(i+1) * 20 * time.Millisecond)
		}
	}
	return lastErr
}
