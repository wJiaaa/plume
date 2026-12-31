// chat_markdown_rich.go 装配对话与文档预览的离线数学公式（KaTeX/LaTeX）、Mermaid 图表与 ```ui 原生界面块渲染回调。
package markdown

import (
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"

	"plume/internal/ui/engines/markdown"
	"plume/internal/ui/engines/markdown/diagram"
	"plume/internal/ui/tokens/theme"
)

// bindRichMarkdownOptions 启用 ExtDollarMath 并注册行内/块级公式、Mermaid 图表与 ```ui 原生界面块渲染回调。
// 全部按值捕获上下文参数，杜绝同窗格多条消息共享可变绑定导致的串号。
func (a *view) bindRichMarkdownOptions(
	opts *markdown.Options,
	pal ui.Reader[theme.Palette],
	cwd, sessionID, paneID string,
	childMode bool,
	msgID int,
	kind OptionKind,
	allowNativeUI bool,
) {
	_ = cwd
	if pal == nil {
		pal = theme.Reader()
	}
	opts.Extensions = parser.Default | parser.ExtDollarMath
	opts.InlineMath = func(tex string, size float32) (markdown.InlineObject, bool) {
		// 对齐 Electron markdown.css .markdown .katex { font-size: 1.06em }，行内与块级公式统一 1.06 倍。
		scaled := size * 1.06
		res, err := diagram.RenderMath(tex, false, scaled)
		if err != nil || res.SVG == nil {
			return markdown.InlineObject{}, false
		}
		svg := res.SVG
		return markdown.InlineObject{
			Width:  res.Width,
			Height: res.Ascent,
			Depth:  res.Descent,
			Draw: func(painter *ui.Painter, r ui.Rect) {
				// MyGo beta.19 已解除 text.System.Mask 持锁死锁，行内公式为纯 currentColor 单色 SVG，
				// 直接走 Painter.Icon 由 GPU 按当前 Palette（含明暗过渡）着色，零重复解析与着色缓存。
				painter.Icon(svg, r, inlineMathTargetColor(pal.Peek(), kind))
			},
		}, true
	}
	opts.Math = func(tex string) { a.buildDisplayMathBlock(tex, pal, kind) }
	if opts.Code == nil {
		opts.Code = map[string]func(cb *markdown.CodeBlockView){}
	}
	opts.Code["mermaid"] = func(cb *markdown.CodeBlockView) {
		a.buildMermaidBlock(cb, pal, msgID, sessionID, paneID)
	}
	if allowNativeUI {
		opts.Code["ui"] = func(cb *markdown.CodeBlockView) {
			a.buildNativeUIBlock(cb, msgID, sessionID, paneID, childMode, kind)
		}
	} else {
		delete(opts.Code, "ui")
	}
}
