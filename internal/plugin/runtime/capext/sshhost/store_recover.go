// store_recover.go 负责 SSH 主机库的加载与找回：解不开的库改名 .bad-<ts> 挪旁，能解开的挪旁备份把当前库没有的主机并回来。
//
// 因为 v0.3.11 把主密钥换到了系统钥匙串，升级用户完好的主机库被当成损坏挪旁成 .bad 备份，之后新加的主机又用钥匙串主密钥写进了新库；
// 现在两把主密钥都能解开（见 vault/legacy.go），所以凡是能解开的备份都是被误挪的，要把其中当前库没有的主机并回来，
// 而不是挑一份整库换回：那样总会丢掉另一边的主机。并过的备份改名 .merged-<ts>，不再参与合并，用户之后删掉的主机也不会被并回来。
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
	return s.mergeQuarantinedLocked(dirty)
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

// mergeQuarantinedLocked 按挪旁时间从新到旧，把能解开的 .bad-<ts> 备份里当前库没有的主机与指纹并回来：
// 同 ID 或同 user@host:port 算已有（用户在主机消失后多半重新建过），当前库优先，新备份优先于旧备份。
// 有并入或库是旧主密钥解开的（dirty）就用主密钥落盘，落盘成功后才把并过的备份改名 .merged-<ts>。
// 解不开的备份（真损坏或用拿不到的密钥写的）原样留着。备份或目录一时读不出就停在那里，不跳过它去并更旧的（否则较新的改动会被旧版本占位），
// 也不让整个主机库打不开，留到下次打开接着并。
func (s *Store) mergeQuarantinedLocked(dirty bool) error {
	backups := s.quarantinedBackups()
	ids := map[string]bool{}
	endpoints := map[string]bool{}
	for _, h := range s.hosts {
		ids[h.ID] = true
		endpoints[duplicateKey(h.User, h.Address, h.Port)] = true
	}
	var merged []string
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
			return nil
		}
		if uerr != nil {
			// 主密钥暂时读不出时与主机库本身同样处理：报错且不动任何备份，留到下次打开再并。
			return fmt.Errorf("sshhost: unseal quarantined vault: %w", uerr)
		}
		if !ok {
			continue
		}
		var added []string
		for _, h := range payload.Hosts {
			key := duplicateKey(h.User, h.Address, h.Port)
			if strings.TrimSpace(h.ID) == "" || ids[h.ID] || endpoints[key] {
				continue
			}
			s.hosts = append(s.hosts, h)
			ids[h.ID] = true
			added = append(added, key)
		}
		// 同一份备份里本来就并存的同端点主机照旧保留，只拦其他来源的重复。
		for _, key := range added {
			endpoints[key] = true
		}
		for addr, kh := range payload.KnownHosts {
			if _, exists := s.knownHosts[addr]; !exists {
				s.knownHosts[addr] = kh
			}
		}
		merged = append(merged, path)
	}
	if len(merged) == 0 && !dirty {
		return nil
	}
	if err := s.persistLocked(); err != nil {
		// 并入的主机这次照常可用；没落盘就先不改名备份，下次打开再并一遍（按 ID 去重，不会重复）。
		return nil
	}
	for _, path := range merged {
		name := strings.Replace(filepath.Base(path), ".bad-", ".merged-", 1)
		_ = atomicfile.RenameWithRetry(path, filepath.Join(filepath.Dir(path), name))
	}
	return nil
}

// quarantinedBackups 列出数据目录里的 .bad-<ts> 备份，按挪旁时间从新到旧；本次刚挪旁的那份已知解不开，跳过。目录读不出时这次不并。
func (s *Store) quarantinedBackups() []string {
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return nil
	}
	var backups []string
	for _, e := range entries {
		path := filepath.Join(s.dir, e.Name())
		if e.Type().IsRegular() && strings.HasPrefix(e.Name(), hostsVaultFilename+".bad-") && path != s.recoveredFrom {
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
