// entry.go 定义 git 原子业务包的控制器视图壳、最小 Host 契约、对外公开入口与 L1 错误映射。
package git

import (
	"context"
	"errors"
	"slices"

	"github.com/wJiaaa/plume/pkg/pluginapi"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"plume/internal/app/state"
	envview "plume/internal/app/state/environment"
	"plume/internal/app/state/kit/pane"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/agent"
	"plume/internal/core/llm"
	"plume/internal/core/workspace/gitutil"
	"plume/internal/infra/locales"
	"plume/internal/ui/molecules/diffstream"
	"plume/internal/ui/tokens/theme"
)

// Deps 定义 Git 面板与环境卡片提交弹窗向宿主申请的最小跨大域回调契约。
type Deps struct {
	AppendComposerPrompt        func(prompt string)
	CreateAndSwitchGitBranch    func(cwd, target string)
	CreateTurnModel             func(model pane.ComposerModel) agent.Model
	OpenGitTab                  func(init func(ref statewf.PanelTabRef, created bool) error) (statewf.PanelTabRef, bool)
	LoadBranchesFor             func(cwd string)
	OnPersistNeeded             func(tabID int)
	OpenFilePreview             func(filePath string)
	PanelBoundsWidth            func() float32
	PlumeEditorTheme            func(p theme.Palette, bg s.Color) *editor.Theme
	RefreshGitStatusFor         func(cwd string, force bool)
	ResolveComposerModelPricing func(model pane.ComposerModel) *llm.ModelPricing
	RunOneshotText              func(
		ctx context.Context,
		model pane.ComposerModel,
		sessionID, cwd, systemPrompt, userPrompt string,
	) (string, pluginapi.EngineTurnUsage, error)
	// SendDiffCommentsToAgent 将 Git 面板聚合的行内 Diff 评论投递给指定目标会话。
	// 该回调为宿主提供的通用会话投递契约，与 worktree 等内置插件解耦；
	// fromPopout 指示触发来源是否为独立弹出面板窗，未注入回调时面板回退到 AppendComposerPrompt。
	SendDiffCommentsToAgent func(sessionID, prompt string, fromPopout bool)
	SwitchGitBranch         func(cwd, target string)
	VisibleTabIDs           func() []int
}

// Host 嵌入 Deps 依赖契约，并按 tabID 自治持有 Git 面板私有运行态与 Diff 评论仓库。
type Host struct {
	Deps

	tabs         map[int]*TabState
	envCommit    *TabState
	diffDrafts   map[string]*diffCommentDraft
	diffComments *diffstream.CommentStore
}

// DiffCommentStore 返回当前 Host 按仓库 root 隔离的内存 Diff 评论仓库（惰性初始化，无包级全局共享态）。
func (h *Host) DiffCommentStore() *diffstream.CommentStore {
	if h == nil {
		return nil
	}
	if h.diffComments == nil {
		h.diffComments = diffstream.NewCommentStore()
	}
	return h.diffComments
}

func (h *Host) orEmpty() *Host {
	if h == nil {
		return &Host{}
	}
	return h
}

func (h *Host) tabState(tabID int) *TabState {
	if h == nil || tabID <= 0 || h.tabs == nil {
		return nil
	}
	return h.tabs[tabID]
}

func (h *Host) setTabState(tabID int, st *TabState) {
	if h == nil || tabID <= 0 {
		return
	}
	if st == nil {
		delete(h.tabs, tabID)
		return
	}
	if h.tabs == nil {
		h.tabs = map[int]*TabState{}
	}
	h.tabs[tabID] = st
}

func (h *Host) ensureTabState(ref statewf.PanelTabRef) *TabState {
	if h == nil || ref.ID <= 0 {
		return nil
	}
	if st := h.tabState(ref.ID); st != nil {
		if norm := ref.Owner.Normalized(); norm != (statewf.PanelOwnerKey{}) {
			st.Owner = norm
		}
		st.EnsureMaps()
		return st
	}
	st := &TabState{Owner: ref.Owner.Normalized()}
	st.EnsureMaps()
	h.setTabState(ref.ID, st)
	return st
}

func (h *Host) sortedTabIDs() []int {
	if h == nil || len(h.tabs) == 0 {
		return nil
	}
	ids := make([]int, 0, len(h.tabs))
	for id := range h.tabs {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return ids
}

type view struct {
	app  *state.App
	host *Host
}

func newView(a *state.App, h *Host) *view {
	return &view{app: a, host: h.orEmpty()}
}

func (a *view) closePanelAddMenu() {
	if a != nil && a.app != nil && a.app.Host.ClosePanelAddMenu != nil {
		a.app.Host.ClosePanelAddMenu()
	}
}

func (a *view) notifyPopoutWindows() {
	if a != nil {
		a.app.NotifyPopoutWindows()
	}
}

func (a *view) notifyPersistNeeded(tabID int) {
	if a != nil && a.host != nil && a.host.OnPersistNeeded != nil && tabID > 0 {
		a.host.OnPersistNeeded(tabID)
	}
}

// watchRev 构造先订阅修订信号再读取派生值的响应式闭包，消除面板各视图重复的修订订阅样板。
func watchRev[T any](sig ui.Reader[uint64], read func() T) func() T {
	return func() T {
		_ = sig.Get()
		return read()
	}
}

func (a *view) gitBusyReader(st *TabState) func() bool {
	return watchRev(a.app.PanelSignals().GitRev, func() bool {
		return st.Busy
	})
}

func (a *view) watchOverlayBool(read func() bool) func() bool {
	return func() bool {
		_ = a.app.PanelSignals().WatchPanelModal()
		return read()
	}
}

func (a *view) onOverlayAction(mutate func()) func() {
	return func() {
		mutate()
		a.app.PanelSignals().BumpPanelModal()
	}
}

func formatGitErr(err error) string {
	if err == nil {
		return ""
	}
	switch {
	case errors.Is(err, gitutil.ErrNotOnBranch):
		return locales.GitSyncNotOnBranch()
	case errors.Is(err, gitutil.ErrNoRemoteConfigured):
		return locales.GitSyncNoRemoteDetail()
	case errors.Is(err, gitutil.ErrMultipleRemotesNoUpstream):
		return locales.GitSyncManyRemotes()
	default:
		return err.Error()
	}
}

// BuildEnvCommitDialogOverlay 渲染环境卡片触发的 Git 提交说明弹窗浮层。
func BuildEnvCommitDialogOverlay(a *state.App, h *Host) {
	newView(a, h).buildEnvCommitDialogOverlay()
}

// BuildGitPane 渲染右侧面板 Git 标签页（含改动/历史/分支三视图与对应弹窗浮层）。
func BuildGitPane(a *state.App, h *Host, ref statewf.PanelTabRef) {
	newView(a, h).buildGitPane(ref)
}

// OpenGitPanel 打开当前会话工作区的 Git 面板。
func OpenGitPanel(a *state.App, h *Host) {
	newView(a, h).openGitPanel()
}

// OpenGitPanelFor 打开指定工作区目录的 Git 面板。
func OpenGitPanelFor(a *state.App, h *Host, cwd string) {
	newView(a, h).openGitPanelFor(cwd)
}

// OpenEnvCommitDialog 为指定工作区打开环境卡片的 Git 提交弹窗。
func OpenEnvCommitDialog(a *state.App, h *Host, cwd string) {
	newView(a, h).openEnvCommitDialog(cwd)
}

// PopulateEnvironmentGitHost 填充环境卡片 Git 区域的仓库状态、分支与快捷操作宿主回调。
func PopulateEnvironmentGitHost(a *state.App, h *Host, host *envview.Host, cwd string) {
	newView(a, h).populateEnvironmentGitHost(host, cwd)
}
