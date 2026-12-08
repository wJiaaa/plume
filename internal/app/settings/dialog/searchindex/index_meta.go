// index_meta.go 定义索引库语言展示映射、数字千分位格式化与 5 大语言 LSP 结构化安装命令表。
package searchindex

import (
	"runtime"
	"strconv"
	"strings"

	"github.com/egoist/mygo/style"

	corelsp "plume/internal/core/agent/runtime/lsp"
	"plume/internal/ui/tokens/theme"
)

type lspInstallCmd struct {
	Tag     string
	Command string
}

type lspDisplayMeta struct {
	Abbr     string
	Expected string
	Commands []lspInstallCmd
}

func lspMetaFor(lang corelsp.Language) lspDisplayMeta {
	switch lang {
	case corelsp.LangTypeScript:
		return lspDisplayMeta{
			Abbr:     "TS",
			Expected: "typescript-language-server / vtsls",
			Commands: []lspInstallCmd{
				{Tag: "推荐", Command: "npm install -g typescript-language-server typescript"},
				{Tag: "备选", Command: "npm install -g @vtsls/language-server typescript"},
			},
		}
	case corelsp.LangPython:
		return lspDisplayMeta{
			Abbr:     "Py",
			Expected: "basedpyright / pyright / pylsp",
			Commands: []lspInstallCmd{
				{Tag: "推荐", Command: "pip install basedpyright"},
				{Tag: "npm", Command: "npm install -g pyright"},
				{Tag: "备选", Command: "pip install python-lsp-server"},
			},
		}
	case corelsp.LangGo:
		return lspDisplayMeta{
			Abbr:     "Go",
			Expected: "gopls",
			Commands: []lspInstallCmd{
				{Tag: "官方", Command: "go install golang.org/x/tools/gopls@latest"},
			},
		}
	case corelsp.LangRust:
		return lspDisplayMeta{
			Abbr:     "Rs",
			Expected: "rust-analyzer",
			Commands: []lspInstallCmd{
				{Tag: "官方", Command: "rustup component add rust-analyzer"},
			},
		}
	case corelsp.LangCPP:
		cmds := []lspInstallCmd{
			{Tag: "macOS", Command: "brew install llvm"},
			{Tag: "Linux", Command: "sudo apt install clangd"},
			{Tag: "Windows", Command: "winget install LLVM.LLVM"},
		}
		if runtime.GOOS == "linux" {
			cmds[0], cmds[1] = cmds[1], cmds[0]
		} else if runtime.GOOS == "windows" {
			cmds[0], cmds[2] = cmds[2], cmds[0]
		}
		return lspDisplayMeta{
			Abbr:     "C++",
			Expected: "clangd",
			Commands: cmds,
		}
	default:
		return lspDisplayMeta{Abbr: "LSP"}
	}
}

func lspLangColor(lang corelsp.Language, p theme.Palette) style.Color {
	switch lang {
	case corelsp.LangTypeScript:
		return theme.FileExtColor(".ts", p)
	case corelsp.LangPython:
		return theme.FileExtColor(".py", p)
	case corelsp.LangGo:
		return theme.FileExtColor(".go", p)
	case corelsp.LangRust:
		return theme.FileExtColor(".rs", p)
	case corelsp.LangCPP:
		return theme.FolderIconColor(p.DarkMix)
	default:
		return p.Accent
	}
}

func formatGroupedInt(n int) string {
	s := strconv.Itoa(n)
	if len(s) <= 3 {
		return s
	}
	neg := false
	if strings.HasPrefix(s, "-") {
		neg = true
		s = s[1:]
	}
	rem := len(s) % 3
	var b strings.Builder
	if neg {
		b.WriteByte('-')
	}
	if rem > 0 {
		b.WriteString(s[:rem])
	}
	for i := rem; i < len(s); i += 3 {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(s[i : i+3])
	}
	return b.String()
}

func indexLanguageLabel(lang string) string {
	switch strings.ToLower(strings.TrimSpace(lang)) {
	case "go":
		return "Go"
	case "ts", "typescript":
		return "TypeScript"
	case "js", "javascript":
		return "JavaScript"
	case "py", "python":
		return "Python"
	case "rs", "rust":
		return "Rust"
	case "c", "cpp", "c++":
		return "C / C++"
	case "sh", "bash", "zsh", "shell":
		return "Shell"
	case "json", "yaml", "yml", "toml":
		return strings.ToUpper(lang)
	default:
		return lang
	}
}

func indexLanguageColor(lang string, p theme.Palette) style.Color {
	switch strings.ToLower(strings.TrimSpace(lang)) {
	case "go":
		return theme.FileExtColor(".go", p)
	case "ts", "typescript":
		return theme.FileExtColor(".ts", p)
	case "js", "javascript":
		return theme.FileExtColor(".js", p)
	case "py", "python":
		return theme.FileExtColor(".py", p)
	case "rs", "rust":
		return theme.FileExtColor(".rs", p)
	case "c", "cpp", "c++":
		return theme.FolderIconColor(p.DarkMix)
	case "sh", "bash", "zsh", "shell":
		return theme.FileExtColor(".sh", p)
	case "json", "yaml", "yml", "toml":
		return theme.FileExtColor(".json", p)
	case "css", "scss":
		return theme.FileExtColor(".css", p)
	case "html", "xml":
		return theme.FileExtColor(".html", p)
	default:
		return p.Accent
	}
}
