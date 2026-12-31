// instructions.go 实现项目级指令文件（PLUME.md/AGENTS.md/CLAUDE.md 等）的向上发现、去重与 100 KiB 截断。
package prompt

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"unicode/utf8"
)

const (
	// MaxInstructionDepth 限制从工作目录向上搜索仓库根与指令文件的最大层数。
	MaxInstructionDepth = 10
	// InstructionByteLimit 限制单份项目指令注入系统提示词的最大 UTF-8 字节数（100 KiB）。
	InstructionByteLimit = 100 * 1024
)

// defaultSharedInstructionFile 指定仓库尚无任何项目规范文件时，保存共用规范所创建的默认文件名。
const defaultSharedInstructionFile = "AGENTS.md"

// instructionCandidates 定义单个目录内项目指令文件的严格优先顺序（每层仅取第一份非空文件）。
var instructionCandidates = []string{
	"PLUME.md",
	defaultSharedInstructionFile,
	"CLAUDE.md",
	filepath.Join(".agent", "AGENTS.md"),
	filepath.Join(".agents", "AGENTS.md"),
}

type foundInstruction struct {
	Path    string
	Raw     []byte
	Content string
	Trimmed string
}

// resolveSharedInstructionRoot 返回共用项目规范所在的根目录：Git 仓库取仓库根，非 Git 目录取工作目录本身。
func resolveSharedInstructionRoot(cwd string) string {
	start := filepath.Clean(strings.TrimSpace(cwd))
	if start == "" || start == "." {
		return ""
	}
	if repoRoot := FindRepoRoot(start); repoRoot != "" {
		return repoRoot
	}
	return start
}

var worktreeGitdirPattern = regexp.MustCompile(`(?m)^\s*gitdir:\s*.*[/\\]worktrees[/\\]`)

// ProjectInstruction 表示已发现并按需截断的一份项目级指令文件。
type ProjectInstruction struct {
	Path    string
	Content string
}

// FindRepoRoot 从 cwd 向上最多检查 MaxInstructionDepth 层，返回包含 .git 条目的仓库根目录；不在 Git 仓库中返回空串。
func FindRepoRoot(cwd string) string {
	dir := filepath.Clean(strings.TrimSpace(cwd))
	if dir == "" || dir == "." {
		return ""
	}
	for depth := 0; depth < MaxInstructionDepth; depth++ {
		if _, err := os.Lstat(filepath.Join(dir, ".git")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return ""
}

// IsIsolatedWorktree 判定 cwd 本身是否为 git worktree 独立工作树（仅普通 .git 文件且 gitdir 指向 /worktrees/）。
func IsIsolatedWorktree(cwd string) bool {
	dir := strings.TrimSpace(cwd)
	if dir == "" {
		return false
	}
	gitPath := filepath.Join(dir, ".git")
	info, err := os.Lstat(gitPath)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 16*1024 {
		return false
	}
	raw, err := os.ReadFile(gitPath)
	if err != nil {
		return false
	}
	return worktreeGitdirPattern.Match(raw)
}

// LoadProjectInstructions 扫描 cwd 到 Git 仓根（非 Git 仓仅扫 cwd 自身）的指令文件，返回由远及近排序的列表。
func LoadProjectInstructions(cwd string) []ProjectInstruction {
	start := filepath.Clean(strings.TrimSpace(cwd))
	if start == "" || start == "." {
		return nil
	}
	repoRoot := FindRepoRoot(start)
	var dirs []string
	if repoRoot == "" {
		dirs = []string{start}
	} else {
		cur := start
		for depth := 0; depth < MaxInstructionDepth; depth++ {
			dirs = append(dirs, cur)
			if sameCleanPath(cur, repoRoot) {
				break
			}
			parent := filepath.Dir(cur)
			if parent == cur {
				break
			}
			cur = parent
		}
		// 转为由远及近：仓库根先出现，子目录后出现（近处覆盖远处）。
		slices.Reverse(dirs)
	}

	var out []ProjectInstruction
	for _, dir := range dirs {
		if inst, ok := readFirstInstructionInDir(dir); ok {
			out = append(out, inst)
		}
	}
	return out
}

func readFirstInstructionInDir(dir string) (ProjectInstruction, bool) {
	found, ok := findFirstInstructionInDir(dir, InstructionByteLimit+4096)
	if !ok {
		return ProjectInstruction{}, false
	}
	displayPath := filepath.ToSlash(found.Path)
	return ProjectInstruction{
		Path:    displayPath,
		Content: truncateInstructionBytes(found.Trimmed, displayPath),
	}, true
}

// findFirstInstructionInDir 按 instructionCandidates 顺序返回 dir 下首个合法且非空白的项目指令文件。
// maxReadBytes > 0 时仅读取上限字节用于提示词截断，<= 0 时读取完整内容。
func findFirstInstructionInDir(dir string, maxReadBytes int64) (foundInstruction, bool) {
	dirCanon, err := filepath.EvalSymlinks(dir)
	if err != nil {
		dirCanon = filepath.Clean(dir)
	}
	for _, rel := range instructionCandidates {
		found, ok := inspectCandidateInstructionFile(dir, dirCanon, rel, maxReadBytes)
		if !ok || found.Trimmed == "" {
			continue
		}
		return found, true
	}
	return foundInstruction{}, false
}

func inspectCandidateInstructionFile(dir, dirCanon, rel string, maxReadBytes int64) (foundInstruction, bool) {
	// 若候选位于子目录（如 .agent/AGENTS.md），先校验父子目录非符号链接，防止目录级软链穿透。
	if subDir := filepath.Dir(rel); subDir != "." && subDir != "" {
		subPath := filepath.Join(dir, subDir)
		subInfo, sErr := os.Lstat(subPath)
		if sErr != nil || subInfo.Mode()&os.ModeSymlink != 0 || !subInfo.IsDir() {
			return foundInstruction{}, false
		}
	}
	p := filepath.Join(dir, rel)
	info, err := os.Lstat(p)
	if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return foundInstruction{}, false
	}
	if !isPathWithinDir(dirCanon, p) {
		return foundInstruction{}, false
	}
	raw, rErr := readInstructionBytes(p, maxReadBytes)
	if rErr != nil {
		return foundInstruction{}, false
	}
	// 兼容 Windows UTF-8 BOM。
	content := string(bytes.TrimPrefix(raw, []byte{0xEF, 0xBB, 0xBF}))
	return foundInstruction{
		Path:    p,
		Raw:     raw,
		Content: content,
		Trimmed: strings.TrimSpace(content),
	}, true
}

func readInstructionBytes(path string, maxReadBytes int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() {
		_ = f.Close() // 只读句柄关闭错误不影响已读内容。
	}()
	if maxReadBytes > 0 {
		return io.ReadAll(io.LimitReader(f, maxReadBytes))
	}
	return io.ReadAll(f)
}

func isPathWithinDir(dirCanon, targetPath string) bool {
	targetCanon, err := filepath.EvalSymlinks(targetPath)
	if err != nil {
		return false
	}
	dCmp, tCmp := dirCanon, targetCanon
	if runtime.GOOS == "darwin" || runtime.GOOS == "windows" {
		dCmp = strings.ToLower(dCmp)
		tCmp = strings.ToLower(tCmp)
	}
	rel, err := filepath.Rel(dCmp, tCmp)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return false
	}
	return true
}

// truncateInstructionBytes 按 UTF-8 字符边界截断至 InstructionByteLimit 并附加英文路径提示（i18n-exempt）。
func truncateInstructionBytes(content, displayPath string) string {
	if len(content) <= InstructionByteLimit {
		return content
	}
	cut := InstructionByteLimit
	for cut > 0 && !utf8.RuneStart(content[cut]) {
		cut--
	}
	quotedPath, err := json.Marshal(displayPath)
	if err != nil {
		quotedPath = []byte(`"` + displayPath + `"`)
	}
	return content[:cut] + "\n\n[Instructions truncated at 100 KiB. Read the complete file at " + string(quotedPath) + " before acting on rules outside this excerpt.]"
}

func sameCleanPath(a, b string) bool {
	return filepath.Clean(a) == filepath.Clean(b)
}
