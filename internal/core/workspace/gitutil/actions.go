// actions.go 封装分支列表/切换、文件 diff 原文读取及暂存/取消暂存/丢弃/提交操作。
package gitutil

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"plume/internal/infra/locales"
)

const maxDiffFileBytes = 4 << 20 // Diff 面板单侧文本上限 4 MiB，防大文件或二进制文件 OOM/卡顿

// ListBranches 列出仓库的本地分支与本地尚无同名的远端分支（对齐旧 Plume branches.ts）。
func ListBranches(ctx context.Context, dir string) (BranchList, error) {
	ctx = WithSafeReadBatch(ctx)
	rootOut, err := runGitSafe(ctx, dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return BranchList{}, err
	}
	root := strings.TrimSpace(rootOut)
	cur := currentBranch(ctx, root)
	out, err := runGitSafe(ctx, root, "for-each-ref", "--format=%(refname)", "refs/heads", "refs/remotes")
	if err != nil {
		return BranchList{Current: cur}, err
	}
	var local []string
	var remoteRaw []string
	known := map[string]bool{}
	for _, line := range strings.Split(out, "\n") {
		ref := strings.TrimSpace(line)
		if ref == "" {
			continue
		}
		switch {
		case strings.HasPrefix(ref, "refs/heads/"):
			name := strings.TrimPrefix(ref, "refs/heads/")
			local = append(local, name)
			known[name] = true
		case strings.HasPrefix(ref, "refs/remotes/"):
			name := strings.TrimPrefix(ref, "refs/remotes/")
			if strings.HasSuffix(name, "/HEAD") {
				continue
			}
			remoteRaw = append(remoteRaw, name)
		}
	}
	var remote []string
	for _, r := range remoteRaw {
		short := r
		if slash := strings.IndexByte(r, '/'); slash >= 0 {
			short = r[slash+1:]
		}
		if !known[short] {
			remote = append(remote, r)
		}
	}
	slices.Sort(local)
	slices.Sort(remote)
	return BranchList{
		Current: cur,
		Local:   local,
		Remote:  remote,
	}, nil
}

// IsValidBranchName 粗检新建分支名是否符合 Git 引用命名规则，用于 UI 即时判断是否展示「新建分支」选项。
func IsValidBranchName(branch string) bool {
	b := strings.TrimSpace(branch)
	if b == "" || b == "@" || strings.HasPrefix(b, "-") || strings.HasPrefix(b, "/") ||
		strings.HasSuffix(b, "/") || strings.HasSuffix(b, ".") || strings.HasSuffix(b, ".lock") {
		return false
	}
	for _, bad := range []string{"..", "//", "@{", " ", "\t", "\n", "\r", "~", "^", ":", "?", "*", "[", "\\"} {
		if strings.Contains(b, bad) {
			return false
		}
	}
	return true
}

// SwitchBranch 切换到指定本地或远端分支；若存在冲突改动让 git 拒绝并原样返回错误。
func SwitchBranch(ctx context.Context, dir, branch string) error {
	branch = strings.TrimSpace(branch)
	if branch == "" {
		return errors.New(locales.GitErrEmptyBranch())
	}
	rootOut, err := runGitSafe(ctx, dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return err
	}
	root := strings.TrimSpace(rootOut)
	if _, err := runGitSafe(ctx, root, "show-ref", "--verify", "--quiet", "refs/heads/"+branch); err == nil {
		_, err = runGitMutation(ctx, root, "switch", "--", branch)
		return err
	}
	_, err = runGitMutation(ctx, root, "switch", "--track", "--", branch)
	return err
}

// CreateAndSwitchBranch 基于当前 HEAD 新建并切换到 branch；先经 git check-ref-format 校验名称合法性。
func CreateAndSwitchBranch(ctx context.Context, dir, branch string) error {
	branch = strings.TrimSpace(branch)
	if !IsValidBranchName(branch) {
		return errors.New(locales.GitErrEmptyBranch())
	}
	rootOut, err := runGitSafe(ctx, dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return err
	}
	root := strings.TrimSpace(rootOut)
	if _, err := runGitSafe(ctx, root, "check-ref-format", "--branch", branch); err != nil {
		return err
	}
	_, err = runGitMutation(ctx, root, "switch", "-c", branch)
	return err
}

// FileDiffDetail 描述单文件的改前/改后文本内容、图片视觉 Diff 字节，或二进制/目录占位元信息。
type FileDiffDetail struct {
	OldText   string
	NewText   string
	Binary    bool
	SizeBytes int64
	IsDir     bool
	IsImage   bool
	ImageData *ImageDiffData
}

// LoadFileDiffDetail 返回文件改动前后的文本、图片字节或二进制/目录信息，供手风琴内联 Diff 渲染消费。
func LoadFileDiffDetail(ctx context.Context, root string, change FileChange, staged bool) (FileDiffDetail, error) {
	ctx = WithSafeReadBatch(ctx)
	if strings.HasSuffix(change.Path, "/") {
		return FileDiffDetail{IsDir: true}, nil
	}
	if IsDiffImagePath(change.Path) {
		img, err := LoadChangeImageDiff(ctx, root, change, staged)
		if err != nil {
			return FileDiffDetail{}, err
		}
		sz := img.NewSize
		if sz <= 0 {
			sz = img.OldSize
		}
		return FileDiffDetail{Binary: true, SizeBytes: sz, IsImage: true, ImageData: &img}, nil
	}
	if staged {
		oldPath := change.Path
		if change.OldPath != "" {
			oldPath = change.OldPath
		}
		oldTxt, _, oldBin, oldSize, err := readGitObjectDetail(ctx, root, "HEAD:"+oldPath)
		if err != nil {
			return FileDiffDetail{}, err
		}
		newTxt, _, newBin, newSize, err := readGitObjectDetail(ctx, root, ":"+change.Path)
		if err != nil {
			return FileDiffDetail{}, err
		}
		if oldBin || newBin {
			sz := newSize
			if sz <= 0 {
				sz = oldSize
			}
			return FileDiffDetail{Binary: true, SizeBytes: sz}, nil
		}
		return FileDiffDetail{OldText: oldTxt, NewText: newTxt}, nil
	}
	var oldTxt string
	var oldBin bool
	var oldSize int64
	if !change.Untracked {
		// 未暂存 diff 对比暂存区（存在时哪怕 0 字节也以暂存区为准，不误回落 HEAD）与工作区文件。
		txt, exists, bin, sz, e := readGitObjectDetail(ctx, root, ":"+change.Path)
		if e != nil {
			return FileDiffDetail{}, e
		}
		if !exists {
			txt, _, bin, sz, e = readGitObjectDetail(ctx, root, "HEAD:"+change.Path)
			if e != nil {
				return FileDiffDetail{}, e
			}
		}
		oldTxt, oldBin, oldSize = txt, bin, sz
	}
	newTxt, newBin, newSize, err := readWorktreeFileDetail(root, change.Path)
	if err != nil {
		return FileDiffDetail{}, err
	}
	if oldBin || newBin {
		sz := newSize
		if sz <= 0 {
			sz = oldSize
		}
		return FileDiffDetail{Binary: true, SizeBytes: sz}, nil
	}
	return FileDiffDetail{OldText: oldTxt, NewText: newTxt}, nil
}

// FileDiffTexts 返回文件改动前后的完整文本，直接喂给 MyGo editor.DiffView 以获得完整语法高亮与折叠上下文。
// 超过 4 MiB 或包含二进制字节的文件返回明确错误，避免前端逐行 Diff OOM/卡顿。
func FileDiffTexts(ctx context.Context, root string, change FileChange, staged bool) (oldText, newText string, err error) {
	detail, err := LoadFileDiffDetail(ctx, root, change, staged)
	if err != nil {
		return "", "", err
	}
	if detail.Binary {
		return "", "", errors.New("binary file cannot be shown as text diff")
	}
	return detail.OldText, detail.NewText, nil
}

// isGitMissingObjectError 精确匹配 git show 对象在目标 ref/index 缺失或未处于 stage 0 时的标准英文错误，
// 避免过宽的 "path " 子串误吞权限、配置或安全拦截错误。
func isGitMissingObjectError(err error) bool {
	if err == nil {
		return false
	}
	lower := strings.ToLower(err.Error())
	return strings.Contains(lower, "does not exist") ||
		strings.Contains(lower, "exists on disk, but not in") ||
		strings.Contains(lower, "invalid object name") ||
		strings.Contains(lower, "is in the index, but not at stage 0")
}

func readGitObjectDetail(ctx context.Context, root, spec string) (text string, exists bool, binary bool, size int64, err error) {
	out, err := RunSafeReadLimited(ctx, root, maxDiffFileBytes, "show", spec)
	if err != nil {
		if isGitMissingObjectError(err) {
			return "", false, false, 0, nil
		}
		if errors.Is(err, errStdoutExceeded) || strings.Contains(strings.ToLower(err.Error()), "exceeds") {
			return "", true, true, maxDiffFileBytes, nil
		}
		return "", false, false, 0, err
	}
	raw := []byte(out)
	if !isTextDiffBytes(raw) {
		return "", true, true, int64(len(raw)), nil
	}
	return out, true, false, int64(len(raw)), nil
}

func readWorktreeFileDetail(root, relPath string) (text string, binary bool, size int64, err error) {
	full, err := safePathInRoot(root, relPath)
	if err != nil {
		return "", false, 0, err
	}
	info, err := os.Lstat(full)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", false, 0, nil
		}
		return "", false, 0, err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return "", false, 0, nil
	}
	if info.Size() > maxDiffFileBytes {
		return "", true, info.Size(), nil
	}
	f, err := os.Open(full)
	if err != nil {
		return "", false, 0, err
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, maxDiffFileBytes+1))
	if err != nil {
		return "", false, 0, err
	}
	if len(raw) > maxDiffFileBytes {
		return "", true, info.Size(), nil
	}
	if !isTextDiffBytes(raw) {
		return "", true, int64(len(raw)), nil
	}
	return string(raw), false, int64(len(raw)), nil
}

func isTextDiffBytes(raw []byte) bool {
	return utf8.Valid(raw) && bytes.IndexByte(raw, 0) < 0
}

func safePathInRoot(root, relPath string) (string, error) {
	rootAbs, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	targetAbs, err := filepath.Abs(filepath.Join(rootAbs, filepath.FromSlash(relPath)))
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(rootAbs, targetAbs)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", errors.New("path escapes repository root")
	}
	// 解析仓库根与最近存在祖先目录的真实符号链接，既阻断仓内软链目录逃逸，又允许对已删除目录内文件查看 Diff 或 Discard。
	rootCanon := rootAbs
	if resolved, rerr := filepath.EvalSymlinks(rootAbs); rerr == nil {
		rootCanon = resolved
	}
	parentCanon := evalNearestExistingDir(filepath.Dir(targetAbs))
	if pRel, perr := filepath.Rel(rootCanon, parentCanon); perr != nil || pRel == ".." || strings.HasPrefix(pRel, ".."+string(filepath.Separator)) {
		return "", errors.New("path escapes repository root via symlink")
	}
	return targetAbs, nil
}

func evalNearestExistingDir(dir string) string {
	cur := filepath.Clean(dir)
	var tail []string
	for {
		if resolved, err := filepath.EvalSymlinks(cur); err == nil {
			if len(tail) == 0 {
				return resolved
			}
			parts := make([]string, 0, len(tail)+1)
			parts = append(parts, resolved)
			for i := len(tail) - 1; i >= 0; i-- {
				parts = append(parts, tail[i])
			}
			return filepath.Join(parts...)
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return dir
		}
		tail = append(tail, filepath.Base(cur))
		cur = parent
	}
}

// Stage 暂存指定文件（path 为空时暂存全部）。
func Stage(ctx context.Context, root, path string) error {
	if path == "" {
		_, err := runGitMutation(ctx, root, "add", "-A")
		return err
	}
	_, err := runGitMutation(ctx, root, "add", "--", path)
	return err
}

// Unstage 取消暂存指定文件（change.Path 为空时取消全部暂存；重命名/复制同步重置 OldPath 与 Path，无首次提交空仓自动回落 git rm --cached）。
func Unstage(ctx context.Context, root string, change FileChange) error {
	ctx = WithSafeReadBatch(ctx)
	var paths []string
	if change.OldPath != "" && change.OldPath != change.Path {
		paths = append(paths, change.OldPath)
	}
	if change.Path != "" {
		paths = append(paths, change.Path)
	}
	if _, err := runGitSafe(ctx, root, "rev-parse", "--verify", "HEAD"); err != nil {
		if len(paths) == 0 {
			_, rmErr := runGitMutation(ctx, root, "rm", "--cached", "-r", "-q", "--", ".")
			return rmErr
		}
		args := append([]string{"rm", "--cached", "--ignore-unmatch", "-r", "-q", "--"}, paths...)
		_, rmErr := runGitMutation(ctx, root, args...)
		return rmErr
	}
	if len(paths) == 0 {
		_, err := runGitMutation(ctx, root, "reset", "HEAD")
		return err
	}
	args := append([]string{"reset", "HEAD", "--"}, paths...)
	_, err := runGitMutation(ctx, root, args...)
	return err
}

// ApplyPatch 将单 Hunk 或完整统一 diff 补丁通过安全写命令包装应用到仓库暂存区或工作区。
func ApplyPatch(ctx context.Context, root, patch string, cached, reverse bool) error {
	if strings.TrimSpace(patch) == "" {
		return errors.New("gitutil: empty patch")
	}
	args := []string{"apply", "--whitespace=nowarn"}
	if cached {
		args = append(args, "--cached")
	}
	if reverse {
		args = append(args, "-R")
	}
	args = append(args, "-")
	_, err := runGitMutationWithStdin(ctx, root, patch, args...)
	return err
}

// Discard 放弃单个工作区未暂存改动（未跟踪文件/目录严格限制在仓库根目录内再删除）。
func Discard(ctx context.Context, root string, change FileChange) error {
	if change.Untracked {
		target, err := safePathInRoot(root, change.Path)
		if err != nil {
			return err
		}
		if fi, lerr := os.Lstat(target); lerr == nil && fi.Mode()&os.ModeSymlink != 0 {
			return os.Remove(target)
		}
		return os.RemoveAll(target)
	}
	_, err := runGitMutation(ctx, root, "checkout", "--", change.Path)
	return err
}

// Commit 提交当前已暂存改动。
func Commit(ctx context.Context, root, message string) error {
	msg := strings.TrimSpace(message)
	if msg == "" {
		return errors.New(locales.GitErrEmptyCommitMessage())
	}
	_, err := runGitMutation(ctx, root, "commit", "-m", msg)
	return err
}
