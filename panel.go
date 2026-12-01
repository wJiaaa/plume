package main

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"
)

// 右侧边面板（对齐旧 Plume 的 PanelArea.tsx）：
// 统一多类型标签页外壳，支持：
// - 终端（terminal）：默认在当前会话/项目的工作目录启动 shell
// - 项目文件（files）：基于 MyGo ui.TreeBase + mygo.WatchFiles 的工作区文件树
// - 文件预览（preview）：基于 MyGo ui/editor（只读代码高亮+查找）、ui/markdown、ui.Image
// - Git 面板（git）：基于 internal/gitutil + MyGo editor.DiffView（统一/分栏 Diff、暂存、提交）

// terminalFactory 创建终端实例，默认用 terminal.New，测试里可换成自定义 shell 或故障替身。
type terminalFactory func(opts terminal.Options) (*terminal.Terminal, error)

type panelTabKind string

const (
	panelTerminal panelTabKind = "terminal"
	panelFiles    panelTabKind = "files"
	panelPreview  panelTabKind = "preview"
	panelGit      panelTabKind = "git"
)

// panelTab 是右侧边面板里的一个标签页。
type panelTab struct {
	id     int
	kind   panelTabKind
	handle ui.Handle

	// 终端标签字段
	number   int
	gen      int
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
	switch tab.kind {
	case panelFiles:
		return "项目文件"
	case panelPreview:
		if tab.preview != nil && tab.preview.path != "" {
			return filepath.Base(tab.preview.path)
		}
		return "文件预览"
	case panelGit:
		return "Git"
	default:
		return fmt.Sprintf("终端 %d", tab.number)
	}
}

func (tab *panelTab) icon() *ui.SVG {
	switch tab.kind {
	case panelFiles:
		return iconFolderOpen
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

func (tab *panelTab) tooltip() string {
	switch tab.kind {
	case panelFiles:
		if tab.files != nil {
			return shortenHomePath(tab.files.rootPath)
		}
		return "项目文件"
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
	if !a.panelDragging && !a.panelDragDirty {
		return
	}
	dirty := a.panelDragDirty
	a.panelDragging = false
	a.panelDragDirty = false
	a.panelDragOvershoot = 0
	if dirty {
		a.savePreferences()
	}
}

// buildPanelResizer 在对话区与右侧面板交界处放一条无可见外观的拖拽热区：悬停切左右调宽光标，拖动即时改宽，双击回默认。
func (a *app) buildPanelResizer(c *ui.Context, winW, sidebarW, panelW, minPanelW, maxPanelW, panelProgress, topInset float32) (width float32, active bool) {
	if !a.panelOpen || panelProgress < 0.99 || panelW < 1 || maxPanelW <= minPanelW {
		a.finishPanelDrag()
		return panelW, false
	}
	handle := ui.Box(c.Key("panel-resizer")).Absolute().Top(topInset).Bottom(cardInset).Width(8).ZIndex(25).
		Cursor(ui.CursorResizeColumn).Role(ui.RoleSplitter).Label("调整面板宽度")
	hovered := handle.Hovered()
	doubleClicked := handle.DoubleClicked()
	dx, _, held := handle.Dragged()

	if doubleClicked {
		a.panelDragging = false
		a.panelDragDirty = false
		a.panelDragOvershoot = 0
		if a.prefs.PanelWidth != panelDefaultWidth {
			a.prefs.PanelWidth = panelDefaultWidth
			a.savePreferences()
		}
		panelW, _, _ = a.panelWidthFor(winW, sidebarW)
	} else if held {
		if !a.panelDragging {
			a.panelDragging = true
			a.panelDragOvershoot = 0
		}
		if dx != 0 {
			// 右侧面板向左拖（dx < 0）变宽，向右拖（dx > 0）变窄。
			want := panelW - dx + a.panelDragOvershoot
			clamped := min(max(want, minPanelW), maxPanelW)
			a.panelDragOvershoot = want - clamped
			if clamped != a.prefs.PanelWidth {
				a.prefs.PanelWidth = clamped
				a.panelDragDirty = true
			}
			panelW, _, _ = a.panelWidthFor(winW, sidebarW)
		}
	} else if a.panelDragging {
		a.finishPanelDrag()
	}

	handle.Left(winW - cardInset - panelW - 4)
	return panelW, held || hovered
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

func (a *app) openPanel(c *ui.Context) {
	a.panelOpen = true
	tab := a.activePanelTab()
	if tab == nil {
		tab = a.newTerminalTab()
	}
	if tab != nil && tab.kind == panelTerminal && tab.term != nil {
		tab.handle.Focus(c)
	}
	c.Invalidate()
}

func (a *app) closePanel(c *ui.Context) {
	if !a.panelOpen {
		return
	}
	wasFocused := a.panelFocusWithin(c)
	if tab := a.activePanelTab(); tab != nil {
		tab.handle.CancelFocus(c)
	}
	a.panelOpen = false
	if wasFocused && !a.settingsOpen && !a.modelMenuOpen && !a.hasSessionDialog() && !a.hasProjectDialog() {
		a.inputHandle.Focus(c)
	}
	c.Invalidate()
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
	a.panelTabs = append(a.panelTabs, tab)
	a.activePanelTabID = tab.id
	a.startTerminal(tab)
	return tab
}

func (a *app) addTerminalTab(c *ui.Context) {
	a.panelOpen = true
	tab := a.newTerminalTab()
	if tab.term != nil {
		tab.handle.Focus(c)
	}
	c.Invalidate()
}

func (a *app) selectPanelTab(c *ui.Context, id int) {
	if a.activePanelTabID == id {
		if tab := a.activePanelTab(); tab != nil && tab.kind == panelTerminal && tab.term != nil {
			tab.handle.Focus(c)
		}
		return
	}
	for _, tab := range a.panelTabs {
		if tab.id == id {
			a.activePanelTabID = id
			if tab.kind == panelTerminal && tab.term != nil {
				tab.handle.Focus(c)
			}
			c.Invalidate()
			return
		}
	}
}

func (a *app) closePanelTab(c *ui.Context, id int) {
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
	wasFocused := a.panelFocusWithin(c)
	tab := a.panelTabs[idx]
	tab.handle.CancelFocus(c)
	a.cleanupPanelTab(tab)
	a.panelTabs = append(a.panelTabs[:idx], a.panelTabs[idx+1:]...)

	if len(a.panelTabs) == 0 {
		a.activePanelTabID = 0
		a.panelOpen = false
		if wasFocused && !a.settingsOpen && !a.modelMenuOpen && !a.hasSessionDialog() && !a.hasProjectDialog() {
			a.inputHandle.Focus(c)
		}
		c.Invalidate()
		return
	}
	if a.activePanelTabID == id {
		nextIdx := min(idx, len(a.panelTabs)-1)
		next := a.panelTabs[nextIdx]
		a.activePanelTabID = next.id
		if a.panelOpen && next.kind == panelTerminal && next.term != nil {
			next.handle.Focus(c)
		}
	}
	c.Invalidate()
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
	a.panelOpen = true
	var tab *panelTab
	if cur := a.activePanelTab(); cur != nil && cur.kind == panelTerminal && !cur.exited && cur.term != nil {
		tab = cur
	} else {
		for _, t := range a.panelTabs {
			if t.kind == panelTerminal && !t.exited && t.term != nil {
				tab = t
				a.activePanelTabID = t.id
				break
			}
		}
	}
	if tab == nil {
		tab = a.newTerminalTab()
	}
	if tab == nil || tab.term == nil {
		a.pushToast(ui.Toast{Title: "终端未就绪，无法执行命令", Type: "error"})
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
	term, err := factory(terminal.Options{
		Dir:              a.currentSessionCWD(),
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
	label := "打开面板"
	if a.panelOpen {
		label = "收起面板"
	}
	tip := label + " (" + ctrlShortcutLabel("`") + ")"
	toggle := ui.ButtonBase(c.Key("panel-toggle")).Absolute().Top(top).Right(right).Size(28, 28).ZIndex(30).
		Radius(p.rBtn).Center().Cursor(ui.CursorPointer).Label(label).Tooltip(tip)
	background := ui.Transparent
	foreground := p.inkFaint
	if toggle.Hovered() {
		background = p.cardHover
		foreground = p.ink
	}
	toggle.Background(background).Transition(motion.HoverColors()).TextColor(foreground)
	fillTarget := float32(0)
	if a.panelOpen {
		fillTarget = 0.55
	}
	fillAlpha := toggle.AnimateTo("fill", fillTarget, ui.Animation{Duration: motion.DurationSmall, Ease: motion.EaseInOut})
	iconColor := foreground
	toggle.Draw(func(painter *ui.Painter, r ui.Rect) {
		iconWidth, iconHeight := float32(15), float32(12.5)
		iconX := r.X + (r.W-iconWidth)/2
		iconY := r.Y + (r.H-iconHeight)/2
		splitX := iconX + iconWidth - 5.4
		if fillAlpha > 0.01 {
			painter.Fill(ui.Rect{X: splitX + 0.6, Y: iconY + 0.8, W: 4.8, H: iconHeight - 1.6}, iconColor.Alpha(fillAlpha), 1.5)
		}
		painter.Stroke(ui.Rect{X: iconX, Y: iconY, W: iconWidth, H: iconHeight}, iconColor, 2.4, 1.4)
		painter.Line(splitX, iconY+0.7, splitX, iconY+iconHeight-0.7, 1.3, iconColor)
	})
	toggle.OnClick(func() { a.togglePanel(c) })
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

// buildPanelHeaderControls 画多类型面板标签条和新建终端/打开文件树/打开 Git 快捷入口。
func (a *app) buildPanelHeaderControls(c *ui.Context, p palette) {
	active := a.activePanelTab()
	activeID := 0
	if active != nil {
		activeID = active.id
	}
	ui.ScrollHorizontal(c.Key("panel-tabs-scroll")).Scrollbars(false).TrackScroll(&a.panelTabScroll).
		Role(ui.RoleTabList).Label("面板标签").
		Shrink(1).MinWidth(0).AlignItems(ui.Center).Gap(2).Children(func() {
		for _, tab := range a.panelTabs {
			a.buildPanelTabChip(c, tab, tab.id == activeID, p)
		}
	})

	a.panelHeaderIconButton(c, "panel-add-tab", "新建终端", "新建终端", iconPlus, p, func() {
		a.addTerminalTab(c)
	})
	a.panelHeaderIconButton(c, "panel-open-files", "打开项目文件", "项目文件 ("+shortcutLabel("P")+")", iconFolderOpen, p, func() {
		a.openFilesPanel(c)
	})
	a.panelHeaderIconButton(c, "panel-open-git", "打开 Git", "Git ("+shiftShortcutLabel("G")+")", iconGitBranch, p, func() {
		a.openGitPanel(c)
	})
}

func (a *app) panelHeaderIconButton(c *ui.Context, key, label, tip string, icon *ui.SVG, p palette, onClick func()) {
	btn := ui.ButtonBase(c.Key(key)).Size(24, 24).Shrink(0).Radius(p.rSM).Center().
		Cursor(ui.CursorPointer).Label(label).Tooltip(tip)
	bg := ui.Transparent
	fg := p.inkFaint
	if btn.Hovered() {
		bg = p.cardHover
		fg = p.ink
	}
	btn.Background(bg).Transition(motion.HoverColors()).TextColor(fg)
	btn.Children(func() {
		ui.Icon(c, icon).Size(13, 13).TextColor(fg)
	})
	btn.OnClick(onClick)
}

// buildPanelTabChip 对齐旧 Plume 的 ClosableTab：图标 + 名字 + 仅当前/悬停显露的关闭按钮。
func (a *app) buildPanelTabChip(c *ui.Context, tab *panelTab, current bool, p palette) {
	label := tab.label()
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
		if tip := tab.tooltip(); tip != "" {
			sel.Tooltip(tip)
		}
		sel.Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
				ui.Icon(c, tab.icon()).Size(13, 13).TextColor(fg)
				ui.Text(c, label).FontSize(12.5).FontWeight(500).TextColor(fg).MaxWidth(136).SingleLine()
			})
		})
		sel.OnClick(func() { a.selectPanelTab(c, tabID) })

		closeBtn := ui.ButtonBase(c.Key(fmt.Sprintf("panel-tab-close-%d", tabID))).Size(18, 18).Shrink(0).Radius(p.rSM).
			Center().Cursor(ui.CursorPointer).Label("关闭" + label).Tooltip("关闭" + label)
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
// 里面保持目标定宽，使终端/编辑器在开合动画期间不触发反复重排。
func (a *app) buildPanel(c *ui.Context, p palette, innerPanelW, panelProgress float32, inCardHeader bool, toggleRightPad float32) {
	width := max(float32(0), innerPanelW*panelProgress)
	if width < 0.5 && !a.panelOpen {
		ui.Box(c.Key("panel-shell")).Width(0).Shrink(0).FillHeight().Clip().Bind(&a.panelHandle)
		return
	}
	bodyW := max(float32(0), innerPanelW-1)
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
			a.buildPanelPane(c, p)
		})
	})
}

func (a *app) buildPanelPane(c *ui.Context, p palette) {
	tab := a.activePanelTab()
	if tab == nil {
		ui.Column(c.Key("panel-empty")).Grow(1).MinHeight(0).FillWidth().Center().Gap(10).Padding(0, 24, 20, 24).Children(func() {
			ui.Icon(c, iconSquareTerminal).Size(28, 28).TextColor(p.inkFaint)
			ui.Text(c, "这里没有打开的面板。").FontSize(13).TextColor(p.inkMuted)
			ui.Row(c).Gap(8).Children(func() {
				a.panelActionButton(c, "panel-empty-new", "新建终端", p, func() { a.addTerminalTab(c) })
				a.panelActionButton(c, "panel-empty-files", "项目文件", p, func() { a.openFilesPanel(c) })
				a.panelActionButton(c, "panel-empty-git", "Git", p, func() { a.openGitPanel(c) })
			})
		})
		return
	}
	switch tab.kind {
	case panelFiles:
		a.buildFilesPane(c, tab, p)
	case panelPreview:
		a.buildPreviewPane(c, tab, p)
	case panelGit:
		a.buildGitPane(c, tab, p)
	default:
		a.buildTerminalPane(c, tab, p)
	}
}

func (a *app) buildTerminalPane(c *ui.Context, tab *panelTab, p palette) {
	if tab.initErr != "" {
		ui.Column(c.Key(fmt.Sprintf("panel-err-%d", tab.id))).Grow(1).MinHeight(0).FillWidth().Center().Gap(10).Padding(0, 24, 20, 24).Children(func() {
			ui.Icon(c, iconSquareTerminal).Size(28, 28).TextColor(p.inkFaint)
			ui.Text(c, "终端无法启动").FontSize(14).FontWeight(500).TextColor(p.ink)
			ui.Text(c, tab.initErr).FontSize(12.5).TextColor(p.inkMuted).TextAlign(ui.Center)
			a.panelActionButton(c, fmt.Sprintf("panel-retry-%d", tab.id), "重试", p, func() { a.restartTerminalTab(c, tab) })
		})
		return
	}
	if tab.term == nil {
		return
	}
	ui.Column(c.Key(fmt.Sprintf("panel-pane-%d", tab.id))).Grow(1).MinHeight(0).FillWidth().Children(func() {
		terminal.View(c.Key(fmt.Sprintf("panel-term-%d-%d", tab.id, tab.gen)), tab.term).
			Grow(1).MinHeight(0).FillWidth().Bind(&tab.handle)
		if tab.exited {
			ui.Row(c.Key(fmt.Sprintf("panel-exited-%d", tab.id))).Shrink(0).FillWidth().AlignItems(ui.Center).
				Padding(8, 12).Gap(10).BorderWidth(1, 0, 0, 0).BorderColor(p.lineSoft).Children(func() {
				ui.Text(c, fmt.Sprintf("shell 已退出（代码 %d）。", tab.exitCode)).FontSize(12.5).TextColor(p.inkFaint).Grow(1).MinWidth(0)
				a.panelActionButton(c, fmt.Sprintf("panel-restart-%d", tab.id), "新建终端", p, func() { a.restartTerminalTab(c, tab) })
			})
		}
	})
}

func (a *app) panelActionButton(c *ui.Context, key, label string, p palette, onClick func()) {
	btn := ui.ButtonBase(c.Key(key)).Height(28).Padding(0, 12).Radius(p.rBtn).Center().
		Cursor(ui.CursorPointer).Border(1, p.lineFloat).Label(label)
	bg := p.card
	if btn.Hovered() {
		bg = p.cardHover
	}
	btn.Background(bg).Transition(motion.HoverColors())
	btn.Children(func() {
		ui.Text(c, label).FontSize(12.5).FontWeight(500).TextColor(p.ink).SingleLine()
	})
	btn.OnClick(onClick)
}
