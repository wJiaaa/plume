// file_look.go 提供按文件名、测试约定与扩展名映射的彩色语义图标表，支持连续 DarkMix 明暗过渡。
package icons

import (
	"path/filepath"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// FileLook 描述单个文件或目录在文件树、预览顶栏、搜索结果与 Markdown 文件签中的图标与浅/深双色端点。
type FileLook struct {
	Icon  *ui.SVG
	Light s.Color
	Dark  s.Color
}

// Color 按当前连续明暗插值因子 darkMix（0=浅色，1=深色）在 Oklab 空间平滑计算图标前景色。
func (l FileLook) Color(darkMix float32) s.Color {
	if darkMix <= 0 {
		return l.Light
	}
	if darkMix >= 1 {
		return l.Dark
	}
	return l.Light.MixOklab(l.Dark, darkMix)
}

func look(ic *ui.SVG, lightHex, darkHex string) FileLook {
	return FileLook{Icon: ic, Light: s.Hex(lightHex), Dark: s.Hex(darkHex)}
}

var (
	fileLookNeutral   = look(FileText, "#8a8d90", "#7e8184")
	fileLookDirClosed = look(Folder, "#6f8ab0", "#93aed6")
	fileLookDirOpen   = look(FolderOpen, "#6f8ab0", "#93aed6")
	fileLookDTS       = look(FileTypeScript, "#4a7d9c", "#8fbcdd")
	fileLookTest      = look(FlaskConical, "#2d8a68", "#5ecea0")
	fileLookDocker    = look(FileDocker, "#1d63ed", "#6f9bf0")
	fileLookEnv       = look(FileLock, "#9a7d16", "#d8bd4e")

	fileLookByName = map[string]FileLook{
		"package.json":        look(Braces, "#8b5a2b", "#cb9a63"),
		"package-lock.json":   look(FileLock, "#8a8d90", "#7e8184"),
		"pnpm-lock.yaml":      look(FileLock, "#8a8d90", "#7e8184"),
		"yarn.lock":           look(FileLock, "#8a8d90", "#7e8184"),
		"go.mod":              look(FileGo, "#1c7d8e", "#5ec4d6"),
		"go.sum":              look(FileLock, "#8a8d90", "#7e8184"),
		"cargo.toml":          look(FileRust, "#a3562a", "#dd9160"),
		"cargo.lock":          look(FileLock, "#8a8d90", "#7e8184"),
		"pnpm-workspace.yaml": look(Settings, "#b0632a", "#e0955c"),
		"tsconfig.json":       look(Settings, "#2f74c0", "#63a6e8"),
		"tsconfig.base.json":  look(Settings, "#2f74c0", "#63a6e8"),
		"dockerfile":          fileLookDocker,
		"docker-compose.yml":  fileLookDocker,
		"docker-compose.yaml": fileLookDocker,
		"compose.yml":         fileLookDocker,
		"compose.yaml":        fileLookDocker,
		".dockerignore":       fileLookDocker,
		"makefile":            look(FileTerminal, "#7d6b3f", "#bda878"),
		".gitignore":          look(GitBranch, "#d1533a", "#e8836b"),
		".gitattributes":      look(GitBranch, "#d1533a", "#e8836b"),
		".env":                fileLookEnv,
		"readme.md":           look(BookOpen, "#3d7cc9", "#7fb1e8"),
		"readme.mdx":          look(BookOpen, "#3d7cc9", "#7fb1e8"),
		"readme.markdown":     look(BookOpen, "#3d7cc9", "#7fb1e8"),
		"license":             look(FileText, "#9a7d16", "#d8bd4e"),
	}

	// testCodeExts 限定测试文件检测仅作用于源码后缀，防止将 test_data.json / test_notes.md 等夹具误标为测试代码。
	testCodeExts = map[string]bool{
		"ts": true, "tsx": true, "mts": true, "cts": true,
		"js": true, "jsx": true, "mjs": true, "cjs": true,
		"go": true, "py": true, "rs": true, "rb": true, "php": true,
		"java": true, "kt": true, "swift": true,
		"c": true, "cc": true, "cpp": true, "cs": true,
		"vue": true, "svelte": true,
	}

	fileLookByExt = map[string]FileLook{
		// TypeScript / JavaScript / React
		"ts":  look(FileTypeScript, "#2f74c0", "#63a6e8"),
		"tsx": look(FileReact, "#0e87b5", "#5cd2f5"),
		"mts": look(FileTypeScript, "#2f74c0", "#63a6e8"),
		"cts": look(FileTypeScript, "#2f74c0", "#63a6e8"),
		"js":  look(FileJavaScript, "#b8951a", "#e6c85a"),
		"jsx": look(FileReact, "#b8951a", "#e6c85a"),
		"mjs": look(FileJavaScript, "#b8951a", "#e6c85a"),
		"cjs": look(FileJavaScript, "#b8951a", "#e6c85a"),

		// 数据与配置
		"json":  look(FileJson, "#b0761c", "#e2ab55"),
		"jsonc": look(FileJson, "#b0761c", "#e2ab55"),
		"yaml":  look(Settings2, "#7b52ab", "#b48ede"),
		"yml":   look(Settings2, "#7b52ab", "#b48ede"),
		"toml":  look(Settings2, "#7d6b3f", "#bda878"),
		"ini":   look(Settings2, "#7d6b3f", "#bda878"),
		"conf":  look(Settings2, "#7d6b3f", "#bda878"),
		"xml":   look(Code2, "#5f8a3a", "#9dc873"),
		"csv":   look(FileSpreadsheet, "#2f7d4f", "#6fc191"),
		"sql":   look(Database, "#b0632a", "#e0955c"),

		// Web 前端
		"html":   look(Code2, "#c1502a", "#ec8a63"),
		"htm":    look(Code2, "#c1502a", "#ec8a63"),
		"css":    look(Palette, "#2f74c0", "#63a6e8"),
		"scss":   look(Palette, "#c04277", "#ec84b0"),
		"sass":   look(Palette, "#c04277", "#ec84b0"),
		"less":   look(Palette, "#2b4c8c", "#7d9ce0"),
		"vue":    look(FileVue, "#2f9268", "#6fce9f"),
		"svelte": look(FileCode, "#c1502a", "#ec8a63"),

		// 后端与脚本语言
		"py":    look(FilePython, "#2f6fa8", "#6fa8dc"),
		"pyi":   look(FilePython, "#4a7d9c", "#8fbcdd"),
		"rs":    look(FileRust, "#a3562a", "#dd9160"),
		"go":    look(FileGo, "#1c7d8e", "#5ec4d6"),
		"java":  look(FileCode, "#a8442a", "#e08668"),
		"kt":    look(FileCode, "#7b52ab", "#b48ede"),
		"rb":    look(FileCode, "#a8242a", "#e06d72"),
		"php":   look(FileCode, "#5b6ba8", "#98a6e0"),
		"swift": look(FileCode, "#c1502a", "#ec8a63"),
		"c":     look(FileCode, "#4a6f9c", "#8fb2dd"),
		"h":     look(FileCode, "#4a6f9c", "#8fb2dd"),
		"cc":    look(FileCode, "#2f74c0", "#63a6e8"),
		"cpp":   look(FileCode, "#2f74c0", "#63a6e8"),
		"hpp":   look(FileCode, "#2f74c0", "#63a6e8"),
		"cs":    look(FileCode, "#4a8a3a", "#8ccb73"),
		"sh":    look(FileTerminal, "#4a7d4a", "#8cc48c"),
		"bash":  look(FileTerminal, "#4a7d4a", "#8cc48c"),
		"zsh":   look(FileTerminal, "#4a7d4a", "#8cc48c"),

		// 文档与文本
		"md":       look(FileMarkdown, "#3d7cc9", "#7fb1e8"),
		"markdown": look(FileMarkdown, "#3d7cc9", "#7fb1e8"),
		"mdx":      look(FileMarkdown, "#3d7cc9", "#7fb1e8"),
		"txt":      fileLookNeutral,

		// 媒体文件
		"png":  look(FileImage, "#2f9268", "#6fce9f"),
		"jpg":  look(FileImage, "#2f9268", "#6fce9f"),
		"jpeg": look(FileImage, "#2f9268", "#6fce9f"),
		"gif":  look(FileImage, "#2f9268", "#6fce9f"),
		"webp": look(FileImage, "#2f9268", "#6fce9f"),
		"avif": look(FileImage, "#2f9268", "#6fce9f"),
		"bmp":  look(FileImage, "#2f9268", "#6fce9f"),
		"ico":  look(FileImage, "#2f9268", "#6fce9f"),
		"svg":  look(FileImage, "#b0761c", "#e2ab55"),
		"mp4":  look(FileVideo, "#7b52ab", "#b48ede"),
		"webm": look(FileVideo, "#7b52ab", "#b48ede"),
		"mov":  look(FileVideo, "#7b52ab", "#b48ede"),
		"mkv":  look(FileVideo, "#7b52ab", "#b48ede"),
		"m4v":  look(FileVideo, "#7b52ab", "#b48ede"),
		"avi":  look(FileVideo, "#7b52ab", "#b48ede"),
		"mp3":  look(FileAudio, "#c04277", "#ec84b0"),
		"wav":  look(FileAudio, "#c04277", "#ec84b0"),
		"flac": look(FileAudio, "#c04277", "#ec84b0"),
		"ogg":  look(FileAudio, "#c04277", "#ec84b0"),
		"m4a":  look(FileAudio, "#c04277", "#ec84b0"),
		"aac":  look(FileAudio, "#c04277", "#ec84b0"),

		// 归档、PDF 与字体
		"zip":   look(FileArchive, "#8a6f3a", "#c9ab6f"),
		"tar":   look(FileArchive, "#8a6f3a", "#c9ab6f"),
		"gz":    look(FileArchive, "#8a6f3a", "#c9ab6f"),
		"tgz":   look(FileArchive, "#8a6f3a", "#c9ab6f"),
		"rar":   look(FileArchive, "#8a6f3a", "#c9ab6f"),
		"7z":    look(FileArchive, "#8a6f3a", "#c9ab6f"),
		"pdf":   look(FileType, "#b8342a", "#e87d72"),
		"woff":  look(Hash, "#7b52ab", "#b48ede"),
		"woff2": look(Hash, "#7b52ab", "#b48ede"),
		"ttf":   look(Hash, "#7b52ab", "#b48ede"),
		"otf":   look(Hash, "#7b52ab", "#b48ede"),
	}
)

// isTestFileName 判断源码文件是否遵循常见单元测试命名约定（如 *.test.ts、*.spec.tsx、*_test.go、test_*.py 或 *Test.java）。
func isTestFileName(origBase, lowerBase, ext string) bool {
	if !testCodeExts[ext] {
		return false
	}
	stem := strings.TrimSuffix(lowerBase, "."+ext)
	if stem == "" {
		return false
	}
	if strings.HasSuffix(stem, ".test") || strings.HasSuffix(stem, ".spec") ||
		strings.HasSuffix(stem, "_test") || strings.HasSuffix(stem, "_spec") {
		return true
	}
	if ext == "py" && strings.HasPrefix(stem, "test_") {
		return true
	}
	// Java/Kotlin/Swift/C# 常见驼峰测试文件名无分隔符，保留原始大小写匹配以避免把 latest.java 等普通词误判为测试。
	switch ext {
	case "java", "kt", "swift", "cs":
		origDot := strings.LastIndexByte(origBase, '.')
		if origDot <= 0 {
			return false
		}
		origStem := origBase[:origDot]
		return strings.HasSuffix(origStem, "Test") || strings.HasSuffix(origStem, "Tests")
	}
	return false
}

// FileLookFor 根据文件名或路径返回对应语义图标与双主题配色；优先级为目录 > 精确/前缀文件名 > 声明与测试文件 > 扩展名。
func FileLookFor(name string, isDir, expanded bool) FileLook {
	if isDir {
		if expanded {
			return fileLookDirOpen
		}
		return fileLookDirClosed
	}
	origBase := filepath.Base(strings.TrimSpace(name))
	base := strings.ToLower(origBase)
	if base == "" || base == "." {
		return fileLookNeutral
	}
	if fl, ok := fileLookByName[base]; ok {
		return fl
	}
	if strings.HasPrefix(base, "dockerfile.") || strings.HasPrefix(base, "docker-compose.") {
		return fileLookDocker
	}
	if strings.HasPrefix(base, ".env.") {
		return fileLookEnv
	}
	if strings.HasSuffix(base, ".d.ts") || strings.HasSuffix(base, ".d.mts") || strings.HasSuffix(base, ".d.cts") {
		return fileLookDTS
	}
	if strings.HasSuffix(base, ".tar.gz") {
		return fileLookByExt["gz"]
	}
	dot := strings.LastIndexByte(base, '.')
	if dot <= 0 || dot == len(base)-1 {
		return fileLookNeutral
	}
	ext := base[dot+1:]
	if isTestFileName(origBase, base, ext) {
		return fileLookTest
	}
	if fl, ok := fileLookByExt[ext]; ok {
		return fl
	}
	return fileLookNeutral
}
