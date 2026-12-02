// chat_markdown_files.go 负责识别与渲染 Markdown 中的工作区文件路径芯片、存在性缓存与文本摘要提取。
package main

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/workspace"
)

// --- Markdown 文件链接芯片、内嵌图片与表格扩展（对齐旧 Plume MarkdownLink / MarkdownImage / MarkdownTable）---

type workspaceFileRef struct {
	absPath string
	relPath string
	written string
	cwd     string
	line    int
	endLine int
	isDir   bool
	choices []workspacePathMatch
	ok      bool
}

func (ref workspaceFileRef) withChoice(choice workspacePathMatch) workspaceFileRef {
	ref.absPath = choice.absPath
	ref.relPath = choice.relPath
	ref.isDir = choice.kind == workspacePathDir
	ref.choices = nil
	return ref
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
	// 先处理 #L12 / #L12-L20 / #12；其他末尾锚点从本机路径上去掉。
	if hash := strings.LastIndexByte(s, '#'); hash > strings.LastIndexAny(s, `/\`) {
		frag := s[hash+1:]
		if l1, l2, ok := parseLineRangeSpec(frag); ok {
			return s[:hash], l1, l2
		}
		return s[:hash], 0, 0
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
		if err1 == nil && err2 == nil && a > 0 && b > 0 {
			return min(a, b), max(a, b), true
		}
		return 0, 0, false
	}
	n, err := strconv.Atoi(s)
	if err == nil && n > 0 {
		return n, 0, true
	}
	return 0, 0, false
}

const workspaceFileQueryScheme = "plume-file:"

func encodeWorkspaceFileQuery(raw string) string {
	return workspaceFileQueryScheme + url.QueryEscape(strings.TrimSpace(raw))
}

func decodeWorkspaceFileQuery(raw string) (string, bool) {
	s := strings.TrimSpace(raw)
	if strings.HasPrefix(s, workspaceFileQueryScheme) {
		decoded, err := url.QueryUnescape(strings.TrimPrefix(s, workspaceFileQueryScheme))
		return decoded, err == nil
	}
	if !strings.HasPrefix(strings.ToLower(s), "file://") {
		return s, true
	}
	u, err := url.Parse(s)
	if err != nil || u.Host != "" && !strings.EqualFold(u.Host, "localhost") {
		return "", false
	}
	path, err := url.PathUnescape(u.EscapedPath())
	if err != nil {
		return "", false
	}
	if u.Fragment != "" {
		path += "#" + u.Fragment
	}
	return path, true
}

func (a *app) touchedWorkspacePaths(cwd, written string) []workspacePathMatch {
	view := a.currentView()
	query, ok := workspaceRelativePath(cwd, written)
	if !ok || view == nil || len(view.touchedFiles) == 0 {
		return nil
	}
	matches := make([]workspacePathMatch, 0, 1)
	for path := range view.touchedFiles {
		clean := filepath.Clean(path)
		rel, safe := workspaceRelativePath(cwd, clean)
		if !safe {
			continue
		}
		if rel == query || strings.HasSuffix(rel, "/"+query) {
			matches = append(matches, workspacePathMatch{absPath: clean, relPath: rel, kind: workspacePathFile})
		}
	}
	sort.Slice(matches, func(i, j int) bool { return matches[i].relPath < matches[j].relPath })
	return matches
}

// parseWorkspaceFileRef 仅供同步逻辑与单元测试解析按原样可达的路径；界面渲染使用后台索引版本。
func (a *app) parseWorkspaceFileRef(cwd, raw string) workspaceFileRef {
	s, decoded := decodeWorkspaceFileQuery(raw)
	if !decoded {
		return workspaceFileRef{}
	}
	pathPart, line, endLine := splitFilePathAndLine(s)
	if pathPart == "" || strings.ContainsAny(pathPart, "\x00\r\n") || !workspacePathAllowed(cwd, pathPart) {
		return workspaceFileRef{}
	}
	absPath := filepath.FromSlash(pathPart)
	if !filepath.IsAbs(absPath) {
		if cwd == "" {
			return workspaceFileRef{}
		}
		absPath = filepath.Join(cwd, absPath)
	}
	rel, relErr := filepath.Rel(cwd, absPath)
	if relErr != nil || workspacePathHasSymlink(cwd, filepath.ToSlash(rel)) {
		return workspaceFileRef{}
	}
	canonAbs := workspace.Canonical(absPath)
	if workspace.IsSecretPath(canonAbs) || workspace.IsDataDirPath(a.dataDir, canonAbs) {
		return workspaceFileRef{}
	}
	info, err := os.Lstat(absPath)
	if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.IsDir() && !info.Mode().IsRegular() || info.IsDir() && line > 0 {
		return workspaceFileRef{}
	}
	kind := workspacePathFile
	if info.IsDir() {
		kind = workspacePathDir
	}
	match := workspacePathMatch{absPath: filepath.Clean(absPath), relPath: relativeDisplayPath(cwd, absPath), kind: kind}
	ref := workspaceFileRef{written: pathPart, cwd: cwd, line: line, endLine: endLine, ok: true}
	return ref.withChoice(match)
}

func (a *app) resolveWorkspaceFileRefUncached(cwd, raw string, services ui.Services) (workspaceFileRef, bool) {
	s, decoded := decodeWorkspaceFileQuery(raw)
	if !decoded || cwd == "" || s == "" || strings.HasPrefix(s, "#") || strings.HasPrefix(s, "http://") || strings.HasPrefix(s, "https://") || strings.HasPrefix(s, "mailto:") {
		return workspaceFileRef{}, true
	}
	pathPart, line, endLine := splitFilePathAndLine(s)
	if pathPart == "" || strings.ContainsAny(pathPart, "\x00\r\n") {
		return workspaceFileRef{}, true
	}
	matches, query, ready := markdownWorkspaceIndexes.locateWritten(cwd, pathPart, services)
	if !ready {
		return workspaceFileRef{}, false
	}
	if len(matches) == 0 {
		if safe, indexed := markdownWorkspaceIndexes.pathSafe(cwd, query); indexed && safe {
			matches = a.touchedWorkspacePaths(cwd, query)
		}
	}
	if a.dataDir != "" && len(matches) > 0 {
		filtered := make([]workspacePathMatch, 0, len(matches))
		for _, match := range matches {
			if !isLexicalSubpath(a.dataDir, match.absPath) {
				filtered = append(filtered, match)
			}
		}
		matches = filtered
	}
	if len(matches) == 0 {
		return workspaceFileRef{}, true
	}
	for _, match := range matches {
		if match.kind == workspacePathDir && line > 0 {
			return workspaceFileRef{}, true
		}
	}
	ref := workspaceFileRef{written: pathPart, cwd: cwd, line: line, endLine: endLine, choices: matches, ok: true}
	ref.isDir = matches[0].kind == workspacePathDir
	if len(matches) == 1 {
		ref = ref.withChoice(matches[0])
		if ref.relPath == "" {
			ref.relPath = relativeDisplayPath(cwd, ref.absPath)
		}
		if ref.isDir {
			ref.relPath = strings.TrimRight(ref.relPath, `/\`) + string(filepath.Separator)
		}
	}
	return ref, true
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

func fileKindSVGAndColor(ext string, p palette) (*ui.SVG, ui.Color) {
	switch strings.ToLower(ext) {
	case ".go":
		return iconFileCode, ui.Hex("#00add8")
	case ".ts", ".tsx":
		return iconFileCode, ui.Hex("#3178c6")
	case ".js", ".jsx", ".mjs", ".cjs":
		return iconFileCode, ui.Hex("#b8860b").MixOklab(ui.Hex("#f7df1e"), p.darkMix)
	case ".py":
		return iconFileCode, ui.Hex("#3776ab")
	case ".rs":
		return iconFileCode, ui.Hex("#ce5a28")
	case ".json", ".jsonc", ".yaml", ".yml", ".toml":
		return iconFileJson, p.warning
	case ".sh", ".bash", ".zsh":
		return iconTerminal, p.ok
	case ".css", ".scss", ".less":
		return iconFileCode, p.violet
	case ".html", ".htm", ".xml":
		return iconFileCode, ui.Hex("#e34c26")
	case ".md", ".mdx", ".txt":
		return iconFileText, p.inkMuted
	case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".svg":
		return iconImage, p.accent
	default:
		return iconFile, p.inkMuted
	}
}

// applyTooltipLook 给 markdown Preview 填的提示套上 Element.Tooltip 的主题外观（提示本身不带外观）。
func applyTooltipLook(c *ui.Context, tip ui.Element) {
	t := c.Theme()
	fill, text := t.Inverse, t.InverseText
	if fill == ui.Transparent {
		fill = t.Text
	}
	if text == ui.Transparent {
		text = t.Background
	}
	tip.MaxWidth(t.Space(80)).Padding(t.Space(1.25), t.Space(2)).Radius(t.Space(1.25)).
		Background(fill).TextColor(text).FontSize(t.FontSize-1).
		Shadow(0, 2, 8, 0, ui.RGBA(0, 0, 0, 0.2))
}

// markdownExcerpt 剥离常见 Markdown 语法符号，供左侧问题导航预览卡显示干净的回答前几行（对齐旧 Plume markdownExcerpt）。
func markdownExcerpt(src string) string {
	if src == "" {
		return ""
	}
	var out []string
	inFence := false
	for _, rawLine := range strings.Split(src, "\n") {
		line := strings.TrimSpace(rawLine)
		if strings.HasPrefix(line, "```") || strings.HasPrefix(line, "~~~") {
			inFence = !inFence
			continue
		}
		if line == "" || inFence {
			continue
		}
		// 跳过 Markdown 表格分隔线（如 | --- | --- |）并把表格单元格竖线转为空格。
		if strings.HasPrefix(line, "|") {
			trimmedCols := strings.Trim(line, "|:- \t")
			if trimmedCols == "" {
				continue
			}
			line = strings.Join(strings.Fields(strings.ReplaceAll(line, "|", " ")), " ")
		}
		for strings.HasPrefix(line, "#") || strings.HasPrefix(line, ">") {
			line = strings.TrimSpace(line[1:])
		}
		for _, prefix := range []string{"- [ ] ", "- [x] ", "- [X] ", "- ", "* ", "+ "} {
			if strings.HasPrefix(line, prefix) {
				line = strings.TrimSpace(line[len(prefix):])
				break
			}
		}
		line = strings.NewReplacer("**", "", "__", "", "~~", "", "`", "").Replace(line)
		line = strings.TrimSpace(line)
		if line != "" {
			out = append(out, line)
			if len(out) >= 4 {
				break
			}
		}
	}
	return strings.Join(out, " ")
}
