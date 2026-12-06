// panel.go 定义右侧面板标签目录、元数据模型、终端配色主题与宽度拖拽控制。
// 右侧边面板（对齐旧 Plume 的 PanelArea.tsx）：
// 统一多类型标签页外壳，支持：
// - 开始页（start）：打开面板且尚无标签时展示所有可用面板入口
// - 终端（terminal）：默认在当前会话/项目的工作目录启动 shell
// - 项目文件（files）：基于 MyGo ui.TreeBase + mygo.WatchFiles 的工作区文件树
// - 文件预览（preview）：基于 MyGo ui/editor（只读代码高亮+查找）、ui/markdown、ui.Image
// - Git 面板（git）：基于 internal/core/workspace/gitutil + MyGo editor.DiffView（统一/分栏 Diff、暂存、提交）
package frame

import (
	"math"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/panel/files"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"

	"plume/internal/app/panel/git"
	"plume/internal/app/panel/preview"
	"plume/internal/app/panel/terminal"
	"plume/internal/app/state"
)

// panelCatalogEntry 描述会在开始页与「+」添加面板菜单中列出的面板入口。
type panelCatalogEntry struct {
	kind         state.PanelTabKind
	title        string
	description  string
	icon         *ui.SVG
	shortcutKeys []string
	shortcutHint string
	tailKey      ui.Key
	multiple     bool
	available    func(stateplugins.PanelAvailabilityContext) bool
}

func (e panelCatalogEntry) isAvailable(ctx stateplugins.PanelAvailabilityContext) bool {
	return e.available == nil || e.available(ctx)
}

// listedPanelCatalog 返回开始页与「+」菜单中列出的面板定义，顺序与文案对齐旧 Plume。
func listedPanelCatalog(m locales.Messages) []panelCatalogEntry {
	mac := runtime.GOOS == "darwin"
	gitKeys := []string{"Ctrl", "Shift", "R"}
	gitHint := "Ctrl+Shift+R"
	filesKeys := []string{"Ctrl", "P"}
	filesHint := "Ctrl+P"
	termKeys := []string{"Ctrl", "`"}
	termHint := "Ctrl+`"
	tasksKeys := []string{"Ctrl", "J"}
	tasksHint := "Ctrl+J"
	traceKeys := []string{"Ctrl", "L"}
	traceHint := "Ctrl+L"
	if mac {
		gitKeys = []string{"⌘", "⇧", "R"}
		gitHint = "⌘ ⇧ R"
		filesKeys = []string{"⌘", "P"}
		filesHint = "⌘ P"
		termKeys = []string{"⌃", "`"}
		termHint = "⌃ `"
		tasksKeys = []string{"⌘", "J"}
		tasksHint = "⌘ J"
		traceKeys = []string{"⌘", "L"}
		traceHint = "⌘ L"
	}
	return []panelCatalogEntry{
		{
			kind:         state.PanelGit,
			title:        "Git",
			description:  m.PanelGitDesc(),
			icon:         icons.GitBranch,
			shortcutKeys: gitKeys,
			shortcutHint: gitHint,
			tailKey:      ui.KeyR,
			multiple:     false,
			available:    func(ctx stateplugins.PanelAvailabilityContext) bool { return strings.TrimSpace(ctx.CWD) != "" },
		},
		{
			kind:         state.PanelFiles,
			title:        m.MenuProjectFiles(),
			description:  m.PanelFilesDesc(),
			icon:         icons.Folder,
			shortcutKeys: filesKeys,
			shortcutHint: filesHint,
			tailKey:      ui.KeyP,
			multiple:     false,
			available: func(ctx stateplugins.PanelAvailabilityContext) bool {
				return ctx.Session && strings.TrimSpace(ctx.CWD) != ""
			},
		},
		{
			kind:         state.PanelTerminal,
			title:        m.PanelTerminalTitle(),
			description:  m.PanelTerminalDesc(),
			icon:         icons.SquareTerminal,
			shortcutKeys: termKeys,
			shortcutHint: termHint,
			tailKey:      ui.KeyBackquote,
			multiple:     true,
		},
		{
			kind:         state.PanelTasks,
			title:        m.PanelTasksTitle(),
			description:  m.PanelTasksDesc(),
			icon:         icons.ListTodo,
			shortcutKeys: tasksKeys,
			shortcutHint: tasksHint,
			tailKey:      ui.KeyJ,
			multiple:     false,
			available:    func(ctx stateplugins.PanelAvailabilityContext) bool { return ctx.Session },
		},
		{
			kind:         state.PanelTrace,
			title:        m.PanelTraceTitle(),
			description:  m.PanelTraceDesc(),
			icon:         icons.History,
			shortcutKeys: traceKeys,
			shortcutHint: traceHint,
			tailKey:      ui.KeyL,
			multiple:     false,
			available:    func(ctx stateplugins.PanelAvailabilityContext) bool { return ctx.Session },
		},
		{
			kind:        state.PanelSkinStudio,
			title:       m.SkinStudioTitle(),
			description: m.SkinStudioDesc(),
			icon:        icons.Palette,
			multiple:    false,
		},
	}
}

func PanelTabLabel(tab *state.PanelTab) string {
	return PanelTabLabelFor(tab, locales.In(i18n.Locale()))
}

func PanelTabLabelFor(tab *state.PanelTab, m locales.Messages) string {
	switch tab.Kind {
	case state.PanelStart:
		return m.PanelStartTab()
	case state.PanelFiles:
		return m.MenuProjectFiles()
	case state.PanelPreview:
		if tab.Preview != nil && tab.Preview.Path != "" {
			return filepath.Base(tab.Preview.Path)
		}
		return m.PanelPreviewTab()
	case state.PanelGit:
		return "Git"
	case state.PanelSkinStudio:
		return m.SkinStudioTitle()
	case state.PanelReview:
		if tab.Review != nil && strings.TrimSpace(tab.Review.Title) != "" {
			return tab.Review.Title
		}
		return m.DeliveryReviewTab()
	case state.PanelPlan:
		if tab.Plan != nil && strings.TrimSpace(tab.Plan.Title) != "" {
			return tab.Plan.Title
		}
		return m.PlanPanelTab()
	case state.PanelTasks:
		return m.PanelTasksTitle()
	case state.PanelTrace:
		return m.PanelTraceTitle()
	case state.PanelTerminal, "":
		return terminal.TerminalTabDisplayLabel(tab, m)
	default:
		if title := strings.TrimSpace(tab.Title); title != "" {
			return title
		}
		return string(tab.Kind)
	}
}

func PanelTabIcon(tab *state.PanelTab) *ui.SVG {
	switch tab.Kind {
	case state.PanelStart:
		return icons.Compass
	case state.PanelFiles:
		return icons.Folder
	case state.PanelPreview:
		if tab.Preview != nil && tab.Preview.Path != "" {
			return icons.FileLookFor(filepath.Base(tab.Preview.Path), false, false).Icon
		}
		return icons.File
	case state.PanelGit:
		return icons.GitBranch
	case state.PanelSkinStudio:
		return icons.Palette
	case state.PanelReview:
		return icons.FileCode
	case state.PanelPlan:
		return icons.FileText
	case state.PanelTasks:
		return icons.ListTodo
	case state.PanelTrace:
		return icons.History
	case state.PanelTerminal, "":
		return icons.SquareTerminal
	default:
		if tab.Icon != nil {
			return tab.Icon
		}
		return icons.Puzzle
	}
}

func panelTabTooltip(tab *state.PanelTab, m locales.Messages) string {
	switch tab.Kind {
	case state.PanelStart:
		return ""
	case state.PanelFiles:
		if tab.Files != nil {
			return kit.ShortenHomePath(tab.Files.RootPath)
		}
		return m.MenuProjectFiles()
	case state.PanelPreview:
		if tab.Preview != nil {
			return kit.ShortenHomePath(tab.Preview.Path)
		}
		return ""
	case state.PanelGit:
		if tab.Git != nil && tab.Git.Cwd != "" {
			return kit.ShortenHomePath(tab.Git.Cwd)
		}
		return "Git"
	case state.PanelSkinStudio:
		return m.SkinStudioTitle()
	case state.PanelReview:
		if tab.Review != nil && strings.TrimSpace(tab.Review.Title) != "" {
			return tab.Review.Title
		}
		return m.DeliveryReviewTab()
	case state.PanelPlan:
		if tab.Plan != nil && strings.TrimSpace(tab.Plan.FilePath) != "" {
			return kit.ShortenHomePath(tab.Plan.FilePath)
		}
		if tab.Plan != nil && strings.TrimSpace(tab.Plan.Title) != "" {
			return tab.Plan.Title
		}
		return m.PlanPanelTab()
	default:
		return strings.TrimSpace(tab.Title)
	}
}

// panelWidthFor 给出当前窗口和侧栏宽度下面板实际显示的宽度与拖拽上下限；严格按会话独立记忆，
// 未拖过宽度时单屏默认占可用宽 40%，双分屏下默认占可用宽 30%（上限 420px）以给左右分屏留足拖动余量。
func (a *view) panelWidthFor(windowWidth, sidebarWidth float32) (width, minWidth, maxWidth float32) {
	splitActive := a.RT != nil && a.RT.Plugins != nil && a.RT.Plugins.ActiveStageLayout() != nil
	if windowWidth <= 0 {
		preferred := a.sessionPanelPreferredWidth(a.CurrentID, 0, splitActive)
		return preferred, kit.PanelMinWidth, preferred
	}
	workspaceW := max(float32(0), windowWidth-kit.RailWidth-kit.CardInset)
	available := max(float32(0), workspaceW-sidebarWidth)
	if available <= 0 {
		return 0, 0, 0
	}
	preferred := a.sessionPanelPreferredWidth(a.CurrentID, available, splitActive)
	contentMin, panelMin := kit.ContentMinWidth, kit.PanelMinWidth
	if splitActive {
		splitMin := splitPaneMinWidth*2 + 2
		if available >= splitMin+splitPanelMinWidth {
			contentMin, panelMin = splitMin, splitPanelMinWidth
		}
	}
	if available >= contentMin+panelMin {
		maxWidth = available - contentMin
		minWidth = panelMin
		return min(max(preferred, minWidth), maxWidth), minWidth, maxWidth
	}
	maxWidth = min(kit.PanelMinWidth, available*0.5)
	minWidth = maxWidth
	return min(preferred, maxWidth), minWidth, maxWidth
}

func (a *view) finishPanelDrag() {
	a.Panels.PanelResizer.Finish(a.host.SyncCurrentSessionPanelPersistence)
}

// buildPanelResizer 在对话区与右侧面板交界处放一条无可见外观的拖拽热区：悬停切左右调宽光标，
// 有会话时按当前会话独立改宽、双击回 40% 动态默认；空白页兼容沿用 Prefs.PanelWidth。
func (a *view) buildPanelResizer(c *ui.Context, winW, sidebarW, panelW, minPanelW, maxPanelW, panelProgress, topInset float32) (width float32, active bool) {
	m := locales.In(c.Locale())
	avail := max(float32(0), winW-kit.RailWidth-kit.CardInset-sidebarW)
	prefPtr := &a.Prefs.PanelWidth
	defW := kit.PanelDefaultWidth
	onCommit := a.SavePreferences
	onReset := func() {
		a.Prefs.PanelWidth = kit.PanelDefaultWidth
		a.SavePreferences()
	}
	if a.CurrentID != "" {
		st := a.ensureSessionPanelWidthSlot(a.CurrentID)
		prefPtr = &st.Width
		splitActive := a.RT != nil && a.RT.Plugins != nil && a.RT.Plugins.ActiveStageLayout() != nil
		defaultTarget := float32(math.Round(float64(avail * paneDefaultShare)))
		if splitActive {
			defaultTarget = min(kit.PanelDefaultWidth, float32(math.Round(float64(avail*splitPanelDefaultShare))))
		}
		defW = min(maxPanelW, max(minPanelW, defaultTarget))
		onCommit = a.host.SyncCurrentSessionPanelPersistence
		onReset = func() {
			st.Width = 0
			if a.host.SyncCurrentSessionPanelPersistence != nil {
				a.host.SyncCurrentSessionPanelPersistence()
			}
		}
	}
	return kit.BuildEdgeResizer(c, &a.Panels.PanelResizer, kit.EdgeResizerSpec{
		Key:          "panel-resizer",
		Label:        m.PanelResizeLabel(),
		Enabled:      a.Panels.PanelOpen && !a.Panels.PanelHeader.Maximized && panelProgress >= 0.99 && panelW >= 1 && maxPanelW > minPanelW,
		TopInset:     topInset,
		CurWidth:     panelW,
		MinWidth:     minPanelW,
		MaxWidth:     maxPanelW,
		DefaultWidth: defW,
		PrefWidth:    prefPtr,
		InvertDelta:  true,
		LeftX:        func(w float32) float32 { return winW - kit.CardInset - w - 4 },
		Recompute: func() float32 {
			w, _, _ := a.panelWidthFor(winW, sidebarW)
			return w
		},
		OnReset:  onReset,
		OnCommit: onCommit,
	})
}

func (a *view) panelFocusWithin(c *ui.Context) bool {
	if a.Panels.PanelHandle.FocusWithin(c) {
		return true
	}
	if tab := a.ActivePanelTab(); tab != nil && tab.Handle.Focused(c) {
		return true
	}
	return false
}

func (a *view) closeAllTerminals() {
	for _, tab := range a.Panels.PanelTabs {
		a.cleanupPanelTab(tab)
	}
}

// syncOpenPanelsWorkspace 在项目或工作目录变化、或工具修改工作区后刷新已打开的文件树与 Git 标签。
func (a *view) syncOpenPanelsWorkspace(force bool) {
	cwd := a.CurrentSessionCWD()
	var extra []string
	if proj := a.CurrentProject(); proj != nil {
		extra = proj.ExtraFolders()
	}
	syncTab := func(tab *state.PanelTab) {
		if tab == nil {
			return
		}
		switch tab.Kind {
		case state.PanelFiles:
			if tab.Files != nil && cwd != "" {
				files.RebindFilesPanel(a.App, a.host.Files, tab.Files, cwd, extra, force)
			}
		case state.PanelGit:
			if tab.Git != nil && cwd != "" {
				if force || tab.Git.Cwd != cwd {
					tab.Git.Cwd = cwd
					git.RefreshGitPanel(a.App, a.host.Git, tab.Git)
				}
			}
		case state.PanelPreview:
			if tab.Preview != nil {
				preview.RefreshPreviewIfChanged(a.App, a.host.Preview, tab.Preview)
			}
		}
	}
	for _, tab := range a.Panels.PanelTabs {
		syncTab(tab)
	}
	for _, pw := range a.Panels.PanelWindows {
		if pw != nil && pw.OwnerSessionID == a.CurrentID {
			syncTab(pw.Tab)
		}
	}
}
