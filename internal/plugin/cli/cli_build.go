// cli_build.go 实现 plume-plugin build 命令分发、构建元信息写入与 ui/ 静态资产扫描回写。
package plugincli

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"

	"github.com/wJiaaa/plume/pkg/pluginapi"
)

type buildMetaFile struct {
	SDKVersion string `json:"sdkVersion"`
	Runtime    string `json:"runtime"`
	Target     string `json:"target"`
	Artifact   string `json:"artifact"`
	SHA256     string `json:"sha256,omitempty"`
	BuiltAt    string `json:"builtAt"`
}

func marshalBuildMeta(meta buildMetaFile) ([]byte, error) {
	raw, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(raw, '\n'), nil
}

func cmdBuild(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("build", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	goos := fs.String("os", runtime.GOOS, "target GOOS")
	goarch := fs.String("arch", runtime.GOARCH, "target GOARCH")
	sdkVer := fs.String("sdk-version", DefaultSDKVersion, "recorded SDK version in dist/build.json")
	if err := fs.Parse(args); err != nil {
		return err
	}
	dir := "."
	if fs.NArg() > 0 {
		dir = fs.Arg(0)
	}
	absDir, err := filepath.Abs(dir)
	if err != nil {
		return err
	}

	targetOS := strings.TrimSpace(*goos)
	targetArch := strings.TrimSpace(*goarch)
	target := targetOS + "-" + targetArch
	if !isAllowedBuildTarget(target) {
		return fmt.Errorf("不支持的目标平台 %q（仅允许 darwin/linux/windows × amd64/arm64）", target)
	}
	sdkVersion := strings.TrimSpace(*sdkVer)
	if sdkVersion == "" {
		sdkVersion = DefaultSDKVersion
	}

	m, _, err := readManifestFromDir(absDir)
	if err != nil {
		return err
	}
	if m.Runtime != pluginapi.RuntimeNativeBin {
		return fmt.Errorf("不支持的插件运行轨道 %q", m.Runtime)
	}
	return buildNativeBinPlugin(absDir, m, targetOS, targetArch, sdkVersion, stdout, stderr)
}

func writeUpdatedManifestAndBuildMeta(absDir string, m pluginapi.Manifest, meta buildMetaFile) error {
	if err := m.Validate(); err != nil {
		return fmt.Errorf("更新后的 manifest.json 未通过规范校验：%w", err)
	}
	updatedManifest, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	updatedManifest = append(updatedManifest, '\n')
	if err := writeFileAtomic(filepath.Join(absDir, "manifest.json"), updatedManifest, 0o600); err != nil {
		return err
	}
	metaRaw, err := marshalBuildMeta(meta)
	if err != nil {
		return err
	}
	return writeFileAtomic(filepath.Join(absDir, "dist", "build.json"), metaRaw, 0o600)
}

func scanUIAssets(absDir string) ([]pluginapi.AssetDigest, error) {
	uiRoot := filepath.Join(absDir, "ui")
	info, err := os.Lstat(uiRoot)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return nil, errors.New("ui 必须是普通非符号链接目录")
	}

	var assets []pluginapi.AssetDigest
	var totalBytes int64
	err = filepath.WalkDir(uiRoot, func(path string, d os.DirEntry, walkErr error) error {
		if walkErr != nil || path == uiRoot {
			return walkErr
		}
		relFromUI, err := filepath.Rel(uiRoot, path)
		if err != nil {
			return err
		}
		slash := "ui/" + filepath.ToSlash(relFromUI)
		if d.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("ui 目录禁止包含符号链接：%s", slash)
		}
		if d.IsDir() {
			if strings.HasPrefix(d.Name(), ".") {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Name() == ".DS_Store" {
			return nil
		}
		if !d.Type().IsRegular() || !pluginapi.IsSafeRelativePath(slash) {
			return fmt.Errorf("ui 目录存在非法资源：%s", slash)
		}
		sha, size, err := fileSHA256AndSize(path)
		if err != nil {
			return err
		}
		totalBytes += size
		if totalBytes > pluginapi.MaxUIAssetsTotalBytes {
			return errors.New("ui 静态资源总大小超过 32 MiB 上限")
		}
		assets = append(assets, pluginapi.AssetDigest{Path: slash, SHA256: sha, Size: size})
		if len(assets) > pluginapi.MaxUIAssetsPerManifest {
			return fmt.Errorf("ui 静态资源文件数超过 %d 上限", pluginapi.MaxUIAssetsPerManifest)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Slice(assets, func(i, j int) bool { return assets[i].Path < assets[j].Path })
	return assets, nil
}
