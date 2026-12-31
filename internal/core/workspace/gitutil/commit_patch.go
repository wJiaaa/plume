// commit_patch.go 采集用于生成提交说明的安全 Git 补丁，优先读取暂存区 diff，其次回落工作区改动与未跟踪文件。
package gitutil

import (
	"context"
	"strings"
	"unicode/utf8"
)

const (
	commitPatchMaxBytes  = 16000
	commitPatchTruncNote = "\n\n[diff truncated]"
)

// CommitPatchSource 标识提交说明补丁的采集来源（已暂存区或未暂存工作区）。
type CommitPatchSource string

const (
	// CommitPatchStaged 表示补丁来自当前暂存区（git diff --cached）。
	CommitPatchStaged CommitPatchSource = "staged"
	// CommitPatchUnstaged 表示暂存区为空，补丁来自工作区未暂存改动及未跟踪文件列表。
	CommitPatchUnstaged CommitPatchSource = "unstaged"
)

// CommitPatch 封装采集并截断后的提交补丁原文及其来源。
type CommitPatch struct {
	Patch  string
	Source CommitPatchSource
}

// CollectCommitPatch 采集 dir 所属仓库待提交的补丁文本；无任何改动时返回 ok=false 且 err=nil。
// 全部 Git 读取经 runGitSafe 与 WithSafeReadBatch 隔离执行，阻断仓库配置中的 diff.external、textconv 与自定义 filter。
func CollectCommitPatch(ctx context.Context, dir string) (CommitPatch, bool, error) {
	return collectCommitPatch(ctx, dir, false)
}

// CollectCommitPatchAll 只读采集暂存区、工作区未暂存改动与未跟踪文件的合并补丁，
// 供提交前 AI 生成文案阶段在不提前执行 git add 的前提下覆盖全部即将提交的变更。
func CollectCommitPatchAll(ctx context.Context, dir string) (CommitPatch, bool, error) {
	return collectCommitPatch(ctx, dir, true)
}

func collectCommitPatch(ctx context.Context, dir string, includeUnstaged bool) (CommitPatch, bool, error) {
	ctx = WithSafeReadBatch(ctx)
	rootOut, err := runGitSafe(ctx, dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return CommitPatch{}, false, err
	}
	root := strings.TrimSpace(rootOut)

	staged, err := runGitSafe(ctx, root, "diff", "--cached", "--no-color", "--no-ext-diff", "--no-textconv")
	if err != nil {
		return CommitPatch{}, false, err
	}
	stagedTrimmed := strings.TrimSpace(staged)
	if !includeUnstaged && stagedTrimmed != "" {
		return CommitPatch{
			Patch:  capCommitPatch(staged),
			Source: CommitPatchStaged,
		}, true, nil
	}

	unstaged, err := runGitSafe(ctx, root, "diff", "--no-color", "--ignore-submodules=dirty", "--no-ext-diff", "--no-textconv")
	if err != nil {
		return CommitPatch{}, false, err
	}
	untracked, err := runGitSafe(ctx, root, "ls-files", "--others", "--exclude-standard")
	if err != nil {
		return CommitPatch{}, false, err
	}

	var parts []string
	if stagedTrimmed != "" {
		parts = append(parts, stagedTrimmed)
	}
	hasUnstaged := false
	if trimmed := strings.TrimSpace(unstaged); trimmed != "" {
		parts = append(parts, trimmed)
		hasUnstaged = true
	}
	if section := formatUntrackedSection(untracked); section != "" {
		parts = append(parts, section)
		hasUnstaged = true
	}
	if len(parts) == 0 {
		return CommitPatch{}, false, nil
	}
	source := CommitPatchUnstaged
	if stagedTrimmed != "" && !hasUnstaged {
		source = CommitPatchStaged
	}
	return CommitPatch{
		Patch:  capCommitPatch(strings.Join(parts, "\n\n")),
		Source: source,
	}, true, nil
}

func formatUntrackedSection(raw string) string {
	trimmed := strings.TrimRight(raw, "\r\n")
	if strings.TrimSpace(trimmed) == "" {
		return ""
	}
	lines := strings.Split(trimmed, "\n")
	var b strings.Builder
	b.WriteString("Untracked files:")
	written := 0
	for _, line := range lines {
		path := strings.TrimRight(line, "\r")
		if strings.TrimSpace(path) == "" {
			continue
		}
		b.WriteString("\n  ")
		b.WriteString(path)
		written++
	}
	if written == 0 {
		return ""
	}
	return b.String()
}

// capCommitPatch 按 UTF-8 字符边界把补丁安全截断在 commitPatchMaxBytes 以内，避免切断多字节中文或表情序列。
func capCommitPatch(text string) string {
	if len(text) <= commitPatchMaxBytes {
		return text
	}
	cut := commitPatchMaxBytes
	for cut > 0 && !utf8.RuneStart(text[cut]) {
		cut--
	}
	return text[:cut] + commitPatchTruncNote
}
