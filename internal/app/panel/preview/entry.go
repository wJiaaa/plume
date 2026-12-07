// entry.go 定义 preview 原子业务包的控制器视图壳、最小 Host 契约与对外公开入口。
package preview

import (
	"errors"
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/core/workspace/filechanges"
	"plume/internal/ui/engines/markdown"
	"plume/internal/ui/tokens/theme"
)

// Host 定义文件预览与交付审核面板所需的最小跨大域回调契约。
type Host struct {
	BuildPreviewFileTree               func(keyPrefix string, st *state.FilesPanelState, openPath string, onPick func(path string), p theme.Palette)
	ConfigureDocumentMarkdownOptions   func(opts *markdown.Options, p theme.Palette, docDir string)
	NotifyPopoutWindows                func()
	OpenFilesPanel                     func()
	OpenURL                            func(rawURL, sessionID string, forceExternal bool) error
	PlumeEditorTheme                   func(p theme.Palette, bg s.Color) *editor.Theme
	PreparePreviewFileTree             func(st *state.FilesPanelState, cwd string, extra []string, openPath string)
	ReplyMarkdownTheme                 func(p theme.Palette) *markdown.Theme
	RequestDeliveryUndo                func(sessionID, cwd, turnKey, singlePath string, changeIDs []string)
	SyncCurrentSessionPanelPersistence func()
}

func (h *Host) orEmpty() *Host {
	if h == nil {
		return &Host{}
	}
	return h
}

type view struct {
	*state.App
	host *Host
}

// BuildPreviewPane 渲染文件预览标签页。
func BuildPreviewPane(a *state.App, h *Host, tab *state.PanelTab, p theme.Palette) {
	(&view{App: a, host: h.orEmpty()}).buildPreviewPane(tab, p)
}

// BuildReviewPane 渲染隐藏交付审核标签页。
func BuildReviewPane(a *state.App, h *Host, tab *state.PanelTab, p theme.Palette) {
	(&view{App: a, host: h.orEmpty()}).buildReviewPane(tab, p)
}

// OpenReviewPanel 打开或复用隐藏的交付审核标签页。
func OpenReviewPanel(a *state.App, h *Host, sessionID, cwd, turnKey, title, singleFile string, sum filechanges.Summary) {
	(&view{App: a, host: h.orEmpty()}).openReviewPanel(sessionID, cwd, turnKey, title, singleFile, sum)
}

// FocusPreviewPanel 聚焦最近打开的文件预览标签页（无预览标签时打开文件树面板）。
func FocusPreviewPanel(a *state.App, h *Host) {
	(&view{App: a, host: h.orEmpty()}).focusPreviewPanel()
}

// LoadFilePreview 触发指定预览状态的异步文件加载。
func LoadFilePreview(a *state.App, h *Host, st *state.PreviewPanelState) {
	(&view{App: a, host: h.orEmpty()}).loadFilePreview(st)
}

// OpenFilePreview 打开或复用指定路径的文件预览标签页。
func OpenFilePreview(a *state.App, h *Host, filePath string) {
	(&view{App: a, host: h.orEmpty()}).openFilePreview(filePath)
}

// OpenFilePreviewAtLine 打开或复用文件预览标签页并定位到指定行号。
func OpenFilePreviewAtLine(a *state.App, h *Host, filePath string, line int) {
	(&view{App: a, host: h.orEmpty()}).openFilePreviewAtLine(filePath, line)
}

// OpenMemoryDocumentPreview 打开或复用来自 MCP 的内存只读文档预览标签页（严禁落盘原路径或允许写入）。
func OpenMemoryDocumentPreview(a *state.App, h *Host, sessionID, docID, name string, data []byte) error {
	if a == nil {
		return errors.New("preview: nil app")
	}
	return (&view{App: a, host: h.orEmpty()}).openMemoryDocumentPreview(sessionID, docID, name, data)
}

// PreviewRelPath 计算文件相对于当前工作区的可读相对路径。
func PreviewRelPath(a *state.App, clean string) string {
	return (&view{App: a}).previewRelPath(clean)
}

// RefreshPreviewIfChanged 检测磁盘改动并在变化时无闪烁热刷新预览内容。
func RefreshPreviewIfChanged(a *state.App, h *Host, st *state.PreviewPanelState) {
	(&view{App: a, host: h.orEmpty()}).refreshPreviewIfChanged(st)
}

func (a *view) hasPluginDocumentViewer(st *state.PreviewPanelState) bool {
	if a == nil || a.RT == nil || a.RT.Plugins == nil || st == nil || strings.TrimSpace(st.Path) == "" {
		return false
	}
	return a.RT.Plugins.FindDocumentViewerContributor(stateplugins.DocumentViewerReq{FilePath: st.Path}) != nil
}

func (a *view) cleanupPluginDocumentViewer(tab *state.PanelTab, st *state.PreviewPanelState) {
	if st != nil {
		st.PluginDocViewerMounted = false
	}
	if a != nil && a.RT != nil && a.RT.Plugins != nil && tab != nil {
		a.RT.Plugins.CleanupDocumentViewer(fmt.Sprintf("tab-%d", tab.Id))
	}
}

func (a *view) tryBuildPluginDocumentViewer(tab *state.PanelTab, st *state.PreviewPanelState, p theme.Palette) bool {
	if a == nil || a.RT == nil || a.RT.Plugins == nil || tab == nil || st == nil || st.ShowSource || strings.TrimSpace(st.Path) == "" {
		return false
	}
	popout, windowID, sid, newWV := state.ResolvePanelWebViewTarget(a.App, tab, st.NewWebView)
	req := stateplugins.DocumentViewerReq{
		SessionID:     sid,
		ViewerID:      fmt.Sprintf("tab-%d", tab.Id),
		FilePath:      st.Path,
		Popout:        popout,
		WindowID:      windowID,
		NewWebView:    newWV,
		BuildFallback: func() {},
	}
	dv := a.RT.Plugins.FindDocumentViewerContributor(req)
	if dv == nil {
		return false
	}
	rendered := false
	ui.Column().Key(fmt.Sprintf("prev-plugin-doc-%d", tab.Id)).Style(
		s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Overflow(s.Clip),
	).Children(func() {
		rendered = dv.BuildDocumentViewer(p, req)
	})
	st.PluginDocViewerMounted = rendered
	return rendered
}
