// history.go 提供提交历史、提交文件差异、分支间差异与工作树列表查询。
package gitutil

import (
	"context"
	"errors"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"plume/internal/infra/locales"
)

// EmptyTreeSHA 是 Git 固定空树哈希，用于对比首个无父提交的变更内容。
const EmptyTreeSHA = "4b825dc642cb6eb9a060e54bf8d69288fbee4904"

const gitLogFormat = "%H%x1f%h%x1f%s%x1f%an%x1f%aI%x1f%D%x1f%P%x1e"

// CommitEntry 表示 git log --topo-order 解析出的一条提交记录。
type CommitEntry struct {
	SHA      string
	ShortSHA string
	Subject  string
	Author   string
	Date     time.Time
	Refs     []string
	Parents  []string
}

// RefFileChange 表示单次提交或两个引用间的一个文件改动摘要。
type RefFileChange struct {
	Path    string
	OldPath string
	Status  byte // 'A', 'M', 'D', 'R'
	Added   int
	Removed int
	Binary  bool
}

// RefDiffResult 封装两个引用间的文件差异清单、已解析的 merge-base 基点与超限截断文件数。
type RefDiffResult struct {
	Files          []RefFileChange
	MergeBase      string
	TruncatedCount int
}

// WorktreeRef 表示仓库主检出或链接工作树，用于多检出切换器与分支页工作区段。
type WorktreeRef struct {
	Path       string
	Label      string
	Branch     string
	IsWorktree bool
}

// Log 按拓扑顺序分页读取提交历史（含父哈希与分支/标签引用）；
// limit<=0 默认读取 80 条，可选 skip 指定跳过条数以支持增量翻页，不再设 300 条硬上限。
func Log(ctx context.Context, root string, limit int, skip ...int) ([]CommitEntry, error) {
	ctx = WithSafeReadBatch(ctx)
	if limit <= 0 {
		limit = 80
	}
	skipCount := 0
	if len(skip) > 0 && skip[0] > 0 {
		skipCount = skip[0]
	}
	args := []string{"log", "--topo-order", "--max-count=" + strconv.Itoa(limit)}
	if skipCount > 0 {
		args = append(args, "--skip="+strconv.Itoa(skipCount))
	}
	args = append(args, "--format="+gitLogFormat)
	out, err := runGit(ctx, root, args...)
	if err != nil {
		lower := strings.ToLower(err.Error())
		if strings.Contains(lower, "does not have any commits yet") ||
			strings.Contains(lower, "bad default revision") {
			return nil, nil
		}
		return nil, err
	}
	var commits []CommitEntry
	for _, rec := range strings.Split(out, "\x1e") {
		rec = strings.TrimPrefix(rec, "\n")
		if rec == "" {
			continue
		}
		parts := strings.Split(rec, "\x1f")
		if len(parts) < 7 {
			continue
		}
		dt, _ := time.Parse(time.RFC3339, strings.TrimSpace(parts[4]))
		var refs []string
		if rawRefs := strings.TrimSpace(parts[5]); rawRefs != "" {
			for _, item := range strings.Split(rawRefs, ", ") {
				name := strings.TrimSpace(strings.TrimPrefix(item, "HEAD -> "))
				if name != "" && name != "HEAD" {
					refs = append(refs, name)
				}
			}
		}
		var parents []string
		for _, p := range strings.Fields(parts[6]) {
			if p != "" {
				parents = append(parents, p)
			}
		}
		commits = append(commits, CommitEntry{
			SHA:      parts[0],
			ShortSHA: parts[1],
			Subject:  parts[2],
			Author:   parts[3],
			Date:     dt,
			Refs:     refs,
			Parents:  parents,
		})
	}
	return commits, nil
}

// CommitFiles 返回指定提交改动的文件清单与增删行数。
func CommitFiles(ctx context.Context, root, sha string) ([]RefFileChange, error) {
	ctx = WithSafeReadBatch(ctx)
	base := commitParentRef(ctx, root, sha)
	files, _, err := diffTreeFiles(ctx, root, base, sha)
	return files, err
}

// CommitFileDiffDetail 读取提交中单个文件的改前/改后文本（或二进制信息）。
func CommitFileDiffDetail(ctx context.Context, root, sha string, ch RefFileChange) (FileDiffDetail, error) {
	ctx = WithSafeReadBatch(ctx)
	base := commitParentRef(ctx, root, sha)
	return diffTreeFileDetail(ctx, root, base, sha, ch)
}

// RefDiffFiles 返回 base..head（优先三点对称基点 base...head）之间改动的文件清单、已解析 MergeBase 与超限截断计数。
func RefDiffFiles(ctx context.Context, root, base, head string) (RefDiffResult, error) {
	ctx = WithSafeReadBatch(ctx)
	compareBase := mergeBaseRef(ctx, root, base, head)
	files, truncated, err := diffTreeFiles(ctx, root, compareBase, head)
	if err != nil {
		return RefDiffResult{}, err
	}
	return RefDiffResult{
		Files:          files,
		MergeBase:      compareBase,
		TruncatedCount: truncated,
	}, nil
}

// RefFileDiffDetail 读取两个引用间单个文件的改前/改后文本（或二进制信息）；
// 传入非空 mergeBase 时直接复用已解析基点，避免展开每个文件重复拉起 git merge-base。
func RefFileDiffDetail(ctx context.Context, root, base, head, mergeBase string, ch RefFileChange) (FileDiffDetail, error) {
	ctx = WithSafeReadBatch(ctx)
	compareBase := strings.TrimSpace(mergeBase)
	if compareBase == "" {
		compareBase = mergeBaseRef(ctx, root, base, head)
	}
	return diffTreeFileDetail(ctx, root, compareBase, head, ch)
}

func commitParentRef(ctx context.Context, root, sha string) string {
	out, err := runGit(ctx, root, "rev-parse", "--verify", "--quiet", sha+"^1")
	if err != nil {
		return EmptyTreeSHA
	}
	if parent := strings.TrimSpace(out); parent != "" {
		return parent
	}
	return EmptyTreeSHA
}

func mergeBaseRef(ctx context.Context, root, base, head string) string {
	out, err := runGit(ctx, root, "merge-base", "--", base, head)
	if err == nil {
		if mb := strings.TrimSpace(out); mb != "" {
			return mb
		}
	}
	return base
}

func diffTreeFiles(ctx context.Context, root, base, head string) ([]RefFileChange, int, error) {
	nsOut, err := runGit(ctx, root, "diff", "--no-ext-diff", "--no-textconv", "--name-status", "-z", "-M", base, head, "--")
	if err != nil {
		return nil, 0, err
	}
	statOut, _ := runGit(ctx, root, "diff", "--no-ext-diff", "--no-textconv", "--numstat", "-z", "-M", base, head, "--")
	stats := parseNumstatZ(statOut)

	fields := strings.Split(nsOut, "\x00")
	var files []RefFileChange
	truncated := 0
	for i := 0; i < len(fields); i++ {
		code := fields[i]
		if code == "" {
			continue
		}
		st := code[0]
		if st == 'R' || st == 'C' {
			if i+2 >= len(fields) {
				break
			}
			oldPath := fields[i+1]
			newPath := fields[i+2]
			i += 2
			if len(files) >= maxStatFiles {
				truncated++
				continue
			}
			entry := stats[newPath]
			files = append(files, RefFileChange{
				Path:    newPath,
				OldPath: oldPath,
				Status:  'R',
				Added:   entry.added,
				Removed: entry.removed,
				Binary:  entry.binary,
			})
			continue
		}
		if i+1 >= len(fields) {
			break
		}
		path := fields[i+1]
		i++
		if path == "" {
			continue
		}
		if len(files) >= maxStatFiles {
			truncated++
			continue
		}
		statusChar := byte('M')
		switch st {
		case 'A', 'D', 'M':
			statusChar = st
		}
		entry := stats[path]
		files = append(files, RefFileChange{
			Path:    path,
			Status:  statusChar,
			Added:   entry.added,
			Removed: entry.removed,
			Binary:  entry.binary,
		})
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Path < files[j].Path })
	return files, truncated, nil
}

func diffTreeFileDetail(ctx context.Context, root, base, head string, ch RefFileChange) (FileDiffDetail, error) {
	if IsDiffImagePath(ch.Path) {
		img, err := LoadRefImageDiff(ctx, root, base, head, ch)
		if err != nil {
			return FileDiffDetail{}, err
		}
		sz := img.NewSize
		if sz <= 0 {
			sz = img.OldSize
		}
		return FileDiffDetail{Binary: true, SizeBytes: sz, IsImage: true, ImageData: &img}, nil
	}
	if ch.Binary {
		return FileDiffDetail{Binary: true}, nil
	}
	var detail FileDiffDetail
	if ch.Status != 'A' && base != EmptyTreeSHA {
		oldPath := ch.Path
		if ch.OldPath != "" {
			oldPath = ch.OldPath
		}
		txt, _, bin, size, err := readGitObjectDetail(ctx, root, base+":"+oldPath)
		if err != nil {
			return FileDiffDetail{}, err
		}
		if bin {
			return FileDiffDetail{Binary: true, SizeBytes: size}, nil
		}
		detail.OldText = txt
	}
	if ch.Status != 'D' {
		txt, _, bin, size, err := readGitObjectDetail(ctx, root, head+":"+ch.Path)
		if err != nil {
			return FileDiffDetail{}, err
		}
		if bin {
			return FileDiffDetail{Binary: true, SizeBytes: size}, nil
		}
		detail.NewText = txt
	}
	return detail, nil
}

// ListWorktrees 返回当前仓库的主工作区与全部链接工作树（对齐 Electron repos.ts）。
func ListWorktrees(ctx context.Context, root string) ([]WorktreeRef, error) {
	ctx = WithSafeReadBatch(ctx)
	out, err := runGit(ctx, root, "worktree", "list", "--porcelain")
	if err != nil {
		return nil, err
	}
	var list []WorktreeRef
	var cur *WorktreeRef
	flush := func() {
		if cur != nil && cur.Path != "" {
			cur.Label = filepath.Base(cur.Path)
			cur.IsWorktree = len(list) > 0
			list = append(list, *cur)
		}
		cur = nil
	}
	for _, raw := range strings.Split(out, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" {
			flush()
			continue
		}
		switch {
		case strings.HasPrefix(line, "worktree "):
			flush()
			cur = &WorktreeRef{Path: strings.TrimSpace(strings.TrimPrefix(line, "worktree "))}
		case cur != nil && strings.HasPrefix(line, "branch "):
			ref := strings.TrimSpace(strings.TrimPrefix(line, "branch "))
			cur.Branch = strings.TrimPrefix(ref, "refs/heads/")
		case cur != nil && line == "bare":
			cur = nil
		}
	}
	flush()
	return list, nil
}

// CreateBranch 基于当前 HEAD 新建分支并切换过去。
func CreateBranch(ctx context.Context, dir, name string) error {
	name = strings.TrimSpace(name)
	if name == "" || strings.HasPrefix(name, "-") {
		return errors.New(locales.GitErrEmptyBranch())
	}
	rootOut, err := runGit(ctx, dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return err
	}
	_, err = runGitMutation(ctx, strings.TrimSpace(rootOut), "switch", "-c", name)
	return err
}

// DeleteBranch 删除指定的本地分支（安全删除 -d，保留未合并保护）。
func DeleteBranch(ctx context.Context, dir, name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return errors.New(locales.GitErrEmptyBranch())
	}
	rootOut, err := runGit(ctx, dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return err
	}
	_, err = runGitMutation(ctx, strings.TrimSpace(rootOut), "branch", "-d", "--", name)
	return err
}
