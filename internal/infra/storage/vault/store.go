// store.go 实现 credentials.json 的串行化原子读写、无变更跳过重加密与供应商凭据防误删协调。
package vault

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"runtime"
	"strings"
	"sync"
	"time"
)

type credentialsFile struct {
	Secrets map[string]string `json:"secrets"`
}

// ProviderSecretID 生成供应商 API Key 在 credentials.json 中的规范条目键名。
func ProviderSecretID(providerID string) string {
	return "provider:" + providerID
}

// Secrets 读取并解密 credentials.json 中的全部有效 v1: 密钥条目。
// 若文件不存在或 JSON 损坏则返回空表；非 ENOENT 读错或 vault.key 不可读均返回错误。
func (v *Vault) Secrets() (map[string]string, error) {
	v.storeMu.Lock()
	defer v.storeMu.Unlock()

	rawMap, err := v.readRawSecretsLocked()
	if err != nil {
		return nil, err
	}
	out := make(map[string]string, len(rawMap))
	for id, sealed := range rawMap {
		plain, ok, uerr := v.Unseal(sealed)
		if uerr != nil {
			return nil, uerr
		}
		if ok {
			out[id] = plain
		}
	}
	return out, nil
}

// PutSecrets 串行化更新 credentials.json：
// - entries 中值为空串的键会被删除；
// - 若提供 keep(id)，则不在 entries 中且 !keep(id) 的旧键会被删除；
// - 对已存在且明文未变的条目保留原密文；若全量无任何实质变化则不重写磁盘。
func (v *Vault) PutSecrets(entries map[string]string, keep func(id string) bool) error {
	v.storeMu.Lock()
	defer v.storeMu.Unlock()

	existing, err := v.readRawSecretsLocked()
	if err != nil {
		return err
	}
	next := maps.Clone(existing)
	if next == nil {
		next = map[string]string{}
	}
	changed := false

	if keep != nil {
		for id := range existing {
			if _, listed := entries[id]; !listed && !keep(id) {
				delete(next, id)
				changed = true
			}
		}
	}

	for id, val := range entries {
		if val == "" {
			if _, exists := next[id]; exists {
				delete(next, id)
				changed = true
			}
			continue
		}
		if prevSealed, exists := next[id]; exists {
			prevPlain, ok, uerr := v.Unseal(prevSealed)
			if uerr != nil && !errors.Is(uerr, ErrKeyInvalid) {
				return uerr
			}
			if uerr == nil && ok && prevPlain == val {
				continue
			}
		}
		sealed, serr := v.Seal(val)
		if serr != nil {
			return serr
		}
		next[id] = sealed
		changed = true
	}

	if !changed {
		return nil
	}
	return v.writeRawSecretsLocked(next)
}

// ProviderKeyTracker 跟踪因 vault.key 暂时不可读而未能加载密钥的供应商 ID，
// 防止用户此时保存其他设置把磁盘上原本加密好的供应商 Key 误清空，并强制忽略 settings.json 中的明文 apiKey。
type ProviderKeyTracker struct {
	vault      *Vault
	mu         sync.Mutex
	unreadable map[string]bool
}

// NewProviderKeyTracker 创建绑定到指定 Vault 的供应商密钥读写协调器。
func NewProviderKeyTracker(v *Vault) *ProviderKeyTracker {
	return &ProviderKeyTracker{
		vault:      v,
		unreadable: map[string]bool{},
	}
}

// Hydrate 根据 providerIDs 从 Vault 加载供应商 API Key（绝不采用外部 settings 文件里的明文 key）。
// 若 Vault 暂时不可读，记录对应条目到 unreadable 集合并返回 (空表, err) 供界面继续降级展示。
func (t *ProviderKeyTracker) Hydrate(providerIDs []string) (map[string]string, error) {
	secrets, err := t.vault.Secrets()
	t.mu.Lock()
	defer t.mu.Unlock()
	if err != nil {
		for _, pid := range providerIDs {
			t.unreadable[ProviderSecretID(pid)] = true
		}
		return map[string]string{}, err
	}
	out := make(map[string]string, len(providerIDs))
	for _, pid := range providerIDs {
		sid := ProviderSecretID(pid)
		delete(t.unreadable, sid)
		if val, ok := secrets[sid]; ok && val != "" {
			out[pid] = val
		}
	}
	return out, nil
}

// Save 保存供应商密钥集合（空串表示删除，但对 unreadable 集合中尚未重新填写的供应商保留盘上旧密文）。
func (t *ProviderKeyTracker) Save(providerKeys map[string]string) error {
	t.mu.Lock()
	held := map[string]bool{}
	entries := make(map[string]string, len(providerKeys))
	for pid, val := range providerKeys {
		sid := ProviderSecretID(pid)
		if val == "" && t.unreadable[sid] {
			held[sid] = true
			continue
		}
		entries[sid] = val
	}
	t.mu.Unlock()

	if err := t.vault.PutSecrets(entries, func(id string) bool {
		return !strings.HasPrefix(id, "provider:") || held[id]
	}); err != nil {
		return err
	}

	// 仅在落盘成功后清理所有不再受 held 保护的 unreadable 键（包括本次重填或已删除的供应商）。
	t.mu.Lock()
	for sid := range t.unreadable {
		if !held[sid] {
			delete(t.unreadable, sid)
		}
	}
	t.mu.Unlock()
	return nil
}

// HasUnreadable 返回当前是否仍有因 vault.key 不可读而受保护的供应商密钥条目。
func (t *ProviderKeyTracker) HasUnreadable() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return len(t.unreadable) > 0
}

// Clear 显式删除指定供应商在 Vault 中的密文；仅在磁盘更新成功后同步解除 unreadable 标记。
func (t *ProviderKeyTracker) Clear(providerID string) error {
	id := strings.TrimSpace(providerID)
	if id == "" {
		return nil
	}
	sid := ProviderSecretID(id)
	if err := t.vault.PutSecrets(map[string]string{sid: ""}, func(existingID string) bool {
		return existingID != sid
	}); err != nil {
		return err
	}
	t.mu.Lock()
	delete(t.unreadable, sid)
	t.mu.Unlock()
	return nil
}

func (v *Vault) readRawSecretsLocked() (map[string]string, error) {
	raw, err := os.ReadFile(v.credFile)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return map[string]string{}, nil
		}
		return nil, fmt.Errorf("%w: %v", ErrStoreUnreadable, err)
	}
	var doc struct {
		Secrets map[string]json.RawMessage `json:"secrets"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil || doc.Secrets == nil {
		// 顶层 JSON 损坏视为无可用凭据（对齐旧版行为），非 I/O 错误不阻塞启动。
		return map[string]string{}, nil
	}
	out := make(map[string]string, len(doc.Secrets))
	for k, rawVal := range doc.Secrets {
		var str string
		if json.Unmarshal(rawVal, &str) == nil {
			out[k] = str
		}
	}
	return out, nil
}

func (v *Vault) writeRawSecretsLocked(secrets map[string]string) error {
	if err := os.MkdirAll(v.dir, 0o700); err != nil {
		return fmt.Errorf("%w: mkdir %s: %v", ErrStoreUnreadable, v.dir, err)
	}
	payload, err := json.MarshalIndent(credentialsFile{Secrets: secrets}, "", "  ")
	if err != nil {
		return err
	}
	payload = append(payload, '\n')
	return writeFileAtomic(v.credFile, payload, 0o600)
}

func writeFileAtomic(path string, data []byte, mode os.FileMode) error {
	var randBuf [4]byte
	_, _ = rand.Read(randBuf[:])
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

// renameFileWithRetry 执行原子重命名；Windows 上杀毒或索引占用偶发 EPERM/EBUSY/EACCES，退避重试 8 次。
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
