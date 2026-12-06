// store_helpers.go 提供主机库排序、搜索匹配、标签归一化、KnownHosts 读写与 0600 原子写盘辅助函数。
package sshops

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
)

// KnownHost 查询指定 host:port 的已信任指纹。
func (s *Store) KnownHost(addr string) (KnownHost, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	kh, ok := s.knownHosts[strings.TrimSpace(addr)]
	return kh, ok
}

// TrustHostKey 将经用户核对确认的首次主机密钥指纹写入加密 KnownHosts。
func (s *Store) TrustHostKey(addr, keyType, fingerprint string) error {
	key := strings.TrimSpace(addr)
	fp := strings.TrimSpace(fingerprint)
	if key == "" || fp == "" {
		return errors.New("ssh: addr and fingerprint required")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	prev, had := s.knownHosts[key]
	s.knownHosts[key] = KnownHost{
		Addr:        key,
		KeyType:     strings.TrimSpace(keyType),
		Fingerprint: fp,
		AddedAt:     s.nowFn().UnixMilli(),
	}
	if err := s.persistLocked(); err != nil {
		if had {
			s.knownHosts[key] = prev
		} else {
			delete(s.knownHosts, key)
		}
		return err
	}
	return nil
}

// TrustHostKeyIfAbsent 仅在目标地址尚无 KnownHost 记录（或已有指纹完全一致）时写入信任指纹；
// 若已存在且指纹不同则返回 *HostKeyMismatchError 拒绝覆写，防止 TOFU 确认链路竞态覆盖。
func (s *Store) TrustHostKeyIfAbsent(addr, keyType, fingerprint string) error {
	key := strings.TrimSpace(addr)
	fp := strings.TrimSpace(fingerprint)
	if key == "" || fp == "" {
		return errors.New("ssh: addr and fingerprint required")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if existing, ok := s.knownHosts[key]; ok {
		if existing.Fingerprint != fp {
			return &HostKeyMismatchError{
				Addr:       key,
				KeyType:    strings.TrimSpace(keyType),
				ExpectedFP: existing.Fingerprint,
				ActualFP:   fp,
			}
		}
		return nil
	}
	s.knownHosts[key] = KnownHost{
		Addr:        key,
		KeyType:     strings.TrimSpace(keyType),
		Fingerprint: fp,
		AddedAt:     s.nowFn().UnixMilli(),
	}
	if err := s.persistLocked(); err != nil {
		delete(s.knownHosts, key)
		return err
	}
	return nil
}

// HasDuplicateEndpoint 检查是否存在相同 user@address:port 主机。
func (s *Store) HasDuplicateEndpoint(user, address string, port int) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	want := duplicateKey(user, address, port)
	for _, h := range s.hosts {
		if duplicateKey(h.User, h.Address, h.Port) == want {
			return true
		}
	}
	return false
}

func (s *Store) toPublicLocked(h Host) PublicHost {
	fp := ""
	if kh, ok := s.knownHosts[h.Endpoint()]; ok {
		fp = kh.Fingerprint
	}
	return PublicHost{
		ID:              h.ID,
		Name:            h.Name,
		Group:           h.Group,
		Address:         h.Address,
		Port:            h.Port,
		User:            h.User,
		HasPassword:     h.Password != "",
		Tags:            slices.Clone(h.Tags),
		Favorite:        h.Favorite,
		Notes:           h.Notes,
		LastConnectedAt: h.LastConnectedAt,
		Fingerprint:     fp,
	}
}

func duplicateKey(user, addr string, port int) string {
	return fmt.Sprintf("%s@%s", strings.ToLower(strings.TrimSpace(user)), strings.ToLower(JoinEndpoint(addr, port)))
}

func matchHostQuery(h Host, q string) bool {
	if strings.Contains(strings.ToLower(h.Name), q) ||
		strings.Contains(strings.ToLower(h.Address), q) ||
		strings.Contains(strings.ToLower(h.User), q) ||
		strings.Contains(strings.ToLower(h.Group), q) ||
		strings.Contains(strings.ToLower(h.Notes), q) {
		return true
	}
	for _, tag := range h.Tags {
		if strings.Contains(strings.ToLower(tag), q) {
			return true
		}
	}
	return false
}

func sortPublicHosts(list []PublicHost) {
	slices.SortStableFunc(list, func(a, b PublicHost) int {
		if a.Favorite != b.Favorite {
			if a.Favorite {
				return -1
			}
			return 1
		}
		if a.LastConnectedAt != b.LastConnectedAt {
			if a.LastConnectedAt > b.LastConnectedAt {
				return -1
			}
			return 1
		}
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
}

func normalizeTags(tags []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, raw := range tags {
		for _, part := range strings.Split(raw, ",") {
			t := strings.TrimSpace(part)
			if t != "" && !seen[t] {
				seen[t] = true
				out = append(out, t)
			}
		}
	}
	return out
}

func randomShortHex() string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func writeFileAtomic0600(path string, data []byte) error {
	tmp := fmt.Sprintf("%s.%d.%s.tmp", path, os.Getpid(), randomShortHex())
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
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
	return os.Rename(tmp, path)
}

// RedactHostSecrets 将文本中出现的已保存 SSH 主机明文密码替换为 [REDACTED]。
// 密码仅在包内读取并按长度降序替换（避免短密码破坏长密码匹配），绝不向外部 UI/AI 包暴露密码本身。
func (s *Store) RedactHostSecrets(text string) string {
	if s == nil || text == "" {
		return text
	}
	s.mu.RLock()
	seen := make(map[string]struct{}, len(s.hosts))
	var secrets []string
	for _, h := range s.hosts {
		pwd := h.Password
		if len(pwd) < 3 {
			continue
		}
		if _, dup := seen[pwd]; dup {
			continue
		}
		seen[pwd] = struct{}{}
		secrets = append(secrets, pwd)
	}
	s.mu.RUnlock()
	if len(secrets) == 0 {
		return text
	}
	slices.SortFunc(secrets, func(a, b string) int {
		if len(a) != len(b) {
			if len(a) > len(b) {
				return -1
			}
			return 1
		}
		return strings.Compare(a, b)
	})
	// 使用单遍 strings.Replacer（已按长度降序），避免后续短密码把已生成的 [REDACTED] 占位符二次改写。
	pairs := make([]string, 0, len(secrets)*2)
	for _, sec := range secrets {
		pairs = append(pairs, sec, "[REDACTED]")
	}
	return strings.NewReplacer(pairs...).Replace(text)
}
