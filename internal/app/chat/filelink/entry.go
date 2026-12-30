// entry.go 定义 filelink 原子业务包的控制器视图壳、最小 Host 契约与对外公开入口。
package filelink

import (
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit/pane"
)

// Deps 定义文件签解析、预览打开与多窗口刷新所需的最小跨大域回调契约。
type Deps struct {
	IsPluginEnabled       func(pluginID string) bool
	OpenFilePreviewAtLine func(filePath string, line int)
	OpenURL               func(rawURL, sessionID string, forceExternal bool) error
	PreviewRelPath        func(clean string) string
}

// Host 组合 filelink 域宿主的外部依赖 Deps 与主线程独占的多槽文件签解析缓存（零互斥锁）。
type Host struct {
	Deps

	fileRefCache pane.WorkspaceFileRefCache
}

func (h *Host) orEmpty() *Host {
	if h == nil {
		return &Host{}
	}
	return h
}

type view struct {
	app  *state.App
	host *Host
}

func newView(a *state.App, h *Host) *view {
	return &view{app: a, host: h.orEmpty()}
}

// BuildFileCandidatesPopover 渲染当前窗口同名模糊文件签的候选路径浮层（委托至 BuildFileCandidatesPopoverFor）。
func BuildFileCandidatesPopover(a *state.App, h *Host) {
	BuildFileCandidatesPopoverFor(a, h, a.CurrentWindow())
}

// BuildFileCandidatesPopoverFor 为指定窗口作用域渲染同名模糊文件签的候选路径浮层。
func BuildFileCandidatesPopoverFor(a *state.App, h *Host, win *state.WindowScope) {
	newView(a, h).buildFileCandidatesPopoverFor(win)
}

// BuildFileRefPreviewTooltipFor 按显式 (cwd, sessionID) 构建文件签悬停提示（命中 Host 多槽缓存）。
func BuildFileRefPreviewTooltipFor(a *state.App, h *Host, dest, cwd, sessionID string) func(tip ui.Element) {
	return newView(a, h).buildFileRefPreviewTooltipFor(dest, cwd, sessionID)
}

// BuildMarkdownLinkContextMenuFor 按显式 (cwd, sessionID) 构建文件签或外链右键菜单。
func BuildMarkdownLinkContextMenuFor(a *state.App, h *Host, m *ui.Menu, dest, cwd, sessionID string) {
	newView(a, h).buildMarkdownLinkContextMenuFor(m, dest, cwd, sessionID)
}

// FilterSafeCandidatePaths 过滤同名候选中越界、敏感或数据目录内的路径。
func FilterSafeCandidatePaths(a *state.App, cands []string) []string {
	return newView(a, nil).filterSafeCandidatePaths(cands)
}

// HandleMarkdownLinkClick 按激活窗格会话处理文件签、同名候选签或外链点击。
func HandleMarkdownLinkClick(a *state.App, h *Host, dest, cwd string) {
	newView(a, h).handleMarkdownLinkClick(dest, cwd)
}

// HandleMarkdownLinkClickFor 按显式 (cwd, sessionID) 处理文件签、同名候选签或外链点击。
func HandleMarkdownLinkClickFor(a *state.App, h *Host, dest, cwd, sessionID string) {
	newView(a, h).handleMarkdownLinkClickFor(dest, cwd, sessionID)
}

// InvalidateFileExistCache 全量失效文件签解析缓存并触发后台索引刷新。
func InvalidateFileExistCache(a *state.App, h *Host) {
	newView(a, h).invalidateFileExistCache()
}

// ResetFileRefCacheWhere 按目录谓词精准清理多槽文件签解析缓存（主线程调用，不清空无关项目槽位）。
func ResetFileRefCacheWhere(h *Host, match func(cwd string) bool) {
	if h == nil {
		return
	}
	h.fileRefCache.ResetWhere(match)
}

// FileRefCacheStats 返回文件签多槽缓存当前的活跃槽位数与累计 LRU 驱逐次数（h 为 nil 时返回 0, 0）。
func FileRefCacheStats(h *Host) (slots, evictions int) {
	if h == nil {
		return 0, 0
	}
	return h.fileRefCache.SlotCount(), h.fileRefCache.SlotEvictions()
}

// InvalidateFileExistCacheForCWD 仅失效指定工作目录对应的缓存槽位并触发后台索引刷新。
func InvalidateFileExistCacheForCWD(a *state.App, h *Host, cwd string) {
	newView(a, h).invalidateFileExistCacheForCWD(cwd)
}

// IsMessageQuietForFuzzyFileRef 判断激活会话指定消息是否已超过 300ms 流式停等窗。
func IsMessageQuietForFuzzyFileRef(a *state.App, msgID int, now time.Time) bool {
	return newView(a, nil).isMessageQuietForFuzzyFileRef(msgID, now)
}

// ParseWorkspaceFileRef 按激活窗格会话同步解析可达路径（允许 git ls-files 模糊查找）。
func ParseWorkspaceFileRef(a *state.App, h *Host, cwd, raw string) pane.WorkspaceFileRef {
	return newView(a, h).parseWorkspaceFileRef(cwd, raw)
}

// ParseWorkspaceFileRefFor 按激活窗格会话同步解析可达路径，可控制是否启用模糊查找。
func ParseWorkspaceFileRefFor(a *state.App, h *Host, cwd, raw string, allowFuzzy bool) pane.WorkspaceFileRef {
	return newView(a, h).parseWorkspaceFileRefFor(cwd, raw, allowFuzzy)
}

// ParseWorkspaceFileRefForSession 按显式 (cwd, sessionID) 同步解析可达路径，避免跨分屏串用项目扩展目录。
func ParseWorkspaceFileRefForSession(a *state.App, h *Host, cwd, sessionID, raw string, allowFuzzy bool) pane.WorkspaceFileRef {
	return newView(a, h).parseWorkspaceFileRefForSession(cwd, sessionID, raw, allowFuzzy)
}

// ResolveAbsoluteLocalFileRef 将回复中提及的本机绝对路径识别为只读文件签。
func ResolveAbsoluteLocalFileRef(a *state.App, rawPath string, line, endLine int) pane.WorkspaceFileRef {
	return newView(a, nil).resolveAbsoluteLocalFileRef(rawPath, line, endLine)
}

// ResolveCachedExternalFileRef 按绑定会话的 (cwd, sessionID, touched) 多槽缓存解析工作区外本机绝对路径文件签。
func ResolveCachedExternalFileRef(a *state.App, h *Host, cwd, sessionID, cacheKey, pathPart string, line, endLine int) pane.WorkspaceFileRef {
	return newView(a, h).resolveCachedExternalFileRef(cwd, sessionID, cacheKey, pathPart, line, endLine)
}

// ResolveWorkspaceFileRef 按激活窗格会话走多槽缓存与后台索引解析文件签。
func ResolveWorkspaceFileRef(a *state.App, h *Host, cwd, raw string, ctx *ui.Context) pane.WorkspaceFileRef {
	return newView(a, h).resolveWorkspaceFileRef(cwd, raw, ctx)
}

// ResolveWorkspaceFileRefFor 按显式 (cwd, sessionID) 走多槽缓存与后台索引解析文件签。
func ResolveWorkspaceFileRefFor(a *state.App, h *Host, cwd, sessionID, raw string, ctx *ui.Context) pane.WorkspaceFileRef {
	return newView(a, h).resolveWorkspaceFileRefFor(cwd, sessionID, raw, ctx)
}

// WorkspaceResolveRevisionFor 返回指定 sessionID 对应的文件解析修订号。
func WorkspaceResolveRevisionFor(a *state.App, sessionID string) uint64 {
	return newView(a, nil).workspaceResolveRevisionFor(sessionID)
}

// CombineResolveRevision 将已读取的索引修订号与会话触达文件数合成为单一解析修订号，供复用信号句柄的路径零锁调用。
func CombineResolveRevision(a *state.App, sessionID string, indexRev uint64) uint64 {
	return newView(a, nil).combineResolveRevision(indexRev, sessionID)
}

// WorkspaceResolveRevisionForCtx 在指定窗口上下文内返回响应式文件解析修订号，后台索引完成时自动唤醒订阅方。
func WorkspaceResolveRevisionForCtx(a *state.App, sessionID string, ctx *ui.Context) uint64 {
	return newView(a, nil).workspaceResolveRevisionForCtx(sessionID, ctx)
}
