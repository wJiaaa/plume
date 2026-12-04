// entry.go 定义 preview 原子业务包的控制器视图壳与对外公开入口。
package preview

import (
	"github.com/egoist/mygo/ui"
	"plume/internal/app/state"
	"plume/internal/core/workspace/filechanges"
	"plume/internal/ui/tokens/theme"
)

type view struct {
	*state.App
}

func BuildPreviewPane(a *state.App, c *ui.Context, tab *state.PanelTab, p theme.Palette) {
	(&view{App: a}).buildPreviewPane(c, tab, p)
}

func BuildReviewPane(a *state.App, c *ui.Context, tab *state.PanelTab, p theme.Palette) {
	(&view{App: a}).buildReviewPane(c, tab, p)
}

func OpenReviewPanel(a *state.App, c *ui.Context, sessionID, cwd, turnKey, title, singleFile string, sum filechanges.Summary) {
	(&view{App: a}).openReviewPanel(c, sessionID, cwd, turnKey, title, singleFile, sum)
}

func FocusPreviewPanel(a *state.App, c *ui.Context) {
	(&view{App: a}).focusPreviewPanel(c)
}

func LoadFilePreview(a *state.App, st *state.PreviewPanelState) {
	(&view{App: a}).loadFilePreview(st)
}

func OpenFilePreview(a *state.App, c *ui.Context, filePath string) {
	(&view{App: a}).openFilePreview(c, filePath)
}

func OpenFilePreviewAtLine(a *state.App, c *ui.Context, filePath string, line int) {
	(&view{App: a}).openFilePreviewAtLine(c, filePath, line)
}

func PreviewRelPath(a *state.App, clean string) string {
	return (&view{App: a}).previewRelPath(clean)
}

func RefreshPreviewIfChanged(a *state.App, st *state.PreviewPanelState) {
	(&view{App: a}).refreshPreviewIfChanged(st)
}
