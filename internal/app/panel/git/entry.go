// entry.go 定义 git 原子业务包的控制器视图壳与对外公开入口。
package git

import (
	"github.com/egoist/mygo/ui"
	"plume/internal/app/state"
	envview "plume/internal/app/state/environment"
	"plume/internal/core/workspace/gitutil"
	"plume/internal/ui/tokens/theme"
)

type view struct {
	*state.App
}

// BuildEnvCommitDialogOverlay 渲染环境卡片触发的 Git 提交说明弹窗浮层。
func BuildEnvCommitDialogOverlay(a *state.App, c *ui.Context, p theme.Palette) {
	(&view{App: a}).buildEnvCommitDialogOverlay(c, p)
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

// OpenEnvCommitDialog 为指定工作区打开环境卡片的 Git 提交弹窗。
func OpenEnvCommitDialog(a *state.App, cwd string) {
	(&view{App: a}).openEnvCommitDialog(cwd)
}

// PopulateEnvironmentGitHost 填充环境卡片 Git 区域的仓库状态、分支与快捷操作宿主回调。
func PopulateEnvironmentGitHost(a *state.App, host *envview.Host, cwd string) {
	(&view{App: a}).populateEnvironmentGitHost(host, cwd)
}

// RunEnvGitQuickAction 执行环境卡片中的单步 Git 快捷动作（提交/拉取/推送等）。
func RunEnvGitQuickAction(a *state.App, cwd string, action envview.GitActionKind) {
	(&view{App: a}).runEnvGitQuickAction(cwd, action)
}

// SyncAfterEnvOrPanelGitMutation 在环境卡片或 Git 面板完成写操作后同步双端仓库状态。
func SyncAfterEnvOrPanelGitMutation(a *state.App, cwd string) {
	(&view{App: a}).syncAfterEnvOrPanelGitMutation(cwd)
}

func RefreshGitPanel(a *state.App, st *state.GitPanelState) {
	(&view{App: a}).refreshGitPanel(st)
}

func ToggleGitChangeFile(a *state.App, st *state.GitPanelState, ch gitutil.FileChange, staged bool) {
	(&view{App: a}).toggleGitChangeFile(st, ch, staged)
}
