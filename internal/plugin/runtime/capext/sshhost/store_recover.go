// store_recover.go 负责 SSH 主机库的加载与找回：解不开的库改名 .bad-<ts> 挪旁，能解开的挪旁备份把当前库没有的主机并回来。
//
// 因为 v0.3.11 把主密钥换到了系统凭据库，升级用户完好的主机库被当成损坏挪旁成 .bad 备份，之后新加的主机又用凭据库主密钥写进了新库。
// 打开时 vault.key 能解开的备份马上并回来；v0.3.11 写的那份要等用户在应用里点「找回」、拿回旧主密钥后（见 vault/legacy.go），
// 由 RetryRecovery 再并一次。凡是能解开的备份都是被误挪的，要把其中当前库没有的主机并回来，而不是挑一份整库换回：
// 那样总会丢掉另一边的主机。并过的备份改名 .merged-<ts>，不再参与合并，用户之后删掉的主机也不会被并回来；
// 改写当前库前先另存一份 .pre-recovery-<ts>；合并中途出错或没能落盘时撤回内存里的合并，盘上新旧两份都在，下次再并。
package sshhost

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"plume/internal/infra/storage/atomicfile"
	"plume/internal/infra/storage/vault"
)

// ErrMergeNotSaved 表示能并的备份都并好了，却没能另存当前库或落盘：内存里的合并已撤回，备份原样留着，下次打开或再点「找回」时重并。
var ErrMergeNotSaved = errors.New("sshhost: merged hosts not saved")

// errBackupUnreadable 表示有份挪旁备份一时读不出（比如没有读取权限）：并到它为止，更旧的留到下次接着按原顺序并。
var errBackupUnreadable = errors.New("sshhost: quarantined vault unreadable")

// MergeResult 是一次从挪旁备份并回主机的结果，台数都按合并前的当前库算，同一台主机被几份备份改过也只算一次。
type MergeResult struct {
	// Added 是新加回来的主机台数，Updated 是改用备份里较新版本的已有主机台数。
	Added, Updated int
	// Libraries 是这次并好的备份份数：里面的主机当前库都有、而且不比当前新时，Added 与 Updated 都是 0。
	Libraries int
}

func (s *Store) load() error {
	dirty := false
	raw, err := os.ReadFile(s.filePath)
	switch {
	case err == nil:
		payload, ok, stale, uerr := s.decodeVault(raw)
		if uerr != nil {
			// 因为 vault.ErrKeyUnreadable 可能是临时权限或锁占故障，不能贸然挪旁旧库，仅在密钥长度非法时隔离重开。
			if errors.Is(uerr, vault.ErrKeyInvalid) {
				s.keyDamaged = true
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
	res, err := s.mergeQuarantinedLocked(dirty, s.recoveredFrom)
	s.merged.Added += res.Added
	s.merged.Updated += res.Updated
	s.merged.Libraries += res.Libraries
	if errors.Is(err, ErrMergeNotSaved) || errors.Is(err, errBackupUnreadable) {
		// 合并没能落盘、备份一时读不出都不影响打开：先用当前库，备份留着；记下来让设置页留「找回」，用户处理好后不用重启就能再并。
		s.retryPending = true
		return nil
	}
	return err
}

// RetryRecovery 在用户找回 v0.3.11 的旧主密钥后，把还没并回来的挪旁主机库（含本次启动刚挪旁的那份）再并一次。
// 刚挪旁的那份并回来后，不再提示「主机库解不开」。没能落盘时返回 ErrMergeNotSaved，内存与盘上都保持原样，备份留着下次再并；
// 备份一时读不出时并到它为止、返回错误，之前的照常落盘。
func (s *Store) RetryRecovery() (MergeResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	res, err := s.mergeQuarantinedLocked(false, "")
	s.retryPending = err != nil
	if s.recoveredFrom != "" {
		if _, statErr := os.Stat(s.recoveredFrom); errors.Is(statErr, os.ErrNotExist) || s.mergedAside[s.recoveredFrom] {
			s.recoveredFrom = ""
		}
	}
	return res, err
}

// RecoveryPending 返回打开主机库或上次再并时有没有备份并好了却没能落盘、或一时读不出：这时值得让用户处理好磁盘或权限后再点「找回」。
func (s *Store) RecoveryPending() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.retryPending
}

// LockedBackups 返回数据目录里还没并回来的挪旁主机库份数（.bad-*，含本次启动刚挪旁的那份）；只数文件，不解密、不碰凭据库。
func (s *Store) LockedBackups() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.quarantinedBackups(""))
}

// TakeMergedHosts 返回打开主机库时从挪旁备份并回来、还没提示过的结果并清零，供应用只提示一次。
func (s *Store) TakeMergedHosts() MergeResult {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := s.merged
	s.merged = MergeResult{}
	return n
}

// KeyDamaged 返回最近一次解密时是否发现主密钥文件 vault.key 本身坏了：这时旧主密钥也帮不上忙（解开了也写不回去），
// 设置页不该再说点「找回」能找回 SSH 主机库。换好主密钥文件后再并一次、解得开就清掉。
func (s *Store) KeyDamaged() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.keyDamaged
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

// mergeQuarantinedLocked 按挪旁时间从新到旧，把能解开的 .bad-<ts> 备份里的主机与指纹并回来。skip 是已知解不开、这次不必再试的那份。
// 主机怎么算同一台见 mergeHostsLocked；指纹以较晚信任的为准。因为 v0.3.11 写的库要等用户找回旧主密钥才解得开，
// 会晚于更旧的备份并入，按并入先后取舍会让旧版本盖住用户后来的改动，所以一律以最近改过的为准。
// 有并入或库是旧主密钥解开的（dirty）就先另存当前库、再用主密钥落盘，落盘成功后才把并过的备份改名 .merged-<ts>。
// 解不开的备份（真损坏，或用还没找回的旧主密钥写的）原样留着。备份一时读不出就停在那里、返回 errBackupUnreadable，不跳过它去并更旧的，
// 之前并好的照常落盘，更旧的留到下次接着按原顺序并；目录读不出时这次不并。主密钥读不出或没能落盘时撤回内存里的合并，
// 免得没落盘的主机被之后的保存顺手写进去、备份却没改名，用户删掉的主机下次又被并回来。
func (s *Store) mergeQuarantinedLocked(dirty bool, skip string) (MergeResult, error) {
	backups := s.quarantinedBackups(skip)
	if len(backups) == 0 && !dirty {
		return MergeResult{}, nil
	}
	savedHosts, savedKnown := slices.Clone(s.hosts), maps.Clone(s.knownHosts)
	rollback := func() { s.hosts, s.knownHosts = savedHosts, savedKnown }
	ids := make(map[string]int, len(s.hosts))
	for i, h := range s.hosts {
		ids[h.ID] = i
	}
	origLen, changed := len(s.hosts), map[int]bool{}
	var merged []string
	var readErr error
	for _, path := range backups {
		raw, err := os.ReadFile(path)
		if errors.Is(err, os.ErrNotExist) {
			// 同时打开的另一个实例刚并过并改了名。
			continue
		}
		if err != nil {
			readErr = fmt.Errorf("%w: %w", errBackupUnreadable, err)
			break
		}
		payload, ok, _, uerr := s.decodeVault(raw)
		if errors.Is(uerr, vault.ErrKeyInvalid) {
			// 主密钥文件本身坏了，什么都解不开；不动备份，也不落盘（落盘会顺手重建主密钥）。
			s.keyDamaged = true
			rollback()
			return MergeResult{}, nil
		}
		if uerr != nil {
			// 主密钥暂时读不出时与主机库本身同样处理：报错且不动任何备份，留到下次打开再并。
			rollback()
			return MergeResult{}, fmt.Errorf("sshhost: unseal quarantined vault: %w", uerr)
		}
		s.keyDamaged = false
		if !ok {
			continue
		}
		s.mergeHostsLocked(payload.Hosts, ids, changed)
		s.mergeKnownHostsLocked(payload.KnownHosts)
		merged = append(merged, path)
	}
	res := MergeResult{Added: len(s.hosts) - origLen, Libraries: len(merged)}
	for i := range changed {
		if i < origLen {
			res.Updated++
		}
	}
	if len(merged) == 0 && !dirty {
		return res, readErr
	}
	if err := s.backupBeforeRewriteLocked(); err != nil {
		rollback()
		return MergeResult{}, fmt.Errorf("%w: back up current vault: %w", ErrMergeNotSaved, err)
	}
	if err := s.persistLocked(); err != nil {
		rollback()
		return MergeResult{}, fmt.Errorf("%w: %w", ErrMergeNotSaved, err)
	}
	for _, path := range merged {
		if markMerged(path) != nil {
			// 主机已经落盘，只是备份没改成名（Windows 上可能被杀毒软件短暂占用）：本进程记下不再重并，免得用户之后删掉的主机又被并回来。
			if s.mergedAside == nil {
				s.mergedAside = map[string]bool{}
			}
			s.mergedAside[path] = true
		}
	}
	return res, readErr
}

// mergeHostsLocked 把一份备份里的主机并进当前库，改用了备份里较新版本的主机下标记进 changed；
// ids 是主机 ID 在 s.hosts 里的下标（含之前几份备份并进来的 ID），随并入更新。
// 先按 ID 配对，剩下的再按端点配对（见 mergeKey）：当前库里同端点有几台就逐一配几台，配不上的作为新主机加进来，
// 所以同一份备份里本来就并存的同端点主机照旧都保留。同 ID 或同端点算同一台，是因为用户在主机消失后多半照原样重新建过；
// 配上的以最近改过的那份为准、沿用已有的 ID，打开中的会话不受影响。
// 按 ID 配对时先配当前库里真有这个 ID 的，再配之前几份备份借端点配上的 ID：反过来的话，借来的 ID 可能先占住那台主机，
// 真正同 ID 的那台只好当新主机加进来，当前库里就会出现两台同 ID 的主机。
// 结果不随两边的排列顺序变：备份里的主机按改动时间从新到旧去配；同端点当前库有几台空位时，先配其中最旧的那台，
// 也就是备份里最新的几台逐一换掉当前库里最旧的几台、较新的那份胜出，多出来的备份主机照旧加进来；
// 反过来先配最新的空位，比它旧、却比别的空位新的备份版本就会被丢掉。
func (s *Store) mergeHostsLocked(hosts []Host, ids map[string]int, changed map[int]bool) {
	own := make(map[string]int, len(s.hosts))
	for i, h := range s.hosts {
		own[h.ID] = i
	}
	paired := make(map[int]bool, len(hosts))
	pair := func(i int, h Host) {
		paired[i] = true
		ids[h.ID] = i
		cur := &s.hosts[i]
		if h.UpdatedAt <= cur.UpdatedAt {
			cur.LastConnectedAt = max(cur.LastConnectedAt, h.LastConnectedAt)
			return
		}
		h.ID = cur.ID
		h.LastConnectedAt = max(h.LastConnectedAt, cur.LastConnectedAt)
		*cur = h
		changed[i] = true
	}
	hosts = slices.Clone(hosts)
	slices.SortStableFunc(hosts, func(a, b Host) int {
		return cmp.Or(cmp.Compare(b.UpdatedAt, a.UpdatedAt), strings.Compare(a.ID, b.ID))
	})
	var borrowed, rest []Host
	for _, h := range hosts {
		if strings.TrimSpace(h.ID) == "" {
			continue
		}
		if i, ok := own[h.ID]; ok && !paired[i] {
			pair(i, h)
			continue
		}
		borrowed = append(borrowed, h)
	}
	for _, h := range borrowed {
		if i, ok := ids[h.ID]; ok && !paired[i] {
			pair(i, h)
			continue
		}
		rest = append(rest, h)
	}
	free := map[string][]int{}
	for i := range s.hosts {
		if !paired[i] {
			k := mergeKey(s.hosts[i])
			free[k] = append(free[k], i)
		}
	}
	for _, slots := range free {
		slices.SortStableFunc(slots, func(x, y int) int {
			return cmp.Or(cmp.Compare(s.hosts[x].UpdatedAt, s.hosts[y].UpdatedAt), strings.Compare(s.hosts[x].ID, s.hosts[y].ID))
		})
	}
	for _, h := range rest {
		k := mergeKey(h)
		if slots := free[k]; len(slots) > 0 {
			free[k] = slots[1:]
			pair(slots[0], h)
			continue
		}
		if _, taken := own[h.ID]; taken {
			// 只有备份本身就有重复 ID 才会走到这里：换个新 ID 把这台留下，当前库里不出现两台同 ID 的主机。
			h.ID = "host-" + randomShortHex()
		}
		s.hosts = append(s.hosts, h)
		paired[len(s.hosts)-1] = true
		own[h.ID] = len(s.hosts) - 1
		ids[h.ID] = len(s.hosts) - 1
	}
}

// mergeKey 是合并时认「同一台主机」的端点键：user@host:port 再加跳板机，因为不同跳板机后面的同一个内网地址是不同的主机。
func mergeKey(h Host) string {
	return duplicateKey(h.User, h.Address, h.Port) + "|" + strings.ToLower(strings.TrimSpace(h.ProxyJump))
}

// mergeKnownHostsLocked 并入备份里的已信任指纹：键名与 TrustHostKey 一样去空白、转小写，同一地址以较晚信任的为准。
// 当前库里旧版本留下的没转小写的键也一并归到小写键下：查询时先查小写键，大小写两条并存时可能先查到较旧的那条。
func (s *Store) mergeKnownHostsLocked(known map[string]KnownHost) {
	merged := make(map[string]KnownHost, len(s.knownHosts)+len(known))
	put := func(addr string, kh KnownHost) {
		key := strings.ToLower(strings.TrimSpace(addr))
		if key == "" {
			return
		}
		if cur, ok := merged[key]; ok && kh.AddedAt <= cur.AddedAt {
			return
		}
		kh.Addr = key
		merged[key] = kh
	}
	for addr, kh := range s.knownHosts {
		put(addr, kh)
	}
	for addr, kh := range known {
		put(addr, kh)
	}
	s.knownHosts = merged
}

// markMerged 把并过的备份改名 .merged-<ts>；同名文件已在时追加随机后缀，不覆盖它。
func markMerged(path string) error {
	dst := filepath.Join(filepath.Dir(path), strings.Replace(filepath.Base(path), ".bad-", ".merged-", 1))
	if _, err := os.Lstat(dst); err == nil {
		dst += "-" + randomShortHex()
	}
	return atomicfile.RenameWithRetry(path, dst)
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

// quarantinedBackups 列出数据目录里的 .bad-<ts> 备份，按挪旁时间从新到旧；skip 那份与本进程已并过却没改成名的跳过。目录读不出时这次不并。
func (s *Store) quarantinedBackups(skip string) []string {
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return nil
	}
	var backups []string
	for _, e := range entries {
		path := filepath.Join(s.dir, e.Name())
		if e.Type().IsRegular() && strings.HasPrefix(e.Name(), hostsVaultFilename+".bad-") && path != skip && !s.mergedAside[path] {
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
