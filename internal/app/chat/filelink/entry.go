// entry.go 定义 filelink 原子业务包的控制器视图壳与对外公开入口。
package filelink

import (
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/ui/tokens/theme"
)

type view struct {
	*state.App
}

// BuildFileCandidatesPopover 渲染同名模糊文件签的候选路径浮层。
func BuildFileCandidatesPopover(a *state.App, c *ui.Context, p theme.Palette) {
	(&view{App: a}).buildFileCandidatesPopover(c, p)
}

// BuildFileRefPreviewTooltip 按激活窗格会话构建文件签悬停提示。
func BuildFileRefPreviewTooltip(a *state.App, c *ui.Context, p theme.Palette, dest, cwd string) func(tip ui.Element) {
	return (&view{App: a}).buildFileRefPreviewTooltip(c, p, dest, cwd)
}

// BuildFileRefPreviewTooltipFor 按显式 (cwd, sessionID) 构建文件签悬停提示。
func BuildFileRefPreviewTooltipFor(a *state.App, c *ui.Context, p theme.Palette, dest, cwd, sessionID string) func(tip ui.Element) {
	return (&view{App: a}).buildFileRefPreviewTooltipFor(c, p, dest, cwd, sessionID)
}

// BuildMarkdownLinkContextMenu 按激活窗格会话构建文件签或外链右键菜单。
func BuildMarkdownLinkContextMenu(a *state.App, c *ui.Context, m *ui.Menu, dest, cwd string) {
	(&view{App: a}).buildMarkdownLinkContextMenu(c, m, dest, cwd)
}

// BuildMarkdownLinkContextMenuFor 按显式 (cwd, sessionID) 构建文件签或外链右键菜单。
func BuildMarkdownLinkContextMenuFor(a *state.App, c *ui.Context, m *ui.Menu, dest, cwd, sessionID string) {
	(&view{App: a}).buildMarkdownLinkContextMenuFor(c, m, dest, cwd, sessionID)
}

// FilterSafeCandidatePaths 过滤同名候选中越界、敏感或数据目录内的路径。
func FilterSafeCandidatePaths(a *state.App, cands []string) []string {
	return (&view{App: a}).filterSafeCandidatePaths(cands)
}

// HandleMarkdownLinkClick 按激活窗格会话处理文件签、同名候选签或外链点击。
func HandleMarkdownLinkClick(a *state.App, c *ui.Context, dest, cwd string) {
	(&view{App: a}).handleMarkdownLinkClick(c, dest, cwd)
}

// HandleMarkdownLinkClickFor 按显式 (cwd, sessionID) 处理文件签、同名候选签或外链点击。
func HandleMarkdownLinkClickFor(a *state.App, c *ui.Context, dest, cwd, sessionID string) {
	(&view{App: a}).handleMarkdownLinkClickFor(c, dest, cwd, sessionID)
}

// InvalidateFileExistCache 全量失效文件存在性与文件签解析缓存并触发后台索引刷新。
func InvalidateFileExistCache(a *state.App) {
	(&view{App: a}).invalidateFileExistCache()
}

// InvalidateFileExistCacheForCWD 仅失效指定工作目录对应的缓存槽位并触发后台索引刷新。
func InvalidateFileExistCacheForCWD(a *state.App, cwd string) {
	(&view{App: a}).invalidateFileExistCacheForCWD(cwd)
}

// IsMessageQuietForFuzzyFileRef 判断激活会话指定消息是否已超过 300ms 流式停等窗。
func IsMessageQuietForFuzzyFileRef(a *state.App, msgID int, now time.Time) bool {
	return (&view{App: a}).isMessageQuietForFuzzyFileRef(msgID, now)
}

// IsMessageQuietForFuzzyFileRefFor 判断指定 sessionID 的消息是否已超过 300ms 流式停等窗。
func IsMessageQuietForFuzzyFileRefFor(a *state.App, sessionID string, msgID int, now time.Time) bool {
	return (&view{App: a}).isMessageQuietForFuzzyFileRefFor(sessionID, msgID, now)
}

// ParseWorkspaceFileRef 按激活窗格会话同步解析可达路径（允许 git ls-files 模糊查找）。
func ParseWorkspaceFileRef(a *state.App, cwd, raw string) state.WorkspaceFileRef {
	return (&view{App: a}).parseWorkspaceFileRef(cwd, raw)
}

// ParseWorkspaceFileRefFor 按激活窗格会话同步解析可达路径，可控制是否启用模糊查找。
func ParseWorkspaceFileRefFor(a *state.App, cwd, raw string, allowFuzzy bool) state.WorkspaceFileRef {
	return (&view{App: a}).parseWorkspaceFileRefFor(cwd, raw, allowFuzzy)
}

// ParseWorkspaceFileRefForSession 按显式 (cwd, sessionID) 同步解析可达路径，避免跨分屏串用项目扩展目录。
func ParseWorkspaceFileRefForSession(a *state.App, cwd, sessionID, raw string, allowFuzzy bool) state.WorkspaceFileRef {
	return (&view{App: a}).parseWorkspaceFileRefForSession(cwd, sessionID, raw, allowFuzzy)
}

// ResolveAbsoluteLocalFileRef 将回复中提及的本机绝对路径识别为只读文件签。
func ResolveAbsoluteLocalFileRef(a *state.App, rawPath string, line, endLine int) state.WorkspaceFileRef {
	return (&view{App: a}).resolveAbsoluteLocalFileRef(rawPath, line, endLine)
}

// ResolveWorkspaceFileRef 按激活窗格会话走多槽缓存与后台索引解析文件签。
func ResolveWorkspaceFileRef(a *state.App, cwd, raw string, services ui.Services) state.WorkspaceFileRef {
	return (&view{App: a}).resolveWorkspaceFileRef(cwd, raw, services)
}

// ResolveWorkspaceFileRefFor 按显式 (cwd, sessionID) 走多槽缓存与后台索引解析文件签。
func ResolveWorkspaceFileRefFor(a *state.App, cwd, sessionID, raw string, services ui.Services) state.WorkspaceFileRef {
	return (&view{App: a}).resolveWorkspaceFileRefFor(cwd, sessionID, raw, services)
}

// WorkspaceResolveRevision 返回激活窗格会话对应的文件解析修订号。
func WorkspaceResolveRevision(a *state.App) uint64 {
	return (&view{App: a}).workspaceResolveRevision()
}

// WorkspaceResolveRevisionFor 返回指定 sessionID 对应的文件解析修订号。
func WorkspaceResolveRevisionFor(a *state.App, sessionID string) uint64 {
	return (&view{App: a}).workspaceResolveRevisionFor(sessionID)
}
