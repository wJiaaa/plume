// chat_markdown_actions.go 负责 Markdown 文件签的打开、重复候选菜单、安全系统出口与复制反馈。
package app

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"plume/internal/locales"
	"plume/internal/markdown"
	"plume/internal/workspace"
)

var markdownExecutableExtensions = map[string]map[string]bool{
	"all": {
		".sh": true, ".bash": true, ".zsh": true, ".csh": true, ".tcsh": true,
		".ksh": true, ".fish": true, ".command": true, ".py": true, ".pyw": true,
		".pyz": true, ".jar": true, ".jnlp": true,
	},
	"windows": {
		".exe": true, ".com": true, ".scr": true, ".pif": true, ".bat": true,
		".cmd": true, ".ps1": true, ".psm1": true, ".vbs": true, ".vbe": true,
		".js": true, ".jse": true, ".wsf": true, ".wsh": true, ".hta": true,
		".msc": true, ".msi": true, ".msix": true, ".appx": true, ".lnk": true,
		".url": true, ".cpl": true, ".reg": true, ".chm": true,
	},
	"darwin": {
		".app": true, ".dmg": true, ".tool": true, ".scpt": true, ".scptd": true,
		".applescript": true, ".workflow": true, ".action": true, ".pkg": true,
		".mpkg": true, ".terminal": true, ".fileloc": true, ".inetloc": true,
		".webloc": true, ".prefpane": true, ".saver": true, ".osax": true,
		".mobileconfig": true,
	},
	"linux": {".desktop": true, ".appimage": true, ".run": true},
}

func (a *app) openMarkdownFile(c *ui.Context, ref workspaceFileRef) {
	canon := workspace.Canonical(ref.absPath)
	if workspace.IsSecretPath(canon) || workspace.IsDataDirPath(a.dataDir, canon) {
		return
	}
	// 应用包/可执行包仅在文件管理器中定位，绝不直接启动执行。
	if isAppBundlePath(ref.absPath) {
		mygo.Shell.ShowItemInFolder(ref.absPath)
		return
	}
	if ref.isDir {
		a.openMarkdownPathDefault(ref.absPath)
		return
	}
	a.openFilePreviewAtLine(c, ref.absPath, ref.line)
}

func (a *app) buildMarkdownFileMenu(c *ui.Context, menu *ui.Menu, ref workspaceFileRef, msgs locales.Messages, services ui.Services) {
	if len(ref.choices) > 1 {
		menu.Submenu(msgs.MdContextOpenInFiles(), func(sub *ui.Menu) {
			for _, choice := range ref.choices {
				choice := choice
				label := markdownChoiceLabel(ref, choice)
				if sub.Item(label).ID(choice.absPath).Chosen() {
					a.openMarkdownFile(c, ref.withChoice(choice))
				}
			}
		})
		menu.Separator()
		if menu.Item(msgs.MdContextCopyRelPath()).Chosen() {
			a.copyMarkdownText(services, markdown.FormatPathWithLine(ref.written, ref.line, ref.endLine), msgs)
		}
		menu.Separator()
		menu.EditItems()
		return
	}
	if ref.isDir {
		if !isAppBundlePath(ref.absPath) && menu.Item(msgs.MdContextOpen()).Chosen() {
			a.openMarkdownPathDefault(ref.absPath)
		}
	} else {
		if menu.Item(msgs.MdContextOpenInFiles()).Chosen() {
			a.openFilePreviewAtLine(c, ref.absPath, ref.line)
		}
		if !isAppBundlePath(ref.absPath) {
			if prefEd, ok := a.preferredEditor(); ok {
				item := menu.Item(msgs.MdContextOpenInEditor(prefEd.Name))
				if prefEd.MenuIcon != nil {
					item.Icon(prefEd.MenuIcon)
				}
				if item.Chosen() {
					if err := openPathInEditor(prefEd, ref.absPath, ref.line); err != nil {
						a.pushToast(ui.Toast{Title: err.Error(), Type: "error"})
					}
				}
			}
			defaultLabel := msgs.MdContextOpenDefault()
			if name := markdownDefaultAppName("file://"+filepath.ToSlash(ref.absPath), services); name != "" {
				defaultLabel = fmt.Sprintf("%s（%s）", defaultLabel, name)
			}
			editors := detectInstalledEditors()
			if len(editors) > 0 {
				menu.Submenu(msgs.MdContextOpenWith(), func(sub *ui.Menu) {
					for _, ed := range editors {
						editorChoice := ed
						item := sub.Item(editorChoice.Name)
						if editorChoice.MenuIcon != nil {
							item.Icon(editorChoice.MenuIcon)
						}
						if item.Chosen() {
							if err := openPathInEditor(editorChoice, ref.absPath, ref.line); err != nil {
								a.pushToast(ui.Toast{Title: err.Error(), Type: "error"})
							}
						}
					}
					sub.Separator()
					if sub.Item(defaultLabel).Chosen() {
						a.openMarkdownPathDefault(ref.absPath)
					}
				})
			} else if menu.Item(defaultLabel).Chosen() {
				a.openMarkdownPathDefault(ref.absPath)
			}
		}
	}
	if menu.Item(msgs.SettingsRevealInFinder()).Chosen() {
		mygo.Shell.ShowItemInFolder(ref.absPath)
	}
	menu.Separator()
	if menu.Item(msgs.MdContextCopyRelPath()).Chosen() {
		a.copyMarkdownText(services, markdown.FormatPathWithLine(ref.relPath, ref.line, ref.endLine), msgs)
	}
	if menu.Item(msgs.MdContextCopyAbsPath()).Chosen() {
		a.copyMarkdownText(services, markdown.FormatPathWithLine(ref.absPath, ref.line, ref.endLine), msgs)
	}
	menu.Separator()
	menu.EditItems()
}

func markdownFileRefTooltip(ref workspaceFileRef) string {
	if len(ref.choices) <= 1 {
		return markdown.FormatPathWithLine(ref.relPath, ref.line, ref.endLine)
	}
	lines := []string{markdown.FormatPathWithLine(ref.written, ref.line, ref.endLine)}
	for _, choice := range ref.choices {
		lines = append(lines, choice.relPath)
	}
	return strings.Join(lines, "\n")
}

func markdownChoiceLabel(ref workspaceFileRef, choice workspacePathMatch) string {
	rel := strings.TrimRight(filepath.ToSlash(choice.relPath), "/")
	dir := filepath.ToSlash(filepath.Dir(filepath.FromSlash(rel)))
	if dir == "." || dir == "" {
		return filepath.Base(ref.cwd)
	}
	return dir
}

func (a *app) copyMarkdownText(services ui.Services, text string, msgs locales.Messages) {
	services.WriteClipboard(text)
	a.pushToast(ui.Toast{Title: msgs.SettingsModelsCopiedPathToast(), Type: "success"})
}

func (a *app) openMarkdownPathDefault(path string) {
	update := a.update
	go func() {
		reveal, err := markdownPathNeedsReveal(path, runtime.GOOS)
		update(func() {
			if err != nil {
				a.pushToast(ui.Toast{Title: fmt.Sprintf("%s：%v", locales.PreviewOpenFailedTitle(), err), Type: "error"})
				return
			}
			if reveal {
				mygo.Shell.ShowItemInFolder(path)
				return
			}
			if err := mygo.Shell.OpenPath(path); err != nil {
				a.pushToast(ui.Toast{Title: fmt.Sprintf("%s：%v", locales.PreviewOpenFailedTitle(), err), Type: "error"})
			}
		})
	}()
}

func markdownPathNeedsReveal(path, platform string) (bool, error) {
	if strings.HasPrefix(path, `\\`) || strings.HasPrefix(path, "//") || isAppBundlePath(path) {
		return true, nil
	}
	info, err := os.Stat(path)
	if err != nil {
		return false, err
	}
	if markdownPathRunsProgram(path, info, platform) {
		return true, nil
	}
	realPath, err := filepath.EvalSymlinks(path)
	if err != nil {
		return false, err
	}
	if realPath == path {
		return false, nil
	}
	realInfo, err := os.Stat(realPath)
	if err != nil {
		return false, err
	}
	return markdownPathRunsProgram(realPath, realInfo, platform), nil
}

func markdownPathRunsProgram(path string, info os.FileInfo, platform string) bool {
	name := filepath.Base(path)
	if platform == "windows" {
		name = strings.TrimRight(name, ". ")
		if strings.Contains(name, ":") {
			return true
		}
	}
	ext := strings.ToLower(filepath.Ext(name))
	if info.IsDir() {
		return platform == "darwin" && markdownExecutableExtensions["darwin"][ext]
	}
	if ext == "" {
		return platform != "windows" && info.Mode().Perm()&0o111 != 0
	}
	return markdownExecutableExtensions["all"][ext] || markdownExecutableExtensions[platform][ext]
}
