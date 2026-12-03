// entry.go 定义 transcript 原子业务包的控制器视图壳与对外公开入口。
package transcript

import (
	"github.com/egoist/mygo/ui"
	"plume/internal/app/state"
	"plume/internal/ui/tokens/theme"
)

type view struct {
	*state.App
}

func BuildChatPane(a *state.App, c *ui.Context, p theme.Palette) {
	(&view{App: a}).buildChatPane(c, p)
}

func BuildThinkingBlock(a *state.App, c *ui.Context, sv *state.SessionView, m *state.ChatMessage, live bool, p theme.Palette) {
	(&view{App: a}).buildThinkingBlock(c, sv, m, live, p)
}

func BuildTranscript(a *state.App, c *ui.Context, sv *state.SessionView, p theme.Palette) {
	(&view{App: a}).buildTranscript(c, sv, p)
}

func ObserveSelectionQuoteRootInput(a *state.App, ev ui.InputEvent) {
	(&view{App: a}).observeSelectionQuoteRootInput(ev)
}
