// editors.go 负责本机代码编辑器与默认浏览器探测、系统应用图标后台预热及外部编辑器启动。
package kit

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
)

// EditorIconPixels 以 64×64 像素提取系统应用图标，满足 Retina 下 16pt 原生菜单与 15px 选择框清晰显示。
const (
	EditorIconPixels      = 64
	PreferredEditorReveal = "reveal"
)

// PreferredEditorRevealLabel 返回「在访达/文件管理器中显示」的平台本地化文案。
func PreferredEditorRevealLabel(m locales.Messages) string {
	if runtime.GOOS == "darwin" {
		return m.SettingsPreferredEditorRevealMac()
	}
	return m.SettingsPreferredEditorReveal()
}

// KnownEditorDisplayName 根据内置编辑器 ID 返回标准展示名。
func KnownEditorDisplayName(id string) string {
	for _, def := range knownEditorDefs {
		if def.id == id {
			return def.name
		}
	}
	return id
}

// DetectedEditor 表示探测到的本机代码编辑器，供设置页与文件签右键菜单共用。
type DetectedEditor struct {
	ID       string
	Name     string
	AppName  string
	AppPath  string
	Cmd      string
	MenuIcon ui.MenuIcon
	Bitmap   *ui.Bitmap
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
	{
		id:      "sublime",
		name:    "Sublime Text",
		appName: "Sublime Text",
		cmds:    []string{"subl"},
		macApps: []string{"/Applications/Sublime Text.app"},
		winExes: []string{`Sublime Text\subl.exe`},
	},
	{id: "goland", name: "GoLand", appName: "GoLand", cmds: []string{"goland"}, macApps: []string{"/Applications/GoLand.app"}},
	{id: "webstorm", name: "WebStorm", appName: "WebStorm", cmds: []string{"webstorm"}, macApps: []string{"/Applications/WebStorm.app"}},
	{id: "xcode", name: "Xcode", appName: "Xcode", cmds: []string{"xed"}, macApps: []string{"/Applications/Xcode.app"}},
}

var (
	editorsCacheMu   sync.RWMutex
	editorsCacheDone bool
	editorsCacheList []DetectedEditor

	browserCacheMu   sync.RWMutex
	browserCacheName string
)

// SetEditorsCacheForTest 允许测试注入确定性的本机编辑器缓存并返回还原闭包。
func SetEditorsCacheForTest(list []DetectedEditor) func() {
	editorsCacheMu.Lock()
	prevDone, prevList := editorsCacheDone, editorsCacheList
	editorsCacheList = list
	editorsCacheDone = true
	editorsCacheMu.Unlock()
	return func() {
		editorsCacheMu.Lock()
		editorsCacheDone, editorsCacheList = prevDone, prevList
		editorsCacheMu.Unlock()
	}
}

// CachedInstalledEditors 无阻塞读取已预热的本机编辑器缓存；尚未完成扫描时返回 ok=false。
func CachedInstalledEditors() ([]DetectedEditor, bool) {
	editorsCacheMu.RLock()
	defer editorsCacheMu.RUnlock()
	if !editorsCacheDone {
		return nil, false
	}
	out := make([]DetectedEditor, len(editorsCacheList))
	copy(out, editorsCacheList)
	return out, true
}

// DetectInstalledEditors 返回已探测到的本机代码编辑器（零阻塞；首次按 PATH/常见目录扫描）。
func DetectInstalledEditors() []DetectedEditor {
	editorsCacheMu.RLock()
	if editorsCacheDone {
		out := editorsCacheList
		editorsCacheMu.RUnlock()
		return out
	}
	editorsCacheMu.RUnlock()

	found := ScanInstalledEditors(nil)
	editorsCacheMu.Lock()
	if !editorsCacheDone {
		editorsCacheList = found
		editorsCacheDone = true
	}
	out := editorsCacheList
	editorsCacheMu.Unlock()
	return out
}

// PrewarmDesktopAppProbes 在宿主就绪后后台扫描已装编辑器、解码图标与默认浏览器名。
func PrewarmDesktopAppProbes(onUpdated func()) {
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
		found := ScanInstalledEditors(installedPaths)
		HydrateEditorIcons(found, mygo.Shell.FileIcon)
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

// HydrateEditorIcons 按 AppPath 批量读取并预解码原生菜单图标与 UI 位图。
func HydrateEditorIcons(editors []DetectedEditor, fileIcon func(path string, size int) ([]byte, error)) {
	if fileIcon == nil {
		return
	}
	for i := range editors {
		if editors[i].AppPath == "" {
			continue
		}
		pngBytes, err := fileIcon(editors[i].AppPath, EditorIconPixels)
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

// EnclosingMacAppBundle 沿符号链接解析后的可执行文件路径向上查找所属的 .app 应用包根目录。
func EnclosingMacAppBundle(binPath string) string {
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

// ScanInstalledEditors 结合 PATH、常见目录与系统应用映射扫描本机已安装代码编辑器。
func ScanInstalledEditors(installedPaths map[string]string) []DetectedEditor {
	var found []DetectedEditor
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
				if bundle := EnclosingMacAppBundle(cmdPath); bundle != "" {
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
			found = append(found, DetectedEditor{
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

// PreferredEditorFor 根据偏好编辑器 ID 返回首选已安装编辑器；显式 reveal 时返回 false。
func PreferredEditorFor(prefRaw string) (DetectedEditor, bool) {
	pref := strings.TrimSpace(prefRaw)
	if pref == PreferredEditorReveal {
		return DetectedEditor{}, false
	}
	eds := DetectInstalledEditors()
	if len(eds) == 0 {
		return DetectedEditor{}, false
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

// PreferredEditorCachedFor 仅从预热缓存读取首选编辑器，避免在渲染/悬停热路径触发阻塞探测。
func PreferredEditorCachedFor(prefRaw string) (DetectedEditor, bool) {
	pref := strings.TrimSpace(prefRaw)
	if pref == PreferredEditorReveal {
		return DetectedEditor{}, false
	}
	editorsCacheMu.RLock()
	done := editorsCacheDone
	eds := editorsCacheList
	editorsCacheMu.RUnlock()
	if !done || len(eds) == 0 {
		return DetectedEditor{}, false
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

// OpenPathInEditor 使用指定外部编辑器打开绝对路径（支持主流编辑器行号跳转）。
func OpenPathInEditor(ed DetectedEditor, absPath string, line int) error {
	if ed.Cmd != "" {
		arg := absPath
		if line > 0 && (ed.ID == "zed" || ed.ID == "cursor" || ed.ID == "vscode" || ed.ID == "sublime") {
			arg = fmt.Sprintf("%s:%d", absPath, line)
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

// DetectDefaultBrowserName 返回已缓存的系统默认浏览器展示名。
func DetectDefaultBrowserName() string {
	browserCacheMu.RLock()
	name := browserCacheName
	browserCacheMu.RUnlock()
	return name
}
