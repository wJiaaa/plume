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

	"plume/internal/locales"
)

const maxDiffFileBytes = 4 << 20 // Diff 面板单侧文本上限 4 MiB，防大文件或二进制文件 OOM/卡顿

// ListBranches 列出仓库的本地分支与本地尚无同名的远端分支（对齐旧 Plume branches.ts）。
func ListBranches(ctx context.Context, dir string) (BranchList, error) {
	rootOut, err := runGit(ctx, dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return BranchList{}, err
	}
	root := strings.TrimSpace(rootOut)
	cur := currentBranch(ctx, root)
	out, err := runGit(ctx, root, "for-each-ref", "--format=%(refname)", "refs/heads", "refs/remotes")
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

// SwitchBranch 切换到指定本地或远端分支；若存在冲突改动让 git 拒绝并原样返回错误。
func SwitchBranch(ctx context.Context, dir, branch string) error {
	branch = strings.TrimSpace(branch)
	if branch == "" {
		return errors.New(locales.GitErrEmptyBranch())
	}
	rootOut, err := runGit(ctx, dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return err
	}
	root := strings.TrimSpace(rootOut)
	if _, err := runGit(ctx, root, "show-ref", "--verify", "--quiet", "refs/heads/"+branch); err == nil {
		_, err = runGit(ctx, root, "switch", "--", branch)
		return err
	}
	_, err = runGit(ctx, root, "switch", "--track", "--", branch)
	return err
}

// FileDiffDetail 描述单文件的改前/改后文本内容，或二进制/目录占位元信息。
type FileDiffDetail struct {
	OldText   string
	NewText   string
	Binary    bool
	SizeBytes int64
	IsDir     bool
}

// LoadFileDiffDetail 返回文件改动前后的文本或二进制/目录信息，供手风琴内联 Diff 渲染消费。
func LoadFileDiffDetail(ctx context.Context, root string, change FileChange, staged bool) (FileDiffDetail, error) {
	if strings.HasSuffix(change.Path, "/") {
		return FileDiffDetail{IsDir: true}, nil
	}
	if staged {
		oldPath := change.Path
		if change.OldPath != "" {
			oldPath = change.OldPath
		}
		oldTxt, oldBin, oldSize, err := readGitObjectDetail(ctx, root, "HEAD:"+oldPath)
		if err != nil {
			return FileDiffDetail{}, err
		}
		newTxt, newBin, newSize, err := readGitObjectDetail(ctx, root, ":"+change.Path)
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
		txt, bin, sz, e := readGitObjectDetail(ctx, root, ":"+change.Path)
		if e != nil {
			return FileDiffDetail{}, e
		}
		if txt == "" && !bin {
			txt, bin, sz, e = readGitObjectDetail(ctx, root, "HEAD:"+change.Path)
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

func readGitObjectDetail(ctx context.Context, root, spec string) (text string, binary bool, size int64, err error) {
	out, err := runGitLimited(ctx, root, maxDiffFileBytes, "show", spec)
	if err != nil {
		lower := strings.ToLower(err.Error())
		if strings.Contains(lower, "does not exist") || strings.Contains(lower, "exists on disk, but not in") ||
			strings.Contains(lower, "invalid object name") || strings.Contains(lower, "path ") {
			return "", false, 0, nil
		}
		if strings.Contains(lower, "exceeds") {
			return "", true, maxDiffFileBytes, nil
		}
		return "", false, 0, err
	}
	raw := []byte(out)
	if !isTextDiffBytes(raw) {
		return "", true, int64(len(raw)), nil
	}
	return out, false, int64(len(raw)), nil
}

func readWorktreeFileDetail(root, relPath string) (text string, binary bool, size int64, err error) {
	full, err := safePathInRoot(root, relPath)
	if err != nil {
		return "", false, 0, err
	}
	info, err := os.Stat(full)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", false, 0, nil
		}
		return "", false, 0, err
	}
	if !info.Mode().IsRegular() {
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
	return targetAbs, nil
}

// Stage 暂存指定文件（path 为空时暂存全部）。
func Stage(ctx context.Context, root, path string) error {
	if path == "" {
		_, err := runGit(ctx, root, "add", "-A")
		return err
	}
	_, err := runGit(ctx, root, "add", "--", path)
	return err
}

// Unstage 取消暂存指定文件（path 为空时取消全部暂存；无首次提交的空仓自动回落 git rm --cached）。
func Unstage(ctx context.Context, root, path string) error {
	if _, err := runGit(ctx, root, "rev-parse", "--verify", "HEAD"); err != nil {
		if path == "" {
			_, rmErr := runGit(ctx, root, "rm", "--cached", "-r", "-q", "--", ".")
			return rmErr
		}
		_, rmErr := runGit(ctx, root, "rm", "--cached", "-r", "-q", "--", path)
		return rmErr
	}
	if path == "" {
		_, err := runGit(ctx, root, "reset", "HEAD")
		return err
	}
	_, err := runGit(ctx, root, "reset", "HEAD", "--", path)
	return err
}

// Discard 放弃单个工作区未暂存改动（未跟踪文件/目录严格限制在仓库根目录内再删除）。
func Discard(ctx context.Context, root string, change FileChange) error {
	if change.Untracked {
		target, err := safePathInRoot(root, change.Path)
		if err != nil {
			return err
		}
		return os.RemoveAll(target)
	}
	_, err := runGit(ctx, root, "checkout", "--", change.Path)
	return err
}

// Commit 提交当前已暂存改动。
func Commit(ctx context.Context, root, message string) error {
	msg := strings.TrimSpace(message)
	if msg == "" {
		return errors.New(locales.GitErrEmptyCommitMessage())
	}
	_, err := runGit(ctx, root, "commit", "-m", msg)
	return err
}
