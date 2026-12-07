// spawn_paths.go 实现受控子进程的 ~/ 写白名单安全展开、${PLUME_TEMP_DIR} 参数注入与私有临时目录受控种子文件拷贝。
package procstdio

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"plume/internal/core/workspace"
)

const (
	// TempDirArgPlaceholder 是启用 TempDir 后可在 SpawnRequest.Args 中使用的宿主私有临时目录占位符。
	TempDirArgPlaceholder = "${PLUME_TEMP_DIR}"

	maxTempDirSeedFiles = 8
	maxTempDirSeedBytes = 256 * 1024
)

// TempDirSeedFile 描述在启用 TempDir 时由宿主从用户目录下非受保护只读配置复制到私有临时目录的单个小文件。
type TempDirSeedFile struct {
	Source string `json:"source"`
	Target string `json:"target"`
}

var spawnUserHomeDir = os.UserHomeDir

func collectProtectedGuardPaths(dataDir, homeDir string) []string {
	var protected []string
	if trimmed := strings.TrimSpace(dataDir); trimmed != "" {
		protected = append(protected, workspace.Canonical(trimmed))
	}
	if strings.TrimSpace(homeDir) != "" {
		hc := workspace.Canonical(homeDir)
		for _, sub := range protectedHomeSubdirs {
			protected = append(protected, filepath.Join(hc, sub))
		}
		for _, file := range protectedHomeRCFiles {
			protected = append(protected, filepath.Join(hc, file))
		}
	}
	return protected
}

func resolveHomeSubpathLexical(raw, homeDir, field string) (string, error) {
	if raw == "" || strings.TrimSpace(raw) != raw || strings.ContainsAny(raw, "\x00\r\n") {
		return "", pluginapi.NewError(pluginapi.CodeInvalidArgument, fmt.Sprintf("%s entry %q contains invalid characters", field, raw))
	}
	if !strings.HasPrefix(raw, "~/") && !strings.HasPrefix(raw, `~\`) {
		return "", pluginapi.NewError(pluginapi.CodeInvalidArgument, fmt.Sprintf("%s entry %q must use ~/ subpath", field, raw))
	}
	rel := strings.ReplaceAll(raw[2:], `\`, "/")
	if rel == "" {
		return "", pluginapi.NewError(pluginapi.CodeInvalidArgument, fmt.Sprintf("%s entry %q must name a path under home", field, raw))
	}
	for _, seg := range strings.Split(rel, "/") {
		if seg == ".." {
			return "", pluginapi.NewError(pluginapi.CodeInvalidArgument, fmt.Sprintf("%s entry %q must not contain .. segments", field, raw))
		}
	}
	if strings.TrimSpace(homeDir) == "" {
		return "", pluginapi.NewError(pluginapi.CodeHandlerError, "failed to resolve host user home directory")
	}
	hc := workspace.Canonical(homeDir)
	joined := filepath.Clean(filepath.Join(hc, filepath.FromSlash(rel)))
	if !lexicalWithinStrict(hc, joined) {
		return "", pluginapi.NewError(pluginapi.CodePermissionDenied, fmt.Sprintf("%s entry %q cannot target user home root or escape home", field, raw))
	}
	return joined, nil
}

func lexicalWithinOrEqual(base, target string) bool {
	rel, err := filepath.Rel(filepath.Clean(base), filepath.Clean(target))
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel))
}

func lexicalWithinStrict(base, target string) bool {
	rel, err := filepath.Rel(filepath.Clean(base), filepath.Clean(target))
	if err != nil {
		return false
	}
	return rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

func resolveHomeSubpath(raw, homeDir, field string) (string, error) {
	joined, err := resolveHomeSubpathLexical(raw, homeDir, field)
	if err != nil {
		return "", err
	}
	hc := workspace.Canonical(homeDir)
	canon := workspace.Canonical(joined)
	// 严禁经符号链接展开后回落为整个主目录或逃逸出主目录。
	if canon == hc || !workspace.WithinOrIs(hc, canon) {
		return "", pluginapi.NewError(pluginapi.CodePermissionDenied, fmt.Sprintf("%s entry %q cannot target user home root or escape home", field, raw))
	}
	return canon, nil
}

func resolveAllowWriteDirEntry(raw, homeDir string) (string, error) {
	if raw == "" || strings.TrimSpace(raw) != raw || strings.ContainsAny(raw, "\x00\r\n") {
		return "", pluginapi.NewError(pluginapi.CodeInvalidArgument, fmt.Sprintf("allowWriteDirs entry %q must be a valid absolute path", raw))
	}
	if raw == "~" || strings.HasPrefix(raw, "~/") || strings.HasPrefix(raw, `~\`) {
		return resolveHomeSubpath(raw, homeDir, "allowWriteDirs")
	}
	if !filepath.IsAbs(raw) {
		return "", pluginapi.NewError(pluginapi.CodeInvalidArgument, fmt.Sprintf("allowWriteDirs entry %q must be a valid absolute path", raw))
	}
	return workspace.Canonical(raw), nil
}

func validateAllowWriteDirs(dirs []string, dataDir string) ([]string, error) {
	if len(dirs) == 0 {
		return nil, nil
	}
	homeDir, _ := spawnUserHomeDir()
	protected := collectProtectedGuardPaths(dataDir, homeDir)

	out := make([]string, 0, len(dirs))
	for _, raw := range dirs {
		canon, err := resolveAllowWriteDirEntry(raw, homeDir)
		if err != nil {
			return nil, err
		}
		for _, guard := range protected {
			// 双向检查：既禁止目标落入受保护目录内，也禁止目标作为祖先目录包含受保护路径。
			if workspace.WithinOrIs(guard, canon) || workspace.WithinOrIs(canon, guard) {
				return nil, pluginapi.NewError(pluginapi.CodePermissionDenied, fmt.Sprintf("allowWriteDirs entry %q overlaps protected path", raw))
			}
		}
		out = append(out, canon)
	}
	return out, nil
}

func expandTempDirInArgs(args []string, tempDir string) ([]string, error) {
	if len(args) == 0 {
		return nil, nil
	}
	out := make([]string, len(args))
	for i, arg := range args {
		if strings.Contains(arg, TempDirArgPlaceholder) {
			if tempDir == "" {
				return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "args reference ${PLUME_TEMP_DIR} without tempDir=true")
			}
			out[i] = strings.ReplaceAll(arg, TempDirArgPlaceholder, tempDir)
		} else {
			out[i] = arg
		}
	}
	return out, nil
}

func seedTempDirFiles(tempDir string, seeds []TempDirSeedFile, dataDir string) error {
	if len(seeds) == 0 {
		return nil
	}
	if tempDir == "" {
		return pluginapi.NewError(pluginapi.CodeInvalidArgument, "tempDirSeedFiles requires tempDir=true")
	}
	if len(seeds) > maxTempDirSeedFiles {
		return pluginapi.NewError(pluginapi.CodeInvalidArgument, fmt.Sprintf("tempDirSeedFiles exceeds limit %d", maxTempDirSeedFiles))
	}
	homeDir, err := spawnUserHomeDir()
	if err != nil || strings.TrimSpace(homeDir) == "" {
		return pluginapi.NewError(pluginapi.CodeHandlerError, "failed to resolve host user home directory for tempDirSeedFiles")
	}
	hc := workspace.Canonical(homeDir)
	protected := collectProtectedGuardPaths(dataDir, hc)

	for _, seed := range seeds {
		if !pluginapi.IsSafeRelativePath(seed.Target) {
			return pluginapi.NewError(pluginapi.CodeInvalidArgument, fmt.Sprintf("tempDirSeedFiles target %q must be a safe relative path", seed.Target))
		}
		srcLex, err := resolveHomeSubpathLexical(seed.Source, hc, "tempDirSeedFiles")
		if err != nil {
			return err
		}
		for _, guard := range protected {
			if lexicalWithinOrEqual(guard, srcLex) || lexicalWithinOrEqual(srcLex, guard) {
				return pluginapi.NewError(pluginapi.CodePermissionDenied, fmt.Sprintf("tempDirSeedFiles source %q overlaps protected path", seed.Source))
			}
		}
		// copySeedFileNoSymlink 逐段检查无符号链接，命中软链时安全跳过而不阻断探测流程。
		copySeedFileNoSymlink(hc, srcLex, filepath.Join(tempDir, filepath.FromSlash(seed.Target)))
	}
	return nil
}

// copySeedFileNoSymlink 逐段检查无符号链接后将不超过上限的普通文件只读复制到私有临时目录，缺失或超限时安全跳过。
func copySeedFileNoSymlink(homeRoot, srcPath, dstPath string) {
	rel, err := filepath.Rel(homeRoot, srcPath)
	if err != nil || rel == "." || strings.HasPrefix(rel, "..") {
		return
	}
	cur := homeRoot
	parts := strings.Split(filepath.ToSlash(rel), "/")
	var srcModTime time.Time
	for i, part := range parts {
		if part == "" || part == "." || part == ".." {
			return
		}
		cur = filepath.Join(cur, part)
		info, lerr := os.Lstat(cur)
		if lerr != nil || info.Mode()&os.ModeSymlink != 0 {
			return
		}
		if i < len(parts)-1 {
			if !info.IsDir() {
				return
			}
			continue
		}
		if !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > maxTempDirSeedBytes {
			return
		}
		srcModTime = info.ModTime()
	}

	in, err := os.Open(srcPath)
	if err != nil {
		return
	}
	defer in.Close()
	data, err := io.ReadAll(io.LimitReader(in, maxTempDirSeedBytes+1))
	if err != nil || len(data) == 0 || len(data) > maxTempDirSeedBytes {
		return
	}
	if err := os.MkdirAll(filepath.Dir(dstPath), 0o700); err != nil {
		return
	}
	if err := os.WriteFile(dstPath, data, 0o600); err != nil {
		return
	}
	if runtime.GOOS != "windows" {
		// 确保副本严格为仅属主可读写的 0600 权限。
		_ = os.Chmod(dstPath, 0o600)
	}
	if !srcModTime.IsZero() {
		// 保留源 mtime，供 agy 依据 cache/antigravity-keyring-unavailable 等标记文件时效判断。
		_ = os.Chtimes(dstPath, srcModTime, srcModTime)
	}
}
