// chat_markdown_files.go 负责识别与渲染 Markdown 中的工作区文件路径芯片、存在性缓存与文本摘要提取。
package main

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"plume/internal/workspace"
)

// --- Markdown 文件链接芯片、内嵌图片与表格扩展（对齐旧 Plume MarkdownLink / MarkdownImage / MarkdownTable）---

type workspaceFileRef struct {
	absPath    string
	relPath    string
	line       int
	endLine    int
	isDir      bool
	external   bool
	candidates []string
	ok         bool
}

// workspacePathKind 是磁盘上一个路径的样子，文件签按它决定画文件还是文件夹。
type workspacePathKind int

const (
	workspacePathMissing workspacePathKind = iota
	workspacePathFile
	workspacePathDir
)

var plausibleFileExts = map[string]bool{
	".go": true, ".ts": true, ".tsx": true, ".js": true, ".jsx": true, ".mjs": true, ".cjs": true,
	".py": true, ".rs": true, ".rb": true, ".java": true, ".kt": true, ".swift": true, ".c": true,
	".h": true, ".cc": true, ".cpp": true, ".hpp": true, ".cs": true, ".php": true, ".zig": true,
	".sh": true, ".bash": true, ".zsh": true, ".fish": true, ".ps1": true,
	".md": true, ".mdx": true, ".txt": true, ".json": true, ".jsonc": true, ".yaml": true, ".yml": true,
	".toml": true, ".ini": true, ".env": true, ".xml": true, ".html": true, ".htm": true,
	".css": true, ".scss": true, ".less": true, ".sql": true, ".graphql": true, ".proto": true,
	".dockerfile": true, ".makefile": true, ".mod": true, ".sum": true, ".lock": true,
	".png": true, ".jpg": true, ".jpeg": true, ".gif": true, ".webp": true, ".svg": true, ".pdf": true,
	".csv": true, ".tsv": true,
}

func isPlausibleFileCode(code string) bool {
	s := strings.TrimSpace(code)
	if len(s) < 2 || len(s) > 260 {
		return false
	}
	if strings.ContainsAny(s, " \t\r\n<>\"'()[]{}`") {
		return false
	}
	if strings.HasPrefix(s, "http://") || strings.HasPrefix(s, "https://") || strings.HasPrefix(s, "mailto:") {
		return false
	}
	pathPart, _, _ := splitFilePathAndLine(s)
	if pathPart == "" || strings.HasPrefix(pathPart, "-") {
		return false
	}
	ext := strings.ToLower(filepath.Ext(pathPart))
	if ext != "" && plausibleFileExts[ext] {
		return true
	}
	if strings.Contains(pathPart, "/") && !strings.HasPrefix(pathPart, "//") {
		base := filepath.Base(pathPart)
		return base != "" && base != "." && base != ".."
	}
	switch filepath.Base(pathPart) {
	case "Makefile", "Dockerfile", "README", "LICENSE", "go.mod", "go.sum", "package.json", "Cargo.toml":
		return true
	}
	return false
}

// splitFilePathAndLine 把 "src/app.go:42-50" / "src/app.go:42:8" / "src/app.go#L42-L50" 拆成路径与行号。
func splitFilePathAndLine(raw string) (pathPart string, line, endLine int) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", 0, 0
	}
	// 先处理 #L12 / #L12-L20 / #12
	if hash := strings.LastIndexByte(s, '#'); hash > 0 {
		frag := s[hash+1:]
		if l1, l2, ok := parseLineRangeSpec(frag); ok {
			return s[:hash], l1, l2
		}
	}
	// 再处理末尾 :line / :line:col / :line-endLine（保留 Windows 盘符 C:\）
	tailStart := strings.LastIndexByte(s, '/')
	if tailStart < 0 {
		tailStart = 0
	}
	if colon := strings.IndexByte(s[tailStart:], ':'); colon >= 0 {
		idx := tailStart + colon
		// 跳过 Windows 驱动器盘符（如 C:\foo）
		if idx == 1 && len(s) > 2 && (s[2] == '\\' || s[2] == '/') {
			if next := strings.IndexByte(s[3:], ':'); next >= 0 {
				idx = 3 + next
			} else {
				return s, 0, 0
			}
		}
		spec := s[idx+1:]
		// 去掉可选 :col 后缀
		if c2 := strings.IndexByte(spec, ':'); c2 > 0 {
			spec = spec[:c2]
		}
		if l1, l2, ok := parseLineRangeSpec(spec); ok {
			return s[:idx], l1, l2
		}
	}
	return s, 0, 0
}

func parseLineRangeSpec(spec string) (int, int, bool) {
	s := strings.TrimSpace(spec)
	if s == "" {
		return 0, 0, false
	}
	s = strings.TrimPrefix(strings.TrimPrefix(s, "L"), "l")
	if dash := strings.IndexByte(s, '-'); dash > 0 {
		left := s[:dash]
		right := strings.TrimPrefix(strings.TrimPrefix(s[dash+1:], "L"), "l")
		a, err1 := strconv.Atoi(left)
		b, err2 := strconv.Atoi(right)
		if err1 == nil && err2 == nil && a > 0 && b >= a {
			return a, b, true
		}
		return 0, 0, false
	}
	n, err := strconv.Atoi(s)
	if err == nil && n > 0 {
		return n, 0, true
	}
	return 0, 0, false
}

func (a *app) workspacePathKindOf(cwd, absPath string) workspacePathKind {
	if absPath == "" {
		return workspacePathMissing
	}
	clean := filepath.Clean(absPath)
	if v := a.currentView(); v != nil && v.touchedFiles[clean] {
		return workspacePathFile
	}
	if a.fileExistCWD != cwd {
		a.fileExistCWD = cwd
		a.fileExistCache = map[string]workspacePathKind{}
	}
	if a.fileExistCache == nil {
		a.fileExistCache = map[string]workspacePathKind{}
	}
	if kind, seen := a.fileExistCache[clean]; seen {
		return kind
	}
	if len(a.fileExistCache) > 512 {
		a.fileExistCache = map[string]workspacePathKind{}
	}
	kind := workspacePathMissing
	if info, err := os.Stat(clean); err == nil {
		if info.IsDir() {
			kind = workspacePathDir
		} else {
			kind = workspacePathFile
		}
	}
	a.fileExistCache[clean] = kind
	return kind
}

func (a *app) externalPathKindOf(absPath string) workspacePathKind {
	if absPath == "" {
		return workspacePathMissing
	}
	clean := filepath.Clean(absPath)
	if a.extFileExistCache == nil {
		a.extFileExistCache = map[string]workspacePathKind{}
	}
	if kind, seen := a.extFileExistCache[clean]; seen {
		return kind
	}
	if len(a.extFileExistCache) > 256 {
		a.extFileExistCache = map[string]workspacePathKind{}
	}
	kind := workspacePathMissing
	if info, err := os.Stat(clean); err == nil {
		if info.IsDir() {
			kind = workspacePathDir
		} else {
			kind = workspacePathFile
		}
	}
	a.extFileExistCache[clean] = kind
	return kind
}

func (a *app) invalidateFileExistCache() {
	a.fileExistCache = nil
	a.extFileExistCache = nil
}

func (a *app) parseWorkspaceFileRef(cwd, raw string) workspaceFileRef {
	return a.parseWorkspaceFileRefFor(cwd, raw, true)
}

func (a *app) parseWorkspaceFileRefFor(cwd, raw string, allowFuzzy bool) workspaceFileRef {
	s := strings.TrimSpace(raw)
	if s == "" || strings.HasPrefix(s, "#") || strings.HasPrefix(s, "http://") || strings.HasPrefix(s, "https://") || strings.HasPrefix(s, "mailto:") {
		return workspaceFileRef{}
	}
	// 内部已鉴权工作区外文件签：仅接受本进程 CodeLink 用随机 Nonce 签发的令牌，彻底阻止恶意 Markdown 伪造。
	if strings.HasPrefix(s, localLinkScheme) {
		ref, ok := decodeLocalFileLinkDest(s)
		if !ok {
			return workspaceFileRef{}
		}
		canonAbs := workspace.Canonical(ref.absPath)
		if workspace.IsSecretPath(canonAbs) || workspace.IsDataDirPath(a.dataDir, canonAbs) {
			return workspaceFileRef{}
		}
		if err := isSafeLocalPreviewPath(ref.absPath, nil); err != nil {
			return workspaceFileRef{}
		}
		return ref
	}
	isFileURL := false
	if strings.HasPrefix(s, "file://") {
		isFileURL = true
		s = strings.TrimPrefix(s, "file://")
		if unesc, err := url.PathUnescape(s); err == nil {
			s = unesc
		}
	}
	pathPart, line, endLine := splitFilePathAndLine(s)
	if pathPart == "" || strings.ContainsAny(pathPart, "\x00\r\n") {
		return workspaceFileRef{}
	}
	// 1. 本机绝对路径（含 ~/）：仅允许行内代码纯路径与已鉴权内部芯片只读看工作区外非敏感文件；
	//    外部显式 file:// 链接仍严格限制在当前工作区（及额外源目录）内，阻止越界穿越。
	if filepath.IsAbs(pathPart) || strings.HasPrefix(pathPart, "~/") || strings.HasPrefix(pathPart, `~\`) {
		ref := a.resolveAbsoluteLocalFileRef(pathPart, line, endLine)
		if !ref.ok {
			return workspaceFileRef{}
		}
		if cwd != "" {
			canonCWD := workspace.Canonical(cwd)
			canonAbs := workspace.Canonical(ref.absPath)
			inWorkspace := workspace.WithinOrIs(canonCWD, canonAbs)
			if !inWorkspace {
				if p := a.currentProject(); p != nil {
					for _, extra := range p.ExtraFolders() {
						if workspace.WithinOrIs(extra, canonAbs) {
							inWorkspace = true
							break
						}
					}
				}
			}
			if inWorkspace {
				ref.external = false
				ref.relPath = relativeDisplayPath(canonCWD, canonAbs)
				if ref.isDir {
					ref.relPath += string(filepath.Separator)
				}
				return ref
			}
		}
		if isFileURL {
			return workspaceFileRef{}
		}
		return ref
	}
	if cwd == "" {
		return workspaceFileRef{}
	}
	abs := filepath.Clean(filepath.Join(cwd, filepath.FromSlash(pathPart)))
	canonCWD := workspace.Canonical(cwd)
	canonAbs := workspace.Canonical(abs)
	// 仅识别当前工作区（及当前项目额外源目录）内非敏感路径，阻止 ../ 越界访问。
	if workspace.IsSecretPath(canonAbs) || workspace.IsDataDirPath(a.dataDir, canonAbs) {
		return workspaceFileRef{}
	}
	inWorkspace := workspace.WithinOrIs(canonCWD, canonAbs)
	if !inWorkspace {
		if p := a.currentProject(); p != nil {
			for _, extra := range p.ExtraFolders() {
				if workspace.WithinOrIs(extra, canonAbs) {
					inWorkspace = true
					break
				}
			}
		}
	}
	if !inWorkspace {
		return workspaceFileRef{}
	}
	kind := a.workspacePathKindOf(cwd, abs)
	if kind == workspacePathMissing {
		// 2. git ls-files 模糊查找：直接路径不存在且允许模糊查找时，按基名/末尾路径段匹配唯一或同名候选。
		if !allowFuzzy || strings.HasPrefix(pathPart, "../") || strings.HasPrefix(pathPart, `..\`) {
			return workspaceFileRef{}
		}
		gitFiles := a.ensureGitFilesIndex(cwd)
		rawMatches := matchGitFilesFuzzy(cwd, gitFiles, pathPart)
		matches := make([]string, 0, len(rawMatches))
		for _, mAbs := range rawMatches {
			canonM := workspace.Canonical(mAbs)
			if workspace.IsSecretPath(canonM) || workspace.IsDataDirPath(a.dataDir, canonM) {
				continue
			}
			matches = append(matches, mAbs)
		}
		if len(matches) == 0 {
			return workspaceFileRef{}
		}
		if len(matches) == 1 {
			mAbs := matches[0]
			canonM := workspace.Canonical(mAbs)
			return workspaceFileRef{
				absPath: mAbs,
				relPath: relativeDisplayPath(canonCWD, canonM),
				line:    line,
				endLine: endLine,
				ok:      true,
			}
		}
		return workspaceFileRef{
			absPath:    matches[0],
			relPath:    pathPart,
			line:       line,
			endLine:    endLine,
			candidates: matches,
			ok:         true,
		}
	}
	// 文件夹没有行：`src/:12` 不是一个能定位的地方，照普通文字显示。
	if kind == workspacePathDir && line > 0 {
		return workspaceFileRef{}
	}
	rel := relativeDisplayPath(canonCWD, canonAbs)
	if kind == workspacePathDir {
		// 和旧 Plume 一样，提示和复制出来的路径以分隔符结尾，一眼看出是文件夹。
		rel += string(filepath.Separator)
	}
	return workspaceFileRef{
		absPath: abs,
		relPath: rel,
		line:    line,
		endLine: endLine,
		isDir:   kind == workspacePathDir,
		ok:      true,
	}
}

func formatPathWithLine(path string, line, endLine int) string {
	if line <= 0 {
		return path
	}
	if endLine > line {
		return fmt.Sprintf("%s:%d-%d", path, line, endLine)
	}
	return fmt.Sprintf("%s:%d", path, line)
}
