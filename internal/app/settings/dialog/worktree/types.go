// types.go 定义本体工作树设置页的模块标识、Host 依赖契约、State 浮层句柄与纯展示辅助函数。
package worktree

import (
	"context"
	"fmt"
	"runtime"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	wt "plume/internal/core/workspace/gitutil/worktree"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

const (
	// PluginID 是工作树原生内置模块在统一插件目录与偏好开关中的稳定标识（兼容历史 Prefs.PluginEnabled 键）。
	PluginID = "plume.worktree"
	// DefaultVersion 是工作树原生内置模块在插件目录中展示的语义版本。
	DefaultVersion = "1.0.0"

	defaultKeepLimit = 15
	minKeepLimit     = 1
	maxKeepLimit     = 100
)

// ManagedItem 将 L1 受管工作树记录与宿主当前解析出的项目展示名组合为只读列表视图项。
type ManagedItem struct {
	wt.ManagedWorktree
	ProjectName string
}

// Host 定义工作树设置页向设置宿主申请的最小强类型依赖契约（零全局状态直传，零互斥锁）。
type Host struct {
	// Worktree 指向全局单实例受管工作树协调器。
	Worktree *wt.Coordinator
	// BaseCtx 可选提供宿主取消上下文；为空时回退 context.Background()。
	BaseCtx func() context.Context
	// Shown 可选返回页面是否处于可见态的响应式读口，用于隐藏态静默并在切回时按需刷新。
	Shown func() bool
	// WatchWorkspaceRev 可选订阅全局工作区与工作树状态修订号，在外部变更后自动同步配置与列表。
	WatchWorkspaceRev func() uint64
	// ProjectNames 在 UI 主线程采集当前项目 ID -> 展示名映射，供后台刷新清单时附加展示名。
	ProjectNames func() map[string]string
	// ActiveSessionIDs 查询全部未归档活跃会话集合（数据库与 UI 双失败时须 fail-closed 阻断误清理）。
	ActiveSessionIDs func(ctx context.Context) map[string]bool
	// IsSessionRunning 线程安全核验目标会话是否运行中（无法证实空闲时须 fail-closed 返回 true）。
	IsSessionRunning func(ctx context.Context, sessionID string) bool
	// RevealRoot 在系统文件管理器中定位指定会话关联的工作树根目录。
	RevealRoot func(sessionID string) error
	// PickRootDir 弹出系统目录选择器挑选工作树存放目录，并在 UI 主线程回调结果。
	PickRootDir func(done func(string, error))
	// NotifyToast 在主线程推送成功/警告/错误 Toast 反馈。
	NotifyToast func(level, title, body string)
	// OnMutated 在配置保存、安全移除或自动清理成功后于 UI 主线程通知宿主刷新目录与界面信号。
	OnMutated func(sessionID string)
	// RunAsync 在后台协程执行阻塞 Git/磁盘操作并切回主线程调用 onDone；为空时同步内联执行。
	RunAsync func(work func() error, onDone func(error))
}

// State 持有工作树设置页跨渲染帧的浮层句柄，供设置弹窗统一查询阻塞确认弹窗与收起浮层（主线程独占、零互斥锁）。
type State struct {
	active     *settingsViewState
	overlaySig *ui.Signal[uint64]
}

// NewState 构造空的工作树设置页状态句柄。
func NewState() *State {
	return &State{
		overlaySig: ui.NewSignal[uint64](0),
	}
}

func (s *State) bumpOverlay() {
	if s == nil || s.overlaySig == nil {
		return
	}
	s.overlaySig.Set(s.overlaySig.Peek() + 1)
}

// HasChildOverlay 响应式报告工作树设置页当前是否展开了删除或清理二次确认弹窗。
func (s *State) HasChildOverlay() bool {
	if s == nil {
		return false
	}
	if s.overlaySig != nil {
		_ = s.overlaySig.Get()
	}
	if s.active == nil || s.active.disposed {
		return false
	}
	return s.active.deleteConfirm != nil || s.active.cleanConfirm != nil
}

// ResetOverlays 关闭工作树设置页中所有展开中的确认弹窗。
func (s *State) ResetOverlays() {
	if s == nil || s.active == nil {
		return
	}
	changed := s.active.deleteConfirm != nil || s.active.cleanConfirm != nil
	s.active.deleteConfirm = nil
	s.active.cleanConfirm = nil
	if changed {
		s.active.bumpOverlay()
	}
}

type settingsCleanSnapshot struct {
	total  int
	dirty  int
	active int
}

func clampKeepLimit(v int) int {
	if v < minKeepLimit {
		return minKeepLimit
	}
	if v > maxKeepLimit {
		return maxKeepLimit
	}
	return v
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if trimmed := strings.TrimSpace(v); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

func revealMenuLabel() string {
	switch runtime.GOOS {
	case "darwin":
		return locales.WtMenuReveal()
	case "windows":
		return locales.WtMenuRevealExplorer()
	default:
		return locales.WtMenuRevealOther()
	}
}

func baseNameFromPath(raw string) string {
	trimmed := strings.TrimRight(strings.TrimSpace(raw), "/\\")
	if trimmed == "" {
		return ""
	}
	idx := strings.LastIndexAny(trimmed, "/\\")
	if idx < 0 || idx >= len(trimmed)-1 {
		return trimmed
	}
	return trimmed[idx+1:]
}

func projectDisplayName(projectName, projectID, repoRoot string) string {
	if name := strings.TrimSpace(projectName); name != "" {
		return name
	}
	if base := baseNameFromPath(repoRoot); base != "" {
		return base
	}
	if pid := strings.TrimSpace(projectID); pid != "" {
		return fmt.Sprintf("Project %s", pid)
	}
	return ""
}

func isManagedItemDirty(item ManagedItem) bool {
	if item.Record.Detached || !item.Probe.Exists {
		return false
	}
	return item.Probe.Dirty || item.Probe.Conflicted || len(item.Probe.Uncommitted) > 0
}

func managedStatusText(item ManagedItem) string {
	switch {
	case strings.TrimSpace(item.Record.Error) != "" && !item.Record.HasActiveWorktree():
		return locales.WtFailedTitle()
	case item.Record.Detached || !item.Probe.Exists:
		return locales.WtSettingsStatusDetached()
	case item.Probe.Conflicted:
		return locales.WtSettingsStatusConflict()
	case item.Probe.Dirty || len(item.Probe.Uncommitted) > 0:
		return locales.WtSettingsStatusDirty(max(len(item.Probe.Uncommitted), 1))
	default:
		return locales.WtSettingsStatusClean()
	}
}

func resolveManagedStatusColor(item ManagedItem, r ui.Reader[theme.Palette]) s.Color {
	pal := r.Get()
	switch {
	case strings.TrimSpace(item.Record.Error) != "" && !item.Record.HasActiveWorktree():
		return pal.Danger
	case item.Record.Detached || !item.Probe.Exists:
		return pal.InkFaint
	case item.Probe.Conflicted, item.Probe.Dirty, len(item.Probe.Uncommitted) > 0:
		return pal.Warning
	default:
		return pal.Ok
	}
}
