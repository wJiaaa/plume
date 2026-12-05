package trust

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"

	"github.com/wJiaaa/plume/pkg/pluginapi"
)

const (
	// MaxDiscoveredPlugins 是单个插件安装根目录允许扫描的最大条目数。
	MaxDiscoveredPlugins = 128
	// MaxBinaryBytes 是单个原生插件二进制文件的大小上限（256 MiB）。
	MaxBinaryBytes int64 = 256 * 1024 * 1024
)

// CurrentPlatform 返回当前宿主运行的 GOOS-GOARCH 平台键。
func CurrentPlatform() string {
	return runtime.GOOS + "-" + runtime.GOARCH
}

// PluginStatus 表示目录项当前的可用状态。
type PluginStatus string

const (
	StatusEnabled  PluginStatus = "enabled"
	StatusDisabled PluginStatus = "disabled"
)

// QualifiedTool 表示经宿主命名空间限定（pluginID/localName）的可调用工具元数据。
type QualifiedTool struct {
	QualifiedName string
	PluginID      string
	LocalName     string
	Def           pluginapi.ToolDef
	Builtin       bool
}

// PluginEntry 是 Catalog 中暴露给上层的不可变插件条目快照。
type PluginEntry struct {
	ID             string
	Version        string
	DisplayName    string
	Builtin        bool
	Status         PluginStatus
	DisabledCode   pluginapi.Code
	DisabledReason string
	Generation     string
	Tools          []QualifiedTool
	Hooks          []pluginapi.Hook
	Capabilities   []pluginapi.Capability
}

// Catalog 是 Host.List / Host.Refresh 返回的不可变只读索引快照。
type Catalog struct {
	Plugins     []PluginEntry
	Tools       []QualifiedTool
	SnapshotSeq uint64
}

type DiscoveredPlugin struct {
	DirName        string
	DirPath        string
	ID             string
	Manifest       pluginapi.Manifest
	ManifestSHA256 string
	Artifact       pluginapi.Artifact
	Generation     string
	KeyID          string
	Unsigned       bool
	DisabledCode   pluginapi.Code
	DisabledReason string
}

func (d *DiscoveredPlugin) Disabled() bool {
	return d.DisabledCode != ""
}

// DiscoverPlugins 仅扫描 pluginsRoot 的一级真实目录，不扫描 cwd、PATH、~/.plume 或网络，绝不启动进程。
func DiscoverPlugins(pluginsRoot string, verifier Verifier, policy TrustPolicy, hostAPI pluginapi.VersionRange, target string) ([]*DiscoveredPlugin, error) {
	if pluginsRoot == "" {
		return nil, nil
	}
	info, err := os.Lstat(pluginsRoot)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return nil, pluginapi.NewError(pluginapi.CodeUntrusted, "plugins root must not be a symlink")
	}
	if !info.IsDir() {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidManifest, "plugins root is not a directory")
	}

	entries, err := os.ReadDir(pluginsRoot)
	if err != nil {
		return nil, err
	}
	if len(entries) > MaxDiscoveredPlugins {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidManifest, fmt.Sprintf("plugins directory exceeds limit of %d entries", MaxDiscoveredPlugins))
	}

	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	var out []*DiscoveredPlugin
	for _, de := range entries {
		name := de.Name()
		if strings.HasPrefix(name, ".") {
			// 跳过点开头隐藏目录与原子替换临时备份（如 .DS_Store / .bak-*）。
			continue
		}
		fullPath := filepath.Join(pluginsRoot, name)
		linfo, lerr := os.Lstat(fullPath)
		if lerr != nil {
			out = append(out, &DiscoveredPlugin{
				DirName:        name,
				ID:             name,
				DirPath:        fullPath,
				DisabledCode:   pluginapi.CodeUntrusted,
				DisabledReason: "failed to stat plugin entry",
			})
			continue
		}
		if linfo.Mode()&os.ModeSymlink != 0 {
			out = append(out, &DiscoveredPlugin{
				DirName:        name,
				ID:             name,
				DirPath:        fullPath,
				DisabledCode:   pluginapi.CodeUntrusted,
				DisabledReason: "symlink plugin directory is forbidden",
			})
			continue
		}
		if !linfo.IsDir() {
			// 跳过根目录下的非目录杂项（例如 .DS_Store）。
			continue
		}
		out = append(out, inspectPluginDir(name, fullPath, verifier, policy, hostAPI, target))
	}
	return out, nil
}

func inspectPluginDir(dirName, dirPath string, verifier Verifier, policy TrustPolicy, hostAPI pluginapi.VersionRange, target string) *DiscoveredPlugin {
	cand := &DiscoveredPlugin{
		DirName: dirName,
		DirPath: dirPath,
		ID:      dirName,
	}

	manifestPath := filepath.Join(dirPath, "manifest.json")
	rawManifest, err := readBoundedRegularFile(manifestPath, pluginapi.MaxManifestBytes)
	if err != nil {
		cand.DisabledCode = CodeFromErr(err, pluginapi.CodeInvalidManifest)
		cand.DisabledReason = err.Error()
		return cand
	}

	sigPath := filepath.Join(dirPath, "manifest.sig")
	var sigBytes []byte
	sigInfo, sigStatErr := os.Lstat(sigPath)
	if sigStatErr != nil {
		if !os.IsNotExist(sigStatErr) {
			cand.DisabledCode = pluginapi.CodeUntrusted
			cand.DisabledReason = "failed to stat manifest.sig"
			return cand
		}
		// 缺失签名：sigBytes 保持 nil，交给 Verifier.Verify 按策略判定。
		sigBytes = nil
	} else {
		if sigInfo.Mode()&os.ModeSymlink != 0 || !sigInfo.Mode().IsRegular() {
			cand.DisabledCode = pluginapi.CodeUntrusted
			cand.DisabledReason = "manifest.sig must be a regular file, not a symlink"
			return cand
		}
		sigBytes, err = readBoundedRegularFile(sigPath, MaxSignatureBytes)
		if err != nil {
			cand.DisabledCode = pluginapi.CodeUntrusted
			cand.DisabledReason = err.Error()
			return cand
		}
		if sigBytes == nil {
			// 空文件仍代表存在坏签名，绝不当作缺失签名。
			sigBytes = []byte{}
		}
	}

	verified, err := verifier.Verify(rawManifest, sigBytes, policy)
	if err != nil {
		cand.DisabledCode = CodeFromErr(err, pluginapi.CodeUntrusted)
		cand.DisabledReason = err.Error()
		return cand
	}
	cand.Manifest = verified.Manifest
	cand.ManifestSHA256 = verified.ManifestSHA256
	cand.KeyID = verified.KeyID
	cand.Unsigned = verified.Unsigned

	if dirName != verified.Manifest.ID {
		// 保持 cand.ID = dirName，防止恶意目录伪造其他合法插件 ID 造成索引碰撞。
		cand.DisabledCode = pluginapi.CodeInvalidManifest
		cand.DisabledReason = fmt.Sprintf("directory name %q does not match manifest id %q", dirName, verified.Manifest.ID)
		return cand
	}
	cand.ID = verified.Manifest.ID
	if pluginapi.IsBuiltinNamespace(verified.Manifest.ID) {
		cand.DisabledCode = pluginapi.CodeInvalidManifest
		cand.DisabledReason = "external plugin cannot occupy reserved plume.* namespace"
		return cand
	}
	if _, err := pluginapi.Negotiate(hostAPI, verified.Manifest.API); err != nil {
		cand.DisabledCode = pluginapi.CodeIncompatible
		cand.DisabledReason = err.Error()
		return cand
	}
	art, ok := verified.Manifest.Artifacts[target]
	if !ok {
		cand.DisabledCode = pluginapi.CodeIncompatible
		cand.DisabledReason = fmt.Sprintf("manifest has no artifact for target %s", target)
		return cand
	}
	if err := CheckArtifactPathNoSymlink(dirPath, art.Path); err != nil {
		cand.DisabledCode = CodeFromErr(err, pluginapi.CodeUntrusted)
		cand.DisabledReason = err.Error()
		return cand
	}
	cand.Artifact = art
	cand.Generation = verified.ManifestSHA256 + ":" + art.SHA256
	return cand
}

func readBoundedRegularFile(path string, maxBytes int64) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return nil, pluginapi.NewError(pluginapi.CodeUntrusted, "symlink file is forbidden")
	}
	if !info.Mode().IsRegular() {
		return nil, pluginapi.NewError(pluginapi.CodeUntrusted, "non-regular file is forbidden")
	}
	if info.Size() > maxBytes {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidManifest, fmt.Sprintf("file exceeds %d byte limit", maxBytes))
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() || fi.Size() > maxBytes {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidManifest, "file changed or exceeds limit")
	}
	data, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maxBytes {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidManifest, fmt.Sprintf("file exceeds %d byte limit", maxBytes))
	}
	return data, nil
}

// CheckArtifactPathNoSymlink 逐段检查 relPath，禁止绝对路径、.. 与任意层级符号链接，确认末端为合法大小普通文件。
func CheckArtifactPathNoSymlink(baseDir, relPath string) error {
	if relPath == "" || strings.HasPrefix(relPath, "/") || strings.Contains(relPath, "\\") {
		return pluginapi.NewError(pluginapi.CodeUntrusted, "artifact path must be a relative slash path")
	}
	parts := strings.Split(relPath, "/")
	cur := baseDir
	for i, part := range parts {
		if part == "" || part == "." || part == ".." {
			return pluginapi.NewError(pluginapi.CodeUntrusted, "artifact path contains forbidden traversal segment")
		}
		cur = filepath.Join(cur, part)
		info, err := os.Lstat(cur)
		if err != nil {
			return pluginapi.NewError(pluginapi.CodeInvalidManifest, fmt.Sprintf("artifact path unavailable: %v", err))
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return pluginapi.NewError(pluginapi.CodeUntrusted, "artifact path contains symlink")
		}
		isLast := i == len(parts)-1
		if !isLast {
			if !info.IsDir() {
				return pluginapi.NewError(pluginapi.CodeUntrusted, "artifact intermediate path is not a directory")
			}
		} else {
			if !info.Mode().IsRegular() {
				return pluginapi.NewError(pluginapi.CodeUntrusted, "artifact target is not a regular file")
			}
			if info.Size() <= 0 || info.Size() > MaxBinaryBytes {
				return pluginapi.NewError(pluginapi.CodeInvalidManifest, "artifact binary size out of bounds")
			}
		}
	}
	return nil
}

func CodeFromErr(err error, fallback pluginapi.Code) pluginapi.Code {
	var perr *pluginapi.Error
	if errors.As(err, &perr) && pluginapi.ValidCode(perr.Code) {
		return perr.Code
	}
	return fallback
}
