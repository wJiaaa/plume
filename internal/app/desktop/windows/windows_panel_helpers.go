// windows_panel_helpers.go 承载独立面板弹出窗的预览资源重置、浮层/对话框挂载、插件快捷键派发与焦点同步辅助。
package windows

import (
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

// resetPreviewPopoutState 在预览标签跨窗口弹出或收回时释放 PDF/Doc WebView 句柄并重置失败标志与瞬态交互状态。
func resetPreviewPopoutState(st *state.PreviewPanelState) {
	if st == nil {
		return
	}
	st.TreePopoverOpen = false
	if st.TreeState != nil {
		st.TreeState.TreeGen++
		st.TreeState.StopSearch()
	}
	st.ImgView.Dragging, st.ImgView.Gliding = false, false
	st.ImgView.LastViewW, st.ImgView.LastViewH = 0, 0
	if st.PdfWebView != nil && !st.PdfWebView.IsDestroyed() {
		st.PdfWebView.Destroy()
	}
	st.PdfWebView = nil
	st.PdfWebViewFailed = false
	if st.DocWebView != nil && !st.DocWebView.IsDestroyed() {
		st.DocWebView.Destroy()
	}
	st.DocWebView = nil
	st.DocWebViewFailed = false
	st.NewWebView = nil
}

// dispatchPanelWindowShortcuts 在独立面板弹出窗内派发已启用插件的全局快捷键（如弹出浏览器窗 ⌘T 新建标签页）。
func (a *view) dispatchPanelWindowShortcuts(c *ui.Context, pw *state.PanelPopoutWindow) {
	if a == nil || a.App == nil || c == nil || pw == nil || a.AgentRuntime.Plugins == nil {
		return
	}
	if pw.Tab != nil && pw.Tab.Kind == state.PanelSkinStudio && a.Bus.HasSkinStudioDialog != nil && a.Bus.HasSkinStudioDialog() {
		return
	}
	sid := pw.OwnerSessionID
	if sid == "" {
		sid = a.ActiveSessionID()
	}
	a.AgentRuntime.Plugins.HandleGlobalShortcut(c, sid)
}

// buildPanelWindowExtras 为独立面板弹出窗挂载换肤工坊模态框（经 Bus 回调零跨域 import）及插件面板关闭确认浮层。
func (a *view) buildPanelWindowExtras(c *ui.Context, pw *state.PanelPopoutWindow, p theme.Palette, m locales.Messages) {
	if a == nil || a.App == nil || c == nil || pw == nil {
		return
	}
	if pw.Tab != nil && pw.Tab.Kind == state.PanelSkinStudio && a.Bus.BuildSkinStudioDialogs != nil {
		a.Bus.BuildSkinStudioDialogs(c, p)
	}
	if a.AgentRuntime.Plugins != nil {
		a.AgentRuntime.Plugins.BuildPanelTabOverlays(c, p, m)
	}
}

// attachPopoutFocusRefresh 监听独立会话弹出窗获焦/失焦事件，同步原子聚焦态并触发主窗重绘。
func attachPopoutFocusRefresh(a *state.App, key any, win state.PopoutWindow) {
	if a == nil || win == nil {
		return
	}
	if win.IsFocused() {
		a.SetPopoutWindowFocused(key, true)
	}
	notify := func() {
		if a.Update != nil {
			a.Update(func() {})
		}
	}
	if bw, ok := win.(interface{ OnBlur(func()) func() }); ok {
		bw.OnBlur(func() {
			a.SetPopoutWindowFocused(key, false)
			if a.Update != nil {
				a.Update(func() { a.ShiftHeld = false })
			}
		})
	}
	if fw, ok := win.(interface{ OnFocus(func()) func() }); ok {
		fw.OnFocus(func() {
			a.SetPopoutWindowFocused(key, true)
			notify()
		})
	}
}

// attachPanelPopoutFocus 监听独立面板弹出窗获焦/失焦事件，同步原子聚焦态、触发预览热刷新并清理 ShiftHeld。
func attachPanelPopoutFocus(a *state.App, pw *state.PanelPopoutWindow, win state.PopoutWindow) {
	if a == nil || pw == nil || win == nil {
		return
	}
	if win.IsFocused() {
		a.SetPopoutWindowFocused(pw, true)
	}
	if fw, ok := win.(interface{ OnFocus(func()) func() }); ok {
		fw.OnFocus(func() {
			a.SetPopoutWindowFocused(pw, true)
			if a.Update == nil {
				return
			}
			a.Update(func() {
				if !pw.Closing && !pw.Docking && pw.Tab != nil && pw.Tab.Kind == state.PanelPreview && pw.Tab.Preview != nil && a.Bus.RefreshPreviewIfChanged != nil {
					a.Bus.RefreshPreviewIfChanged(pw.Tab.Preview)
				}
			})
		})
	}
	if bw, ok := win.(interface{ OnBlur(func()) func() }); ok {
		bw.OnBlur(func() {
			a.SetPopoutWindowFocused(pw, false)
			if a.Update != nil {
				a.Update(func() { a.ShiftHeld = false })
			}
		})
	}
}

// isSingletonPanelKindFor 判断面板类型是否为单实例（含内建单实例面板与插件 Multiple==false 非多实例面板）。
func (a *view) isSingletonPanelKindFor(kind state.PanelTabKind) bool {
	if isSingletonPanelKind(kind) {
		return true
	}
	if a == nil || a.App == nil || a.AgentRuntime.Plugins == nil || kind == "" {
		return false
	}
	for _, spec := range a.AgentRuntime.Plugins.PanelSpecs(locales.In("")) {
		if state.PanelTabKind(spec.Kind) == kind {
			return !spec.Multiple
		}
	}
	return false
}

// dedupeSingletonPanelTabs 在弹出面板停靠回主窗或草稿槽前，清理同 Kind 的旧重复单实例标签。
func (a *view) dedupeSingletonPanelTabs(tabs []*state.PanelTab, incoming *state.PanelTab) []*state.PanelTab {
	if incoming == nil || !a.isSingletonPanelKindFor(incoming.Kind) {
		return tabs
	}
	kept := tabs[:0]
	for _, existing := range tabs {
		if existing != nil && existing.Kind == incoming.Kind && existing.Id != incoming.Id {
			if a.Bus.CleanupPanelTab != nil {
				a.Bus.CleanupPanelTab(existing)
			}
			continue
		}
		kept = append(kept, existing)
	}
	return kept
}
