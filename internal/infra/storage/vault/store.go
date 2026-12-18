// store.go 实现 credentials.json 的串行化原子读写、无变更跳过重加密与供应商凭据防误删协调。
package vault

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"plume/internal/infra/storage/atomicfile"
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
	out, _, err := v.secrets()
	return out, err
}

// secrets 同 Secrets，另外返回盘上存在、但用当前主密钥解不开的条目 ID。
func (v *Vault) secrets() (map[string]string, map[string]bool, error) {
	v.storeMu.Lock()
	defer v.storeMu.Unlock()

	rawMap, err := v.readRawSecretsLocked()
	if err != nil {
		return nil, nil, err
	}
	out := make(map[string]string, len(rawMap))
	sealedOnly := map[string]bool{}
	var stale map[string]string
	for id, sealed := range rawMap {
		var plain string
		var ok, isStale bool
		if body, has := strings.CutPrefix(sealed, ProviderPrefix); has {
			var uerr error
			if plain, ok, isStale, uerr = v.openProvider(body); uerr != nil {
				return nil, nil, uerr
			}
		}
		if !ok {
			sealedOnly[id] = true
			continue
		}
		out[id] = plain
		if isStale {
			if stale == nil {
				stale = map[string]string{}
			}
			stale[id] = plain
		}
	}
	if len(stale) > 0 {
		v.resealLocked(rawMap, stale)
	}
	return out, sealedOnly, nil
}

// resealLocked 把旧主密钥解开的条目用主密钥重新加密写回 credentials.json，重写前先另存迁移前备份。
// 另存或重写失败都只是留到下次读取再迁：旧密文照旧在、照旧能用 vault.legacy.json 解开，不影响这次读出的明文。
func (v *Vault) resealLocked(rawMap, stale map[string]string) {
	if v.backupBeforeMigrationLocked() != nil {
		return
	}
	next := maps.Clone(rawMap)
	for id, plain := range stale {
		sealed, err := v.Seal(plain)
		if err != nil {
			return
		}
		next[id] = sealed
	}
	_ = v.writeRawSecretsLocked(next)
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

	migrate := map[string]string{}
	for id, val := range entries {
		if val == "" {
			if _, exists := next[id]; exists {
				delete(next, id)
				changed = true
			}
			continue
		}
		if prevSealed, exists := next[id]; exists {
			var prevPlain string
			var ok, stale bool
			var uerr error
			if body, has := strings.CutPrefix(prevSealed, ProviderPrefix); has {
				prevPlain, ok, stale, uerr = v.openProvider(body)
			}
			if uerr != nil && !errors.Is(uerr, ErrKeyInvalid) {
				return uerr
			}
			if uerr == nil && ok && prevPlain == val {
				// 明文没变：主密钥加密的不用动；旧主密钥加密的要改用主密钥重写迁移才算完成，但得先另存迁移前备份。
				if stale {
					migrate[id] = val
				}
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
	// 备份没存成就先不迁，用户这次真正改动的 Key 照常写入；旧密文留着，下次读取再迁。
	if len(migrate) > 0 && v.backupBeforeMigrationLocked() == nil {
		for id, val := range migrate {
			sealed, serr := v.Seal(val)
			if serr != nil {
				return serr
			}
			next[id] = sealed
			changed = true
		}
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
// 若 Vault 暂时不可读，记录对应条目到 unreadable 集合并返回 (空表, err) 供界面继续降级展示；
// 个别条目盘上有密文却解不开时，返回其余能解开的 Key 与 ErrSecretUndecryptable。
func (t *ProviderKeyTracker) Hydrate(providerIDs []string) (map[string]string, error) {
	secrets, sealedOnly, err := t.vault.secrets()
	t.mu.Lock()
	defer t.mu.Unlock()
	if err != nil {
		for _, pid := range providerIDs {
			t.unreadable[ProviderSecretID(pid)] = true
		}
		return map[string]string{}, err
	}
	out := make(map[string]string, len(providerIDs))
	var lost error
	for _, pid := range providerIDs {
		sid := ProviderSecretID(pid)
		delete(t.unreadable, sid)
		// 因为主密钥丢失或被换掉时旧密文只是暂时解不开（v0.3.11 就出过这事），这里按不可读保护，
		// 否则用户随手保存一次设置就会把日后换回原主密钥还能找回的 Key 永久删掉。
		if sealedOnly[sid] {
			t.unreadable[sid] = true
			lost = ErrSecretUndecryptable
			continue
		}
		if val, ok := secrets[sid]; ok && val != "" {
			out[pid] = val
		}
	}
	return out, lost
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

// Unreadable 返回指定供应商的盘上密文当前是否读不出而受保护。
func (t *ProviderKeyTracker) Unreadable(providerID string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.unreadable[ProviderSecretID(providerID)]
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

// backupBeforeMigrationLocked 在把旧主密钥加密的条目改用 vault.key 重写前，把 credentials.json 原样另存为
// credentials.json.pre-recovery-<秒>（0600 原子写）；同一秒已经存过就不重复存，保住最早那份。没有 credentials.json 时不用备份。
// 确认找回的 API Key 都能用之后，这些备份可以删掉。
func (v *Vault) backupBeforeMigrationLocked() error {
	raw, err := os.ReadFile(v.credFile)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	path := v.credFile + ".pre-recovery-" + strconv.FormatInt(time.Now().Unix(), 10)
	if _, err := os.Stat(path); err == nil {
		return nil
	}
	return atomicfile.WritePrivate(path, raw)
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
	return atomicfile.WritePrivate(v.credFile, payload)
}
