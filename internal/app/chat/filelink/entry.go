// entry.go 定义 filelink 原子业务包的控制器视图壳、最小 Host 契约与对外公开入口。
package filelink

import (
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/ui/tokens/theme"
)

// Host 定义文件签解析、预览打开与多窗口刷新所需的最小跨大域回调契约。
type Host struct {
	NotifyPopoutWindows   func()
	OpenFilePreviewAtLine func(filePath string, line int)
	OpenURL               func(rawURL, sessionID string, forceExternal bool) error
	PreviewRelPath        func(clean string) string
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

// BuildFileCandidatesPopover 渲染同名模糊文件签的候选路径浮层。
func BuildFileCandidatesPopover(a *state.App, h *Host, p theme.Palette) {
	(&view{App: a, host: h.orEmpty()}).buildFileCandidatesPopover(p)
}

// BuildFileRefPreviewTooltip 按激活窗格会话构建文件签悬停提示。
func BuildFileRefPreviewTooltip(a *state.App, p theme.Palette, dest, cwd string) func(tip ui.Element) {
	return (&view{App: a}).buildFileRefPreviewTooltip(p, dest, cwd)
}

// BuildFileRefPreviewTooltipFor 按显式 (cwd, sessionID) 构建文件签悬停提示。
func BuildFileRefPreviewTooltipFor(a *state.App, p theme.Palette, dest, cwd, sessionID string) func(tip ui.Element) {
	return (&view{App: a}).buildFileRefPreviewTooltipFor(p, dest, cwd, sessionID)
}

// BuildMarkdownLinkContextMenu 按激活窗格会话构建文件签或外链右键菜单。
func BuildMarkdownLinkContextMenu(a *state.App, h *Host, m *ui.Menu, dest, cwd string) {
	(&view{App: a, host: h.orEmpty()}).buildMarkdownLinkContextMenu(m, dest, cwd)
}

// BuildMarkdownLinkContextMenuFor 按显式 (cwd, sessionID) 构建文件签或外链右键菜单。
func BuildMarkdownLinkContextMenuFor(a *state.App, h *Host, m *ui.Menu, dest, cwd, sessionID string) {
	(&view{App: a, host: h.orEmpty()}).buildMarkdownLinkContextMenuFor(m, dest, cwd, sessionID)
}

// FilterSafeCandidatePaths 过滤同名候选中越界、敏感或数据目录内的路径。
func FilterSafeCandidatePaths(a *state.App, cands []string) []string {
	return (&view{App: a}).filterSafeCandidatePaths(cands)
}

// HandleMarkdownLinkClick 按激活窗格会话处理文件签、同名候选签或外链点击。
func HandleMarkdownLinkClick(a *state.App, h *Host, dest, cwd string) {
	(&view{App: a, host: h.orEmpty()}).handleMarkdownLinkClick(dest, cwd)
}

// HandleMarkdownLinkClickFor 按显式 (cwd, sessionID) 处理文件签、同名候选签或外链点击。
func HandleMarkdownLinkClickFor(a *state.App, h *Host, dest, cwd, sessionID string) {
	(&view{App: a, host: h.orEmpty()}).handleMarkdownLinkClickFor(dest, cwd, sessionID)
}

// InvalidateFileExistCache 全量失效文件存在性与文件签解析缓存并触发后台索引刷新。
func InvalidateFileExistCache(a *state.App, h *Host) {
	(&view{App: a, host: h.orEmpty()}).invalidateFileExistCache()
}

// InvalidateFileExistCacheForCWD 仅失效指定工作目录对应的缓存槽位并触发后台索引刷新。
func InvalidateFileExistCacheForCWD(a *state.App, h *Host, cwd string) {
	(&view{App: a, host: h.orEmpty()}).invalidateFileExistCacheForCWD(cwd)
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
func ParseWorkspaceFileRef(a *state.App, h *Host, cwd, raw string) state.WorkspaceFileRef {
	return (&view{App: a, host: h.orEmpty()}).parseWorkspaceFileRef(cwd, raw)
}

// ParseWorkspaceFileRefFor 按激活窗格会话同步解析可达路径，可控制是否启用模糊查找。
func ParseWorkspaceFileRefFor(a *state.App, h *Host, cwd, raw string, allowFuzzy bool) state.WorkspaceFileRef {
	return (&view{App: a, host: h.orEmpty()}).parseWorkspaceFileRefFor(cwd, raw, allowFuzzy)
}

// ParseWorkspaceFileRefForSession 按显式 (cwd, sessionID) 同步解析可达路径，避免跨分屏串用项目扩展目录。
func ParseWorkspaceFileRefForSession(a *state.App, h *Host, cwd, sessionID, raw string, allowFuzzy bool) state.WorkspaceFileRef {
	return (&view{App: a, host: h.orEmpty()}).parseWorkspaceFileRefForSession(cwd, sessionID, raw, allowFuzzy)
}

// ResolveAbsoluteLocalFileRef 将回复中提及的本机绝对路径识别为只读文件签。
func ResolveAbsoluteLocalFileRef(a *state.App, rawPath string, line, endLine int) state.WorkspaceFileRef {
	return (&view{App: a}).resolveAbsoluteLocalFileRef(rawPath, line, endLine)
}

// ResolveWorkspaceFileRef 按激活窗格会话走多槽缓存与后台索引解析文件签。
func ResolveWorkspaceFileRef(a *state.App, cwd, raw string, ctx *ui.Context) state.WorkspaceFileRef {
	return (&view{App: a}).resolveWorkspaceFileRef(cwd, raw, ctx)
}

// ResolveWorkspaceFileRefFor 按显式 (cwd, sessionID) 走多槽缓存与后台索引解析文件签。
func ResolveWorkspaceFileRefFor(a *state.App, cwd, sessionID, raw string, ctx *ui.Context) state.WorkspaceFileRef {
	return (&view{App: a}).resolveWorkspaceFileRefFor(cwd, sessionID, raw, ctx)
}

// WorkspaceResolveRevision 返回激活窗格会话对应的文件解析修订号。
func WorkspaceResolveRevision(a *state.App) uint64 {
	return (&view{App: a}).workspaceResolveRevision()
}

// WorkspaceResolveRevisionFor 返回指定 sessionID 对应的文件解析修订号。
func WorkspaceResolveRevisionFor(a *state.App, sessionID string) uint64 {
	return (&view{App: a}).workspaceResolveRevisionFor(sessionID)
}

// WorkspaceResolveRevisionForCtx 在指定窗口上下文内返回响应式文件解析修订号，后台索引完成时自动唤醒订阅方。
func WorkspaceResolveRevisionForCtx(a *state.App, sessionID string, ctx *ui.Context) uint64 {
	return (&view{App: a}).workspaceResolveRevisionForCtx(sessionID, ctx)
}
