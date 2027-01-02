// local_inspect.go 实现本地/开发插件目录的唯一审阅真源：严格读取 ≤128 KiB 非软链 manifest.json，
// 经 pluginapi.ParseManifest 与宿主校验器（底层复用 trust.VerifyArtifactFile 与 trust.VerifyUIAssets）
// 核验当前平台产物与 UI 资产完整性及防软链穿越，返回不可变审阅元数据与 SHA-256 指纹；
// 并为市场安装流程提供按来源规则校验插件包的函数（core 不能反向依赖插件层，由这里提供）。
package pluginruntime

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/core/commands/market"
	pluginhost "plume/internal/plugin/host"
	"plume/internal/plugin/host/trust"
)

// ErrForbiddenTSXAPI 透传 trust 层统一的外部 TSX 模块禁用宿主 API 哨兵错误。
var ErrForbiddenTSXAPI = trust.ErrForbiddenTSXAPI

// IsTSXModuleAsset 透传 trust 层 TSX 脚本/JSON 资产筛选判定（避免壳层直引 plugin/host）。
func IsTSXModuleAsset(relPath string) bool { return trust.IsTSXModuleAsset(relPath) }

// ForbiddenTSXExports 透传 trust 层不给外部 TSX 模块用的 mygo/ui 导出名单。
func ForbiddenTSXExports() []string { return trust.ForbiddenTSXExports() }

// ValidateTSXModuleSource 透传 trust 层 TSX 模块静态安全扫描器（与 plume-plugin check 共享单一事实源）。
func ValidateTSXModuleSource(relPath string, raw []byte) error {
	return trust.ValidateTSXModuleSource(relPath, raw)
}

// LocalInspectResult 汇总本地插件目录经严格清单解析与产物/UI 资产核验后的不可变审阅元数据与 SHA-256 指纹。
type LocalInspectResult struct {
	Dir              string
	ID               string
	DisplayName      string
	Version          string
	Description      string
	Runtime          string
	ProtocolVersion  int
	ObserveAll       bool
	Capabilities     []string
	CapabilityScopes map[string]string
	Domains          []string
	Engines          []string
	ProcessBinaries  []string
	EnvNames         []string
	ManifestSHA256   string
	ArtifactPath     string
	ArtifactSHA256   string
	UIAssetsDigest   string
	HasSettings      bool
}

// InspectLocalDir 严格校验指定本地插件目录的 manifest.json、当前平台产物与 uiAssets 完整性，
// 拒绝目录或任意子路径中的符号链接与路径穿越，绝不启动外部子进程。
func InspectLocalDir(dir string) (LocalInspectResult, error) {
	trimmed := strings.TrimSpace(dir)
	if trimmed == "" {
		return LocalInspectResult{}, pluginapi.NewError(pluginapi.CodeInvalidManifest, "plugin directory path is empty")
	}
	cleanDir := filepath.Clean(trimmed)
	dirInfo, err := os.Lstat(cleanDir)
	if err != nil {
		return LocalInspectResult{}, pluginapi.NewError(pluginapi.CodeInvalidManifest, fmt.Sprintf("plugin directory unavailable: %v", err))
	}
	if dirInfo.Mode()&os.ModeSymlink != 0 {
		return LocalInspectResult{}, pluginapi.NewError(pluginapi.CodeUntrusted, "plugin directory must not be a symlink")
	}
	if !dirInfo.IsDir() {
		return LocalInspectResult{}, pluginapi.NewError(pluginapi.CodeInvalidManifest, "plugin path is not a directory")
	}

	rawManifest, err := readLocalManifestNoSymlink(filepath.Join(cleanDir, "manifest.json"))
	if err != nil {
		return LocalInspectResult{}, err
	}
	manifestSum := sha256.Sum256(rawManifest)
	manifestSHA := hex.EncodeToString(manifestSum[:])

	manifest, err := pluginapi.ParseManifest(rawManifest)
	if err != nil {
		return LocalInspectResult{}, err
	}
	if pluginapi.IsBuiltinNamespace(manifest.ID) {
		return LocalInspectResult{}, pluginapi.NewError(pluginapi.CodeInvalidManifest, "external plugin cannot occupy reserved plume.* namespace")
	}
	if _, err := pluginapi.Negotiate(pluginapi.HostAPIRange, manifest.API); err != nil {
		return LocalInspectResult{}, err
	}

	// 复用宿主 OriginLocal 完整性核验（内部直接执行清单解析、防软链及 trust.VerifyArtifactFile / trust.VerifyUIAssets）。
	verified, verifyErr := pluginhost.NewVerifier().VerifyForOrigin(pluginhost.OriginLocal, cleanDir, rawManifest, nil, pluginhost.TrustPolicy{})
	if verifyErr != nil {
		return LocalInspectResult{}, verifyErr
	}
	if verified.ArtifactSHA256 == "" {
		return LocalInspectResult{}, pluginapi.NewError(pluginapi.CodeUntrusted, "plugin artifact verification failed")
	}

	artPath := resolveLocalArtifactPath(manifest)
	caps, capScopes, domains, binaries := collectManifestCapabilities(manifest.Capabilities)
	engines := collectManifestEngines(manifest.Engines)
	obsScope, _ := pluginapi.ResolveSessionObserve(manifest.Capabilities)
	displayName := strings.TrimSpace(manifest.DisplayName)
	if displayName == "" {
		displayName = manifest.ID
	}
	return LocalInspectResult{
		Dir:              cleanDir,
		ID:               manifest.ID,
		DisplayName:      displayName,
		Version:          manifest.Version,
		Description:      manifest.Description,
		Runtime:          string(manifest.Runtime),
		ProtocolVersion:  manifest.ManifestVersion,
		ObserveAll:       obsScope == pluginapi.SessionObserveAll,
		Capabilities:     caps,
		CapabilityScopes: capScopes,
		Domains:          domains,
		Engines:          engines,
		ProcessBinaries:  binaries,
		EnvNames:         manifest.Env,
		ManifestSHA256:   manifestSHA,
		ArtifactPath:     artPath,
		ArtifactSHA256:   verified.ArtifactSHA256,
		UIAssetsDigest:   verified.UIAssetsDigest,
		HasSettings:      hasManifestSettingsSlot(manifest.UISlots),
	}, nil
}

// VerifyMarketPackage 按正式发行公钥表完整校验一个待安装或已安装的市场插件目录，返回包内清单里的真实权限。
func VerifyMarketPackage(dir string, origin market.PluginOrigin) (market.PluginPackage, error) {
	return verifyMarketPackage(dir, origin, pluginhost.ReleaseTrustPolicy())
}

func verifyMarketPackage(dir string, origin market.PluginOrigin, policy pluginhost.TrustPolicy) (market.PluginPackage, error) {
	found := trust.InspectPackageDir(dir, pluginhost.PluginOrigin(origin), policy, pluginapi.HostAPIRange)
	if found.Disabled() {
		return market.PluginPackage{}, errors.New(found.DisabledReason)
	}
	m := found.Manifest
	return market.PluginPackage{
		ID:          m.ID,
		Version:     m.Version,
		DisplayName: strings.TrimSpace(m.DisplayName),
		Permissions: marketPermissions(m),
	}, nil
}

func marketPermissions(m pluginapi.Manifest) market.PluginPermissions {
	_, _, domains, binaries := collectManifestCapabilities(m.Capabilities)
	perms := market.PluginPermissions{
		Domains:  domains,
		Binaries: binaries,
		Engines:  collectManifestEngines(m.Engines),
		Env:      m.Env,
	}
	for _, g := range m.Capabilities {
		perms.Capabilities = append(perms.Capabilities, market.PluginCapability{
			Name:  string(g.Name),
			Scope: strings.ToLower(strings.TrimSpace(g.Scope)),
		})
	}
	return perms
}

func readLocalManifestNoSymlink(path string) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidManifest, fmt.Sprintf("manifest.json unavailable: %v", err))
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return nil, pluginapi.NewError(pluginapi.CodeUntrusted, "manifest.json must not be a symlink")
	}
	if !info.Mode().IsRegular() {
		return nil, pluginapi.NewError(pluginapi.CodeUntrusted, "manifest.json must be a regular file")
	}
	if info.Size() > pluginapi.MaxManifestBytes {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidManifest, fmt.Sprintf("manifest.json exceeds %d byte limit", pluginapi.MaxManifestBytes))
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidManifest, fmt.Sprintf("open manifest.json: %v", err))
	}
	defer func() { _ = f.Close() }()

	fi, err := f.Stat()
	if err != nil {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidManifest, fmt.Sprintf("stat manifest.json: %v", err))
	}
	if !fi.Mode().IsRegular() || fi.Size() > pluginapi.MaxManifestBytes {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidManifest, "manifest.json changed or exceeds 128 KiB limit")
	}
	raw, err := io.ReadAll(io.LimitReader(f, pluginapi.MaxManifestBytes+1))
	if err != nil {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidManifest, fmt.Sprintf("read manifest.json: %v", err))
	}
	if int64(len(raw)) > pluginapi.MaxManifestBytes {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidManifest, fmt.Sprintf("manifest.json exceeds %d byte limit", pluginapi.MaxManifestBytes))
	}
	return raw, nil
}

func resolveLocalArtifactPath(m pluginapi.Manifest) string {
	return m.Artifacts[pluginhost.CurrentPlatform()].Path
}

func collectManifestCapabilities(grants []pluginapi.CapabilityGrant) (caps []string, scopes map[string]string, domains, binaries []string) {
	if len(grants) == 0 {
		return nil, nil, nil, nil
	}
	caps = make([]string, 0, len(grants))
	domainSet := make(map[string]struct{})
	binarySet := make(map[string]struct{})
	for _, g := range grants {
		if name := strings.TrimSpace(string(g.Name)); name != "" {
			caps = append(caps, name)
			if sc := strings.ToLower(strings.TrimSpace(g.Scope)); sc != "" {
				if scopes == nil {
					scopes = make(map[string]string)
				}
				scopes[name] = sc
			}
		}
		for _, d := range g.Domains {
			if clean := strings.TrimSpace(d); clean != "" {
				domainSet[clean] = struct{}{}
			}
		}
		if g.Name == pluginapi.CapProcessStdio {
			for _, b := range g.Binaries {
				if clean := strings.TrimSpace(b); clean != "" {
					binarySet[clean] = struct{}{}
				}
			}
		}
	}
	if len(caps) == 0 {
		caps = nil
	}
	domains = sortedStringSet(domainSet)
	binaries = sortedStringSet(binarySet)
	return caps, scopes, domains, binaries
}

func sortedStringSet(set map[string]struct{}) []string {
	if len(set) == 0 {
		return nil
	}
	out := make([]string, 0, len(set))
	for item := range set {
		out = append(out, item)
	}
	sort.Strings(out)
	return out
}

func collectManifestEngines(engines []pluginapi.EngineDecl) []string {
	if len(engines) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(engines))
	out := make([]string, 0, len(engines))
	for _, eng := range engines {
		id := strings.TrimSpace(eng.ID)
		disp := strings.TrimSpace(eng.DisplayName)
		label := id
		if disp != "" && disp != id {
			if id != "" {
				label = disp + " (" + id + ")"
			} else {
				label = disp
			}
		}
		if label == "" {
			continue
		}
		if _, dup := seen[label]; dup {
			continue
		}
		seen[label] = struct{}{}
		out = append(out, label)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func hasManifestSettingsSlot(slots []pluginapi.UISlotDecl) bool {
	for _, s := range slots {
		if s.Kind == pluginapi.UISlotSettings || s.Kind == pluginapi.UISlotNativeSettings {
			return true
		}
	}
	return false
}
