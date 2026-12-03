// panel.go 定义右侧面板标签目录、元数据模型、终端配色主题与宽度拖拽控制。
package main

import (
	"path/filepath"
	"runtime"
	"strings"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/ui"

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
	panelStart      panelTabKind = "start"
	panelTerminal   panelTabKind = "terminal"
	panelFiles      panelTabKind = "files"
	panelPreview    panelTabKind = "preview"
	panelGit        panelTabKind = "git"
	panelSkinStudio panelTabKind = "skin-studio"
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
		{
			kind:        panelSkinStudio,
			title:       m.SkinStudioTitle(),
			description: m.SkinStudioDesc(),
			icon:        iconPalette,
			multiple:    false,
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
	number             int
	gen                int
	dir                string
	term               *terminal.Terminal
	title              string
	customTitle        string
	exited             bool
	exitCode           int
	initErr            string
	searchOpen         bool
	searchFocusPending bool
	searchQuery        string
	searchHandle       ui.Handle
	searchStatus       terminal.SearchStatus
	termDarkMix        float32
	termDarkMixSet     bool
	termThemeBg        ui.Color
	termThemeFg        ui.Color
	termFontFamily     string
	termFontSize       float32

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
	case panelSkinStudio:
		return m.SkinStudioTitle()
	default:
		return terminalTabDisplayLabel(tab, m)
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
	case panelSkinStudio:
		return iconPalette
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
	case panelSkinStudio:
		return m.SkinStudioTitle()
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

// mixTerminalTheme 按连续 darkMix∈[0,1] 对终端背景、前景、光标与 16 色 ANSI 槽做 Oklab 平滑插值，
// 避免主题明暗过渡期间终端区域提前硬切为深黑/纯白。
func mixTerminalTheme(darkMix float32) *terminal.Theme {
	if darkMix <= 0.002 {
		return plumeTerminalLightTheme
	}
	if darkMix >= 0.998 {
		return plumeTerminalDarkTheme
	}
	l, d := plumeTerminalLightTheme, plumeTerminalDarkTheme
	out := &terminal.Theme{
		Background: l.Background.MixOklab(d.Background, darkMix),
		Foreground: l.Foreground.MixOklab(d.Foreground, darkMix),
		Cursor:     l.Cursor.MixOklab(d.Cursor, darkMix),
		CursorText: l.CursorText.MixOklab(d.CursorText, darkMix),
		Selection:  l.Selection.MixOklab(d.Selection, darkMix),
	}
	for i := range out.Palette {
		out.Palette[i] = l.Palette[i].MixOklab(d.Palette[i], darkMix)
	}
	return out
}

// mixTerminalThemeFor 按 darkMix 插值 16 色 ANSI 槽，并将背景/前景同步为当前主界面 shell/ink（兼容自定义 4 色与皮肤）。
func mixTerminalThemeFor(bg, fg ui.Color, darkMix float32) *terminal.Theme {
	base := mixTerminalTheme(darkMix)
	out := *base
	if bg.A > 0 {
		out.Background = bg
		out.CursorText = bg
	}
	if fg.A > 0 {
		out.Foreground = fg
		out.Cursor = fg
		out.Selection = fg.Alpha(lerpFloat32(0.12, 0.16, darkMix))
	}
	return &out
}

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
	a.panelResizer.Finish(a.syncCurrentSessionPanelPersistence)
}

// buildPanelResizer 在对话区与右侧面板交界处放一条无可见外观的拖拽热区：悬停切左右调宽光标，拖动即时改宽，双击回默认。
func (a *app) buildPanelResizer(c *ui.Context, winW, sidebarW, panelW, minPanelW, maxPanelW, panelProgress, topInset float32) (width float32, active bool) {
	m := locales.In(c.Locale())
	return buildEdgeResizer(c, &a.panelResizer, edgeResizerSpec{
		key:          "panel-resizer",
		label:        m.PanelResizeLabel(),
		enabled:      a.panelOpen && !a.panelHeader.maximized && panelProgress >= 0.99 && panelW >= 1 && maxPanelW > minPanelW,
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
