// store.go 实现 credentials.json 的串行化原子读写、无变更跳过重加密与供应商凭据防误删协调。
package vault

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"os"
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
	out, _, _, err := v.secrets()
	return out, err
}

// secrets 同 Secrets，另外返回盘上存在但用当前主密钥解不开的条目 ID 及顶层/条目损坏诊断原因。
func (v *Vault) secrets() (map[string]string, map[string]bool, string, error) {
	v.storeMu.Lock()
	defer v.storeMu.Unlock()

	readRes, err := v.readRawSecretsLocked()
	if err != nil {
		return nil, nil, "", err
	}
	if readRes.corruptReason != "" {
		// 严禁输出凭据原文或密钥值，仅记录损坏类型与路径供排障（含 0 字节截断文件）。
		log.Printf("plume: vault detected corrupt credentials (%s) at %s", readRes.corruptReason, v.credFile)
	}
	rawMap := readRes.secrets
	out := make(map[string]string, len(rawMap))
	sealedOnly := map[string]bool{}
	for id, sealed := range rawMap {
		plain, ok, uerr := v.Unseal(sealed)
		if uerr != nil {
			return nil, nil, "", uerr
		}
		if ok {
			out[id] = plain
		} else {
			sealedOnly[id] = true
		}
	}
	return out, sealedOnly, readRes.corruptReason, nil
}

// PutSecrets 串行化更新 credentials.json：
// - entries 中值为空串的键会被删除；
// - 若提供 keep(id)，则不在 entries 中且 !keep(id) 的旧键会被删除；
// - 对已存在且明文未变的条目保留原密文；若全量无任何实质变化则不重写磁盘。
func (v *Vault) PutSecrets(entries map[string]string, keep func(id string) bool) error {
	v.storeMu.Lock()
	defer v.storeMu.Unlock()

	readRes, err := v.readRawSecretsLocked()
	if err != nil {
		return err
	}
	existing := readRes.secrets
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
	// 覆写损坏（含 0 字节截断）或含非法条目的 credentials.json 前，先以 0600 原子落盘取证备份，备份失败则中止写入防永久损毁。
	if readRes.corruptReason != "" {
		if err := v.backupCorruptCredentialsLocked(readRes.corruptRaw, readRes.corruptReason); err != nil {
			return err
		}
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
// 若 Vault 暂时不可读或 credentials.json 顶层损坏，记录对应条目到 unreadable 集合并返回 (空表, err) 供界面降级展示告警；
// 个别条目盘上有密文却解不开时，返回其余能解开的 Key 与 ErrSecretUndecryptable。
func (t *ProviderKeyTracker) Hydrate(providerIDs []string) (map[string]string, error) {
	secrets, sealedOnly, corruptReason, err := t.vault.secrets()
	t.mu.Lock()
	defer t.mu.Unlock()
	if err == nil && (corruptReason == "invalid_json" || corruptReason == "missing_secrets_object") {
		err = fmt.Errorf("%w (%s)", ErrStoreCorrupted, corruptReason)
	}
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

type rawSecretsRead struct {
	secrets       map[string]string
	corruptRaw    []byte
	corruptReason string
}

func (v *Vault) readRawSecretsLocked() (rawSecretsRead, error) {
	raw, err := os.ReadFile(v.credFile)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return rawSecretsRead{secrets: map[string]string{}}, nil
		}
		return rawSecretsRead{}, fmt.Errorf("%w: %v", ErrStoreUnreadable, err)
	}
	if !v.credProtected {
		v.credProtected = true
		protectFile(v.credFile)
	}
	var doc struct {
		Secrets map[string]json.RawMessage `json:"secrets"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil || doc.Secrets == nil {
		reason := "invalid_json"
		if err == nil {
			reason = "missing_secrets_object"
		}
		// 顶层 JSON 损坏仍返回空凭据表以保持非阻塞启动，同时保留原始字节供写前备份。
		return rawSecretsRead{
			secrets:       map[string]string{},
			corruptRaw:    raw,
			corruptReason: reason,
		}, nil
	}
	out := make(map[string]string, len(doc.Secrets))
	hasMalformedEntry := false
	for k, rawVal := range doc.Secrets {
		var str string
		if json.Unmarshal(rawVal, &str) == nil {
			out[k] = str
		} else {
			hasMalformedEntry = true
		}
	}
	res := rawSecretsRead{secrets: out}
	if hasMalformedEntry {
		res.corruptRaw = raw
		res.corruptReason = "malformed_secret_entries"
	}
	return res, nil
}

func (v *Vault) backupCorruptCredentialsLocked(raw []byte, reason string) error {
	if err := os.MkdirAll(v.dir, 0o700); err != nil {
		return fmt.Errorf("%w: mkdir %s: %v", ErrStoreUnreadable, v.dir, err)
	}
	nowFn := v.nowFn
	if nowFn == nil {
		nowFn = time.Now
	}
	ts := nowFn().UnixMilli()
	dst := fmt.Sprintf("%s.corrupt-%d.bak", v.credFile, ts)
	if _, err := os.Stat(dst); err == nil {
		var suffix [4]byte
		if _, rerr := rand.Read(suffix[:]); rerr != nil {
			return fmt.Errorf("%w: generate corrupt backup path: %v", ErrStoreUnreadable, rerr)
		}
		dst = fmt.Sprintf("%s.corrupt-%d-%s.bak", v.credFile, ts, hex.EncodeToString(suffix[:]))
	}
	if err := atomicfile.WritePrivate(dst, raw); err != nil {
		return fmt.Errorf("%w: backup corrupt credentials: %v", ErrStoreUnreadable, err)
	}
	// 严禁打印凭据正文或任何密钥字段，仅输出损坏类型与 0600 备份路径。
	log.Printf("plume: vault preserved corrupt credentials (%s) to %s before overwrite", reason, dst)
	return nil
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
	if err := atomicfile.WritePrivate(v.credFile, payload); err != nil {
		return err
	}
	// 每次写入都会换成一个新文件，权限要重新收紧。
	protectFile(v.credFile)
	return nil
}
