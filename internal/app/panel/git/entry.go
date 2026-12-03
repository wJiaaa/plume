// entry.go 定义 git 原子业务包的控制器视图壳与对外公开入口。
package git

import (
	"github.com/egoist/mygo/ui"
	"plume/internal/app/state"
	"plume/internal/core/workspace/gitutil"
	"plume/internal/ui/tokens/theme"
)

type view struct {
	*state.App
}

func BuildGitPane(a *state.App, c *ui.Context, tab *state.PanelTab, p theme.Palette) {
	(&view{App: a}).buildGitPane(c, tab, p)
}

func GitSmallPillButton(a *state.App, c *ui.Context, key, label string, p theme.Palette, disabled bool, onClick func()) {
	(&view{App: a}).gitSmallPillButton(c, key, label, p, disabled, onClick)
}

func HasMainGitDialog(a *state.App) bool {
	return (&view{App: a}).hasMainGitDialog()
}

func OpenGitPanel(a *state.App, c *ui.Context) {
	(&view{App: a}).openGitPanel(c)
}

func OpenGitPanelFor(a *state.App, c *ui.Context, cwd string) {
	(&view{App: a}).openGitPanelFor(c, cwd)
}

func RefreshGitPanel(a *state.App, st *state.GitPanelState) {
	(&view{App: a}).refreshGitPanel(st)
}

func ToggleGitChangeFile(a *state.App, st *state.GitPanelState, ch gitutil.FileChange, staged bool) {
	(&view{App: a}).toggleGitChangeFile(st, ch, staged)
}
