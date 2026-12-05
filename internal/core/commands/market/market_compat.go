// market_compat.go 实现插件 dist/build.json SDK 版本分级提示（绝不阻断加载）
// 以及 README 相对路径本地图片 5MiB 安全解析（防路径穿越与符号链接逃逸）。
package market

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const (
	// MaxReadmeImageBytes 是 README 相对路径本地图片允许的最大字节数（5 MiB）。
	MaxReadmeImageBytes int64 = 5 * 1024 * 1024
	// DefaultHostSDKVersion 是当前 Plume 宿主内建的原生插件 SDK 语义版本。
	DefaultHostSDKVersion = "1.1.0"
)

// SDKCompatStatus 描述插件 dist/build.json 中记录的 SDK 版本与宿主版本的比对结果。
type SDKCompatStatus string

const (
	SDKCompatUnknown SDKCompatStatus = ""
	SDKCompatMatch   SDKCompatStatus = "match"
	SDKCompatOlder   SDKCompatStatus = "older"
	SDKCompatNewer   SDKCompatStatus = "newer"
)

// SDKCompatInfo 保存从 dist/build.json 读取到的 SDK 版本与非阻断分级提示。
type SDKCompatInfo struct {
	PluginSDK string          `json:"pluginSdk,omitempty"`
	HostSDK   string          `json:"hostSdk,omitempty"`
	Status    SDKCompatStatus `json:"status,omitempty"`
	Notice    string          `json:"notice,omitempty"`
}

// CheckSDKCompat 读取插件目录下 dist/build.json 的 sdkVersion 并与宿主 SDK 版本比对，
// 生成温和的新/旧版本提示信息，绝不因版本不同拒绝加载。
func CheckSDKCompat(pluginDir, hostSDK string) SDKCompatInfo {
	if strings.TrimSpace(pluginDir) == "" {
		return SDKCompatInfo{}
	}
	raw, err := os.ReadFile(filepath.Join(pluginDir, "dist", "build.json"))
	if err != nil || len(raw) == 0 {
		return SDKCompatInfo{}
	}
	var meta struct {
		SDKVersion string `json:"sdkVersion"`
		SDK        string `json:"sdk"`
	}
	if err := json.Unmarshal(raw, &meta); err != nil {
		return SDKCompatInfo{}
	}
	plugVer := strings.TrimSpace(meta.SDKVersion)
	if plugVer == "" {
		plugVer = strings.TrimSpace(meta.SDK)
	}
	if plugVer == "" {
		return SDKCompatInfo{}
	}
	if strings.TrimSpace(hostSDK) == "" {
		hostSDK = DefaultHostSDKVersion
	}
	cmp := compareSemverTriplet(plugVer, hostSDK)
	info := SDKCompatInfo{PluginSDK: plugVer, HostSDK: hostSDK}
	switch {
	case cmp == 0:
		info.Status = SDKCompatMatch
	case cmp < 0:
		info.Status = SDKCompatOlder
		info.Notice = fmt.Sprintf("基于较早 SDK v%s 构建（当前宿主 v%s），仍正常加载", plugVer, hostSDK)
	default:
		info.Status = SDKCompatNewer
		info.Notice = fmt.Sprintf("基于较新 SDK v%s 构建（当前宿主 v%s），部分新特性可能需更新 Plume", plugVer, hostSDK)
	}
	return info
}

// ResolveSafeReadmeImage 在插件目录内安全解析 README 引用的相对路径图片：
// 严格限制在 pluginDir 根内、拒绝路径穿越与符号链接、仅允许 PNG/JPEG/GIF/WebP/SVG 且大小 ≤ 5MiB。
func ResolveSafeReadmeImage(pluginDir, relPath string) ([]byte, string, error) {
	if strings.TrimSpace(pluginDir) == "" || strings.TrimSpace(relPath) == "" {
		return nil, "", errors.New("market: empty image path")
	}
	if strings.ContainsRune(relPath, '\x00') || filepath.IsAbs(relPath) || strings.HasPrefix(relPath, "/") || strings.HasPrefix(relPath, "\\") {
		return nil, "", errors.New("market: readme image must use relative path")
	}
	rootReal, err := filepath.EvalSymlinks(pluginDir)
	if err != nil {
		return nil, "", err
	}
	clean := filepath.Clean(filepath.Join(rootReal, filepath.FromSlash(relPath)))
	rel, err := filepath.Rel(rootReal, clean)
	if err != nil || rel == "." || strings.HasPrefix(rel, "..") {
		return nil, "", errors.New("market: readme image escapes plugin root")
	}
	linfo, err := os.Lstat(clean)
	if err != nil || !linfo.Mode().IsRegular() || linfo.Mode()&os.ModeSymlink != 0 {
		return nil, "", errors.New("market: readme image missing or symlink")
	}
	targetReal, err := filepath.EvalSymlinks(clean)
	if err != nil {
		return nil, "", err
	}
	if r2, err := filepath.Rel(rootReal, targetReal); err != nil || strings.HasPrefix(r2, "..") {
		return nil, "", errors.New("market: readme image symlink escape")
	}
	ext := strings.ToLower(filepath.Ext(targetReal))
	mimeType := readmeImageMIME(ext)
	if mimeType == "" {
		return nil, "", fmt.Errorf("market: unsupported readme image extension %q", ext)
	}
	if linfo.Size() <= 0 || linfo.Size() > MaxReadmeImageBytes {
		return nil, "", fmt.Errorf("market: readme image exceeds %d bytes limit", MaxReadmeImageBytes)
	}
	raw, err := os.ReadFile(targetReal)
	if err != nil {
		return nil, "", err
	}
	if int64(len(raw)) > MaxReadmeImageBytes {
		return nil, "", errors.New("market: readme image exceeds 5 MiB limit")
	}
	return raw, mimeType, nil
}

func readmeImageMIME(ext string) string {
	switch ext {
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".gif":
		return "image/gif"
	case ".webp":
		return "image/webp"
	case ".svg":
		return "image/svg+xml"
	default:
		return ""
	}
}

func compareSemverTriplet(a, b string) int {
	pa := parseSemverParts(a)
	pb := parseSemverParts(b)
	for i := 0; i < 3; i++ {
		if pa[i] < pb[i] {
			return -1
		}
		if pa[i] > pb[i] {
			return 1
		}
	}
	return 0
}

func parseSemverParts(v string) [3]int {
	v = strings.TrimPrefix(strings.TrimSpace(v), "v")
	if idx := strings.IndexAny(v, "-+"); idx >= 0 {
		v = v[:idx]
	}
	parts := strings.Split(v, ".")
	var out [3]int
	for i := 0; i < 3 && i < len(parts); i++ {
		if n, err := strconv.Atoi(parts[i]); err == nil {
			out[i] = n
		}
	}
	return out
}
