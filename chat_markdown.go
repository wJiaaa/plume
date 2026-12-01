package main

import (
	"fmt"
	"html"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/egoist/mygo/ui/markdown/parser"
	"github.com/kittors/satin-mygo/motion"

	"plume/internal/locales"
	"plume/internal/markdown"
)

type codeThemePreset struct {
	id   string
	name string
}

var codeThemePresets = []codeThemePreset{
	{id: "default", name: "Plume Default"},
	{id: "github", name: "GitHub"},
	{id: "one", name: "One"},
	{id: "tokyo", name: "Tokyo Night"},
	{id: "catppuccin", name: "Catppuccin"},
}

type mdThemeKey struct {
	palette      palette
	fontSize     float32
	codeFontSize float32
	codeTheme    string
}

// plumeMarkdownTheme 对齐 Plume markdown.css 的回复正文排版，同时支持用户调整字号与代码主题。
func plumeMarkdownTheme(p palette, bodyFontSize, codeFontSize float32, codeThemeID string) *markdown.Theme {
	if bodyFontSize <= 0 {
		bodyFontSize = 14
	}
	if codeFontSize <= 0 {
		codeFontSize = 13
	}
	strong, strongWeight := p.shell.Mix(p.ink, 0.95), 600
	// macOS 的苹方 / SF Pro 有真 500，配满色不发肥；其他平台用 600。
	if runtime.GOOS == "darwin" {
		strong, strongWeight = p.ink, 500
	}

	inlineCodeBg := p.ink.Alpha(0.075)
	sunk := p.shell.Mix(ui.RGB(0, 0, 0), 0.04)
	markBg := p.warning.Alpha(0.26)
	if p.dark {
		inlineCodeBg = p.ink.Alpha(0.10)
		sunk = p.shell.Mix(ui.RGB(0, 0, 0), 0.18)
		markBg = p.warning.Alpha(0.32)
	}

	const gap = 0.65
	th := &markdown.Theme{
		FontSize:            bodyFontSize,
		LineHeight:          1.6,
		CodeLineHeight:      1.6,
		LetterSpacing:       0.012,
		Text:                p.shell.Mix(p.ink, 0.88),
		Muted:               p.inkMuted,
		Link:                p.accent,
		LinkWeight:          500,
		Strong:              strong,
		StrongWeight:        strongWeight,
		Code:                p.ink,
		CodeBackground:      inlineCodeBg,
		CodeSize:            (codeFontSize * 0.92) / bodyFontSize,
		BlockSpacing:        gap,
		ItemSpacing:         0.3333,
		ListIndent:          1.3333,
		QuoteBar:            p.lineSoft,
		QuoteText:           p.inkMuted,
		QuoteBarWidth:       2,
		Rule:                p.ink.Alpha(0.20),
		CodeBlockBackground: sunk,
		CodeBlockBorder:     p.ink.Alpha(0.10),
		CodeBlockRadius:     p.rBtn,
		CodeBlockPadding:    12 / bodyFontSize,
		CodeColors:          plumeSyntaxColors(p, sunk, codeThemeID),
		TableBorder:         p.line,
		TableHeader:         p.card,
		TableCellPadding:    [2]float32{0.75, 0.4375},
		Mark:                markBg,
		Checkbox:            p.ok,
	}

	sizes := [6]float32{1.33333, 1.2, 1.06667, 1, 1, 1}
	margins := [6]float32{0.65, 0.6, 0.55, 0.35, 0, 0}
	bottoms := [6]float32{0.05, 0.05, 0.05, 0, 0, 0}
	letterSpacings := [6]float32{-0.015, -0.012, -0.01, -0.005, 0, 0}
	for i := range th.Headings {
		th.Headings[i] = markdown.HeadingStyle{
			Size:          sizes[i],
			Weight:        600,
			LetterSpacing: letterSpacings[i],
			Color:         p.ink,
			Top:           gap + margins[i]*sizes[i],
			Bottom:        gap + bottoms[i]*sizes[i],
		}
	}
	return th
}

// plumeSyntaxColors 按深浅模式与用户所选代码主题返回语法着色方案。
func plumeSyntaxColors(p palette, background ui.Color, themeID string) *editor.Theme {
	ct := &editor.Theme{Background: background, Text: p.ink}
	set := func(kind editor.TokenKind, color ui.Color) { ct.Tokens[kind].Color = color }
	apply := func(kw, str, num, cmt, fn, typ, v, op, punc, tag, prop string) {
		set(editor.TokenKeyword, ui.Hex(kw))
		set(editor.TokenString, ui.Hex(str))
		set(editor.TokenRegexp, ui.Hex(str))
		set(editor.TokenNumber, ui.Hex(num))
		set(editor.TokenConstant, ui.Hex(num))
		set(editor.TokenComment, ui.Hex(cmt))
		set(editor.TokenFunction, ui.Hex(fn))
		set(editor.TokenType, ui.Hex(typ))
		if v == "" {
			set(editor.TokenVariable, p.ink)
		} else {
			set(editor.TokenVariable, ui.Hex(v))
		}
		set(editor.TokenOperator, ui.Hex(op))
		set(editor.TokenPunctuation, ui.Hex(punc))
		set(editor.TokenTag, ui.Hex(tag))
		set(editor.TokenProperty, ui.Hex(prop))
	}

	if p.dark {
		switch themeID {
		case "github":
			apply("#ff7b72", "#a5d6ff", "#79c0ff", "#8b949e", "#d2a8ff", "#ffa657", "#ffa657", "#ff7b72", "#c9d1d9", "#7ee787", "#79c0ff")
		case "one":
			apply("#c678dd", "#98c379", "#d19a66", "#5c6370", "#61afef", "#e5c07b", "#e06c75", "#56b6c2", "#abb2bf", "#e06c75", "#d19a66")
		case "tokyo":
			apply("#bb9af7", "#9ece6a", "#ff9e64", "#565f89", "#7aa2f7", "#2ac3de", "#c0caf5", "#89ddff", "#9aa5ce", "#f7768e", "#73daca")
		case "catppuccin":
			apply("#cba6f7", "#a6e3a1", "#fab387", "#6c7086", "#89b4fa", "#f9e2af", "#f38ba8", "#89dceb", "#9399b2", "#f38ba8", "#94e2d5")
		default:
			apply("#ff678d", "#5dcd70", "#68cdf2", "#787c82", "#a77bfa", "#38c6f4", "#ffa35a", "#b388ff", "#7d8288", "#d568ea", "#ffa35a")
		}
		return ct
	}

	switch themeID {
	case "github":
		apply("#cf222e", "#0a3069", "#0550ae", "#6e7781", "#8250df", "#953800", "", "#cf222e", "#57606a", "#116329", "#0550ae")
	case "one":
		apply("#a626a4", "#50a14f", "#986801", "#a0a1a7", "#4078f2", "#c18401", "#e45649", "#0184bc", "#383a42", "#e45649", "#986801")
	case "tokyo":
		apply("#7847bd", "#587539", "#b15c00", "#848cb5", "#2e7de9", "#007197", "", "#006a83", "#6172b0", "#f52a65", "#118c74")
	case "catppuccin":
		apply("#8839ef", "#40a02b", "#fe640b", "#9ca0b0", "#1e66f5", "#df8e1d", "#d20f39", "#04a5e5", "#6c6f85", "#d20f39", "#179299")
	default:
		apply("#d6285a", "#16803c", "#0369a1", "#6b7280", "#6d28d9", "#0e7490", "", "#6d28d9", "#6b7280", "#a21caf", "#b45309")
	}
	return ct
}

// replyMarkdownTheme 返回当前色板与排版偏好对应的回复主题，并按值键缓存避免每帧失效排版缓存。
func (a *app) replyMarkdownTheme(p palette) *markdown.Theme {
	key := mdThemeKey{
		palette:      p,
		fontSize:     a.prefs.fontSizeValue(),
		codeFontSize: a.prefs.codeFontSizeValue(),
		codeTheme:    a.prefs.codeThemeID(),
	}
	if a.mdTheme == nil || a.mdThemeKey != key {
		a.mdTheme = plumeMarkdownTheme(p, key.fontSize, key.codeFontSize, key.codeTheme)
		a.mdThemeKey = key
		a.bubbleMDTheme = nil
		a.thinkingMDTheme = nil
	}
	return a.mdTheme
}

// bubbleMarkdownTheme 对齐旧 Plume .plume-user-bubble .markdown：继承气泡字号、紧行高（24/14）和满墨色。
func (a *app) bubbleMarkdownTheme(p palette) *markdown.Theme {
	base := a.replyMarkdownTheme(p)
	if a.bubbleMDTheme != nil {
		return a.bubbleMDTheme
	}
	th := *base
	th.LineHeight = 24.0 / 14.0
	th.LetterSpacing = 0
	th.Text = p.ink
	th.Strong = p.ink
	a.bubbleMDTheme = &th
	return a.bubbleMDTheme
}

// thinkingMarkdownTheme 对齐旧 Plume ThinkingBlock 展开后的 Markdown（text-label + text-ink-faint）。
func (a *app) thinkingMarkdownTheme(p palette) *markdown.Theme {
	base := a.replyMarkdownTheme(p)
	if a.thinkingMDTheme != nil {
		return a.thinkingMDTheme
	}
	th := *base
	th.FontSize = max(float32(12), a.prefs.fontSizeValue()-1)
	th.LineHeight = 1.5
	th.Text = p.inkFaint
	th.Muted = p.inkFaint
	th.Strong = p.inkMuted
	th.QuoteText = p.inkFaint
	for i := range th.Headings {
		th.Headings[i].Color = p.inkMuted
	}
	a.thinkingMDTheme = &th
	return a.thinkingMDTheme
}

// --- Markdown 文件链接芯片、内嵌图片与表格扩展（对齐旧 Plume MarkdownLink / MarkdownImage / MarkdownTable）---

type workspaceFileRef struct {
	absPath string
	relPath string
	line    int
	endLine int
	isDir   bool
	ok      bool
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

func encodeFileLinkDest(absPath string, line int) string {
	u := "file://" + filepath.ToSlash(absPath)
	if line > 0 {
		u += fmt.Sprintf("#L%d", line)
	}
	return u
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

func (a *app) invalidateFileExistCache() {
	a.fileExistCache = nil
}

func (a *app) parseWorkspaceFileRef(cwd, raw string) workspaceFileRef {
	s := strings.TrimSpace(raw)
	if s == "" || strings.HasPrefix(s, "#") || strings.HasPrefix(s, "http://") || strings.HasPrefix(s, "https://") || strings.HasPrefix(s, "mailto:") {
		return workspaceFileRef{}
	}
	if strings.HasPrefix(s, "file://") {
		s = strings.TrimPrefix(s, "file://")
		if unesc, err := url.PathUnescape(s); err == nil {
			s = unesc
		}
	}
	pathPart, line, endLine := splitFilePathAndLine(s)
	if pathPart == "" || strings.ContainsAny(pathPart, "\x00\r\n") {
		return workspaceFileRef{}
	}
	abs := pathPart
	if !filepath.IsAbs(abs) {
		if cwd == "" {
			return workspaceFileRef{}
		}
		abs = filepath.Join(cwd, filepath.FromSlash(pathPart))
	}
	abs = filepath.Clean(abs)
	kind := a.workspacePathKindOf(cwd, abs)
	if kind == workspacePathMissing {
		return workspaceFileRef{}
	}
	// 文件夹没有行：`src/:12` 不是一个能定位的地方，照普通文字显示。
	if kind == workspacePathDir && line > 0 {
		return workspaceFileRef{}
	}
	rel := relativeDisplayPath(cwd, abs)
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

func fileKindSVGAndColor(ext string, p palette) (*ui.SVG, ui.Color) {
	switch strings.ToLower(ext) {
	case ".go":
		return iconFileCode, ui.Hex("#00add8")
	case ".ts", ".tsx":
		return iconFileCode, ui.Hex("#3178c6")
	case ".js", ".jsx", ".mjs", ".cjs":
		if p.dark {
			return iconFileCode, ui.Hex("#f7df1e")
		}
		return iconFileCode, ui.Hex("#b8860b")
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

// configureMarkdownOptions 为回复/气泡 Markdown 接通文件芯片、内嵌图片、右键菜单、悬停预览与极简表格钩子。
func (a *app) configureMarkdownOptions(c *ui.Context, opts *markdown.Options, p palette, cwd string, msgID int) {
	msgs := locales.In(c.Locale())
	svc := c.Services()
	opts.CodeBlock = func(c *ui.Context, b *markdown.CodeBlockView) {
		a.buildCodeBlock(c, b, p, msgID)
	}
	opts.CodeLink = func(code string) (string, bool) {
		if !isPlausibleFileCode(code) {
			return "", false
		}
		ref := a.parseWorkspaceFileRef(cwd, code)
		if !ref.ok {
			return "", false
		}
		return encodeFileLinkDest(ref.absPath, ref.line), true
	}
	opts.LinkIcon = func(dest string, size float32) (markdown.InlineObject, bool) {
		ref := a.parseWorkspaceFileRef(cwd, dest)
		if !ref.ok {
			return markdown.InlineObject{}, false
		}
		ic, col := fileKindSVGAndColor(filepath.Ext(ref.absPath), p)
		if ref.isDir {
			// 旧 Plume 文件签里文件夹的配色（fileIcon.tsx 的 DIRECTORY）。
			ic, col = iconFolder, ui.Hex("#6f8ab0")
			if p.dark {
				col = ui.Hex("#93aed6")
			}
		}
		iconDim := max(float32(11), size*0.92)
		return markdown.InlineObject{
			Width:  iconDim + 3,
			Height: iconDim * 0.84,
			Depth:  iconDim * 0.16,
			Draw: func(painter *ui.Painter, r ui.Rect) {
				box := ui.Rect{
					X: r.X,
					Y: r.Y + (r.H-iconDim)/2,
					W: iconDim,
					H: iconDim,
				}
				painter.Icon(ic, box, col)
			},
		}, true
	}
	opts.OnLink = func(dest string) {
		if ref := a.parseWorkspaceFileRef(cwd, dest); ref.ok {
			// 文件面板读不了文件夹；和旧 Plume 一样交给系统文件管理器打开。
			if ref.isDir {
				_ = mygo.Shell.OpenPath(ref.absPath)
				return
			}
			a.openFilePreviewAtLine(c, ref.absPath, ref.line)
			return
		}
		if strings.HasPrefix(dest, "http://") || strings.HasPrefix(dest, "https://") || strings.HasPrefix(dest, "mailto:") {
			svc.OpenURL(dest)
		}
	}
	// 文件签悬停时显示相对路径（对齐旧 Plume MarkdownLink 的 FileLink 路径提示）。
	opts.Preview = func(c *ui.Context, dest string) func(tip ui.Element) {
		ref := a.parseWorkspaceFileRef(cwd, dest)
		if !ref.ok {
			return nil
		}
		shown := formatPathWithLine(ref.relPath, ref.line, ref.endLine)
		return func(tip ui.Element) {
			applyTooltipLook(c, tip)
			tip.Children(func() { ui.Text(c, shown) })
		}
	}
	opts.LinkMenu = func(m *ui.Menu, dest string) {
		if ref := a.parseWorkspaceFileRef(cwd, dest); ref.ok {
			relText := formatPathWithLine(ref.relPath, ref.line, ref.endLine)
			absText := formatPathWithLine(ref.absPath, ref.line, ref.endLine)
			if ref.isDir {
				if m.Item(msgs.MdContextOpen()).Chosen() {
					_ = mygo.Shell.OpenPath(ref.absPath)
				}
			} else {
				if m.Item(msgs.MdContextOpenInFiles()).Chosen() {
					a.openFilePreviewAtLine(c, ref.absPath, ref.line)
				}
				if m.Item(msgs.MdContextOpenDefault()).Chosen() {
					_ = mygo.Shell.OpenPath(ref.absPath)
				}
			}
			if m.Item(msgs.SettingsRevealInFinder()).Chosen() {
				mygo.Shell.ShowItemInFolder(ref.absPath)
			}
			m.Separator()
			if m.Item(msgs.MdContextCopyRelPath()).Chosen() {
				svc.WriteClipboard(relText)
			}
			if m.Item(msgs.MdContextCopyAbsPath()).Chosen() {
				svc.WriteClipboard(absText)
			}
			m.Separator()
			m.EditItems()
			return
		}
		if strings.HasPrefix(dest, "http://") || strings.HasPrefix(dest, "https://") || strings.HasPrefix(dest, "mailto:") {
			if m.Item(msgs.MdContextOpenBrowser()).Chosen() {
				svc.OpenURL(dest)
			}
			if m.Item(msgs.MdContextCopyLink()).Chosen() {
				svc.WriteClipboard(dest)
			}
			m.Separator()
		}
		m.EditItems()
	}
	opts.LoadImage = func(rawURL string) (ui.ImageSource, error) {
		if strings.HasPrefix(rawURL, "http://") || strings.HasPrefix(rawURL, "https://") || strings.HasPrefix(rawURL, "data:") {
			return nil, os.ErrNotExist
		}
		path := rawURL
		if strings.HasPrefix(path, "file://") {
			path = strings.TrimPrefix(path, "file://")
			if unesc, err := url.PathUnescape(path); err == nil {
				path = unesc
			}
		}
		if !filepath.IsAbs(path) {
			if cwd == "" {
				return nil, os.ErrNotExist
			}
			path = filepath.Join(cwd, filepath.FromSlash(path))
		}
		data, err := os.ReadFile(filepath.Clean(path))
		if err != nil {
			return nil, err
		}
		if strings.EqualFold(filepath.Ext(path), ".svg") {
			return ui.ParseSVG(data)
		}
		return ui.DecodeBitmap(data)
	}
	opts.Block = func(c *ui.Context, d *parser.Document, i int) bool {
		switch d.Block(i).Kind {
		case parser.Table:
			a.buildMarkdownTable(c, d, i, p, msgID)
			return true
		case parser.HTMLBlock:
			return a.buildMarkdownDetails(c, d, i, opts, p, msgID)
		default:
			return false
		}
	}
}

type tableColWidthKey struct {
	gen int
	col int
}

type tableGrowState struct {
	wasStreaming bool
	peakCols     []float32
	lastWrapped  bool
	wrapGen      int
}

// buildMarkdownTable 对齐旧 Plume MarkdownTable.tsx + growing-width.ts + markdown.css：
// - 外框 1px solid line + 6px 圆角画在撑满栏宽的外层容器上，仅表头底边有横线与行间轻分隔线；
// - 默认不换行，未溢出时按比例铺满外框，溢出时在框内横向滚动并绘制底边悬停细横滚滑块；
// - 单元格交由 markdown.MeasureCell / RenderCell 渲染，保留完整行内格式、可点击链接、文件芯片、悬停预览、右键菜单与流式逐字淡入，数值用 tabular-nums；
// - 流式阶段列宽只增不缩并按 200ms easePlumeOut 平滑过渡，静态历史表格直接按计算宽排版不播动画。
func (a *app) buildMarkdownTable(c *ui.Context, d *parser.Document, tableIdx int, p palette, msgID int) {
	b := d.Block(tableIdx)
	cols := len(b.Align)
	if cols == 0 {
		return
	}
	th := a.replyMarkdownTheme(p)
	tableKey := fmt.Sprintf("%d:%d", msgID, b.Start)
	wrapped := a.mdTableWrap[tableKey]
	reduced := a.reduceMotion(c)
	streaming := markdown.StreamingActive(c)

	type rowData struct {
		header bool
		cells  []int
	}

	colWidths := make([]float32, cols)
	var rows []rowData
	const padX, padY float32 = 11, 6
	const minCellW = 2*padX + 2
	for r := tableIdx + 1; r < b.Next; r = d.Block(r).Next {
		rb := d.Block(r)
		cells := make([]int, cols)
		for k := range cells {
			cells[k] = -1
		}
		k := 0
		for cell := r + 1; cell < rb.Next && k < cols; cell = d.Block(cell).Next {
			w := markdown.MeasureCell(c, cell, rb.Header)
			cells[k] = cell
			colWidths[k] = max(colWidths[k], w+2*padX+2)
			k++
		}
		rows = append(rows, rowData{header: rb.Header, cells: cells})
	}
	if len(rows) == 0 {
		return
	}
	for k := range colWidths {
		if colWidths[k] < minCellW {
			colWidths[k] = minCellW
		}
	}

	wrapBox := ui.Box(c.Key("mdtbl-wrap-"+tableKey)).FillWidth().Margin(2, 0).
		Radius(p.rSM).Border(1, p.line).Clip()
	hovered := wrapBox.Hovered()
	// 扣除左右各 1px 边框，得到表格内容区的实际可用宽度。
	availW := max(float32(0), wrapBox.LayoutBounds().W-2)
	if availW <= 0 {
		// 首次挂载尚未提交几何宽，只补请求一次帧以读取真实可用宽度，避免隐藏节点空转。
		if probed := ui.Local(wrapBox, "mdtbl-probed", func() bool { return false }); probed != nil && !*probed {
			*probed = true
			c.AnimationFrame()
		}
	}

	// 对齐 Electron growing-width.ts：流式未换行时记忆每列历史最大宽并用 AnimateTo 平滑增长；
	// 静态历史表格不触发动画，减少动态效果或切换换行时立即落位。
	displayWidths := colWidths
	growing := false
	gs := ui.Local(wrapBox, "mdtbl-grow", func() tableGrowState { return tableGrowState{} })
	if wrapped || reduced {
		if gs.wasStreaming || gs.lastWrapped != wrapped {
			gs.wrapGen++
		}
		gs.wasStreaming = false
		gs.peakCols = nil
		gs.lastWrapped = wrapped
	} else if streaming || gs.wasStreaming {
		if gs.lastWrapped != wrapped {
			gs.wrapGen++
			gs.peakCols = nil
		}
		targetWidths := colWidths
		if streaming {
			gs.wasStreaming = true
			if len(gs.peakCols) != cols {
				gs.wrapGen++
				gs.peakCols = append(gs.peakCols[:0], colWidths...)
			} else {
				for k := range colWidths {
					gs.peakCols[k] = max(gs.peakCols[k], colWidths[k])
				}
			}
			targetWidths = gs.peakCols
		}
		displayWidths = make([]float32, cols)
		anim := ui.Animation{Duration: plumeDurationBase, Ease: easePlumeOut}
		anyMoving := false
		for k := range cols {
			w := wrapBox.AnimateTo(tableColWidthKey{gen: gs.wrapGen, col: k}, targetWidths[k], anim)
			displayWidths[k] = w
			if math.Abs(float64(w-targetWidths[k])) > 0.5 {
				anyMoving = true
			}
		}
		growing = anyMoving
		if !streaming && !anyMoving {
			gs.wasStreaming = false
			gs.peakCols = nil
			gs.wrapGen++
		}
		gs.lastWrapped = wrapped
	} else {
		gs.lastWrapped = wrapped
	}

	var displayNaturalW float32
	for _, w := range displayWidths {
		displayNaturalW += w
	}
	overflow := availW > 0 && displayNaturalW > availW+1
	// 仅在真的横向溢出时悬停显示切换按钮；已进入换行态则常驻，方便随时切回横滚。
	showActions := (overflow && hovered) || wrapped
	hscroll := ui.Local(wrapBox, "mdtbl-hscroll", func() ui.ScrollState { return ui.ScrollState{} })

	wrapBox.Children(func() {
		var headRowH float32
		renderGrid := func(fillParent, wrapCells bool) {
			grid := ui.Column(c.Key("mdtbl-grid-" + tableKey)).Role(ui.RoleTable)
			if fillParent {
				grid.FillWidth()
			} else {
				grid.Shrink(0)
			}
			grid.Children(func() {
				for ri, rd := range rows {
					var rowEl ui.Element
					if rd.header {
						rowEl = ui.Row(c.Key("mdtbl-head-" + tableKey)).AlignItems(ui.Stretch).Role(ui.RoleRow)
						if h := rowEl.LayoutBounds().H; h > 1 {
							// 扣除表头底部的 1px 分隔线，避免右上角遮罩压住分隔线。
							headRowH = h - 1
						}
					} else {
						rowEl = ui.Row(c).AlignItems(ui.Stretch).Role(ui.RoleRow)
					}
					if fillParent {
						rowEl.FillWidth()
					}
					if rd.header {
						rowEl.Background(p.card).BorderWidth(0, 0, 1, 0).BorderColor(p.line)
					} else if ri > 1 {
						rowEl.BorderWidth(1, 0, 0, 0).BorderColor(p.lineSoft.Alpha(0.55))
					}
					rowEl.Children(func() {
						for k := 0; k < cols; k++ {
							role := ui.RoleCell
							if rd.header {
								role = ui.RoleColumnHeader
							}
							rightPad := padX
							if rd.header && wrapCells && k == cols-1 {
								// 换行态按钮常驻表头右上角，为末列表头文字留出避让空间。
								rightPad = 44
							}
							cellEl := ui.Column(c).Padding(padY, rightPad, padY, padX).Role(role)
							if growing {
								// 列宽过渡期间裁剪溢出字形，让新字从右沿顺滑露出来而不压到下一列。
								cellEl.Clip()
							}
							colW := displayWidths[k]
							switch {
							case wrapCells:
								minW := min(float32(84), colW)
								if k == cols-1 {
									// 各行对末列用相同的最小宽且大于表头右侧避让内边距，避免 Basis 被 pad 抬高导致表头与正文错列。
									minW = max(minW, padX+44+12)
								}
								cellEl.Basis(minW).Grow(max(float32(1), colW)).MinWidth(minW)
							case fillParent:
								// 未溢出时按自然列宽起步并按比例分配剩余空间，既不折行又铺满整栏外框。
								cellEl.Basis(colW).MinWidth(colW).Grow(max(float32(1), colW))
							default:
								cellEl.Width(colW).Shrink(0)
							}
							align := ui.Start
							switch b.Align[k] {
							case parser.AlignCenter:
								align = ui.Center
							case parser.AlignRight:
								align = ui.End
							}
							cellIdx := rd.cells[k]
							cellEl.Children(func() {
								if cellIdx >= 0 {
									markdown.RenderCell(c, cellIdx, rd.header, align, wrapCells)
								}
							})
						}
					})
				}
			})
		}

		if wrapped {
			hscroll.X = 0
			renderGrid(true, true)
		} else if !overflow {
			hscroll.X = 0
			renderGrid(true, false)
		} else {
			ui.ScrollHorizontal(c.Key("mdtbl-scroll-" + tableKey)).FillWidth().
				TrackScroll(hscroll).Scrollbars(false).Children(func() {
				renderGrid(false, false)
			})
			markdownTableHScrollThumb(c, "mdtbl-hthumb-"+tableKey, hscroll, availW, displayNaturalW, hovered, reduced, p)
		}

		// 溢出悬停或已开启换行时，在表格外框右上角表头内浮现渐变遮罩 + 切换按钮（对齐 MarkdownTable.tsx）。
		if showActions {
			m := locales.In(c.Locale())
			actionsH := headRowH
			if actionsH <= 0 {
				actionsH = th.FontSize*th.LineHeight + 2*padY
			}
			ui.Row(c.Key("mdtbl-actions-"+tableKey)).Absolute().Top(0).Right(0).Height(actionsH).Width(44).
				Justify(ui.End).AlignItems(ui.Center).Padding(0, 6, 0, 0).PassThrough().
				Draw(func(painter *ui.Painter, r ui.Rect) {
					bg := p.card
					painter.FillGradient(r, ui.LinearGradient{
						From:  bg.Alpha(0),
						To:    bg,
						Angle: 90,
						End:   16.0 / 44.0,
					}, 0)
				}).Children(func() {
				ic := iconWrapText
				tip := m.PreviewWrapTooltip()
				if wrapped {
					ic = iconMoveHorizontal
					tip = m.MdTableScrollX()
				}
				iconButton(c, p, iconButtonSpec{
					key:      "mdtbl-wrapbtn-" + tableKey,
					icon:     ic,
					label:    tip,
					size:     24,
					iconSize: 13,
					radius:   p.rSM,
					tone:     iconToneMuted,
					active:   wrapped,
					onClick: func() {
						if a.mdTableWrap == nil {
							a.mdTableWrap = map[string]bool{}
						}
						a.mdTableWrap[tableKey] = !wrapped
					},
				})
			})
		}
	})
}

// markdownTableHScrollThumb 在横向溢出的表格外框底边自绘 4px 细横滚滑块，对齐旧 Plume
// OverlayScrollbar + scroll.css .plume-hthumb 与 plumeScrollThumb：
// 悬停表格淡入，悬停滑块或拖动时加深并加宽至 6px，支持直接拖拽水平滚动。
func markdownTableHScrollThumb(c *ui.Context, key string, st *ui.ScrollState, viewW, contentW float32, hostHovered, reduced bool, p palette) {
	maxX := st.MaxX
	if maxX <= 1 && contentW > viewW+1 {
		maxX = contentW - viewW
	}
	if viewW <= 16 || maxX <= 1 {
		return
	}
	const inset float32 = 4
	trackW := max(float32(0), viewW-2*inset)
	if trackW <= 0 {
		return
	}
	thumbW := min(trackW, max(float32(28), viewW/(maxX+viewW)*trackW))
	travel := max(float32(0), trackW-thumbW)
	left := inset + travel*min(1, max(0, st.X/maxX))

	grab := ui.Box(c.Key(key)).Absolute().Left(left - 4).Bottom(0).Width(thumbW + 8).Height(14).ZIndex(20)
	dx, _, dragging := grab.Dragged()
	if dragging && dx != 0 && travel > 0 {
		st.X = min(maxX, max(0, st.X+dx*maxX/travel))
		left = inset + travel*min(1, max(0, st.X/maxX))
		grab.Left(left - 4)
	}
	hot := grab.Hovered() || grab.Pressed() || dragging
	targetOpacity := float32(0)
	if hostHovered {
		targetOpacity = 0.55
	}
	targetHeight := float32(4)
	if hot {
		targetOpacity = 0.85
		targetHeight = 6
	}
	opacity := targetOpacity
	height := targetHeight
	if !reduced {
		opacity = grab.AnimateTo("hthumb-opacity", targetOpacity, ui.Animation{Duration: plumeDurationBase, Ease: easePlumeOut})
		height = grab.AnimateTo("hthumb-height", targetHeight, ui.Animation{Duration: motion.DurationInstant, Ease: easePlumeOut})
	}
	grab.Children(func() {
		ui.Box(c).Absolute().Left(4).Bottom(2 - (height-4)/2).Width(thumbW).Height(height).
			Radius(height / 2).Background(p.inkFaint).Opacity(opacity).IgnoreInput(true)
	})
}

// buildMarkdownDetails 对单块完整闭合的 <details>...</details> HTMLBlock 渲染轻量折叠卡片
// （对齐旧 Plume Disclosure variant="framed"）。被空行拆分成多块的片段返回 false 交由默认渲染。
func (a *app) buildMarkdownDetails(c *ui.Context, d *parser.Document, blockIdx int, opts *markdown.Options, p palette, msgID int) bool {
	b := d.Block(blockIdx)
	raw := strings.TrimRight(d.Lines(blockIdx), "\n")
	summary, body, defaultOpen, ok := parseDetailsHTML(raw)
	if !ok {
		return false
	}
	if summary == "" {
		if strings.HasPrefix(strings.ToLower(c.Locale()), "en") {
			summary = "Details"
		} else {
			summary = "详情"
		}
	}
	th := a.replyMarkdownTheme(p)
	reduced := a.reduceMotion(c)
	now := c.Now()
	detailsKey := fmt.Sprintf("%d:%d", msgID, b.Start)

	card := ui.Column(c.Key("mddetails-"+detailsKey)).FillWidth().Margin(2, 0).
		Radius(p.rBtn).Border(1, p.lineSoft).Clip()
	open := ui.Local(card, "details-open", func() bool { return defaultOpen })
	card.Children(func() {
		hdr := ui.ButtonBase(c.Key("mddetails-hdr-"+detailsKey)).FillWidth().
			Padding(8, 12).Gap(6).AlignItems(ui.Center).Cursor(ui.CursorPointer).Label(summary)
		arrowCol := p.inkFaint
		titleCol := p.inkMuted
		if hdr.Hovered() {
			arrowCol = p.inkMuted
			titleCol = p.ink
		}
		hdr.Children(func() {
			rotatingChevron(c, *open, 13, arrowCol, 0, reduced)
			ui.Text(c, summary).FontSize(th.FontSize).TextColor(titleCol).Grow(1).MinWidth(0)
		})
		var bodyShown float32
		hdr.OnClick(func() {
			next := !*open
			shrinking := float32(0)
			if !next {
				shrinking = bodyShown
			}
			if view := a.currentView(); view != nil {
				view.holdTranscript(now, shrinking)
			}
			*open = next
		})
		bodyShown = plumeCollapse(c, "mddetails-body-"+detailsKey, *open, reduced, func() {
			if body == "" {
				return
			}
			ui.Column(c).FillWidth().Padding(0, 12, 12, 12).Children(func() {
				markdown.View(c.Key("mddetails-md-"+detailsKey), body, opts)
			})
		})
	})
	return true
}

// parseDetailsHTML 仅解析完整闭合在同一 HTMLBlock 内的单个 <details>...</details> 块。
// 按 CommonMark Type 6 规则，中间含空行的 <details> 会被解析器拆成多个块，此类片段返回 ok=false。
func parseDetailsHTML(raw string) (summary, body string, defaultOpen, ok bool) {
	s := strings.TrimSpace(raw)
	if len(s) < len("<details></details>") {
		return "", "", false, false
	}
	lower := strings.ToLower(s)
	if !strings.HasPrefix(lower, "<details") || !isDetailsTagBoundary(lower, len("<details")) {
		return "", "", false, false
	}
	openEnd := strings.IndexByte(s, '>')
	if openEnd < 0 || !strings.HasSuffix(lower, "</details>") {
		return "", "", false, false
	}
	depth := 0
	for i := 0; i < len(lower); {
		lt := strings.IndexByte(lower[i:], '<')
		if lt < 0 {
			break
		}
		i += lt
		switch {
		case strings.HasPrefix(lower[i:], "<details") && isDetailsTagBoundary(lower, i+len("<details")):
			depth++
			i += len("<details")
		case strings.HasPrefix(lower[i:], "</details>"):
			depth--
			endPos := i + len("</details>")
			if depth < 0 {
				return "", "", false, false
			}
			if depth == 0 && endPos < len(lower) {
				return "", "", false, false
			}
			i = endPos
		default:
			i++
		}
	}
	if depth != 0 {
		return "", "", false, false
	}

	openAttrs := lower[len("<details"):openEnd]
	defaultOpen = hasHTMLBoolAttr(openAttrs, "open")

	inner := s[openEnd+1 : len(s)-len("</details>")]
	innerLower := strings.ToLower(inner)
	trimmedStart := len(inner) - len(strings.TrimLeft(inner, " \t\r\n"))
	if strings.HasPrefix(innerLower[trimmedStart:], "<summary") && isDetailsTagBoundary(innerLower, trimmedStart+len("<summary")) {
		if sumOpenEnd := strings.IndexByte(inner[trimmedStart:], '>'); sumOpenEnd >= 0 {
			sumContentStart := trimmedStart + sumOpenEnd + 1
			if sumClose := strings.Index(innerLower[sumContentStart:], "</summary>"); sumClose >= 0 {
				rawSummary := inner[sumContentStart : sumContentStart+sumClose]
				summary = strings.TrimSpace(html.UnescapeString(stripInlineHTMLTags(rawSummary)))
				body = inner[sumContentStart+sumClose+len("</summary>"):]
			} else {
				body = inner
			}
		} else {
			body = inner
		}
	} else {
		body = inner
	}
	body = strings.Trim(body, "\r\n")
	return summary, body, defaultOpen, true
}

func isDetailsTagBoundary(s string, pos int) bool {
	if pos >= len(s) {
		return false
	}
	switch s[pos] {
	case '>', ' ', '\t', '\n', '\r', '/':
		return true
	}
	return false
}

func hasHTMLBoolAttr(attrs, name string) bool {
	for _, tok := range strings.Fields(attrs) {
		if tok == name || strings.HasPrefix(tok, name+"=") {
			return true
		}
	}
	return false
}

func stripInlineHTMLTags(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	inTag := false
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '<':
			inTag = true
		case '>':
			if inTag {
				inTag = false
				continue
			}
			b.WriteByte(s[i])
		default:
			if !inTag {
				b.WriteByte(s[i])
			}
		}
	}
	return b.String()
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

// plumeEditorTheme 返回与 Plume 色板和所选代码主题一致的 MyGo editor.Theme，供文件预览、Git Diff 与审批卡共用。
func (a *app) plumeEditorTheme(p palette, bg ui.Color) *editor.Theme {
	ct := plumeSyntaxColors(p, bg, a.prefs.codeThemeID())
	ct.LineNumber = p.inkFaint.Alpha(0.65)
	ct.ActiveLineNumber = p.ink
	ct.ActiveLine = p.ink.Alpha(0.04)
	ct.Selection = p.accent.Alpha(0.24)
	ct.InactiveSelection = p.ink.Alpha(0.10)
	ct.Cursor = p.ink
	ct.IndentGuide = p.lineSoft
	ct.ActiveIndentGuide = p.lineFloat
	ct.Added = p.ok
	ct.Deleted = p.danger
	ct.Modified = p.accent
	return ct
}

func isRunnableShellLang(lang string) bool {
	switch strings.ToLower(strings.TrimSpace(lang)) {
	case "bash", "sh", "zsh", "shell", "console", "terminal":
		return true
	default:
		return false
	}
}

type codeBlockWidthKey int

type codeBlockGrowState struct {
	wasStreaming bool
	peakW        float32
	measuredLen  int
	longestW     float32
	lastParentW  float32
	gen          int
}

// buildCodeBlock 对齐 Plume .markdown-code + growing-width.ts：没有标题栏、默认自动换行、流式未闭合也允许复制；
// 流式写入期间平滑缓动代码框宽度增长（不超过父栏宽），结束后放开为自然自适应宽；
// 右上角提供复制按钮，可执行 shell 代码块在复制左侧增加「在终端运行」▶ 按钮。
func (a *app) buildCodeBlock(c *ui.Context, b *markdown.CodeBlockView, p palette, msgID int) {
	m := locales.In(c.Locale())
	th := a.replyMarkdownTheme(p)
	bodySize := a.prefs.fontSizeValue()
	codeSize := a.prefs.codeFontSizeValue()
	copyKey := fmt.Sprintf("%d:%d", msgID, b.Index)
	code := b.Code()
	runnable := isRunnableShellLang(b.Language) && cleanShellCommand(code) != ""
	reduced := a.reduceMotion(c)

	host := ui.Column(c.Key("mdcode-host-" + copyKey)).FillWidth().AlignItems(ui.Start)
	parentW := host.LayoutBounds().W
	streaming := markdown.StreamingActive(c) && b.Open
	gs := ui.Local(host, "mdcode-grow", func() codeBlockGrowState { return codeBlockGrowState{} })

	var boxWidth, codeTargetW float32
	growing := false
	if reduced {
		gs.wasStreaming = false
		gs.peakW = 0
		gs.measuredLen = 0
		gs.longestW = 0
	} else if streaming || gs.wasStreaming {
		capW := parentW
		if capW <= 0 {
			capW = a.chatMaxWidth()
		}
		pad := th.FontSize * th.CodeBlockPadding
		buttonsW := float32(36) // 右侧按钮簇：左距 4 + 复制 24 + 右距 8
		if runnable {
			buttonsW += 26 // 终端运行 24 + 间距 2
		}
		extraW := 2*pad + buttonsW + 4 // 左右边框 2 + 亚像素余量 2
		codeFont := th.CodeFont
		if codeFont == "" {
			codeFont = "monospace"
		}
		measureSize := th.FontSize * th.CodeSize
		if len(code) < gs.measuredLen || (parentW > 0 && gs.lastParentW > 0 && parentW > gs.lastParentW+1 && gs.longestW+extraW >= gs.lastParentW) {
			gs.measuredLen = 0
			gs.longestW = 0
		}
		if len(code) > gs.measuredLen && (capW <= 0 || gs.longestW+extraW < capW) {
			start := gs.measuredLen
			if start > 0 {
				if nl := strings.LastIndexByte(code[:start], '\n'); nl >= 0 {
					start = nl + 1
				} else {
					start = 0
				}
			}
			for start < len(code) {
				end := strings.IndexByte(code[start:], '\n')
				var line string
				if end < 0 {
					line = code[start:]
					start = len(code)
				} else {
					line = code[start : start+end]
					start += end + 1
				}
				line = strings.TrimRight(line, "\r")
				if line != "" {
					w, _ := c.MeasureText(0, ui.Span{Text: line, Font: codeFont, Size: measureSize})
					if w > gs.longestW {
						gs.longestW = w
					}
					if capW > 0 && gs.longestW+extraW >= capW {
						break
					}
				}
			}
			gs.measuredLen = len(code)
		}
		naturalW := gs.longestW + extraW
		if streaming {
			gs.wasStreaming = true
			gs.peakW = max(gs.peakW, naturalW)
		}
		targetW := gs.peakW
		if !streaming {
			targetW = max(gs.peakW, naturalW)
		}
		if capW > 0 && targetW > capW {
			targetW = capW
		}
		if parentW > 0 && gs.lastParentW > 0 && math.Abs(float64(parentW-gs.lastParentW)) > 1 {
			gs.gen++
		}
		if parentW > 0 {
			gs.lastParentW = parentW
		}
		animW := host.AnimateTo(codeBlockWidthKey(gs.gen), targetW, ui.Animation{Duration: plumeDurationBase, Ease: easePlumeOut})
		moving := math.Abs(float64(animW-targetW)) > 0.5
		if streaming || moving {
			boxWidth = animW
			growing = moving
			codeTargetW = max(float32(0), targetW-buttonsW-2)
		} else {
			gs.wasStreaming = false
			gs.peakW = 0
			gs.measuredLen = 0
			gs.longestW = 0
			gs.gen++
		}
	}

	host.Children(func() {
		box := ui.Row(c.Key("mdcode-"+copyKey)).AlignSelf(ui.Start).MaxWidthPercent(100).AlignItems(ui.Start).Margin(3, 0).
			Background(th.CodeBlockBackground).Border(1, th.CodeBlockBorder).Radius(th.CodeBlockRadius).Clip().
			// mygo 的代码体顶上只留 0.25em，补到上下各 12px。
			Padding(12-0.25*bodySize, 0, 0, 0)
		if boxWidth > 0 {
			box.Width(boxWidth)
		}
		box.Children(func() {
			codeCol := ui.Column(c).Grow(1).MinWidth(0).FontSize(codeSize)
			if growing && codeTargetW > 0 {
				// 宽度过渡期间按目标宽排版并裁切右沿，避免过渡中途被夹出多余折行把高度顶跳（对齐 markdown.css）。
				codeCol.Clip().Children(func() {
					ui.Column(c).Width(codeTargetW).Shrink(0).Children(func() {
						b.Body(c)
					})
				})
			} else {
				codeCol.Children(func() {
					b.Body(c)
				})
			}

			// 按钮与第一行代码居中对齐。
			topPad := max(float32(0), 10.5-(12-0.25*bodySize))
			ui.Row(c).Shrink(0).Padding(topPad, 8, 0, 4).Gap(2).AlignItems(ui.Center).Children(func() {
				if runnable {
					runBtn := ui.ButtonBase(c.Key("code-run-"+copyKey)).Size(24, 24).Radius(p.rSM).Center().
						Cursor(ui.CursorPointer).Label(m.MdRunInTerminal()).Tooltip(m.MdRunInTerminal()).Disabled(b.Open).
						Transition(motion.HoverColors())
					if runBtn.Hovered() && !b.Open {
						runBtn.Background(p.ink.Alpha(0.08))
					}
					runBtn.Children(func() {
						ui.Icon(c, iconPlay).Size(12, 12).TextColor(p.ink.Alpha(0.70))
					})
					if runBtn.Clicked() && !b.Open {
						a.runCommandInTerminal(c, code)
					}
				}

				copyBtn := ui.ButtonBase(c.Key("code-copy-"+copyKey)).Size(24, 24).Radius(p.rSM).Center().
					Cursor(ui.CursorPointer).Label(m.MdCopyCode()).Tooltip(m.MdCopyCode()).Transition(motion.HoverColors())
				copiedUntil := ui.Local(copyBtn, "copy-until", func() time.Time { return time.Time{} })
				if copyBtn.Clicked() {
					c.WriteClipboard(code)
					*copiedUntil = c.Now().Add(copyFeedbackDuration)
				}
				copied := c.Now().Before(*copiedUntil)
				if copied {
					c.After(copiedUntil.Sub(c.Now()))
				}
				copyFg := p.ink.Alpha(0.65)
				if copyBtn.Hovered() {
					copyBtn.Background(p.ink.Alpha(0.08))
					copyFg = p.ink
				}
				copyIcon := iconCopy
				if copied {
					copyIcon = iconCheck
					copyFg = p.ok
				}
				copyBtn.Children(func() {
					ui.Icon(c, copyIcon).Size(13.5, 13.5).TextColor(copyFg)
				})
			})
		})
	})
}
