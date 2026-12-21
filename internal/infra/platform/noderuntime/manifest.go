// Package noderuntime 管理宿主托管的单一锁定版本 Node.js 运行时（专供桌面随包 TypeScript LSP 复用）：
// 负责六大官方平台（darwin/linux/windows × amd64/arm64）锁定清单、抗 SSRF/DNS Rebinding HTTPS 下载、
// 精确 SHA-256 核验、防路径穿越/防软链单二进制提取与 <DataDir>/runtimes/node-<ver>/ 只读原子托管，
// 严禁回退或读取用户 $PATH 中的任意 node 可执行文件。
//
// manifest.go 定义锁定版本、全平台官方清单、归档安全路径规则与 installed.json 元数据读写校验。
package noderuntime

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"

	"plume/internal/infra/netguard"
)

const (
	// LockedNodeVersion 为宿主唯一锁定托管的 Node.js LTS 官方版本号。
	LockedNodeVersion = "24.14.0"

	// ArchiveFormatTarGz 表示 gzip 压缩的 tar 官方发行归档格式（macOS / Linux）。
	ArchiveFormatTarGz = "tar.gz"
	// ArchiveFormatZip 表示 zip 官方发行归档格式（Windows）。
	ArchiveFormatZip = "zip"

	// MaxArchiveBytes 为托管 Node 发行归档流式下载体积硬上限（128 MiB）。
	MaxArchiveBytes int64 = 128 << 20
	// MaxBinaryBytes 为归档内提取出的单一 node 可执行文件体积硬上限（256 MiB）。
	MaxBinaryBytes int64 = 256 << 20

	maxMetadataBytes int64 = 64 << 10
	stageDirPrefix         = ".stage-node-"
)

// PlatformArtifact 描述单个目标平台锁定版本 Node 官方归档的下载地址、精确哈希与二进制提取路径。
type PlatformArtifact struct {
	Target        string
	ArchiveURL    string
	ArchiveSHA256 string
	BinaryRelPath string
	BinarySHA256  string
	ArchiveFormat string
}

// InstalledMetadata 记录已完成校验并原子落位的托管 Node 运行时摘要，持久化于 installed.json。
type InstalledMetadata struct {
	Version       string `json:"version"`
	Target        string `json:"target"`
	ArchiveURL    string `json:"archiveUrl"`
	ArchiveSHA256 string `json:"archiveSha256"`
	BinaryRelPath string `json:"binaryRelPath"`
	BinarySHA256  string `json:"binarySha256"`
	BinarySize    int64  `json:"binarySize"`
	InstalledAt   string `json:"installedAt"`
}

// defaultArtifacts 锁死 Node.js v24.14.0 官方 SHASUMS256.txt 归档校验和。
var defaultArtifacts = map[string]PlatformArtifact{
	"darwin-arm64": {
		Target:        "darwin-arm64",
		ArchiveURL:    "https://nodejs.org/dist/v" + LockedNodeVersion + "/node-v" + LockedNodeVersion + "-darwin-arm64.tar.gz",
		ArchiveSHA256: "a1a54f46a750d2523d628d924aab61758a51c9dad3e0238beb14141be9615dd3",
		BinaryRelPath: "node-v" + LockedNodeVersion + "-darwin-arm64/bin/node",
		ArchiveFormat: ArchiveFormatTarGz,
	},
	"darwin-amd64": {
		Target:        "darwin-amd64",
		ArchiveURL:    "https://nodejs.org/dist/v" + LockedNodeVersion + "/node-v" + LockedNodeVersion + "-darwin-x64.tar.gz",
		ArchiveSHA256: "f2879eb810e25993a0578e5d878930266fd2eafcffe9f2839b3d8db354d4879e",
		BinaryRelPath: "node-v" + LockedNodeVersion + "-darwin-x64/bin/node",
		ArchiveFormat: ArchiveFormatTarGz,
	},
	"linux-amd64": {
		Target:        "linux-amd64",
		ArchiveURL:    "https://nodejs.org/dist/v" + LockedNodeVersion + "/node-v" + LockedNodeVersion + "-linux-x64.tar.gz",
		ArchiveSHA256: "dbf5b8665dec15e59e6359a517fefb47b23fdb9152d8def975b9bca3dfc6d355",
		BinaryRelPath: "node-v" + LockedNodeVersion + "-linux-x64/bin/node",
		ArchiveFormat: ArchiveFormatTarGz,
	},
	"linux-arm64": {
		Target:        "linux-arm64",
		ArchiveURL:    "https://nodejs.org/dist/v" + LockedNodeVersion + "/node-v" + LockedNodeVersion + "-linux-arm64.tar.gz",
		ArchiveSHA256: "f44740cd218de8127f1c44c41510a3a740fa5c9c8d1cdce1c3bedada79f3cde7",
		BinaryRelPath: "node-v" + LockedNodeVersion + "-linux-arm64/bin/node",
		ArchiveFormat: ArchiveFormatTarGz,
	},
	"windows-amd64": {
		Target:        "windows-amd64",
		ArchiveURL:    "https://nodejs.org/dist/v" + LockedNodeVersion + "/node-v" + LockedNodeVersion + "-win-x64.zip",
		ArchiveSHA256: "313fa40c0d7b18575821de8cb17483031fe07d95de5994f6f435f3b345f85c66",
		BinaryRelPath: "node-v" + LockedNodeVersion + "-win-x64/node.exe",
		ArchiveFormat: ArchiveFormatZip,
	},
	"windows-arm64": {
		Target:        "windows-arm64",
		ArchiveURL:    "https://nodejs.org/dist/v" + LockedNodeVersion + "/node-v" + LockedNodeVersion + "-win-arm64.zip",
		ArchiveSHA256: "88d36e8109736a2fa9bdc596f2cf507a3c52c69cdf96e54f8acd473ec14be853",
		BinaryRelPath: "node-v" + LockedNodeVersion + "-win-arm64/node.exe",
		ArchiveFormat: ArchiveFormatZip,
	},
}

// CurrentTarget 返回当前宿主机的标准平台目标键（格式为 "<goos>-<goarch>"）。
func CurrentTarget() string {
	return runtime.GOOS + "-" + runtime.GOARCH
}

// DefaultManifest 返回默认锁定六大官方平台校验清单的深拷贝，防止调用方修改内置只读表。
func DefaultManifest() map[string]PlatformArtifact {
	out := make(map[string]PlatformArtifact, len(defaultArtifacts))
	for k, v := range defaultArtifacts {
		out[k] = v
	}
	return out
}

// LookupArtifact 从默认锁定清单中按目标平台键查询对应 Node 产物描述。
func LookupArtifact(target string) (PlatformArtifact, bool) {
	art, ok := defaultArtifacts[strings.TrimSpace(target)]
	return art, ok
}

// ValidateArtifact 强制校验清单条目满足 https://、非空 64 位小写 hex SHA-256、安全归档路径与合法格式。
func ValidateArtifact(art PlatformArtifact) error {
	if !isValidTarget(art.Target) {
		return fmt.Errorf("noderuntime: invalid artifact target %q", art.Target)
	}
	if _, err := netguard.ValidateURL(art.ArchiveURL, false, true); err != nil {
		return fmt.Errorf("noderuntime: %w", err)
	}
	if !isLowerHexSHA256(art.ArchiveSHA256) {
		return fmt.Errorf("noderuntime: invalid archive sha256 for %s (must be 64 lowercase hex)", art.Target)
	}
	if art.BinarySHA256 != "" && !isLowerHexSHA256(art.BinarySHA256) {
		return fmt.Errorf("noderuntime: invalid binary sha256 for %s (must be 64 lowercase hex)", art.Target)
	}
	if _, err := validateArchiveEntryPath(art.BinaryRelPath, false); err != nil {
		return fmt.Errorf("noderuntime: invalid binary relative path %q: %w", art.BinaryRelPath, err)
	}
	if art.ArchiveFormat != ArchiveFormatTarGz && art.ArchiveFormat != ArchiveFormatZip {
		return fmt.Errorf("noderuntime: unsupported archive format %q", art.ArchiveFormat)
	}
	return nil
}

func isValidTarget(target string) bool {
	if target == "" || len(target) > 64 {
		return false
	}
	parts := strings.Split(target, "-")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return false
	}
	for i := 0; i < len(target); i++ {
		c := target[i]
		if !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-' || c == '_') {
			return false
		}
	}
	return true
}

func isLowerHexSHA256(s string) bool {
	if len(s) != 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

func hasControlChar(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] == 0x7f {
			return true
		}
	}
	return false
}

func installedBinaryName(target string) string {
	if strings.HasPrefix(target, "windows-") {
		return "node.exe"
	}
	return "node"
}

// validateArchiveEntryPath 校验归档条目路径：禁止绝对路径、反斜杠、控制字符、盘符与任何 .. 穿越。
func validateArchiveEntryPath(raw string, allowTrailingSlash bool) (string, error) {
	if raw == "" || hasControlChar(raw) || strings.ContainsRune(raw, '\\') || strings.HasPrefix(raw, "/") {
		return "", errors.New("disallowed archive path")
	}
	p := raw
	if allowTrailingSlash && len(p) > 1 {
		p = strings.TrimSuffix(p, "/")
	}
	if p == "." && allowTrailingSlash {
		return ".", nil
	}
	for strings.HasPrefix(p, "./") {
		p = strings.TrimPrefix(p, "./")
	}
	if p == "" {
		if allowTrailingSlash {
			return ".", nil
		}
		return "", errors.New("empty normalized archive path")
	}
	parts := strings.Split(p, "/")
	for i, part := range parts {
		if part == "" || part == "." || part == ".." {
			return "", fmt.Errorf("disallowed path segment %q", part)
		}
		if i == 0 && strings.ContainsRune(part, ':') {
			return "", fmt.Errorf("drive prefix segment %q is forbidden", part)
		}
	}
	return strings.Join(parts, "/"), nil
}

// validateArchiveLinkTarget 校验归档内非目标链接（如官方 npm/npx 软链）不得指向绝对路径或逃逸归档根目录。
func validateArchiveLinkTarget(entryPath, target string, isHardlink bool) error {
	if target == "" || hasControlChar(target) || strings.ContainsRune(target, '\\') || strings.HasPrefix(target, "/") {
		return errors.New("disallowed link target")
	}
	if isHardlink {
		_, err := validateArchiveEntryPath(target, false)
		return err
	}
	var stack []string
	if dir := path.Dir(entryPath); dir != "." && dir != "" {
		stack = strings.Split(dir, "/")
	}
	for i, part := range strings.Split(target, "/") {
		if part == "" || part == "." {
			continue
		}
		if i == 0 && strings.ContainsRune(part, ':') {
			return errors.New("drive prefix in symlink target is forbidden")
		}
		if part == ".." {
			if len(stack) == 0 {
				return errors.New("symlink target escapes archive root")
			}
			stack = stack[:len(stack)-1]
			continue
		}
		stack = append(stack, part)
	}
	return nil
}

func isAncestorPath(candidate, target string) bool {
	return candidate != "" && strings.HasPrefix(target, candidate+"/")
}

func checkArchiveLinkEntry(cleanName, wantRel, linkTarget string, isHardlink bool) error {
	if cleanName == wantRel || isAncestorPath(cleanName, wantRel) {
		return fmt.Errorf("noderuntime: link entry forbidden at %q", cleanName)
	}
	if err := validateArchiveLinkTarget(cleanName, linkTarget, isHardlink); err != nil {
		return fmt.Errorf("noderuntime: unsafe archive link %q: %w", cleanName, err)
	}
	return nil
}

func readInstalledMetadata(metaPath string) (InstalledMetadata, error) {
	info, err := os.Lstat(metaPath)
	if err != nil {
		return InstalledMetadata{}, err
	}
	if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 || info.Size() <= 0 || info.Size() > maxMetadataBytes {
		return InstalledMetadata{}, errors.New("installed.json must be a regular bounded non-symlink file")
	}
	data, err := os.ReadFile(metaPath)
	if err != nil {
		return InstalledMetadata{}, err
	}
	var meta InstalledMetadata
	if err := json.Unmarshal(data, &meta); err != nil {
		return InstalledMetadata{}, err
	}
	return meta, nil
}

func validateInstalledMetadata(meta InstalledMetadata, artifact PlatformArtifact) error {
	if meta.Version != LockedNodeVersion || meta.Target != artifact.Target {
		return errors.New("installed.json version or target mismatch")
	}
	if subtle.ConstantTimeCompare([]byte(meta.ArchiveSHA256), []byte(artifact.ArchiveSHA256)) != 1 {
		return errors.New("installed.json archive sha256 mismatch")
	}
	if !isLowerHexSHA256(meta.BinarySHA256) || meta.BinarySize <= 0 || meta.BinarySize > MaxBinaryBytes {
		return errors.New("installed.json binary digest or size invalid")
	}
	if artifact.BinarySHA256 != "" && subtle.ConstantTimeCompare([]byte(meta.BinarySHA256), []byte(artifact.BinarySHA256)) != 1 {
		return errors.New("installed.json binary sha256 does not match manifest")
	}
	return nil
}

func stageInstalledMetadata(stageDir string, meta InstalledMetadata) (string, error) {
	raw, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return "", fmt.Errorf("noderuntime: marshal metadata: %w", err)
	}
	raw = append(raw, '\n')
	tmpPath := filepath.Join(stageDir, "installed.json.tmp")
	f, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return "", fmt.Errorf("noderuntime: create stage metadata: %w", err)
	}
	_, writeErr := f.Write(raw)
	var syncErr error
	if writeErr == nil {
		syncErr = f.Sync()
	}
	closeErr := f.Close()
	if err := errors.Join(writeErr, syncErr, closeErr); err != nil {
		_ = os.Remove(tmpPath)
		return "", fmt.Errorf("noderuntime: write stage metadata: %w", err)
	}
	if err := os.Chmod(tmpPath, 0o400); err != nil {
		_ = os.Remove(tmpPath)
		return "", fmt.Errorf("noderuntime: chmod metadata: %w", err)
	}
	return tmpPath, nil
}

func streamHashedFile(dstPath string, r io.Reader, maxBytes int64, extra io.Writer) (string, int64, error) {
	f, err := os.OpenFile(dstPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return "", 0, fmt.Errorf("create staged file: %w", err)
	}
	hasher := sha256.New()
	dst := io.MultiWriter(f, hasher)
	if extra != nil {
		dst = io.MultiWriter(f, hasher, extra)
	}
	written, copyErr := io.Copy(dst, io.LimitReader(r, maxBytes+1))
	var syncErr error
	if copyErr == nil {
		syncErr = f.Sync()
	}
	if err := errors.Join(copyErr, syncErr, f.Close()); err != nil {
		_ = os.Remove(dstPath)
		return "", 0, err
	}
	if written <= 0 || written > maxBytes {
		_ = os.Remove(dstPath)
		return "", 0, fmt.Errorf("file size %d out of bounds (max %d)", written, maxBytes)
	}
	return hex.EncodeToString(hasher.Sum(nil)), written, nil
}
