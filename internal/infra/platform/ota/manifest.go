// manifest.go 定义 OTA 更新清单协议、构建期公钥注入配置、SemVer 防降级比较与 Ed25519 双层签验器。
package ota

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"runtime"
	"strconv"
	"strings"
	"time"
)

const (
	// ManifestSchemaVersion 为当前 OTA 清单协议版本号。
	ManifestSchemaVersion = 1
	// MaxManifestBytes 限制单个清单 JSON 最大体积（1 MiB），防止恶意超大响应耗尽内存。
	MaxManifestBytes = 1 << 20
	// MaxArtifactBytes 限制单个全量或增量产物最大体积（2 GiB）。
	MaxArtifactBytes = 2 << 30
)

// Channel 表示更新发布通道。
type Channel string

const (
	// ChannelStable 为正式稳定版通道。
	ChannelStable Channel = "stable"
	// ChannelBeta 为预览测试版通道。
	ChannelBeta Channel = "beta"
)

// ArchiveFormat 表示更新产物归档编码格式。
type ArchiveFormat string

const (
	// FormatTarZstd 表示外层经 zstd 压缩的确定性规范 Tar 归档（全量包默认格式）。
	FormatTarZstd ArchiveFormat = "tar.zst"
	// FormatDeterministicTar 表示未压缩的确定性规范 Tar 归档（增量合成后的中间规范载体）。
	FormatDeterministicTar ArchiveFormat = "tar"
)

var (
	// ErrInvalidManifest 表示清单字段缺失、协议版本不兼容或格式非法。
	ErrInvalidManifest = errors.New("ota: invalid update manifest")
	// ErrInvalidSignature 表示 Ed25519 签名解码失败或验签不通过。
	ErrInvalidSignature = errors.New("ota: invalid ed25519 signature")
	// ErrInsecurePublicKey 表示公钥命中已知公开测试向量或全零退化密钥。
	ErrInsecurePublicKey = errors.New("ota: insecure or forbidden public key")
	// ErrDowngradeRejected 表示目标版本低于当前运行版本且未显式允许降级。
	ErrDowngradeRejected = errors.New("ota: downgrade rejected")
	// ErrDigestMismatch 表示文件或数据流的 SHA-256 摘要与预期不符。
	ErrDigestMismatch = errors.New("ota: sha256 digest mismatch")
)

// 编译期可通过 -ldflags "-X plume/internal/infra/platform/ota.embeddedPublicKey=..." 注入正式发布参数；
// 开发态默认全空，EmbeddedConfig().Enabled() 安全返回 false，绝不误触发自我覆盖。
var (
	embeddedFeedURL   string
	embeddedPublicKey string
	embeddedChannel   string
)

// BuildConfig 描述编译期或运行期注入的 OTA 公共端点与验签公钥配置。
type BuildConfig struct {
	FeedURL      string
	PublicKeyB64 string
	Channel      Channel
}

// EmbeddedConfig 返回当前二进制编译期注入的 OTA 配置快照。
func EmbeddedConfig() BuildConfig {
	ch := NormalizeChannel(embeddedChannel)
	return BuildConfig{
		FeedURL:      strings.TrimSpace(embeddedFeedURL),
		PublicKeyB64: strings.TrimSpace(embeddedPublicKey),
		Channel:      ch,
	}
}

// Enabled 报告当前配置是否具备合法 HTTPS 清单端点与非测试向量 Ed25519 公钥。
func (c BuildConfig) Enabled() bool {
	if err := validateDownloadURL(c.FeedURL); err != nil {
		return false
	}
	if _, err := ParsePublicKey(c.PublicKeyB64); err != nil {
		return false
	}
	return true
}

// PublicKey 解析并返回配置中的 32 字节 Ed25519 公钥。
func (c BuildConfig) PublicKey() (ed25519.PublicKey, error) {
	return ParsePublicKey(c.PublicKeyB64)
}

// NormalizeChannel 将任意通道文本归一化为稳定版或预览版，未知值默认回落为稳定版。
func NormalizeChannel(raw string) Channel {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case string(ChannelBeta), "prerelease", "preview":
		return ChannelBeta
	default:
		return ChannelStable
	}
}

// ManifestFileName 返回指定平台与架构对应的标准清单文件名（如 update-darwin-arm64.json）。
func ManifestFileName(goos, goarch string) string {
	if goos == "" {
		goos = runtime.GOOS
	}
	if goarch == "" {
		goarch = runtime.GOARCH
	}
	return fmt.Sprintf("update-%s-%s.json", goos, goarch)
}

// FullAsset 描述某目标版本的完整可安装归档资产及其完整性校验元数据。
type FullAsset struct {
	URL           string        `json:"url"`
	Size          int64         `json:"size"`
	SHA256        string        `json:"sha256"`
	Signature     string        `json:"signature"`
	Format        ArchiveFormat `json:"format,omitempty"`
	CanonicalSize int64         `json:"canonical_size,omitempty"`
	CanonicalHash string        `json:"canonical_sha256,omitempty"`
	CanonicalSig  string        `json:"canonical_signature,omitempty"`
}

// DeltaPatchEntry 描述从特定历史基线版本与指纹升级到当前目标版本的二进制差分补丁条目。
type DeltaPatchEntry struct {
	FromVersion  string `json:"from_version"`
	FromSHA256   string `json:"from_sha256"`
	PatchURL     string `json:"patch_url"`
	PatchSize    int64  `json:"patch_size"`
	PatchSHA256  string `json:"patch_sha256"`
	TargetSHA256 string `json:"target_sha256"`
	Signature    string `json:"signature"`
	TargetSig    string `json:"target_signature,omitempty"`
}

// UpdateManifest 描述某一平台与架构最新发布版本的完整 OTA 协议清单。
// 清单本身经 ManifestSignature 整体验签，同时每个全量与差分产物携带独立的 SHA-256 与 Ed25519 签名。
type UpdateManifest struct {
	SchemaVersion     int               `json:"schema_version"`
	Version           string            `json:"version"`
	Channel           Channel           `json:"channel"`
	Platform          string            `json:"platform"`
	Arch              string            `json:"arch"`
	PublishedAt       string            `json:"published_at"`
	ReleaseNotes      string            `json:"release_notes,omitempty"`
	KeyID             string            `json:"key_id,omitempty"`
	Full              FullAsset         `json:"full"`
	Patches           []DeltaPatchEntry `json:"patches,omitempty"`
	ManifestSignature string            `json:"manifest_signature"`
}

// MatchPatch 根据本地当前版本与确定性基线 SHA-256 查找精确匹配的差分补丁条目。
// 要求版本号语义相等且 FromSHA256 完全匹配，避免对被篡改或不一致的本地安装目录盲目打补丁。
func (m *UpdateManifest) MatchPatch(fromVersion, fromSHA256 string) *DeltaPatchEntry {
	if m == nil {
		return nil
	}
	wantHash := strings.ToLower(strings.TrimSpace(fromSHA256))
	if wantHash == "" {
		return nil
	}
	for i := range m.Patches {
		p := &m.Patches[i]
		cmp, err := CompareSemVer(p.FromVersion, fromVersion)
		if err != nil || cmp != 0 {
			continue
		}
		if strings.ToLower(strings.TrimSpace(p.FromSHA256)) == wantHash {
			return p
		}
	}
	return nil
}

// PublishedTime 解析清单中的 RFC3339 发布时间。
func (m *UpdateManifest) PublishedTime() time.Time {
	if m == nil || strings.TrimSpace(m.PublishedAt) == "" {
		return time.Time{}
	}
	t, err := time.Parse(time.RFC3339, strings.TrimSpace(m.PublishedAt))
	if err != nil {
		return time.Time{}
	}
	return t
}

// Validate 检查清单结构合法性、必填摘要与版本格式（不执行密码学验签）。
func (m *UpdateManifest) Validate() error {
	if m == nil {
		return fmt.Errorf("%w: nil manifest", ErrInvalidManifest)
	}
	if m.SchemaVersion != ManifestSchemaVersion {
		return fmt.Errorf("%w: unsupported schema_version %d", ErrInvalidManifest, m.SchemaVersion)
	}
	if _, err := ParseSemVer(m.Version); err != nil {
		return fmt.Errorf("%w: version %q: %v", ErrInvalidManifest, m.Version, err)
	}
	if strings.TrimSpace(m.Platform) == "" || strings.TrimSpace(m.Arch) == "" {
		return fmt.Errorf("%w: missing platform or arch", ErrInvalidManifest)
	}
	if strings.TrimSpace(m.Full.URL) == "" || m.Full.Size <= 0 || m.Full.Size > MaxArtifactBytes {
		return fmt.Errorf("%w: invalid full asset url or size", ErrInvalidManifest)
	}
	if !isValidSHA256Hex(m.Full.SHA256) || strings.TrimSpace(m.Full.Signature) == "" {
		return fmt.Errorf("%w: invalid full asset digest or signature", ErrInvalidManifest)
	}
	if m.Full.CanonicalHash != "" && !isValidSHA256Hex(m.Full.CanonicalHash) {
		return fmt.Errorf("%w: invalid full canonical sha256", ErrInvalidManifest)
	}
	for i, p := range m.Patches {
		if err := validatePatchEntry(p); err != nil {
			return fmt.Errorf("%w: patch[%d]: %v", ErrInvalidManifest, i, err)
		}
	}
	return nil
}

func validatePatchEntry(p DeltaPatchEntry) error {
	if _, err := ParseSemVer(p.FromVersion); err != nil {
		return fmt.Errorf("invalid from_version %q: %w", p.FromVersion, err)
	}
	if !isValidSHA256Hex(p.FromSHA256) {
		return errors.New("invalid from_sha256")
	}
	if strings.TrimSpace(p.PatchURL) == "" || p.PatchSize <= 0 || p.PatchSize > MaxArtifactBytes {
		return errors.New("invalid patch url or size")
	}
	if !isValidSHA256Hex(p.PatchSHA256) || !isValidSHA256Hex(p.TargetSHA256) {
		return errors.New("invalid patch_sha256 or target_sha256")
	}
	if strings.TrimSpace(p.Signature) == "" {
		return errors.New("missing patch signature")
	}
	return nil
}

// knownForbiddenTestPubKeysHex 封禁公开测试向量（RFC 8032 §7.1 与全零/全零种子派生公钥），
// 与插件信任子系统保持同等安全基线，严禁用于生产验签。
var knownForbiddenTestPubKeysHex = map[string]struct{}{
	"d75a980182b10ab7d54bfed3c964073a0ee172f3daa62325af021a68f707511a": {},
	"3d4017c3e843895a92b70aa74d1b7ebc9c982ccf2ec4968cc0cd55f12af4660c": {},
	"fc51cd8e6218a1a38da47ed00230f0580816ed13ba3303ac5deb911548908025": {},
	"3b6a27bcceb6a42d62a3a8d02a6f0d73653215771de243a63ac048a18b59da29": {},
	"0000000000000000000000000000000000000000000000000000000000000000": {},
}

// IsKnownInsecureTestKey 报告给定 32 字节 Ed25519 公钥是否属于禁止进入生产环境的公开测试向量。
func IsKnownInsecureTestKey(pub []byte) bool {
	if len(pub) != ed25519.PublicKeySize {
		return true
	}
	_, forbidden := knownForbiddenTestPubKeysHex[hex.EncodeToString(pub)]
	return forbidden
}

// GenerateKeyPair 使用加密安全随机源生成一对新的 Ed25519 公私钥及标准 Base64 编码。
func GenerateKeyPair() (pub ed25519.PublicKey, priv ed25519.PrivateKey, pubB64, privB64 string, err error) {
	pub, priv, err = ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, nil, "", "", fmt.Errorf("ota: generate ed25519 key: %w", err)
	}
	return pub, priv, base64.StdEncoding.EncodeToString(pub), base64.StdEncoding.EncodeToString(priv), nil
}

// ParsePublicKey 解析标准 Base64 或 64 位十六进制编码的 Ed25519 公钥，并拒绝已知测试向量公钥。
func ParsePublicKey(encoded string) (ed25519.PublicKey, error) {
	s := strings.TrimSpace(encoded)
	if s == "" {
		return nil, fmt.Errorf("%w: empty public key", ErrInsecurePublicKey)
	}
	var raw []byte
	var err error
	if len(s) == ed25519.PublicKeySize*2 {
		if dec, herr := hex.DecodeString(s); herr == nil {
			raw = dec
		}
	}
	if raw == nil {
		raw, err = base64.StdEncoding.DecodeString(s)
		if err != nil {
			return nil, fmt.Errorf("ota: decode public key: %w", err)
		}
	}
	if len(raw) != ed25519.PublicKeySize {
		return nil, fmt.Errorf("ota: invalid public key length %d", len(raw))
	}
	if IsKnownInsecureTestKey(raw) {
		return nil, ErrInsecurePublicKey
	}
	return ed25519.PublicKey(raw), nil
}

// ParsePrivateKey 解析标准 Base64 编码的 64 字节 Ed25519 私钥或 32 字节 Seed。
func ParsePrivateKey(encoded string) (ed25519.PrivateKey, error) {
	s := strings.TrimSpace(encoded)
	if s == "" {
		return nil, errors.New("ota: empty private key")
	}
	raw, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		return nil, fmt.Errorf("ota: decode private key: %w", err)
	}
	switch len(raw) {
	case ed25519.PrivateKeySize:
		pub := raw[ed25519.SeedSize:]
		if IsKnownInsecureTestKey(pub) {
			return nil, ErrInsecurePublicKey
		}
		return ed25519.PrivateKey(raw), nil
	case ed25519.SeedSize:
		priv := ed25519.NewKeyFromSeed(raw)
		pub := priv.Public().(ed25519.PublicKey)
		if IsKnownInsecureTestKey(pub) {
			return nil, ErrInsecurePublicKey
		}
		return priv, nil
	default:
		return nil, fmt.Errorf("ota: invalid private key length %d", len(raw))
	}
}

// manifestSigningPayload 生成稳定的清单签名载荷（排除 ManifestSignature 字段并附域分离前缀）。
func manifestSigningPayload(m *UpdateManifest) ([]byte, error) {
	cp := *m
	cp.ManifestSignature = ""
	if len(m.Patches) > 0 {
		cp.Patches = append([]DeltaPatchEntry(nil), m.Patches...)
	}
	body, err := json.Marshal(cp)
	if err != nil {
		return nil, fmt.Errorf("ota: marshal manifest signing payload: %w", err)
	}
	const domainPrefix = "plume-ota-manifest-v1\n"
	out := make([]byte, 0, len(domainPrefix)+len(body))
	out = append(out, domainPrefix...)
	out = append(out, body...)
	return out, nil
}

// SignManifest 使用 Ed25519 私钥对清单规范载荷签名并写入 m.ManifestSignature。
func SignManifest(m *UpdateManifest, priv ed25519.PrivateKey) error {
	if len(priv) != ed25519.PrivateKeySize {
		return errors.New("ota: invalid ed25519 private key")
	}
	if err := m.Validate(); err != nil {
		return err
	}
	payload, err := manifestSigningPayload(m)
	if err != nil {
		return err
	}
	sig := ed25519.Sign(priv, payload)
	m.ManifestSignature = base64.StdEncoding.EncodeToString(sig)
	return nil
}

// VerifyManifest 校验清单结构合法性并使用 Ed25519 公钥验证清单整体签名。
func VerifyManifest(m *UpdateManifest, pub ed25519.PublicKey) error {
	if IsKnownInsecureTestKey(pub) {
		return ErrInsecurePublicKey
	}
	if err := m.Validate(); err != nil {
		return err
	}
	if strings.TrimSpace(m.ManifestSignature) == "" {
		return fmt.Errorf("%w: missing manifest signature", ErrInvalidSignature)
	}
	sig, err := base64.StdEncoding.DecodeString(strings.TrimSpace(m.ManifestSignature))
	if err != nil || len(sig) != ed25519.SignatureSize {
		return fmt.Errorf("%w: malformed manifest signature", ErrInvalidSignature)
	}
	payload, err := manifestSigningPayload(m)
	if err != nil {
		return err
	}
	if !ed25519.Verify(pub, payload, sig) {
		return fmt.Errorf("%w: manifest signature verification failed", ErrInvalidSignature)
	}
	return nil
}

// ParseAndVerifyManifest 从受限流解析清单 JSON 并完成 Ed25519 验签。
func ParseAndVerifyManifest(r io.Reader, pub ed25519.PublicKey) (*UpdateManifest, error) {
	raw, err := io.ReadAll(io.LimitReader(r, MaxManifestBytes+1))
	if err != nil {
		return nil, fmt.Errorf("ota: read manifest: %w", err)
	}
	if int64(len(raw)) > MaxManifestBytes {
		return nil, fmt.Errorf("%w: manifest exceeds %d bytes", ErrInvalidManifest, MaxManifestBytes)
	}
	var m UpdateManifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, fmt.Errorf("%w: decode json: %v", ErrInvalidManifest, err)
	}
	if err := VerifyManifest(&m, pub); err != nil {
		return nil, err
	}
	return &m, nil
}

// SignDigest 对 32 字节 SHA-256 摘要字节（经域分离）执行 Ed25519 签名并返回标准 Base64。
func SignDigest(priv ed25519.PrivateKey, sha256Hex string) (string, error) {
	if len(priv) != ed25519.PrivateKeySize {
		return "", errors.New("ota: invalid ed25519 private key")
	}
	digest, err := decodeSHA256Hex(sha256Hex)
	if err != nil {
		return "", err
	}
	msg := artifactSigningMessage(digest)
	return base64.StdEncoding.EncodeToString(ed25519.Sign(priv, msg)), nil
}

// VerifyDigest 验证给定 SHA-256 摘要与 Base64 签名是否由指定 Ed25519 公钥签发。
func VerifyDigest(pub ed25519.PublicKey, sha256Hex, sigB64 string) error {
	if IsKnownInsecureTestKey(pub) {
		return ErrInsecurePublicKey
	}
	digest, err := decodeSHA256Hex(sha256Hex)
	if err != nil {
		return err
	}
	sig, err := base64.StdEncoding.DecodeString(strings.TrimSpace(sigB64))
	if err != nil || len(sig) != ed25519.SignatureSize {
		return fmt.Errorf("%w: malformed artifact signature", ErrInvalidSignature)
	}
	if !ed25519.Verify(pub, artifactSigningMessage(digest), sig) {
		return fmt.Errorf("%w: artifact signature verification failed", ErrInvalidSignature)
	}
	return nil
}

// FileSHA256 流式计算本地文件的十六进制 SHA-256 摘要与字节长度。
func FileSHA256(path string) (string, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}

// VerifyFileIntegrity 对本地文件同步验证 SHA-256 摘要与 Ed25519 签名。
func VerifyFileIntegrity(path, expectedSHA256, sigB64 string, pub ed25519.PublicKey) (int64, error) {
	actual, size, err := FileSHA256(path)
	if err != nil {
		return 0, fmt.Errorf("ota: hash %s: %w", path, err)
	}
	want := strings.ToLower(strings.TrimSpace(expectedSHA256))
	if actual != want {
		return size, fmt.Errorf("%w: got %s want %s", ErrDigestMismatch, actual, want)
	}
	if err := VerifyDigest(pub, actual, sigB64); err != nil {
		return size, err
	}
	return size, nil
}

func artifactSigningMessage(digest []byte) []byte {
	const prefix = "plume-ota-artifact-sha256-v1\n"
	out := make([]byte, 0, len(prefix)+len(digest))
	out = append(out, prefix...)
	out = append(out, digest...)
	return out
}

func isValidSHA256Hex(s string) bool {
	_, err := decodeSHA256Hex(s)
	return err == nil
}

func decodeSHA256Hex(s string) ([]byte, error) {
	trimmed := strings.ToLower(strings.TrimSpace(s))
	if len(trimmed) != sha256.Size*2 {
		return nil, fmt.Errorf("%w: invalid sha256 hex length %d", ErrDigestMismatch, len(trimmed))
	}
	b, err := hex.DecodeString(trimmed)
	if err != nil || len(b) != sha256.Size {
		return nil, fmt.Errorf("%w: invalid sha256 hex", ErrDigestMismatch)
	}
	return b, nil
}

// SemVer 表示解析后的语义化版本号。
type SemVer struct {
	Major      uint64
	Minor      uint64
	Patch      uint64
	Prerelease []string
	Build      string
}

// IsPrerelease 报告版本号是否包含预发布标识（如 0.2.0-beta.1）。
func (v SemVer) IsPrerelease() bool {
	return len(v.Prerelease) > 0
}

// ParseSemVer 严格解析形如 v1.2.3、1.2.3-beta.1+meta 的语义化版本号。
func ParseSemVer(raw string) (SemVer, error) {
	s := strings.TrimSpace(raw)
	s = strings.TrimPrefix(s, "v")
	if s == "" {
		return SemVer{}, errors.New("empty version")
	}
	coreAndPre, build, _ := strings.Cut(s, "+")
	core, pre, hasPre := strings.Cut(coreAndPre, "-")
	parts := strings.Split(core, ".")
	if len(parts) < 2 || len(parts) > 3 {
		return SemVer{}, fmt.Errorf("invalid semver core %q", raw)
	}
	nums := make([]uint64, 3)
	for i, part := range parts {
		if part == "" || (len(part) > 1 && part[0] == '0') {
			return SemVer{}, fmt.Errorf("invalid semver number %q in %q", part, raw)
		}
		n, err := strconv.ParseUint(part, 10, 64)
		if err != nil {
			return SemVer{}, fmt.Errorf("invalid semver number %q in %q", part, raw)
		}
		nums[i] = n
	}
	var preIDs []string
	if hasPre {
		if pre == "" {
			return SemVer{}, fmt.Errorf("empty prerelease in %q", raw)
		}
		preIDs = strings.Split(pre, ".")
		for _, id := range preIDs {
			if id == "" {
				return SemVer{}, fmt.Errorf("empty prerelease identifier in %q", raw)
			}
		}
	}
	return SemVer{
		Major:      nums[0],
		Minor:      nums[1],
		Patch:      nums[2],
		Prerelease: preIDs,
		Build:      build,
	}, nil
}

// CompareSemVer 按 SemVer 2.0.0 规范比较两个版本号（a < b 返回 -1，a == b 返回 0，a > b 返回 1）。
func CompareSemVer(a, b string) (int, error) {
	va, err := ParseSemVer(a)
	if err != nil {
		return 0, fmt.Errorf("parse version a %q: %w", a, err)
	}
	vb, err := ParseSemVer(b)
	if err != nil {
		return 0, fmt.Errorf("parse version b %q: %w", b, err)
	}
	if va.Major != vb.Major {
		return compareUint64(va.Major, vb.Major), nil
	}
	if va.Minor != vb.Minor {
		return compareUint64(va.Minor, vb.Minor), nil
	}
	if va.Patch != vb.Patch {
		return compareUint64(va.Patch, vb.Patch), nil
	}
	switch {
	case len(va.Prerelease) == 0 && len(vb.Prerelease) == 0:
		return 0, nil
	case len(va.Prerelease) == 0:
		return 1, nil
	case len(vb.Prerelease) == 0:
		return -1, nil
	}
	limit := min(len(va.Prerelease), len(vb.Prerelease))
	for i := 0; i < limit; i++ {
		if cmp := comparePrereleaseIdent(va.Prerelease[i], vb.Prerelease[i]); cmp != 0 {
			return cmp, nil
		}
	}
	return compareUint64(uint64(len(va.Prerelease)), uint64(len(vb.Prerelease))), nil
}

// CheckUpgradeVersion 校验目标版本相对于当前版本是否构成合法升级；
// 除非 allowDowngrade 为 true，否则严格拒绝任何版本回退以防降级攻击。
func CheckUpgradeVersion(current, target string, allowDowngrade bool) (hasUpdate bool, err error) {
	cmp, err := CompareSemVer(target, current)
	if err != nil {
		return false, err
	}
	if cmp > 0 {
		return true, nil
	}
	if cmp == 0 {
		return false, nil
	}
	if allowDowngrade {
		return true, nil
	}
	return false, fmt.Errorf("%w: target %s is older than current %s", ErrDowngradeRejected, target, current)
}

func compareUint64(a, b uint64) int {
	if a < b {
		return -1
	}
	if a > b {
		return 1
	}
	return 0
}

func comparePrereleaseIdent(a, b string) int {
	if a == b {
		return 0
	}
	na, errA := strconv.ParseUint(a, 10, 64)
	nb, errB := strconv.ParseUint(b, 10, 64)
	switch {
	case errA == nil && errB == nil:
		return compareUint64(na, nb)
	case errA == nil:
		return -1
	case errB == nil:
		return 1
	default:
		return strings.Compare(a, b)
	}
}
