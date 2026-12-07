// entry.go 定义 preview 原子业务包的控制器视图壳、最小 Host 契约与对外公开入口。
package preview

import (
	"errors"
	"fmt"
	"strings"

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
	BuildPreviewFileTree               func(c *ui.Context, keyPrefix string, st *state.FilesPanelState, openPath string, onPick func(path string), p theme.Palette)
	ConfigureDocumentMarkdownOptions   func(c *ui.Context, opts *markdown.Options, p theme.Palette, docDir, docText string)
	NotifyPopoutWindows                func()
	OpenFilesPanel                     func(c *ui.Context)
	OpenURL                            func(rawURL, sessionID string, forceExternal bool) error
	PlumeEditorTheme                   func(p theme.Palette, bg ui.Color) *editor.Theme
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

func BuildPreviewPane(a *state.App, h *Host, c *ui.Context, tab *state.PanelTab, p theme.Palette) {
	(&view{App: a, host: h.orEmpty()}).buildPreviewPane(c, tab, p)
}

func BuildReviewPane(a *state.App, h *Host, c *ui.Context, tab *state.PanelTab, p theme.Palette) {
	(&view{App: a, host: h.orEmpty()}).buildReviewPane(c, tab, p)
}

func OpenReviewPanel(a *state.App, h *Host, c *ui.Context, sessionID, cwd, turnKey, title, singleFile string, sum filechanges.Summary) {
	(&view{App: a, host: h.orEmpty()}).openReviewPanel(c, sessionID, cwd, turnKey, title, singleFile, sum)
}

func FocusPreviewPanel(a *state.App, h *Host, c *ui.Context) {
	(&view{App: a, host: h.orEmpty()}).focusPreviewPanel(c)
}

func LoadFilePreview(a *state.App, h *Host, st *state.PreviewPanelState) {
	(&view{App: a, host: h.orEmpty()}).loadFilePreview(st)
}

func OpenFilePreview(a *state.App, h *Host, c *ui.Context, filePath string) {
	(&view{App: a, host: h.orEmpty()}).openFilePreview(c, filePath)
}

func OpenFilePreviewAtLine(a *state.App, h *Host, c *ui.Context, filePath string, line int) {
	(&view{App: a, host: h.orEmpty()}).openFilePreviewAtLine(c, filePath, line)
}

// OpenMemoryDocumentPreview 打开或复用来自 MCP 的内存只读文档预览标签页（严禁落盘原路径或允许写入）。
func OpenMemoryDocumentPreview(a *state.App, h *Host, c *ui.Context, sessionID, docID, name string, data []byte) error {
	if a == nil {
		return errors.New("preview: nil app")
	}
	return (&view{App: a, host: h.orEmpty()}).openMemoryDocumentPreview(c, sessionID, docID, name, data)
}

func PreviewRelPath(a *state.App, clean string) string {
	return (&view{App: a}).previewRelPath(clean)
}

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

func (a *view) tryBuildPluginDocumentViewer(c *ui.Context, tab *state.PanelTab, st *state.PreviewPanelState, p theme.Palette) bool {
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
	ui.Column(c.Key(fmt.Sprintf("prev-plugin-doc-%d", tab.Id))).Grow(1).MinHeight(0).FillWidth().Clip().Children(func() {
		rendered = dv.BuildDocumentViewer(c, p, req)
	})
	st.PluginDocViewerMounted = rendered
	return rendered
}
