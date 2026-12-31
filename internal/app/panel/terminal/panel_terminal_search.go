// panel_terminal_search.go 负责终端查找快捷键与状态切换、OpenLink 异步路径跳转与前台进程标题解析。
package terminal

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/ui"

	"plume/internal/core/workspace"
	"plume/internal/core/workspace/project"
)

var idleShellNames = map[string]bool{
	"zsh": true, "bash": true, "sh": true, "fish": true, "dash": true,
	"tcsh": true, "csh": true, "pwsh": true, "powershell": true, "cmd": true, "cmd.exe": true,
	"login": true,
}

// ExtractTerminalProcessName 从终端 OSC 标题里识别当前运行中的前台程序名；若仍停在空闲 shell 或路径则返回 ""。
func ExtractTerminalProcessName(rawTitle string) string {
	t := strings.TrimSpace(rawTitle)
	if t == "" {
		return ""
	}
	// 常见 prompt 格式如 "user@host: ~/dir" 或纯目录 "~/Developer/plume" 视为空闲 shell。
	// 若是可执行二进制路径（如 "/usr/bin/vim"、"/opt/homebrew/bin/node"），提取末段程序名。
	if strings.Contains(t, "@") && strings.Contains(t, ":") {
		return ""
	}
	if strings.HasPrefix(t, "~") {
		return ""
	}
	// Windows 盘符标题：仅把带 .exe 的可执行文件路径当作前台程序（如 C:\Program Files\nodejs\node.exe），纯目录视为空闲 shell。
	if len(t) >= 2 && t[1] == ':' {
		lower := strings.ToLower(t)
		if !strings.HasSuffix(lower, ".exe") && !strings.Contains(lower, ".exe ") {
			return ""
		}
		if idx := strings.Index(lower, ".exe"); idx > 0 {
			t = t[:idx+4]
		}
		if sep := strings.LastIndexAny(t, `/\`); sep >= 0 {
			t = t[sep+1:]
		}
	}
	if strings.HasPrefix(t, "/") {
		if !strings.Contains(t, "/bin/") && !strings.Contains(t, "/sbin/") {
			return ""
		}
	} else if strings.ContainsAny(t, `/\`) {
		// 相对目录路径（如 opensource/plume、..source/plume）或带路径分隔符的 prompt 视为空闲 shell。
		firstTok := t
		if idx := strings.IndexAny(t, " \t—|"); idx > 0 {
			firstTok = strings.TrimSpace(t[:idx])
		}
		if strings.ContainsAny(firstTok, `/\`) && !strings.Contains(firstTok, "/bin/") && !strings.Contains(firstTok, "/sbin/") {
			return ""
		}
	}
	// 若形如 "node — ~/dir" 或 "python3 - foo"，取首段程序名。
	if idx := strings.IndexAny(t, " \t—|"); idx > 0 {
		t = strings.TrimSpace(t[:idx])
	}
	base := strings.ToLower(strings.TrimPrefix(filepath.Base(t), "-"))
	base = strings.TrimSuffix(base, ".exe")
	if base == "" || base == "." || base == ".." || idleShellNames[base] {
		return ""
	}
	if r := []rune(base); len(r) > 20 {
		return string(r[:20]) + "…"
	}
	return base
}

func extractTerminalProcessNameForDir(rawTitle, dir string) string {
	proc := ExtractTerminalProcessName(rawTitle)
	if proc == "" {
		return ""
	}
	// 常见 prompt（如 macOS zsh / starship）在空闲时直接把 OSC 标题设为当前工作目录短名（例如 "plume"），不应误判为前台进程。
	if d := strings.TrimSpace(dir); d != "" {
		if base := strings.ToLower(filepath.Base(filepath.Clean(d))); base != "" && strings.EqualFold(strings.TrimSpace(rawTitle), base) {
			return ""
		}
	}
	return proc
}

func (a *view) tabNeedsCloseConfirm(st *TabState) bool {
	if st == nil || st.Exited || st.Term == nil {
		return false
	}
	// 备用屏（vim/less/htop 等全屏 TUI）必然处于前台交互任务，即使未上报 OSC 133 也需要关闭确认。
	if st.Term.Viewport().Alt {
		return true
	}
	switch tabShellStatus(st).Phase {
	case terminal.ShellRunning:
		return true
	case terminal.ShellIdle:
		return false
	default:
		return extractTerminalProcessNameForDir(st.Title, st.Dir) != ""
	}
}

const maxSearchSeedRunes = 200

func seedSearchQueryFromSelection(st *TabState) {
	if st == nil || st.Term == nil {
		return
	}
	sel := strings.TrimSpace(st.Term.Selection().Text)
	if sel == "" || strings.ContainsAny(sel, "\r\n") || len([]rune(sel)) > maxSearchSeedRunes {
		return
	}
	st.setSearchQuery(sel)
	st.Term.Search(sel)
}

func (a *view) openTerminalSearch(st *TabState) {
	if st == nil || st.Term == nil {
		return
	}
	wasOpen := st.SearchOpen
	seedSearchQueryFromSelection(st)
	st.SearchOpen = true
	a.notifyPanel()
	a.notifyPopoutWindows()
	if wasOpen {
		st.SearchBar.Focus()
	}
}

func (a *view) closeTerminalSearch(st *TabState) {
	if st == nil {
		return
	}
	st.SearchOpen = false
	st.setSearchQuery("")
	if st.Term != nil {
		st.Term.EndSearch()
	}
	a.notifyPanel()
	if st.Term != nil {
		a.focusElementDeferred(st, &st.Handle)
	}
}

func (a *view) handleTerminalOnKey(st *TabState, mods ui.Modifiers, key ui.Key) bool {
	if st == nil || st.Term == nil {
		return false
	}
	runUI := func(fn func()) {
		if a.app.RT != nil && a.app.RT.HasDispatch() {
			a.app.RT.Dispatch(fn)
			return
		}
		fn()
	}
	// ⌃` 在主面板停靠终端聚焦时直接切回面板收起：MyGo 1.0 terminal.View 仅放行 ui.Super，
	// 若不在此拦截会被编码送入 PTY 并消费按键，导致窗口级 ⌃` 快捷键永远收不到。
	if mods == ui.Ctrl && key == ui.KeyBackquote && a.host.ToggleTerminalPanel != nil && !isPopoutOwner(st.Owner) {
		win := a.app.MainWindow()
		if (win != nil && win.CmdK.IsOpen()) || (a.host.HasBlockingNavModal != nil && a.host.HasBlockingNavModal(false, false)) {
			return false
		}
		if win != nil {
			win.CloseTransientPopovers()
		}
		a.host.ToggleTerminalPanel()
		return true
	}
	// macOS ⌘F、Windows/Linux Ctrl+Shift+F 打开终端查找条（同步刷新 Popout 独立终端窗并预填当前单行选区）。
	if (runtime.GOOS == "darwin" && mods == ui.Cmd && key == ui.KeyF) ||
		(runtime.GOOS != "darwin" && mods == (ui.Ctrl|ui.Shift) && key == ui.KeyF) {
		runUI(func() {
			a.openTerminalSearch(st)
		})
		return true
	}
	// Windows 保留 Ctrl+Alt+S / Ctrl+Alt+P / Ctrl+Alt+U 给应用快捷键，不落入终端 shell。
	return a.handleWindowsTerminalShortcuts(st, mods, key, runUI)
}

func (a *view) handleWindowsTerminalShortcuts(st *TabState, mods ui.Modifiers, key ui.Key, runUI func(func())) bool {
	if runtime.GOOS != "windows" || mods != (ui.Ctrl|ui.Alt) {
		return false
	}
	switch key {
	case ui.KeyS:
		if isPopoutOwner(st.Owner) {
			return false
		}
		runUI(func() {
			if a.host.HasBlockingNavModal != nil && a.host.HasBlockingNavModal(false, false) {
				return
			}
			if a.host.ToggleSidebarClean != nil {
				a.host.ToggleSidebarClean()
			}
		})
		return true
	case ui.KeyP:
		// 独立弹出终端副窗内不得误操主窗口浮层与预览面板。
		if isPopoutOwner(st.Owner) {
			return false
		}
		runUI(func() {
			if a.host.HasBlockingNavModal != nil && a.host.HasBlockingNavModal(false, false) {
				return
			}
			if mw := a.app.MainWindow(); mw != nil {
				mw.CloseTransientPopovers()
			}
			if a.host.FocusPreviewPanel != nil {
				a.host.FocusPreviewPanel()
			}
		})
		return true
	case ui.KeyU:
		runUI(func() {
			if a.host.HasBlockingNavModal != nil && a.host.HasBlockingNavModal(true, true) {
				return
			}
			a.app.OpenSettings("")
		})
		return true
	default:
		return false
	}
}

func (a *view) ownerSessionForTab(st *TabState) string {
	if st != nil {
		if sid := strings.TrimSpace(st.Owner.SessionID); sid != "" {
			return sid
		}
	}
	return a.app.PanelSessionID()
}

// allowTerminalFileLinks 在回调执行期动态判断当前终端是否允许识别与打开本地文件路径链接：
// 无会话且仍停留在默认家目录回退态时拒绝，待 AdoptDraft 绑定会话或 openInDir/OSC 7 离开家目录后自动生效。
func (a *view) allowTerminalFileLinks(st *TabState) bool {
	if st == nil {
		return false
	}
	if a.ownerSessionForTab(st) != "" {
		return true
	}
	if st.DirIsFallbackHome {
		return false
	}
	return strings.TrimSpace(st.Dir) != ""
}

// handleTerminalOpenLinkState 响应终端内 ⌘+点击（Win/Linux Ctrl+点击）URL 或文件路径：
// URL 遵循外链分流交系统浏览器；文件路径先在主线程做 O(1) 直达解析，仅在需要遍历目录树后缀匹配时切到后台可取消检索。
func (a *view) handleTerminalOpenLinkState(st *TabState, raw string) bool {
	link := strings.TrimSpace(raw)
	if link == "" {
		return false
	}
	ownerSID := a.ownerSessionForTab(st)
	lower := strings.ToLower(link)
	win := a.app.CurrentWindow()
	shiftHeld := win != nil && win.ShiftHeld
	if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") {
		var err error
		if a.host.OpenURL != nil {
			err = a.host.OpenURL(link, ownerSID, shiftHeld)
		} else {
			err = mygo.Shell.OpenExternal(link)
		}
		if err != nil {
			a.app.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
		}
		return true
	}
	if !a.allowTerminalFileLinks(st) {
		return false
	}
	resolved, line, roots, pathPart, directOK := a.resolveTerminalFileLinkDirect(st, link)
	if directOK {
		cancelLinkSearch(st)
		a.dispatchOpenResolvedTerminalFile(resolved, line, shiftHeld)
		return true
	}
	if len(roots) == 0 || pathPart == "" || filepath.IsAbs(pathPart) {
		return false
	}
	if a.app.RT != nil && a.app.RT.HasDispatch() {
		a.startAsyncTerminalLinkLookup(st, roots, pathPart, line, shiftHeld)
		return true
	}
	matched, ok := findUniqueSuffixMatchInRootsCtx(context.Background(), roots, pathPart)
	if !ok {
		return false
	}
	a.dispatchOpenResolvedTerminalFile(matched, line, shiftHeld)
	return true
}

func (a *view) dispatchOpenResolvedTerminalFile(resolved string, line int, shiftHeld bool) {
	if shiftHeld {
		a.app.OpenLocalPath(resolved)
		return
	}
	openPreview := func() {
		if a.host.OpenFilePreviewAtLine != nil {
			a.host.OpenFilePreviewAtLine(resolved, line)
		}
		if a.app.Host.FocusMainWindow != nil {
			a.app.Host.FocusMainWindow()
		}
	}
	if a.app.RT != nil && a.app.RT.HasDispatch() {
		a.app.RT.Dispatch(openPreview)
	} else {
		openPreview()
	}
}

func (a *view) startAsyncTerminalLinkLookup(st *TabState, roots []string, pathPart string, line int, shiftHeld bool) {
	cancelLinkSearch(st)
	parentCtx := context.Background()
	if a.app.RT != nil && a.app.RT.LifeCtx != nil {
		parentCtx = a.app.RT.LifeCtx
	}
	searchCtx, cancel := context.WithCancel(parentCtx)
	st.linkSearchCancel = cancel
	gen := st.linkSearchGen
	rootsCopy := slices.Clone(roots)
	dispatch := a.app.RT.Dispatch

	a.app.RT.Spawn(func() {
		matched, found := findUniqueSuffixMatchInRootsCtx(searchCtx, rootsCopy, pathPart)
		if !found || searchCtx.Err() != nil {
			cancel()
			return
		}
		dispatch(func() {
			defer cancel()
			if st.linkSearchGen != gen || searchCtx.Err() != nil {
				return
			}
			st.linkSearchCancel = nil
			if shiftHeld {
				a.app.OpenLocalPath(matched)
				return
			}
			if a.host.OpenFilePreviewAtLine != nil {
				a.host.OpenFilePreviewAtLine(matched, line)
			}
			if a.app.Host.FocusMainWindow != nil {
				a.app.Host.FocusMainWindow()
			}
		})
	})
}

func pathHasDotDotSegment(p string) bool {
	for _, seg := range strings.Split(strings.ReplaceAll(p, `\`, "/"), "/") {
		if seg == ".." {
			return true
		}
	}
	return false
}

func (a *view) resolveTerminalFileLinkDirect(st *TabState, raw string) (resolved string, line int, roots []string, pathPart string, ok bool) {
	ownerSID := a.ownerSessionForTab(st)
	clean := strings.Trim(raw, `"'()[]<>`)
	if clean == "" || pathHasDotDotSegment(clean) {
		return "", 0, nil, "", false
	}
	pathPart, line = SplitPathAndLine(clean)
	if pathPart == "" || pathHasDotDotSegment(pathPart) {
		return "", 0, nil, "", false
	}
	if strings.HasPrefix(pathPart, "~/") || strings.HasPrefix(pathPart, `~\`) {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			pathPart = filepath.Join(home, pathPart[2:])
		}
	}
	sessionCWD := ui.Untrack(func() string { return a.app.SessionCWD(ownerSID) })
	if st != nil && st.Dir != "" && (!st.DirIsFallbackHome || sessionCWD != "") {
		roots = append(roots, st.Dir)
	}
	if sessionCWD != "" {
		roots = append(roots, sessionCWD)
	}
	if proj := ui.Untrack(func() *project.Project { return a.app.ProjectForSession(ownerSID) }); proj != nil {
		roots = append(roots, proj.ExtraFolders()...)
	}
	if filepath.IsAbs(pathPart) {
		if workspace.IsSafeLocalPreviewPath(pathPart, roots) != nil {
			return "", 0, nil, "", false
		}
		if info, err := os.Stat(pathPart); err == nil && !info.IsDir() {
			return filepath.Clean(pathPart), line, nil, "", true
		}
		return "", 0, nil, "", false
	}
	for _, root := range roots {
		candidate := filepath.Join(root, filepath.FromSlash(pathPart))
		if !workspace.WithinOrIs(root, candidate) {
			continue
		}
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
			return filepath.Clean(candidate), line, nil, "", true
		}
	}
	return "", line, roots, pathPart, false
}

func (a *view) resolveTerminalFileLinkState(st *TabState, raw string) (string, int, bool) {
	resolved, line, roots, pathPart, ok := a.resolveTerminalFileLinkDirect(st, raw)
	if ok {
		return resolved, line, true
	}
	if len(roots) == 0 || pathPart == "" || filepath.IsAbs(pathPart) {
		return "", 0, false
	}
	if matched, found := findUniqueSuffixMatchInRoots(roots, pathPart); found {
		return matched, line, true
	}
	return "", 0, false
}

// SplitPathAndLine 拆解 "src/app.go:42"、"src/app.go:42:10" 或带尾冒号的 "src/app.go:42:10:" 路径与行号。
func SplitPathAndLine(raw string) (string, int) {
	trimmed := strings.TrimRight(raw, ":")
	if trimmed == "" {
		return raw, 0
	}
	// 兼容 Windows 盘符 C:\foo\bar.go:12：若仅在索引 1 处有盘符冒号则不拆。
	prefix := ""
	rest := trimmed
	if len(rest) >= 2 && rest[1] == ':' {
		prefix = rest[:2]
		rest = rest[2:]
	}
	parts := strings.Split(rest, ":")
	if len(parts) < 2 {
		return trimmed, 0
	}
	last := parts[len(parts)-1]
	prev := parts[len(parts)-2]
	if n, err := strconv.Atoi(last); err == nil && n > 0 {
		if len(parts) >= 3 {
			if ln, err2 := strconv.Atoi(prev); err2 == nil && ln > 0 {
				return prefix + strings.Join(parts[:len(parts)-2], ":"), ln
			}
		}
		return prefix + strings.Join(parts[:len(parts)-1], ":"), n
	}
	return trimmed, 0
}
