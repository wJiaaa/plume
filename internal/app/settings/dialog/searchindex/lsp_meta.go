// lsp_meta.go 定义 5 大语言 LSP 展示元数据、结构化安装命令表与语义语言配色。
package searchindex

import (
	"runtime"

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
