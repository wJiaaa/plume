// chat_markdown_actions.go 负责 Markdown 文件签的打开、重复候选菜单、安全系统出口与复制反馈。
package markdown

import (
	"fmt"
	"os"
	"path/filepath"
	"plume/internal/app/state/kit"
	"runtime"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/chat/filelink"
	"plume/internal/app/state"
	"plume/internal/core/workspace"
	"plume/internal/infra/locales"
	"plume/internal/ui/engines/markdown"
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

func (a *view) openMarkdownFile(c *ui.Context, ref state.WorkspaceFileRef) {
	a.openMarkdownFileFor(c, ref, false)
}

func (a *view) openMarkdownFileFor(c *ui.Context, ref state.WorkspaceFileRef, fromPopout bool) {
	canon := workspace.Canonical(ref.AbsPath)
	if workspace.IsSecretPath(canon) || workspace.IsDataDirPath(a.DataDir, canon) {
		return
	}
	// 应用包/可执行包仅在文件管理器中定位，绝不直接启动执行。
	if filelink.IsAppBundlePath(ref.AbsPath) {
		mygo.Shell.ShowItemInFolder(ref.AbsPath)
		return
	}
	if ref.IsDir {
		a.openMarkdownPathDefault(ref.AbsPath)
		return
	}
	a.host.OpenFilePreviewAtLine(c, ref.AbsPath, ref.Line)
	if fromPopout {
		if a.RT.HasDispatch() {
			a.RT.Dispatch(func() {})
		}
		if a.Host.FocusMainWindow != nil {
			a.Host.FocusMainWindow()
		}
	}
}

func (a *view) buildMarkdownFileMenu(c *ui.Context, menu *ui.Menu, ref state.WorkspaceFileRef, msgs locales.Messages, services ui.Services) {
	fromPopout := state.WindowPopout(c) != nil
	if len(ref.Choices) > 1 {
		menu.Submenu(msgs.MdContextOpenInFiles(), func(sub *ui.Menu) {
			for _, choice := range ref.Choices {
				choice := choice
				label := markdownChoiceLabel(ref, choice)
				if sub.Item(label).ID(choice.AbsPath).Chosen() {
					a.openMarkdownFileFor(c, ref.WithChoice(choice), fromPopout)
				}
			}
		})
		menu.Separator()
		if menu.Item(msgs.MdContextCopyRelPath()).Chosen() {
			a.copyMarkdownText(services, markdown.FormatPathWithLine(ref.Written, ref.Line, ref.EndLine), msgs)
		}
		menu.Separator()
		menu.EditItems()
		return
	}
	if ref.IsDir {
		if !filelink.IsAppBundlePath(ref.AbsPath) && menu.Item(msgs.MdContextOpen()).Chosen() {
			a.openMarkdownPathDefault(ref.AbsPath)
		}
	} else {
		if menu.Item(msgs.MdContextOpenInFiles()).Chosen() {
			a.openMarkdownFileFor(c, ref, fromPopout)
		}
		if !filelink.IsAppBundlePath(ref.AbsPath) {
			if prefEd, ok := kit.PreferredEditorFor(a.Prefs.PreferredEditor); ok {
				item := menu.Item(msgs.MdContextOpenInEditor(prefEd.Name))
				if prefEd.MenuIcon != nil {
					item.Icon(prefEd.MenuIcon)
				}
				if item.Chosen() {
					if err := kit.OpenPathInEditor(prefEd, ref.AbsPath, ref.Line); err != nil {
						a.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
					}
				}
			}
			defaultLabel := msgs.MdContextOpenDefault()
			if name := filelink.MarkdownDefaultAppName("file://"+filepath.ToSlash(ref.AbsPath), services); name != "" {
				defaultLabel = fmt.Sprintf("%s（%s）", defaultLabel, name)
			}
			editors := kit.DetectInstalledEditors()
			if len(editors) > 0 {
				menu.Submenu(msgs.MdContextOpenWith(), func(sub *ui.Menu) {
					for _, ed := range editors {
						editorChoice := ed
						item := sub.Item(editorChoice.Name)
						if editorChoice.MenuIcon != nil {
							item.Icon(editorChoice.MenuIcon)
						}
						if item.Chosen() {
							if err := kit.OpenPathInEditor(editorChoice, ref.AbsPath, ref.Line); err != nil {
								a.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
							}
						}
					}
					sub.Separator()
					if sub.Item(defaultLabel).Chosen() {
						a.openMarkdownPathDefault(ref.AbsPath)
					}
				})
			} else if menu.Item(defaultLabel).Chosen() {
				a.openMarkdownPathDefault(ref.AbsPath)
			}
		}
	}
	if menu.Item(msgs.SettingsRevealInFinder()).Chosen() {
		mygo.Shell.ShowItemInFolder(ref.AbsPath)
	}
	menu.Separator()
	if menu.Item(msgs.MdContextCopyRelPath()).Chosen() {
		a.copyMarkdownText(services, markdown.FormatPathWithLine(ref.RelPath, ref.Line, ref.EndLine), msgs)
	}
	if menu.Item(msgs.MdContextCopyAbsPath()).Chosen() {
		a.copyMarkdownText(services, markdown.FormatPathWithLine(ref.AbsPath, ref.Line, ref.EndLine), msgs)
	}
	menu.Separator()
	menu.EditItems()
}

func markdownChoiceLabel(ref state.WorkspaceFileRef, choice state.WorkspacePathMatch) string {
	rel := strings.TrimRight(filepath.ToSlash(choice.RelPath), "/")
	dir := filepath.ToSlash(filepath.Dir(filepath.FromSlash(rel)))
	if dir == "." || dir == "" {
		return filepath.Base(ref.Cwd)
	}
	return dir
}

func (a *view) copyMarkdownText(services ui.Services, text string, msgs locales.Messages) {
	services.WriteClipboard(text)
	a.PushToast(ui.Toast{Title: msgs.SettingsModelsCopiedPathToast(), Type: "success"})
}

func (a *view) openMarkdownPathDefault(path string) {
	update := a.RT.Dispatch
	go func() {
		reveal, err := markdownPathNeedsReveal(path, runtime.GOOS)
		update(func() {
			if err != nil {
				a.PushToast(ui.Toast{Title: fmt.Sprintf("%s：%v", locales.PreviewOpenFailedTitle(), err), Type: "error"})
				return
			}
			if reveal {
				mygo.Shell.ShowItemInFolder(path)
				return
			}
			if err := mygo.Shell.OpenPath(path); err != nil {
				a.PushToast(ui.Toast{Title: fmt.Sprintf("%s：%v", locales.PreviewOpenFailedTitle(), err), Type: "error"})
			}
		})
	}()
}

func markdownPathNeedsReveal(path, platform string) (bool, error) {
	if strings.HasPrefix(path, `\\`) || strings.HasPrefix(path, "//") || filelink.IsAppBundlePath(path) {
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

// bindMarkdownLinkHandlers 按值捕获当次绑定的 cwd/sessionID/msgs/svc 挂接 OnLink 与 LinkMenu，
// 防止延迟触发的右键菜单或链接点击读到被其他消息/分屏覆写的共享字段。
func (a *view) bindMarkdownLinkHandlers(c *ui.Context, opts *markdown.Options, cwd, sessionID, paneID string, msgs locales.Messages, svc ui.Services) {
	popoutPaneID := ""
	if a.IsPopoutPaneID(paneID) {
		popoutPaneID = paneID
	} else {
		popoutPaneID = state.WindowPopoutPaneID(c)
	}
	fromPopout := popoutPaneID != ""
	opts.OnLink = func(dest string) {
		if _, _, _, ok := filelink.DecodeCandidatesLinkDest(dest); ok {
			filelink.HandleMarkdownLinkClickFor(a.App, a.host.FileLink, c, dest, cwd, sessionID)
			if fromPopout && a.Overlays.FileCandidatesMenu != nil {
				a.Overlays.FileCandidatesMenu.PaneID = popoutPaneID
			}
			return
		}
		ref := filelink.ResolveWorkspaceFileRefFor(a.App, cwd, sessionID, dest, svc)
		if !ref.Ok {
			// 点击为低频交互：若后台工作区索引尚未扫完，回落到同步安全路径校验，避免点击落空。
			ref = filelink.ParseWorkspaceFileRefForSession(a.App, a.host.FileLink, cwd, sessionID, dest, false)
		}
		if ref.Ok {
			if len(ref.Choices) > 1 {
				cands := make([]string, 0, len(ref.Choices))
				for _, ch := range ref.Choices {
					cands = append(cands, ch.AbsPath)
				}
				if safe := filelink.FilterSafeCandidatePaths(a.App, cands); len(safe) > 0 {
					a.CloseTransientPopovers()
					a.Overlays.FileCandidatesMenu = &state.FileCandidatesMenuState{
						PaneID:     popoutPaneID,
						Raw:        ref.Written,
						Line:       ref.Line,
						Candidates: safe,
					}
					return
				}
				a.PushToast(ui.Toast{Title: fmt.Sprintf("%s（%d）", msgs.MdContextOpenInFiles(), len(ref.Choices)), Type: "warning"})
				return
			}
			a.openMarkdownFileFor(c, ref, fromPopout)
			return
		}
		if strings.HasPrefix(dest, "http://") || strings.HasPrefix(dest, "https://") || strings.HasPrefix(dest, "mailto:") {
			if a.host.OpenURL != nil && !strings.HasPrefix(dest, "mailto:") && !a.Overlays.ShiftHeld &&
				((a.RT != nil && a.RT.Plugins != nil && a.RT.Plugins.IsEnabled("plume.browser")) || a.OpenExternalURL != nil) {
				if err := a.host.OpenURL(dest, sessionID, a.Overlays.ShiftHeld); err != nil {
					a.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
				}
			} else {
				svc.OpenURL(dest)
			}
		}
	}
	opts.LinkMenu = func(m *ui.Menu, dest string) {
		if _, _, _, ok := filelink.DecodeCandidatesLinkDest(dest); ok {
			filelink.BuildMarkdownLinkContextMenuFor(a.App, a.host.FileLink, c, m, dest, cwd, sessionID)
			return
		}
		ref := filelink.ResolveWorkspaceFileRefFor(a.App, cwd, sessionID, dest, svc)
		if !ref.Ok {
			ref = filelink.ParseWorkspaceFileRefForSession(a.App, a.host.FileLink, cwd, sessionID, dest, false)
		}
		if ref.Ok {
			a.buildMarkdownFileMenu(c, m, ref, msgs, svc)
			return
		}
		if strings.HasPrefix(dest, "http://") || strings.HasPrefix(dest, "https://") || strings.HasPrefix(dest, "mailto:") {
			browserLabel := msgs.MdContextOpenBrowser()
			if name := filelink.MarkdownDefaultAppName(dest, svc); name != "" {
				browserLabel = msgs.MdContextOpenInBrowserName(name)
			} else if bn := kit.DetectDefaultBrowserName(); bn != "" && !strings.HasPrefix(dest, "mailto:") {
				browserLabel = msgs.MdContextOpenInBrowserName(bn)
			}
			if m.Item(browserLabel).Chosen() {
				svc.OpenURL(dest)
			}
			if m.Item(msgs.MdContextCopyLink()).Chosen() {
				a.copyMarkdownText(svc, dest, msgs)
			}
			m.Separator()
		}
		m.EditItems()
	}
}
