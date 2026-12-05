package trust

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"unicode/utf8"

	"github.com/wJiaaa/plume/pkg/pluginapi"
)

const (
	// MaxSignatureBytes 是 manifest.sig 的最大字节数（1 KiB）。
	MaxSignatureBytes = 1024
	// SignatureDomainPrefix 是 Ed25519 签名域分离前缀（含末尾 NUL 字节）。
	SignatureDomainPrefix = "plume.plugin.manifest.v1\x00"
	// DevAllowUnsignedEnv 仅在 plumeplugindev 构建标签下生效的开发未签环境变量名。
	DevAllowUnsignedEnv = "PLUME_ALLOW_UNSIGNED_PLUGINS"
)

// SignatureFile 对应磁盘上的 manifest.sig 结构。
type SignatureFile struct {
	Alg   string `json:"alg"`
	KeyID string `json:"keyId"`
	Sig   string `json:"sig"`
}

// TrustedKey 描述宿主独立受信公钥表中的单条发布方密钥与授权边界。
type TrustedKey struct {
	KeyID           string
	PublicKey       ed25519.PublicKey
	AllowedIDs      []string
	AllowedPrefixes []string
	Revoked         bool
}

func (k TrustedKey) allowsPluginID(id string) bool {
	for _, exact := range k.AllowedIDs {
		if exact != "" && exact == id {
			return true
		}
	}
	for _, prefix := range k.AllowedPrefixes {
		if prefix == "" {
			continue
		}
		if strings.HasSuffix(prefix, ".") {
			if strings.HasPrefix(id, prefix) {
				return true
			}
			continue
		}
		// 未带尾点的前缀必须按命名空间段精确边界匹配，防止 com.acme 越权匹配 com.acmeevil.plugin。
		if id == prefix || strings.HasPrefix(id, prefix+".") {
			return true
		}
	}
	return false
}

// TrustPolicy 描述宿主验签策略。空 Keys 在常规构建下一律拒绝。
type TrustPolicy struct {
	Keys             []TrustedKey
	AllowUnsignedDev bool
}

// VerifiedManifest 是通过清单解析与签名信任校验的不可变结果。
type VerifiedManifest struct {
	Manifest       pluginapi.Manifest
	ManifestSHA256 string
	KeyID          string
	Unsigned       bool
}

// Verifier 使用标准库 Ed25519 与 SHA-256 校验插件清单来源和完整性。
type Verifier struct{}

// NewVerifier 创建无状态的清单验签器。
func NewVerifier() Verifier { return Verifier{} }

// Verify 按冻结规格校验 rawManifest 与 signature。
// 约定：signature 为 nil 表示签名文件缺失；非 nil（含空字节切片）按存在签名处理，坏签一律拒绝，即便开发模式也绝不把坏签当未签。
func (Verifier) Verify(rawManifest []byte, signature []byte, policy TrustPolicy) (VerifiedManifest, error) {
	manifest, err := pluginapi.ParseManifest(rawManifest)
	if err != nil {
		return VerifiedManifest{}, err
	}
	sum := sha256.Sum256(rawManifest)
	manifestSHA := hex.EncodeToString(sum[:])

	if signature == nil {
		if isDevUnsignedAllowed(policy) {
			return VerifiedManifest{
				Manifest:       manifest,
				ManifestSHA256: manifestSHA,
				Unsigned:       true,
			}, nil
		}
		return VerifiedManifest{}, pluginapi.NewError(pluginapi.CodeUntrusted, "missing manifest.sig")
	}

	if len(signature) == 0 || len(signature) > MaxSignatureBytes {
		return VerifiedManifest{}, pluginapi.NewError(pluginapi.CodeUntrusted, "manifest.sig size invalid")
	}
	sigFile, err := parseStrictSignatureFile(signature)
	if err != nil {
		return VerifiedManifest{}, pluginapi.NewError(pluginapi.CodeUntrusted, err.Error())
	}
	if sigFile.Alg != "Ed25519" {
		return VerifiedManifest{}, pluginapi.NewError(pluginapi.CodeUntrusted, "unsupported signature algorithm")
	}
	sigBytes, err := base64.StdEncoding.DecodeString(sigFile.Sig)
	if err != nil || len(sigBytes) != ed25519.SignatureSize || base64.StdEncoding.EncodeToString(sigBytes) != sigFile.Sig {
		return VerifiedManifest{}, pluginapi.NewError(pluginapi.CodeUntrusted, "invalid Ed25519 signature encoding")
	}

	if len(policy.Keys) == 0 {
		return VerifiedManifest{}, pluginapi.NewError(pluginapi.CodeUntrusted, "trusted keyring is empty")
	}
	var matched *TrustedKey
	for i := range policy.Keys {
		if policy.Keys[i].KeyID == sigFile.KeyID {
			matched = &policy.Keys[i]
			break
		}
	}
	if matched == nil {
		return VerifiedManifest{}, pluginapi.NewError(pluginapi.CodeUntrusted, "unknown signing keyId")
	}
	if matched.Revoked {
		return VerifiedManifest{}, pluginapi.NewError(pluginapi.CodeUntrusted, "signing key is revoked")
	}
	if len(matched.PublicKey) != ed25519.PublicKeySize || IsKnownInsecureTestKey(matched.PublicKey) {
		return VerifiedManifest{}, pluginapi.NewError(pluginapi.CodeUntrusted, "invalid trusted public key")
	}
	if !matched.allowsPluginID(manifest.ID) {
		return VerifiedManifest{}, pluginapi.NewError(pluginapi.CodeUntrusted, "signing key is not authorized for plugin id")
	}

	msg := make([]byte, len(SignatureDomainPrefix)+len(rawManifest))
	copy(msg, SignatureDomainPrefix)
	copy(msg[len(SignatureDomainPrefix):], rawManifest)
	if !ed25519.Verify(matched.PublicKey, msg, sigBytes) {
		return VerifiedManifest{}, pluginapi.NewError(pluginapi.CodeUntrusted, "Ed25519 signature verification failed")
	}

	return VerifiedManifest{
		Manifest:       manifest,
		ManifestSHA256: manifestSHA,
		KeyID:          matched.KeyID,
		Unsigned:       false,
	}, nil
}

// SignManifest 用指定 Ed25519 私钥为精确原始清单字节生成合规的 manifest.sig JSON（供测试与签名工具使用）。
func SignManifest(rawManifest []byte, keyID string, priv ed25519.PrivateKey) ([]byte, error) {
	if keyID == "" || len(priv) != ed25519.PrivateKeySize {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid keyID or private key")
	}
	msg := make([]byte, len(SignatureDomainPrefix)+len(rawManifest))
	copy(msg, SignatureDomainPrefix)
	copy(msg[len(SignatureDomainPrefix):], rawManifest)
	sig := ed25519.Sign(priv, msg)
	return json.Marshal(SignatureFile{
		Alg:   "Ed25519",
		KeyID: keyID,
		Sig:   base64.StdEncoding.EncodeToString(sig),
	})
}

func isDevUnsignedAllowed(policy TrustPolicy) bool {
	return devUnsignedBuildEnabled && policy.AllowUnsignedDev && os.Getenv(DevAllowUnsignedEnv) == "1"
}

// IsPolicyTrustingManifest 检查已暂存的旧映像签名身份在当前策略下是否仍然受信且未被撤销。
func IsPolicyTrustingManifest(policy TrustPolicy, keyID, pluginID string, unsigned bool) bool {
	if unsigned {
		return isDevUnsignedAllowed(policy)
	}
	if keyID == "" {
		return false
	}
	for i := range policy.Keys {
		k := &policy.Keys[i]
		if k.KeyID == keyID {
			return !k.Revoked && len(k.PublicKey) == ed25519.PublicKeySize &&
				!IsKnownInsecureTestKey(k.PublicKey) && k.allowsPluginID(pluginID)
		}
	}
	return false
}

// VerifySignatureSyntax 严格校验 manifest.sig 的长度上限、JSON 严格字段与规范 64 字节 Ed25519 Base64 编码。
func VerifySignatureSyntax(raw []byte) (SignatureFile, error) {
	if len(raw) == 0 || len(raw) > MaxSignatureBytes {
		return SignatureFile{}, pluginapi.NewError(pluginapi.CodeUntrusted, "manifest.sig size invalid")
	}
	sf, err := parseStrictSignatureFile(raw)
	if err != nil {
		return SignatureFile{}, pluginapi.NewError(pluginapi.CodeUntrusted, err.Error())
	}
	if sf.Alg != "Ed25519" {
		return SignatureFile{}, pluginapi.NewError(pluginapi.CodeUntrusted, "unsupported signature algorithm")
	}
	sigBytes, err := base64.StdEncoding.DecodeString(sf.Sig)
	if err != nil || len(sigBytes) != ed25519.SignatureSize || base64.StdEncoding.EncodeToString(sigBytes) != sf.Sig {
		return SignatureFile{}, pluginapi.NewError(pluginapi.CodeUntrusted, "invalid Ed25519 signature encoding")
	}
	return sf, nil
}

func parseStrictSignatureFile(raw []byte) (SignatureFile, error) {
	if !utf8.Valid(raw) {
		return SignatureFile{}, fmt.Errorf("signature file is not valid UTF-8")
	}
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	tok, err := dec.Token()
	if err != nil {
		return SignatureFile{}, fmt.Errorf("invalid signature JSON")
	}
	delim, ok := tok.(json.Delim)
	if !ok || delim != '{' {
		return SignatureFile{}, fmt.Errorf("signature JSON must be an object")
	}
	seen := map[string]bool{}
	var sf SignatureFile
	for dec.More() {
		ktok, err := dec.Token()
		if err != nil {
			return SignatureFile{}, fmt.Errorf("invalid signature JSON key")
		}
		key, ok := ktok.(string)
		if !ok {
			return SignatureFile{}, fmt.Errorf("signature JSON key must be string")
		}
		if seen[key] {
			return SignatureFile{}, fmt.Errorf("duplicate signature field %q", key)
		}
		seen[key] = true
		vtok, err := dec.Token()
		if err != nil {
			return SignatureFile{}, fmt.Errorf("invalid signature field value")
		}
		val, ok := vtok.(string)
		if !ok || val == "" {
			return SignatureFile{}, fmt.Errorf("signature field %q must be non-empty string", key)
		}
		switch key {
		case "alg":
			sf.Alg = val
		case "keyId":
			if len(val) > 128 {
				return SignatureFile{}, fmt.Errorf("signature keyId too long")
			}
			sf.KeyID = val
		case "sig":
			sf.Sig = val
		default:
			return SignatureFile{}, fmt.Errorf("unknown signature field %q", key)
		}
	}
	endTok, err := dec.Token()
	if err != nil {
		return SignatureFile{}, fmt.Errorf("unterminated signature JSON")
	}
	if d, ok := endTok.(json.Delim); !ok || d != '}' {
		return SignatureFile{}, fmt.Errorf("expected closing brace in signature JSON")
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return SignatureFile{}, fmt.Errorf("trailing data in signature JSON")
	}
	if !seen["alg"] || !seen["keyId"] || !seen["sig"] {
		return SignatureFile{}, fmt.Errorf("missing required signature fields")
	}
	return sf, nil
}
