// store.go 实现基于 vault 加密落盘的 SSH 主机库与 KnownHosts 存储，支持损坏/失钥改名 .bad-<ts> 挪旁重开空库。
package sshops

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"plume/internal/infra/storage/atomicfile"
	"plume/internal/infra/storage/vault"
)

const hostsVaultFilename = "ssh-hosts.vault"

type hostDBPayload struct {
	Version    int                  `json:"version"`
	Hosts      []Host               `json:"hosts"`
	KnownHosts map[string]KnownHost `json:"knownHosts"`
}

// Store 线程安全地管理加密 SSH 主机库与 TOFU KnownHosts 指纹。
type Store struct {
	mu            sync.RWMutex
	dir           string
	filePath      string
	vault         *vault.Vault
	pluginVault   *vault.PluginVault
	hosts         []Host
	knownHosts    map[string]KnownHost
	recoveredFrom string
	nowFn         func() time.Time
}

// OpenStore 打开指定数据目录下的加密 SSH 主机库。
// 若已有文件因密钥失效或密文损坏无法解密，将原文件改名为 .bad-<ts> 挪旁并重开空库。
func OpenStore(dataDir string) (*Store, error) {
	return openStoreWithClock(dataDir, time.Now)
}

func openStoreWithClock(dataDir string, nowFn func() time.Time) (*Store, error) {
	if nowFn == nil {
		nowFn = time.Now
	}
	dir := strings.TrimSpace(dataDir)
	if dir == "" {
		return nil, errors.New("ssh: dataDir required")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("ssh: mkdir %s: %w", dir, err)
	}
	v := vault.New(dir)
	s := &Store{
		dir:         dir,
		filePath:    filepath.Join(dir, hostsVaultFilename),
		vault:       v,
		pluginVault: v.PluginSecrets(PluginID),
		knownHosts:  map[string]KnownHost{},
		nowFn:       nowFn,
	}
	if err := s.load(); err != nil {
		return nil, err
	}
	return s, nil
}

// RecoveredFrom 若启动加载时因密钥失效/密文损坏触发了旧库挪旁，返回挪旁后的 .bad-<ts> 文件路径。
func (s *Store) RecoveredFrom() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.recoveredFrom
}

func (s *Store) load() error {
	raw, err := os.ReadFile(s.filePath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("ssh: read hosts vault: %w", err)
	}
	sealed := strings.TrimSpace(string(raw))
	if sealed == "" {
		return s.quarantineCorruptLocked()
	}
	plain, ok, uerr := s.pluginVault.Unseal(sealed)
	if uerr != nil {
		if errors.Is(uerr, vault.ErrKeyInvalid) {
			return s.quarantineCorruptLocked()
		}
		return fmt.Errorf("ssh: unseal hosts vault: %w", uerr)
	}
	if !ok {
		return s.quarantineCorruptLocked()
	}
	var payload hostDBPayload
	if jerr := json.Unmarshal([]byte(plain), &payload); jerr != nil {
		return s.quarantineCorruptLocked()
	}
	s.hosts = payload.Hosts
	if payload.KnownHosts != nil {
		s.knownHosts = payload.KnownHosts
	} else {
		s.knownHosts = map[string]KnownHost{}
	}
	return nil
}

func (s *Store) quarantineCorruptLocked() error {
	ts := s.nowFn().Unix()
	badPath := fmt.Sprintf("%s.bad-%d", s.filePath, ts)
	// 若同秒多次触发则追加随机后缀防覆盖原损坏备份。
	if _, err := os.Stat(badPath); err == nil {
		badPath = fmt.Sprintf("%s.bad-%d-%s", s.filePath, ts, randomShortHex())
	}
	if err := atomicfile.RenameWithRetry(s.filePath, badPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("ssh: quarantine corrupt vault: %w", err)
	}
	s.hosts = nil
	s.knownHosts = map[string]KnownHost{}
	s.recoveredFrom = badPath
	return nil
}

func (s *Store) persistLocked() error {
	payload := hostDBPayload{
		Version:    1,
		Hosts:      s.hosts,
		KnownHosts: s.knownHosts,
	}
	rawJSON, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	sealed, err := s.pluginVault.Seal(string(rawJSON))
	if err != nil {
		return fmt.Errorf("ssh: seal hosts vault: %w", err)
	}
	return writeFileAtomic0600(s.filePath, []byte(sealed+"\n"))
}

// ListPublic 返回按「收藏优先 → 最近连接时间降序 → 名称升序」排序的脱敏主机列表（严禁含密码）。
func (s *Store) ListPublic(groupFilter, query string) []PublicHost {
	s.mu.RLock()
	defer s.mu.RUnlock()

	grp := strings.TrimSpace(groupFilter)
	q := strings.ToLower(strings.TrimSpace(query))
	out := make([]PublicHost, 0, len(s.hosts))
	for _, h := range s.hosts {
		if grp != "" && !strings.EqualFold(strings.TrimSpace(h.Group), grp) {
			continue
		}
		if q != "" && !matchHostQuery(h, q) {
			continue
		}
		out = append(out, s.toPublicLocked(h))
	}
	sortPublicHosts(out)
	return out
}

// Groups 返回去重排序后的全部主机分组名称。
func (s *Store) Groups() []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	seen := map[string]bool{}
	var out []string
	for _, h := range s.hosts {
		g := strings.TrimSpace(h.Group)
		if g != "" && !seen[g] {
			seen[g] = true
			out = append(out, g)
		}
	}
	slices.Sort(out)
	return out
}

// GetPublic 按 ID 查询单台主机的脱敏视图。
func (s *Store) GetPublic(id string) (PublicHost, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, h := range s.hosts {
		if h.ID == id {
			return s.toPublicLocked(h), true
		}
	}
	return PublicHost{}, false
}

// getSecretHost 仅供同包 SSH 建连使用，绝不导出至外部 UI/AI 包。
func (s *Store) getSecretHost(id string) (Host, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, h := range s.hosts {
		if h.ID == id {
			cp := h
			cp.Tags = slices.Clone(h.Tags)
			return cp, true
		}
	}
	return Host{}, false
}

// Upsert 新建或更新主机；编辑已有主机时 Password 为空保留旧密码，新建主机必须提供非空密码。
func (s *Store) Upsert(in HostInput) (PublicHost, error) {
	name := strings.TrimSpace(in.Name)
	addr := strings.TrimSpace(in.Address)
	user := strings.TrimSpace(in.User)
	port := in.Port
	if port == 0 {
		port = DefaultSSHPort
	}
	if name == "" || addr == "" || user == "" || port < 1 || port > 65535 {
		return PublicHost{}, ErrInvalidHost
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	nowMs := s.nowFn().UnixMilli()
	tags := normalizeTags(in.Tags)

	if id := strings.TrimSpace(in.ID); id != "" {
		for i := range s.hosts {
			if s.hosts[i].ID == id {
				prev := s.hosts[i]
				pwd := prev.Password
				if in.Password != "" {
					pwd = in.Password
				}
				if pwd == "" {
					return PublicHost{}, fmt.Errorf("%w: password required", ErrInvalidHost)
				}
				s.hosts[i] = Host{
					ID:              prev.ID,
					Name:            name,
					Group:           strings.TrimSpace(in.Group),
					Address:         addr,
					Port:            port,
					User:            user,
					Password:        pwd,
					Tags:            tags,
					Favorite:        in.Favorite,
					Notes:           strings.TrimSpace(in.Notes),
					LastConnectedAt: prev.LastConnectedAt,
					CreatedAt:       prev.CreatedAt,
					UpdatedAt:       nowMs,
				}
				if err := s.persistLocked(); err != nil {
					s.hosts[i] = prev
					return PublicHost{}, err
				}
				return s.toPublicLocked(s.hosts[i]), nil
			}
		}
	}

	if in.Password == "" {
		return PublicHost{}, fmt.Errorf("%w: password required", ErrInvalidHost)
	}
	h := Host{
		ID:        "host-" + randomShortHex(),
		Name:      name,
		Group:     strings.TrimSpace(in.Group),
		Address:   addr,
		Port:      port,
		User:      user,
		Password:  in.Password,
		Tags:      tags,
		Favorite:  in.Favorite,
		Notes:     strings.TrimSpace(in.Notes),
		CreatedAt: nowMs,
		UpdatedAt: nowMs,
	}
	s.hosts = append(s.hosts, h)
	if err := s.persistLocked(); err != nil {
		s.hosts = s.hosts[:len(s.hosts)-1]
		return PublicHost{}, err
	}
	return s.toPublicLocked(h), nil
}

// Delete 从主机库中删除指定主机。
func (s *Store) Delete(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	idx := -1
	for i, h := range s.hosts {
		if h.ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		return ErrHostNotFound
	}
	prev := slices.Clone(s.hosts)
	s.hosts = append(s.hosts[:idx], s.hosts[idx+1:]...)
	if err := s.persistLocked(); err != nil {
		s.hosts = prev
		return err
	}
	return nil
}

// ToggleFavorite 切换指定主机的收藏状态并加密落盘。
func (s *Store) ToggleFavorite(id string) (PublicHost, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.hosts {
		if s.hosts[i].ID == id {
			s.hosts[i].Favorite = !s.hosts[i].Favorite
			s.hosts[i].UpdatedAt = s.nowFn().UnixMilli()
			if err := s.persistLocked(); err != nil {
				s.hosts[i].Favorite = !s.hosts[i].Favorite
				return PublicHost{}, err
			}
			return s.toPublicLocked(s.hosts[i]), nil
		}
	}
	return PublicHost{}, ErrHostNotFound
}

// TouchConnected 记录主机的最近连接时间戳。
func (s *Store) TouchConnected(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.hosts {
		if s.hosts[i].ID == id {
			prev := s.hosts[i].LastConnectedAt
			s.hosts[i].LastConnectedAt = s.nowFn().UnixMilli()
			if err := s.persistLocked(); err != nil {
				s.hosts[i].LastConnectedAt = prev
				return err
			}
			return nil
		}
	}
	return ErrHostNotFound
}
