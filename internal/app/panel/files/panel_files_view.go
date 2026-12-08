// panel_files_view.go 渲染文件树面板顶部工具栏、临时工作区与范围筛选副栏、新建输入条及树/搜索模式切换。
package files

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func collectFlatTreeRows(st *state.FilesPanelState, m locales.Messages, flattenSingleRoot bool) (rows []FlatFileRow, needLoad []*state.FileTreeNode) {
	if st == nil {
		return nil, nil
	}
	multiRoot := len(st.Roots) > 1
	var collect func(n *state.FileTreeNode, depth int, isRoot bool)
	collect = func(n *state.FileTreeNode, depth int, isRoot bool) {
		rows = append(rows, FlatFileRow{
			Key:    "node:" + n.Path,
			Kind:   FlatFileNode,
			Depth:  depth,
			IsRoot: isRoot,
			Node:   n,
		})
		if !n.IsDir || !n.Open {
			return
		}
		if !n.Loaded && !n.Loading {
			needLoad = append(needLoad, n)
		}
		if n.Loading && len(n.Children) == 0 {
			rows = append(rows, FlatFileRow{Key: "load:" + n.Path, Kind: flatFileLoading, Depth: depth, Text: m.CommonLoading()})
			return
		}
		if n.LoadErr != "" {
			rows = append(rows, FlatFileRow{Key: "err:" + n.Path, Kind: flatFileErr, Depth: depth, Text: n.LoadErr})
			return
		}
		for _, child := range n.Children {
			collect(child, depth+1, false)
		}
	}
	for _, root := range st.Roots {
		if !flattenSingleRoot || multiRoot {
			collect(root, 0, true)
			continue
		}
		if !root.Loaded && !root.Loading {
			needLoad = append(needLoad, root)
		}
		if root.Loading && len(root.Children) == 0 {
			rows = append(rows, FlatFileRow{Key: "load:" + root.Path, Kind: flatFileLoading, Depth: 0, Text: m.CommonLoading()})
			continue
		}
		if root.LoadErr != "" {
			rows = append(rows, FlatFileRow{Key: "err:" + root.Path, Kind: flatFileErr, Depth: 0, Text: root.LoadErr})
			continue
		}
		for _, child := range root.Children {
			collect(child, 0, false)
		}
	}
	return rows, needLoad
}

// buildFilesPane 渲染右侧「项目文件」树面板。
func (a *view) buildFilesPane(tab *state.PanelTab, p theme.Palette) {
	if tab == nil || tab.Files == nil {
		return
	}
	c := ui.Current()
	m := locales.In(c.Locale())
	st := tab.Files
	panelRev := a.Signals.Signal(kit.DomainPanel)
	querySig := ui.NewSignal(st.Query)

	if st.Query != st.PrevQuery {
		st.PrevQuery = st.Query
		a.runFilesSearch(st)
	}
	ui.Watch(panelRev.Get, func(_, _ uint64) {
		if st.Query != querySig.Peek() {
			querySig.Set(st.Query)
		}
		if st.Query != st.PrevQuery {
			st.PrevQuery = st.Query
			a.runFilesSearch(st)
		}
		if (len(st.Roots) == 0 || strings.TrimSpace(st.Query) != "") && st.DragActivePath != "" {
			ResetFilesDragState(st)
		}
	})

	ui.Show(func() bool {
		_ = panelRev.Get()
		return len(st.Roots) > 0
	}, func() {
		ui.Column().Key(fmt.Sprintf("files-pane-%d", tab.Id)).Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
			a.buildFilesToolbar(tab, st, querySig, p, m)
			a.buildFilesSubBars(tab, st, panelRev, p, m)

			ui.DynamicOn(func() bool {
				_ = panelRev.Get()
				return strings.TrimSpace(querySig.Get()) != ""
			}, func(inSearch bool) {
				if inSearch {
					a.buildFilesSearchResults(tab, st, panelRev, p)
					return
				}
				a.buildFilesTreeList(tab, st, panelRev, p, m)
			})
		})
	})
}

func (a *view) buildFilesToolbar(tab *state.PanelTab, st *state.FilesPanelState, querySig *ui.Signal[string], p theme.Palette, m locales.Messages) {
	ui.Row().Key(fmt.Sprintf("files-toolbar-%d", tab.Id)).Style(
		s.NoShrink(true), s.Width(s.Fill), s.Padding(8, 10), s.Gap(6),
		s.Align(s.Center), s.BorderWidth(0, 0, 1, 0), s.BorderColor(p.LineSoft),
	).Children(func() {
		kit.SearchInputBox(p, kit.SearchInputSpec{
			BoxKey:      fmt.Sprintf("files-search-box-%d", tab.Id),
			InputKey:    fmt.Sprintf("files-search-in-%d", tab.Id),
			ClearKey:    fmt.Sprintf("files-search-clr-%d", tab.Id),
			Query:       querySig,
			Ref:         &st.SearchInputHandle,
			Label:       m.FilesFilterLabel(),
			Placeholder: m.FilesFilterPlaceholder(),
			ClearLabel:  m.FilesFilterClear(),
			OnChange: func(v string) {
				st.Query = v
				st.PrevQuery = v
				a.runFilesSearch(st)
				a.Signals.Notify(kit.DomainPanel)
			},
		})
		kit.PanelHeaderIconButton(fmt.Sprintf("files-new-%d", tab.Id), m.FilesNewFileLabel(), m.FilesNewFileTooltip(), icons.FilePlus, p, func() {
			if st.CreatingFile && !st.CreatingDir {
				st.CreatingFile = false
				a.Signals.Notify(kit.DomainPanel)
				return
			}
			a.startFilesCreate(st, a.selectedFilesBaseDir(st), false)
		})
		kit.PanelHeaderIconButton(fmt.Sprintf("files-newdir-%d", tab.Id), m.FilesNewFolderLabel(), m.FilesNewFolderLabel(), icons.FolderPlus, p, func() {
			if st.CreatingFile && st.CreatingDir {
				st.CreatingFile = false
				st.CreatingDir = false
				a.Signals.Notify(kit.DomainPanel)
				return
			}
			a.startFilesCreate(st, a.selectedFilesBaseDir(st), true)
		})
		kit.PanelHeaderIconButton(fmt.Sprintf("files-refresh-%d", tab.Id), m.FilesRefreshLabel(), m.SettingsStorageRefresh(), icons.RefreshCw, p, func() {
			a.refreshFilesPanel(st)
		})
	})
}

func (a *view) buildFilesSubBars(tab *state.PanelTab, st *state.FilesPanelState, panelRev *ui.Signal[uint64], p theme.Palette, m locales.Messages) {
	// 无项目散聊的临时工作区操作条：提供访达直达与一键转为正式项目入口。
	ui.Show(func() bool {
		_ = panelRev.Get()
		return a.CurrentProject() == nil && a.IsChatWorkspacePath(st.RootPath)
	}, func() {
		rootDir := st.RootPath
		sid := a.CurrentID
		ui.Row().Key(fmt.Sprintf("files-chat-ws-bar-%d", tab.Id)).Style(
			s.NoShrink(true), s.Width(s.Fill), s.Padding(6, 10), s.Gap(6),
			s.Align(s.Center), s.Background(p.Card), s.BorderWidth(0, 0, 1, 0), s.BorderColor(p.LineSoft),
		).Children(func() {
			ui.Icon(icons.FolderOpen).Style(s.Width(13), s.Height(13), s.TextColor(p.InkMuted), s.NoShrink(true))
			ui.Text("临时工作区").Tooltip(rootDir).Style(
				s.FontSize(11.5), s.FontWeight(theme.WeightMedium), s.TextColor(p.InkMuted),
				s.SingleLine(true), s.Grow(1), s.MinWidth(0),
			)
			kit.MiniActionButton(fmt.Sprintf("files-chat-ws-reveal-%d", tab.Id), icons.ExternalLink, m.SettingsRevealInFinder(), p, func() {
				mygo.Shell.ShowItemInFolder(rootDir)
			})
			if a.host.PromoteChatWorkspace != nil && sid != "" {
				kit.PanelActionButton(fmt.Sprintf("files-chat-ws-promote-%d", tab.Id), "转为项目", p, func() {
					a.host.PromoteChatWorkspace(sid, rootDir)
				})
			}
		})
	})

	// 范围搜索胶囊（选定了「在此文件夹中搜索」时显示，可一键清除恢复全工作区搜索）。
	ui.Show(func() bool {
		_ = panelRev.Get()
		return st.SearchScope != ""
	}, func() {
		ui.Row().Key(fmt.Sprintf("files-scope-bar-%d", tab.Id)).Style(
			s.NoShrink(true), s.Width(s.Fill), s.Padding(4, 10), s.Gap(6),
			s.Align(s.Center), s.Background(p.Card), s.BorderWidth(0, 0, 1, 0), s.BorderColor(p.LineSoft),
		).Children(func() {
			ui.Icon(icons.FolderOpen).Style(s.Width(12), s.Height(12), s.TextColor(p.InkFaint), s.NoShrink(true))
			ui.Text(func() string {
				_ = panelRev.Get()
				return m.FilesSearchScopePrefix(filepath.Base(st.SearchScope))
			}).Tooltip(func() string {
				_ = panelRev.Get()
				return st.SearchScope
			}).Style(s.FontSize(11.5), s.TextColor(p.InkMuted), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
			kit.MiniActionButton(fmt.Sprintf("files-scope-clr-%d", tab.Id), icons.Close, m.FilesFilterClear(), p, func() {
				st.SearchScope = ""
				if st.Query != "" {
					a.runFilesSearch(st)
				}
				a.Signals.Notify(kit.DomainPanel)
			})
		})
	})

	// 内联新建文件/文件夹输入条。
	ui.DynamicOn(func() uint8 {
		_ = panelRev.Get()
		if !st.CreatingFile {
			return 0
		}
		if st.CreatingDir {
			return 2
		}
		return 1
	}, func(mode uint8) {
		if mode == 0 {
			return
		}
		label, placeholder := m.FilesNewPathLabel(), m.FilesNewPathPlaceholder()
		if mode == 2 {
			label, placeholder = m.FilesNewFolderLabel(), m.FilesNewFolderPlaceholder()
		}
		draftSig := ui.NewSignal(st.NewFileDraft)
		ui.Row().Key(fmt.Sprintf("files-create-bar-%d", tab.Id)).Style(
			s.NoShrink(true), s.Width(s.Fill), s.Padding(6, 10), s.Gap(6),
			s.Align(s.Center), s.Background(p.Card), s.BorderWidth(0, 0, 1, 0), s.BorderColor(p.LineSoft),
		).Children(func() {
			box, _ := form.TextField(p, form.TextFieldSpec{
				InputKey:    fmt.Sprintf("files-create-in-%d", tab.Id),
				Value:       draftSig,
				Ref:         &st.NewFileInput,
				Label:       label,
				Placeholder: placeholder,
				Height:      26,
				FontSize:    12.5,
				AutoFocus:   true,
				OnChange:    func(v string) { st.NewFileDraft = v },
				OnTextKey: func(k ui.TextKey) bool {
					if k.Mods == 0 && k.Key == ui.KeyEnter {
						st.NewFileDraft = k.Text()
						a.createNewFileInFilesPanel(st)
						return true
					}
					if k.Mods == 0 && k.Key == ui.KeyEscape {
						st.CreatingFile = false
						st.CreatingDir = false
						a.Signals.Notify(kit.DomainPanel)
						return true
					}
					return false
				},
			})
			box.Style(s.Grow(1), s.MinWidth(0))
			kit.PanelActionButton(fmt.Sprintf("files-create-ok-%d", tab.Id), m.CommonCreate(), p, func() {
				a.createNewFileInFilesPanel(st)
			})
		})
	})
}
