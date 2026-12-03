// desktop_editors.go 负责本机代码编辑器与默认浏览器探测、系统应用图标后台预热及外部编辑器启动。
package app

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"plume/internal/locales"
	"plume/internal/markdown"
)

// editorIconPixels 以 64×64 像素提取系统应用图标，满足 Retina 下 16pt 原生菜单与 15px 选择框清晰显示。
const (
	editorIconPixels      = 64
	preferredEditorReveal = "reveal"
)

func preferredEditorRevealLabel(m locales.Messages) string {
	if runtime.GOOS == "darwin" {
		return m.SettingsPreferredEditorRevealMac()
	}
	return m.SettingsPreferredEditorReveal()
}

func knownEditorDisplayName(id string) string {
	for _, def := range knownEditorDefs {
		if def.id == id {
			return def.name
		}
	}
	return id
}

// detectedEditor 表示探测到的本机代码编辑器，供设置页与文件签右键菜单共用。
type detectedEditor struct {
	ID       string      // 如 "zed", "cursor", "vscode", "sublime", "webstorm", "goland", "xcode"
	Name     string      // 展示名，如 "Zed", "VS Code"
	AppName  string      // macOS open -a 应用名
	AppPath  string      // 应用包/桌面入口/可执行文件路径，供 mygo.Shell.FileIcon 提取图标
	Cmd      string      // 可执行命令名（跨平台降级）
	MenuIcon ui.MenuIcon // 预解码的系统原生菜单图标（可能为 nil）
	Bitmap   *ui.Bitmap  // 预解码的 UI 位图图标，供 Select 等控件展示（可能为 nil）
}

type editorCandidateDef struct {
	id      string
	name    string
	appName string
	cmds    []string
	macApps []string
	winExes []string
}

var knownEditorDefs = []editorCandidateDef{
	{id: "zed", name: "Zed", appName: "Zed", cmds: []string{"zed"}, macApps: []string{"/Applications/Zed.app"}, winExes: []string{`Programs\Zed\Zed.exe`}},
	{id: "cursor", name: "Cursor", appName: "Cursor", cmds: []string{"cursor"}, macApps: []string{"/Applications/Cursor.app"}, winExes: []string{`Programs\cursor\Cursor.exe`}},
	{id: "vscode", name: "VS Code", appName: "Visual Studio Code", cmds: []string{"code"}, macApps: []string{"/Applications/Visual Studio Code.app"}, winExes: []string{`Programs\Microsoft VS Code\Code.exe`}},
	{id: "sublime", name: "Sublime Text", appName: "Sublime Text", cmds: []string{"subl"}, macApps: []string{"/Applications/Sublime Text.app"}, winExes: []string{`Sublime Text\subl.exe`}},
	{id: "goland", name: "GoLand", appName: "GoLand", cmds: []string{"goland"}, macApps: []string{"/Applications/GoLand.app"}},
	{id: "webstorm", name: "WebStorm", appName: "WebStorm", cmds: []string{"webstorm"}, macApps: []string{"/Applications/WebStorm.app"}},
	{id: "xcode", name: "Xcode", appName: "Xcode", cmds: []string{"xed"}, macApps: []string{"/Applications/Xcode.app"}},
}

var (
	editorsCacheMu   sync.RWMutex
	editorsCacheDone bool
	editorsCacheList []detectedEditor

	browserCacheMu   sync.RWMutex
	browserCacheName string
)

// detectInstalledEditors 返回已探测到的本机代码编辑器（零阻塞；先基于 PATH 与常见应用目录快速探测，
// 桌面宿主就绪后由 prewarmDesktopAppProbes 异步补充 mygo.Shell.InstalledApps 与系统应用图标）。
func detectInstalledEditors() []detectedEditor {
	editorsCacheMu.RLock()
	if editorsCacheDone {
		out := editorsCacheList
		editorsCacheMu.RUnlock()
		return out
	}
	editorsCacheMu.RUnlock()

	found := scanInstalledEditors(nil)
	editorsCacheMu.Lock()
	if !editorsCacheDone {
		editorsCacheList = found
		editorsCacheDone = true
	}
	out := editorsCacheList
	editorsCacheMu.Unlock()
	return out
}

// prewarmDesktopAppProbes 仅在 mygo.App 就绪后于后台调用系统 Shell 探测已装编辑器、应用图标与默认浏览器名，
// 绝不阻塞渲染或无头单测；完成后通过 onUpdated 通知界面重绘以显示刚解码的编辑器图标。
func prewarmDesktopAppProbes(onUpdated func()) {
	go func() {
		installedPaths := map[string]string{}
		if apps, err := mygo.Shell.InstalledApps(); err == nil {
			for _, app := range apps {
				p := strings.TrimSpace(app.Path)
				if n := strings.ToLower(strings.TrimSpace(app.Name)); n != "" {
					installedPaths[n] = p
				}
				if p != "" {
					base := strings.TrimSuffix(filepath.Base(p), ".app")
					if bn := strings.ToLower(strings.TrimSpace(base)); bn != "" && installedPaths[bn] == "" {
						installedPaths[bn] = p
					}
				}
			}
		}
		found := scanInstalledEditors(installedPaths)
		hydrateEditorIcons(found, mygo.Shell.FileIcon)
		editorsCacheMu.Lock()
		editorsCacheList = found
		editorsCacheDone = true
		editorsCacheMu.Unlock()

		if app, err := mygo.Shell.DefaultApp("https://example.com"); err == nil {
			name := strings.TrimSpace(app.Name)
			name = strings.TrimSuffix(name, ".app")
			name = strings.TrimSuffix(name, ".exe")
			if name != "" {
				browserCacheMu.Lock()
				browserCacheName = name
				browserCacheMu.Unlock()
			}
		}
		if onUpdated != nil {
			onUpdated()
		}
	}()
}

// hydrateEditorIcons 按 AppPath 批量读取并预解码原生菜单图标与 UI 位图；单条失败静默降级为无图标。
func hydrateEditorIcons(editors []detectedEditor, fileIcon func(path string, size int) ([]byte, error)) {
	if fileIcon == nil {
		return
	}
	for i := range editors {
		if editors[i].AppPath == "" {
			continue
		}
		pngBytes, err := fileIcon(editors[i].AppPath, editorIconPixels)
		if err != nil || len(pngBytes) == 0 {
			continue
		}
		if ic, err := mygo.NewMenuIcon(pngBytes, false); err == nil && ic != nil {
			editors[i].MenuIcon = ic
		}
		if bmp, err := ui.DecodeBitmap(pngBytes); err == nil && bmp != nil {
			editors[i].Bitmap = bmp
		}
	}
}

func lookupInstalledAppPath(installedPaths map[string]string, names ...string) (path string, found bool) {
	if len(installedPaths) == 0 {
		return "", false
	}
	for _, name := range names {
		key := strings.ToLower(strings.TrimSpace(name))
		if key == "" {
			continue
		}
		if p, ok := installedPaths[key]; ok {
			found = true
			if p != "" {
				return p, true
			}
		}
	}
	return "", found
}

// enclosingMacAppBundle 沿符号链接解析后的可执行文件路径向上查找所属的 .app 应用包根目录。
func enclosingMacAppBundle(binPath string) string {
	if binPath == "" {
		return ""
	}
	cur := binPath
	if real, err := filepath.EvalSymlinks(cur); err == nil && real != "" {
		cur = real
	}
	for {
		if strings.HasSuffix(strings.ToLower(cur), ".app") {
			if info, err := os.Stat(cur); err == nil && info.IsDir() {
				return cur
			}
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return ""
		}
		cur = parent
	}
}

func scanInstalledEditors(installedPaths map[string]string) []detectedEditor {
	var found []detectedEditor
	home, _ := os.UserHomeDir()
	for _, def := range knownEditorDefs {
		cmdPath := ""
		for _, c := range def.cmds {
			if p, err := exec.LookPath(c); err == nil && p != "" {
				cmdPath = p
				break
			}
		}
		appPath, hasApp := lookupInstalledAppPath(installedPaths, def.appName, def.name)
		if appPath == "" && runtime.GOOS == "darwin" {
			for _, candidate := range def.macApps {
				if _, err := os.Stat(candidate); err == nil {
					hasApp = true
					appPath = candidate
					break
				}
				if home != "" {
					userApp := filepath.Join(home, "Applications", filepath.Base(candidate))
					if _, err := os.Stat(userApp); err == nil {
						hasApp = true
						appPath = userApp
						break
					}
				}
			}
			if appPath == "" && cmdPath != "" {
				if bundle := enclosingMacAppBundle(cmdPath); bundle != "" {
					hasApp = true
					appPath = bundle
				}
			}
		}
		if cmdPath == "" && runtime.GOOS == "windows" {
			bases := []string{os.Getenv("LOCALAPPDATA"), os.Getenv("ProgramFiles")}
			for _, base := range bases {
				if base == "" {
					continue
				}
				for _, rel := range def.winExes {
					cand := filepath.Join(base, rel)
					if _, err := os.Stat(cand); err == nil {
						cmdPath = cand
						break
					}
				}
				if cmdPath != "" {
					break
				}
			}
		}
		if appPath == "" && cmdPath != "" {
			appPath = cmdPath
		}
		if hasApp || cmdPath != "" {
			found = append(found, detectedEditor{
				ID:      def.id,
				Name:    def.name,
				AppName: def.appName,
				AppPath: appPath,
				Cmd:     cmdPath,
			})
		}
	}
	return found
}

// preferredEditor 返回用户选定或本机默认（优先 Zed）的已安装编辑器；若显式选择 reveal 则返回 false（由调用方直接走 reveal 项）。
func (a *app) preferredEditor() (detectedEditor, bool) {
	pref := strings.TrimSpace(a.prefs.PreferredEditor)
	if pref == preferredEditorReveal {
		return detectedEditor{}, false
	}
	eds := detectInstalledEditors()
	if len(eds) == 0 {
		return detectedEditor{}, false
	}
	if pref != "" {
		for _, ed := range eds {
			if ed.ID == pref {
				return ed, true
			}
		}
	}
	return eds[0], true
}

// preferredEditorCached 仅读取已预热的编辑器缓存，绝不在渲染/悬停热路径触发同步 LookPath/os.Stat。
func (a *app) preferredEditorCached() (detectedEditor, bool) {
	pref := strings.TrimSpace(a.prefs.PreferredEditor)
	if pref == preferredEditorReveal {
		return detectedEditor{}, false
	}
	editorsCacheMu.RLock()
	done := editorsCacheDone
	eds := editorsCacheList
	editorsCacheMu.RUnlock()
	if !done || len(eds) == 0 {
		return detectedEditor{}, false
	}
	if pref != "" {
		for _, ed := range eds {
			if ed.ID == pref {
				return ed, true
			}
		}
	}
	return eds[0], true
}

func startDetachedCommand(cmd *exec.Cmd) error {
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }() // 回收外部编辑器子进程，防止反复打开后积累僵尸进程。
	return nil
}

func openPathInEditor(ed detectedEditor, absPath string, line int) error {
	if ed.Cmd != "" {
		arg := absPath
		if line > 0 && (ed.ID == "zed" || ed.ID == "cursor" || ed.ID == "vscode" || ed.ID == "sublime") {
			arg = markdown.FormatPathWithLine(absPath, line, 0)
			if ed.ID == "cursor" || ed.ID == "vscode" {
				return startDetachedCommand(exec.Command(ed.Cmd, "-g", arg))
			}
		}
		return startDetachedCommand(exec.Command(ed.Cmd, arg))
	}
	if runtime.GOOS == "darwin" && ed.AppName != "" {
		return startDetachedCommand(exec.Command("open", "-a", ed.AppName, absPath))
	}
	return mygo.Shell.OpenPath(absPath)
}

// detectDefaultBrowserName 返回已缓存的系统默认浏览器展示名（由 prewarmDesktopAppProbes 在桌面就绪后异步填充）。
func detectDefaultBrowserName() string {
	browserCacheMu.RLock()
	name := browserCacheName
	browserCacheMu.RUnlock()
	return name
}
