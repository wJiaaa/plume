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

// resolveFileDropPane 按拖放落点命中检测可见聊天窗格的 PaneRect，未命中时回落当前激活窗格。
func (a *view) resolveFileDropPane(x, y float32) *state.ChatPane {
	if target := a.PaneAtPoint(x, y); target != nil {
		return target
	}
	return a.ActivePane()
}

// dispatchFileDrop 根据拖放落点把外部文件路由给命中的面板（终端 / 文件树）或命中的聊天窗格附件。
func (a *view) dispatchFileDrop(paths []string, x, y float32) {
	if len(paths) == 0 {
		return
	}
	// 设置页、灯箱或任意模态确认弹窗打开时统一不透传到下层面板。
	if a.hasModalBackdropOpen() {
		return
	}
	if a.PanelOpen && rectContainsPoint(a.PanelRect, x, y) {
		if tab := a.ActivePanelTab(); tab != nil {
			switch tab.Kind {
			case state.PanelTerminal:
				if tab.Term != nil && !tab.Exited {
					if quoted := QuotePathsForShell(paths, runtime.GOOS == "windows"); quoted != "" {
						tab.Term.Paste(quoted)
					}
					return
				}
			case state.PanelFiles:
				if tab.Files != nil && a.handleFilesPanelExternalDrop(tab.Files, paths) {
					return
				}
			}
		}
	}
	if target := a.resolveFileDropPane(x, y); target != nil {
		a.TargetPaneID = target.ID
		a.TargetSessionID = target.SessionID
		if !target.IsChild() && a.Panes.PaneByID(target.ID) != nil {
			a.Panes.SetActive(target.ID)
		}
	}
	if a.Bus.AttachFilePaths != nil {
		a.Bus.AttachFilePaths(paths)
	}
}

// handleFilesPanelExternalDrop 处理向文件树拖入外部文件：优先走自定义注入回调，否则默认安全复制到当前目录。
func (a *view) handleFilesPanelExternalDrop(st *state.FilesPanelState, paths []string) bool {
	if st == nil || st.RootPath == "" || len(paths) == 0 {
		return false
	}
	if a.FilesDropHandler != nil {
		return a.FilesDropHandler(st, paths)
	}
	return a.Bus.HandleFilesDropCopy(st, paths)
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
