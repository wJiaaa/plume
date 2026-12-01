package main

import (
	"fmt"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

	"plume/internal/locales"
)

// 右侧边面板（对齐旧 Plume 的 PanelArea.tsx）：
// 统一多类型标签页外壳，支持：
// - 开始页（start）：打开面板且尚无标签时展示所有可用面板入口
// - 终端（terminal）：默认在当前会话/项目的工作目录启动 shell
// - 项目文件（files）：基于 MyGo ui.TreeBase + mygo.WatchFiles 的工作区文件树
// - 文件预览（preview）：基于 MyGo ui/editor（只读代码高亮+查找）、ui/markdown、ui.Image
// - Git 面板（git）：基于 internal/gitutil + MyGo editor.DiffView（统一/分栏 Diff、暂存、提交）

// terminalFactory 创建终端实例，默认用 terminal.New，测试里可换成自定义 shell 或故障替身。
type terminalFactory func(opts terminal.Options) (*terminal.Terminal, error)

type panelTabKind string

const (
	panelStart    panelTabKind = "start"
	panelTerminal panelTabKind = "terminal"
	panelFiles    panelTabKind = "files"
	panelPreview  panelTabKind = "preview"
	panelGit      panelTabKind = "git"
)

// panelCatalogEntry 描述会在开始页与「+」添加面板菜单中列出的面板入口。
type panelCatalogEntry struct {
	kind         panelTabKind
	title        string
	description  string
	icon         *ui.SVG
	shortcutKeys []string
	shortcutHint string
	tailKey      ui.Key
	multiple     bool
}

// listedPanelCatalog 返回开始页与「+」菜单中列出的面板定义，顺序与文案对齐旧 Plume。
func listedPanelCatalog(m locales.Messages) []panelCatalogEntry {
	mac := runtime.GOOS == "darwin"
	gitKeys := []string{"Ctrl", "Shift", "G"}
	gitHint := "Ctrl+Shift+G"
	filesKeys := []string{"Ctrl", "P"}
	filesHint := "Ctrl+P"
	termKeys := []string{"Ctrl", "`"}
	termHint := "Ctrl+`"
	if mac {
		gitKeys = []string{"⌘", "⇧", "G"}
		gitHint = "⌘ ⇧ G"
		filesKeys = []string{"⌘", "P"}
		filesHint = "⌘ P"
		termKeys = []string{"⌃", "`"}
		termHint = "⌃ `"
	}
	return []panelCatalogEntry{
		{
			kind:         panelGit,
			title:        "Git",
			description:  m.PanelGitDesc(),
			icon:         iconGitBranch,
			shortcutKeys: gitKeys,
			shortcutHint: gitHint,
			tailKey:      ui.KeyG,
			multiple:     false,
		},
		{
			kind:         panelFiles,
			title:        m.MenuProjectFiles(),
			description:  m.PanelFilesDesc(),
			icon:         iconFolder,
			shortcutKeys: filesKeys,
			shortcutHint: filesHint,
			tailKey:      ui.KeyP,
			multiple:     false,
		},
		{
			kind:         panelTerminal,
			title:        m.PanelTerminalTitle(),
			description:  m.PanelTerminalDesc(),
			icon:         iconSquareTerminal,
			shortcutKeys: termKeys,
			shortcutHint: termHint,
			tailKey:      ui.KeyBackquote,
			multiple:     true,
		},
	}
}

// panelTab 是右侧边面板里的一个标签页。
type panelTab struct {
	id     int
	kind   panelTabKind
	handle ui.Handle

	// 开始页滚动状态
	startScroll ui.ScrollState

	// 终端标签字段
	number   int
	gen      int
	dir      string
	term     *terminal.Terminal
	title    string
	exited   bool
	exitCode int
	initErr  string

	// 非终端面板状态
	files   *filesPanelState
	preview *previewPanelState
	git     *gitPanelState
}

func (tab *panelTab) label() string {
	return tab.labelFor(locales.In(i18n.Locale()))
}

func (tab *panelTab) labelFor(m locales.Messages) string {
	switch tab.kind {
	case panelStart:
		return m.PanelStartTab()
	case panelFiles:
		return m.MenuProjectFiles()
	case panelPreview:
		if tab.preview != nil && tab.preview.path != "" {
			return filepath.Base(tab.preview.path)
		}
		return m.PanelPreviewTab()
	case panelGit:
		return "Git"
	default:
		return m.PanelTerminalTabTitle(tab.number)
	}
}

func (tab *panelTab) icon() *ui.SVG {
	switch tab.kind {
	case panelStart:
		return iconCompass
	case panelFiles:
		return iconFolder
	case panelPreview:
		if tab.preview != nil {
			switch tab.preview.mode {
			case previewImage:
				return iconImage
			case previewMarkdown:
				return iconFileText
			case previewCode:
				return iconFileCode
			}
		}
		return iconFile
	case panelGit:
		return iconGitBranch
	default:
		return iconSquareTerminal
	}
}

func (tab *panelTab) tooltip(m locales.Messages) string {
	switch tab.kind {
	case panelStart:
		return ""
	case panelFiles:
		if tab.files != nil {
			return shortenHomePath(tab.files.rootPath)
		}
		return m.MenuProjectFiles()
	case panelPreview:
		if tab.preview != nil {
			return shortenHomePath(tab.preview.path)
		}
		return ""
	case panelGit:
		if tab.git != nil && tab.git.cwd != "" {
			return shortenHomePath(tab.git.cwd)
		}
		return "Git"
	default:
		return strings.TrimSpace(tab.title)
	}
}

// plumeTerminalTheme 返回对齐 Plume 浅/深色板的终端主题，底色直接取 shell 与对话卡片一致，
// 16 色 ANSI 槽沿用旧 Plume look.ts，不随强调色偏移。
func plumeTerminalTheme(dark bool) *terminal.Theme {
	if dark {
		bg := ui.Hex("#191919")
		fg := ui.Hex("#eeeeee")
		return &terminal.Theme{
			Background: bg,
			Foreground: fg,
			Cursor:     fg,
			CursorText: bg,
			Selection:  ui.RGBA(255, 255, 255, 0.16),
			Palette: [16]ui.Color{
				ui.Hex("#3b3b3b"), ui.Hex("#f07171"), ui.Hex("#7fc98a"), ui.Hex("#e3c07b"),
				ui.Hex("#79b8ff"), ui.Hex("#c39ac9"), ui.Hex("#6fd2c8"), ui.Hex("#d6d6d6"),
				ui.Hex("#6b6b6b"), ui.Hex("#ff8f8f"), ui.Hex("#98e3a3"), ui.Hex("#f2d69a"),
				ui.Hex("#9ecbff"), ui.Hex("#d6b3db"), ui.Hex("#8fe4db"), ui.Hex("#ffffff"),
			},
		}
	}
	bg := ui.Hex("#ffffff")
	fg := ui.Hex("#262626")
	return &terminal.Theme{
		Background: bg,
		Foreground: fg,
		Cursor:     fg,
		CursorText: bg,
		Selection:  ui.RGBA(0, 0, 0, 0.12),
		Palette: [16]ui.Color{
			ui.Hex("#2c2c2c"), ui.Hex("#c8402f"), ui.Hex("#33803f"), ui.Hex("#9a6a00"),
			ui.Hex("#2b62c6"), ui.Hex("#8a45a5"), ui.Hex("#0f7d78"), ui.Hex("#5f5f5f"),
			ui.Hex("#8a8a8a"), ui.Hex("#d94f3d"), ui.Hex("#3d9950"), ui.Hex("#b07d0d"),
			ui.Hex("#3a76dd"), ui.Hex("#9d59b8"), ui.Hex("#12938d"), ui.Hex("#2c2c2c"),
		},
	}
}

var (
	plumeTerminalLightTheme = plumeTerminalTheme(false)
	plumeTerminalDarkTheme  = plumeTerminalTheme(true)
)

// panelWidthFor 给出当前窗口和侧栏宽度下面板实际显示的宽度与拖拽上下限；窗口变窄时只临时收窄，不改写偏好。
func (a *app) panelWidthFor(windowWidth, sidebarWidth float32) (width, minWidth, maxWidth float32) {
	preferred := normalizePanelWidth(a.prefs.PanelWidth)
	if windowWidth <= 0 {
		return preferred, panelMinWidth, preferred
	}
	workspaceW := max(float32(0), windowWidth-railWidth-cardInset)
	available := max(float32(0), workspaceW-sidebarWidth)
	if available <= 0 {
		return 0, 0, 0
	}
	if available >= contentMinWidth+panelMinWidth {
		maxWidth = available - contentMinWidth
		minWidth = panelMinWidth
		return min(max(preferred, minWidth), maxWidth), minWidth, maxWidth
	}
	// 窄窗下按一半上限收窄，保留对话与面板双方可见，窗口拉宽后恢复偏好宽度。
	maxWidth = min(panelMinWidth, available*0.5)
	minWidth = maxWidth
	return min(preferred, maxWidth), minWidth, maxWidth
}

func (a *app) finishPanelDrag() {
	a.panelResizer.finish(a.syncCurrentSessionPanelPersistence)
}

// buildPanelResizer 在对话区与右侧面板交界处放一条无可见外观的拖拽热区：悬停切左右调宽光标，拖动即时改宽，双击回默认。
func (a *app) buildPanelResizer(c *ui.Context, winW, sidebarW, panelW, minPanelW, maxPanelW, panelProgress, topInset float32) (width float32, active bool) {
	m := locales.In(c.Locale())
	return buildEdgeResizer(c, &a.panelResizer, edgeResizerSpec{
		key:          "panel-resizer",
		label:        m.PanelResizeLabel(),
		enabled:      a.panelOpen && panelProgress >= 0.99 && panelW >= 1 && maxPanelW > minPanelW,
		topInset:     topInset,
		curWidth:     panelW,
		minWidth:     minPanelW,
		maxWidth:     maxPanelW,
		defaultWidth: panelDefaultWidth,
		prefWidth:    &a.prefs.PanelWidth,
		invertDelta:  true,
		leftX:        func(w float32) float32 { return winW - cardInset - w - 4 },
		recompute: func() float32 {
			w, _, _ := a.panelWidthFor(winW, sidebarW)
			return w
		},
		onReset:  a.savePreferences,
		onCommit: a.syncCurrentSessionPanelPersistence,
	})
}

func (a *app) activePanelTab() *panelTab {
	for _, tab := range a.panelTabs {
		if tab.id == a.activePanelTabID {
			return tab
		}
	}
	if len(a.panelTabs) > 0 {
		a.activePanelTabID = a.panelTabs[0].id
		return a.panelTabs[0]
	}
	return nil
}

func (a *app) findPanelTabByKind(kind panelTabKind) *panelTab {
	for _, tab := range a.panelTabs {
		if tab.kind == kind {
			return tab
		}
	}
	return nil
}

func (a *app) panelFocusWithin(c *ui.Context) bool {
	if a.panelHandle.FocusWithin(c) {
		return true
	}
	if tab := a.activePanelTab(); tab != nil && tab.handle.Focused(c) {
		return true
	}
	return false
}

func (a *app) closePanelAddMenu() {
	a.panelAddMenuOpen = false
	a.panelAddMenuIdx = -1
}

func (a *app) newStartTab() *panelTab {
	a.nextPanelTabID++
	tab := &panelTab{
		id:   a.nextPanelTabID,
		kind: panelStart,
	}
	a.panelTabs = append(a.panelTabs, tab)
	a.activePanelTabID = tab.id
	return tab
}

// insertPanelTab 插入一个新建面板标签：若当前停在开始页（或只剩开始页），原地替换它，不并排留空开始页。
func (a *app) insertPanelTab(tab *panelTab) {
	if cur := a.activePanelTab(); cur != nil && cur.kind == panelStart {
		for i, existing := range a.panelTabs {
			if existing.id == cur.id {
				a.panelTabs[i] = tab
				a.activePanelTabID = tab.id
				return
			}
		}
	}
	if len(a.panelTabs) == 1 && a.panelTabs[0].kind == panelStart {
		a.panelTabs[0] = tab
		a.activePanelTabID = tab.id
		return
	}
	a.panelTabs = append(a.panelTabs, tab)
	a.activePanelTabID = tab.id
}

// dropActiveStartTab 在从开始页切换到已打开的单实例面板时顺手移除该开始页标签。
func (a *app) dropActiveStartTab() {
	cur := a.activePanelTab()
	if cur == nil || cur.kind != panelStart {
		return
	}
	for i, existing := range a.panelTabs {
		if existing.id == cur.id {
			a.panelTabs = append(a.panelTabs[:i], a.panelTabs[i+1:]...)
			return
		}
	}
}

func (a *app) openPanel(c *ui.Context) {
	a.panelOpen = true
	tab := a.activePanelTab()
	if tab == nil {
		tab = a.newStartTab()
	}
	a.syncCurrentSessionPanelPersistence()
	if c != nil {
		if tab != nil && tab.kind == panelTerminal && tab.term != nil {
			tab.handle.Focus(c)
		}
		c.Invalidate()
	}
}

func (a *app) closePanel(c *ui.Context) {
	a.closePanelAddMenu()
	if !a.panelOpen {
		return
	}
	wasFocused := false
	if c != nil {
		wasFocused = a.panelFocusWithin(c)
		if tab := a.activePanelTab(); tab != nil {
			tab.handle.CancelFocus(c)
		}
	}
	a.panelOpen = false
	a.syncCurrentSessionPanelPersistence()
	if c != nil {
		if wasFocused && !a.settingsOpen && !a.modelMenuOpen && !a.hasSessionDialog() && !a.hasProjectDialog() {
			a.inputHandle.Focus(c)
		}
		c.Invalidate()
	}
}

func (a *app) togglePanel(c *ui.Context) {
	if a.panelOpen {
		a.closePanel(c)
		return
	}
	a.openPanel(c)
}

func (a *app) newTerminalTab() *panelTab {
	a.nextPanelTabID++
	a.nextTerminalNum++
	tab := &panelTab{
		id:     a.nextPanelTabID,
		kind:   panelTerminal,
		number: a.nextTerminalNum,
	}
	a.insertPanelTab(tab)
	a.startTerminal(tab)
	return tab
}

func (a *app) addTerminalTab(c *ui.Context) {
	a.closePanelAddMenu()
	a.panelOpen = true
	tab := a.newTerminalTab()
	a.syncCurrentSessionPanelPersistence()
	if c != nil {
		if tab.term != nil {
			tab.handle.Focus(c)
		}
		c.Invalidate()
	}
}

// launchPanelKind 从开始页或「+」添加面板菜单打开指定类型的面板：
// 可多开面板新开一个标签；单实例面板已打开则切过去；当前停在开始页时原地替换它。
func (a *app) launchPanelKind(c *ui.Context, kind panelTabKind) {
	a.closePanelAddMenu()
	switch kind {
	case panelFiles:
		a.openFilesPanel(c)
	case panelGit:
		a.openGitPanel(c)
	case panelTerminal:
		a.addTerminalTab(c)
	}
}

// togglePanelKindShortcut 响应面板专属快捷键（⌃` / ⌘P / ⇧⌘G）：
// 面板区正打开且当前就在该面板时收起面板区，否则打开或切到对应面板（对齐旧 Plume app.tsx）。
func (a *app) togglePanelKindShortcut(c *ui.Context, kind panelTabKind) {
	a.closePanelAddMenu()
	if a.panelOpen {
		if cur := a.activePanelTab(); cur != nil && cur.kind == kind {
			a.closePanel(c)
			return
		}
	}
	switch kind {
	case panelFiles:
		a.openFilesPanel(c)
	case panelGit:
		a.openGitPanel(c)
	case panelTerminal:
		for i := len(a.panelTabs) - 1; i >= 0; i-- {
			if a.panelTabs[i].kind == panelTerminal {
				existing := a.panelTabs[i]
				a.dropActiveStartTab()
				a.panelOpen = true
				a.activePanelTabID = existing.id
				if c != nil {
					if existing.term != nil {
						existing.handle.Focus(c)
					}
					c.Invalidate()
				}
				return
			}
		}
		a.addTerminalTab(c)
	}
}

func (a *app) selectPanelTab(c *ui.Context, id int) {
	a.closePanelAddMenu()
	if a.activePanelTabID == id {
		if c != nil {
			if tab := a.activePanelTab(); tab != nil && tab.kind == panelTerminal && tab.term != nil {
				tab.handle.Focus(c)
			}
		}
		return
	}
	for _, tab := range a.panelTabs {
		if tab.id == id {
			a.activePanelTabID = id
			a.syncCurrentSessionPanelPersistence()
			if c != nil {
				if tab.kind == panelTerminal && tab.term != nil {
					tab.handle.Focus(c)
				}
				c.Invalidate()
			}
			return
		}
	}
}

func (a *app) closePanelTab(c *ui.Context, id int) {
	a.closePanelAddMenu()
	idx := -1
	for i, tab := range a.panelTabs {
		if tab.id == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		return
	}
	wasFocused := false
	if c != nil {
		wasFocused = a.panelFocusWithin(c)
	}
	tab := a.panelTabs[idx]
	if c != nil {
		tab.handle.CancelFocus(c)
	}
	a.cleanupPanelTab(tab)
	a.panelTabs = append(a.panelTabs[:idx], a.panelTabs[idx+1:]...)

	if len(a.panelTabs) == 0 {
		a.activePanelTabID = 0
		a.panelOpen = false
		a.syncCurrentSessionPanelPersistence()
		if c != nil {
			if wasFocused && !a.settingsOpen && !a.modelMenuOpen && !a.hasSessionDialog() && !a.hasProjectDialog() {
				a.inputHandle.Focus(c)
			}
			c.Invalidate()
		}
		return
	}
	if a.activePanelTabID == id {
		nextIdx := min(idx, len(a.panelTabs)-1)
		next := a.panelTabs[nextIdx]
		a.activePanelTabID = next.id
		if c != nil && a.panelOpen && next.kind == panelTerminal && next.term != nil {
			next.handle.Focus(c)
		}
	}
	a.syncCurrentSessionPanelPersistence()
	if c != nil {
		c.Invalidate()
	}
}

func (a *app) cleanupPanelTab(tab *panelTab) {
	if tab == nil {
		return
	}
	switch tab.kind {
	case panelTerminal:
		a.stopTerminal(tab)
	case panelFiles:
		if tab.files != nil {
			tab.files.stopWatchers()
		}
	}
}

func (a *app) restartTerminalTab(c *ui.Context, tab *panelTab) {
	a.stopTerminal(tab)
	a.startTerminal(tab)
	if tab.term != nil {
		tab.handle.Focus(c)
	}
	c.Invalidate()
}

// cleanShellCommand 去掉代码块里常见的交互提示符（如 `$ `）和纯注释行，整理为可直接在终端执行的命令。
func cleanShellCommand(raw string) string {
	lines := strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n")
	cleaned := make([]string, 0, len(lines))
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		if strings.HasPrefix(trimmed, "$ ") {
			trimmed = strings.TrimSpace(strings.TrimPrefix(trimmed, "$ "))
		}
		if trimmed != "" {
			cleaned = append(cleaned, trimmed)
		}
	}
	return strings.Join(cleaned, "\n")
}

// runCommandInTerminal 打开或复用当前终端标签并执行一段 shell 命令（借助 mygo terminal.Paste 自动处理括号粘贴）。
func (a *app) runCommandInTerminal(c *ui.Context, raw string) {
	cmd := cleanShellCommand(raw)
	if cmd == "" {
		return
	}
	a.closePanelAddMenu()
	a.panelOpen = true
	var tab *panelTab
	if cur := a.activePanelTab(); cur != nil && cur.kind == panelTerminal && !cur.exited && cur.term != nil {
		tab = cur
	} else {
		for _, t := range a.panelTabs {
			if t.kind == panelTerminal && !t.exited && t.term != nil {
				tab = t
				a.dropActiveStartTab()
				a.activePanelTabID = t.id
				break
			}
		}
	}
	if tab == nil {
		tab = a.newTerminalTab()
	}
	if tab == nil || tab.term == nil {
		a.pushToast(ui.Toast{Title: locales.PanelTerminalNotReadyToast(), Type: "error"})
		return
	}
	tab.term.Paste(cmd)
	tab.term.Send([]byte("\r"))
	tab.handle.Focus(c)
	c.Invalidate()
}

func (a *app) startTerminal(tab *panelTab) {
	tab.gen++
	gen := tab.gen
	tab.title = ""
	tab.exited = false
	tab.exitCode = 0
	tab.initErr = ""

	update := a.update
	factory := a.newTerminal
	if factory == nil {
		factory = terminal.New
	}
	dir := tab.dir
	if dir == "" {
		dir = a.currentSessionCWD()
		tab.dir = dir
	}
	term, err := factory(terminal.Options{
		Dir:              dir,
		Font:             terminal.Font{Size: 13, LineHeight: 1.2},
		Theme:            plumeTerminalLightTheme,
		DarkTheme:        plumeTerminalDarkTheme,
		Padding:          terminal.Padding{X: 10, Y: 8},
		PaddingColor:     terminal.PaddingExtend,
		ShellIntegration: true,
		NoExitMessage:    true,
		OnTitle: func(title string) {
			update(func() {
				if tab.gen != gen {
					return
				}
				tab.title = title
			})
		},
		OnExit: func(code int) {
			update(func() {
				if tab.gen != gen {
					return
				}
				tab.exited = true
				tab.exitCode = code
			})
		},
	})
	if err != nil {
		tab.initErr = err.Error()
		return
	}
	tab.term = term
}

func (a *app) stopTerminal(tab *panelTab) {
	tab.gen++
	if tab.term != nil {
		_ = tab.term.Close()
		tab.term = nil
	}
}

func (a *app) closeAllTerminals() {
	for _, tab := range a.panelTabs {
		a.cleanupPanelTab(tab)
	}
}

// syncOpenPanelsWorkspace 在项目或工作目录变化、或工具修改工作区后刷新已打开的文件树与 Git 标签。
func (a *app) syncOpenPanelsWorkspace(force bool) {
	cwd := a.currentSessionCWD()
	var extra []string
	if proj := a.currentProject(); proj != nil {
		extra = proj.ExtraFolders()
	}
	for _, tab := range a.panelTabs {
		switch tab.kind {
		case panelFiles:
			if tab.files != nil && cwd != "" {
				a.rebindFilesPanel(tab.files, cwd, extra, force)
			}
		case panelGit:
			if tab.git != nil && cwd != "" {
				if force || tab.git.cwd != cwd {
					tab.git.cwd = cwd
					a.refreshGitPanel(tab.git)
				}
			}
		}
	}
}

// buildPanelToggle 画钉在工作区右上角的单颗面板开关，开合时留在原处，图标右侧那格随开合淡入淡出。
func (a *app) buildPanelToggle(c *ui.Context, p palette, top, right float32) {
	m := locales.In(c.Locale())
	label := m.PanelToggleOpen()
	if a.panelOpen {
		label = m.PanelToggleClose()
	}
	splitPaneToggleButton(c, "panel-toggle", label, label, a.panelOpen, true, a.reduceMotion(c), p, func() {
		a.togglePanel(c)
	}).Absolute().Top(top).Right(right).ZIndex(30)
}

// buildPanelTopRow 画 macOS 顶行里右侧面板上方的那一段：左端 20px 竖向分隔线与下方卡片内 1px 分隔线
// 始终落在同一像素列；里面放标签条与快捷入口，空白处保留拖窗口。
func (a *app) buildPanelTopRow(c *ui.Context, p palette, panelW, panelProgress, rightPad float32) {
	innerW := max(float32(0), (panelW-1)*panelProgress)
	if innerW < 0.5 && !a.panelOpen {
		ui.Box(c.Key("panel-top-row")).Width(0).Shrink(0).FillHeight().Clip()
		return
	}
	topRow := ui.Row(c.Key("panel-top-row")).Width(1 + innerW).Shrink(0).FillHeight().AlignItems(ui.Stretch).Clip()
	fadeEnd := min(panelW-1, rightPad+48)
	var dividerAlpha float32
	if innerW > rightPad {
		if span := fadeEnd - rightPad; span > 0 {
			dividerAlpha = min(float32(1), (innerW-rightPad)/span)
		} else {
			dividerAlpha = 1
		}
	}
	if dividerAlpha > 0.005 {
		dividerColor := p.lineFloat.Alpha(dividerAlpha)
		topRow.DrawOver(func(painter *ui.Painter, r ui.Rect) {
			painter.Fill(ui.Rect{X: r.X, Y: r.Y + (r.H-20)/2, W: 1, H: 20}, dividerColor, 0)
		})
	}
	topRow.Children(func() {
		inner := ui.Row(c.Key("panel-top-inner")).Width(panelW).Shrink(0).FillHeight().AlignItems(ui.Center).
			Padding(0, rightPad, 0, 10).Gap(4).DragWindow()
		if panelProgress < 0.999 {
			inner.Opacity(panelProgress)
		}
		if !a.panelOpen {
			inner.IgnoreInput(true)
		}
		inner.Children(func() {
			a.buildPanelHeaderControls(c, p)
		})
	})
}

// buildPanelHeaderControls 画多类型面板标签条和「+」添加面板菜单按钮（对齐旧 Plume PanelArea.tsx）。
func (a *app) buildPanelHeaderControls(c *ui.Context, p palette) {
	m := locales.In(c.Locale())
	active := a.activePanelTab()
	activeID := 0
	if active != nil {
		activeID = active.id
	}
	ui.ScrollHorizontal(c.Key("panel-tabs-scroll")).Scrollbars(false).TrackScroll(&a.panelTabScroll).
		Role(ui.RoleTabList).Label(m.PanelTabListLabel()).
		Shrink(1).MinWidth(0).AlignItems(ui.Center).Gap(2).Children(func() {
		for _, tab := range a.panelTabs {
			a.buildPanelTabChip(c, tab, tab.id == activeID, p)
		}
	})

	iconButton(c, p, iconButtonSpec{
		key:        "panel-add-tab",
		icon:       iconPlus,
		label:      m.PanelAddLabel(),
		size:       24,
		iconSize:   13,
		radius:     p.rSM,
		active:     a.panelAddMenuOpen,
		shrinkZero: true,
		handle:     &a.panelAddBtnHandle,
		onClick: func() {
			next := !a.panelAddMenuOpen
			a.closeTransientPopovers()
			a.panelAddMenuOpen = next
			a.panelAddMenuIdx = -1
			if next {
				a.panelAddMenuHandle.Focus(c)
			}
		},
	})

	if active != nil && active.kind != panelStart {
		popID := active.id
		a.panelHeaderIconButton(c, "panel-popout-tab", m.PanelPopoutLabel(), m.PanelPopoutLabel(), iconExternalLink, p, func() {
			a.popoutPanelTab(c, popID)
		})
	}
}

func (a *app) panelHeaderIconButton(c *ui.Context, key, label, tip string, icon *ui.SVG, p palette, onClick func()) {
	iconButton(c, p, iconButtonSpec{
		key:        key,
		icon:       icon,
		label:      label,
		tooltip:    tip,
		size:       24,
		iconSize:   13,
		radius:     p.rSM,
		shrinkZero: true,
		onClick:    onClick,
	})
}

// buildPanelTabChip 对齐旧 Plume 的 ClosableTab：图标 + 名字 + 仅当前/悬停显露的关闭按钮。
func (a *app) buildPanelTabChip(c *ui.Context, tab *panelTab, current bool, p palette) {
	m := locales.In(c.Locale())
	label := tab.labelFor(m)
	chip := ui.Row(c.Key(fmt.Sprintf("panel-tab-%d", tab.id))).Height(26).Shrink(0).AlignItems(ui.Center).
		Padding(0, 3, 0, 8).Gap(2).Radius(p.rBtn)
	chipHovered := chip.Hovered()

	bg := ui.Transparent
	fg := p.inkFaint
	if current {
		bg = p.cardHover
		fg = p.ink
	} else if chipHovered {
		bg = p.cardHover.Alpha(0.6)
		fg = p.ink
	}
	chip.Background(bg).Transition(motion.HoverColors())

	tabID := tab.id
	chip.Children(func() {
		sel := ui.ButtonBase(c.Key(fmt.Sprintf("panel-tab-sel-%d", tabID))).FillHeight().AlignItems(ui.Center).
			Cursor(ui.CursorPointer).Role(ui.RoleTab).AccessSelected(current).Label(label)
		if tip := tab.tooltip(m); tip != "" {
			sel.Tooltip(tip)
		}
		sel.Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
				ui.Icon(c, tab.icon()).Size(13, 13).TextColor(fg)
				ui.Text(c, label).FontSize(12.5).FontWeight(500).TextColor(fg).MaxWidth(136).SingleLine()
			})
		})
		sel.OnClick(func() { a.selectPanelTab(c, tabID) })

		closeLabel := m.PanelCloseTabLabel(label)
		closeBtn := ui.ButtonBase(c.Key(fmt.Sprintf("panel-tab-close-%d", tabID))).Size(18, 18).Shrink(0).Radius(p.rSM).
			Center().Cursor(ui.CursorPointer).Label(closeLabel).Tooltip(closeLabel)
		closeHovered := closeBtn.Hovered()
		closeBg := ui.Transparent
		closeFg := p.inkMuted
		if closeHovered {
			closeBg = p.elevated
			closeFg = p.ink
		}
		opacity := float32(0)
		switch {
		case closeHovered:
			opacity = 1
		case current || chipHovered:
			opacity = 0.65
		}
		closeBtn.Background(closeBg).Opacity(opacity).Transition(motion.HoverColors())
		closeBtn.Children(func() {
			ui.Icon(c, iconClose).Size(11, 11).TextColor(closeFg)
		})
		closeBtn.OnClick(func() { a.closePanelTab(c, tabID) })
	})
}

// buildPanel 画合体圆角卡片右半边的侧边面板：外壳按动画进度裁宽度并画左侧 1px 分隔线，
// 里面保持目标定宽，使终端/编辑器在开合动画期间不触发反复重排；拖拽分界线时进一步冻结终端宽度，松手后一次性重排。
func (a *app) buildPanel(c *ui.Context, p palette, innerPanelW, panelProgress float32, inCardHeader bool, toggleRightPad float32) {
	width := max(float32(0), innerPanelW*panelProgress)
	if width < 0.5 && !a.panelOpen {
		a.panelLastBodyW = 0
		ui.Box(c.Key("panel-shell")).Width(0).Shrink(0).FillHeight().Clip().Bind(&a.panelHandle)
		return
	}
	bodyW := max(float32(0), innerPanelW-1)
	frozenTermW := float32(0)
	if a.panelResizer.dragging || a.sidebarResizer.dragging {
		frozenTermW = a.panelLastBodyW
	} else {
		a.panelLastBodyW = bodyW
	}
	ui.Row(c.Key("panel-shell")).Width(width).Shrink(0).FillHeight().AlignItems(ui.Stretch).
		Background(p.shell).BorderWidth(0, 0, 0, 1).BorderColor(p.lineFloat).Clip().Bind(&a.panelHandle).Children(func() {
		body := ui.Column(c.Key("panel-body")).Width(bodyW).Shrink(0).FillHeight().Background(p.shell)
		if panelProgress < 0.999 {
			body.Opacity(panelProgress)
		}
		if !a.panelOpen {
			body.IgnoreInput(true)
		}
		body.Children(func() {
			if inCardHeader {
				ui.Row(c.Key("panel-top-row")).Height(mainToolbarHeight).Shrink(0).FillWidth().AlignItems(ui.Center).
					Padding(0, toggleRightPad, 0, 10).Gap(4).BorderWidth(0, 0, 1, 0).BorderColor(p.lineFloat).Children(func() {
					a.buildPanelHeaderControls(c, p)
				})
			}
			a.buildPanelPane(c, p, frozenTermW)
		})
	})
}

func (a *app) buildPanelPane(c *ui.Context, p palette, frozenTermW float32) {
	tab := a.activePanelTab()
	if tab == nil {
		if !a.panelOpen {
			ui.Box(c.Key("panel-empty")).Grow(1).MinHeight(0).FillWidth()
			return
		}
		a.buildPanelStartPane(c, nil, p)
		return
	}
	a.buildSinglePanelTabContent(c, tab, p, frozenTermW)
}

func (a *app) buildSinglePanelTabContent(c *ui.Context, tab *panelTab, p palette, frozenTermW float32) {
	switch tab.kind {
	case panelStart:
		a.buildPanelStartPane(c, tab, p)
	case panelFiles:
		a.buildFilesPane(c, tab, p)
	case panelPreview:
		a.buildPreviewPane(c, tab, p)
	case panelGit:
		a.buildGitPane(c, tab, p)
	default:
		a.buildTerminalPane(c, tab, p, frozenTermW)
	}
}

// buildPanelStartPane 画对齐旧 Plume PanelStart 的开始页：
// 居中展示所有可用面板卡片，含主题浅底图标块、标题与说明、右侧键帽式快捷键；点击一项即在当前标签启动该面板。
func (a *app) buildPanelStartPane(c *ui.Context, tab *panelTab, p palette) {
	m := locales.In(c.Locale())
	entries := listedPanelCatalog(m)
	key := "panel-start-scroll"
	if tab != nil {
		key = fmt.Sprintf("panel-start-scroll-%d", tab.id)
	}
	scroll := ui.Scroll(c.Key(key)).Grow(1).MinHeight(0).FillWidth()
	if tab != nil {
		scroll.TrackScroll(&tab.startScroll)
	}
	viewportH := scroll.Bounds().H
	if viewportH <= 0 {
		_, winH := c.Size()
		if winH > mainToolbarHeight+cardInset*2 {
			viewportH = winH - mainToolbarHeight - cardInset*2
		}
	}
	scroll.Children(func() {
		// 用 MinHeight(viewportH) + 上下 Spacer 复刻 CSS my-auto：放得下时上下居中，溢出时贴顶往下滚。
		ui.Column(c).FillWidth().MinHeight(viewportH).AlignItems(ui.Center).Padding(32, 20).Children(func() {
			ui.Spacer(c)
			ui.Column(c.Key("panel-start-inner")).FillWidth().MaxWidth(400).AlignItems(ui.Center).Gap(14).Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
					ui.Icon(c, iconCompass).Size(14, 14).TextColor(p.inkFaint)
					ui.Text(c, m.PanelToggleOpen()).FontSize(13).TextColor(p.inkFaint).SingleLine()
				})
				ui.Column(c.Key("panel-start-card")).FillWidth().Radius(p.rCard).Border(1, p.line).Background(p.card).Clip().Children(func() {
					for i, item := range entries {
						entry := item
						row := ui.ButtonBase(c.Key("panel-start-item-"+string(entry.kind))).FillWidth().
							Padding(8, 12).Cursor(ui.CursorPointer).Label(entry.title)
						if entry.description != "" {
							row.Tooltip(entry.title + "\n" + entry.description)
						} else {
							row.Tooltip(entry.title)
						}
						if i > 0 {
							row.BorderWidth(1, 0, 0, 0).BorderColor(p.lineSoft)
						}
						bg := ui.Transparent
						if row.Pressed() {
							bg = p.elevated
						} else if row.Hovered() {
							bg = p.cardHover
						}
						row.Background(bg).Transition(motion.HoverColors())
						row.Children(func() {
							ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(12).Children(func() {
								ui.Box(c).Size(28, 28).Shrink(0).Radius(p.rBtn).Background(p.accentDim).Center().Children(func() {
									ui.Icon(c, entry.icon).Size(16, 16).TextColor(p.accent)
								})
								ui.Column(c).Grow(1).MinWidth(0).Gap(1).Children(func() {
									ui.Text(c, entry.title).FontSize(14).TextColor(p.ink).SingleLine()
									if entry.description != "" {
										ui.Text(c, entry.description).FontSize(12).TextColor(p.inkMuted).SingleLine()
									}
								})
								if len(entry.shortcutKeys) > 0 {
									ui.Row(c).Shrink(0).Gap(2).AlignItems(ui.Center).Children(func() {
										for _, k := range entry.shortcutKeys {
											ui.Box(c).MinWidth(20).Height(20).Padding(0, 4).Radius(p.rSM).
												BorderWidth(1, 1, 2, 1).BorderColor(p.line).Center().Children(func() {
												ui.Text(c, k).FontSize(12).TextColor(p.inkMuted).SingleLine()
											})
										}
									})
								}
							})
						})
						row.OnClick(func() { a.launchPanelKind(c, entry.kind) })
					}
				})
			})
			ui.Spacer(c)
		})
	})
}

// buildPanelAddMenu 画点击「+」后贴在其下方的添加面板菜单（对齐旧 Plume PanelAddMenu）：
// 展示图标、名称与右侧快捷键，已打开的单实例面板置灰不可重复添加；支持方向键/Home/End/Enter/Esc 与快捷键尾键直达。
func (a *app) buildPanelAddMenu(c *ui.Context, p palette) {
	if !a.panelAddMenuOpen {
		return
	}
	if !a.panelOpen {
		a.closePanelAddMenu()
		return
	}
	m := locales.In(c.Locale())
	entries := listedPanelCatalog(m)
	enabled := make([]bool, len(entries))
	enabledIdx := make([]int, 0, len(entries))
	for i, entry := range entries {
		ok := entry.multiple || a.findPanelTabByKind(entry.kind) == nil
		enabled[i] = ok
		if ok {
			enabledIdx = append(enabledIdx, i)
		}
	}
	if len(enabledIdx) == 0 {
		a.closePanelAddMenu()
		return
	}
	if a.panelAddMenuIdx >= len(entries) || (a.panelAddMenuIdx >= 0 && !enabled[a.panelAddMenuIdx]) {
		a.panelAddMenuIdx = -1
	}

	a.buildPopover(c, p, popoverSpec{
		key:          "panel-add-menu",
		anchorHandle: a.panelAddBtnHandle,
		placement:    popoverBottom,
		align:        popoverAlignStart,
		width:        popoverWidthDefault,
		maxHeight:    popoverMaxHeight,
		surface:      popoverSurfaceMenu,
		role:         ui.RoleMenu,
		label:        m.PanelAddMenuLabel(),
		handleEscape: true,
		onClose:      func() { a.closePanelAddMenu() },
		onCard: func(card ui.Element) {
			card.Focusable().FocusRing(false).Bind(&a.panelAddMenuHandle)
			hitEscape := card.OverlayShortcut(0, ui.KeyEscape)
			hitHome := card.OverlayShortcut(0, ui.KeyHome)
			hitEnd := card.OverlayShortcut(0, ui.KeyEnd)
			hitDown := card.OverlayShortcut(0, ui.KeyDown)
			hitUp := card.OverlayShortcut(0, ui.KeyUp)
			hitEnter := card.OverlayShortcut(0, ui.KeyEnter)
			hitSpace := card.OverlayShortcut(0, ui.KeySpace)
			hitConfirm := hitEnter || hitSpace
			var quickKind panelTabKind
			for i, entry := range entries {
				if enabled[i] && entry.tailKey != 0 && card.OverlayShortcut(0, entry.tailKey) {
					quickKind = entry.kind
				}
			}
			posInEnabled := func(idx int) int {
				for pos, entryIdx := range enabledIdx {
					if entryIdx == idx {
						return pos
					}
				}
				return -1
			}
			switch {
			case hitEscape:
				a.closePanelAddMenu()
				a.panelAddBtnHandle.Focus(c)
			case quickKind != "":
				a.launchPanelKind(c, quickKind)
			case hitConfirm && a.panelAddMenuIdx >= 0 && enabled[a.panelAddMenuIdx]:
				a.launchPanelKind(c, entries[a.panelAddMenuIdx].kind)
			case hitHome:
				a.panelAddMenuIdx = enabledIdx[0]
			case hitEnd:
				a.panelAddMenuIdx = enabledIdx[len(enabledIdx)-1]
			case hitDown:
				pos := posInEnabled(a.panelAddMenuIdx)
				a.panelAddMenuIdx = enabledIdx[(pos+1)%len(enabledIdx)]
			case hitUp:
				pos := posInEnabled(a.panelAddMenuIdx)
				if pos <= 0 {
					a.panelAddMenuIdx = enabledIdx[len(enabledIdx)-1]
				} else {
					a.panelAddMenuIdx = enabledIdx[pos-1]
				}
			}
		},
		body: func(_ ui.Element) {
			for i, item := range entries {
				entry := item
				isEnabled := enabled[i]
				popoverMenuItem(c, p, popoverMenuItemSpec{
					key:          "panel-add-item-" + string(entry.kind),
					icon:         entry.icon,
					title:        entry.title,
					tooltip:      entry.description,
					active:       a.panelAddMenuIdx == i,
					disabled:     !isEnabled,
					trailingText: entry.shortcutHint,
					onClick:      func() { a.launchPanelKind(c, entry.kind) },
				})
			}
		},
	})
}

func (a *app) buildTerminalPane(c *ui.Context, tab *panelTab, p palette, frozenW float32) {
	m := locales.In(c.Locale())
	if tab.initErr != "" {
		panelPlaceholder(c, p, placeholderSpec{
			key:       fmt.Sprintf("panel-err-%d", tab.id),
			icon:      iconSquareTerminal,
			title:     m.PanelTerminalStartFailed(),
			subtitle:  tab.initErr,
			padBottom: 20,
			actions: func() {
				a.panelActionButton(c, fmt.Sprintf("panel-retry-%d", tab.id), m.CommonRetry(), p, func() { a.restartTerminalTab(c, tab) })
			},
		})
		return
	}
	if tab.term == nil {
		return
	}
	ui.Column(c.Key(fmt.Sprintf("panel-pane-%d", tab.id))).Grow(1).MinHeight(0).FillWidth().Children(func() {
		// 拖拽面板或侧栏分界线期间固定终端视口宽度并由外层裁切，避免每帧触发 SIGWINCH 清空提示符闪烁，松手后一次性重排。
		ui.Row(c.Key(fmt.Sprintf("panel-term-clip-%d", tab.id))).Grow(1).MinHeight(0).FillWidth().AlignItems(ui.Stretch).Clip().Children(func() {
			termView := terminal.View(c.Key(fmt.Sprintf("panel-term-%d-%d", tab.id, tab.gen)), tab.term).
				FillHeight().Bind(&tab.handle)
			if frozenW > 0 {
				termView.Width(frozenW).Shrink(0)
			} else {
				termView.Grow(1).MinWidth(0)
			}
		})
		if tab.exited {
			ui.Row(c.Key(fmt.Sprintf("panel-exited-%d", tab.id))).Shrink(0).FillWidth().AlignItems(ui.Center).
				Padding(8, 12).Gap(10).BorderWidth(1, 0, 0, 0).BorderColor(p.lineSoft).Children(func() {
				ui.Text(c, m.PanelTerminalExited(tab.exitCode)).FontSize(12.5).TextColor(p.inkFaint).Grow(1).MinWidth(0)
				a.panelActionButton(c, fmt.Sprintf("panel-restart-%d", tab.id), m.PanelTerminalNew(), p, func() { a.restartTerminalTab(c, tab) })
			})
		}
	})
}

func (a *app) panelActionButton(c *ui.Context, key, label string, p palette, onClick func()) {
	actionButton(c, p, actionButtonSpec{
		key:     key,
		label:   label,
		tone:    actionToneCard,
		size:    actionSizeMD,
		onClick: onClick,
	})
}
