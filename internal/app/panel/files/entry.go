// entry.go 定义 files 原子业务包的控制器视图壳与对外公开入口。
package files

import (
	"github.com/egoist/mygo/ui"
	"plume/internal/app/state"
	"plume/internal/ui/tokens/theme"
)

type view struct {
	*state.App
}

func BuildFilesConfirmDialogs(a *state.App, c *ui.Context, p theme.Palette) {
	(&view{App: a}).buildFilesConfirmDialogs(c, p)
}

func BuildFilesPane(a *state.App, c *ui.Context, tab *state.PanelTab, p theme.Palette) {
	(&view{App: a}).buildFilesPane(c, tab, p)
}

func PreparePreviewFileTree(a *state.App, st *state.FilesPanelState, cwd string, extra []string, openPath string) {
	(&view{App: a}).preparePreviewFileTree(st, cwd, extra, openPath)
}

func BuildPreviewFileTree(a *state.App, c *ui.Context, keyPrefix string, st *state.FilesPanelState, openPath string, onPick func(path string), p theme.Palette) {
	(&view{App: a}).buildPreviewFileTree(c, keyPrefix, st, openPath, onPick, p)
}

func ClosePreviewTabsUnder(a *state.App, c *ui.Context, removed []string) {
	(&view{App: a}).closePreviewTabsUnder(c, removed)
}

func CommitFilesRename(a *state.App, c *ui.Context, st *state.FilesPanelState) {
	(&view{App: a}).commitFilesRename(c, st)
}

func ConfirmPermanentDeleteFiles(a *state.App, c *ui.Context) {
	(&view{App: a}).confirmPermanentDeleteFiles(c)
}

func CreateNewFileInFilesPanel(a *state.App, c *ui.Context, st *state.FilesPanelState) {
	(&view{App: a}).createNewFileInFilesPanel(c, st)
}

func DuplicateFilePaths(a *state.App, c *ui.Context, st *state.FilesPanelState, paths []string) {
	(&view{App: a}).duplicateFilePaths(c, st, paths)
}

func FinalizeFileTreeDrag(a *state.App, c *ui.Context, st *state.FilesPanelState, rows []FlatFileRow, frameRects map[string]ui.Rect, sample FileTreeDragSample) {
	(&view{App: a}).finalizeFileTreeDrag(c, st, rows, frameRects, sample)
}

func HandleFilesDropCopy(a *state.App, st *state.FilesPanelState, paths []string) bool {
	return (&view{App: a}).handleFilesDropCopy(st, paths)
}

func MoveOrCopyFilePaths(a *state.App, c *ui.Context, st *state.FilesPanelState, srcs []string, dstDir string, cut, overwrite bool) bool {
	return (&view{App: a}).moveOrCopyFilePaths(c, st, srcs, dstDir, cut, overwrite)
}

func OpenFilesPanel(a *state.App, c *ui.Context) {
	(&view{App: a}).openFilesPanel(c)
}

func OpenFilesPanelFor(a *state.App, c *ui.Context, cwd string, extra []string) {
	(&view{App: a}).openFilesPanelFor(c, cwd, extra)
}

func RebindFilesPanel(a *state.App, st *state.FilesPanelState, cwd string, extra []string, force bool) {
	(&view{App: a}).rebindFilesPanel(st, cwd, extra, force)
}

func RequestPermanentDeleteFiles(a *state.App, st *state.FilesPanelState, paths []string) {
	(&view{App: a}).requestPermanentDeleteFiles(st, paths)
}

func RunFilesSearch(a *state.App, st *state.FilesPanelState) {
	(&view{App: a}).runFilesSearch(st)
}

func StartFilesRename(a *state.App, c *ui.Context, st *state.FilesPanelState, target string) {
	(&view{App: a}).startFilesRename(c, st, target)
}
