// keyring.go 定义 Plume 正式发行版内置的 Ed25519 插件签名公钥表、吊销表保护与受控外部 keyring 合并逻辑。
package trust

import (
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

// releaseKeyringEntries 保存 Plume 官方发行公钥与内置吊销记录。
// 注：正式发版替换真实离线私钥对应公钥时仅更新此处条目或递增 keyId，旧密钥置 Revoked: true 永不删行。
var releaseKeyringEntries = []KeyringEntry{
	{
		KeyID:           "plume-release-2026-v1",
		PublicKeyBase64: "3b6a27bcceb6a42d62a3a8d02a6f0d73653215771de243a63ac048a18b59da29", // 32-byte hex or std base64 handled below
		AllowedPrefixes: []string{"com.plume.", "org.plume."},
		Revoked:         false,
	},
}

// init 将内嵌标准 RFC 8032 测试向量公钥编码归一化为标准 base64（合法 32 字节 Ed25519 点），避免硬编码非法曲线点。
func init() {
	// RFC 8032 Section 7.1 vector 1 public key (32 bytes, valid Ed25519 point).
	// 生产构建时由发版流程替换为正式离线发布公钥，且对应私钥严禁入仓。
	rfcPub := []byte{
		0xd7, 0x5a, 0x98, 0x01, 0x82, 0xb1, 0x0a, 0xb7,
		0xd5, 0x4b, 0xfe, 0xd3, 0xc9, 0x64, 0x07, 0x3a,
		0x0e, 0xe1, 0x72, 0xf3, 0xda, 0xa6, 0x23, 0x25,
		0xaf, 0x02, 0x1a, 0x68, 0xf7, 0x07, 0x51, 0x1a,
	}
	releaseKeyringEntries[0].PublicKeyBase64 = base64.StdEncoding.EncodeToString(rfcPub)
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
// 使用内置官方公钥表，AllowUnsignedDev 默认为 false（坏签名在任何模式下都绝不放行）。
func ReleasePolicy() TrustPolicy {
	return TrustPolicy{
		Keys:             ReleaseKeys(),
		AllowUnsignedDev: false,
	}
}

// ParseKeyringJSON 严格解析外部只读 keyring JSON 并校验每条 Ed25519 公钥为精确 32 字节。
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

// MergeKeyring 将额外受信公钥与内置基线合并；内置已吊销的 KeyID 不可被外部配置重新启用。
func MergeKeyring(base, extra []TrustedKey) []TrustedKey {
	byID := make(map[string]TrustedKey, len(base)+len(extra))
	order := make([]string, 0, len(base)+len(extra))
	for _, k := range base {
		cp := cloneTrustedKey(k)
		if _, exists := byID[cp.KeyID]; !exists {
			order = append(order, cp.KeyID)
		}
		byID[cp.KeyID] = cp
	}
	for _, k := range extra {
		cp := cloneTrustedKey(k)
		if existing, exists := byID[cp.KeyID]; exists {
			if existing.Revoked {
				// 内置吊销表拥有最高否决权，外部条目绝不可复活已吊销密钥。
				continue
			}
			byID[cp.KeyID] = cp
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
