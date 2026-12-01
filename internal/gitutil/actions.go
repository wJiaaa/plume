// 本地 Git 分支枚举/切换、双侧文本 Diff 提取与暂存/放弃/提交写操作。
package gitutil

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// BranchList 汇总本地和仅存在于远端的分支列表。
type BranchList struct {
	Current string
	Local   []string
	Remote  []string
}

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
		return fmt.Errorf("分支名不能为空")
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
func FileDiffTexts(ctx context.Context, root string, change FileChange, staged bool) (oldText, newText string, err error) {
	if staged {
		oldText, _ = runGit(ctx, root, "show", "HEAD:"+change.Path)
		newText, _ = runGit(ctx, root, "show", ":"+change.Path)
		return oldText, newText, nil
	}
	if !change.Untracked {
		// 未暂存 diff 对比暂存区（或 HEAD）与工作区文件。
		if txt, e := runGit(ctx, root, "show", ":"+change.Path); e == nil {
			oldText = txt
		} else {
			oldText, _ = runGit(ctx, root, "show", "HEAD:"+change.Path)
		}
	}
	raw, readErr := os.ReadFile(filepath.Join(root, filepath.FromSlash(change.Path)))
	if readErr == nil {
		newText = string(raw)
	}
	return oldText, newText, nil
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

// Unstage 取消暂存指定文件（path 为空时取消全部暂存）。
func Unstage(ctx context.Context, root, path string) error {
	if path == "" {
		_, err := runGit(ctx, root, "reset", "HEAD")
		return err
	}
	_, err := runGit(ctx, root, "reset", "HEAD", "--", path)
	return err
}

// Discard 放弃单个工作区未暂存改动（未跟踪文件直接删除）。
func Discard(ctx context.Context, root string, change FileChange) error {
	if change.Untracked {
		return os.Remove(filepath.Join(root, filepath.FromSlash(change.Path)))
	}
	_, err := runGit(ctx, root, "checkout", "--", change.Path)
	return err
}

// Commit 提交当前已暂存改动。
func Commit(ctx context.Context, root, message string) error {
	msg := strings.TrimSpace(message)
	if msg == "" {
		return fmt.Errorf("提交信息不能为空")
	}
	_, err := runGit(ctx, root, "commit", "-m", msg)
	return err
}
