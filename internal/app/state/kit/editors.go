// editors.go 负责本机代码编辑器与默认浏览器探测、系统应用图标后台预热及外部编辑器启动。
package kit

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	"plume/internal/infra/platform"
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

// DetectedEditor 表示探测到的本机外部打开目标（代码编辑器、终端应用或记事本），供设置页与文件签右键菜单共用。
type DetectedEditor struct {
	ID             string
	Name           string
	AppName        string
	AppPath        string
	Cmd            string
	IsTerminal     bool
	SkipAutoSelect bool
	MenuIcon       ui.MenuIcon
	Bitmap         *ui.Bitmap
}

type editorCandidateDef struct {
	id               string
	name             string
	appName          string
	appAliases       []string
	appVersionPrefix string
	cmds             []string
	macApps          []string
	winExes          []string
	isTerminal       bool
	skipAutoSelect   bool
	onlyOS           string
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
	{
		id:      "winc",
		name:    "Winc",
		appName: "Winc",
		cmds:    []string{"winc", "winc.exe"},
		macApps: []string{"/Applications/Winc.app", "/Applications/winc.app"},
		winExes: []string{`Programs\Winc\winc.exe`, `Winc\winc.exe`},
	},
	{
		id:               "idea",
		name:             "IntelliJ IDEA",
		appName:          "IntelliJ IDEA",
		appAliases:       []string{"IntelliJ IDEA Ultimate", "IntelliJ IDEA Community Edition", "IntelliJ IDEA CE"},
		appVersionPrefix: "IntelliJ IDEA",
		cmds:             []string{"idea", "idea64.exe", "idea64"},
		macApps: []string{
			"/Applications/IntelliJ IDEA.app",
			"/Applications/IntelliJ IDEA Ultimate.app",
			"/Applications/IntelliJ IDEA CE.app",
			"/Applications/IntelliJ IDEA Community Edition.app",
		},
		winExes: []string{
			`Programs\IntelliJ IDEA\bin\idea64.exe`,
			`Programs\IntelliJ IDEA Ultimate\bin\idea64.exe`,
			`Programs\IntelliJ IDEA Community Edition\bin\idea64.exe`,
			`Programs\IntelliJ IDEA*\bin\idea64.exe`,
			`JetBrains\IntelliJ IDEA*\bin\idea64.exe`,
			`JetBrains\Toolbox\apps\IDEA-U\ch-*\*\bin\idea64.exe`,
			`JetBrains\Toolbox\apps\IDEA-C\ch-*\*\bin\idea64.exe`,
			`JetBrains\Toolbox\scripts\idea.cmd`,
		},
	},
	{id: "goland", name: "GoLand", appName: "GoLand", cmds: []string{"goland"}, macApps: []string{"/Applications/GoLand.app"}},
	{id: "webstorm", name: "WebStorm", appName: "WebStorm", cmds: []string{"webstorm"}, macApps: []string{"/Applications/WebStorm.app"}},
	{id: "xcode", name: "Xcode", appName: "Xcode", cmds: []string{"xed"}, macApps: []string{"/Applications/Xcode.app"}, onlyOS: "darwin"},
	// 常见终端应用（按目录打开，传入文件时自动切至父目录）。
	{id: "ghostty", name: "Ghostty", appName: "Ghostty", cmds: []string{"ghostty"}, macApps: []string{"/Applications/Ghostty.app"}, isTerminal: true},
	{id: "warp", name: "Warp", appName: "Warp", cmds: []string{"warp"}, macApps: []string{"/Applications/Warp.app"}, winExes: []string{`Programs\Warp\warp.exe`}, isTerminal: true},
	{id: "iterm2", name: "iTerm2", appName: "iTerm", macApps: []string{"/Applications/iTerm.app"}, isTerminal: true, onlyOS: "darwin"},
	{
		id:         "wezterm",
		name:       "WezTerm",
		appName:    "WezTerm",
		cmds:       []string{"wezterm"},
		macApps:    []string{"/Applications/WezTerm.app"},
		winExes:    []string{`WezTerm\wezterm-gui.exe`},
		isTerminal: true,
	},
	{id: "terminal", name: "Terminal", appName: "Terminal", macApps: []string{"/System/Applications/Utilities/Terminal.app"}, isTerminal: true, onlyOS: "darwin"},
	{
		id:         "windows-terminal",
		name:       "Windows Terminal",
		appName:    "Windows Terminal",
		cmds:       []string{"wt", "wt.exe"},
		winExes:    []string{`Microsoft\WindowsApps\wt.exe`},
		isTerminal: true,
		onlyOS:     "windows",
	},
	{id: "kitty", name: "Kitty", appName: "kitty", cmds: []string{"kitty"}, isTerminal: true, onlyOS: "linux"},
	{id: "alacritty", name: "Alacritty", appName: "Alacritty", cmds: []string{"alacritty"}, isTerminal: true, onlyOS: "linux"},
	{id: "gnome-terminal", name: "GNOME Terminal", appName: "gnome-terminal", cmds: []string{"gnome-terminal"}, isTerminal: true, onlyOS: "linux"},
	{id: "konsole", name: "Konsole", appName: "konsole", cmds: []string{"konsole"}, isTerminal: true, onlyOS: "linux"},
	// 常见轻量文本编辑器 / 记事本（仅用户显式选用，不抢占自动默认代码编辑器）。
	{id: "textedit", name: "TextEdit", appName: "TextEdit", macApps: []string{"/System/Applications/TextEdit.app"}, skipAutoSelect: true, onlyOS: "darwin"},
	{id: "notepad", name: "Notepad", appName: "Notepad", cmds: []string{"notepad.exe", "notepad"}, skipAutoSelect: true, onlyOS: "windows"},
}

var (
	editorsCacheMu   sync.RWMutex
	editorsCacheDone bool
	editorsCacheList []DetectedEditor

	browserCacheMu   sync.RWMutex
	browserCacheName string

	// prewarmInFlight 确保全进程同一时刻最多 1 条桌面应用探测协程运行，避免重复扫盘并防止并发触发 mygo.Shell.DefaultApp 竞态。
	prewarmInFlight atomic.Bool
)

// SetEditorsCacheForTest 允许测试注入确定性的本机编辑器缓存并返回还原闭包。
func SetEditorsCacheForTest(list []DetectedEditor) func() {
	editorsCacheMu.Lock()
	prevDone, prevList := editorsCacheDone, editorsCacheList
	editorsCacheList = slices.Clone(list)
	editorsCacheDone = true
	editorsCacheMu.Unlock()
	return func() {
		editorsCacheMu.Lock()
		editorsCacheDone, editorsCacheList = prevDone, prevList
		editorsCacheMu.Unlock()
	}
}

// CachedInstalledEditors 只读缓存，返回独立的列表快照；尚未完成扫描时返回 ok=false。
func CachedInstalledEditors() ([]DetectedEditor, bool) {
	editors, ready := installedEditors(false)
	return slices.Clone(editors), ready
}

// DetectInstalledEditors 供用户操作获取独立的列表快照，缓存未就绪时同步扫描 PATH 和常见目录。
func DetectInstalledEditors() []DetectedEditor {
	editors, _ := installedEditors(true)
	return slices.Clone(editors)
}

// installedEditors 返回包内只读列表。发布后只整体替换，单项查询无需持锁遍历或复制切片。
func installedEditors(allowScan bool) ([]DetectedEditor, bool) {
	editorsCacheMu.RLock()
	editors, ready := editorsCacheList, editorsCacheDone
	editorsCacheMu.RUnlock()
	if ready || !allowScan {
		return editors, ready
	}

	found := ScanInstalledEditors(nil)
	editorsCacheMu.Lock()
	if !editorsCacheDone {
		editorsCacheList = found
		editorsCacheDone = true
	}
	editors = editorsCacheList
	editorsCacheMu.Unlock()
	return editors, true
}

// PrewarmDesktopAppProbes 在宿主就绪后后台扫描已装编辑器、解码图标与默认浏览器名。
func PrewarmDesktopAppProbes(onUpdated func()) {
	if !prewarmInFlight.CompareAndSwap(false, true) {
		return
	}
	go func() {
		defer prewarmInFlight.Store(false)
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

func lookupInstalledAppPath(installedPaths map[string]string, def editorCandidateDef) (path string, found bool) {
	if len(installedPaths) == 0 {
		return "", false
	}
	exactNames := make([]string, 0, 2+len(def.appAliases))
	exactNames = append(exactNames, def.appName, def.name)
	exactNames = append(exactNames, def.appAliases...)
	for _, name := range exactNames {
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
	if def.appVersionPrefix != "" {
		if p, ok := matchVersionedAppPath(installedPaths, def.appVersionPrefix); ok {
			return p, true
		}
	}
	return "", found
}

// matchVersionedAppPath 匹配带年份版本号或发行版后缀的应用显示名（如 Windows 开始菜单的 IntelliJ IDEA 2025.1），
// 多版本并存时按名称降序挑选最新版本以保持扫描结果确定。
func matchVersionedAppPath(installedPaths map[string]string, prefix string) (string, bool) {
	base := strings.ToLower(strings.TrimSpace(prefix))
	if base == "" {
		return "", false
	}
	lead := base + " "
	var matchedNames []string
	for name := range installedPaths {
		suffix, ok := strings.CutPrefix(name, lead)
		if ok && isEditorEditionOrVersionSuffix(suffix) {
			matchedNames = append(matchedNames, name)
		}
	}
	if len(matchedNames) == 0 {
		return "", false
	}
	slices.Sort(matchedNames)
	for i := len(matchedNames) - 1; i >= 0; i-- {
		if p := installedPaths[matchedNames[i]]; p != "" {
			return p, true
		}
	}
	return "", true
}

func isEditorEditionOrVersionSuffix(suffix string) bool {
	trimmed := strings.TrimSpace(suffix)
	if trimmed == "" {
		return false
	}
	if trimmed[0] >= '0' && trimmed[0] <= '9' {
		return true
	}
	for _, tag := range []string{"ultimate", "community", "ce", "eap"} {
		if trimmed == tag || strings.HasPrefix(trimmed, tag+" ") {
			return true
		}
	}
	return false
}

// findWindowsEditorExe 在常见 Windows 安装根目录下按顺序查找编辑器可执行文件，
// 支持带版本号目录的通配符模式，多版本并存时逆序优先最新路径。
func findWindowsEditorExe(bases []string, patterns []string) string {
	for _, base := range bases {
		if base == "" {
			continue
		}
		for _, rel := range patterns {
			if hit := resolveWindowsExePattern(base, rel); hit != "" {
				return hit
			}
		}
	}
	return ""
}

func resolveWindowsExePattern(base string, rel string) string {
	normalized := strings.ReplaceAll(rel, `\`, string(filepath.Separator))
	cand := filepath.Join(base, normalized)
	if !strings.ContainsAny(normalized, "*?[") {
		if info, err := os.Stat(cand); err == nil && !info.IsDir() {
			return cand
		}
		return ""
	}
	matches, err := filepath.Glob(cand)
	if err != nil || len(matches) == 0 {
		return ""
	}
	slices.Sort(matches)
	for i := len(matches) - 1; i >= 0; i-- {
		if info, err := os.Stat(matches[i]); err == nil && !info.IsDir() {
			return matches[i]
		}
	}
	return ""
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
		if def.onlyOS != "" && def.onlyOS != runtime.GOOS {
			continue
		}
		cmdPath := ""
		for _, c := range def.cmds {
			if p, err := exec.LookPath(c); err == nil && p != "" {
				cmdPath = p
				break
			}
		}
		appPath, hasApp := lookupInstalledAppPath(installedPaths, def)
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
			cmdPath = findWindowsEditorExe([]string{os.Getenv("LOCALAPPDATA"), os.Getenv("ProgramFiles")}, def.winExes)
		}
		if appPath == "" && cmdPath != "" {
			appPath = cmdPath
		}
		if hasApp || cmdPath != "" {
			found = append(found, DetectedEditor{
				ID:             def.id,
				Name:           def.name,
				AppName:        def.appName,
				AppPath:        appPath,
				Cmd:            cmdPath,
				IsTerminal:     def.isTerminal,
				SkipAutoSelect: def.skipAutoSelect,
			})
		}
	}
	return found
}

// SelectPreferredEditor 在给定列表中选择偏好外部打开目标；
// 显式指定 ID 时支持选中终端与记事本；自动模式或偏好未安装时仅回退至常规代码编辑器，绝不自动把文件交给终端或记事本。
func SelectPreferredEditor(editors []DetectedEditor, preference string) (DetectedEditor, bool) {
	preferred := strings.TrimSpace(preference)
	if preferred == PreferredEditorReveal || len(editors) == 0 {
		return DetectedEditor{}, false
	}
	if preferred != "" {
		for _, editor := range editors {
			if editor.ID == preferred {
				return editor, true
			}
		}
	}
	for _, editor := range editors {
		if !editor.IsTerminal && !editor.SkipAutoSelect {
			return editor, true
		}
	}
	return DetectedEditor{}, false
}

// PreferredEditorFor 供打开文件时选择编辑器；显式 reveal 时跳过磁盘探测。
func PreferredEditorFor(preference string) (DetectedEditor, bool) {
	editors, _ := installedEditors(strings.TrimSpace(preference) != PreferredEditorReveal)
	return SelectPreferredEditor(editors, preference)
}

// PreferredEditorCachedFor 仅从预热缓存读取首选编辑器，避免在渲染/悬停热路径触发阻塞探测。
func PreferredEditorCachedFor(preference string) (DetectedEditor, bool) {
	editors, _ := installedEditors(false)
	return SelectPreferredEditor(editors, preference)
}

func startDetachedCommand(cmd *exec.Cmd) error {
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }() // 回收外部编辑器子进程，防止反复打开后积累僵尸进程。
	return nil
}

func buildEditorOpenCommand(ed DetectedEditor, absPath string, line int) *exec.Cmd {
	if ed.Cmd != "" {
		cmd := buildEditorCLICommand(ed, absPath, line)
		// 因为 Windows 下 code/cursor/subl/idea 等 CLI 入口可能是 .cmd 或控制台包装器，
		// 所以仅附加 CREATE_NO_WINDOW 抑制闪框，不设 HideWindow 以免误隐藏 GUI 编辑器窗口。
		platform.ConfigureDetachedNoConsole(cmd)
		return cmd
	}
	if runtime.GOOS == "darwin" {
		if target := macAppOpenTarget(ed); target != "" {
			return exec.Command("open", "-a", target, absPath)
		}
	}
	return nil
}

func buildEditorCLICommand(ed DetectedEditor, absPath string, line int) *exec.Cmd {
	if line <= 0 {
		return exec.Command(ed.Cmd, absPath)
	}
	switch ed.ID {
	case "cursor", "vscode":
		return exec.Command(ed.Cmd, "-g", fmt.Sprintf("%s:%d", absPath, line))
	case "zed", "sublime", "winc":
		return exec.Command(ed.Cmd, fmt.Sprintf("%s:%d", absPath, line))
	case "idea":
		return exec.Command(ed.Cmd, "--line", strconv.Itoa(line), absPath)
	default:
		return exec.Command(ed.Cmd, absPath)
	}
}

func macAppOpenTarget(ed DetectedEditor) string {
	if strings.HasSuffix(strings.ToLower(ed.AppPath), ".app") {
		return ed.AppPath
	}
	return ed.AppName
}

// OpenPathInEditor 使用指定外部目标（代码编辑器、终端应用或记事本）打开绝对路径，支持主流编辑器行号跳转。
func OpenPathInEditor(ed DetectedEditor, absPath string, line int) error {
	if ed.IsTerminal {
		return openDirInTerminalApp(ed, resolveTerminalTargetDir(absPath))
	}
	cmd := buildEditorOpenCommand(ed, absPath, line)
	if cmd == nil {
		return exec.ErrNotFound
	}
	return startDetachedCommand(cmd)
}

func resolveTerminalTargetDir(absPath string) string {
	clean := filepath.Clean(strings.TrimSpace(absPath))
	if clean == "" || clean == "." {
		return ""
	}
	if info, err := os.Stat(clean); err == nil && !info.IsDir() {
		return filepath.Dir(clean)
	}
	return clean
}

func buildTerminalOpenCommand(ed DetectedEditor, targetDir string) *exec.Cmd {
	if runtime.GOOS == "darwin" && ed.AppName != "" {
		return exec.Command("open", "-a", ed.AppName, targetDir)
	}
	if ed.Cmd == "" {
		return nil
	}
	switch ed.ID {
	case "windows-terminal":
		return exec.Command(ed.Cmd, "-d", targetDir)
	case "wezterm":
		return exec.Command(ed.Cmd, "start", "--cwd", targetDir)
	case "ghostty":
		return exec.Command(ed.Cmd, "--working-directory="+targetDir)
	case "kitty":
		return exec.Command(ed.Cmd, "--directory", targetDir)
	case "alacritty":
		return exec.Command(ed.Cmd, "--working-directory", targetDir)
	case "gnome-terminal":
		return exec.Command(ed.Cmd, "--working-directory="+targetDir)
	case "konsole":
		return exec.Command(ed.Cmd, "--workdir", targetDir)
	default:
		return exec.Command(ed.Cmd, targetDir)
	}
}

func openDirInTerminalApp(ed DetectedEditor, targetDir string) error {
	cmd := buildTerminalOpenCommand(ed, targetDir)
	if cmd == nil {
		return exec.ErrNotFound
	}
	return startDetachedCommand(cmd)
}

// DetectDefaultBrowserName 返回已缓存的系统默认浏览器展示名。
func DetectDefaultBrowserName() string {
	browserCacheMu.RLock()
	name := browserCacheName
	browserCacheMu.RUnlock()
	return name
}
