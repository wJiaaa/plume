// actions.go 封装分支列表/切换、文件 diff 原文读取及暂存/取消暂存/丢弃/提交操作。
package gitutil

import (
	"bytes"
	"context"
	"errors"
	"fmt"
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

// FileDiffTexts 返回文件改动前后的完整文本，直接喂给 MyGo editor.DiffView 以获得完整语法高亮与折叠上下文。
// 超过 4 MiB 或包含二进制字节的文件返回明确错误，避免前端逐行 Diff OOM/卡顿。
func FileDiffTexts(ctx context.Context, root string, change FileChange, staged bool) (oldText, newText string, err error) {
	if staged {
		if oldText, err = readGitDiffObject(ctx, root, "HEAD:"+change.Path); err != nil {
			return "", "", err
		}
		if newText, err = readGitDiffObject(ctx, root, ":"+change.Path); err != nil {
			return "", "", err
		}
		return oldText, newText, nil
	}
	if !change.Untracked {
		// 未暂存 diff 对比暂存区（或 HEAD）与工作区文件。
		if txt, e := readGitDiffObject(ctx, root, ":"+change.Path); e == nil && txt != "" {
			oldText = txt
		} else if e != nil {
			return "", "", e
		} else if txt, e2 := readGitDiffObject(ctx, root, "HEAD:"+change.Path); e2 != nil {
			return "", "", e2
		} else {
			oldText = txt
		}
	}
	newText, err = readWorktreeDiffFile(root, change.Path)
	if err != nil {
		return "", "", err
	}
	return oldText, newText, nil
}

func readGitDiffObject(ctx context.Context, root, spec string) (string, error) {
	out, err := runGitLimited(ctx, root, maxDiffFileBytes, "show", spec)
	if err != nil {
		// 新建文件在 HEAD 中不存在、删除文件在索引中不存在均属正常空侧。
		lower := strings.ToLower(err.Error())
		if strings.Contains(lower, "does not exist") || strings.Contains(lower, "exists on disk, but not in") ||
			strings.Contains(lower, "invalid object name") || strings.Contains(lower, "path ") {
			return "", nil
		}
		return "", err
	}
	if !isTextDiffBytes([]byte(out)) {
		return "", errors.New("binary file cannot be shown as text diff")
	}
	return out, nil
}

func readWorktreeDiffFile(root, relPath string) (string, error) {
	full, err := safePathInRoot(root, relPath)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(full)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", nil
		}
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", nil
	}
	if info.Size() > maxDiffFileBytes {
		return "", fmt.Errorf("file too large for text diff (%d bytes)", info.Size())
	}
	f, err := os.Open(full)
	if err != nil {
		return "", err
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, maxDiffFileBytes+1))
	if err != nil {
		return "", err
	}
	if len(raw) > maxDiffFileBytes {
		return "", fmt.Errorf("file too large for text diff (>%d bytes)", maxDiffFileBytes)
	}
	if !isTextDiffBytes(raw) {
		return "", errors.New("binary file cannot be shown as text diff")
	}
	return string(raw), nil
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
