// legacy.go 找回 v0.3.11 存在系统凭据库里的旧主密钥，让那段时间写下的密文仍能解开，并迁回 vault.key。
//
// v0.3.11 用 mygo.Secrets 把主密钥存进系统凭据库（macOS 登录钥匙串、Windows 凭据管理器、Linux Secret Service），
// 服务名是应用标识（安装版 ai.plume.app，mygo dev 的开发版 ai.plume.app.dev），账户名见 LegacyAccount，值是 32 字节主密钥的十六进制；
// 只有 Linux 上没有 Secret Service 时才退回 vault.key。它也不迁移已有的 vault.key：全新安装的用户只有凭据库里那一把，
// 升级用户在 v0.3.11 里新填的 API Key、新加的 SSH 主机也都是用它加密的。撤回到 vault.key 之后，这些密文只有那把旧主密钥能解开。
//
// 读凭据库可能弹系统授权框（macOS 上换了签名的新版本读旧条目一定会问，Linux 上密钥环锁着时会要求解锁），所以：
//   - 启动和日常读写从不碰凭据库，只用 vault.legacy.json 里已经找回的旧主密钥；
//   - 只有用户在应用里看过说明、点了「找回」才调用 RecoverLegacyKeys 去读。读到的旧主密钥连同来源记进 vault.legacy.json
//     （0600 原子写，与 vault.key 同级保护）；读到过或确定没有的来源以后不再读，被拒绝或出错的来源留着，用户可以再点「找回」；
//   - 旧主密钥只用来解密：还没有 vault.key 时直接把它定为 vault.key（v0.3.11 全新安装的情况，密文都不用改），
//     已有 vault.key 时由调用方把解开的条目用 vault.key 重新加密写回，写回前先另存一份迁移前备份。
//
// vault.legacy.json 什么时候可以删：找回后 credentials.json 与 SSH 主机库会马上改用 vault.key 重新加密，
// 但网页搜索、MCP 等插件的密钥要等它们下次保存才会重新加密，在那之前还靠这个文件解开。
// 所以要等这些插件的设置都重新保存过才能删；提前删了，没迁过来的插件密钥就读不出，
// 而 API Key 与 SSH 主机都已迁完时设置页不会再出「找回」，只能重新填写。
package vault

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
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
)

// LegacyKeySource 是一处可能存着 v0.3.11 旧主密钥的系统凭据库条目，按应用标识区分。
type LegacyKeySource struct {
	// Name 是来源的稳定名字（应用标识），记进 vault.legacy.json 表示这个来源已经有了结果。
	Name string
	// Read 按 v0.3.11 的账户名读出旧主密钥原文（十六进制），可能阻塞到用户在系统授权框里作答。
	// 确定没有（没有这个条目，或本机没有系统凭据库）时返回 ErrLegacyKeyAbsent；
	// 用户拒绝授权、密钥环锁着或其他错误照原样返回，之后还可以再读。
	Read func(account string) ([]byte, error)
}

// ErrLegacyKeyAbsent 表示这个来源确定没有旧主密钥，再读也不会变。
var ErrLegacyKeyAbsent = errors.New("vault: no legacy master key in this source")

// errLegacyStateCorrupt 表示 vault.legacy.json 读得出、内容却不是合法的记录。
var errLegacyStateCorrupt = errors.New("vault: vault.legacy.json is corrupt")

// LegacyOutcome 是一次找回的结果。
type LegacyOutcome struct {
	// Found 是这次新找回、并已记进 vault.legacy.json 的旧主密钥把数。
	Found int
	// Held 报告找回后这个数据目录有没有可用的旧主密钥（这次或以前找回的），调用方据此决定要不要重新加载、再并一次 SSH 主机库。
	Held bool
	// ReadErr 汇总这次没读成的来源（用户拒绝授权、密钥环锁着等），这些来源之后还可以再读。
	ReadErr error
	// SaveErr 是找回记录没能读写的错误（磁盘满了、没有写入权限等）。这时这次读到的旧主密钥先不拿来解密、数据一处都不改：
	// 要是先拿来用，这次能解开、重启后又解不开，用户会以为找回了，其实没有。读到的结果留在本进程里，
	// 用户处理好再点「找回」只重试写盘，不再读凭据库。
	SaveErr error
}

// legacyStateFileName 记录已找回的旧主密钥与各来源的结果。
const legacyStateFileName = "vault.legacy.json"

type legacyFile struct {
	Keys   []string `json:"keys,omitempty"`
	Found  []string `json:"found,omitempty"`
	Absent []string `json:"absent,omitempty"`
}

var (
	legacyMu      sync.Mutex
	legacySources []LegacyKeySource
	legacyStates  map[string]*legacyState
	// recoverMu 让同一进程里的找回一次只跑一个，免得连点「找回」叠出两个系统授权框。
	recoverMu sync.Mutex
)

// legacyState 是一个数据目录已找回的旧主密钥与各来源的结果，从 vault.legacy.json 读出后在进程里缓存。
type legacyState struct {
	keys [][]byte
	// saved 是 keys 里已记进 vault.legacy.json 的把数（keys 只增不减，前 saved 把已落盘）。只拿落了盘的去解密，
	// 见 LegacyOutcome.SaveErr。
	saved  int
	found  map[string]bool
	absent map[string]bool
	// dirty 表示读到的结果还有没记进 vault.legacy.json 的：下次「找回」只重试写盘，不再读凭据库，免得用户再答一次授权框。
	dirty bool
	// loadErr 非空表示 vault.legacy.json 在、却读不出或内容不对：理清之前不覆写它，免得冲掉里面已找回的旧主密钥。
	loadErr error
}

// SetLegacyKeySources 注册进程级旧主密钥来源，找回时按顺序读；不传即关闭（无凭据库环境与测试隔离）。
func SetLegacyKeySources(srcs ...LegacyKeySource) {
	legacyMu.Lock()
	defer legacyMu.Unlock()
	legacySources = slices.Clone(srcs)
	legacyStates = nil
}

// LegacyAccount 返回 v0.3.11 在系统凭据库里存这个数据目录主密钥用的账户名，算法与当时的 vault.AccountKey 一致。
func LegacyAccount(dataDir string) string {
	sum := sha256.Sum256([]byte(cleanDataDir(dataDir)))
	return "vault-master-key:" + hex.EncodeToString(sum[:8])
}

func cleanDataDir(dataDir string) string {
	return filepath.Clean(strings.TrimSpace(dataDir))
}

// LegacyRecoverable 报告再点「找回」还有没有用：有来源既没读到过旧主密钥、也没确定没有，或者读到的还没能记下来。
// 只看记录，不碰凭据库。
func LegacyRecoverable(dataDir string) bool {
	legacyMu.Lock()
	defer legacyMu.Unlock()
	st := legacyStateLocked(cleanDataDir(dataDir))
	if st.dirty {
		return true
	}
	for _, src := range legacySources {
		if src.Read != nil && !st.found[src.Name] && !st.absent[src.Name] {
			return true
		}
	}
	return false
}

// RecoverLegacyKeys 读还没有结果的来源，把找回的旧主密钥记进 vault.legacy.json，之后的读取就能用它解开 v0.3.11 的密文。
// 只应在用户点「找回」后调用，而且要放在后台 goroutine：读凭据库可能弹系统授权框并一直等用户作答。
func RecoverLegacyKeys(dataDir string) LegacyOutcome {
	recoverMu.Lock()
	defer recoverMu.Unlock()
	dir := cleanDataDir(dataDir)

	legacyMu.Lock()
	st, err := settleLegacyStateLocked(dir)
	if err != nil {
		// 找回记录读不出时不去读凭据库：读到了也记不下来，白让用户答一次授权框。
		held := st.saved > 0
		legacyMu.Unlock()
		return LegacyOutcome{Held: held, SaveErr: err}
	}
	var todo []LegacyKeySource
	for _, src := range legacySources {
		if src.Read != nil && !st.found[src.Name] && !st.absent[src.Name] {
			todo = append(todo, src)
		}
	}
	legacyMu.Unlock()

	type result struct {
		name string
		key  []byte // nil 表示确定没有
	}
	var results []result
	var errs []error
	account := LegacyAccount(dir)
	// 读凭据库时不持锁：等用户在授权框里作答期间，解密照常能用已经记下的旧主密钥。
	for _, src := range todo {
		raw, err := src.Read(account)
		switch {
		case err == nil:
			// 条目在、内容却不是 32 字节十六进制：不是 v0.3.11 写的主密钥，按没有处理。
			results = append(results, result{name: src.Name, key: decodeLegacyKey(raw)})
		case errors.Is(err, ErrLegacyKeyAbsent):
			results = append(results, result{name: src.Name})
		default:
			errs = append(errs, fmt.Errorf("%s: %w", src.Name, err))
		}
	}

	out := LegacyOutcome{ReadErr: errors.Join(errs...)}
	legacyMu.Lock()
	defer legacyMu.Unlock()
	st = legacyStateLocked(dir)
	for _, r := range results {
		if r.key == nil {
			st.absent[r.name] = true
		} else {
			st.add(r.key)
			st.found[r.name] = true
		}
		st.dirty = true
	}
	if st.dirty {
		if err := st.persist(dir); err != nil {
			out.SaveErr = err
		} else {
			out.Found = len(st.keys) - st.saved
			st.saved = len(st.keys)
			st.dirty = false
		}
	}
	out.Held = st.saved > 0
	return out
}

// settleLegacyStateLocked 在找回前理清 vault.legacy.json：上次读不出就重读一次（用户可能已修好权限）；
// 内容坏了就把它原样改名另存为 vault.legacy.json.broken-<纳秒>、从空记录重新开始，坏文件留给人工排查、不删；
// 还是读不出就返回错误。
func settleLegacyStateLocked(dir string) (*legacyState, error) {
	if st := legacyStateLocked(dir); st.loadErr == nil {
		return st, nil
	}
	delete(legacyStates, dir)
	st := legacyStateLocked(dir)
	if st.loadErr == nil {
		return st, nil
	}
	if !errors.Is(st.loadErr, errLegacyStateCorrupt) {
		return st, st.loadErr
	}
	path := filepath.Join(dir, legacyStateFileName)
	aside := fmt.Sprintf("%s.broken-%d", path, time.Now().UnixNano())
	if err := atomicfile.RenameWithRetry(path, aside); err != nil && !errors.Is(err, os.ErrNotExist) {
		return st, err
	}
	fresh := newLegacyState()
	legacyStates[dir] = fresh
	return fresh, nil
}

// legacyKeys 返回这个数据目录已找回的旧主密钥，只读 vault.legacy.json，从不碰凭据库。
func legacyKeys(dataDir string) [][]byte {
	legacyMu.Lock()
	defer legacyMu.Unlock()
	st := legacyStateLocked(cleanDataDir(dataDir))
	out := make([][]byte, st.saved)
	for i, k := range st.keys[:st.saved] {
		out[i] = bytes.Clone(k)
	}
	return out
}

func legacyStateLocked(dir string) *legacyState {
	if legacyStates == nil {
		legacyStates = map[string]*legacyState{}
	}
	if st := legacyStates[dir]; st != nil {
		return st
	}
	st := newLegacyState()
	legacyStates[dir] = st
	raw, err := os.ReadFile(filepath.Join(dir, legacyStateFileName))
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			st.loadErr = err
		}
		return st
	}
	var doc legacyFile
	if err := json.Unmarshal(raw, &doc); err != nil {
		st.loadErr = fmt.Errorf("%w: %v", errLegacyStateCorrupt, err)
		return st
	}
	for _, h := range doc.Keys {
		key := decodeLegacyKey([]byte(h))
		if key == nil {
			// 记录里的主密钥不是 32 字节十六进制，是文件被改坏了：按坏文件处理，免得把来源记成「已找回」、手里却没有能用的主密钥。
			st.loadErr = fmt.Errorf("%w: bad key entry", errLegacyStateCorrupt)
			return st
		}
		st.add(key)
	}
	for _, name := range doc.Found {
		st.found[name] = true
	}
	for _, name := range doc.Absent {
		st.absent[name] = true
	}
	st.saved = len(st.keys)
	return st
}

func newLegacyState() *legacyState {
	return &legacyState{found: map[string]bool{}, absent: map[string]bool{}}
}

// add 记下一把旧主密钥，已有同样的就不重复记。
func (st *legacyState) add(key []byte) {
	for _, k := range st.keys {
		if bytes.Equal(k, key) {
			return
		}
	}
	st.keys = append(st.keys, bytes.Clone(key))
}

func (st *legacyState) persist(dir string) error {
	if st.loadErr != nil {
		return st.loadErr
	}
	doc := legacyFile{Found: sortedNames(st.found), Absent: sortedNames(st.absent)}
	for _, k := range st.keys {
		doc.Keys = append(doc.Keys, hex.EncodeToString(k))
	}
	raw, err := json.Marshal(doc)
	if err != nil {
		return err
	}
	return atomicfile.WritePrivate(filepath.Join(dir, legacyStateFileName), raw)
}

func sortedNames(set map[string]bool) []string {
	var names []string
	for name := range set {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

// decodeLegacyKey 按 v0.3.11 的存法解出 32 字节主密钥（十六进制，允许首尾空白）；格式不对返回 nil。
func decodeLegacyKey(raw []byte) []byte {
	decoded, err := hex.DecodeString(strings.TrimSpace(string(raw)))
	if err != nil || len(decoded) != KeyBytes {
		return nil
	}
	return decoded
}

// openProvider 依次用主密钥和已找回的旧主密钥解供应商密文体；stale 为真表示是旧主密钥解开的，调用方应用主密钥重新加密写回。
func (v *Vault) openProvider(body string) (plain string, ok, stale bool, err error) {
	key, err := v.loadKey(false)
	if err != nil {
		return "", false, false, err
	}
	if key != nil {
		if plain, ok := unsealEncoded(key, body); ok {
			return plain, true, false, nil
		}
	}
	for _, legacy := range legacyKeys(v.dir) {
		if plain, ok := unsealEncoded(legacy, body); ok {
			return plain, true, v.settleLegacy(key != nil, legacy), nil
		}
	}
	return "", false, false, nil
}

// settleLegacy 在旧主密钥确实解开了数据后收尾：还没有 vault.key 就把它定为 vault.key（v0.3.11 全新安装的情况）；
// 返回解开的密文是否仍需用主密钥重新加密。
func (v *Vault) settleLegacy(hasMain bool, legacy []byte) bool {
	if hasMain {
		return true
	}
	adopted, err := v.adoptKey(legacy)
	return err != nil || !bytes.Equal(adopted, legacy)
}

// adoptKey 在还没有 vault.key 时把 key 发布为主密钥；本实例或并发进程已有主密钥时返回已有的那把。
func (v *Vault) adoptKey(key []byte) ([]byte, error) {
	v.keyMu.Lock()
	defer v.keyMu.Unlock()
	if len(v.cachedKey) == KeyBytes {
		return bytes.Clone(v.cachedKey), nil
	}
	if v.backend != nil {
		return nil, errors.New("vault: key backend manages the master key")
	}
	if err := os.MkdirAll(v.dir, 0o700); err != nil {
		return nil, fmt.Errorf("%w: mkdir %s: %v", ErrKeyUnreadable, v.dir, err)
	}
	published, err := publishKeyFile(v.keyFile, key)
	if err != nil {
		return nil, err
	}
	v.cachedKey = bytes.Clone(published)
	return published, nil
}
