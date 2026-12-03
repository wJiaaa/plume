// entry.go 定义 filelink 原子业务包的控制器视图壳与对外公开入口。
package filelink

import (
	"github.com/egoist/mygo/ui"
	"plume/internal/app/state"
	"plume/internal/ui/tokens/theme"
	"time"
)

type view struct {
	*state.App
}

func BuildFileCandidatesPopover(a *state.App, c *ui.Context, p theme.Palette) {
	(&view{App: a}).buildFileCandidatesPopover(c, p)
}

func BuildFileRefPreviewTooltip(a *state.App, c *ui.Context, p theme.Palette, dest, cwd string) func(tip ui.Element) {
	return (&view{App: a}).buildFileRefPreviewTooltip(c, p, dest, cwd)
}

func BuildMarkdownLinkContextMenu(a *state.App, c *ui.Context, m *ui.Menu, dest, cwd string) {
	(&view{App: a}).buildMarkdownLinkContextMenu(c, m, dest, cwd)
}

func FilterSafeCandidatePaths(a *state.App, cands []string) []string {
	return (&view{App: a}).filterSafeCandidatePaths(cands)
}

func HandleMarkdownLinkClick(a *state.App, c *ui.Context, dest, cwd string) {
	(&view{App: a}).handleMarkdownLinkClick(c, dest, cwd)
}

func InvalidateFileExistCache(a *state.App) {
	(&view{App: a}).invalidateFileExistCache()
}

func IsMessageQuietForFuzzyFileRef(a *state.App, msgID int, now time.Time) bool {
	return (&view{App: a}).isMessageQuietForFuzzyFileRef(msgID, now)
}

func ParseWorkspaceFileRef(a *state.App, cwd, raw string) state.WorkspaceFileRef {
	return (&view{App: a}).parseWorkspaceFileRef(cwd, raw)
}

func ParseWorkspaceFileRefFor(a *state.App, cwd, raw string, allowFuzzy bool) state.WorkspaceFileRef {
	return (&view{App: a}).parseWorkspaceFileRefFor(cwd, raw, allowFuzzy)
}

func ResolveAbsoluteLocalFileRef(a *state.App, rawPath string, line, endLine int) state.WorkspaceFileRef {
	return (&view{App: a}).resolveAbsoluteLocalFileRef(rawPath, line, endLine)
}

func ResolveWorkspaceFileRef(a *state.App, cwd, raw string, services ui.Services) state.WorkspaceFileRef {
	return (&view{App: a}).resolveWorkspaceFileRef(cwd, raw, services)
}

func WorkspaceResolveRevision(a *state.App) uint64 {
	return (&view{App: a}).workspaceResolveRevision()
}
