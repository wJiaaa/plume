// facades.go 提供面向壳层显式 Host 接线的内置插件运行期门面函数，按启用状态动态路由，彻底零 Bus、零陈旧指针。
package builtin

import (
	"strings"

	"github.com/egoist/mygo/ui"

	collabsidechat "plume/internal/app/shell/builtin/collab/sidechat"
	opsnativeui "plume/internal/app/shell/builtin/ops/nativeui"
	"plume/internal/app/shell/builtin/ops/screenshot"
	vcsworktree "plume/internal/app/shell/builtin/vcs/worktree"
	webbrowser "plume/internal/app/shell/builtin/web/browser"
	"plume/internal/app/state"
	"plume/internal/ui/tokens/theme"
)

func enabledPlugin[T any](a *state.App, id string) (T, bool) {
	var zero T
	if a == nil || a.RT == nil || a.RT.Plugins == nil || !a.RT.Plugins.IsEnabled(id) {
		return zero, false
	}
	p, ok := a.RT.Plugins.Plugin(id)
	if !ok {
		return zero, false
	}
	typed, ok := p.(T)
	return typed, ok
}

// OpenURL 优先将外链或本地 .html 路由至已启用的内置浏览器插件，未启用时回落至宿主外部链接打开器。
func OpenURL(
	a *state.App,
	rawURL, sessionID string,
	forceExternal bool,
	fallback func(rawURL, sessionID string, forceExternal bool) error,
) error {
	if bp, ok := enabledPlugin[*webbrowser.Plugin](a, "plume.browser"); ok {
		return bp.OpenURL(rawURL, sessionID, forceExternal)
	}
	if fallback != nil {
		return fallback(rawURL, sessionID, forceExternal)
	}
	return nil
}

// OpenGlobalScreenshot 触发已启用的全局截屏插件。
func OpenGlobalScreenshot(a *state.App) {
	if sp, ok := enabledPlugin[*screenshot.Plugin](a, "plume.screenshot"); ok {
		sp.TriggerCapture()
	}
}

// SetScreenshotSuspended 在首次欢迎引导等全屏流程期间临时挂起或恢复全局截屏热键绑定。
func SetScreenshotSuspended(a *state.App, suspended bool) {
	if sp, ok := enabledPlugin[*screenshot.Plugin](a, "plume.screenshot"); ok {
		sp.SetSuspended(suspended)
	}
}

// RecordNativeUIDiagnostic 向已启用的原生界面块插件记录单条诊断。
func RecordNativeUIDiagnostic(a *state.App, sessionID, blockKey, message string) {
	if np, ok := enabledPlugin[*opsnativeui.Plugin](a, "plume.native-ui"); ok {
		np.RecordDiagnostic(sessionID, blockKey, message)
	}
}

// SessionWorktreeMark 返回指定会话的纯内存 Worktree 分支、收回与冲突标记。
func SessionWorktreeMark(a *state.App, sessionID string) (branch string, detached bool, conflict bool, ok bool) {
	if wp, ok := enabledPlugin[*vcsworktree.Plugin](a, vcsworktree.PluginID); ok {
		return wp.SessionWorktreeMark(sessionID)
	}
	return "", false, false, false
}

// WorktreeDeleteWarning 探测指定会话关联 Worktree 的未提交改动与未合并提交数。
func WorktreeDeleteWarning(a *state.App, sessionID string) (uncommitted []string, unmerged int, branch string, ok bool) {
	if wp, ok := enabledPlugin[*vcsworktree.Plugin](a, vcsworktree.PluginID); ok {
		return wp.WorktreeDeleteWarning(sessionID)
	}
	return nil, 0, "", false
}

// PrepareSessionWorktreeBeforeSend 在首轮发送前按项目设置创建会话隔离 Worktree。
func PrepareSessionWorktreeBeforeSend(a *state.App, sessionID, projectID, cwd string) (string, error) {
	if wp, ok := enabledPlugin[*vcsworktree.Plugin](a, vcsworktree.PluginID); ok {
		return wp.PrepareSessionWorktreeBeforeSend(sessionID, projectID, cwd)
	}
	return "", nil
}

// RestoreSessionWorktreeIfNeeded 在已有会话续聊或取消归档前检查并恢复缺失的 Worktree 目录。
func RestoreSessionWorktreeIfNeeded(a *state.App, sessionID string) (string, error) {
	if wp, ok := enabledPlugin[*vcsworktree.Plugin](a, vcsworktree.PluginID); ok {
		return wp.RestoreSessionWorktreeIfNeeded(sessionID)
	}
	return "", nil
}

// BuildWorktreeComposerBar 在工作区栏渲染当前会话的 Worktree 签菜单与失败提醒。
func BuildWorktreeComposerBar(a *state.App, c *ui.Context, pal theme.Palette, sessionID string) {
	if wp, ok := enabledPlugin[*vcsworktree.Plugin](a, vcsworktree.PluginID); ok {
		wp.BuildWorktreeComposerBar(c, pal, sessionID)
	}
}

// SessionHasWorktree 报告指定会话是否存在活跃工作树记录（不含建树失败记录），供工作区栏互斥隐藏分支签。
func SessionHasWorktree(a *state.App, sessionID string) bool {
	if wp, ok := enabledPlugin[*vcsworktree.Plugin](a, vcsworktree.PluginID); ok {
		return wp.HasActiveWorktree(sessionID)
	}
	return false
}

// WorktreePickForProject 返回指定项目当前新对话是否勾选了工作树（纯内存态，不落盘）。
func WorktreePickForProject(a *state.App, projectID string) bool {
	if wp, ok := enabledPlugin[*vcsworktree.Plugin](a, vcsworktree.PluginID); ok {
		return wp.WorktreePickForProject(projectID)
	}
	return false
}

// SetWorktreePickForProject 设置指定项目当前新对话的工作树勾选态（首条消息发送后自动复位）。
func SetWorktreePickForProject(a *state.App, projectID string, on bool) {
	if wp, ok := enabledPlugin[*vcsworktree.Plugin](a, vcsworktree.PluginID); ok {
		wp.SetWorktreePickForProject(projectID, on)
	}
}

// SendDiffCommentsToAgent 将 Git 面板聚合的 Diff 评论发送给目标会话 Agent。
func SendDiffCommentsToAgent(a *state.App, sessionID, prompt string, fromPopout bool) {
	if wp, ok := enabledPlugin[*vcsworktree.Plugin](a, vcsworktree.PluginID); ok {
		wp.SendDiffCommentsToAgent(sessionID, prompt, fromPopout)
	}
}

// SideChatDefaultModel 返回侧边聊天插件当前的默认模型 ID（空串表示跟随主会话）及插件启用状态。
func SideChatDefaultModel(a *state.App) (string, bool) {
	if a == nil {
		return "", false
	}
	if sp, ok := enabledPlugin[*collabsidechat.Plugin](a, "plume.side-chat"); ok {
		return sp.DefaultModelID(), true
	}
	var cfg collabsidechat.PluginPrefs
	_ = a.Prefs.LoadPluginSettings("plume.side-chat", &cfg)
	return strings.TrimSpace(cfg.DefaultModelID), false
}

// SetSideChatDefaultModel 更新并持久化侧边聊天默认模型；插件已启用时同步刷新其内存偏好。
func SetSideChatDefaultModel(a *state.App, modelID string) error {
	if a == nil {
		return nil
	}
	trimmed := strings.TrimSpace(modelID)
	if sp, ok := enabledPlugin[*collabsidechat.Plugin](a, "plume.side-chat"); ok {
		return sp.SetDefaultModelID(trimmed)
	}
	var cfg collabsidechat.PluginPrefs
	_ = a.Prefs.LoadPluginSettings("plume.side-chat", &cfg)
	cfg.DefaultModelID = trimmed
	if err := a.Prefs.SavePluginSettings("plume.side-chat", cfg); err != nil {
		return err
	}
	a.SavePreferences()
	return nil
}
