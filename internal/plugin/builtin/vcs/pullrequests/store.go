// store.go 实现代码托管账号持久化与 Vault 加密 PAT 管理：前缀 "forge:" + accountID、零回显、防 vault.key 不可读清空密文、停用暂停读取、删除清令牌。
package pullrequests

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"plume/internal/infra/storage/vault"
	"plume/internal/plugin/builtin/vcs/pullrequests/forge"
)

const accountsFileName = "pull-requests-accounts.json"

// AccountView 是面向界面与日志的安全只读视图，严禁包含任何明文 PAT。
type AccountView struct {
	forge.Account
	HasToken        bool
	VaultUnreadable bool
}

type accountsFile struct {
	Version  int             `json:"version"`
	Accounts []forge.Account `json:"accounts"`
}

// Store 串行化管理托管账号元数据与 Vault 中的加密 PAT。
type Store struct {
	mu         sync.RWMutex
	path       string
	vault      *vault.Vault
	accounts   []forge.Account
	hasToken   map[string]bool
	unreadable map[string]bool // 记录因 vault.key 不可读而受保护的 "forge:<id>" 键，防误清空磁盘密文
	vaultErr   error
	clock      func() time.Time
}

// SecretKey 返回指定账号在 Vault 中的规范凭据键名（"forge:" + accountID）。
func SecretKey(accountID string) string {
	return VaultKeyPrefix + strings.TrimSpace(accountID)
}

// NewStore 加载磁盘账号清单并探查 Vault 令牌状态（若 vault.key 不可读，降级保护磁盘密文不阻断启动）。
func NewStore(dataDir string, v *vault.Vault) (*Store, error) {
	dir := strings.TrimSpace(dataDir)
	if v == nil && dir != "" {
		v = vault.New(dir)
	}
	var filePath string
	if dir != "" {
		filePath = filepath.Join(filepath.Clean(dir), accountsFileName)
	}
	st := &Store{
		path:       filePath,
		vault:      v,
		hasToken:   map[string]bool{},
		unreadable: map[string]bool{},
		clock:      time.Now,
	}
	if err := st.loadDisk(); err != nil {
		return nil, err
	}
	st.refreshVaultStatusLocked()
	return st, nil
}

func (s *Store) loadDisk() error {
	if s.path == "" {
		return nil
	}
	raw, err := os.ReadFile(s.path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	var doc accountsFile
	if err := json.Unmarshal(raw, &doc); err != nil {
		ts := s.clock().UTC().Format("20060102T150405")
		backupPath := fmt.Sprintf("%s.bad-%s", s.path, ts)
		if rerr := os.Rename(s.path, backupPath); rerr != nil {
			return fmt.Errorf("accounts file corrupted (%s): %w (backup rename failed: %v)", s.path, err, rerr)
		}
		return fmt.Errorf("accounts file corrupted and backed up to %s: %w", backupPath, err)
	}
	s.accounts = doc.Accounts
	return nil
}

func (s *Store) refreshVaultStatusLocked() {
	clear(s.hasToken)
	s.vaultErr = nil
	if s.vault == nil {
		return
	}
	secrets, err := s.vault.Secrets()
	if err != nil {
		s.vaultErr = err
		// vault.key 不可读时标记全部已知账号受保护，避免后续保存配置将盘上密文误清空。
		for _, a := range s.accounts {
			s.unreadable[SecretKey(a.ID)] = true
		}
		return
	}
	clear(s.unreadable)
	for _, a := range s.accounts {
		if tok := strings.TrimSpace(secrets[SecretKey(a.ID)]); tok != "" {
			s.hasToken[a.ID] = true
		}
	}
}

// RefreshVaultStatus 重新检查 Vault 可读状态（例如用户修复 vault.key 权限后刷新）。
func (s *Store) RefreshVaultStatus() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.refreshVaultStatusLocked()
}

// VaultUnreadable 报告当前 Vault 密钥是否不可读（界面应展示保护警告而非空白令牌）。
func (s *Store) VaultUnreadable() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.vaultErr != nil || len(s.unreadable) > 0
}

// List 返回所有账号的安全只读视图（零明文回显）。
func (s *Store) List() []AccountView {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]AccountView, 0, len(s.accounts))
	for _, a := range s.accounts {
		sid := SecretKey(a.ID)
		out = append(out, AccountView{
			Account:         a,
			HasToken:        s.hasToken[a.ID],
			VaultUnreadable: s.unreadable[sid],
		})
	}
	return out
}

// Get 返回单个账号的安全只读视图。
func (s *Store) Get(accountID string) (AccountView, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	id := strings.TrimSpace(accountID)
	for _, a := range s.accounts {
		if a.ID == id {
			sid := SecretKey(a.ID)
			return AccountView{
				Account:         a,
				HasToken:        s.hasToken[a.ID],
				VaultUnreadable: s.unreadable[sid],
			}, true
		}
	}
	return AccountView{}, false
}

// TokenForEnabled 仅在账号处于启用态时从 Vault 解密读取 PAT；已停用账号暂停读取并返回 ErrAccountDisabled。
func (s *Store) TokenForEnabled(accountID string) (forge.Account, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	id := strings.TrimSpace(accountID)
	var found *forge.Account
	for i := range s.accounts {
		if s.accounts[i].ID == id {
			found = &s.accounts[i]
			break
		}
	}
	if found == nil {
		return forge.Account{}, "", ErrAccountNotFound
	}
	if !found.Enabled {
		return *found, "", ErrAccountDisabled
	}
	if s.vault == nil {
		return *found, "", ErrTokenUnavailable
	}
	secrets, err := s.vault.Secrets()
	if err != nil {
		s.vaultErr = err
		s.unreadable[SecretKey(id)] = true
		return *found, "", fmt.Errorf("%w: %v", ErrTokenUnavailable, err)
	}
	delete(s.unreadable, SecretKey(id))
	tok := strings.TrimSpace(secrets[SecretKey(id)])
	if tok == "" {
		s.hasToken[id] = false
		return *found, "", ErrTokenUnavailable
	}
	s.hasToken[id] = true
	return *found, tok, nil
}

// Upsert 保存或更新账号元数据与可选新 PAT（token 为空时保留盘上已有密文，绝不误清空 unreadable 键）。
func (s *Store) Upsert(acct forge.Account, plainToken string) (forge.Account, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	now := s.clock().UTC()
	if strings.TrimSpace(acct.ID) == "" {
		acct.ID = newAccountID()
	}
	acct.ID = strings.TrimSpace(acct.ID)
	acct.Label = strings.TrimSpace(acct.Label)
	acct.Username = strings.TrimSpace(acct.Username)
	acct.DisplayName = strings.TrimSpace(acct.DisplayName)
	acct.AvatarURL = strings.TrimSpace(acct.AvatarURL)

	idx := -1
	for i := range s.accounts {
		if s.accounts[i].ID == acct.ID {
			idx = i
			break
		}
	}
	if idx >= 0 {
		acct.CreatedAt = s.accounts[idx].CreatedAt
	} else {
		acct.CreatedAt = now
	}
	acct.UpdatedAt = now

	tok := strings.TrimSpace(plainToken)
	sid := SecretKey(acct.ID)
	if tok != "" {
		if s.vault == nil {
			return forge.Account{}, ErrTokenUnavailable
		}
		// 仅更新目标账号键，保留所有其他前缀键与所有受保护的其他 forge: 键。
		if err := s.vault.PutSecrets(map[string]string{sid: tok}, func(existingID string) bool {
			return existingID != sid
		}); err != nil {
			return forge.Account{}, err
		}
		delete(s.unreadable, sid)
		s.hasToken[acct.ID] = true
	}

	next := make([]forge.Account, len(s.accounts))
	copy(next, s.accounts)
	if idx >= 0 {
		next[idx] = acct
	} else {
		next = append(next, acct)
	}
	if err := s.persistLocked(next); err != nil {
		return forge.Account{}, err
	}
	s.accounts = next
	return acct, nil
}

// SetEnabled 切换账号启停态（停用时暂停读取，保留磁盘密文不删除）。
func (s *Store) SetEnabled(accountID string, enabled bool) (forge.Account, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	id := strings.TrimSpace(accountID)
	idx := -1
	for i := range s.accounts {
		if s.accounts[i].ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		return forge.Account{}, ErrAccountNotFound
	}
	next := make([]forge.Account, len(s.accounts))
	copy(next, s.accounts)
	next[idx].Enabled = enabled
	next[idx].UpdatedAt = s.clock().UTC()
	if err := s.persistLocked(next); err != nil {
		return forge.Account{}, err
	}
	s.accounts = next
	return next[idx], nil
}

// Delete 移除账号元数据，并显式删除 Vault 中对应的 "forge:" + accountID 加密令牌。
func (s *Store) Delete(accountID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	id := strings.TrimSpace(accountID)
	idx := -1
	for i := range s.accounts {
		if s.accounts[i].ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		return ErrAccountNotFound
	}

	sid := SecretKey(id)
	if s.vault != nil {
		if err := s.vault.PutSecrets(map[string]string{sid: ""}, func(existingID string) bool {
			return existingID != sid
		}); err != nil {
			return err
		}
	}

	next := make([]forge.Account, 0, len(s.accounts)-1)
	next = append(next, s.accounts[:idx]...)
	next = append(next, s.accounts[idx+1:]...)
	if err := s.persistLocked(next); err != nil {
		return err
	}
	s.accounts = next
	delete(s.hasToken, id)
	delete(s.unreadable, sid)
	return nil
}

func (s *Store) persistLocked(list []forge.Account) error {
	if s.path == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return err
	}
	payload, err := json.MarshalIndent(accountsFile{Version: 1, Accounts: list}, "", "  ")
	if err != nil {
		return err
	}
	payload = append(payload, '\n')
	tmp := fmt.Sprintf("%s.%d.%s.tmp", s.path, os.Getpid(), newAccountID()[:8])
	if err := os.WriteFile(tmp, payload, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, s.path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func newAccountID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return "acc-" + hex.EncodeToString(b[:])
}
