// chat_markdown_file_resolve.go 负责文件签绝对路径本机识别、git ls-files 模糊查找缓存、流式 300ms 停等与本机编辑器/浏览器探测。
package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"

	"plume/internal/gitutil"
	"plume/internal/workspace"
)

const fileRefStreamingQuietWindow = 300 * time.Millisecond

// detectedEditor 表示探测到的本机代码编辑器，供文件签右键「在所选编辑器中打开」与设置页共用。
type detectedEditor struct {
	ID      string // 如 "zed", "cursor", "vscode", "sublime", "webstorm", "goland", "xcode"
	Name    string // 展示名，如 "Zed", "Visual Studio Code"
	AppName string // macOS open -a 应用名
	Cmd     string // 可执行命令名（跨平台降级）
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
// 桌面宿主就绪后由 prewarmDesktopAppProbes 异步补充 mygo.Shell.InstalledApps 结果）。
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

// prewarmDesktopAppProbes 仅在 mygo.App 就绪后于后台调用系统 Shell 探测已装编辑器与默认浏览器名，绝不阻塞渲染或无头单测。
func prewarmDesktopAppProbes() {
	go func() {
		installedNames := map[string]bool{}
		if apps, err := mygo.Shell.InstalledApps(); err == nil {
			for _, app := range apps {
				if n := strings.ToLower(strings.TrimSpace(app.Name)); n != "" {
					installedNames[n] = true
				}
			}
		}
		found := scanInstalledEditors(installedNames)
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
	}()
}

func scanInstalledEditors(installedNames map[string]bool) []detectedEditor {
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
		hasApp := installedNames[strings.ToLower(def.appName)] || installedNames[strings.ToLower(def.name)]
		if !hasApp && runtime.GOOS == "darwin" {
			for _, appPath := range def.macApps {
				if _, err := os.Stat(appPath); err == nil {
					hasApp = true
					break
				}
				if home != "" {
					if _, err := os.Stat(filepath.Join(home, "Applications", filepath.Base(appPath))); err == nil {
						hasApp = true
						break
					}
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
		if hasApp || cmdPath != "" {
			found = append(found, detectedEditor{
				ID:      def.id,
				Name:    def.name,
				AppName: def.appName,
				Cmd:     cmdPath,
			})
		}
	}
	return found
}

// preferredEditor 返回用户选定或本机默认（优先 Zed）的已安装编辑器。
func (a *app) preferredEditor() (detectedEditor, bool) {
	eds := detectInstalledEditors()
	if len(eds) == 0 {
		return detectedEditor{}, false
	}
	if pref := strings.TrimSpace(a.prefs.PreferredEditor); pref != "" {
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
	editorsCacheMu.RLock()
	done := editorsCacheDone
	eds := editorsCacheList
	editorsCacheMu.RUnlock()
	if !done || len(eds) == 0 {
		return detectedEditor{}, false
	}
	if pref := strings.TrimSpace(a.prefs.PreferredEditor); pref != "" {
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
			arg = formatPathWithLine(absPath, line, 0)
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

// ensureGitFilesIndex 异步加载并按 cwd 缓存 git ls-files 受追踪文件列表，供文件名模糊匹配使用。
func (a *app) ensureGitFilesIndex(cwd string) []string {
	if cwd == "" {
		return nil
	}
	entry := a.workspaceCacheEntryFor(cwd)
	if entry == nil {
		return nil
	}
	if entry.gitFilesLoaded {
		return entry.gitFiles
	}
	if entry.gitFilesLoading {
		return nil
	}
	entry.gitFilesLoading = true
	dir := cwd
	update := a.update
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		files, err := gitutil.ListTrackedFiles(ctx, dir)
		if err != nil {
			files = nil
		}
		apply := func() {
			e := a.workspaceCacheEntryFor(dir)
			if e == nil {
				return
			}
			e.gitFiles = files
			e.gitFilesLoaded = true
			e.gitFilesLoading = false
			a.notifyPopoutWindows()
		}
		if update != nil {
			update(apply)
		} else {
			apply()
		}
	}()
	return nil
}

// isMessageQuietForFuzzyFileRef 流式输出期间若距上次新字符到达不足 300ms，则暂缓模糊文件索引查找，停稳 300ms 后自动放行。
func (a *app) isMessageQuietForFuzzyFileRef(msgID int, now time.Time) bool {
	ok, _ := a.fuzzyFileRefWindow(msgID, now)
	return ok
}

// fuzzyFileRefWindow 返回是否允许立即模糊匹配，以及若暂缓还需等待的精确剩余时长。
func (a *app) fuzzyFileRefWindow(msgID int, now time.Time) (allow bool, wait time.Duration) {
	if msgID <= 0 {
		return true, 0
	}
	view := a.currentView()
	if view == nil {
		return true, 0
	}
	for _, m := range view.messages {
		if m.id == msgID {
			if m.done || m.progressAt.IsZero() {
				return true, 0
			}
			elapsed := now.Sub(m.progressAt)
			if elapsed >= fileRefStreamingQuietWindow {
				return true, 0
			}
			return false, fileRefStreamingQuietWindow - elapsed
		}
	}
	return true, 0
}

// matchGitFilesFuzzy 在 git ls-files 列表中按完整后缀或文件名精确匹配（大小写敏感优先，唯一或同名候选列表）。
func matchGitFilesFuzzy(cwd string, gitFiles []string, query string) []string {
	q := strings.TrimPrefix(filepath.ToSlash(strings.TrimSpace(query)), "./")
	if q == "" || strings.HasPrefix(q, "/") || strings.Contains(q, "..") || len(gitFiles) == 0 {
		return nil
	}
	wantSuffix := "/" + q
	var matches []string
	for _, f := range gitFiles {
		if f == q || strings.HasSuffix(f, wantSuffix) {
			matches = append(matches, filepath.Join(cwd, filepath.FromSlash(f)))
			if len(matches) >= 12 {
				break
			}
		}
	}
	slices.Sort(matches)
	return matches
}

// externalPathKindOf 缓存工作区外只读本机路径的文件/目录类型，避免渲染热路径重复 stat。
func (a *app) externalPathKindOf(absPath string) workspacePathKind {
	if absPath == "" {
		return workspacePathMissing
	}
	clean := filepath.Clean(absPath)
	if a.extFileExistCache == nil {
		a.extFileExistCache = map[string]workspacePathKind{}
	}
	if kind, seen := a.extFileExistCache[clean]; seen {
		return kind
	}
	if len(a.extFileExistCache) > 256 {
		a.extFileExistCache = map[string]workspacePathKind{}
	}
	kind := workspacePathMissing
	if info, err := os.Stat(clean); err == nil {
		if info.IsDir() {
			kind = workspacePathDir
		} else {
			kind = workspacePathFile
		}
	}
	a.extFileExistCache[clean] = kind
	return kind
}

// resolveAbsoluteLocalFileRef 允许把回复中提及的本机绝对路径（含 ~/）识别为只读文件签，仍严格拦截密钥与设备路径。
func (a *app) resolveAbsoluteLocalFileRef(rawPath string, line, endLine int) workspaceFileRef {
	p := rawPath
	if strings.HasPrefix(p, "~/") || strings.HasPrefix(p, `~\`) {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			p = filepath.Join(home, p[2:])
		}
	}
	if !filepath.IsAbs(p) {
		return workspaceFileRef{}
	}
	abs := filepath.Clean(p)
	canonAbs := workspace.Canonical(abs)
	if workspace.IsSecretPath(canonAbs) || workspace.IsDataDirPath(a.dataDir, canonAbs) {
		return workspaceFileRef{}
	}
	if err := isSafeLocalPreviewPath(abs, nil); err != nil {
		return workspaceFileRef{}
	}
	kind := a.externalPathKindOf(abs)
	if kind == workspacePathMissing || (kind == workspacePathDir && line > 0) {
		return workspaceFileRef{}
	}
	disp := shortenHomePath(abs)
	if kind == workspacePathDir {
		disp += string(filepath.Separator)
	}
	return workspaceFileRef{
		absPath:  abs,
		relPath:  disp,
		line:     line,
		endLine:  endLine,
		isDir:    kind == workspacePathDir,
		external: true,
		ok:       true,
	}
}
