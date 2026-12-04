// memory_worktree.go 实现纯 Go 的 Git 工作树主仓路径归属解析与确定性项目存储键生成。
package memory

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

const (
	worktreeMaxAncestors = 64
	maxDotGitFileBytes   = 4096
)

// ResolveCanonicalProject 将任意工作目录（含 Git worktree 或其子目录）归属到规范化的主仓项目路径：
//   - 若 cwd 处于 Git worktree（.git 为普通文件且 gitdir 指向 `<main>/.git/worktrees/<name>` 或存在 commondir），
//     自动解析并返回主检出仓库的规范根目录；
//   - 若为普通 Git 仓库或子模块，返回对应仓库根目录；
//   - 若不在 Git 仓库中，返回规范化后的 cwd 绝对路径。
func ResolveCanonicalProject(cwd string) string {
	trimmed := strings.TrimSpace(cwd)
	if trimmed == "" {
		return ""
	}
	abs, err := filepath.Abs(trimmed)
	if err != nil {
		return filepath.Clean(trimmed)
	}
	realStart := canonicalPath(abs)

	cur := realStart
	for range worktreeMaxAncestors {
		dotGit := filepath.Join(cur, ".git")
		info, lErr := os.Lstat(dotGit)
		if lErr == nil {
			// 先 Lstat 防符号链接伪造 .git 指针。
			if info.Mode()&os.ModeSymlink != 0 {
				return realStart
			}
			if info.IsDir() {
				return canonicalPath(cur)
			}
			if info.Mode().IsRegular() && info.Size() > 0 && info.Size() <= maxDotGitFileBytes {
				if mainRoot, ok := resolveWorktreeMainRoot(cur, dotGit); ok {
					return canonicalPath(mainRoot)
				}
				return canonicalPath(cur)
			}
			return realStart
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		cur = parent
	}
	return realStart
}

// ProjectStorageKey 为规范化后的主仓路径生成稳定、无路径穿越风险的目录键。
// 在 darwin/windows 平台统一折叠大小写，避免大小写变体分裂项目记忆目录。
func ProjectStorageKey(canonicalProjectPath string) string {
	return projectStorageKeyForOS(canonicalProjectPath, runtime.GOOS)
}

func projectStorageKeyForOS(canonicalProjectPath, goos string) string {
	norm := strings.TrimSpace(canonicalProjectPath)
	if norm == "" {
		return ""
	}
	clean := filepath.Clean(norm)
	hashInput := filepath.ToSlash(clean)
	if goos == "darwin" || goos == "windows" {
		hashInput = strings.ToLower(hashInput)
	}
	sum := sha256.Sum256([]byte(hashInput))
	prefix := hex.EncodeToString(sum[:8])
	base := sanitizeKeySegment(filepath.Base(clean))
	if base == "" {
		return prefix
	}
	return base + "-" + prefix
}

func resolveWorktreeMainRoot(worktreeDir, dotGitFile string) (string, bool) {
	raw, err := os.ReadFile(dotGitFile)
	if err != nil {
		return "", false
	}
	gitDir := parseGitDirLine(string(raw))
	if gitDir == "" {
		return "", false
	}
	if !filepath.IsAbs(gitDir) {
		gitDir = filepath.Join(worktreeDir, gitDir)
	}
	// 对 gitDir 全路径段校验无软链并解析真实路径。
	realGitDir, ok := resolveDirNoSymlinkSegments(gitDir)
	if !ok {
		return "", false
	}

	// 强制读取 <realGitDir>/gitdir 反向指针，验证主仓确实双向指向当前 worktreeDir/.git。
	if !verifyWorktreeBackPointer(realGitDir, dotGitFile) {
		return "", false
	}

	// 1. 解析 common 目录（优先 commondir，缺失时兼容无 commondir 的 `<common>/worktrees/<name>`）。
	realCommon, ok := resolveWorktreeCommonDir(realGitDir)
	if !ok {
		return "", false
	}

	// 2. 物理归属关系硬校验：realGitDir 必须直接位于 `<realCommon>/worktrees/<single-name>` 下，
	// 彻底封死本地自洽 3 文件 + 伪造 commondir 跨目录认领受害者主仓。
	if !verifyWorktreePhysicalOwnership(realGitDir, realCommon) {
		return "", false
	}

	// 3. 标准非 bare 主仓（`.git` 目录）返回其父目录；bare repo（含 HEAD+objects 或 *.git）返回自身。
	if isDotGitDirName(filepath.Base(realCommon)) {
		mainRoot := filepath.Dir(realCommon)
		if mainRoot == realCommon || mainRoot == "" {
			return "", false
		}
		return mainRoot, true
	}
	if isBareGitRepoDir(realCommon) {
		return realCommon, true
	}
	return "", false
}

func resolveWorktreeCommonDir(realGitDir string) (string, bool) {
	commonFile := filepath.Join(realGitDir, "commondir")
	cInfo, cErr := os.Lstat(commonFile)
	if cErr == nil {
		if cInfo.Mode()&os.ModeSymlink != 0 || !cInfo.Mode().IsRegular() || cInfo.Size() <= 0 || cInfo.Size() > maxDotGitFileBytes {
			return "", false
		}
		commonRaw, rErr := os.ReadFile(commonFile)
		if rErr != nil {
			return "", false
		}
		common := firstNonEmptyLine(string(commonRaw))
		if common == "" {
			return "", false
		}
		if !filepath.IsAbs(common) {
			common = filepath.Join(realGitDir, common)
		}
		return resolveDirNoSymlinkSegments(common)
	}
	if !errors.Is(cErr, os.ErrNotExist) {
		return "", false
	}
	// 无 commondir 文件时兼容精简 `<common>/worktrees/<name>` 结构（排除 `modules/<name>` 子模块）。
	parentDir := filepath.Dir(realGitDir)
	if filepath.Base(parentDir) != "worktrees" {
		return "", false
	}
	candCommon := filepath.Dir(parentDir)
	if candCommon == parentDir || candCommon == "" {
		return "", false
	}
	return resolveDirNoSymlinkSegments(candCommon)
}

// verifyWorktreePhysicalOwnership 强校验 realGitDir 物理上直接位于 `<realCommon>/worktrees/<single-name>` 下。
func verifyWorktreePhysicalOwnership(realGitDir, realCommon string) bool {
	wtName := filepath.Base(realGitDir)
	if wtName == "" || wtName == "." || wtName == ".." || wtName == string(filepath.Separator) {
		return false
	}
	parentDir := filepath.Dir(realGitDir)
	if parentDir == realGitDir {
		return false
	}
	worktreesDir := filepath.Join(realCommon, "worktrees")
	wtInfo, err := os.Lstat(worktreesDir)
	if err != nil || wtInfo.Mode()&os.ModeSymlink != 0 || !wtInfo.IsDir() {
		return false
	}
	parentInfo, err := os.Lstat(parentDir)
	if err != nil || parentInfo.Mode()&os.ModeSymlink != 0 || !parentInfo.IsDir() {
		return false
	}
	return os.SameFile(parentInfo, wtInfo)
}

func isDotGitDirName(base string) bool {
	if runtime.GOOS == "darwin" || runtime.GOOS == "windows" {
		return strings.EqualFold(base, ".git")
	}
	return base == ".git"
}

// isBareGitRepoDir 判断非 `.git` 目录是否为合法 bare Git 仓库（存在 HEAD+objects 或命名满足 *.git）。
func isBareGitRepoDir(dir string) bool {
	base := filepath.Base(dir)
	if len(base) > len(".git") && strings.HasSuffix(strings.ToLower(base), ".git") {
		return true
	}
	headInfo, hErr := os.Lstat(filepath.Join(dir, "HEAD"))
	if hErr != nil || headInfo.Mode()&os.ModeSymlink != 0 || !headInfo.Mode().IsRegular() {
		return false
	}
	objInfo, oErr := os.Lstat(filepath.Join(dir, "objects"))
	if oErr != nil || objInfo.Mode()&os.ModeSymlink != 0 || !objInfo.IsDir() {
		return false
	}
	return true
}

// verifyWorktreeBackPointer 校验 `<realGitDir>/gitdir` 反向指针为普通文件且物理指向当前 worktree 的 `.git` 文件。
func verifyWorktreeBackPointer(realGitDir, dotGitFile string) bool {
	backFile := filepath.Join(realGitDir, "gitdir")
	bInfo, err := os.Lstat(backFile)
	if err != nil || bInfo.Mode()&os.ModeSymlink != 0 || !bInfo.Mode().IsRegular() || bInfo.Size() <= 0 || bInfo.Size() > maxDotGitFileBytes {
		return false
	}
	raw, err := os.ReadFile(backFile)
	if err != nil {
		return false
	}
	backTarget := firstNonEmptyLine(string(raw))
	if backTarget == "" {
		return false
	}
	if !filepath.IsAbs(backTarget) {
		backTarget = filepath.Join(realGitDir, backTarget)
	}
	backTarget = filepath.Clean(backTarget)
	if _, ok := resolveDirNoSymlinkSegments(filepath.Dir(backTarget)); !ok {
		return false
	}
	tInfo, tErr := os.Lstat(backTarget)
	if tErr != nil || tInfo.Mode()&os.ModeSymlink != 0 || !tInfo.Mode().IsRegular() {
		return false
	}
	dInfo, dErr := os.Lstat(dotGitFile)
	if dErr != nil || dInfo.Mode()&os.ModeSymlink != 0 || !dInfo.Mode().IsRegular() {
		return false
	}
	return os.SameFile(tInfo, dInfo)
}

// resolveDirNoSymlinkSegments 逐段 Lstat 校验绝对目录路径无符号链接（放行 macOS 系统根别名 /var、/tmp、/etc）并解析真实路径。
func resolveDirNoSymlinkSegments(rawPath string) (string, bool) {
	trimmed := strings.TrimSpace(rawPath)
	if trimmed == "" || !filepath.IsAbs(trimmed) {
		return "", false
	}
	clean := filepath.Clean(trimmed)
	vol := filepath.VolumeName(clean)
	rest := strings.TrimPrefix(clean, vol)
	parts := strings.Split(filepath.ToSlash(rest), "/")

	cur := vol + string(filepath.Separator)
	for _, part := range parts {
		if part == "" || part == "." {
			continue
		}
		cur = filepath.Join(cur, part)
		info, err := os.Lstat(cur)
		if err != nil {
			return "", false
		}
		if info.Mode()&os.ModeSymlink != 0 {
			if runtime.GOOS == "darwin" && isDarwinSystemRootSymlink(cur) {
				st, sErr := os.Stat(cur)
				if sErr != nil || !st.IsDir() {
					return "", false
				}
				continue
			}
			return "", false
		}
		if !info.IsDir() {
			return "", false
		}
	}
	realPath, err := filepath.EvalSymlinks(clean)
	if err != nil {
		return "", false
	}
	realPath = filepath.Clean(realPath)
	info, err := os.Lstat(realPath)
	if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return "", false
	}
	return realPath, true
}

func isDarwinSystemRootSymlink(p string) bool {
	clean := filepath.Clean(p)
	switch clean {
	case "/var", "/tmp", "/etc":
		target, err := os.Readlink(clean)
		if err != nil {
			return false
		}
		want := "private" + clean
		return target == want || target == "/"+want
	default:
		return false
	}
}

func firstNonEmptyLine(text string) string {
	for _, line := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		if t := strings.TrimSpace(line); t != "" {
			return t
		}
	}
	return ""
}

func parseGitDirLine(text string) string {
	for _, line := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		trimmed := strings.TrimSpace(line)
		if len(trimmed) >= len("gitdir:") && strings.EqualFold(trimmed[:len("gitdir:")], "gitdir:") {
			return strings.TrimSpace(trimmed[len("gitdir:"):])
		}
	}
	return ""
}

// canonicalPath 仅做 Clean + EvalSymlinks，保留真实磁盘大小写（兼容 macOS Case-Sensitive APFS 卷）。
func canonicalPath(p string) string {
	clean := filepath.Clean(p)
	if resolved, err := filepath.EvalSymlinks(clean); err == nil {
		clean = filepath.Clean(resolved)
	}
	return clean
}

// sameCanonicalPath 判断两个项目路径是否等价：优先使用 os.SameFile 物理比对，不可用时再按平台回落。
func sameCanonicalPath(a, b string) bool {
	return sameCanonicalPathForOS(a, b, runtime.GOOS)
}

func sameCanonicalPathForOS(a, b, goos string) bool {
	na := strings.TrimSpace(a)
	nb := strings.TrimSpace(b)
	if na == "" || nb == "" {
		return false
	}
	ca := canonicalPath(na)
	cb := canonicalPath(nb)
	if ca == cb {
		return true
	}
	if ia, errA := os.Stat(ca); errA == nil {
		if ib, errB := os.Stat(cb); errB == nil {
			return os.SameFile(ia, ib)
		}
	}
	if goos == "darwin" || goos == "windows" {
		return strings.EqualFold(ca, cb)
	}
	return false
}

func sanitizeKeySegment(name string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(name) {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_':
			b.WriteRune(r)
		case r == ' ' || r == '.':
			b.WriteByte('-')
		}
		if b.Len() >= 24 {
			break
		}
	}
	return strings.Trim(b.String(), "-_")
}
