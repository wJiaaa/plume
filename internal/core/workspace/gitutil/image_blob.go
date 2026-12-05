// image_blob.go 提供图片 Diff 前后字节安全读取（4MiB 上限）、$HOME/dotfiles 风险仓检测与 worktree 安全命令透传。
package gitutil

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"plume/internal/infra/locales"
)

// MaxDiffImageBytes 限制 Git 图片视觉 Diff 单侧最大字节数（4 MiB）。
const MaxDiffImageBytes = maxDiffFileBytes

// RiskyRepoKind 标识高风险仓库类型，命中时 Git 面板展示风险提示并跳过自动静默 fetch。
type RiskyRepoKind string

const (
	// RiskyRepoNone 表示常规项目仓库，无家目录或 dotfiles 风险。
	RiskyRepoNone RiskyRepoKind = ""
	// RiskyRepoHome 表示仓库工作树根直接落在了用户家目录（$HOME）或其祖先目录。
	RiskyRepoHome RiskyRepoKind = "home"
	// RiskyRepoDotfiles 表示仓库为家目录下的 dotfiles 配置仓库。
	RiskyRepoDotfiles RiskyRepoKind = "dotfiles"
)

// ImageDiffData 封装单个图片文件改动前后的原始字节、体量与超限/存在标记。
type ImageDiffData struct {
	OldBytes    []byte
	NewBytes    []byte
	OldSize     int64
	NewSize     int64
	OldExists   bool
	NewExists   bool
	OldTooLarge bool
	NewTooLarge bool
}

// IsDiffImagePath 判断路径扩展名是否属于 Git 面板支持内联视觉 Diff 的图片格式。
func IsDiffImagePath(path string) bool {
	switch strings.ToLower(filepath.Ext(strings.TrimSpace(path))) {
	case ".png", ".jpg", ".jpeg", ".webp", ".gif", ".bmp", ".ico":
		return true
	default:
		return false
	}
}

// LoadChangeImageDiff 安全读取工作区/暂存区图片改动前后的原始字节（遵守 4MiB 上限与安全只读参数）。
func LoadChangeImageDiff(ctx context.Context, root string, change FileChange, staged bool) (ImageDiffData, error) {
	if !IsDiffImagePath(change.Path) {
		return ImageDiffData{}, nil
	}
	var out ImageDiffData
	if staged {
		oldPath := change.Path
		if change.OldPath != "" {
			oldPath = change.OldPath
		}
		if change.Index != 'A' {
			b, exists, tooLarge, sz, err := readGitObjectBytes(ctx, root, "HEAD:"+oldPath)
			if err != nil {
				return ImageDiffData{}, err
			}
			out.OldBytes, out.OldExists, out.OldTooLarge, out.OldSize = b, exists, tooLarge, sz
		}
		if change.Index != 'D' {
			b, exists, tooLarge, sz, err := readGitObjectBytes(ctx, root, ":"+change.Path)
			if err != nil {
				return ImageDiffData{}, err
			}
			out.NewBytes, out.NewExists, out.NewTooLarge, out.NewSize = b, exists, tooLarge, sz
		}
		return out, nil
	}

	if !change.Untracked {
		b, exists, tooLarge, sz, err := readGitObjectBytes(ctx, root, ":"+change.Path)
		if err != nil {
			return ImageDiffData{}, err
		}
		if !exists {
			b, exists, tooLarge, sz, err = readGitObjectBytes(ctx, root, "HEAD:"+change.Path)
			if err != nil {
				return ImageDiffData{}, err
			}
		}
		out.OldBytes, out.OldExists, out.OldTooLarge, out.OldSize = b, exists, tooLarge, sz
	}
	b, exists, tooLarge, sz, err := readWorktreeFileBytes(root, change.Path)
	if err != nil {
		return ImageDiffData{}, err
	}
	out.NewBytes, out.NewExists, out.NewTooLarge, out.NewSize = b, exists, tooLarge, sz
	return out, nil
}

// LoadCommitImageDiff 安全读取指定提交中单个图片文件改前/改后的字节。
func LoadCommitImageDiff(ctx context.Context, root, sha string, ch RefFileChange) (ImageDiffData, error) {
	base := commitParentRef(ctx, root, sha)
	return LoadRefImageDiff(ctx, root, base, sha, ch)
}

// LoadRefImageDiff 安全读取两个引用之间单个图片文件改前/改后的字节。
func LoadRefImageDiff(ctx context.Context, root, base, head string, ch RefFileChange) (ImageDiffData, error) {
	if !IsDiffImagePath(ch.Path) {
		return ImageDiffData{}, nil
	}
	var out ImageDiffData
	if ch.Status != 'A' && base != EmptyTreeSHA {
		oldPath := ch.Path
		if ch.OldPath != "" {
			oldPath = ch.OldPath
		}
		b, exists, tooLarge, sz, err := readGitObjectBytes(ctx, root, base+":"+oldPath)
		if err != nil {
			return ImageDiffData{}, err
		}
		out.OldBytes, out.OldExists, out.OldTooLarge, out.OldSize = b, exists, tooLarge, sz
	}
	if ch.Status != 'D' {
		b, exists, tooLarge, sz, err := readGitObjectBytes(ctx, root, head+":"+ch.Path)
		if err != nil {
			return ImageDiffData{}, err
		}
		out.NewBytes, out.NewExists, out.NewTooLarge, out.NewSize = b, exists, tooLarge, sz
	}
	return out, nil
}

func readGitObjectBytes(ctx context.Context, root, spec string) (raw []byte, exists bool, tooLarge bool, size int64, err error) {
	out, err := runGitSafeLimited(ctx, root, MaxDiffImageBytes, "show", spec)
	if err != nil {
		lower := strings.ToLower(err.Error())
		if strings.Contains(lower, "does not exist") || strings.Contains(lower, "exists on disk, but not in") ||
			strings.Contains(lower, "invalid object name") || strings.Contains(lower, "path ") {
			return nil, false, false, 0, nil
		}
		if strings.Contains(lower, "exceeds") {
			return nil, true, true, MaxDiffImageBytes, nil
		}
		return nil, false, false, 0, err
	}
	buf := []byte(out)
	return buf, true, false, int64(len(buf)), nil
}

func readWorktreeFileBytes(root, relPath string) (raw []byte, exists bool, tooLarge bool, size int64, err error) {
	full, err := safePathInRoot(root, relPath)
	if err != nil {
		return nil, false, false, 0, err
	}
	info, err := os.Lstat(full)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, false, false, 0, nil
		}
		return nil, false, false, 0, err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return nil, false, false, 0, nil
	}
	if info.Size() > MaxDiffImageBytes {
		return nil, true, true, info.Size(), nil
	}
	f, err := os.Open(full)
	if err != nil {
		return nil, false, false, 0, err
	}
	defer f.Close()
	buf, err := io.ReadAll(io.LimitReader(f, MaxDiffImageBytes+1))
	if err != nil {
		return nil, false, false, 0, err
	}
	if len(buf) > MaxDiffImageBytes {
		return nil, true, true, info.Size(), nil
	}
	return buf, true, false, int64(len(buf)), nil
}

// DetectRiskyRepo 检测指定仓库根是否命中 $HOME 仓库或家目录 dotfiles 配置仓风险。
func DetectRiskyRepo(root string) RiskyRepoKind {
	home, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(home) == "" {
		return RiskyRepoNone
	}
	return detectRiskyRepoWithHome(root, home)
}

func detectRiskyRepoWithHome(root, home string) RiskyRepoKind {
	cleanRoot := strings.TrimSpace(root)
	cleanHome := strings.TrimSpace(home)
	if cleanRoot == "" || cleanHome == "" {
		return RiskyRepoNone
	}
	absRoot, err := filepath.Abs(cleanRoot)
	if err != nil {
		return RiskyRepoNone
	}
	absHome, err := filepath.Abs(cleanHome)
	if err != nil {
		return RiskyRepoNone
	}
	canonRoot := canonicalDirKey(absRoot)
	canonHome := canonicalDirKey(absHome)

	if samePathFoldLocal(canonRoot, canonHome) || samePathOrInside(canonHome, canonRoot) {
		return RiskyRepoHome
	}
	parent := canonicalDirKey(filepath.Dir(canonRoot))
	if samePathFoldLocal(parent, canonHome) {
		base := strings.ToLower(filepath.Base(canonRoot))
		switch base {
		case ".dotfiles", "dotfiles", ".cfg", ".yadm", "dotfile", ".dotfile":
			return RiskyRepoDotfiles
		}
	}
	return RiskyRepoNone
}

// RunWorktreeSafe 以强隔离防 RCE 配置（禁 hooksPath/fsmonitor/自定义 filter/diff/remote）执行 worktree 引擎所需的 Git 命令。
// 供子包 internal/core/workspace/gitutil/worktree 复用，支持自定义超时时间。
func RunWorktreeSafe(ctx context.Context, dir string, timeout time.Duration, args ...string) (string, error) {
	if strings.TrimSpace(dir) == "" {
		return "", errors.New(locales.GitErrEmptyDir())
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if timeout <= 0 {
		timeout = gitTimeout
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	prefix := []string{
		"--no-pager",
		"-c", "core.quotepath=false",
		"-c", "gc.auto=0",
		"-c", "core.hooksPath=" + os.DevNull,
		"-c", "core.fsmonitor=false",
		"-c", "filter.lfs.smudge=",
		"-c", "filter.lfs.process=",
		"-c", "protocol.ext.allow=never",
		"-c", "credential.interactive=false",
	}
	dyn, err := dynamicDriverDisableArgs(runCtx, dir)
	if err != nil {
		return "", err
	}
	prefix = append(prefix, dyn...)
	return runGitExecWithTimeout(runCtx, dir, 0, true, prefix, args...)
}

// RunWorktreeFetchSafe 以防 hook/ext 协议的安全配置和可取消超时执行远端 fetch（保留用户 SSH/凭据配置）。
func RunWorktreeFetchSafe(ctx context.Context, dir string, timeout time.Duration) error {
	if strings.TrimSpace(dir) == "" {
		return errors.New(locales.GitErrEmptyDir())
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if timeout <= 0 {
		timeout = 20 * time.Second
	}
	if len(remoteNames(ctx, dir)) == 0 {
		return nil
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	prefix := []string{
		"--no-pager",
		"-c", "core.quotepath=false",
		"-c", "gc.auto=0",
		"-c", "core.hooksPath=" + os.DevNull,
		"-c", "core.fsmonitor=false",
		"-c", "protocol.ext.allow=never",
		"-c", "credential.interactive=false",
	}
	dyn, err := dynamicDriverDisableArgs(runCtx, dir)
	if err != nil {
		return err
	}
	prefix = append(prefix, dyn...)
	_, err = runGitExecWithTimeout(runCtx, dir, 0, false, prefix, "fetch", "--prune")
	if err != nil {
		if errors.Is(ctx.Err(), context.Canceled) {
			return context.Canceled
		}
		if errors.Is(runCtx.Err(), context.DeadlineExceeded) {
			return context.DeadlineExceeded
		}
		return fmt.Errorf("git fetch failed: %w", err)
	}
	return nil
}

// InvalidateCommonDirCache 清除指定路径集合对应的 CommonDir 缓存条目，供 worktree 引擎在增删工作树后同步刷新。
func InvalidateCommonDirCache(paths ...string) {
	defaultCommonDirCache.invalidate(paths...)
}
