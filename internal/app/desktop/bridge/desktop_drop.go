// desktop_drop.go 按拖拽落点坐标分发外部文件拖放（终端按 shell 转义粘贴、文件树复制入目录、其余归入输入框附件）。
package bridge

import (
	"runtime"
	"strings"

	"github.com/egoist/mygo/ui"
	"plume/internal/app/state"
)

func rectContainsPoint(r ui.Rect, x, y float32) bool {
	return r.W > 0 && r.H > 0 && x >= r.X && x <= r.X+r.W && y >= r.Y && y <= r.Y+r.H
}

// resolveFileDropPane 按拖放落点命中检测可见子窗格与主舞台聊天窗格的 PaneRect，未命中时回落当前激活窗格。
func (a *view) resolveFileDropPane(x, y float32) *state.ChatPane {
	if child := a.ChildPaneAtPoint(x, y); child != nil {
		return child
	}
	if target := a.PaneAtPoint(x, y); target != nil {
		return target
	}
	return a.ActivePane()
}

func activeTabInSessionPanel(st *state.SessionPanelState) *state.PanelTab {
	if st == nil || len(st.Tabs) == 0 {
		return nil
	}
	for _, tab := range st.Tabs {
		if tab != nil && tab.Id == st.ActiveTabID {
			return tab
		}
	}
	return st.Tabs[len(st.Tabs)-1]
}

// activePanelAtPoint 返回命中坐标 (x, y) 的面板当前激活标签及其外框矩形（兼容单屏全局面板与双分屏各自面板）。
func (a *view) activePanelAtPoint(x, y float32) (*state.PanelTab, ui.Rect) {
	if a.Composer.Panes.IsSplit() && a.Panels.SessionPanels != nil {
		for _, vp := range a.VisiblePanes() {
			if vp == nil {
				continue
			}
			st := a.Panels.SessionPanels[vp.SessionID]
			if st == nil || !st.Open || !rectContainsPoint(st.PanelRect, x, y) {
				continue
			}
			if tab := activeTabInSessionPanel(st); tab != nil {
				return tab, st.PanelRect
			}
		}
	}
	if a.Panels.PanelOpen && rectContainsPoint(a.Panels.PanelRect, x, y) {
		return a.ActivePanelTab(), a.Panels.PanelRect
	}
	return nil, ui.Rect{}
}

func (a *view) dispatchAttachToPane(target *state.ChatPane, paths []string) {
	if target != nil && !target.IsChild() && !target.IsPopout() {
		a.Overlays.TargetPaneID = target.ID
		a.Overlays.TargetSessionID = target.SessionID
		if a.Composer.Panes.PaneByID(target.ID) != nil {
			a.Composer.Panes.SetActive(target.ID)
		}
	}
	if a.host.AttachFilePathsFor != nil {
		a.host.AttachFilePathsFor(target, paths)
		return
	}
	if a.host.AttachFilePaths != nil {
		a.host.AttachFilePaths(paths)
	}
}

// dispatchFileDrop 根据拖放落点把外部文件路由给命中的可写子窗格、面板（终端 / 文件树）或主舞台聊天窗格附件。
func (a *view) dispatchFileDrop(paths []string, x, y float32) {
	if len(paths) == 0 {
		return
	}
	// 设置页、灯箱或任意模态确认弹窗打开时统一不透传到下层面板。
	if a.hasModalBackdropOpen() {
		return
	}
	if child := a.ChildPaneAtPoint(x, y); child != nil {
		a.dispatchAttachToPane(child, paths)
		return
	}
	if tab, panelRect := a.activePanelAtPoint(x, y); tab != nil {
		switch tab.Kind {
		case state.PanelTerminal:
			if tab.Term != nil && !tab.Exited {
				quoted := ""
				if a.host.QuoteTerminalPaths != nil {
					quoted = a.host.QuoteTerminalPaths(tab, paths)
				} else {
					quoted = QuotePathsForShell(paths, runtime.GOOS == "windows")
				}
				if quoted != "" {
					tab.Term.Paste(quoted)
				}
				return
			}
		case state.PanelFiles:
			if tab.Files != nil && a.handleFilesPanelExternalDrop(tab.Files, paths) {
				return
			}
		case state.PanelTabKind("side-chat"), state.PanelTabKind("subagents"):
			// 落点位于子会话面板头部/边沿时路由给该面板内可写子窗格；只读子智能体或空态直接拦截，避免误挂主聊天。
			if child := a.ChildPaneWithinRect(panelRect); child != nil {
				a.dispatchAttachToPane(child, paths)
			}
			return
		}
	}
	a.dispatchAttachToPane(a.resolveFileDropPane(x, y), paths)
}

// handleFilesPanelExternalDrop 处理向文件树拖入外部文件：优先走自定义注入回调，否则默认安全复制到当前目录。
func (a *view) handleFilesPanelExternalDrop(st *state.FilesPanelState, paths []string) bool {
	if st == nil || st.RootPath == "" || len(paths) == 0 {
		return false
	}
	if a.Panels.FilesDropHandler != nil {
		return a.Panels.FilesDropHandler(st, paths)
	}
	return a.host.HandleFilesDropCopy != nil && a.host.HandleFilesDropCopy(st, paths)
}

// quotePathsForShell 按目标平台 shell 规则转义路径并以空格拼接（末尾保留空格不自动回车）。
func QuotePathsForShell(paths []string, isWindows bool) string {
	quoted := make([]string, 0, len(paths))
	for _, raw := range paths {
		p := strings.TrimSpace(raw)
		if p == "" {
			continue
		}
		if isWindows {
			// PowerShell 单引号字面量：内部单引号双写。
			quoted = append(quoted, "'"+strings.ReplaceAll(p, "'", "''")+"'")
		} else {
			// POSIX / zsh 单引号转义：内部单引号写作 '\''。
			if !strings.ContainsAny(p, " \t\n'\"\\$`!&*()[]{}|;<>?~#") {
				quoted = append(quoted, p)
			} else {
				quoted = append(quoted, "'"+strings.ReplaceAll(p, "'", `'\''`)+"'")
			}
		}
	}
	if len(quoted) == 0 {
		return ""
	}
	return strings.Join(quoted, " ") + " "
}
