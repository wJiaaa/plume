// file_look.go 提供按文件名与扩展名映射的彩色语义图标表（对齐 Electron fileIcon.tsx），支持连续 DarkMix 明暗过渡。
package icons

import (
	"path/filepath"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// FileLook 描述单个文件或目录在文件树、预览顶栏与搜索结果中的图标与浅/深双色端点。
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
	fileLookDTS       = look(FileCode, "#4a7d9c", "#8fbcdd")

	fileLookByName = map[string]FileLook{
		"package.json":        look(Braces, "#8b5a2b", "#cb9a63"),
		"package-lock.json":   look(FileLock, "#8a8d90", "#7e8184"),
		"pnpm-lock.yaml":      look(FileLock, "#8a8d90", "#7e8184"),
		"yarn.lock":           look(FileLock, "#8a8d90", "#7e8184"),
		"pnpm-workspace.yaml": look(Settings, "#b0632a", "#e0955c"),
		"tsconfig.json":       look(Settings, "#2f74c0", "#63a6e8"),
		"tsconfig.base.json":  look(Settings, "#2f74c0", "#63a6e8"),
		"dockerfile":          look(FileCode, "#1d63ed", "#6f9bf0"),
		"makefile":            look(FileTerminal, "#7d6b3f", "#bda878"),
		".gitignore":          look(GitBranch, "#d1533a", "#e8836b"),
		".gitattributes":      look(GitBranch, "#d1533a", "#e8836b"),
		".env":                look(FileLock, "#9a7d16", "#d8bd4e"),
		"readme.md":           look(FileText, "#3d7cc9", "#7fb1e8"),
		"license":             look(FileText, "#9a7d16", "#d8bd4e"),
	}

	fileLookByExt = map[string]FileLook{
		// TypeScript / JavaScript
		"ts":  look(FileCode, "#2f74c0", "#63a6e8"),
		"tsx": look(FileCode, "#2f74c0", "#63a6e8"),
		"mts": look(FileCode, "#2f74c0", "#63a6e8"),
		"cts": look(FileCode, "#2f74c0", "#63a6e8"),
		"js":  look(FileCode, "#b8951a", "#e6c85a"),
		"jsx": look(FileCode, "#b8951a", "#e6c85a"),
		"mjs": look(FileCode, "#b8951a", "#e6c85a"),
		"cjs": look(FileCode, "#b8951a", "#e6c85a"),

		// 数据与配置
		"json":  look(FileJson, "#b0761c", "#e2ab55"),
		"jsonc": look(FileJson, "#b0761c", "#e2ab55"),
		"yaml":  look(FileCode, "#7b52ab", "#b48ede"),
		"yml":   look(FileCode, "#7b52ab", "#b48ede"),
		"toml":  look(FileCode, "#7d6b3f", "#bda878"),
		"xml":   look(FileCode, "#5f8a3a", "#9dc873"),
		"csv":   look(FileSpreadsheet, "#2f7d4f", "#6fc191"),
		"sql":   look(FileSpreadsheet, "#b0632a", "#e0955c"),

		// Web 前端
		"html":   look(FileCode, "#c1502a", "#ec8a63"),
		"htm":    look(FileCode, "#c1502a", "#ec8a63"),
		"css":    look(Palette, "#2f74c0", "#63a6e8"),
		"scss":   look(Palette, "#c04277", "#ec84b0"),
		"sass":   look(Palette, "#c04277", "#ec84b0"),
		"less":   look(Palette, "#2b4c8c", "#7d9ce0"),
		"vue":    look(FileCode, "#2f9268", "#6fce9f"),
		"svelte": look(FileCode, "#c1502a", "#ec8a63"),

		// 后端与脚本语言
		"py":    look(FileCode, "#2f6fa8", "#6fa8dc"),
		"rs":    look(FileCode, "#a3562a", "#dd9160"),
		"go":    look(FileCode, "#1c7d8e", "#5ec4d6"),
		"java":  look(FileCode, "#a8442a", "#e08668"),
		"kt":    look(FileCode, "#7b52ab", "#b48ede"),
		"rb":    look(FileCode, "#a8242a", "#e06d72"),
		"php":   look(FileCode, "#5b6ba8", "#98a6e0"),
		"swift": look(FileCode, "#c1502a", "#ec8a63"),
		"c":     look(FileCode, "#4a6f9c", "#8fb2dd"),
		"h":     look(FileCode, "#4a6f9c", "#8fb2dd"),
		"cpp":   look(FileCode, "#2f74c0", "#63a6e8"),
		"hpp":   look(FileCode, "#2f74c0", "#63a6e8"),
		"cs":    look(FileCode, "#4a8a3a", "#8ccb73"),
		"sh":    look(FileTerminal, "#4a7d4a", "#8cc48c"),
		"bash":  look(FileTerminal, "#4a7d4a", "#8cc48c"),
		"zsh":   look(FileTerminal, "#4a7d4a", "#8cc48c"),

		// 文档与文本
		"md":       look(FileText, "#3d7cc9", "#7fb1e8"),
		"markdown": look(FileText, "#3d7cc9", "#7fb1e8"),
		"mdx":      look(FileText, "#3d7cc9", "#7fb1e8"),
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

// FileLookFor 根据文件名或路径返回对应语义图标与双主题配色；完整文件名匹配优先于扩展名。
func FileLookFor(name string, isDir, expanded bool) FileLook {
	if isDir {
		if expanded {
			return fileLookDirOpen
		}
		return fileLookDirClosed
	}
	base := strings.ToLower(filepath.Base(strings.TrimSpace(name)))
	if base == "" || base == "." {
		return fileLookNeutral
	}
	if fl, ok := fileLookByName[base]; ok {
		return fl
	}
	if strings.HasSuffix(base, ".d.ts") {
		return fileLookDTS
	}
	if strings.HasSuffix(base, ".tar.gz") {
		return fileLookByExt["gz"]
	}
	dot := strings.LastIndexByte(base, '.')
	if dot <= 0 || dot == len(base)-1 {
		return fileLookNeutral
	}
	if fl, ok := fileLookByExt[base[dot+1:]]; ok {
		return fl
	}
	return fileLookNeutral
}
