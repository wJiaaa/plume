// entry.go 定义 git 原子业务包的控制器视图壳、最小 Host 契约与对外公开入口。
package git

import (
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"plume/internal/app/state"
	envview "plume/internal/app/state/environment"
	"plume/internal/core/agent"
	"plume/internal/core/llm"
	"plume/internal/core/workspace/gitutil"
	"plume/internal/ui/tokens/theme"
)

// Host 定义 Git 面板与环境卡片提交弹窗所需的最小跨大域回调契约。
type Host struct {
	CreateAndSwitchGitBranch           func(cwd, target string)
	CreateTurnModel                    func(model state.ComposerModel) agent.Model
	LoadBranchesFor                    func(cwd string)
	NotifyPopoutWindows                func()
	OpenFilePreview                    func(c *ui.Context, filePath string)
	PlumeEditorTheme                   func(p theme.Palette, bg ui.Color) *editor.Theme
	RefreshGitStatusFor                func(cwd string, force bool)
	ResolveComposerModelPricing        func(model state.ComposerModel) *llm.ModelPricing
	SwitchGitBranch                    func(cwd, target string)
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

// BuildEnvCommitDialogOverlay 渲染环境卡片触发的 Git 提交说明弹窗浮层。
func BuildEnvCommitDialogOverlay(a *state.App, h *Host, c *ui.Context, p theme.Palette) {
	(&view{App: a, host: h.orEmpty()}).buildEnvCommitDialogOverlay(c, p)
}

func BuildGitPane(a *state.App, h *Host, c *ui.Context, tab *state.PanelTab, p theme.Palette) {
	(&view{App: a, host: h.orEmpty()}).buildGitPane(c, tab, p)
}

func GitSmallPillButton(a *state.App, c *ui.Context, key, label string, p theme.Palette, disabled bool, onClick func()) {
	(&view{App: a}).gitSmallPillButton(c, key, label, p, disabled, onClick)
}

func HasMainGitDialog(a *state.App) bool {
	return (&view{App: a}).hasMainGitDialog()
}

func OpenGitPanel(a *state.App, h *Host, c *ui.Context) {
	(&view{App: a, host: h.orEmpty()}).openGitPanel(c)
}

func OpenGitPanelFor(a *state.App, h *Host, c *ui.Context, cwd string) {
	(&view{App: a, host: h.orEmpty()}).openGitPanelFor(c, cwd)
}

// OpenEnvCommitDialog 为指定工作区打开环境卡片的 Git 提交弹窗。
func OpenEnvCommitDialog(a *state.App, h *Host, cwd string) {
	(&view{App: a, host: h.orEmpty()}).openEnvCommitDialog(cwd)
}

// PopulateEnvironmentGitHost 填充环境卡片 Git 区域的仓库状态、分支与快捷操作宿主回调。
func PopulateEnvironmentGitHost(a *state.App, h *Host, host *envview.Host, cwd string) {
	(&view{App: a, host: h.orEmpty()}).populateEnvironmentGitHost(host, cwd)
}

// RunEnvGitQuickAction 执行环境卡片中的单步 Git 快捷动作（提交/拉取/推送等）。
func RunEnvGitQuickAction(a *state.App, h *Host, cwd string, action envview.GitActionKind) {
	(&view{App: a, host: h.orEmpty()}).runEnvGitQuickAction(cwd, action)
}

// SyncAfterEnvOrPanelGitMutation 在环境卡片或 Git 面板完成写操作后同步双端仓库状态。
func SyncAfterEnvOrPanelGitMutation(a *state.App, h *Host, cwd string) {
	(&view{App: a, host: h.orEmpty()}).syncAfterEnvOrPanelGitMutation(cwd)
}

func RefreshGitPanel(a *state.App, h *Host, st *state.GitPanelState) {
	(&view{App: a, host: h.orEmpty()}).refreshGitPanel(st)
}

func ToggleGitChangeFile(a *state.App, h *Host, st *state.GitPanelState, ch gitutil.FileChange, staged bool) {
	(&view{App: a, host: h.orEmpty()}).toggleGitChangeFile(st, ch, staged)
}
