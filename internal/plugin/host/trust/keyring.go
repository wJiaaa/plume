// keyring.go 定义 Plume 正式发行版内置 Ed25519 插件签名公钥表、已知测试公钥禁入红线、
// 以及内置不可复活吊销表（按 KeyID 与公钥字节双重索引）的受控合并逻辑。
package trust

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
)

// KeyringEntry 是持久化或内嵌 JSON keyring 中的单条 Ed25519 公钥记录。
type KeyringEntry struct {
	KeyID           string   `json:"keyId"`
	PublicKeyBase64 string   `json:"publicKey"`
	AllowedIDs      []string `json:"allowedIds,omitempty"`
	AllowedPrefixes []string `json:"allowedPrefixes,omitempty"`
	Revoked         bool     `json:"revoked,omitempty"`
}

// KeyringFile 表示只读 keyring JSON 清单文件结构。
type KeyringFile struct {
	Version int            `json:"version"`
	Keys    []KeyringEntry `json:"keys"`
}

// knownInsecureTestPublicKeys 封禁私钥公开的著名测试向量公钥（RFC 8032 §7.1 Test 1 与全零种子公钥），
// 严禁其进入任何生产信任表或外部合并配置。
var knownInsecureTestPublicKeys = [][]byte{
	// RFC 8032 §7.1 Test Vector 1 (private seed 9d61b19d... publicly known)
	{
		0xd7, 0x5a, 0x98, 0x01, 0x82, 0xb1, 0x0a, 0xb7,
		0xd5, 0x4b, 0xfe, 0xd3, 0xc9, 0x64, 0x07, 0x3a,
		0x0e, 0xe1, 0x72, 0xf3, 0xda, 0xa6, 0x23, 0x25,
		0xaf, 0x02, 0x1a, 0x68, 0xf7, 0x07, 0x51, 0x1a,
	},
	// All-zero 32-byte seed public key (3b6a27bc... publicly known)
	{
		0x3b, 0x6a, 0x27, 0xbc, 0xce, 0xb6, 0xa4, 0x2d,
		0x62, 0xa3, 0xa8, 0xd0, 0x2a, 0x6f, 0x0d, 0x73,
		0x65, 0x32, 0x15, 0x77, 0x1d, 0xe2, 0x43, 0xa6,
		0x3a, 0xc0, 0x48, 0xa1, 0x8b, 0x59, 0xda, 0x29,
	},
}

// releaseKeyringEntries 保存正式发版时由离线私钥配套注入的 Plume 官方 Ed25519 公钥。
// 仓库源码默认保持为空表（fail-closed：在注入真实离线发布公钥前，不信任任何外部签名），
// 严禁硬编码 RFC 8032 或任何已知私钥的测试向量公钥。
var releaseKeyringEntries []KeyringEntry

// IsKnownInsecureTestKey 报告给定 32 字节 Ed25519 公钥是否属于禁止进入生产环境的公开测试密钥。
func IsKnownInsecureTestKey(pub []byte) bool {
	if len(pub) != ed25519.PublicKeySize {
		return false
	}
	for _, bad := range knownInsecureTestPublicKeys {
		if bytes.Equal(pub, bad) {
			return true
		}
	}
	return false
}

// ReleaseKeys 返回 Plume 官方发行版内置的只读 Ed25519 公钥表深拷贝副本。
func ReleaseKeys() []TrustedKey {
	keys, err := decodeKeyringEntries(releaseKeyringEntries)
	if err != nil {
		return nil
	}
	return keys
}

// ReleasePolicy 返回 Plume 正式发行版默认验签策略：
// 使用内置官方公钥表（未注入离线发布公钥时默认空表 fail-closed），AllowUnsignedDev 恒为 false。
func ReleasePolicy() TrustPolicy {
	return TrustPolicy{
		Keys:             ReleaseKeys(),
		AllowUnsignedDev: false,
	}
}

// ParseKeyringJSON 严格解析外部只读 keyring JSON，校验 32 字节 Ed25519 公钥并拒绝公开测试密钥。
func ParseKeyringJSON(raw []byte) ([]TrustedKey, error) {
	var file KeyringFile
	if err := json.Unmarshal(raw, &file); err != nil {
		return nil, fmt.Errorf("parse keyring json: %w", err)
	}
	if file.Version != 1 {
		return nil, fmt.Errorf("unsupported keyring version %d", file.Version)
	}
	return decodeKeyringEntries(file.Keys)
}

// MergeKeyring 将额外受信公钥与内置基线安全合并：
// 1. 内置已存在的 KeyID 绝不允许外部修改其 PublicKey 或扩大授权范围（仅允许追加吊销 Revoked=true）；
// 2. 内置已吊销的 KeyID 不可被外部复活；
// 3. 任何已被内置吊销的 32 字节公钥内容均进入公钥级黑名单，禁止换用新 KeyID 复活；
// 4. 拒绝已知公开测试向量公钥。
func MergeKeyring(base, extra []TrustedKey) []TrustedKey {
	byID := make(map[string]TrustedKey, len(base)+len(extra))
	order := make([]string, 0, len(base)+len(extra))
	revokedPubs := make(map[string]struct{})

	for _, k := range base {
		if IsKnownInsecureTestKey(k.PublicKey) {
			continue
		}
		cp := cloneTrustedKey(k)
		if cp.Revoked && len(cp.PublicKey) == ed25519.PublicKeySize {
			revokedPubs[string(cp.PublicKey)] = struct{}{}
		}
		if _, exists := byID[cp.KeyID]; !exists {
			order = append(order, cp.KeyID)
		}
		byID[cp.KeyID] = cp
	}
	for _, k := range extra {
		if len(k.PublicKey) != ed25519.PublicKeySize || IsKnownInsecureTestKey(k.PublicKey) {
			continue
		}
		cp := cloneTrustedKey(k)
		if _, pubRevoked := revokedPubs[string(cp.PublicKey)]; pubRevoked {
			// 同公钥换 KeyID 企图绕过吊销表：一律拦截。
			continue
		}
		if existing, exists := byID[cp.KeyID]; exists {
			// 对内置已存在的 KeyID，绝不允许外部替换公钥或扩大授权范围；仅允许单向收紧为 Revoked=true。
			if !existing.Revoked && cp.Revoked {
				existing.Revoked = true
				byID[cp.KeyID] = existing
				revokedPubs[string(existing.PublicKey)] = struct{}{}
			}
			continue
		}
		order = append(order, cp.KeyID)
		byID[cp.KeyID] = cp
	}
	out := make([]TrustedKey, 0, len(order))
	for _, id := range order {
		out = append(out, byID[id])
	}
	return out
}

func decodeKeyringEntries(entries []KeyringEntry) ([]TrustedKey, error) {
	out := make([]TrustedKey, 0, len(entries))
	seen := make(map[string]struct{}, len(entries))
	for _, e := range entries {
		id := strings.TrimSpace(e.KeyID)
		if id == "" {
			return nil, fmt.Errorf("keyring entry missing keyId")
		}
		if _, dup := seen[id]; dup {
			return nil, fmt.Errorf("duplicate keyring keyId %q", id)
		}
		seen[id] = struct{}{}
		pub, err := base64.StdEncoding.DecodeString(strings.TrimSpace(e.PublicKeyBase64))
		if err != nil || len(pub) != ed25519.PublicKeySize {
			return nil, fmt.Errorf("keyring keyId %q has invalid Ed25519 public key", id)
		}
		if IsKnownInsecureTestKey(pub) {
			return nil, fmt.Errorf("keyring keyId %q uses a known insecure public test vector key", id)
		}
		out = append(out, TrustedKey{
			KeyID:           id,
			PublicKey:       ed25519.PublicKey(pub),
			AllowedIDs:      append([]string(nil), e.AllowedIDs...),
			AllowedPrefixes: append([]string(nil), e.AllowedPrefixes...),
			Revoked:         e.Revoked,
		})
	}
	return out, nil
}

func cloneTrustedKey(k TrustedKey) TrustedKey {
	return TrustedKey{
		KeyID:           k.KeyID,
		PublicKey:       append(ed25519.PublicKey(nil), k.PublicKey...),
		AllowedIDs:      append([]string(nil), k.AllowedIDs...),
		AllowedPrefixes: append([]string(nil), k.AllowedPrefixes...),
		Revoked:         k.Revoked,
	}
}
