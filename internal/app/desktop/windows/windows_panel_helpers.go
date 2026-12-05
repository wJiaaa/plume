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

// attachPopoutFocusRefresh 监听弹出窗获焦/失焦事件并触发主窗重绘，让 HasAnyWindowFocused 失焦时立即感知。
func attachPopoutFocusRefresh(a *state.App, win state.PopoutWindow) {
	if a == nil || win == nil {
		return
	}
	notify := func() {
		if a.Update != nil {
			a.Update(func() {})
		}
	}
	if bw, ok := win.(interface{ OnBlur(func()) func() }); ok {
		bw.OnBlur(func() {
			if a.Update != nil {
				a.Update(func() { a.ShiftHeld = false })
			}
		})
	}
	if fw, ok := win.(interface{ OnFocus(func()) func() }); ok {
		fw.OnFocus(notify)
	}
}
