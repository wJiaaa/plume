// legacy.go 找回 v0.3.11 存在系统钥匙串里的旧主密钥，让那段时间写下的密文仍能解开，并迁回 vault.key。
//
// v0.3.11 把主密钥改存到系统钥匙串，而且不写 vault.key：全新安装的用户只有钥匙串里那一把；
// 升级用户在 v0.3.11 里新填的 API Key、新加的 SSH 主机也都是用它加密的（当时解不开的旧 Key 还会在保存时被删掉）。
// 撤回到 vault.key 之后，这些密文只有那把旧主密钥能解开，所以：
//   - 只在真遇到用 vault.key 解不开（或还没有 vault.key）的密文时才去问钥匙串；
//   - 每个来源对每个数据目录只问一次，问到的旧主密钥连同「问过了」一起记进 vault.legacy.json
//     （0600，与 vault.key 同级保护）。因为安装版是 ad-hoc 签名，每个新版本读旧条目都会弹系统授权框，
//     用户允许一次就该永久找回，拒绝了也不该每次启动再弹；
//   - 还没有 vault.key 时直接把旧主密钥定为 vault.key（v0.3.11 全新安装的情况），之后一切照常；
//   - 已有 vault.key 时用旧主密钥解开，由调用方用 vault.key 重新加密写回。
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

	"plume/internal/infra/storage/atomicfile"
)

// LegacyKeySource 是一处可能存着 v0.3.11 旧主密钥的地方（如某个应用标识下的系统钥匙串）。
type LegacyKeySource struct {
	// Name 是来源的稳定名字，记进 vault.legacy.json 表示这个来源对该数据目录已经问过。
	Name string
	// Read 按 v0.3.11 的账户名读出旧主密钥原文（十六进制）；没有、被用户拒绝或出错时返回 nil。
	Read func(account string) []byte
}

// legacyStateFileName 记录已找回的旧主密钥与已问过的来源。
const legacyStateFileName = "vault.legacy.json"

type legacyFile struct {
	Keys  []string `json:"keys,omitempty"`
	Asked []string `json:"asked,omitempty"`
}

var (
	legacyMu      sync.Mutex
	legacySources []LegacyKeySource
	legacyStates  map[string]*legacyState
)

// legacyState 是一个数据目录在本进程里已拿到的旧主密钥与已问过的来源。
type legacyState struct {
	keys  [][]byte
	asked map[string]bool
	// broken 表示 vault.legacy.json 存在却读不出或格式不对：只在内存里用，不覆写它，免得冲掉里面的旧主密钥。
	broken bool
}

// SetLegacyKeySources 注册进程级旧主密钥来源，按顺序尝试；不传即关闭（无钥匙串环境与测试隔离）。
func SetLegacyKeySources(srcs ...LegacyKeySource) {
	legacyMu.Lock()
	defer legacyMu.Unlock()
	legacySources = slices.Clone(srcs)
	legacyStates = nil
}

// LegacyAccount 返回 v0.3.11 在系统钥匙串里存这个数据目录主密钥用的账户名，算法与当时一致。
func LegacyAccount(dataDir string) string {
	sum := sha256.Sum256([]byte(cleanDataDir(dataDir)))
	return "vault-master-key:" + hex.EncodeToString(sum[:8])
}

func cleanDataDir(dataDir string) string {
	return filepath.Clean(strings.TrimSpace(dataDir))
}

// legacyCandidate 返回这个数据目录的第 i 把旧主密钥候选：先取 vault.legacy.json 里记下的，不够再按顺序问还没问过的来源；没有更多时返回 nil。
func legacyCandidate(dataDir string, i int) []byte {
	legacyMu.Lock()
	defer legacyMu.Unlock()
	dir := cleanDataDir(dataDir)
	st := legacyStateLocked(dir)
	for _, src := range legacySources {
		if len(st.keys) > i {
			break
		}
		if src.Read == nil || st.asked[src.Name] {
			continue
		}
		st.asked[src.Name] = true
		if key := decodeLegacyKey(src.Read(LegacyAccount(dir))); key != nil {
			st.add(key)
		}
		// 问一次就落盘：问钥匙串可能弹授权框，崩溃重启也不该再弹。写失败只是下次启动再问一次。
		st.persist(dir)
	}
	if i < len(st.keys) {
		return bytes.Clone(st.keys[i])
	}
	return nil
}

func legacyStateLocked(dir string) *legacyState {
	if legacyStates == nil {
		legacyStates = map[string]*legacyState{}
	}
	if st := legacyStates[dir]; st != nil {
		return st
	}
	st := &legacyState{asked: map[string]bool{}}
	legacyStates[dir] = st
	raw, err := os.ReadFile(filepath.Join(dir, legacyStateFileName))
	if err != nil {
		st.broken = !errors.Is(err, os.ErrNotExist)
		return st
	}
	var doc legacyFile
	if json.Unmarshal(raw, &doc) != nil {
		st.broken = true
		return st
	}
	for _, h := range doc.Keys {
		if key := decodeLegacyKey([]byte(h)); key != nil {
			st.add(key)
		}
	}
	for _, name := range doc.Asked {
		st.asked[name] = true
	}
	return st
}

func (st *legacyState) add(key []byte) {
	for _, k := range st.keys {
		if bytes.Equal(k, key) {
			return
		}
	}
	st.keys = append(st.keys, bytes.Clone(key))
}

func (st *legacyState) persist(dir string) {
	if st.broken {
		return
	}
	var doc legacyFile
	for _, k := range st.keys {
		doc.Keys = append(doc.Keys, hex.EncodeToString(k))
	}
	for name := range st.asked {
		doc.Asked = append(doc.Asked, name)
	}
	slices.Sort(doc.Asked)
	raw, err := json.Marshal(doc)
	if err != nil {
		return
	}
	_ = atomicfile.WritePrivate(filepath.Join(dir, legacyStateFileName), raw)
}

// decodeLegacyKey 按 v0.3.11 的存法解出 32 字节主密钥（十六进制，允许首尾空白）；格式不对返回 nil。
func decodeLegacyKey(raw []byte) []byte {
	decoded, err := hex.DecodeString(strings.TrimSpace(string(raw)))
	if err != nil || len(decoded) != KeyBytes {
		return nil
	}
	return decoded
}

// openProvider 依次用主密钥和旧主密钥解供应商密文体；stale 为真表示是旧主密钥解开的，调用方应用主密钥重新加密写回。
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
	for i := 0; ; i++ {
		legacy := legacyCandidate(v.dir, i)
		if legacy == nil {
			return "", false, false, nil
		}
		if plain, ok := unsealEncoded(legacy, body); ok {
			return plain, true, v.settleLegacy(key != nil, legacy), nil
		}
	}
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
