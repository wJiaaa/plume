// entry.go 定义 composer 原子业务包的控制器视图壳与对外公开入口。
package composer

import (
	"github.com/egoist/mygo/ui"
	"plume/internal/app/state"
	"plume/internal/ui/tokens/theme"
)

type view struct {
	*state.App
}

func ApplyScannedLocalExtensions(a *state.App, extKey string, cmds []state.LocalCommand, skills []state.LocalSkill) {
	(&view{App: a}).applyScannedLocalExtensions(extKey, cmds, skills)
}

func BuildComposer(a *state.App, c *ui.Context, p theme.Palette, centered bool) {
	(&view{App: a}).buildComposer(c, p, centered)
}

func BuildComposerAutocompletePopover(a *state.App, c *ui.Context, p theme.Palette) {
	(&view{App: a}).buildComposerAutocompletePopover(c, p)
}

func CaptureComposerExpandSnapshot(a *state.App, raw string) (ComposerExpandSnapshot, bool) {
	return (&view{App: a}).captureComposerExpandSnapshot(raw)
}

func CurrentContextUsage(a *state.App) (state.ContextUsageInfo, bool) {
	return (&view{App: a}).currentContextUsage()
}

func EnsureLocalExtensionsLoaded(a *state.App) {
	(&view{App: a}).ensureLocalExtensionsLoaded()
}

func EnsureWorkspaceFilesLoaded(a *state.App) {
	(&view{App: a}).ensureWorkspaceFilesLoaded()
}

func ExpandComposerText(a *state.App, raw string) (expanded string, handled bool) {
	return (&view{App: a}).expandComposerText(raw)
}

func InvalidateAutocompleteCaches(a *state.App) {
	(&view{App: a}).invalidateAutocompleteCaches()
}
