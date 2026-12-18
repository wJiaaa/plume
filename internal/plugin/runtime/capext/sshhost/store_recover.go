// store_recover.go 负责 SSH 主机库的加载与找回：解不开的库改名 .bad-<ts> 挪旁，能解开的挪旁备份把当前库没有的主机并回来。
//
// 因为 v0.3.11 把主密钥换到了系统凭据库，升级用户完好的主机库被当成损坏挪旁成 .bad 备份，之后新加的主机又用凭据库主密钥写进了新库。
// 打开时 vault.key 能解开的备份马上并回来；v0.3.11 写的那份要等用户在应用里点「找回」、拿回旧主密钥后（见 vault/legacy.go），
// 由 RetryRecovery 再并一次。凡是能解开的备份都是被误挪的，要把其中当前库没有的主机并回来，而不是挑一份整库换回：
// 那样总会丢掉另一边的主机。并过的备份改名 .merged-<ts>，不再参与合并，用户之后删掉的主机也不会被并回来；
// 改写当前库前先另存一份 .pre-recovery-<ts>，合并中途出错时新旧两份都在。
package sshhost

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"plume/internal/infra/storage/atomicfile"
	"plume/internal/infra/storage/vault"
)

func (s *Store) load() error {
	dirty := false
	raw, err := os.ReadFile(s.filePath)
	switch {
	case err == nil:
		payload, ok, stale, uerr := s.decodeVault(raw)
		if uerr != nil {
			// 因为 vault.ErrKeyUnreadable 可能是临时权限或锁占故障，不能贸然挪旁旧库，仅在密钥长度非法时隔离重开。
			if errors.Is(uerr, vault.ErrKeyInvalid) {
				return s.quarantineCorruptLocked()
			}
			return fmt.Errorf("sshhost: unseal hosts vault: %w", uerr)
		}
		if !ok {
			if err := s.quarantineCorruptLocked(); err != nil {
				return err
			}
			break
		}
		s.applyPayload(payload)
		dirty = stale
	case !errors.Is(err, os.ErrNotExist):
		return fmt.Errorf("sshhost: read hosts vault: %w", err)
	}
	added, err := s.mergeQuarantinedLocked(dirty, s.recoveredFrom)
	s.mergedHosts += added
	return err
}

// RetryRecovery 在用户找回 v0.3.11 的旧主密钥后，把还没并回来的挪旁主机库（含本次启动刚挪旁的那份）再并一次，返回并回来的主机数。
// 刚挪旁的那份并回来后，不再提示「主机库解不开」。
func (s *Store) RetryRecovery() (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	added, err := s.mergeQuarantinedLocked(false, "")
	if s.recoveredFrom != "" {
		if _, statErr := os.Stat(s.recoveredFrom); errors.Is(statErr, os.ErrNotExist) {
			s.recoveredFrom = ""
		}
	}
	return added, err
}

// LockedBackups 返回数据目录里还没并回来的挪旁主机库份数（.bad-*，含本次启动刚挪旁的那份）；只数文件，不解密、不碰凭据库。
func (s *Store) LockedBackups() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.quarantinedBackups(""))
}

// TakeMergedHosts 返回打开主机库时从挪旁备份并回来的主机数并清零，供应用只提示一次。
func (s *Store) TakeMergedHosts() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := s.mergedHosts
	s.mergedHosts = 0
	return n
}

// decodeVault 解开主机库密文；stale 为真表示是 v0.3.11 的旧主密钥解开的，应尽快用主密钥重写。
// 密文为空、解不开或 JSON 损坏时返回 ok=false，主密钥本身读不出时返回错误。
func (s *Store) decodeVault(raw []byte) (payload hostDBPayload, ok, stale bool, err error) {
	sealed := strings.TrimSpace(string(raw))
	if sealed == "" {
		return hostDBPayload{}, false, false, nil
	}
	plain, ok, stale, err := s.pluginVault.UnsealMigrating(sealed)
	if err != nil || !ok {
		return hostDBPayload{}, false, false, err
	}
	if json.Unmarshal([]byte(plain), &payload) != nil {
		return hostDBPayload{}, false, false, nil
	}
	return payload, true, stale, nil
}

func (s *Store) applyPayload(payload hostDBPayload) {
	s.hosts, s.knownHosts = payload.Hosts, payload.KnownHosts
	if s.knownHosts == nil {
		s.knownHosts = map[string]KnownHost{}
	}
}

// mergeQuarantinedLocked 按挪旁时间从新到旧，把能解开的 .bad-<ts> 备份里的主机与指纹并回来，返回新并入的主机数。skip 是已知解不开、这次不必再试的那份。
// 同 ID 或同 user@host:port 算同一台主机（用户在主机消失后多半重新建过），以最近改过的那份为准、沿用已有的 ID，打开中的会话不受影响；
// 指纹同样以较晚信任的为准。因为 v0.3.11 写的库要等用户找回旧主密钥才解得开，会晚于更旧的备份并入，按并入先后取舍会让旧版本盖住用户后来的改动。
// 有并入或库是旧主密钥解开的（dirty）就先另存当前库、再用主密钥落盘，落盘成功后才把并过的备份改名 .merged-<ts>。
// 解不开的备份（真损坏，或用还没找回的旧主密钥写的）原样留着。备份或目录一时读不出就停在那里，不跳过它去并更旧的，
// 也不让整个主机库打不开，留到下次打开接着按原顺序并。
func (s *Store) mergeQuarantinedLocked(dirty bool, skip string) (int, error) {
	backups := s.quarantinedBackups(skip)
	byID := map[string]int{}
	byEndpoint := map[string]int{}
	for i, h := range s.hosts {
		byID[h.ID] = i
		byEndpoint[duplicateKey(h.User, h.Address, h.Port)] = i
	}
	var merged []string
	added := 0
	for _, path := range backups {
		raw, err := os.ReadFile(path)
		if errors.Is(err, os.ErrNotExist) {
			// 同时打开的另一个实例刚并过并改了名。
			continue
		}
		if err != nil {
			break
		}
		payload, ok, _, uerr := s.decodeVault(raw)
		if errors.Is(uerr, vault.ErrKeyInvalid) {
			// 主密钥文件本身坏了，什么都解不开；不动备份，也不落盘（落盘会顺手重建主密钥）。
			return added, nil
		}
		if uerr != nil {
			// 主密钥暂时读不出时与主机库本身同样处理：报错且不动任何备份，留到下次打开再并。
			return added, fmt.Errorf("sshhost: unseal quarantined vault: %w", uerr)
		}
		if !ok {
			continue
		}
		added += s.mergeHostsLocked(payload.Hosts, byID, byEndpoint)
		for addr, kh := range payload.KnownHosts {
			if cur, exists := s.knownHosts[addr]; !exists || kh.AddedAt > cur.AddedAt {
				s.knownHosts[addr] = kh
			}
		}
		merged = append(merged, path)
	}
	if len(merged) == 0 && !dirty {
		return added, nil
	}
	// 并入的主机这次照常可用；没另存成或没落盘就先不改名备份，下次打开再并一遍（按 ID 去重，不会重复）。
	if s.backupBeforeRewriteLocked() != nil || s.persistLocked() != nil {
		return added, nil
	}
	for _, path := range merged {
		name := strings.Replace(filepath.Base(path), ".bad-", ".merged-", 1)
		_ = atomicfile.RenameWithRetry(path, filepath.Join(filepath.Dir(path), name))
	}
	return added, nil
}

// mergeHostsLocked 把一份备份里的主机并进当前库，返回新增的台数；byID、byEndpoint 是主机在 s.hosts 里的下标，随并入更新。
// 同一份备份里本来就并存的同端点主机照旧都保留，只在与其他来源重复时取最近改过的那份。
func (s *Store) mergeHostsLocked(hosts []Host, byID, byEndpoint map[string]int) int {
	added := 0
	touched := map[int]bool{}
	for _, h := range hosts {
		if strings.TrimSpace(h.ID) == "" {
			continue
		}
		origID := h.ID
		i, seen := byID[h.ID]
		if !seen {
			i, seen = byEndpoint[duplicateKey(h.User, h.Address, h.Port)]
			seen = seen && !touched[i]
		}
		switch {
		case !seen:
			s.hosts = append(s.hosts, h)
			i = len(s.hosts) - 1
			added++
		case !touched[i] && h.UpdatedAt > s.hosts[i].UpdatedAt:
			h.ID = s.hosts[i].ID
			h.LastConnectedAt = max(h.LastConnectedAt, s.hosts[i].LastConnectedAt)
			s.hosts[i] = h
		default:
			continue
		}
		byID[origID] = i
		touched[i] = true
	}
	for i := range touched {
		byEndpoint[duplicateKey(s.hosts[i].User, s.hosts[i].Address, s.hosts[i].Port)] = i
	}
	return added
}

// backupBeforeRewriteLocked 在合并或迁移改写当前主机库前，把盘上的当前库原样另存为 .pre-recovery-<ts>（0600 原子写）；
// 当前库不存在（刚挪旁）时无需另存。确认主机都在之后，这些备份可以删掉。
func (s *Store) backupBeforeRewriteLocked() error {
	raw, err := os.ReadFile(s.filePath)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	path := fmt.Sprintf("%s.pre-recovery-%d", s.filePath, s.nowFn().Unix())
	if _, err := os.Stat(path); err == nil {
		return nil
	}
	return atomicfile.WritePrivate(path, raw)
}

// quarantinedBackups 列出数据目录里的 .bad-<ts> 备份，按挪旁时间从新到旧；skip 那份跳过。目录读不出时这次不并。
func (s *Store) quarantinedBackups(skip string) []string {
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return nil
	}
	var backups []string
	for _, e := range entries {
		path := filepath.Join(s.dir, e.Name())
		if e.Type().IsRegular() && strings.HasPrefix(e.Name(), hostsVaultFilename+".bad-") && path != skip {
			backups = append(backups, path)
		}
	}
	slices.SortFunc(backups, func(a, b string) int {
		return cmp.Or(cmp.Compare(quarantineStamp(b), quarantineStamp(a)), strings.Compare(b, a))
	})
	return backups
}

// quarantineStamp 取 .bad-<ts>[-<rand>] 里的秒级挪旁时间；取不到时为 0，排在最后。
func quarantineStamp(path string) int64 {
	_, rest, _ := strings.Cut(filepath.Base(path), ".bad-")
	digits, _, _ := strings.Cut(rest, "-")
	n, _ := strconv.ParseInt(digits, 10, 64)
	return n
}

func (s *Store) quarantineCorruptLocked() error {
	ts := s.nowFn().Unix()
	badPath := fmt.Sprintf("%s.bad-%d", s.filePath, ts)
	// 因为同秒多次触发可能覆盖已有损坏备份，所以冲突时追加随机后缀。
	if _, err := os.Stat(badPath); err == nil {
		badPath = fmt.Sprintf("%s.bad-%d-%s", s.filePath, ts, randomShortHex())
	}
	if err := atomicfile.RenameWithRetry(s.filePath, badPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("sshhost: quarantine corrupt vault: %w", err)
	}
	s.hosts = nil
	s.knownHosts = map[string]KnownHost{}
	s.recoveredFrom = badPath
	return nil
}
