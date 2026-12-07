// v2 插件产物文件（node/native-bin 双轨）与 uiAssets 静态资源的防穿越、防软链与 SHA-256 完整性核验。
package trust

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/wJiaaa/plume/pkg/pluginapi"
)

// VerifyUIAssets 校验 ui/ 下所有声明的前端静态资源无路径穿越、无软链、总字节不超过 32 MiB 且 SHA-256 匹配。
// 校验通过后按相对路径升序计算聚合 SHA-256（空列表返回 ""）。
func VerifyUIAssets(pluginDir string, assets []pluginapi.AssetDigest) (string, error) {
	if len(assets) == 0 {
		return "", nil
	}
	if len(assets) > pluginapi.MaxUIAssetsPerManifest {
		return "", pluginapi.NewError(pluginapi.CodeInvalidManifest, fmt.Sprintf("uiAssets exceeds %d items", pluginapi.MaxUIAssetsPerManifest))
	}
	if err := checkPluginBaseDir(pluginDir); err != nil {
		return "", err
	}

	seen := make(map[string]struct{}, len(assets))
	verified := make([]pluginapi.AssetDigest, 0, len(assets))
	var totalBytes int64

	for _, asset := range assets {
		if !pluginapi.IsSafeRelativePath(asset.Path) || !strings.HasPrefix(asset.Path, "ui/") {
			return "", pluginapi.NewError(pluginapi.CodeUntrusted, fmt.Sprintf("uiAsset path %q must be a safe relative path under ui/", asset.Path))
		}
		if _, dup := seen[asset.Path]; dup {
			return "", pluginapi.NewError(pluginapi.CodeInvalidManifest, fmt.Sprintf("duplicate uiAsset path %q", asset.Path))
		}
		seen[asset.Path] = struct{}{}
		if !isLowerHex64(asset.SHA256) {
			return "", pluginapi.NewError(pluginapi.CodeInvalidManifest, fmt.Sprintf("uiAsset %q sha256 must be 64 lowercase hex chars", asset.Path))
		}
		if asset.Size < 0 || asset.Size > pluginapi.MaxUIAssetsTotalBytes {
			return "", pluginapi.NewError(pluginapi.CodeInvalidManifest, "uiAsset size out of bounds")
		}

		remaining := int64(pluginapi.MaxUIAssetsTotalBytes) - totalBytes
		if remaining < 0 {
			return "", pluginapi.NewError(pluginapi.CodeInvalidManifest, "uiAssets total size exceeds 32 MiB limit")
		}
		fullPath, err := checkRegularFileNoSymlink(pluginDir, asset.Path, 0, remaining)
		if err != nil {
			return "", err
		}
		actualHex, actualSize, err := hashBoundedRegularFile(fullPath, 0, remaining)
		if err != nil {
			return "", err
		}
		totalBytes += actualSize
		if totalBytes > pluginapi.MaxUIAssetsTotalBytes {
			return "", pluginapi.NewError(pluginapi.CodeInvalidManifest, "uiAssets total size exceeds 32 MiB limit")
		}
		if asset.Size > 0 && actualSize != asset.Size {
			return "", pluginapi.NewError(pluginapi.CodeUntrusted, fmt.Sprintf("uiAsset %q size mismatch", asset.Path))
		}
		if actualHex != asset.SHA256 {
			return "", pluginapi.NewError(pluginapi.CodeUntrusted, fmt.Sprintf("uiAsset %q sha256 mismatch", asset.Path))
		}
		verified = append(verified, pluginapi.AssetDigest{
			Path:   asset.Path,
			SHA256: actualHex,
			Size:   actualSize,
		})
	}

	sort.Slice(verified, func(i, j int) bool { return verified[i].Path < verified[j].Path })
	agg := sha256.New()
	for _, item := range verified {
		_, _ = agg.Write([]byte(item.Path))
		_, _ = agg.Write([]byte{0})
		_, _ = agg.Write([]byte(item.SHA256))
		_, _ = agg.Write([]byte{'\n'})
	}
	return hex.EncodeToString(agg.Sum(nil)), nil
}

// VerifyArtifactFile 按清单的 Runtime（node 取 "any"，native-bin 取当前平台 GOOS-GOARCH）
// 校验目标执行产物非软链、大小在轨上限内且 SHA-256 精确匹配。
func VerifyArtifactFile(pluginDir string, m pluginapi.Manifest) (relPath string, sha256Hex string, err error) {
	return verifyArtifactFileForTarget(pluginDir, m, CurrentPlatform())
}

func verifyArtifactFileForTarget(pluginDir string, m pluginapi.Manifest, target string) (string, string, error) {
	if err := checkPluginBaseDir(pluginDir); err != nil {
		return "", "", err
	}
	art, maxBytes, err := resolveArtifactForTarget(m, target)
	if err != nil {
		return "", "", err
	}
	if !pluginapi.IsSafeRelativePath(art.Path) {
		return "", "", pluginapi.NewError(pluginapi.CodeUntrusted, "artifact path must be a safe relative slash path")
	}
	if m.Runtime == pluginapi.RuntimeNode && (!strings.HasPrefix(art.Path, "dist/") || !strings.HasSuffix(art.Path, ".mjs")) {
		return "", "", pluginapi.NewError(pluginapi.CodeInvalidManifest, "node artifact path must be a .mjs file under dist/")
	}
	if !isLowerHex64(art.SHA256) {
		return "", "", pluginapi.NewError(pluginapi.CodeInvalidManifest, "artifact sha256 must be 64 lowercase hex chars")
	}
	if art.Size < 0 || art.Size > maxBytes {
		return "", "", pluginapi.NewError(pluginapi.CodeInvalidManifest, "artifact size out of bounds")
	}

	fullPath, err := checkRegularFileNoSymlink(pluginDir, art.Path, 1, maxBytes)
	if err != nil {
		return "", "", err
	}
	actualHex, actualSize, err := hashBoundedRegularFile(fullPath, 1, maxBytes)
	if err != nil {
		return "", "", err
	}
	if art.Size > 0 && actualSize != art.Size {
		return "", "", pluginapi.NewError(pluginapi.CodeUntrusted, fmt.Sprintf("artifact %q size mismatch", art.Path))
	}
	if actualHex != art.SHA256 {
		return "", "", pluginapi.NewError(pluginapi.CodeUntrusted, fmt.Sprintf("artifact %q sha256 mismatch", art.Path))
	}
	return art.Path, actualHex, nil
}

func resolveArtifactForTarget(m pluginapi.Manifest, target string) (pluginapi.Artifact, int64, error) {
	switch m.Runtime {
	case pluginapi.RuntimeNode:
		art, ok := m.Artifacts["any"]
		if !ok {
			return pluginapi.Artifact{}, 0, pluginapi.NewError(pluginapi.CodeIncompatible, `manifest has no "any" artifact for node runtime`)
		}
		return art, int64(pluginapi.MaxNodeBundleBytes), nil
	case pluginapi.RuntimeNativeBin:
		key := strings.TrimSpace(target)
		if key == "" {
			key = CurrentPlatform()
		}
		art, ok := m.Artifacts[key]
		if !ok {
			return pluginapi.Artifact{}, 0, pluginapi.NewError(pluginapi.CodeIncompatible, fmt.Sprintf("manifest has no artifact for target %s", key))
		}
		return art, MaxBinaryBytes, nil
	default:
		return pluginapi.Artifact{}, 0, pluginapi.NewError(pluginapi.CodeInvalidManifest, fmt.Sprintf("unsupported runtime %q", m.Runtime))
	}
}

// CheckArtifactPathNoSymlink 逐段检查 relPath，禁止绝对路径、.. 与任意层级符号链接，确认末端为合法大小普通文件。
func CheckArtifactPathNoSymlink(baseDir, relPath string) error {
	_, err := checkRegularFileNoSymlink(baseDir, relPath, 1, MaxBinaryBytes)
	return err
}

func checkPluginBaseDir(pluginDir string) error {
	if strings.TrimSpace(pluginDir) == "" {
		return pluginapi.NewError(pluginapi.CodeInvalidManifest, "plugin directory path is empty")
	}
	info, err := os.Lstat(pluginDir)
	if err != nil {
		return pluginapi.NewError(pluginapi.CodeInvalidManifest, fmt.Sprintf("plugin directory unavailable: %v", err))
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return pluginapi.NewError(pluginapi.CodeUntrusted, "plugin directory must not be a symlink")
	}
	if !info.IsDir() {
		return pluginapi.NewError(pluginapi.CodeInvalidManifest, "plugin path is not a directory")
	}
	return nil
}

func checkRegularFileNoSymlink(baseDir, relPath string, minBytes, maxBytes int64) (string, error) {
	if relPath == "" || strings.HasPrefix(relPath, "/") || strings.Contains(relPath, "\\") {
		return "", pluginapi.NewError(pluginapi.CodeUntrusted, "artifact path must be a relative slash path")
	}
	parts := strings.Split(relPath, "/")
	cur := baseDir
	for i, part := range parts {
		if part == "" || part == "." || part == ".." {
			return "", pluginapi.NewError(pluginapi.CodeUntrusted, "artifact path contains forbidden traversal segment")
		}
		cur = filepath.Join(cur, part)
		info, err := os.Lstat(cur)
		if err != nil {
			return "", pluginapi.NewError(pluginapi.CodeInvalidManifest, fmt.Sprintf("artifact path unavailable: %v", err))
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return "", pluginapi.NewError(pluginapi.CodeUntrusted, "artifact path contains symlink")
		}
		if i < len(parts)-1 {
			if !info.IsDir() {
				return "", pluginapi.NewError(pluginapi.CodeUntrusted, "artifact intermediate path is not a directory")
			}
			continue
		}
		if !info.Mode().IsRegular() {
			return "", pluginapi.NewError(pluginapi.CodeUntrusted, "artifact target is not a regular file")
		}
		if info.Size() < minBytes || info.Size() > maxBytes {
			return "", pluginapi.NewError(pluginapi.CodeInvalidManifest, "artifact size out of bounds")
		}
	}
	return cur, nil
}

func hashBoundedRegularFile(path string, minBytes, maxBytes int64) (string, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, pluginapi.NewError(pluginapi.CodeInvalidManifest, fmt.Sprintf("open artifact file: %v", err))
	}
	defer f.Close()

	fi, err := f.Stat()
	if err != nil {
		return "", 0, pluginapi.NewError(pluginapi.CodeInvalidManifest, fmt.Sprintf("stat artifact file: %v", err))
	}
	if !fi.Mode().IsRegular() {
		return "", 0, pluginapi.NewError(pluginapi.CodeUntrusted, "artifact target is not a regular file")
	}
	if fi.Size() < minBytes || fi.Size() > maxBytes {
		return "", 0, pluginapi.NewError(pluginapi.CodeInvalidManifest, "artifact size out of bounds")
	}

	h := sha256.New()
	n, err := io.Copy(h, io.LimitReader(f, maxBytes+1))
	if err != nil {
		return "", 0, pluginapi.NewError(pluginapi.CodeInvalidManifest, fmt.Sprintf("read artifact file: %v", err))
	}
	if n < minBytes || n > maxBytes {
		return "", 0, pluginapi.NewError(pluginapi.CodeInvalidManifest, "artifact size out of bounds")
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}

func isLowerHex64(s string) bool {
	if len(s) != 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		if c := s[i]; !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}
