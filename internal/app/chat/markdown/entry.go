// entry.go 定义 markdown 原子业务包的控制器视图壳与对外公开入口。
package markdown

import (
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/egoist/mygo/ui/markdown/parser"
	"plume/internal/app/state"
	"plume/internal/ui/engines/markdown"
	"plume/internal/ui/tokens/theme"
)

type view struct {
	*state.App
}

func BubbleMarkdownTheme(a *state.App, p theme.Palette) *markdown.Theme {
	return (&view{App: a}).bubbleMarkdownTheme(p)
}

func BuildDocumentMarkdown(a *state.App, c *ui.Context, key, text, docDir string, p theme.Palette) {
	(&view{App: a}).buildDocumentMarkdown(c, key, text, docDir, p)
}

func ConfigureDocumentMarkdownOptions(a *state.App, c *ui.Context, opts *markdown.Options, p theme.Palette, docDir string) {
	(&view{App: a}).configureDocumentMarkdownOptions(c, opts, p, docDir)
}

func ConfigureMarkdownOptions(a *state.App, c *ui.Context, opts *markdown.Options, p theme.Palette, cwd string, msgID int) {
	(&view{App: a}).configureMarkdownOptions(c, opts, p, cwd, msgID)
}

func MeasureMarkdownTable(a *state.App, c *ui.Context, wrapBox ui.Element, d *parser.Document, tableIdx int, th *markdown.Theme, padX, minCellW float32, cwd string, imageRev uint64) *TableMeasureCache {
	return (&view{App: a}).measureMarkdownTable(c, wrapBox, d, tableIdx, th, padX, minCellW, cwd, imageRev)
}

func PlumeEditorTheme(a *state.App, p theme.Palette, bg ui.Color) *editor.Theme {
	return (&view{App: a}).plumeEditorTheme(p, bg)
}

func ReplyMarkdownTheme(a *state.App, p theme.Palette) *markdown.Theme {
	return (&view{App: a}).replyMarkdownTheme(p)
}

func ThinkingMarkdownTheme(a *state.App, p theme.Palette) *markdown.Theme {
	return (&view{App: a}).thinkingMarkdownTheme(p)
}
